package httpapi_test

// Categories as the single source (category_taxonomy.go): an admin adds a
// segment and a category with its own review questions, and GET /categories
// and GET /categories/meta serve them to the app and portals. Real
// Postgres; skips without one.

import (
	"context"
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

type servedCategory struct {
	ID               string   `json:"id"`
	Segment          string   `json:"segment"`
	SegmentLabel     string   `json:"segmentLabel"`
	SegmentHidden    bool     `json:"segmentHidden"`
	ReviewDimensions []string `json:"reviewDimensions"`
	Vibe             []string `json:"relevantVibeDimensions"`
	Sort             int      `json:"sort"`
	Active           bool     `json:"active"`
}

func TestCategoryTaxonomyEndToEnd(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@cattest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	const segID, catID = "zz_cattest_markets", "zz-cattest-popup"
	prevCats := domain.VendorCategories
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM vendor_categories WHERE id = $1`, catID)
		store.Pool.Exec(ctx, `DELETE FROM vendor_segments WHERE id = $1`, segID)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id IN ($1, $2)`, catID, segID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_cattest_%'`)
	}
	purge()
	t.Cleanup(func() {
		purge()
		domain.InitVendorCategories(prevCats)
		domain.InitVendorSegments(nil)
	})

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_cattest_super", Email: "super@cattest.dev", Role: domain.RoleAdmin},
		{ID: "usr_cattest_admin", Email: "admin@cattest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@cattest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@cattest.dev", "testpass123")

	getCats := func() map[string]servedCategory {
		t.Helper()
		var list []servedCategory
		if code := doReqJSON(t, srv, http.MethodGet, "/categories", "", nil, &list); code != http.StatusOK {
			t.Fatalf("GET /categories: %d", code)
		}
		out := map[string]servedCategory{}
		for _, c := range list {
			out[c.ID] = c
		}
		return out
	}

	// Migration 183's backfill matches the app's old hard-coded questions.
	cats := getCats()
	if c, ok := cats["coffee"]; ok {
		if !slices.Equal(c.ReviewDimensions, []string{"wifi", "food", "atmosphere", "service", "value"}) || c.SegmentLabel != "Food & Drink" || !c.Active {
			t.Errorf("coffee after migration: %+v", c)
		}
	}

	var meta struct {
		Segments         []domain.VendorSegmentInfo `json:"segments"`
		ReviewDimensions []domain.ReviewDimension   `json:"reviewDimensions"`
		VibeDimensions   []string                   `json:"vibeDimensions"`
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/categories/meta", "", nil, &meta); code != http.StatusOK {
		t.Fatalf("GET /categories/meta: %d", code)
	}
	if len(meta.ReviewDimensions) < 5 || len(meta.VibeDimensions) != 3 || len(meta.Segments) < 6 {
		t.Fatalf("meta: %+v", meta)
	}

	seg := map[string]any{"id": segID, "label": "ZZ Markets", "pinTone": "plum", "sort": 60}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/category-segments", adminTok, seg, nil); code != http.StatusForbidden {
		t.Errorf("segment create without categories.manage: want 403, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/category-segments", superTok, seg, nil); code != http.StatusCreated {
		t.Fatalf("create segment: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/category-segments", superTok, seg, nil); code != http.StatusConflict {
		t.Errorf("duplicate segment: want 409, got %d", code)
	}

	cat := map[string]any{
		"id": catID, "label": "ZZ Pop-up", "segment": segID, "icon": "Store",
		"relevantVibeDimensions": []string{"crowded"}, "reviewDimensions": []string{"value", "service"}, "sort": 5,
	}
	bad := map[string]any{"id": catID, "label": "x", "segment": segID, "icon": "Store", "reviewDimensions": []string{"parking"}}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/categories", superTok, bad, nil); code != http.StatusBadRequest {
		t.Errorf("unknown review dimension: want 400, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/categories", superTok, cat, nil); code != http.StatusCreated {
		t.Fatalf("create category: %d", code)
	}
	c := getCats()[catID]
	if c.SegmentLabel != "ZZ Markets" || !slices.Equal(c.ReviewDimensions, []string{"value", "service"}) || c.Sort != 5 || !c.Active || !slices.Equal(c.Vibe, []string{"crowded"}) {
		t.Fatalf("new category as served: %+v", c)
	}
	if !domain.ValidCategoryID(catID) {
		t.Error("a new category in a new onboardable segment must be valid for vendor sign-up")
	}

	// An update without reviewDimensions (older admin build) keeps them;
	// active=false hides it from sign-up.
	upd := map[string]any{"label": "ZZ Pop-up", "segment": segID, "icon": "Store", "active": false}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/categories/"+catID, superTok, upd, nil); code != http.StatusOK {
		t.Fatalf("update category: %d", code)
	}
	c = getCats()[catID]
	if c.Active || !slices.Equal(c.ReviewDimensions, []string{"value", "service"}) {
		t.Fatalf("after deactivate: %+v", c)
	}
	if domain.ValidCategoryID(catID) {
		t.Error("an inactive category must not be valid for new writes")
	}

	// Renaming or hiding the segment reaches the served categories.
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/category-segments/"+segID, superTok,
		map[string]any{"label": "ZZ Night markets", "sort": 61, "active": false}, nil); code != http.StatusOK {
		t.Fatalf("update segment: %d", code)
	}
	c = getCats()[catID]
	if c.SegmentLabel != "ZZ Night markets" || !c.SegmentHidden {
		t.Fatalf("after segment edit: %+v", c)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/category-segments/zz_cattest_missing", superTok,
		map[string]any{"label": "x"}, nil); code != http.StatusNotFound {
		t.Errorf("unknown segment update: want 404, got %d", code)
	}

	// Writes are audit-logged.
	var n int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_id IN ($1, $2)`, catID, segID).Scan(&n))
	if n < 3 {
		t.Errorf("audit rows: got %d, want at least 3", n)
	}
}
