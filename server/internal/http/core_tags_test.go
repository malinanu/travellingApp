package httpapi_test

// Core Engine tag manager (core_tags.go): the permission gate, the seeded
// list, add / edit / merge, usage counts, what GET /api/v1/taxonomy/tags
// then serves, and the audit trail. Real Postgres; skips without one.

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
	"github.com/spotto/server/internal/coretags"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

type coreTagsPayload struct {
	Tags []struct {
		coretags.Tag
		Usage *int `json:"usage"`
	} `json:"tags"`
	Categories []coretags.Category `json:"categories"`
	Merged     *struct {
		Places int `json:"places"`
		Users  int `json:"users"`
	} `json:"merged"`
}

func (p coreTagsPayload) find(slug string) (coretags.Tag, *int, bool) {
	for _, t := range p.Tags {
		if t.Slug == slug {
			return t.Tag, t.Usage, true
		}
	}
	return coretags.Tag{}, nil, false
}

type coreTagsDoc struct {
	Version string               `json:"version"`
	Tags    []coretags.PublicTag `json:"tags"`
}

func (d coreTagsDoc) find(id string) (coretags.PublicTag, bool) {
	i := slices.IndexFunc(d.Tags, func(t coretags.PublicTag) bool { return t.ID == id })
	if i < 0 {
		return coretags.PublicTag{}, false
	}
	return d.Tags[i], true
}

func TestAdminCoreTags(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@cttest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM core_tags WHERE slug LIKE 'zz-cttest-%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_cttest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='core_tag' AND target_id LIKE 'zz-cttest-%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_cttest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_cttest_super", Email: "super@cttest.dev", Role: domain.RoleAdmin},
		{ID: "usr_cttest_admin", Email: "admin@cttest.dev", Role: domain.RoleAdmin},
		{ID: "usr_cttest_trav", Email: "trav@cttest.dev", Role: domain.RoleTraveller, Interests: []string{"zz-cttest-sky-deck", "surf"}},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	for id, tags := range map[string]string{
		"plc_cttest_1": `["ZZ cttest Skydeck", "Sea view"]`,
		"plc_cttest_2": `["zz-cttest-roof", "zz_cttest_sky_deck"]`,
	} {
		_, err := store.Pool.Exec(ctx, `INSERT INTO places (id, name, data) VALUES ($1, $1, jsonb_build_object('tags', $2::jsonb))`, id, tags)
		must(t, err)
	}
	superTok := loginAs(t, srv, "super@cttest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@cttest.dev", "testpass123")

	served := func(etag string) (doc coreTagsDoc, gotETag string, code int) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/taxonomy/tags", nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode == http.StatusOK {
			must(t, json.NewDecoder(res.Body).Decode(&doc))
		}
		return doc, res.Header.Get("ETag"), res.StatusCode
	}

	if code := doReqJSON(t, srv, http.MethodGet, "/admin/tags", adminTok, nil, nil); code != http.StatusForbidden {
		t.Errorf("admin without tags.view: want 403, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags", adminTok, map[string]any{"label": "ZZ cttest nope", "category": "vibe"}, nil); code != http.StatusForbidden {
		t.Errorf("admin without tags.manage: want 403, got %d", code)
	}

	var p coreTagsPayload
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/tags", superTok, nil, &p); code != http.StatusOK {
		t.Fatalf("GET /admin/tags: %d", code)
	}
	if surf, usage, ok := p.find("surf"); !ok || surf.Label != "Surfing" || usage == nil || len(p.Categories) != 5 {
		t.Errorf("seeded list: surf=%+v usage=%v categories=%d", surf, usage, len(p.Categories))
	}

	// Add two tags; the second gets the place's free-text word as a synonym.
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags", superTok,
		map[string]any{"label": "ZZ cttest Roof", "category": "vibe"}, &p); code != http.StatusOK {
		t.Fatalf("create roof: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags", superTok,
		map[string]any{"slug": "zz-cttest-sky-deck", "label": "ZZ cttest Sky deck", "category": "vibe"}, &p); code != http.StatusOK {
		t.Fatalf("create sky deck: %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags", superTok,
		map[string]any{"slug": "zz-cttest-roof", "label": "Again", "category": "vibe"}, nil); code != http.StatusConflict {
		t.Errorf("duplicate slug: want 409, got %d", code)
	}
	if _, usage, _ := p.find("zz-cttest-sky-deck"); usage == nil || *usage != 1 {
		t.Errorf("sky deck usage before synonym = %v, want 1 (the slug written with underscores)", usage)
	}
	doc, etag1, code := served("")
	if code != http.StatusOK || etag1 == "" {
		t.Fatalf("GET /api/v1/taxonomy/tags: %d etag %q", code, etag1)
	}
	if _, ok := doc.find("zz-cttest-roof"); !ok {
		t.Error("the app must see the new tag")
	}
	if _, _, code := served(etag1); code != http.StatusNotModified {
		t.Errorf("unchanged list with its ETag: want 304, got %d", code)
	}

	// A synonym changes matching without a release: it is served, and it
	// counts the place that uses the word.
	edit := map[string]any{"label": "ZZ cttest Sky deck", "category": "vibe", "synonyms": []string{"ZZ cttest skydeck"},
		"related": []string{"zz-cttest-roof"}, "translations": map[string]string{"si": "ඩෙක්"}}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/tags/zz-cttest-sky-deck", superTok, edit, &p); code != http.StatusOK {
		t.Fatalf("add synonym: %d", code)
	}
	if _, usage, _ := p.find("zz-cttest-sky-deck"); usage == nil || *usage != 2 {
		t.Errorf("sky deck usage after synonym = %v, want 2", usage)
	}
	doc, etag2, _ := served(etag1)
	if sky, ok := doc.find("zz-cttest-sky-deck"); etag2 == etag1 || !ok || !slices.Equal(sky.Aliases, []string{"ZZ cttest skydeck"}) || sky.Translations["si"] == "" {
		t.Errorf("served after synonym: etag changed=%v tag=%+v", etag2 != etag1, sky)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/tags/zz-cttest-roof", superTok,
		map[string]any{"label": "ZZ cttest Roof", "category": "vibe", "synonyms": []string{"zz cttest skydeck"}}, nil); code != http.StatusBadRequest {
		t.Errorf("a word on two active tags: want 400, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/tags/zz-cttest-nope", superTok, edit, nil); code != http.StatusNotFound {
		t.Errorf("unknown tag: want 404, got %d", code)
	}

	// Merge sky deck into roof: places and interests are rewritten.
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags/zz-cttest-sky-deck/merge", superTok, map[string]any{"into": "zz-cttest-sky-deck"}, nil); code != http.StatusBadRequest {
		t.Errorf("merge into itself: want 400, got %d", code)
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/admin/tags/zz-cttest-sky-deck/merge", superTok, map[string]any{"into": "zz-cttest-roof"}, &p); code != http.StatusOK {
		t.Fatalf("merge: %d", code)
	}
	if p.Merged == nil || p.Merged.Places != 2 || p.Merged.Users != 1 {
		t.Errorf("merged counts = %+v, want 2 places and 1 user", p.Merged)
	}
	if roof, usage, _ := p.find("zz-cttest-roof"); usage == nil || *usage != 2 || !slices.Contains(roof.Synonyms, "zz-cttest-sky-deck") {
		t.Errorf("roof after merge: usage %v synonyms %q", usage, roof.Synonyms)
	}
	placeTags := func(id string) (tags []string) {
		var raw []byte
		must(t, store.Pool.QueryRow(ctx, `SELECT data->'tags' FROM places WHERE id=$1`, id).Scan(&raw))
		must(t, json.Unmarshal(raw, &tags))
		return tags
	}
	if got := placeTags("plc_cttest_1"); !slices.Equal(got, []string{"zz-cttest-roof", "Sea view"}) {
		t.Errorf("place 1 tags = %q", got)
	}
	if got := placeTags("plc_cttest_2"); !slices.Equal(got, []string{"zz-cttest-roof"}) {
		t.Errorf("place 2 tags = %q (one tag, not two)", got)
	}
	trav, err := store.UserByID(ctx, "usr_cttest_trav")
	must(t, err)
	if !slices.Equal(trav.Interests, []string{"zz-cttest-roof", "surf"}) {
		t.Errorf("interests = %q", trav.Interests)
	}
	doc, _, _ = served("")
	if _, ok := doc.find("zz-cttest-sky-deck"); ok {
		t.Error("a merged tag must not be served")
	}
	if roof, _ := doc.find("zz-cttest-roof"); !slices.Contains(roof.Aliases, "zz-cttest-sky-deck") {
		t.Errorf("the old slug must resolve to the target in the app: %q", roof.Aliases)
	}
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/tags/zz-cttest-sky-deck", superTok, edit, nil); code != http.StatusConflict {
		t.Errorf("edit a merged tag: want 409, got %d", code)
	}
	off := false
	if code := doReqJSON(t, srv, http.MethodPut, "/admin/tags/zz-cttest-roof", superTok,
		map[string]any{"label": "ZZ cttest Roof", "category": "vibe", "active": off}, nil); code != http.StatusConflict {
		t.Errorf("turn off a merge target: want 409, got %d", code)
	}

	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_type='core_tag'
		AND action LIKE 'core_tag.%' AND actor_id='usr_cttest_super'`).Scan(&audits))
	if audits != 4 {
		t.Errorf("audit entries = %d, want 4 (create x2, update, merge)", audits)
	}
}
