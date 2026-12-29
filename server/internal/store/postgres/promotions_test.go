package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func promoVendor(t *testing.T, s *Store) string {
	t.Helper()
	id := fmt.Sprintf("ven_promo_%d", time.Now().UnixNano())
	// vendors.category references vendor_categories, so make sure the row
	// exists rather than relying on another test having added it.
	if _, err := s.Pool.Exec(context.Background(),
		`INSERT INTO vendor_categories (id, label, segment, icon) VALUES ('cafe', 'Café', 'hospitality', 'Coffee') ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(context.Background(),
		`INSERT INTO vendors (id, name, category, status) VALUES ($1, 'Promo', 'cafe', 'approved')`, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.Pool.Exec(context.Background(), `DELETE FROM vendors WHERE id=$1`, id)
	})
	return id
}

// Included boosts count against the month's allowance, queue one after the
// other, and the allowance holds under concurrent spending.
func TestIncludedBoostAllowance(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	v := promoVendor(t, s)
	month := time.Now().Add(-time.Hour)

	if _, err := s.UseIncludedBoost(ctx, v+"_b0", v+"_c0", v, "u", 7, 0, month); !errors.Is(err, ErrNoIncludedPromotions) {
		t.Fatalf("limit 0: got %v", err)
	}
	b1, err := s.UseIncludedBoost(ctx, v+"_b1", v+"_c1", v, "u", 7, 2, month)
	if err != nil {
		t.Fatal(err)
	}
	if b1.Status != BoostActive || b1.StartsAt == nil || b1.EndsAt == nil || b1.EndsAt.Sub(*b1.StartsAt) != 7*24*time.Hour {
		t.Fatalf("first boost: %+v", b1)
	}

	// Two at once with one left: exactly one gets it.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	boosts := make([]VendorBoost, 2)
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			boosts[i], errs[i] = s.UseIncludedBoost(ctx, fmt.Sprintf("%s_r%d", v, i), fmt.Sprintf("%s_rc%d", v, i), v, "u", 7, 2, month)
		}(i)
	}
	wg.Wait()
	ok, limited := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
			if !boosts[i].StartsAt.Equal(*b1.EndsAt) {
				t.Fatalf("second boost should start when the first ends: %v vs %v", boosts[i].StartsAt, b1.EndsAt)
			}
		case errors.Is(err, ErrPromotionLimit):
			limited++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || limited != 1 {
		t.Fatalf("ok=%d limited=%d", ok, limited)
	}
	if n, _ := s.PromotionCreditsUsedSince(ctx, v, month); n != 2 {
		t.Fatalf("used = %d, want 2", n)
	}
	// Unlimited still works past two.
	if _, err := s.UseIncludedBoost(ctx, v+"_b3", v+"_c3", v, "u", 7, -1, month); err != nil {
		t.Fatal(err)
	}
	until, err := s.BoostedUntil(ctx, v)
	if err != nil || until == nil {
		t.Fatalf("boosted until: %v %v", until, err)
	}
	if want := b1.EndsAt.Add(14 * 24 * time.Hour); !until.Equal(want) {
		t.Fatalf("boosted until %v, want %v", until, want)
	}

	// Expiry ends them and names the vendor once.
	ids, err := s.EndExpiredBoosts(ctx, time.Now().Add(60*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, id := range ids {
		if id == v {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("expired vendors %v", ids)
	}
	if until, _ := s.BoostedUntil(ctx, v); until != nil {
		t.Fatalf("still boosted until %v", until)
	}
}

// A paid boost starts only when its purchase is paid, and only once.
func TestPaidBoostActivatesOnPayment(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	v := promoVendor(t, s)
	b, err := s.CreatePendingBoost(ctx, v+"_pb", v, "u", 5)
	if err != nil {
		t.Fatal(err)
	}
	if until, _ := s.BoostedUntil(ctx, v); until != nil {
		t.Fatal("pending boost should not count")
	}
	p := Purchase{ID: v + "_pur", UserID: "", Purpose: PurchaseVendorBoost, SubjectID: b.ID, Description: "boost",
		Gateway: "fake", AmountMinor: 150000, Currency: "LKR"}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, name, password_hash, role) VALUES ($1, $1 || '@example.invalid', 'P', '', 'vendor') ON CONFLICT DO NOTHING`, v+"_user"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, v+"_user") })
	p.UserID = v + "_user"
	if err := s.CreatePurchase(ctx, p); err != nil {
		t.Fatal(err)
	}
	ev := PurchaseEvent{OrderID: p.ID, Gateway: "fake", Status: "succeeded", AmountMinor: 150000, Currency: "LKR", GatewayPaymentID: v + "_g1"}
	out, err := s.ApplyPurchaseEvent(ctx, ev)
	if err != nil || !out.NewlyPaid {
		t.Fatalf("apply: %+v %v", out, err)
	}
	got, err := s.BoostByID(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != BoostActive || got.EndsAt == nil || got.EndsAt.Sub(*got.StartsAt) != 5*24*time.Hour || got.PurchaseID != p.ID {
		t.Fatalf("after payment: %+v", got)
	}
	if out, err := s.ApplyPurchaseEvent(ctx, ev); err != nil || out.NewlyPaid {
		t.Fatalf("second notify should be a no-op: %+v %v", out, err)
	}
}

// An included promotion pays for a small pending campaign, not a big one,
// and not one that isn't waiting for payment.
func TestIncludedCampaignCredit(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	v := promoVendor(t, s)
	month := time.Now().Add(-time.Hour)
	mk := func(id string, impressions int, status string) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, `INSERT INTO ad_campaigns (id, advertiser_vendor_id, name, objective, status, starts_at, ends_at, total_impressions, price_minor)
			VALUES ($1, $2, 'C', 'vendor', $3, now() + interval '1 day', now() + interval '8 days', $4, 200000)`, id, v, status, impressions); err != nil {
			t.Fatal(err)
		}
	}
	mk(v+"_small", 5000, "pending_payment")
	mk(v+"_big", 9000, "pending_payment")
	mk(v+"_draft", 1000, "draft")

	if err := s.UseIncludedCampaign(ctx, v+"_c1", v, v+"_big", 5000, 2, month); !errors.Is(err, ErrCampaignTooLarge) {
		t.Fatalf("big: %v", err)
	}
	if err := s.UseIncludedCampaign(ctx, v+"_c2", v, v+"_draft", 5000, 2, month); !errors.Is(err, ErrCampaignNotPayable) {
		t.Fatalf("draft: %v", err)
	}
	if err := s.UseIncludedCampaign(ctx, v+"_c3", v, v+"_small", 0, 2, month); !errors.Is(err, ErrCampaignTooLarge) {
		t.Fatalf("credits off for campaigns: %v", err)
	}
	if err := s.UseIncludedCampaign(ctx, v+"_c4", v, v+"_small", 5000, 2, month); err != nil {
		t.Fatal(err)
	}
	var status, ref string
	var paid *time.Time
	if err := s.Pool.QueryRow(ctx, `SELECT status, payment_ref, paid_at FROM ad_campaigns WHERE id=$1`, v+"_small").Scan(&status, &ref, &paid); err != nil {
		t.Fatal(err)
	}
	if status != "scheduled" || ref != "credit:"+v+"_c4" || paid == nil {
		t.Fatalf("campaign after credit: %s %s %v", status, ref, paid)
	}
	if err := s.UseIncludedCampaign(ctx, v+"_c5", v, v+"_small", 5000, 2, month); !errors.Is(err, ErrCampaignNotPayable) {
		t.Fatalf("second use: %v", err)
	}
	if n, _ := s.PromotionCreditsUsedSince(ctx, v, month); n != 1 {
		t.Fatalf("used = %d, want 1 (failed attempts must not count)", n)
	}
}

// Two paid boosts whose payments land at the same moment queue one after
// the other instead of running side by side.
func TestPaidBoostsPaidAtOnceQueue(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	v := promoVendor(t, s)
	if _, err := s.Pool.Exec(ctx, `INSERT INTO users (id, email, name, password_hash, role) VALUES ($1, $1 || '@example.invalid', 'P', '', 'vendor') ON CONFLICT DO NOTHING`, v+"_user"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, v+"_user") })
	const n = 4
	evs := make([]PurchaseEvent, n)
	ids := make([]string, n)
	for i := range n {
		b, err := s.CreatePendingBoost(ctx, fmt.Sprintf("%s_pb%d", v, i), v, "u", 7)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = b.ID
		p := Purchase{ID: fmt.Sprintf("%s_pur%d", v, i), UserID: v + "_user", Purpose: PurchaseVendorBoost, SubjectID: b.ID,
			Description: "boost", Gateway: "fake", AmountMinor: 150000, Currency: "LKR"}
		if err := s.CreatePurchase(ctx, p); err != nil {
			t.Fatal(err)
		}
		evs[i] = PurchaseEvent{OrderID: p.ID, Gateway: "fake", Status: "succeeded", AmountMinor: 150000, Currency: "LKR",
			GatewayPaymentID: fmt.Sprintf("%s_g%d", v, i)}
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.ApplyPurchaseEvent(ctx, evs[i])
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var overlaps int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM vendor_boosts a JOIN vendor_boosts b
		ON a.vendor_id = b.vendor_id AND a.id < b.id AND a.starts_at < b.ends_at AND b.starts_at < a.ends_at
		WHERE a.vendor_id = $1 AND a.status = 'active' AND b.status = 'active'`, v).Scan(&overlaps); err != nil {
		t.Fatal(err)
	}
	until, err := s.BoostedUntil(ctx, v)
	if err != nil || until == nil {
		t.Fatalf("boosted until: %v %v", until, err)
	}
	if overlaps != 0 || time.Until(*until) < time.Duration(n*7*24-1)*time.Hour {
		t.Fatalf("overlapping boosts = %d, boosted until %v: four paid weeks should run back to back", overlaps, until)
	}
}
