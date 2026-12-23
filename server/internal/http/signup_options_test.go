package httpapi_test

// Sign-up options (signup_options.go): the seeded lists, the public read
// with ETag, admin create / edit / reorder / archive / restore, the
// permission gate and the audit trail. Real Postgres; skips without one.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

type signupOptionsPayload struct {
	TravelStyles []domain.SignupOption `json:"travelStyles"`
	Interests    []domain.SignupOption `json:"interests"`
}

func slugs(opts []domain.SignupOption) []string {
	out := make([]string, len(opts))
	for i, o := range opts {
		out[i] = o.Slug
	}
	return out
}

func findOption(opts []domain.SignupOption, slug string) (domain.SignupOption, bool) {
	for _, o := range opts {
		if o.Slug == slug {
			return o, true
		}
	}
	return domain.SignupOption{}, false
}

func TestSignupOptions(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@sotest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	// Remember the seeded travel-style order and state so the test can put
	// them back exactly.
	seeded, err := store.ListSignupOptions(ctx, true)
	must(t, err)
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM signup_options WHERE slug LIKE 'zz-sotest-%'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='signup_option' AND (target_id LIKE '%zz-sotest-%' OR target_id='travel_style')`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_sotest_%'`)
		for _, o := range seeded {
			store.Pool.Exec(ctx, `UPDATE signup_options SET sort_order=$3, active=$4 WHERE kind=$1 AND slug=$2`,
				string(o.Kind), o.Slug, o.SortOrder, o.Active)
		}
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_sotest_super", Email: "super@sotest.dev", Role: domain.RoleAdmin},
		{ID: "usr_sotest_admin", Email: "admin@sotest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@sotest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@sotest.dev", "testpass123")

	public := func() (signupOptionsPayload, string) {
		t.Helper()
		res, err := http.Get(srv.URL + "/signup-options")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET /signup-options: %d", res.StatusCode)
		}
		var out signupOptionsPayload
		must(t, json.NewDecoder(res.Body).Decode(&out))
		return out, res.Header.Get("ETag")
	}

	t.Run("seeded with today's app values", func(t *testing.T) {
		p, etag := public()
		if etag == "" {
			t.Error("no ETag on the public list")
		}
		nomad, ok := findOption(p.TravelStyles, "nomad")
		if !ok || nomad.Label != "Digital Nomad" || nomad.Icon != "Laptop" {
			t.Errorf("nomad travel style missing or changed: %+v", nomad)
		}
		if len(p.TravelStyles) < 4 || len(p.Interests) < 63 {
			t.Errorf("got %d styles and %d interests, want at least 4 and 63", len(p.TravelStyles), len(p.Interests))
		}
		if surf, ok := findOption(p.Interests, "surf"); !ok || surf.Category != "activity" {
			t.Errorf("surf interest missing or miscategorised: %+v", surf)
		}
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/signup-options", nil)
		req.Header.Set("If-None-Match", etag)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusNotModified {
			t.Errorf("If-None-Match: want 304, got %d", res.StatusCode)
		}
	})

	t.Run("needs the permission", func(t *testing.T) {
		code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options", adminTok,
			map[string]any{"kind": "interest", "label": "ZZ sotest nope", "category": "activity"}, nil)
		if code != http.StatusForbidden {
			t.Errorf("admin without signup_options.manage: want 403, got %d", code)
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/signup-options", adminTok, nil, nil); code != http.StatusForbidden {
			t.Errorf("admin without signup_options.view: want 403, got %d", code)
		}
	})

	t.Run("create, edit, archive, restore", func(t *testing.T) {
		var created domain.SignupOption
		code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options", superTok, map[string]any{
			"kind": "interest", "label": "ZZ sotest Wellness", "category": "activity", "icon": "Leaf",
			"translations": map[string]any{"si": map[string]string{"label": "සුවතාව"}},
		}, &created)
		if code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		if created.Slug != "zz-sotest-wellness" || !created.Active || created.Translations["si"].Label != "සුවතාව" {
			t.Fatalf("created option wrong: %+v", created)
		}
		// New options go to the end of the list.
		p, _ := public()
		if s := slugs(p.Interests); s[len(s)-1] != "zz-sotest-wellness" {
			t.Errorf("new interest not last in the public list (cache not cleared?): %v", s[len(s)-3:])
		}
		// Same slug again is a conflict.
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options", superTok, map[string]any{
			"kind": "interest", "slug": "zz-sotest-wellness", "label": "Dup", "category": "activity"}, nil); code != http.StatusConflict {
			t.Errorf("duplicate slug: want 409, got %d", code)
		}
		// Bad input is a 400.
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options", superTok, map[string]any{
			"kind": "interest", "label": "ZZ sotest bad", "category": "space"}, nil); code != http.StatusBadRequest {
			t.Errorf("unknown category: want 400, got %d", code)
		}

		var updated domain.SignupOption
		code = doReqJSON(t, srv, http.MethodPut, "/admin/signup-options/interest/zz-sotest-wellness", superTok, map[string]any{
			"slug": "renamed", "label": "Wellness & Spa", "category": "vibe",
		}, &updated)
		if code != http.StatusOK || updated.Slug != "zz-sotest-wellness" || updated.Label != "Wellness & Spa" || updated.Category != "vibe" {
			t.Fatalf("update: %d %+v", code, updated)
		}

		if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options/interest/zz-sotest-wellness/archive", superTok, nil, nil); code != http.StatusOK {
			t.Fatalf("archive: %d", code)
		}
		p, _ = public()
		if _, ok := findOption(p.Interests, "zz-sotest-wellness"); ok {
			t.Error("archived interest still in the public list")
		}
		var admin struct {
			Interests []domain.SignupOption `json:"interests"`
		}
		doReqJSON(t, srv, http.MethodGet, "/admin/signup-options", superTok, nil, &admin)
		if o, ok := findOption(admin.Interests, "zz-sotest-wellness"); !ok || o.Active {
			t.Errorf("admin list should keep the archived interest: %+v", o)
		}
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options/interest/zz-sotest-wellness/restore", superTok, nil, nil); code != http.StatusOK {
			t.Fatalf("restore: %d", code)
		}
		p, _ = public()
		if _, ok := findOption(p.Interests, "zz-sotest-wellness"); !ok {
			t.Error("restored interest missing from the public list")
		}

		var n int
		store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='signup_option' AND target_id='interest:zz-sotest-wellness'`).Scan(&n)
		if n != 4 {
			t.Errorf("audit entries for create/update/archive/restore: got %d, want 4", n)
		}
	})

	t.Run("reorder", func(t *testing.T) {
		var admin struct {
			TravelStyles []domain.SignupOption `json:"travelStyles"`
		}
		doReqJSON(t, srv, http.MethodGet, "/admin/signup-options", superTok, nil, &admin)
		order := slugs(admin.TravelStyles)
		reversed := make([]string, len(order))
		for i, s := range order {
			reversed[len(order)-1-i] = s
		}
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/signup-options/travel_style/order", superTok, map[string]any{"slugs": reversed}, nil); code != http.StatusNoContent {
			t.Fatalf("reorder: %d", code)
		}
		doReqJSON(t, srv, http.MethodGet, "/admin/signup-options", superTok, nil, &admin)
		if got := slugs(admin.TravelStyles); got[0] != reversed[0] || got[len(got)-1] != reversed[len(reversed)-1] {
			t.Errorf("order not saved: %v, want %v", got, reversed)
		}
		// A list missing an option (stale page) is refused.
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/signup-options/travel_style/order", superTok, map[string]any{"slugs": reversed[1:]}, nil); code != http.StatusConflict {
			t.Errorf("partial reorder: want 409, got %d", code)
		}
	})

	t.Run("can't archive the last active travel style", func(t *testing.T) {
		active, err := store.ListSignupOptions(ctx, false)
		must(t, err)
		styles := []string{}
		for _, o := range active {
			if o.Kind == domain.SignupTravelStyle {
				styles = append(styles, o.Slug)
			}
		}
		for _, s := range styles[1:] {
			if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options/travel_style/"+s+"/archive", superTok, nil, nil); code != http.StatusOK {
				t.Fatalf("archive %s: %d", s, code)
			}
		}
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/signup-options/travel_style/"+styles[0]+"/archive", superTok, nil, nil); code != http.StatusConflict {
			t.Errorf("archiving the last active style: want 409, got %d", code)
		}
	})
}
