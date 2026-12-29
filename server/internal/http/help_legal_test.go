package httpapi_test

// Help centre and legal documents (help_legal.go): FAQ edits show in the
// public list (with ETag and translations), legal drafts publish as new
// versions, published versions stay unchanged, users are asked once per new
// Terms version and their acceptance is recorded, the agree box at sign-up
// counts, and the permission gate and audit trail hold. Real Postgres;
// skips without one.

import (
	"bytes"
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

func TestHelpCentreAndLegal(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@hltest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM help_articles WHERE question LIKE 'zz-hltest%'`)
		store.Pool.Exec(ctx, `DELETE FROM legal_documents`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type IN ('help_article','legal_document')`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE email LIKE '%@hltest.dev'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_hltest_super", Email: "super@hltest.dev", Role: domain.RoleAdmin},
		{ID: "usr_hltest_admin", Email: "admin@hltest.dev", Role: domain.RoleAdmin},
		{ID: "usr_hltest_trav", Email: "trav@hltest.dev", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@hltest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@hltest.dev", "testpass123")
	travTok := loginAs(t, srv, "trav@hltest.dev", "testpass123")

	publicHelp := func(query, etag string) (int, []map[string]any, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/help"+query, nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Articles []map[string]any `json:"articles"`
		}
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out.Articles, res.Header.Get("ETag")
	}
	findQ := func(list []map[string]any, q string) map[string]any {
		for _, a := range list {
			if a["question"] == q {
				return a
			}
		}
		return nil
	}

	// The permission gate: an admin with no permissions can neither read
	// nor change.
	if code, _ := doJSON(t, http.MethodGet, srv.URL+"/admin/help", adminTok, nil); code != http.StatusForbidden {
		t.Fatalf("admin without content permissions listed FAQ: %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/legal/terms/publish", adminTok, map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("admin without content.publish published: %d", code)
	}

	// The seeded entries are public.
	code, list, etag := publicHelp("", "")
	if code != http.StatusOK || findQ(list, "How do deal codes work?") == nil {
		t.Fatalf("seeded FAQ missing: %d %v", code, list)
	}
	if code, _, _ := publicHelp("", etag); code != http.StatusNotModified {
		t.Fatalf("same ETag got %d, want 304", code)
	}
	if code, _, _ := publicHelp("?audience=admins", ""); code != http.StatusBadRequest {
		t.Fatalf("unknown audience got %d", code)
	}

	// Validation.
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/help", superTok, map[string]any{"audience": "traveller", "question": "zz-hltest"}); code != http.StatusBadRequest {
		t.Fatalf("FAQ without an answer got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/help", superTok, map[string]any{
		"audience": "traveller", "question": "zz-hltest q", "answer": "a", "translations": map[string]any{"xx": map[string]string{"question": "q", "answer": "a"}},
	}); code != http.StatusBadRequest {
		t.Fatalf("unknown language got %d", code)
	}

	// A hidden entry isn't public until it's switched on, and the edit
	// shows straight away (the cache is cleared).
	code, created := doJSON(t, http.MethodPost, srv.URL+"/admin/help", superTok, map[string]any{
		"audience": "traveller", "category": "Bookings", "question": "zz-hltest refunds?", "answer": "**Yes**, within 24h.",
		"translations": map[string]any{"si": map[string]string{"question": "zz-hltest si q", "answer": "si a"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create FAQ: %d %v", code, created)
	}
	id, _ := created["id"].(string)
	if created["sortOrder"].(float64) <= 40 {
		t.Fatalf("new entry should go after the seeded ones, got sortOrder %v", created["sortOrder"])
	}
	if _, list, _ := publicHelp("", ""); findQ(list, "zz-hltest refunds?") != nil {
		t.Fatal("inactive FAQ entry is public")
	}
	upd := map[string]any{
		"audience": "traveller", "category": "Bookings", "question": "zz-hltest refunds?", "answer": "**Yes**, within 48h.",
		"sortOrder": 5, "active": true,
		"translations": map[string]any{"si": map[string]string{"question": "zz-hltest si q", "answer": "si a"}},
	}
	if code, _ := doJSON(t, http.MethodPut, srv.URL+"/admin/help/"+id, superTok, upd); code != http.StatusOK {
		t.Fatalf("update FAQ: %d", code)
	}
	_, list, etag2 := publicHelp("", "")
	if a := findQ(list, "zz-hltest refunds?"); a == nil || a["answer"] != "**Yes**, within 48h." {
		t.Fatalf("FAQ edit not public: %v", list)
	}
	if list[0]["question"] != "zz-hltest refunds?" {
		t.Fatalf("sortOrder 5 should come first, got %v", list[0]["question"])
	}
	if etag2 == etag {
		t.Fatal("ETag didn't change after an edit")
	}
	if _, list, _ := publicHelp("?lang=si", ""); findQ(list, "zz-hltest si q") == nil || findQ(list, "How do deal codes work?") == nil {
		t.Fatalf("Sinhala list should translate the entry and fall back to English for the rest: %v", list)
	}
	if _, list, _ := publicHelp("?audience=vendor", ""); findQ(list, "zz-hltest refunds?") != nil {
		t.Fatal("traveller FAQ shown to vendors")
	}

	// Legal: nothing published yet, so no prompt and a 404.
	if code, _ := doJSON(t, http.MethodGet, srv.URL+"/legal/terms", "", nil); code != http.StatusNotFound {
		t.Fatalf("unpublished terms got %d", code)
	}
	if code, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", travTok, nil); code != http.StatusOK || st["required"] != false {
		t.Fatalf("no published terms should not prompt: %d %v", code, st)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/legal/terms/publish", superTok, map[string]any{}); code != http.StatusConflict {
		t.Fatalf("publish without a draft got %d", code)
	}

	// Draft, re-save, publish v1.
	if code, d := doJSON(t, http.MethodPut, srv.URL+"/admin/legal/terms/draft", superTok, map[string]any{"body": "Terms v1 draft"}); code != http.StatusOK || d["version"].(float64) != 1 || d["title"] != "Terms of use" {
		t.Fatalf("save draft: %d %v", code, d)
	}
	if code, d := doJSON(t, http.MethodPut, srv.URL+"/admin/legal/terms/draft", superTok, map[string]any{"body": "Terms v1", "changeNote": "First version"}); code != http.StatusOK || d["version"].(float64) != 1 {
		t.Fatalf("re-save draft should keep version 1: %d %v", code, d)
	}
	if code, _ := doJSON(t, http.MethodGet, srv.URL+"/legal/terms", "", nil); code != http.StatusNotFound {
		t.Fatalf("a draft must not be public, got %d", code)
	}
	if code, d := doJSON(t, http.MethodPost, srv.URL+"/admin/legal/terms/publish", superTok, map[string]any{}); code != http.StatusOK || d["publishedAt"] == nil {
		t.Fatalf("publish v1: %d %v", code, d)
	}
	if code, d := doJSON(t, http.MethodGet, srv.URL+"/legal/terms", "", nil); code != http.StatusOK || d["body"] != "Terms v1" || d["version"].(float64) != 1 {
		t.Fatalf("public terms after publish: %d %v", code, d)
	}

	// The traveller is asked once, accepts, and isn't asked again.
	code, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", travTok, nil)
	if code != http.StatusOK || st["required"] != true || st["currentVersion"].(float64) != 1 || st["changeNote"] != "First version" {
		t.Fatalf("traveller should be asked to accept v1: %d %v", code, st)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/me/legal/accept", travTok, map[string]any{"type": "vendor_terms", "version": 1}); code != http.StatusBadRequest {
		t.Fatalf("traveller accepting vendor terms got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/me/legal/accept", travTok, map[string]any{"type": "terms", "version": 1}); code != http.StatusOK {
		t.Fatalf("accept v1: %d", code)
	}
	if _, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", travTok, nil); st["required"] != false || st["acceptedVersion"].(float64) != 1 {
		t.Fatalf("after accepting, still asked: %v", st)
	}

	// v2: asked again; accepting the old version is refused; v1 stays
	// readable and unchanged.
	doJSON(t, http.MethodPut, srv.URL+"/admin/legal/terms/draft", superTok, map[string]any{"body": "Terms v2", "changeNote": "Refunds"})
	if code, d := doJSON(t, http.MethodPost, srv.URL+"/admin/legal/terms/publish", superTok, map[string]any{}); code != http.StatusOK || d["version"].(float64) != 2 {
		t.Fatalf("publish v2: %d %v", code, d)
	}
	if _, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", travTok, nil); st["required"] != true || st["currentVersion"].(float64) != 2 {
		t.Fatalf("v2 should prompt again: %v", st)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/me/legal/accept", travTok, map[string]any{"type": "terms", "version": 1}); code != http.StatusConflict {
		t.Fatalf("accepting an old version got %d, want 409", code)
	}
	if code, d := doJSON(t, http.MethodGet, srv.URL+"/legal/terms?version=1", "", nil); code != http.StatusOK || d["body"] != "Terms v1" {
		t.Fatalf("old version not readable: %d %v", code, d)
	}
	var accepted int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM legal_acceptances WHERE user_id='usr_hltest_trav' AND doc_type='terms'`).Scan(&accepted)
	if accepted != 1 {
		t.Fatalf("legal_acceptances rows = %d, want 1", accepted)
	}

	// Summary counts.
	code, sum := doJSON(t, http.MethodGet, srv.URL+"/admin/legal", superTok, nil)
	if code != http.StatusOK {
		t.Fatalf("legal summary: %d", code)
	}
	docs, _ := sum["documents"].([]any)
	if len(docs) != 3 {
		t.Fatalf("summary should list 3 documents: %v", sum)
	}
	terms := docs[0].(map[string]any)
	if terms["type"] != "terms" || terms["versions"].(float64) != 2 || terms["current"].(map[string]any)["version"].(float64) != 2 || terms["draft"] != nil {
		t.Fatalf("terms summary: %v", terms)
	}

	// Sign-up with the agree box for the current version records it; an
	// out-of-date version is ignored (they'll be asked).
	register := func(email string, version int) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"email": email, "password": "Brand-new-pass-1", "name": "HL", "acceptedTermsVersion": version})
		res, err := http.Post(srv.URL+"/auth/register", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Token string `json:"token"`
		}
		json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("register %s: %d", email, res.StatusCode)
		}
		return out.Token
	}
	if _, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", register("new2@hltest.dev", 2), nil); st["required"] != false {
		t.Fatalf("sign-up with v2 should count as accepted: %v", st)
	}
	if _, st := doJSON(t, http.MethodGet, srv.URL+"/me/legal", register("new1@hltest.dev", 1), nil); st["required"] != true {
		t.Fatalf("sign-up with an old version should still prompt: %v", st)
	}

	// The Privacy Policy read at sign-up is on record (version and time),
	// without counting as an accepted document; a version that isn't the
	// published one is ignored.
	doJSON(t, http.MethodPut, srv.URL+"/admin/legal/privacy/draft", superTok, map[string]any{"body": "Privacy v1"})
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/legal/privacy/publish", superTok, map[string]any{}); code != http.StatusOK {
		t.Fatalf("publish privacy v1: %d", code)
	}
	registerSeen := func(email string, privacyVersion int) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"email": email, "password": "Brand-new-pass-1", "name": "HL",
			"acceptedTermsVersion": 2, "seenPrivacyVersion": privacyVersion})
		res, err := http.Post(srv.URL+"/auth/register", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("register %s: %d", email, res.StatusCode)
		}
	}
	seen := func(email string) (version *int, at *time.Time, rows int) {
		t.Helper()
		must(t, store.Pool.QueryRow(ctx, `SELECT privacy_seen_version, privacy_seen_at FROM users WHERE email=$1`, email).Scan(&version, &at))
		store.Pool.QueryRow(ctx, `SELECT count(*) FROM legal_acceptances a JOIN users u ON u.id=a.user_id
			WHERE u.email=$1 AND a.doc_type='privacy' AND a.version=1 AND a.source='signup'`, email).Scan(&rows)
		return version, at, rows
	}
	registerSeen("seen1@hltest.dev", 1)
	if v, at, rows := seen("seen1@hltest.dev"); v == nil || *v != 1 || at == nil || rows != 1 {
		t.Fatalf("privacy seen at sign-up not recorded: version=%v at=%v rows=%d", v, at, rows)
	}
	registerSeen("seen9@hltest.dev", 9)
	if v, at, rows := seen("seen9@hltest.dev"); v != nil || at != nil || rows != 0 {
		t.Fatalf("an unpublished privacy version was recorded: version=%v at=%v rows=%d", v, at, rows)
	}

	// Discard a draft; delete an FAQ entry.
	doJSON(t, http.MethodPut, srv.URL+"/admin/legal/privacy/draft", superTok, map[string]any{"body": "Privacy draft"})
	if code, _ := doJSON(t, http.MethodDelete, srv.URL+"/admin/legal/privacy/draft", superTok, nil); code != http.StatusOK {
		t.Fatalf("discard draft: %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete, srv.URL+"/admin/legal/privacy/draft", superTok, nil); code != http.StatusNotFound {
		t.Fatalf("discard missing draft: %d", code)
	}
	if code, _ := doJSON(t, http.MethodDelete, srv.URL+"/admin/help/"+id, superTok, nil); code != http.StatusOK {
		t.Fatalf("delete FAQ: %d", code)
	}
	if _, list, _ := publicHelp("", ""); findQ(list, "zz-hltest refunds?") != nil {
		t.Fatal("deleted FAQ still public")
	}

	// Every change is in the audit log.
	var n int
	store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action IN
		('help_article.create','help_article.update','help_article.delete','legal.save_draft','legal.publish','legal.discard_draft')`).Scan(&n)
	if n < 9 {
		t.Fatalf("audit entries = %d, want at least 9", n)
	}
}
