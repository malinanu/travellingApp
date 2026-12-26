package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/holidays"
	httpapi "github.com/spotto/server/internal/http"
)

// TestEngineEvents covers the core engine event log: app events stored
// with user, vendor, mode and time; server-side events (drawer opens,
// directions, saves, post-visit answers); the "Usage analytics" opt-out;
// and the inputs of vibe correction and the quality score.
func TestEngineEvents(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vendor := domain.Vendor{ID: "ven_eng_test", Name: "Engine Café", Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: now}
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM engine_events WHERE user_id LIKE 'usr_eng_%'`,
			`DELETE FROM place_events WHERE place_id = 'plc_eng_test'`,
			`DELETE FROM saved_places WHERE user_id LIKE 'usr_eng_%'`,
			`DELETE FROM post_visit_feedback WHERE vendor_id = 'ven_eng_test' OR user_id LIKE 'usr_eng_%'`,
			`DELETE FROM claims WHERE id LIKE 'clm_eng_%'`,
			`DELETE FROM vendor_modes WHERE vendor_id = 'ven_eng_test'`,
			`DELETE FROM places WHERE id = 'plc_eng_test'`,
			`DELETE FROM users WHERE id LIKE 'usr_eng_%'`,
			`DELETE FROM vendors WHERE id = 'ven_eng_test'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	must(t, store.UpsertVendor(ctx, vendor))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_eng_test", Name: "Engine Café", VendorID: &vendor.ID,
		Data: []byte(`{"category":"cafe","tags":["cafe"]}`)}))
	// One mode on all week, from 04:00 to 03:59 the next day.
	_, err := store.Pool.Exec(ctx, `INSERT INTO vendor_modes (id, vendor_id, name, days, start_time, end_time, occasions, company, energy, spend_per_person_lkr, budget_tier)
		VALUES ('vm_eng_all', $1, 'All day', '{mon,tue,wed,thu,fri,sat,sun}', '04:00', '03:59', '{occ_drinks}', '{comp_friends}', 3, 2000, 2)`, vendor.ID)
	must(t, err)
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_eng_on", Email: "on@engtest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_eng_off", Email: "off@engtest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	onTok := loginAs(t, srv, "on@engtest.dev", "testpass123")
	offTok := loginAs(t, srv, "off@engtest.dev", "testpass123")
	if code := doReqJSON(t, srv, http.MethodPut, "/me/privacy", offTok, map[string]any{"usageAnalytics": false}, nil); code != http.StatusOK {
		t.Fatalf("privacy: %d", code)
	}

	// Noon in Sri Lanka today (or yesterday, if it isn't noon yet), well
	// inside the mode.
	col := now.In(domain.ColomboTZ)
	noon := time.Date(col.Year(), col.Month(), col.Day(), 12, 0, 0, 0, domain.ColomboTZ)
	if noon.After(now) {
		noon = noon.AddDate(0, 0, -1)
	}
	at := noon.UTC().Format(time.RFC3339)

	type row struct {
		Kind, Place, Mode string
		Vendor            *string
		Pct               *int
		Data              map[string]any
	}
	rows := func(user string) []row {
		t.Helper()
		rs, err := store.Pool.Query(ctx, `SELECT kind, place_id, vendor_id, COALESCE(mode_id, ''), match_percent, data
			FROM engine_events WHERE user_id = $1 ORDER BY id`, user)
		must(t, err)
		defer rs.Close()
		var out []row
		for rs.Next() {
			var r row
			var raw []byte
			must(t, rs.Scan(&r.Kind, &r.Place, &r.Vendor, &r.Mode, &r.Pct, &raw))
			_ = json.Unmarshal(raw, &r.Data)
			out = append(out, r)
		}
		return out
	}

	long := strings.Repeat("quiet rooftop with a view ", 30)
	batch := map[string]any{"events": []map[string]any{
		{"kind": "impression", "placeId": "plc_eng_test", "matchPercent": 87, "at": at, "data": map[string]any{"occasion": "occ_drinks"}},
		{"kind": "chip_change", "at": at, "data": map[string]any{"from": "coffee_work", "to": "drinks_friends"}},
		{"kind": "something_else_query", "at": at, "data": map[string]any{"text": long, "parsed": map[string]any{"tags": []string{"quiet"}}}},
		{"kind": "save", "placeId": "plc_eng_test", "at": at},        // server-only kind
		{"kind": "open_vendor", "placeId": "plc_eng_test", "at": at}, // server-only kind
		{"kind": "impression", "placeId": "plc_nope", "at": at},      // unknown place
		{"kind": "impression", "at": at},                              // no place
		{"kind": "prompt_shown", "at": now.Add(-30 * 24 * time.Hour)}, // too old
		{"kind": "nonsense", "placeId": "plc_eng_test"},               // unknown kind
	}}
	var res struct {
		Accepted int `json:"accepted"`
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/me/engine-events", onTok, batch, &res); code != http.StatusOK || res.Accepted != 3 {
		t.Fatalf("post: status %d, accepted %d; want 200 and 3", code, res.Accepted)
	}
	got := rows("usr_eng_on")
	if len(got) != 3 {
		t.Fatalf("rows = %+v", got)
	}
	imp := got[0]
	if imp.Kind != "impression" || imp.Place != "plc_eng_test" || imp.Vendor == nil || *imp.Vendor != vendor.ID ||
		imp.Mode != "vm_eng_all" || imp.Pct == nil || *imp.Pct != 87 || imp.Data["occasion"] != "occ_drinks" {
		t.Errorf("impression row = %+v (vendor %v, pct %v)", imp, imp.Vendor, imp.Pct)
	}
	if got[1].Kind != "chip_change" || got[1].Data["from"] != "coffee_work" || got[1].Data["to"] != "drinks_friends" || got[1].Vendor != nil {
		t.Errorf("chip row = %+v", got[1])
	}
	if text, _ := got[2].Data["text"].(string); len([]rune(text)) != 300 || got[2].Data["parsed"] == nil {
		t.Errorf("query row text %d chars, parsed %v; want 300 and kept", len([]rune(text)), got[2].Data["parsed"])
	}

	// Usage analytics off: nothing is kept.
	if code := doReqJSON(t, srv, http.MethodPost, "/me/engine-events", offTok, batch, &res); code != http.StatusOK || res.Accepted != 0 {
		t.Errorf("opted out: status %d, accepted %d; want 200 and 0", code, res.Accepted)
	}
	if n := len(rows("usr_eng_off")); n != 0 {
		t.Errorf("opted-out user has %d rows", n)
	}

	// Too many in one request.
	big := make([]map[string]any, 101)
	for i := range big {
		big[i] = map[string]any{"kind": "prompt_shown"}
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/me/engine-events", onTok, map[string]any{"events": big}, nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("101 events: status %d, want 413", code)
	}

	// Drawer opens and directions from the vendor analytics batch, and a
	// save, are logged by the server.
	place := map[string]any{"events": []map[string]any{
		{"placeId": "plc_eng_test", "kind": "profile_view", "source": "map", "at": at},
		{"placeId": "plc_eng_test", "kind": "directions", "source": "drawer", "at": at},
		{"placeId": "plc_eng_test", "kind": "impression", "source": "map", "at": at},
	}}
	if code := doReqJSON(t, srv, http.MethodPost, "/analytics/events", onTok, place, nil); code != http.StatusOK {
		t.Fatalf("analytics events: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/me/saved-places", onTok, map[string]any{"placeId": "plc_eng_test"}, nil); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("save: %d", code)
	}
	got = rows("usr_eng_on")
	kinds := []string{}
	for _, r := range got[3:] {
		kinds = append(kinds, r.Kind)
		if r.Vendor == nil || *r.Vendor != vendor.ID || r.Place != "plc_eng_test" {
			t.Errorf("%s row without place/vendor: %+v", r.Kind, r)
		}
	}
	if strings.Join(kinds, ",") != "open_vendor,directions_tap,save" {
		t.Errorf("server-side kinds = %v", kinds)
	}

	// Answering the post-visit card logs feedback_submitted, and the answer
	// is filed under the mode that was on at the visit.
	redeemed := now.Add(-2 * time.Hour)
	must(t, store.CreateClaim(ctx, domain.Claim{ID: "clm_eng_0001", Code: "SPOTTO-E001", PlaceID: "plc_eng_test", VendorID: &vendor.ID,
		TravellerID: "usr_eng_on", Status: domain.ClaimRedeemed, ClaimedAt: now.Add(-3 * time.Hour), RedeemedAt: &redeemed}))
	if code := doReqJSON(t, srv, http.MethodPost, "/me/visit-feedback", onTok, map[string]any{
		"visitKind": "claim", "visitRef": "clm_eng_0001", "vibeAnswer": "livelier", "wouldReturn": true, "rating": 5,
	}, nil); code != http.StatusCreated {
		t.Fatalf("answer: %d", code)
	}
	got = rows("usr_eng_on")
	last := got[len(got)-1]
	if last.Kind != "feedback_submitted" || last.Data["vibe"] != "livelier" || last.Data["rating"] != float64(5) || last.Mode != "vm_eng_all" {
		t.Errorf("feedback row = %+v", last)
	}
	var mode string
	must(t, store.Pool.QueryRow(ctx, `SELECT COALESCE(mode_id, '') FROM post_visit_feedback WHERE visit_ref = 'clm_eng_0001'`).Scan(&mode))
	if mode != "vm_eng_all" {
		t.Errorf("feedback mode = %q, want the mode on at the visit", mode)
	}

	// Vibe correction reads answers per mode; card stars feed matching's
	// quality inputs.
	stats, err := store.GuestVibeStats(ctx, []string{vendor.ID})
	must(t, err)
	if st := stats[vendor.ID]["vm_eng_all"]; st.Answers != 1 || st.Sum != 1 {
		t.Errorf("guest vibe stats = %+v", stats)
	}
	ratings, err := store.PlaceRatingStats(ctx, []string{"plc_eng_test"})
	must(t, err)
	if r := ratings["plc_eng_test"]; r.Count != 1 || r.Sum != 5 {
		t.Errorf("rating stats = %+v, want the card's 5 stars", r)
	}

	// Turning usage analytics off deletes what was logged.
	if code := doReqJSON(t, srv, http.MethodPut, "/me/privacy", onTok, map[string]any{"usageAnalytics": false}, nil); code != http.StatusOK {
		t.Fatalf("privacy off: %d", code)
	}
	if n := len(rows("usr_eng_on")); n != 0 {
		t.Errorf("after opting out %d rows remain", n)
	}
}

// TestGuestVibeCorrectsMatching: from 10 post-visit answers a mode is
// matched on the guest-corrected energy (50/50), from 30 on 30/70.
func TestGuestVibeCorrectsMatching(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	api.MatchRain = func(context.Context, float64, float64) bool { return false }
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='matching'`)
		store.Pool.Exec(ctx, `DELETE FROM post_visit_feedback WHERE vendor_id = 'ven_gvt_a'`)
		store.Pool.Exec(ctx, `DELETE FROM vendor_modes WHERE vendor_id = 'ven_gvt_a'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id = 'plc_gvt_a'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = 'usr_gvt_guest'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id = 'ven_gvt_a'`)
	}
	purge()
	t.Cleanup(purge)

	now := time.Now()
	const lat, lng = 8.7100, 80.2100 // away from other tests' places
	ven := domain.Vendor{ID: "ven_gvt_a", Name: "Guest Vibe Bar", Category: "bars", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: lat, Lng: lng}
	must(t, store.UpsertVendor(ctx, ven))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_gvt_a", Name: ven.Name, VendorID: &ven.ID,
		Data: json.RawMessage(`{"lat":8.71,"lng":80.21,"categoryId":"bars"}`)}))
	_, err := store.ReplaceVendorModes(ctx, ven.ID, []domain.VendorMode{{
		ID: "vmd_gvt_bar", Name: "Bar", Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
		Start: "17:00", End: "23:30", Occasions: []string{"occ_drinks"}, Company: []string{"comp_friends"},
		Energy: 3, Style: 3, Crowd: 3, VibeTags: []string{}, ModeFacts: []string{}, SpendPerPersonLKR: 2500, BudgetTier: 2,
	}})
	must(t, err)
	pw, _ := auth.HashPassword("testpass123")
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_gvt_guest", Email: "guest@gvttest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	answers := 0
	addLivelier := func(n int) {
		for range n {
			answers++
			_, err := store.Pool.Exec(ctx, `INSERT INTO post_visit_feedback (id, user_id, place_id, vendor_id, mode_id, visit_kind, visit_ref, visit_time, vibe_answer, would_return, answered_at)
				VALUES ($1, 'usr_gvt_guest', 'plc_gvt_a', 'ven_gvt_a', 'vmd_gvt_bar', 'claim', $1, now(), 'livelier', true, now())`,
				"pvf_gvt_"+strings.Repeat("x", answers))
			must(t, err)
		}
	}

	lt := now.In(domain.ColomboTZ).AddDate(0, 0, 1)
	at := time.Date(lt.Year(), lt.Month(), lt.Day(), 19, 0, 0, 0, domain.ColomboTZ)
	for holidays.IsPoyaDay(at) {
		at = at.AddDate(0, 0, 1)
	}
	energy := func() float64 {
		t.Helper()
		code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/match",
			map[string]any{"lat": lat, "lng": lng, "at": at.Format(time.RFC3339), "occasion": "occ_drinks"})
		r := resultByID(out, "plc_gvt_a")
		if code != http.StatusOK || r == nil {
			t.Fatalf("match: %d %v", code, out)
		}
		mode, _ := r["mode"].(map[string]any)
		e, _ := mode["energy"].(float64)
		return e
	}

	addLivelier(9)
	if e := energy(); e != 3 {
		t.Errorf("9 answers: energy %v, want the vendor's 3", e)
	}
	addLivelier(1)
	if e := energy(); e != 3.5 {
		t.Errorf("10 answers: energy %v, want 3.5", e)
	}
	addLivelier(20)
	if e := energy(); e < 3.699 || e > 3.701 {
		t.Errorf("30 answers: energy %v, want 3.7", e)
	}
}
