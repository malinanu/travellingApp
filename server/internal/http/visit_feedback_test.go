package httpapi_test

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

// TestVisitFeedback covers the post-visit card's API: which visits are
// pending (a redeemed QR code or a started reservation, 1 hour to 14 days
// old), answering, dismissing, asking at most once per visit, the vendor's
// guest-vibe summary, and card stars counting in the place's rating.
func TestVisitFeedback(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendor := domain.Vendor{ID: "ven_pvf_test", Name: "Feedback Café", Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: now}
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM post_visit_feedback WHERE vendor_id = 'ven_pvf_test' OR user_id LIKE 'usr_pvf_%'`,
			`DELETE FROM reviews WHERE place_id = 'plc_pvf_test'`,
			`DELETE FROM claims WHERE id LIKE 'clm_pvf_%'`,
			`DELETE FROM bookings WHERE id LIKE 'bkg_pvf_%'`,
			`DELETE FROM bookable_services WHERE id = 'svc_pvf_test'`,
			`DELETE FROM places WHERE id = 'plc_pvf_test'`,
			`DELETE FROM users WHERE id LIKE 'usr_pvf_%'`,
			`DELETE FROM vendors WHERE id = 'ven_pvf_test'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	must(t, store.UpsertVendor(ctx, vendor))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_pvf_test", Name: "Feedback Café", VendorID: &vendor.ID,
		Data: []byte(`{"category":"cafe","tags":["cafe","quiet"]}`)}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pvf_traveller", Email: "traveller@pvftest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pvf_other", Email: "other@pvftest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pvf_admin", Email: "admin@pvftest.dev", PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: now}))
	grantAllAdmin(t, store, "usr_pvf_admin")
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pvf_owner", Email: "owner@pvftest.dev", PasswordHash: pw, Role: domain.RoleVendor, VendorID: &vendor.ID, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))

	at := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	claim := func(id, user string, status domain.ClaimStatus, redeemed *time.Time) {
		must(t, store.CreateClaim(ctx, domain.Claim{ID: id, Code: "SPOTTO-" + id[len(id)-4:], PlaceID: "plc_pvf_test",
			VendorID: &vendor.ID, TravellerID: user, Status: status, ClaimedAt: now.Add(-15 * 24 * time.Hour), RedeemedAt: redeemed}))
	}
	claim("clm_pvf_ok01", "usr_pvf_traveller", domain.ClaimRedeemed, at(2*time.Hour))     // pending
	claim("clm_pvf_new2", "usr_pvf_traveller", domain.ClaimRedeemed, at(20*time.Minute))  // too recent
	claim("clm_pvf_old3", "usr_pvf_traveller", domain.ClaimRedeemed, at(20*24*time.Hour)) // too old
	claim("clm_pvf_unr4", "usr_pvf_traveller", domain.ClaimClaimed, nil)                  // never redeemed
	claim("clm_pvf_oth5", "usr_pvf_other", domain.ClaimRedeemed, at(3*time.Hour))         // someone else's

	_, err := store.Pool.Exec(ctx, `INSERT INTO bookable_services (id, vendor_id, type, name) VALUES ('svc_pvf_test', $1, 'table', 'Table')`, vendor.ID)
	must(t, err)
	booking := func(id, status string, start time.Time) {
		_, err := store.Pool.Exec(ctx, `INSERT INTO bookings (id, code, vendor_id, service_id, type, place_id, traveller_id, start_at, end_at, status)
			VALUES ($1, $2, $3, 'svc_pvf_test', 'table', '', 'usr_pvf_traveller', $4, $5, $6)`,
			id, "BOOK-"+id[len(id)-4:], vendor.ID, start, start.Add(time.Hour), status)
		must(t, err)
	}
	booking("bkg_pvf_ok01", "confirmed", now.Add(-3*time.Hour)) // pending, place found through the vendor
	booking("bkg_pvf_can2", "cancelled", now.Add(-3*time.Hour)) // not a visit
	booking("bkg_pvf_fut3", "confirmed", now.Add(2*time.Hour))  // hasn't happened

	tok := loginAs(t, srv, "traveller@pvftest.dev", "testpass123")
	otherTok := loginAs(t, srv, "other@pvftest.dev", "testpass123")
	ownerTok := loginAs(t, srv, "owner@pvftest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@pvftest.dev", "testpass123")

	pending := func(token string) []domain.PendingVisitFeedback {
		t.Helper()
		var out []domain.PendingVisitFeedback
		if code := doReqJSON(t, srv, http.MethodGet, "/me/visit-feedback/pending", token, nil, &out); code != http.StatusOK {
			t.Fatalf("pending: status %d", code)
		}
		return out
	}

	got := pending(tok)
	if len(got) != 2 {
		t.Fatalf("pending = %+v, want the redeemed claim and the started booking", got)
	}
	// Newest visit first: the claim (2 h ago) before the booking (3 h ago).
	if got[0].VisitKind != "claim" || got[0].VisitRef != "clm_pvf_ok01" || got[1].VisitKind != "booking" || got[1].VisitRef != "bkg_pvf_ok01" {
		t.Fatalf("pending order/content = %+v", got)
	}
	if got[1].PlaceID != "plc_pvf_test" || got[1].Name != "Feedback Café" {
		t.Errorf("booking with no place id should resolve the vendor's place, got %+v", got[1])
	}
	if len(got[0].Tags) != 2 || got[0].Tags[0] != "cafe" {
		t.Errorf("tags = %v, want the place's tags", got[0].Tags)
	}

	yes, no := true, false
	five := 5

	t.Run("validation", func(t *testing.T) {
		cases := []map[string]any{
			{"visitKind": "claim", "visitRef": "clm_pvf_ok01", "vibeAnswer": "loud", "wouldReturn": true},
			{"visitKind": "claim", "visitRef": "clm_pvf_ok01", "vibeAnswer": "quieter"},
			{"visitKind": "claim", "visitRef": "clm_pvf_ok01", "vibeAnswer": "quieter", "wouldReturn": true, "rating": 6},
			{"visitKind": "visit", "visitRef": "clm_pvf_ok01", "vibeAnswer": "quieter", "wouldReturn": true},
		}
		for _, body := range cases {
			if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tok, body); code != http.StatusBadRequest {
				t.Errorf("%v: status %d, want 400", body, code)
			}
		}
	})

	t.Run("visits that can't be asked about", func(t *testing.T) {
		for _, ref := range []string{"clm_pvf_new2", "clm_pvf_old3", "clm_pvf_unr4", "clm_pvf_oth5"} {
			body := map[string]any{"visitKind": "claim", "visitRef": ref, "vibeAnswer": "as_expected", "wouldReturn": true}
			if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tok, body); code != http.StatusNotFound {
				t.Errorf("%s: status %d, want 404", ref, code)
			}
		}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback/dismiss", tok, map[string]any{"visitKind": "booking", "visitRef": "bkg_pvf_fut3"}); code != http.StatusNotFound {
			t.Errorf("future booking dismiss: status %d, want 404", code)
		}
	})

	t.Run("answer once per visit", func(t *testing.T) {
		body := map[string]any{"visitKind": "claim", "visitRef": "clm_pvf_ok01", "vibeAnswer": "livelier", "wouldReturn": yes, "rating": five, "modeId": "bar"}
		var saved domain.VisitFeedback
		if code := doReqJSON(t, srv, http.MethodPost, "/me/visit-feedback", tok, body, &saved); code != http.StatusCreated {
			t.Fatalf("answer: status %d", code)
		}
		if saved.PlaceID != "plc_pvf_test" || saved.VendorID == nil || *saved.VendorID != vendor.ID || saved.Rating == nil || *saved.Rating != 5 {
			t.Errorf("saved = %+v", saved)
		}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tok, body); code != http.StatusConflict {
			t.Errorf("second answer: status %d, want 409", code)
		}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback/dismiss", tok, map[string]any{"visitKind": "claim", "visitRef": "clm_pvf_ok01"}); code != http.StatusConflict {
			t.Errorf("dismiss after answer: status %d, want 409", code)
		}
		if p := pending(tok); len(p) != 1 || p[0].VisitRef != "bkg_pvf_ok01" {
			t.Errorf("pending after answer = %+v, want only the booking", p)
		}
	})

	t.Run("dismiss once per visit", func(t *testing.T) {
		ref := map[string]any{"visitKind": "booking", "visitRef": "bkg_pvf_ok01"}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback/dismiss", tok, ref); code != http.StatusOK {
			t.Fatalf("dismiss: status %d", code)
		}
		if p := pending(tok); len(p) != 0 {
			t.Errorf("pending after dismiss = %+v, want none", p)
		}
		answer := map[string]any{"visitKind": "booking", "visitRef": "bkg_pvf_ok01", "vibeAnswer": "quieter", "wouldReturn": no}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback", tok, answer); code != http.StatusConflict {
			t.Errorf("answer after dismiss: status %d, want 409", code)
		}
	})

	t.Run("other traveller sees only their own", func(t *testing.T) {
		p := pending(otherTok)
		if len(p) != 1 || p[0].VisitRef != "clm_pvf_oth5" {
			t.Fatalf("other pending = %+v", p)
		}
		body := map[string]any{"visitKind": "claim", "visitRef": "clm_pvf_oth5", "vibeAnswer": "quieter", "wouldReturn": no, "rating": 2}
		if code := doReq(t, srv, http.MethodPost, "/me/visit-feedback", otherTok, body); code != http.StatusCreated {
			t.Fatalf("other answer: status %d", code)
		}
	})

	t.Run("vendor summary", func(t *testing.T) {
		var sm struct {
			domain.VibeFeedbackSummary
			MinAnswers int                          `json:"minAnswers"`
			Modes      []domain.VibeFeedbackSummary `json:"modes"`
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/vendor/vibe-feedback", ownerTok, nil, &sm); code != http.StatusOK {
			t.Fatalf("vendor summary: status %d", code)
		}
		// One livelier (+1) and one quieter (-1): shift 0; one dismissal.
		if sm.Answers != 2 || sm.Livelier != 1 || sm.Quieter != 1 || sm.EnergyShift != 0 || sm.Dismissed != 1 {
			t.Errorf("summary = %+v", sm.VibeFeedbackSummary)
		}
		if sm.GuestEnergyReady || sm.MinAnswers != 10 {
			t.Errorf("guest energy should wait for 10 answers: %+v", sm)
		}
		if sm.WouldReturnYes != 1 || sm.WouldReturnNo != 1 || sm.Ratings != 2 || sm.AvgRating != 3.5 {
			t.Errorf("returns/ratings = %+v", sm.VibeFeedbackSummary)
		}
		if len(sm.Modes) != 1 || sm.Modes[0].ModeID != "bar" || sm.Modes[0].EnergyShift != 1 {
			t.Errorf("modes = %+v", sm.Modes)
		}
		if code := doReq(t, srv, http.MethodGet, "/vendor/vibe-feedback", tok, nil); code != http.StatusForbidden {
			t.Errorf("traveller reading vendor summary: status %d, want 403", code)
		}
	})

	t.Run("card stars count in the place rating", func(t *testing.T) {
		must(t, store.UpsertReview(ctx, domain.Review{ID: "rev_pvf_1", PlaceID: "plc_pvf_test", VendorID: &vendor.ID,
			TravellerID: "usr_pvf_traveller", Rating: 5, CreatedAt: now}))
		var place map[string]any
		if code := doReqJSON(t, srv, http.MethodGet, "/places/plc_pvf_test", tok, nil, &place); code != http.StatusOK {
			t.Fatalf("place: status %d", code)
		}
		g, _ := place["guestRating"].(map[string]any)
		// Review 5 + card stars 5 and 2 = 3 ratings, average 4.0.
		if g == nil || g["count"] != float64(3) || g["avg"] != float64(4) {
			t.Fatalf("guestRating = %v", place["guestRating"])
		}
		want := domain.RatingQuality(12, 3)
		if q, _ := g["quality"].(float64); q < want-0.001 || q > want+0.001 {
			t.Errorf("quality = %v, want %v", g["quality"], want)
		}
		var list []map[string]any
		doReqJSON(t, srv, http.MethodGet, "/places", tok, nil, &list)
		found := false
		for _, p := range list {
			if p["id"] == "plc_pvf_test" {
				found = true
				if g, _ := p["guestRating"].(map[string]any); g == nil || g["count"] != float64(3) {
					t.Errorf("/places guestRating = %v", p["guestRating"])
				}
			}
		}
		if !found {
			t.Error("place missing from /places")
		}
		var reviews []domain.Review
		doReqJSON(t, srv, http.MethodGet, "/places/plc_pvf_test/reviews", tok, nil, &reviews)
		if len(reviews) != 1 {
			t.Errorf("reviews = %d, want 1: card ratings must not become text reviews", len(reviews))
		}
	})
	t.Run("admin feedback list", func(t *testing.T) {
		var out struct {
			Answers int                    `json:"answers"`
			Recent  []domain.VisitFeedback `json:"recent"`
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/vendors/"+vendor.ID+"/feedback", adminTok, nil, &out); code != http.StatusOK {
			t.Fatalf("admin feedback: status %d", code)
		}
		if out.Answers != 2 || len(out.Recent) != 2 {
			t.Errorf("admin feedback = %+v", out)
		}
		if code := doReq(t, srv, http.MethodGet, "/admin/vendors/"+vendor.ID+"/feedback", tok, nil); code != http.StatusForbidden {
			t.Errorf("traveller reading admin feedback: status %d, want 403", code)
		}
	})

	t.Run("flag off stops asking", func(t *testing.T) {
		claim("clm_pvf_flg6", "usr_pvf_traveller", domain.ClaimRedeemed, at(2*time.Hour))
		if p := pending(tok); len(p) != 1 {
			t.Fatalf("pending before switch-off = %+v", p)
		}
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
		// A fresh server, so the 15 s app-config cache doesn't hide the change.
		srv2 := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
		defer srv2.Close()
		var out []domain.PendingVisitFeedback
		if code := doReqJSON(t, srv2, http.MethodGet, "/me/visit-feedback/pending", tok, nil, &out); code != http.StatusOK || len(out) != 0 {
			t.Errorf("pending with flag off: status %d, %d items, want none", code, len(out))
		}
		body := map[string]any{"visitKind": "claim", "visitRef": "clm_pvf_flg6", "vibeAnswer": "as_expected", "wouldReturn": true}
		if code := doReq(t, srv2, http.MethodPost, "/me/visit-feedback", tok, body); code != http.StatusServiceUnavailable {
			t.Errorf("answer with flag off: status %d, want 503", code)
		}
	})
}
