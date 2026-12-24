package httpapi

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/seed"
	"github.com/spotto/server/internal/store/postgres"
)

// fakeLooker answers lookups from a table; a ref it doesn't hold has no
// payments at the gateway.
type fakeLooker map[string]payments.LookupResult

func (f fakeLooker) LookupOrder(_ context.Context, ref string) (payments.LookupResult, error) {
	if r, ok := f[ref]; ok {
		return r, nil
	}
	return payments.LookupResult{Status: payments.LookupNotPaid, RawStatus: "NO_PAYMENTS"}, nil
}

func received(id string, amount int64) payments.LookupPayment {
	return payments.LookupPayment{GatewayPaymentID: id, Status: payments.LookupPaid, RawStatus: "RECEIVED", AmountMinor: amount, Currency: "LKR"}
}

// One pass over purchases, plan checkouts and late renewals, against a
// stand-in PayHere: it closes what was never paid, records what PayHere
// confirms where that only changes local state, flags the rest once, and
// leaves a gateway it can't reach as one flag.
func TestPaymentReconcilePass(t *testing.T) {
	store := connectTestStore(t)
	defer store.Close()
	ctx := context.Background()
	if _, err := store.EnsureVendorCategories(ctx, seed.InitialCategories); err != nil {
		t.Fatal(err)
	}
	cats, err := store.GetVendorCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	domain.InitVendorCategories(cats)

	sfx := newID("rc")
	now := time.Now()
	venA, venB, venC := "ven_a_"+sfx, "ven_b_"+sfx, "ven_c_"+sfx
	for _, id := range []string{venA, venB, venC} {
		if err := store.UpsertVendor(ctx, domain.Vendor{ID: id, Name: "Recon " + id, Category: "gyms", Status: domain.VendorApproved,
			Tier: "starter", Flags: []string{}, SubmittedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	purPaid, purUnpaid, purPayPal := "pur_paid_"+sfx, "pur_unpaid_"+sfx, "pur_pp_"+sfx
	ordA, ordB, ordC := "ord_a_"+sfx, "ord_b_"+sfx, "ord_c_"+sfx
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM payment_recon_flags WHERE subject_id LIKE '%' || $1 OR vendor_id LIKE '%' || $1 OR subject_id = 'paypal'`,
			`DELETE FROM purchases WHERE id LIKE '%' || $1`,
			`DELETE FROM payment_transactions WHERE order_id LIKE '%' || $1`,
			`DELETE FROM payment_orders WHERE order_id LIKE '%' || $1`,
			`DELETE FROM vendor_subscriptions WHERE vendor_id LIKE '%' || $1`,
			`DELETE FROM vendors WHERE id LIKE '%' || $1`,
		} {
			store.Pool.Exec(ctx, q, sfx)
		}
	})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := store.Pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old := now.Add(-10 * time.Hour)
	for _, p := range []struct{ id, gw, url string }{
		{purPaid, "payhere", ""}, {purUnpaid, "payhere", ""}, {purPayPal, "paypal", "https://www.sandbox.paypal.com/checkoutnow?token=PPX" + sfx},
	} {
		exec(`INSERT INTO purchases (id, purpose, subject_id, description, gateway, amount_minor, currency, status, checkout_url, created_at)
			VALUES ($1, 'ad_campaign', 'adc_none', 'Ad campaign', $2, 50000, 'LKR', 'created', $3, $4)`, p.id, p.gw, p.url, old)
	}
	// A purchase started a few minutes ago is still being paid for: untouched.
	purFresh := "pur_fresh_" + sfx
	exec(`INSERT INTO purchases (id, purpose, subject_id, description, gateway, amount_minor, currency, status, created_at)
		VALUES ($1, 'ad_campaign', 'adc_none', 'Ad campaign', 'payhere', 50000, 'LKR', 'created', now() - interval '5 minutes')`, purFresh)

	// Vendor A: a plan checkout whose notification never arrived.
	exec(`INSERT INTO payment_orders (order_id, kind, vendor_id, package_slug, billing_interval, amount_cents, currency, status, created_at)
		VALUES ($1, 'vendor_subscription', $2, 'growth', 'monthly', 290000, 'LKR', 'pending', $3)`, ordA, venA, old)
	// Vendors B and C: plans that ended three days ago with no renewal.
	for _, v := range []struct{ ven, ord, sub string }{{venB, ordB, "SUB_B" + sfx}, {venC, ordC, "SUB_C" + sfx}} {
		exec(`INSERT INTO payment_orders (order_id, kind, vendor_id, package_slug, billing_interval, amount_cents, currency, status, created_at)
			VALUES ($1, 'vendor_subscription', $2, 'growth', 'monthly', 290000, 'LKR', 'paid', now() - interval '33 days')`, v.ord, v.ven)
		exec(`INSERT INTO vendor_subscriptions (vendor_id, package_slug, billing_interval, status, amount, currency, provider,
				payhere_subscription_id, current_period_end)
			VALUES ($1, 'growth', 'monthly', 'active', 2900, 'LKR', 'payhere', $2, now() - interval '3 days')`, v.ven, v.sub)
		exec(`INSERT INTO payment_transactions (id, vendor_id, amount_cents, currency, status, description, provider,
				provider_payment_id, order_id, status_code, kind)
			VALUES ($1, $2, 290000, 'LKR', 'succeeded', 'Growth', 'payhere', $3, $4, 2, 'vendor_subscription')`,
			"tx_"+v.ord, v.ven, "PH1_"+v.ord, v.ord)
	}

	ph := fakeLooker{
		purPaid: {Status: payments.LookupPaid, Payments: []payments.LookupPayment{received("PHP_"+sfx, 50000)}},
		ordA:    {Status: payments.LookupPaid, Payments: []payments.LookupPayment{received("PHA_"+sfx, 290000)}},
		ordB:    {Status: payments.LookupPaid, Payments: []payments.LookupPayment{received("PH1_"+ordB, 290000), received("PH2_"+ordB, 290000)}},
		ordC:    {Status: payments.LookupPaid, Payments: []payments.LookupPayment{received("PH1_"+ordC, 290000)}},
	}
	srv := New(store, auth.NewTokens("test-secret-"+t.Name()), config.Config{})
	r := &paymentReconciler{s: srv, cfg: defaultReconConfig(), now: time.Now,
		lookup: func(gw string) (payments.StatusLooker, error) {
			if gw == "payhere" {
				return ph, nil
			}
			return nil, errNoLooker
		}}
	if _, err := r.Run(ctx); err != nil {
		t.Fatalf("run: %v", err)
	}

	status := func(table, col, id string) string {
		t.Helper()
		var s string
		if err := store.Pool.QueryRow(ctx, `SELECT status FROM `+table+` WHERE `+col+` = $1`, id).Scan(&s); err != nil {
			t.Fatalf("%s %s: %v", table, id, err)
		}
		return s
	}
	if s := status("purchases", "id", purPaid); s != "paid" {
		t.Errorf("purchase PayHere confirmed: %s, want paid", s)
	}
	if s := status("purchases", "id", purUnpaid); s != "failed" {
		t.Errorf("purchase with nothing paid: %s, want failed", s)
	}
	if s := status("purchases", "id", purPayPal); s != "created" {
		t.Errorf("purchase at a gateway that can't be checked must be left alone: %s", s)
	}
	if s := status("purchases", "id", purFresh); s != "created" {
		t.Errorf("a fresh checkout must be left alone: %s", s)
	}
	if s := status("payment_orders", "order_id", ordA); s != "paid" {
		t.Errorf("plan checkout PayHere confirmed: %s, want paid", s)
	}
	subA, err := store.VendorSubscription(ctx, venA)
	if err != nil || subA.Status != domain.SubActive || subA.PackageSlug != "growth" || subA.CurrentPeriodEnd == nil || !subA.CurrentPeriodEnd.After(now) {
		t.Errorf("vendor A plan: %+v, %v", subA, err)
	}
	subB, _ := store.VendorSubscription(ctx, venB)
	if subB.CurrentPeriodEnd == nil || !subB.CurrentPeriodEnd.After(now.AddDate(0, 0, 25)) {
		t.Errorf("vendor B renewal should extend the plan, period end %v", subB.CurrentPeriodEnd)
	}
	if subB.PayHereSubscriptionID == nil || *subB.PayHereSubscriptionID != "SUB_B"+sfx {
		t.Errorf("vendor B keeps its PayHere subscription: %v", subB.PayHereSubscriptionID)
	}
	if ok, _ := store.BillingPaymentRecorded(ctx, "PH2_"+ordB); !ok {
		t.Error("vendor B's renewal payment should be in the billing ledger")
	}
	subC, _ := store.VendorSubscription(ctx, venC)
	if subC.CurrentPeriodEnd == nil || subC.CurrentPeriodEnd.After(now) {
		t.Errorf("vendor C has no renewal and must not be extended: %v", subC.CurrentPeriodEnd)
	}

	byKey := func() map[string]postgres.ReconFlag {
		list, err := store.ReconFlags(ctx, now.Add(-time.Hour), 500)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]postgres.ReconFlag{}
		for _, f := range list {
			out[f.SubjectID+"/"+f.Problem] = f
		}
		return out
	}
	flags := byKey()
	if f, ok := flags[venC+"/"+reconRenewalMissing]; !ok || f.ResolvedAt != nil || f.Action == "" || f.VendorName == "" {
		t.Errorf("vendor C should have an open renewal flag: %+v", f)
	}
	for _, id := range []string{purPaid, ordA, venB} {
		if f, ok := flags[id+"/"+reconFixedPaid]; !ok || f.ResolvedAt == nil || f.ResolvedBy != "system" {
			t.Errorf("%s: want a fix record, got %+v", id, f)
		}
	}
	if f, ok := flags["paypal/"+reconLookupUnavailable]; !ok || f.ResolvedAt != nil {
		t.Errorf("PayPal couldn't be checked: want one open gateway flag, got %+v", f)
	}
	if _, ok := flags[purUnpaid+"/"+reconFixedPaid]; ok {
		t.Error("closing an unpaid checkout isn't a payment fix")
	}

	// A second pass finds the same and opens nothing new.
	st, err := r.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Applied != 0 {
		t.Errorf("second pass applied %d payments again", st.Applied)
	}
	var open int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM payment_recon_flags WHERE resolved_at IS NULL AND (subject_id = $1 OR subject_id = 'paypal')`, venC).Scan(&open)
	if open != 2 {
		t.Errorf("want the two open flags kept once each, got %d", open)
	}

	// Once vendor C renews, its flag closes by itself.
	exec(`UPDATE vendor_subscriptions SET current_period_end = now() + interval '30 days' WHERE vendor_id = $1`, venC)
	if _, err := store.ClearSettledReconFlags(ctx); err != nil {
		t.Fatal(err)
	}
	if f := byKey()[venC+"/"+reconRenewalMissing]; f.ResolvedAt == nil {
		t.Error("vendor C's flag should close once the plan renewed")
	}

	// An admin resolves a flag once.
	gw := byKey()["paypal/"+reconLookupUnavailable]
	if err := store.ResolveReconFlag(ctx, gw.ID, "admin", "checked by hand"); err != nil {
		t.Fatal(err)
	}
	if err := store.ResolveReconFlag(ctx, gw.ID, "admin", "again"); !errors.Is(err, postgres.ErrNotFound) {
		t.Errorf("resolving twice: %v", err)
	}
}
