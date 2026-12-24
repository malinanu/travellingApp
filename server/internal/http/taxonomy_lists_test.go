package httpapi_test

// Admin editor for vibe tags and interest chips (taxonomy_lists.go): the
// permission gate, create / edit / hide / show / reorder, what
// GET /api/v1/taxonomy then serves, and the audit trail. Real Postgres;
// skips without one.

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
	"github.com/spotto/server/internal/taxonomy"
)

type taxonomyListsPayload struct {
	VibeTags      []taxonomy.ListItem  `json:"vibeTags"`
	InterestChips []taxonomy.ListItem  `json:"interestChips"`
	TagOptions    []taxonomy.TagOption `json:"tagOptions"`
}

func listIDs(items []taxonomy.ListItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func TestAdminTaxonomyLists(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@tltest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	// Put the table (and this process's lists) back exactly as found.
	saved, err := store.ListTaxonomyListItems(ctx)
	must(t, err)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM taxonomy_list_items`)
		for _, it := range saved {
			store.Pool.Exec(ctx, `INSERT INTO taxonomy_list_items (list, item_id, label, vendor_label, tags, sort_order, hidden)
				VALUES ($1,$2,$3,$4,$5,$6,$7)`, it.List, it.ID, it.Label, it.VendorLabel, it.Tags, it.SortOrder, it.Hidden)
		}
		_ = taxonomy.ApplyOverlay(saved)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='taxonomy_list_item'
			AND (target_id LIKE '%zz_tltest%' OR target_id IN ('vibe_tags','interest_chips'))`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_tltest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_tltest_super", Email: "super@tltest.dev", Role: domain.RoleAdmin},
		{ID: "usr_tltest_admin", Email: "admin@tltest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@tltest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@tltest.dev", "testpass123")

	served := func() (doc struct {
		Version       string                  `json:"version"`
		VibeTags      []taxonomy.Item         `json:"vibe_tags"`
		InterestChips []taxonomy.InterestChip `json:"interest_chips"`
	}) {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/v1/taxonomy")
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/taxonomy: %d", res.StatusCode)
		}
		must(t, json.NewDecoder(res.Body).Decode(&doc))
		return doc
	}

	if code := doReqJSON(t, srv, http.MethodGet, "/admin/taxonomy-lists", adminTok, nil, nil); code != http.StatusForbidden {
		t.Errorf("admin without signup_options.view: want 403, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/vibe-tags", adminTok, map[string]any{"label": "ZZ tltest nope"}, nil); code != http.StatusForbidden {
		t.Errorf("admin without signup_options.manage: want 403, got %d", code)
	}

	var p taxonomyListsPayload
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/taxonomy-lists", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("GET lists: %d", code)
	}
	if len(saved) == 0 && (len(p.VibeTags) != len(taxonomy.Get().VibeTags) || !p.VibeTags[0].BuiltIn || len(p.TagOptions) == 0) {
		t.Errorf("built-in lists: %d vibe tags, %d tag options", len(p.VibeTags), len(p.TagOptions))
	}
	chipsBefore := listIDs(p.InterestChips)

	// Create a vibe tag and a chip that uses it.
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/vibe-tags", superTok,
		map[string]any{"label": "ZZ tltest Beachy", "vendorLabel": "Feet in the sand"}, &p); code != http.StatusOK {
		t.Fatalf("create vibe tag: %d", code)
	}
	const vibeID, chipID = "vibe_zz_tltest_beachy", "int_zz_tltest_beach_clubs"
	if !slices.Contains(listIDs(p.VibeTags), vibeID) {
		t.Fatalf("new vibe tag missing: %v", listIDs(p.VibeTags))
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips", superTok,
		map[string]any{"label": "ZZ tltest Beach clubs", "tags": []string{"occ_nope"}}, nil); code != http.StatusBadRequest {
		t.Errorf("unknown tag: want 400, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips", superTok,
		map[string]any{"label": "ZZ tltest Beach clubs", "tags": []string{vibeID, "occ_party"}}, &p); code != http.StatusOK {
		t.Fatalf("create chip: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips", superTok,
		map[string]any{"id": chipID, "label": "Again", "tags": []string{"occ_party"}}, nil); code != http.StatusConflict {
		t.Errorf("duplicate id: want 409, got %d", code)
	}
	doc := served()
	if !slices.ContainsFunc(doc.VibeTags, func(v taxonomy.Item) bool { return v.ID == vibeID && v.VendorLabel == "Feet in the sand" }) {
		t.Error("the app must see the new vibe tag")
	}
	if last := doc.InterestChips[len(doc.InterestChips)-1]; last.ID != chipID || !slices.Equal(last.Tags, []string{vibeID, "occ_party"}) {
		t.Errorf("new chip should be last with its tags, got %+v", last)
	}
	if !taxonomy.Has(vibeID) {
		t.Error("matching and vendor modes must accept the new vibe tag")
	}

	// Relabel a built-in chip, then hide and show it.
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/taxonomy-lists/interest-chips/int_byob", superTok,
		map[string]any{"label": "Bring your own", "tags": []string{"feat_byob"}}, nil); code != http.StatusOK {
		t.Fatalf("edit chip: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips/int_byob/hide", superTok, nil, nil); code != http.StatusOK {
		t.Fatalf("hide chip: %d", code)
	}
	doc = served()
	if slices.ContainsFunc(doc.InterestChips, func(c taxonomy.InterestChip) bool { return c.ID == "int_byob" }) {
		t.Error("a hidden chip must not be served")
	}
	if !slices.ContainsFunc(taxonomy.Get().InterestChips, func(c taxonomy.InterestChip) bool { return c.ID == "int_byob" && c.Label == "Bring your own" }) {
		t.Error("a hidden chip must stay known server-side so saved choices keep their tags")
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips/int_byob/show", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("show chip: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/taxonomy-lists/interest-chips/int_nope/hide", superTok, nil, nil); code != http.StatusNotFound {
		t.Errorf("unknown id: want 404, got %d", code)
	}

	// Reorder: the new chip first.
	order := append([]string{chipID}, chipsBefore...)
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/taxonomy-lists/interest-chips/order", superTok,
		map[string]any{"ids": chipsBefore}, nil); code != http.StatusConflict {
		t.Errorf("stale order: want 409, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/taxonomy-lists/interest-chips/order", superTok,
		map[string]any{"ids": order}, &p); code != http.StatusOK {
		t.Fatalf("reorder: %d", code)
	}
	if !slices.Equal(listIDs(p.InterestChips), order) {
		t.Errorf("order = %v, want %v", listIDs(p.InterestChips), order)
	}
	if doc = served(); doc.InterestChips[0].ID != chipID {
		t.Errorf("served first chip = %s", doc.InterestChips[0].ID)
	}

	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='taxonomy_list_item'
		AND action LIKE 'taxonomy_list.%' AND actor_id='usr_tltest_super'`).Scan(&audits))
	if audits < 6 {
		t.Errorf("audit entries = %d, want at least 6 (create x2, update, hide, show, reorder)", audits)
	}
}
