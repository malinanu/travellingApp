package httpapi_test

// Core engine 8/9: the "How was …?" push about two hours after a visit (a
// staff-scanned deal code or a reservation that started), once per visit,
// never for one already answered or closed, never in quiet hours or with
// the post-visit card switched off.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestPostVisitPush(t *testing.T) {
	t.Setenv("POST_VISIT_PUSH_DELAY_MINUTES", "")
	t.Setenv("POST_VISIT_PUSH_MAX_LATE_MINUTES", "")
	t.Setenv("POST_VISIT_PUSH_QUIET_HOURS", "")
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM post_visit_pushes WHERE user_id LIKE 'usr_pvp_%'`,
			`DELETE FROM post_visit_feedback WHERE user_id LIKE 'usr_pvp_%'`,
			`DELETE FROM engine_events WHERE user_id LIKE 'usr_pvp_%'`,
			`DELETE FROM booking_offers WHERE booking_id LIKE 'bkg_pvp_%'`,
			`DELETE FROM claims WHERE vendor_id = 'ven_pvp_test'`,
			`DELETE FROM bookings WHERE id LIKE 'bkg_pvp_%'`,
			`DELETE FROM bookable_services WHERE id = 'svc_pvp_test'`,
			`DELETE FROM offers WHERE vendor_id = 'ven_pvp_test'`,
			`DELETE FROM places WHERE id = 'plc_pvp_test'`,
			`DELETE FROM users WHERE id LIKE 'usr_pvp_%'`,
			`DELETE FROM vendors WHERE id = 'ven_pvp_test'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	// 14:00 in Sri Lanka yesterday: outside the default quiet hours, and in
	// the past so the card endpoints see the visits.
	col := time.Now().In(domain.ColomboTZ)
	now := time.Date(col.Year(), col.Month(), col.Day()-1, 14, 0, 0, 0, domain.ColomboTZ)
	vid := "ven_pvp_test"
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vid, Name: "Push Cafe", Category: "gyms", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_pvp_test", Name: "Push Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pvp_a", Email: "pvpa@edgecase.test", Role: domain.RoleTraveller, CreatedAt: now.Add(-48 * time.Hour)}))
	tk, err := tokens.Issue(domain.User{ID: "usr_pvp_a", Email: "pvpa@edgecase.test", Role: domain.RoleTraveller})
	must(t, err)

	redeemed := func(id string, ago time.Duration) {
		t.Helper()
		at := now.Add(-ago)
		must(t, store.CreateClaim(ctx, domain.Claim{ID: id, Code: "SPOTTO-" + id[len(id)-4:], PlaceID: "plc_pvp_test", VendorID: &vid,
			TravellerID: "usr_pvp_a", Status: domain.ClaimRedeemed, ClaimedAt: at.Add(-time.Hour), RedeemedAt: &at}))
	}
	redeemed("clm_pvp_a001", 150*time.Minute) // due
	redeemed("clm_pvp_a002", time.Hour)       // not yet
	redeemed("clm_pvp_a003", 20*time.Hour)    // too late for a push (the card still asks)
	redeemed("clm_pvp_a004", 3*time.Hour)     // answered below
	_, err = store.Pool.Exec(ctx, `INSERT INTO bookable_services (id, vendor_id, type, name) VALUES ('svc_pvp_test', $1, 'table', 'Table')`, vid)
	must(t, err)
	start := now.Add(-3 * time.Hour)
	_, err = store.Pool.Exec(ctx, `INSERT INTO bookings (id, code, vendor_id, service_id, type, place_id, traveller_id, start_at, end_at, status)
		VALUES ('bkg_pvp_b001', 'BOOK-P001', $1, 'svc_pvp_test', 'table', 'plc_pvp_test', 'usr_pvp_a', $2, $3, 'confirmed')`,
		vid, start, start.Add(time.Hour))
	must(t, err)
	// The booking's deal code is the booking's visit, not one of its own.
	redeemed("clm_pvp_a005", 150*time.Minute)
	st, en := now.Add(-48*time.Hour), now.Add(48*time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_pvp_test", VendorID: vid, Title: "Free tea", Type: "Freebie", Value: "Free tea",
		Status: domain.OfferLive, StartsAt: &st, EndsAt: &en, Limit: 50}))
	_, err = store.Pool.Exec(ctx, `INSERT INTO booking_offers (booking_id, offer_id, claim_id) VALUES ('bkg_pvp_b001', 'off_pvp_test', 'clm_pvp_a005')`)
	must(t, err)
	if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback/dismiss", tk,
		map[string]any{"visitKind": "claim", "visitRef": "clm_pvp_a004"}); code != http.StatusOK {
		t.Fatalf("close card: %d", code)
	}

	pushed := func() map[string]bool {
		t.Helper()
		rows, err := store.Pool.Query(ctx, `SELECT visit_kind || ':' || visit_ref FROM post_visit_pushes WHERE user_id = 'usr_pvp_a'`)
		must(t, err)
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var k string
			must(t, rows.Scan(&k))
			out[k] = true
		}
		return out
	}

	// Quiet hours (default 21:30-08:00): nothing goes out.
	if n, err := api.RunPostVisitPush(ctx, now.Add(9*time.Hour)); err != nil || n != 0 {
		t.Fatalf("at 23:00: %d, %v; want none", n, err)
	}

	n, err := api.RunPostVisitPush(ctx, now)
	must(t, err)
	got := pushed()
	if n != 2 || !got["claim:clm_pvp_a001"] || !got["booking:bkg_pvp_b001"] || len(got) != 2 {
		t.Fatalf("pushes = %d %v; want clm_pvp_a001 and bkg_pvp_b001", n, got)
	}
	// Once per visit.
	if n, err := api.RunPostVisitPush(ctx, now.Add(10*time.Minute)); err != nil || n != 0 {
		t.Errorf("second pass: %d, %v; want none", n, err)
	}
	// The visit that wasn't due yet goes out once it is.
	if n, err := api.RunPostVisitPush(ctx, now.Add(70*time.Minute)); err != nil || n != 1 || !pushed()["claim:clm_pvp_a002"] {
		t.Errorf("later pass: %d, %v, %v; want clm_pvp_a002", n, err, pushed())
	}

	// The delay is settable.
	redeemed("clm_pvp_a006", 100*time.Minute)
	t.Setenv("POST_VISIT_PUSH_DELAY_MINUTES", "180")
	if n, _ := api.RunPostVisitPush(ctx, now); n != 0 {
		t.Errorf("with a 3h delay: %d pushes, want none", n)
	}
	t.Setenv("POST_VISIT_PUSH_DELAY_MINUTES", "90")

	// With the post-visit card switched off, no push.
	before, err := store.GetAppConfig(ctx)
	must(t, err)
	off := before
	off.Flags = map[string]bool{}
	for k, v := range before.Flags {
		off.Flags[k] = v
	}
	off.Flags[domain.FlagPostVisitFeedback] = false
	must(t, store.SaveAppConfig(ctx, off))
	t.Cleanup(func() { _ = store.SaveAppConfig(ctx, before) })
	fresh := httpapi.New(store, tokens, cfg) // no app-config cache
	if n, err := fresh.RunPostVisitPush(ctx, now); err != nil || n != 0 {
		t.Errorf("switch off: %d, %v; want none", n, err)
	}
	must(t, store.SaveAppConfig(ctx, before))
	fresh = httpapi.New(store, tokens, cfg)
	if n, err := fresh.RunPostVisitPush(ctx, now); err != nil || n != 1 || !pushed()["claim:clm_pvp_a006"] {
		t.Errorf("switch back on with a 90 min delay: %d, %v, %v", n, err, pushed())
	}
}
