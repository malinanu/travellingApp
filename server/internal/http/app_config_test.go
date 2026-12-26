package httpapi_test

// App config (app_config.go): admin editing, validation, the public /config
// payload and feature-flag enforcement. Real Postgres; skips when it can't
// connect.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestAdminAppConfig(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{"super@acftest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'app_config'`)
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type = 'app_config' AND actor_id LIKE 'usr_acf_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_acf_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_acf_super", Email: "super@acftest.dev", Role: domain.RoleAdmin},
		{ID: "usr_acf_admin", Email: "admin@acftest.dev", Role: domain.RoleAdmin},
		{ID: "usr_acf_t1", Email: "t1@acftest.dev", Name: "T One", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@acftest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@acftest.dev", "testpass123")
	travTok := loginAs(t, srv, "t1@acftest.dev", "testpass123")

	call := func(tok, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var out map[string]any
		code := doReqJSON(t, srv, method, path, tok, body, &out)
		return code, out
	}
	publicApp := func() map[string]any {
		t.Helper()
		code, out := call("", http.MethodGet, "/config", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /config: %d", code)
		}
		app, _ := out["app"].(map[string]any)
		if app == nil {
			t.Fatalf("GET /config has no app block: %v", out)
		}
		return app
	}

	// Defaults before anything is saved.
	app := publicApp()
	if flags := app["flags"].(map[string]any); flags["local_guide"] != true || flags["bookings"] != true {
		t.Fatalf("default flags = %v, want all on", flags)
	}
	if links := app["links"].(map[string]any); links["supportEmail"] == "" || links["privacyUrl"] == "" || links["termsUrl"] == "" {
		t.Fatalf("default links = %v", links)
	}

	// Permissions.
	if code, _ := call(adminTok, http.MethodGet, "/admin/app-config", nil); code != http.StatusForbidden {
		t.Fatalf("admin without permission GET = %d, want 403", code)
	}
	if code, _ := call(adminTok, http.MethodPut, "/admin/app-config", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("admin without permission PUT = %d, want 403", code)
	}
	code, out := call(superTok, http.MethodGet, "/admin/app-config", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /admin/app-config = %d", code)
	}
	if cat, _ := out["flagCatalog"].([]any); len(cat) != len(domain.AppFeatureFlags) {
		t.Fatalf("flagCatalog = %v", out["flagCatalog"])
	}

	links := map[string]any{
		"supportEmail": "help@acftest.dev", "supportWhatsApp": "+94 77 123 4567",
		"privacyUrl": "https://example.com/privacy", "termsUrl": "https://example.com/terms",
	}
	good := func() map[string]any {
		return map[string]any{
			"android": map[string]any{"minVersion": "1.2.0", "latestVersion": "1.3", "storeUrl": "https://play.google.com/store/apps/details?id=x"},
			"ios":     map[string]any{},
			"maintenance": map[string]any{"enabled": true, "message": "Back at 3pm"},
			"flags":       map[string]any{"local_guide": false},
			"links":       links,
			"reason":      "test",
		}
	}

	// Validation.
	for name, mutate := range map[string]func(m map[string]any){
		"min newer than latest": func(m map[string]any) {
			m["android"] = map[string]any{"minVersion": "2.0", "latestVersion": "1.9.9", "storeUrl": "https://x.dev"}
		},
		"bad version":         func(m map[string]any) { m["ios"] = map[string]any{"minVersion": "1.x", "storeUrl": "https://x.dev"} },
		"version no store":    func(m map[string]any) { m["ios"] = map[string]any{"minVersion": "1.0"} },
		"maintenance no text": func(m map[string]any) { m["maintenance"] = map[string]any{"enabled": true} },
		"unknown flag":        func(m map[string]any) { m["flags"] = map[string]any{"rockets": true} },
		"http link": func(m map[string]any) {
			m["links"] = map[string]any{"supportEmail": "a@b.dev", "privacyUrl": "http://x.dev/p", "termsUrl": "https://x.dev/t"}
		},
		"no privacy link": func(m map[string]any) { m["links"] = map[string]any{"supportEmail": "a@b.dev", "termsUrl": "https://x.dev/t"} },
		"guide radius too big": func(m map[string]any) { m["guideProximity"] = map[string]any{"placeRadiusMeters": 99999} },
		"bad whatsapp": func(m map[string]any) {
			m["links"] = map[string]any{"supportEmail": "a@b.dev", "supportWhatsApp": "0771234567", "privacyUrl": "https://x.dev/p", "termsUrl": "https://x.dev/t"}
		},
	} {
		body := good()
		mutate(body)
		if code, out := call(superTok, http.MethodPut, "/admin/app-config", body); code != http.StatusBadRequest {
			t.Errorf("%s: PUT = %d %v, want 400", name, code, out)
		}
	}

	// Save.
	code, out = call(superTok, http.MethodPut, "/admin/app-config", good())
	if code != http.StatusOK {
		t.Fatalf("PUT /admin/app-config = %d %v", code, out)
	}
	saved := out["config"].(map[string]any)
	if saved["updatedBy"] != "super@acftest.dev" {
		t.Fatalf("updatedBy = %v", saved["updatedBy"])
	}
	if l := saved["links"].(map[string]any); l["supportWhatsApp"] != "+94771234567" {
		t.Fatalf("whatsapp not normalised: %v", l["supportWhatsApp"])
	}

	// The app sees it at once (this instance cleared its cache).
	app = publicApp()
	if a := app["android"].(map[string]any); a["minVersion"] != "1.2.0" || a["latestVersion"] != "1.3" {
		t.Fatalf("public android = %v", a)
	}
	if m := app["maintenance"].(map[string]any); m["enabled"] != true || m["message"] != "Back at 3pm" {
		t.Fatalf("public maintenance = %v", m)
	}
	if f := app["flags"].(map[string]any); f["local_guide"] != false || f["bookings"] != true {
		t.Fatalf("public flags = %v (unsent flags keep their default)", f)
	}
	// Guide proximity: never sent by this panel body, so defaults.
	if g := app["guideProximity"].(map[string]any); g["placeRadiusMeters"] != float64(domain.GuidePlaceRadiusDefault) || g["maxWatched"] != float64(domain.GuideMaxWatchedDefault) {
		t.Fatalf("public guideProximity = %v, want defaults", g)
	}
	if _, leaked := app["updatedBy"]; leaked {
		t.Fatal("public config leaks updatedBy")
	}

	// Flag enforcement on the API.
	code, out = call(travTok, http.MethodPost, "/guide/chat", map[string]any{"message": "hi"})
	if code != http.StatusServiceUnavailable || out["code"] != "feature_off" || out["flag"] != "local_guide" {
		t.Fatalf("guide chat with flag off = %d %v, want 503 feature_off", code, out)
	}
	if _, out := call(travTok, http.MethodPost, "/bookings", map[string]any{}); out["code"] == "feature_off" {
		t.Fatal("bookings blocked although its flag is on")
	}

	// Audit log.
	var changed string
	must(t, store.Pool.QueryRow(ctx, `
		SELECT metadata::text FROM admin_audit_log
		WHERE action = 'app_config.update' AND actor_id = 'usr_acf_super'
		ORDER BY created_at DESC LIMIT 1`).Scan(&changed))
	for _, want := range []string{`"local_guide": false`, `"maintenance"`, `"android"`, `"reason": "test"`} {
		if !containsJSON(changed, want) {
			t.Errorf("audit metadata %s missing %s", changed, want)
		}
	}

	// Turning the flag back on reopens the route.
	body := good()
	body["flags"] = map[string]any{"local_guide": true}
	body["maintenance"] = map[string]any{"enabled": false}
	if code, out := call(superTok, http.MethodPut, "/admin/app-config", body); code != http.StatusOK {
		t.Fatalf("PUT flag on = %d %v", code, out)
	}
	if _, out := call(travTok, http.MethodPost, "/guide/chat", map[string]any{"message": "hi"}); out["code"] == "feature_off" {
		t.Fatal("guide chat still blocked after turning the flag on")
	}
}

func containsJSON(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
