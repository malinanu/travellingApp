package httpapi_test

// Discovery merchandising (discovery.go): the permission gate, create /
// edit / hide / show / reorder / delete, what GET /api/v1/discovery then
// serves (dates, areas, ETag) and the audit trail. Real Postgres; skips
// without one.

import (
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
	httpapi "github.com/spotto/server/internal/http"
)

type discoveryAdminItem struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Moment   string   `json:"moment"`
	Hidden   bool     `json:"hidden"`
	BuiltIn  bool     `json:"builtIn"`
	Edited   bool     `json:"edited"`
	Status   string   `json:"status"`
	Areas    []string `json:"areas"`
	StartsOn string   `json:"startsOn"`
}

type discoveryAdminPayload struct {
	Today       string                          `json:"today"`
	Slots       map[string][]discoveryAdminItem `json:"slots"`
	PlanMoments []struct{ ID string }           `json:"planMoments"`
	Areas       []struct{ ID string }           `json:"areas"`
}

type discoveryPublicItem struct {
	Key          string                       `json:"key"`
	Label        string                       `json:"label"`
	StartsOn     string                       `json:"startsOn"`
	Areas        []struct{ ID string }        `json:"areas"`
	Translations map[string]map[string]string `json:"translations"`
	BuiltIn      bool                         `json:"builtIn"`
	Edited       bool                         `json:"edited"`
}

type discoveryPublicPayload struct {
	Today string                           `json:"today"`
	Slots map[string][]discoveryPublicItem `json:"slots"`
}

func adminKeys(items []discoveryAdminItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Key
	}
	return out
}

func TestAdminDiscovery(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@dsctest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM discovery_items WHERE item_key LIKE 'zz_dsc%' OR item_key IN ('tips','explore','audio_guides','stories','itineraries','sigiriya','galle','kandy','ella')`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='discovery_item'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_dsctest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_dsctest_super", Email: "super@dsctest.dev", Role: domain.RoleAdmin},
		{ID: "usr_dsctest_admin", Email: "admin@dsctest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@dsctest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@dsctest.dev", "testpass123")

	if code := doReqJSON(t, srv, http.MethodGet, "/admin/discovery", adminTok, nil, nil); code != http.StatusForbidden {
		t.Errorf("admin without content.view: want 403, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/todays_plan", adminTok, map[string]any{"label": "ZZ nope"}, nil); code != http.StatusForbidden {
		t.Errorf("admin without content.publish: want 403, got %d", code)
	}

	var p discoveryAdminPayload
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/discovery", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("GET: %d", code)
	}
	if len(p.Slots["todays_plan"]) < 6 || len(p.PlanMoments) != 6 || len(p.Areas) == 0 {
		t.Fatalf("payload: %d plan items, %d moments, %d areas", len(p.Slots["todays_plan"]), len(p.PlanMoments), len(p.Areas))
	}
	today := p.Today

	// A Kandy-only plan for today that reuses "explore", and one scheduled
	// for next year.
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/todays_plan", superTok, map[string]any{
		"key": "zz_dsc_poya", "label": "Poya day temples", "icon": "temple", "moment": "explore",
		"startsOn": today, "endsOn": today, "areas": []string{"area_kandy"},
		"translations": map[string]any{"si": map[string]string{"label": "පොහොය දින පන්සල්"}},
	}, &p); code != http.StatusOK {
		t.Fatalf("create: %d", code)
	}
	if got := p.Slots["todays_plan"][0]; got.Key != "zz_dsc_poya" || got.Status != "live" || got.BuiltIn {
		t.Errorf("new item first and live: %+v", got)
	}
	next := time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/todays_plan", superTok, map[string]any{
		"key": "zz_dsc_later", "label": "Later", "query": "later things", "startsOn": next,
	}, &p); code != http.StatusOK {
		t.Fatalf("create later: %d", code)
	}
	if got := p.Slots["todays_plan"][0]; got.Key != "zz_dsc_later" || got.Status != "scheduled" {
		t.Errorf("scheduled item: %+v", got)
	}
	for name, body := range map[string]map[string]any{
		"duplicate": {"key": "zz_dsc_poya", "label": "Again"},
		"bad area":  {"key": "zz_dsc_bad", "label": "Bad", "areas": []string{"area_atlantis"}},
		"bad icon":  {"key": "zz_dsc_bad", "label": "Bad", "icon": "rocket"},
		"bad dates": {"key": "zz_dsc_bad", "label": "Bad", "startsOn": "2027-02-02", "endsOn": "2027-02-01"},
	} {
		want := http.StatusBadRequest
		if name == "duplicate" {
			want = http.StatusConflict
		}
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/todays_plan", superTok, body, nil); code != want {
			t.Errorf("%s: want %d, got %d", name, want, code)
		}
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/nope", superTok, map[string]any{"label": "X"}, nil); code != http.StatusNotFound {
		t.Errorf("unknown slot: want 404, got %d", code)
	}

	// Relabel a built-in plan: its matching stays.
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/discovery/todays_plan/explore", superTok, map[string]any{
		"label": "Sights", "moment": "coffee_work",
	}, &p); code != http.StatusOK {
		t.Fatalf("edit built-in: %d", code)
	}
	for _, it := range p.Slots["todays_plan"] {
		if it.Key == "explore" && (it.Label != "Sights" || it.Moment != "explore" || !it.Edited) {
			t.Errorf("edited built-in: %+v", it)
		}
	}
	// Hide a quick search; built-ins can't be deleted.
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/discovery/search_suggestion/tips/hide", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("hide: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodDelete, "/admin/discovery/search_suggestion/tips", superTok, nil, nil); code != http.StatusBadRequest {
		t.Errorf("delete built-in: want 400, got %d", code)
	}

	served := func(etag string) (int, string, discoveryPublicPayload) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/discovery", nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		var doc discoveryPublicPayload
		if res.StatusCode == http.StatusOK {
			must(t, json.NewDecoder(res.Body).Decode(&doc))
		}
		return res.StatusCode, res.Header.Get("ETag"), doc
	}
	code, etag, doc := served("")
	if code != http.StatusOK || etag == "" || doc.Today != today {
		t.Fatalf("GET /api/v1/discovery: %d etag %q today %q", code, etag, doc.Today)
	}
	plan := doc.Slots["todays_plan"]
	// Next year is beyond the look-ahead: not served yet.
	if slices.ContainsFunc(plan, func(x discoveryPublicItem) bool { return x.Key == "zz_dsc_later" }) {
		t.Error("an item starting next year should not be served yet")
	}
	if len(plan) == 0 || plan[0].Key != "zz_dsc_poya" || len(plan[0].Areas) != 1 || plan[0].Areas[0].ID != "area_kandy" || plan[0].Translations["si"]["label"] == "" {
		t.Errorf("poya served first with its area and translation: %+v", plan[0])
	}
	for _, it := range doc.Slots["search_suggestion"] {
		if it.Key == "tips" {
			t.Error("hidden quick search served")
		}
	}
	if code, _, _ := served(etag); code != http.StatusNotModified {
		t.Errorf("conditional GET: want 304, got %d", code)
	}

	// Reorder: a stale list is refused; a full one sticks.
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/discovery", superTok, nil, &p); code != http.StatusOK {
		t.Fatal(code)
	}
	keys := adminKeys(p.Slots["todays_plan"])
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/discovery/todays_plan/order", superTok, map[string]any{"keys": keys[1:]}, nil); code != http.StatusConflict {
		t.Errorf("stale reorder: want 409, got %d", code)
	}
	slices.Reverse(keys)
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/discovery/todays_plan/order", superTok, map[string]any{"keys": keys}, &p); code != http.StatusOK {
		t.Fatalf("reorder: %d", code)
	}
	if got := adminKeys(p.Slots["todays_plan"]); !slices.Equal(got, keys) {
		t.Errorf("order: %v, want %v", got, keys)
	}
	// The public list changes with it.
	if code, etag2, _ := served(etag); code != http.StatusOK || etag2 == etag {
		t.Errorf("after reorder: %d, etag changed %v", code, etag2 != etag)
	}

	// Delete an added item.
	if code := doReqJSON(t, srv, http.MethodDelete, "/admin/discovery/todays_plan/zz_dsc_later", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if slices.Contains(adminKeys(p.Slots["todays_plan"]), "zz_dsc_later") {
		t.Error("deleted item still listed")
	}

	var n int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='discovery_item'`).Scan(&n))
	if n < 6 {
		t.Errorf("audit log: %d discovery entries, want at least 6", n)
	}
}
