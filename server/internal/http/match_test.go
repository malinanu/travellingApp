package httpapi_test

// POST /api/v1/match and /admin/settings/matching against the real store
// (skips without a database, see mustConnect).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/holidays"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/taxonomy"
)

// Far from the places other tests make (Colombo), so only ours are near.
const mtLat, mtLng = 7.9400, 81.0000

func matchCall(t *testing.T, srv *httptest.Server, token, method, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	if body == nil {
		b = nil
	}
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func resultIDs(out map[string]any) []string {
	ids := []string{}
	rs, _ := out["results"].([]any)
	for _, r := range rs {
		m, _ := r.(map[string]any)
		ids = append(ids, m["placeId"].(string))
	}
	return ids
}

func resultByID(out map[string]any, id string) map[string]any {
	rs, _ := out["results"].([]any)
	for _, r := range rs {
		if m, _ := r.(map[string]any); m["placeId"] == id {
			return m
		}
	}
	return nil
}

func TestMatchEndpoint(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@mtest.dev"},
	}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	rained := false
	api.MatchRain = func(context.Context, float64, float64) bool { rained = true; return false }
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key='matching'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id='matching'`)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id LIKE 'ven_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendor_modes WHERE vendor_id LIKE 'ven_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM reviews WHERE place_id LIKE 'plc_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM user_match_profiles WHERE user_id LIKE 'usr_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_mtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id LIKE 'ven_mtest_%'`)
	}
	purge()
	t.Cleanup(purge)

	now := time.Now()
	// Tomorrow 19:00 in Sri Lanka: always ahead, more than an hour away (so
	// no weather lookup), and inside the week the endpoint allows.
	lt := now.In(taxonomy.Colombo()).AddDate(0, 0, 1)
	at := time.Date(lt.Year(), lt.Month(), lt.Day(), 19, 0, 0, 0, taxonomy.Colombo())
	// Not a Poya day, when the drinks-first bar below is filtered out.
	for holidays.IsPoyaDay(at) {
		at = at.AddDate(0, 0, 1)
	}

	// A: a vendor bar with a mode on every evening, 1 km north.
	ven := domain.Vendor{ID: "ven_mtest_a", Name: "Match Test Bar", Category: "bars", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: mtLat + 0.009, Lng: mtLng,
		Profile: json.RawMessage(`{"facts":["feat_ac"],"cuisines":["cui_bbq_grill"]}`)}
	must(t, store.UpsertVendor(ctx, ven))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mtest_a", Name: ven.Name, VendorID: &ven.ID,
		Data: json.RawMessage(`{"lat":7.949,"lng":81.0,"categoryId":"bars"}`)}))
	_, err := store.ReplaceVendorModes(ctx, ven.ID, []domain.VendorMode{{
		ID: "vmd_mtest_bar", Name: "Bar", Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
		Start: "17:00", End: "23:30", Occasions: []string{"occ_drinks", "occ_after_work", "occ_live_music"},
		Company: []string{"comp_friends"}, Energy: 3, Style: 3, Crowd: 3, VibeTags: []string{"vibe_social"},
		ModeFacts: []string{"feat_alcohol"}, SpendPerPersonLKR: 2500, BudgetTier: 2,
	}})
	must(t, err)
	startsAt, endsAt := at.Add(-time.Hour), at.Add(time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_mtest_hh", VendorID: ven.ID, Title: "Happy hour",
		Type: "Percentage", Value: "15% off", Status: domain.OfferLive, StartsAt: &startsAt, EndsAt: &endsAt}))

	// B: a vendor café whose only mode is in the morning: not a candidate.
	venB := domain.Vendor{ID: "ven_mtest_b", Name: "Match Test Café", Category: "coffee", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: mtLat + 0.005, Lng: mtLng}
	must(t, store.UpsertVendor(ctx, venB))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mtest_b", Name: venB.Name, VendorID: &venB.ID,
		Data: json.RawMessage(`{"lat":7.945,"lng":81.0,"categoryId":"coffee"}`)}))
	_, err = store.ReplaceVendorModes(ctx, venB.ID, []domain.VendorMode{{
		ID: "vmd_mtest_cafe", Name: "Café", Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
		Start: "07:00", End: "12:00", Occasions: []string{"occ_coffee"}, Company: []string{"comp_solo"},
		Energy: 2, Style: 2, Crowd: 2, VibeTags: []string{}, ModeFacts: []string{}, SpendPerPersonLKR: 1200, BudgetTier: 1,
	}})
	must(t, err)

	// C: an imported bar with no vendor, open: matched on the fallback.
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mtest_c", Name: "Imported Pub",
		Data: json.RawMessage(`{"lat":7.958,"lng":81.0,"categoryId":"bars","openNow":true}`)}))
	// D: an imported restaurant that is closed.
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mtest_d", Name: "Closed Kitchen",
		Data: json.RawMessage(`{"lat":7.941,"lng":81.0,"categoryId":"restaurants","openNow":false}`)}))
	// E: far away (40 km).
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mtest_e", Name: "Far Bar",
		Data: json.RawMessage(`{"lat":8.3,"lng":81.0,"categoryId":"bars","openNow":true}`)}))

	req := map[string]any{"lat": mtLat, "lng": mtLng, "at": at.Format(time.RFC3339), "occasion": "occ_drinks"}

	// Signed out: defaults profile.
	code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", req)
	if code != http.StatusOK {
		t.Fatalf("match: %d %v", code, out)
	}
	if out["profileUsed"] != "defaults" || out["fallbackModeName"] != "Opening hours" {
		t.Errorf("profileUsed/fallback: %v %v", out["profileUsed"], out["fallbackModeName"])
	}
	ids := resultIDs(out)
	if len(ids) != 2 || ids[0] != "plc_mtest_a" || ids[1] != "plc_mtest_c" {
		t.Fatalf("results = %v, want [plc_mtest_a plc_mtest_c]", ids)
	}
	if rained {
		t.Errorf("weather looked up for a time more than an hour away")
	}
	if out["radiusKm"] != 20.0 { // only 2 places pass, so R widened to the last step
		t.Errorf("radiusKm = %v", out["radiusKm"])
	}
	a := resultByID(out, "plc_mtest_a")
	mode, _ := a["mode"].(map[string]any)
	if mode["id"] != "vmd_mtest_bar" || mode["fallback"] == true {
		t.Errorf("A mode = %v", mode)
	}
	if deal, _ := a["deal"].(map[string]any); deal["id"] != "off_mtest_hh" || deal["percent"] != 15.0 {
		t.Errorf("A deal = %v", a["deal"])
	}
	if place, _ := a["place"].(map[string]any); place["name"] != "Match Test Bar" || place["distanceKm"] == nil {
		t.Errorf("A place = %v", a["place"])
	}
	if pct, _ := a["matchPercent"].(float64); pct < 1 || pct > 100 {
		t.Errorf("A matchPercent = %v", a["matchPercent"])
	}
	// Every card has a label and at least one reason chip.
	for _, id := range ids {
		r := resultByID(out, id)
		texts, _ := r["reasonTexts"].([]any)
		if r["label"] == "" || r["labelText"] == "" || len(texts) == 0 || len(texts) > 3 {
			t.Errorf("%s card: %v %v %v", id, r["label"], r["labelText"], r["reasonTexts"])
		}
	}
	if texts, _ := a["reasonTexts"].([]any); len(texts) == 0 || texts[0] != "15% off till 8 pm" {
		t.Errorf("A first reason = %v", a["reasonTexts"])
	}
	c := resultByID(out, "plc_mtest_c")
	if cm, _ := c["mode"].(map[string]any); cm["fallback"] != true || cm["name"] != "Opening hours" {
		t.Errorf("C mode = %v", c["mode"])
	}
	moment, _ := out["moment"].(map[string]any)
	if moment["selectedOccasion"] != "occ_drinks" || moment["timeBlock"] != "tb_evening" {
		t.Errorf("moment = %v", moment)
	}

	// Bad input.
	if code, _ := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", map[string]any{"lat": 7.9}); code != http.StatusBadRequest {
		t.Errorf("lat without lng: %d", code)
	}
	if code, _ := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", map[string]any{"at": "2020-01-01T10:00:00Z"}); code != http.StatusBadRequest {
		t.Errorf("time in the past: %d", code)
	}
	if code, _ := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", map[string]any{"energy": "loud"}); code != http.StatusBadRequest {
		t.Errorf("unknown energy: %d", code)
	}
	// A Just-now dietary need ("vegan tonight") reaches the moment on top of
	// the (default, empty) profile; a non-diet ID is dropped.
	dietReq := map[string]any{"lat": mtLat, "lng": mtLng, "at": at.Format(time.RFC3339), "occasion": "occ_drinks",
		"dietary": []string{"diet_vegan", "feat_ac"}, "energy": "quiet"}
	if code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", dietReq); code != http.StatusOK {
		t.Errorf("just-now dietary: %d %v", code, out)
	} else if m, _ := out["moment"].(map[string]any); !slices.Equal(anyStrings(m["dietary"]), []string{"diet_vegan"}) {
		t.Errorf("moment dietary = %v, want [diet_vegan]", m["dietary"])
	}
	// Must-haves pass only on facts the field team verified. A claims
	// feat_ac but nothing is verified yet; the imported pub can't be.
	mustReq := map[string]any{"lat": mtLat, "lng": mtLng, "at": at.Format(time.RFC3339), "occasion": "occ_drinks",
		"mustHave": []string{"feat_ac"}}
	if code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", mustReq); code != http.StatusOK || len(resultIDs(out)) != 0 {
		t.Errorf("unverified must-have: %d %v", code, resultIDs(out))
	}
	var askedVendors []string
	api.MatchVerifiedFacts = func(_ context.Context, ids []string) (map[string][]string, error) {
		askedVendors = ids
		return map[string][]string{"ven_mtest_a": {"feat_ac", "feat_parking"}}, nil
	}
	code, out = matchCall(t, srv, "", http.MethodPost, "/api/v1/match", mustReq)
	if ids := resultIDs(out); code != http.StatusOK || len(ids) != 1 || ids[0] != "plc_mtest_a" {
		t.Errorf("verified must-have: %d %v", code, ids)
	}
	if !slices.Contains(askedVendors, "ven_mtest_a") {
		t.Errorf("verified facts asked for %v", askedVendors)
	}
	if r, _ := resultByID(out, "plc_mtest_a")["reasons"].([]any); len(r) == 0 || r[0].(map[string]any)["kind"] != "must_have" {
		t.Errorf("must-have reason first: %v", r)
	}
	// feat_parking is verified but the vendor no longer claims it.
	mustReq["mustHave"] = []string{"feat_parking"}
	if code, out := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", mustReq); code != http.StatusOK || len(resultIDs(out)) != 0 {
		t.Errorf("verified, not claimed: %d %v", code, resultIDs(out))
	}
	api.MatchVerifiedFacts = nil

	// Now: weather is looked up.
	if code, _ := matchCall(t, srv, "", http.MethodPost, "/api/v1/match", map[string]any{"lat": mtLat, "lng": mtLng}); code != http.StatusOK || !rained {
		t.Errorf("match now: %d, rain looked up %v", code, rained)
	}

	// Signed in with a match profile.
	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_mtest_user", Email: "user@mtest.dev", Role: domain.RoleTraveller},
		{ID: "usr_mtest_super", Email: "super@mtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_mtest_admin", Email: "admin@mtest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	user := loginAs(t, srv, "user@mtest.dev", "testpass123")
	if code, got := matchCall(t, srv, user, http.MethodPut, "/me/match-profile", map[string]any{
		"answers": map[string]any{"home_area": "area_colombo_07", "budget_tier": 1}, "complete": true,
	}); code != http.StatusOK {
		t.Fatalf("PUT profile: %d %v", code, got)
	}
	code, out = matchCall(t, srv, user, http.MethodPost, "/api/v1/match", req)
	if code != http.StatusOK || out["profileUsed"] != "match_profile" {
		t.Fatalf("signed in: %d %v", code, out["profileUsed"])
	}
	if m, _ := out["moment"].(map[string]any); m["budgetTier"] != 1.0 {
		t.Errorf("budget tier from profile: %v", m["budgetTier"])
	}
	// A bad token is treated as signed out, not refused.
	if code, out := matchCall(t, srv, "not-a-token", http.MethodPost, "/api/v1/match", req); code != http.StatusOK || out["profileUsed"] != "defaults" {
		t.Errorf("bad token: %d %v", code, out["profileUsed"])
	}

	// Admin settings: everyone with settings.view reads, super-admins write.
	super := loginAs(t, srv, "super@mtest.dev", "testpass123")
	admin := loginAs(t, srv, "admin@mtest.dev", "testpass123")
	code, got := matchCall(t, srv, super, http.MethodGet, "/admin/settings/matching", nil)
	if code != http.StatusOK {
		t.Fatalf("GET settings: %d %v", code, got)
	}
	conf, _ := got["config"].(map[string]any)
	if w, _ := conf["weights"].(map[string]any); w["occasion"] != 0.35 || conf["stillOpenMinutes"] != 45.0 {
		t.Errorf("default config = %v", conf)
	}
	newCfg := map[string]any{
		"weights":       map[string]any{"occasion": 0, "vibe": 0, "distance": 0, "value": 0, "quality": 1},
		"weatherPoints": 5, "weatherEnabled": false, "radiusStepsKm": []float64{5, 10, 20},
		"minCandidates": 5, "stillOpenMinutes": 45, "roadFactor": 1.3, "maxResults": 10,
	}
	if code, _ := matchCall(t, srv, admin, http.MethodPut, "/admin/settings/matching", newCfg); code != http.StatusForbidden {
		t.Errorf("plain admin PUT: %d", code)
	}
	bad := map[string]any{"weights": map[string]any{"occasion": 0.9, "vibe": 0.9}, "radiusStepsKm": []float64{5}}
	if code, got := matchCall(t, srv, super, http.MethodPut, "/admin/settings/matching", bad); code != http.StatusBadRequest {
		t.Errorf("bad weights: %d %v", code, got)
	}
	// Give the imported pub three 5-star reviews, then put all the weight
	// on quality: the pub now ranks first, with no app release.
	for i, who := range []string{"usr_mtest_r1", "usr_mtest_r2", "usr_mtest_r3"} {
		_, err := store.Pool.Exec(ctx, `INSERT INTO reviews (id, place_id, traveller_id, rating) VALUES ($1, 'plc_mtest_c', $2, 5)`,
			"rev_mtest_"+string(rune('a'+i)), who)
		must(t, err)
	}
	if code, got := matchCall(t, srv, super, http.MethodPut, "/admin/settings/matching", newCfg); code != http.StatusOK {
		t.Fatalf("PUT settings: %d %v", code, got)
	}
	code, out = matchCall(t, srv, "", http.MethodPost, "/api/v1/match", req)
	if code != http.StatusOK {
		t.Fatalf("match after settings: %d", code)
	}
	if ids := resultIDs(out); len(ids) != 2 || ids[0] != "plc_mtest_c" {
		t.Errorf("with all weight on quality the reviewed pub should lead, got %v", ids)
	}
}

func anyStrings(v any) []string {
	out := []string{}
	l, _ := v.([]any)
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
