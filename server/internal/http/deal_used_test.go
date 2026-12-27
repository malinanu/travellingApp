package httpapi_test

// Deals 4/8: later the same day, "Did you use this deal?". Asked once per
// coupon, even when staff scanned it; inside the post-visit card when the
// visit gets one (one prompt, not two); the answer is the customer's word,
// kept apart from the staff scan: it never blocks the discount and never
// counts as a scanned visit; vendors get it as its own number.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestDealUsedDueAt(t *testing.T) {
	ask := domain.DealUsedAsk{Delay: 2 * time.Hour, MaxWait: 4 * time.Hour}
	claimed := time.Date(2026, 12, 27, 14, 10, 0, 0, time.UTC)
	at := func(h, m int) *time.Time { t := time.Date(2026, 12, 27, h, m, 0, 0, time.UTC); return &t }
	cases := []struct {
		name    string
		expires *time.Time
		want    time.Time
	}{
		{"window ends after the delay: at the window's end", at(17, 0), *at(17, 0)},
		{"window ends before the delay: after the delay", at(15, 0), *at(16, 10)},
		{"long window: capped at the max wait", at(23, 59), *at(18, 10)},
		{"no end: max wait", nil, *at(18, 10)},
	}
	for _, c := range cases {
		if got := ask.DueAt(claimed, c.expires); !got.Equal(c.want) {
			t.Errorf("%s: DueAt = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDealUsedQuestion(t *testing.T) {
	t.Setenv("DEAL_USED_ASK_DELAY_MINUTES", "120")
	t.Setenv("DEAL_USED_ASK_MAX_WAIT_MINUTES", "240")
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	const (
		vendorID = "ven_deal4_test"
		placeID  = "plc_deal4_test"
		offerID  = "off_deal4_test"
	)
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM post_visit_feedback WHERE user_id LIKE 'usr_deal4_%'`,
			`DELETE FROM deal_scans WHERE vendor_id = 'ven_deal4_test'`,
			`DELETE FROM engine_events WHERE user_id LIKE 'usr_deal4_%'`,
			`DELETE FROM booking_offers WHERE booking_id LIKE 'bkg_deal4_%'`,
			`DELETE FROM claims WHERE vendor_id = 'ven_deal4_test'`,
			`DELETE FROM bookings WHERE id LIKE 'bkg_deal4_%'`,
			`DELETE FROM bookable_services WHERE id = 'svc_deal4_test'`,
			`DELETE FROM offers WHERE vendor_id = 'ven_deal4_test'`,
			`DELETE FROM places WHERE id = 'plc_deal4_test'`,
			`DELETE FROM users WHERE id LIKE 'usr_deal4_%'`,
			`DELETE FROM vendors WHERE id = 'ven_deal4_test'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	now := time.Now()
	vid := vendorID
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Deal Four Cafe", Category: "gyms",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: "Deal Four Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	startT, endT := now.Add(-48*time.Hour), now.Add(24*time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: offerID, VendorID: vendorID, Title: "Free dessert", Type: "Freebie",
		Value: "Free dessert", Status: domain.OfferLive, StartsAt: &startT, EndsAt: &endT, Limit: 50}))

	issue := func(u domain.User) string {
		t.Helper()
		u.CreatedAt = now
		must(t, store.CreateUser(ctx, u))
		tk, err := tokens.Issue(u)
		must(t, err)
		return tk
	}
	staffTk := issue(domain.User{ID: "usr_deal4_staff", Name: "Nimal", Email: "deal4staff@edgecase.test",
		Role: domain.RoleVendor, VendorID: &vid, VendorRole: domain.VendorRoleStaff})
	n := 0
	traveller := func() (id, tk string) {
		n++
		id = fmt.Sprintf("usr_deal4_t%d", n)
		return id, issue(domain.User{ID: id, Email: fmt.Sprintf("deal4t%d@edgecase.test", n), Role: domain.RoleTraveller})
	}
	off := offerID
	coupon := func(id, user string, status domain.ClaimStatus, claimedAgo time.Duration, expires *time.Time, redeemedAgo *time.Duration) {
		t.Helper()
		c := domain.Claim{ID: id, Code: "SPOTTO-" + id[len(id)-4:], PlaceID: placeID, OfferID: &off, OfferLabel: "Free dessert",
			VendorID: &vid, TravellerID: user, Status: status, ClaimedAt: now.Add(-claimedAgo), ExpiresAt: expires,
			Token: "DEAL-TOK" + strings.ToUpper(id[len(id)-4:])}
		if redeemedAgo != nil {
			at := now.Add(-*redeemedAgo)
			c.RedeemedAt = &at
		}
		must(t, store.CreateClaim(ctx, c))
	}
	pendingChecks := func(tk string) []domain.PendingDealCheck {
		t.Helper()
		var out []domain.PendingDealCheck
		if st := doReqJSON(t, srv, http.MethodGet, "/me/deal-checks/pending", tk, nil, &out); st != http.StatusOK {
			t.Fatalf("pending deal checks: %d", st)
		}
		return out
	}
	ids := func(list []domain.PendingDealCheck) []string {
		var out []string
		for _, p := range list {
			out = append(out, p.ClaimID)
		}
		return out
	}
	answer := func(tk, claimID string, used *bool) int {
		t.Helper()
		body := map[string]any{"claimId": claimID}
		path := "/me/deal-checks/dismiss"
		if used != nil {
			body["used"] = *used
			path = "/me/deal-checks"
		}
		return doReq(t, srv, http.MethodPost, path, tk, body)
	}
	customer := func(id string) (used *bool, asked bool) {
		t.Helper()
		var at *time.Time
		must(t, store.Pool.QueryRow(ctx, `SELECT confirmed_by_customer, customer_asked_at FROM claims WHERE id=$1`, id).Scan(&used, &at))
		return used, at != nil
	}
	yes, no := true, false
	hours := func(h float64) time.Duration { return time.Duration(h * float64(time.Hour)) }
	future := func(d time.Duration) *time.Time { t := now.Add(d); return &t }

	t.Run("asked later the same day, once per coupon, whatever the answer", func(t *testing.T) {
		uid, tk := traveller()
		coupon("clm_deal4_a001", uid, domain.ClaimClaimed, hours(2.5), nil, nil)        // no window end: waits for the 4h cap
		coupon("clm_deal4_a002", uid, domain.ClaimClaimed, hours(1), nil, nil)          // too soon
		coupon("clm_deal4_a003", uid, domain.ClaimExpired, hours(3), future(-hours(1)), nil) // window ended: due
		coupon("clm_deal4_a004", uid, domain.ClaimClaimed, hours(5), future(hours(20)), nil) // long window: due at 4h
		coupon("clm_deal4_a005", uid, domain.ClaimClaimed, hours(2.5), future(hours(1)), nil) // window still open: wait
		coupon("clm_deal4_a006", uid, domain.ClaimStatus("void"), hours(5), nil, nil)             // void: never
		coupon("clm_deal4_a007", uid, domain.ClaimClaimed, 16*24*time.Hour, nil, nil)   // too old
		got := ids(pendingChecks(tk))
		want := []string{"clm_deal4_a003", "clm_deal4_a004"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("pending = %v, want %v (newest claim first)", got, want)
		}
		if st := answer(tk, "clm_deal4_a003", &no); st != http.StatusOK {
			t.Fatalf("answer: %d", st)
		}
		if st := answer(tk, "clm_deal4_a003", &yes); st != http.StatusConflict {
			t.Fatalf("second answer: %d, want 409 (asked once)", st)
		}
		if used, asked := customer("clm_deal4_a003"); used == nil || *used || !asked {
			t.Fatalf("stored answer = %v asked=%v, want the first answer (no)", used, asked)
		}
		// Closing it counts as asked too.
		if st := answer(tk, "clm_deal4_a004", nil); st != http.StatusOK {
			t.Fatalf("dismiss: %d", st)
		}
		if used, asked := customer("clm_deal4_a004"); used != nil || !asked {
			t.Fatalf("dismissed = %v asked=%v, want no answer but asked", used, asked)
		}
		if got := pendingChecks(tk); len(got) != 0 {
			t.Fatalf("after answering: %v, want none", ids(got))
		}
		// Someone else can't answer for this traveller's coupon.
		_, otherTk := traveller()
		if st := answer(otherTk, "clm_deal4_a001", &yes); st != http.StatusNotFound {
			t.Fatalf("other traveller's answer: %d, want 404", st)
		}
	})

	t.Run("a scanned coupon is asked inside the post-visit card: one prompt", func(t *testing.T) {
		uid, tk := traveller()
		scanned := hours(2)
		coupon("clm_deal4_b001", uid, domain.ClaimRedeemed, hours(3), nil, &scanned)
		if got := pendingChecks(tk); len(got) != 0 {
			t.Fatalf("standalone = %v, want none: the card asks it", ids(got))
		}
		var cards []domain.PendingVisitFeedback
		doReqJSON(t, srv, http.MethodGet, "/me/visit-feedback/pending", tk, nil, &cards)
		if len(cards) != 1 || cards[0].VisitRef != "clm_deal4_b001" || cards[0].DealClaimID != "clm_deal4_b001" || cards[0].DealLabel != "Free dessert" {
			t.Fatalf("card = %+v, want the visit with the deal question", cards)
		}
		st := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tk, map[string]any{"visitKind": "claim", "visitRef": "clm_deal4_b001",
			"vibeAnswer": "as_expected", "wouldReturn": true, "dealUsed": true})
		if st != http.StatusCreated {
			t.Fatalf("card answer: %d", st)
		}
		if used, asked := customer("clm_deal4_b001"); used == nil || !*used || !asked {
			t.Fatalf("deal answer from the card = %v asked=%v", used, asked)
		}
		if got := pendingChecks(tk); len(got) != 0 {
			t.Fatalf("after the card: %v, want none (asked once)", ids(got))
		}
	})

	t.Run("a dismissed card closes the deal question too", func(t *testing.T) {
		uid, tk := traveller()
		scanned := hours(2)
		coupon("clm_deal4_c001", uid, domain.ClaimRedeemed, hours(3), nil, &scanned)
		if st := doReq(t, srv, http.MethodPost, "/me/visit-feedback/dismiss", tk,
			map[string]any{"visitKind": "claim", "visitRef": "clm_deal4_c001"}); st != http.StatusOK {
			t.Fatalf("dismiss card: %d", st)
		}
		if used, asked := customer("clm_deal4_c001"); used != nil || !asked {
			t.Fatalf("after closing the card: %v asked=%v", used, asked)
		}
		if got := pendingChecks(tk); len(got) != 0 {
			t.Fatalf("standalone after closing the card: %v", ids(got))
		}
	})

	t.Run("a booking's coupon is asked on the booking's card", func(t *testing.T) {
		uid, tk := traveller()
		_, err := store.Pool.Exec(ctx, `INSERT INTO bookable_services (id, vendor_id, type, name) VALUES ('svc_deal4_test', $1, 'table', 'Table')`, vendorID)
		must(t, err)
		start := now.Add(-3 * time.Hour)
		_, err = store.Pool.Exec(ctx, `INSERT INTO bookings (id, code, vendor_id, service_id, type, place_id, traveller_id, start_at, end_at, status)
			VALUES ('bkg_deal4_d001', 'BOOK-D001', $1, 'svc_deal4_test', 'table', $2, $3, $4, $5, 'confirmed')`,
			vendorID, placeID, uid, start, start.Add(time.Hour))
		must(t, err)
		coupon("clm_deal4_d001", uid, domain.ClaimClaimed, hours(30), nil, nil)
		_, err = store.Pool.Exec(ctx, `INSERT INTO booking_offers (booking_id, offer_id, claim_id) VALUES ('bkg_deal4_d001', $1, 'clm_deal4_d001')`, offerID)
		must(t, err)
		if got := pendingChecks(tk); len(got) != 0 {
			t.Fatalf("standalone = %v, want none: the booking's card asks it", ids(got))
		}
		var cards []domain.PendingVisitFeedback
		doReqJSON(t, srv, http.MethodGet, "/me/visit-feedback/pending", tk, nil, &cards)
		if len(cards) != 1 || cards[0].VisitKind != "booking" || cards[0].DealClaimID != "clm_deal4_d001" {
			t.Fatalf("booking card = %+v, want the deal question", cards)
		}
		st := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tk, map[string]any{"visitKind": "booking", "visitRef": "bkg_deal4_d001",
			"vibeAnswer": "livelier", "wouldReturn": true, "dealUsed": false})
		if st != http.StatusCreated {
			t.Fatalf("booking card answer: %d", st)
		}
		if used, _ := customer("clm_deal4_d001"); used == nil || *used {
			t.Fatalf("booking deal answer = %v, want no", used)
		}
	})

	t.Run("the answer never blocks the discount and never counts as a scanned visit", func(t *testing.T) {
		uid, tk := traveller()
		coupon("clm_deal4_e001", uid, domain.ClaimClaimed, hours(5), nil, nil)
		coupon("clm_deal4_e002", uid, domain.ClaimClaimed, hours(5), nil, nil)
		before, err := store.ScannedVisits(ctx, vendorID, now.Add(-24*time.Hour), now.Add(time.Hour))
		must(t, err)
		// Saying "yes" isn't a visit; saying "no" doesn't stop staff scanning.
		if st := answer(tk, "clm_deal4_e001", &yes); st != http.StatusOK {
			t.Fatalf("answer yes: %d", st)
		}
		if st := answer(tk, "clm_deal4_e002", &no); st != http.StatusOK {
			t.Fatalf("answer no: %d", st)
		}
		mid, err := store.ScannedVisits(ctx, vendorID, now.Add(-24*time.Hour), now.Add(time.Hour))
		must(t, err)
		if mid != before {
			t.Fatalf("scanned visits %d -> %d after customer answers, want unchanged", before, mid)
		}
		for _, id := range []string{"clm_deal4_e001", "clm_deal4_e002"} {
			if got := validate(t, srv, staffTk, "DEAL-TOK"+strings.ToUpper(id[len(id)-4:])); got["result"] != "valid" {
				t.Fatalf("scan after the customer answered (%s): %v, want valid", id, got)
			}
		}
		after, err := store.ScannedVisits(ctx, vendorID, now.Add(-24*time.Hour), now.Add(time.Hour))
		must(t, err)
		if after != before+2 {
			t.Fatalf("scanned visits = %d, want %d (staff scans only)", after, before+2)
		}
		// The answer stays its own number for the vendor.
		counts, err := store.DealUsedCounts(ctx, vendorID, now.Add(-24*time.Hour), now.Add(time.Hour))
		must(t, err)
		if counts.UsedYes < 1 || counts.UsedNo < 1 {
			t.Fatalf("customer answers = %+v", counts)
		}
		o, err := store.OfferByID(ctx, offerID)
		must(t, err)
		if o.CustomerUsed != counts.UsedYes {
			t.Fatalf("offer customerUsed = %d, want %d", o.CustomerUsed, counts.UsedYes)
		}
	})

	t.Run("with the switch off, nothing is asked", func(t *testing.T) {
		uid, tk := traveller()
		coupon("clm_deal4_f001", uid, domain.ClaimClaimed, hours(5), nil, nil)
		scanned := hours(2)
		coupon("clm_deal4_f002", uid, domain.ClaimRedeemed, hours(3), nil, &scanned)
		before, err := store.GetAppConfig(ctx)
		must(t, err)
		off := before
		off.Flags = map[string]bool{}
		for k, v := range before.Flags {
			off.Flags[k] = v
		}
		off.Flags[domain.FlagDealUsedQuestion] = false
		must(t, store.SaveAppConfig(ctx, off))
		t.Cleanup(func() { _ = store.SaveAppConfig(ctx, before) })
		// A fresh server, so the app-config cache doesn't hide the change.
		srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
		defer srv.Close()
		var none []domain.PendingDealCheck
		doReqJSON(t, srv, http.MethodGet, "/me/deal-checks/pending", tk, nil, &none)
		if len(none) != 0 {
			t.Fatalf("pending with the switch off: %v", ids(none))
		}
		var cards []domain.PendingVisitFeedback
		doReqJSON(t, srv, http.MethodGet, "/me/visit-feedback/pending", tk, nil, &cards)
		if len(cards) != 1 || cards[0].DealClaimID != "" {
			t.Fatalf("card with the switch off = %+v, want no deal question", cards)
		}
	})
}
