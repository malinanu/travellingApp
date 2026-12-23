package httpapi_test

import (
	"context"
	"fmt"
	"io"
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

// TestAdminSystemHealth covers ClickUp "Crash reporting, uptime monitoring and
// admin System health page": the page's data, permissions, and that no
// secret value ever appears in it.
func TestAdminSystemHealth(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	run := time.Now().UnixNano()
	superEmail := fmt.Sprintf("health-super%d@edgecase.test", run)
	cfg := config.Config{
		CORSOrigins: []string{"*"}, TOTPEncryptionKey: make([]byte, 32), SuperAdminEmails: []string{superEmail},
		GeminiAPIKey: "gemini-secret-value", PayHereMerchantID: "m1", PayHereMerchantSecret: "payhere-secret-value", PayHereSandbox: true,
	}
	s := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(s.Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	mk := func(name string) domain.User {
		u := domain.User{ID: fmt.Sprintf("usr_health%s_%d", name, run), Email: fmt.Sprintf("health-%s%d@edgecase.test", name, run), PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}
		if name == "super" {
			u.Email = superEmail
		}
		must(t, store.CreateUser(ctx, u))
		return u
	}
	super, plain := mk("super"), mk("plain")
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id = ANY($1)`, []string{super.ID, plain.ID})
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []string{super.ID, plain.ID})
	})
	tok := loginAs(t, srv, super.Email, "testpass123")
	plainTok := loginAs(t, srv, plain.Email, "testpass123")

	if code := doReqJSON(t, srv, http.MethodGet, "/admin/system/health", plainTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without system.health got %d, want 403", code)
	}
	// Some traffic for the metrics: a 404 and two good requests.
	doReqJSON(t, srv, http.MethodGet, "/admin/no-such-route", tok, nil, nil)
	doReqJSON(t, srv, http.MethodGet, "/me", tok, nil, nil)

	var out struct {
		Status    string `json:"status"`
		Instance  string `json:"instance"`
		Build     struct{ Revision string } `json:"build"`
		Checks    []struct{ Name, Status, Detail string }
		Database  *struct {
			LatestMigration   string `json:"latestMigration"`
			MigrationsApplied int64  `json:"migrationsApplied"`
			PoolMax           int32  `json:"poolMax"`
			SizeBytes         int64  `json:"sizeBytes"`
		} `json:"database"`
		HTTP struct {
			Requests     int64 `json:"requests"`
			ClientErrors int64 `json:"clientErrors"`
			PerMinute    []any `json:"perMinute"`
		} `json:"http"`
		Integrations []struct {
			Name       string
			Configured bool
			Note       string
		}
		Runtime map[string]any
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/system/health", tok, nil, &out); code != http.StatusOK {
		t.Fatalf("system health = %d", code)
	}
	if out.Status == "" || out.Status == "down" || out.Build.Revision == "" || out.Runtime["goroutines"] == nil {
		t.Fatalf("unexpected status/build/runtime: %+v", out)
	}
	checks := map[string]string{}
	for _, c := range out.Checks {
		checks[c.Name] = c.Status
	}
	if checks["Database"] != "ok" && checks["Database"] != "degraded" {
		t.Fatalf("database check = %q", checks["Database"])
	}
	if checks["Error reporting"] != "off" {
		t.Fatalf("error reporting check = %q, want off without SENTRY_DSN", checks["Error reporting"])
	}
	if out.Database == nil || out.Database.MigrationsApplied == 0 || out.Database.LatestMigration == "" || out.Database.PoolMax == 0 || out.Database.SizeBytes == 0 {
		t.Fatalf("database details missing: %+v", out.Database)
	}
	if out.HTTP.Requests < 3 || out.HTTP.ClientErrors < 1 || len(out.HTTP.PerMinute) != 60 {
		t.Fatalf("http metrics = %+v", out.HTTP)
	}
	byName := map[string]struct {
		on   bool
		note string
	}{}
	for _, i := range out.Integrations {
		byName[i.Name] = struct {
			on   bool
			note string
		}{i.Configured, i.Note}
	}
	if !byName["Gemini AI"].on || byName["Payments (PayHere)"].note != "sandbox" || byName["Payments (PayPal)"].on {
		t.Fatalf("integrations = %+v", out.Integrations)
	}

	// No secret value is ever echoed.
	raw := getRaw(t, srv, "/admin/system/health", tok)
	for _, secret := range []string{"gemini-secret-value", "payhere-secret-value", "test-secret-"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("system health leaked %q", secret)
		}
	}
}

func getRaw(t *testing.T, srv *httptest.Server, path, tok string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}
