package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

// TestAdminTwoFactorAndAudit covers ClickUp "Admin security: 2FA for admins
// and audit-log every admin write": admins without TOTP are kept out of
// /admin until they enrol, can't switch it off, a super-admin can reset it,
// and every successful admin write leaves an audit entry.
func TestAdminTwoFactorAndAudit(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	run := time.Now().UnixNano()
	superEmail := fmt.Sprintf("sec-super%d@edgecase.test", run)
	cfg := config.Config{
		CORSOrigins:       []string{"*"},
		TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails:  []string{superEmail},
		AdminRequire2FA:   true,
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	super := domain.User{ID: fmt.Sprintf("usr_secsuper_%d", run), Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}
	other := domain.User{ID: fmt.Sprintf("usr_secother_%d", run), Email: fmt.Sprintf("sec-other%d@edgecase.test", run), PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}
	must(t, store.CreateUser(ctx, super))
	must(t, store.CreateUser(ctx, other))
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE actor_id=$1`, super.ID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []string{super.ID, other.ID})
	})
	tok := loginAs(t, srv, super.Email, "testpass123")

	// Before enrolling: /me says so, /admin is closed.
	var me map[string]any
	doReqJSON(t, srv, http.MethodGet, "/me", tok, nil, &me)
	if me["adminTwoFactorRequired"] != true {
		t.Fatalf("/me adminTwoFactorRequired = %v, want true", me["adminTwoFactorRequired"])
	}
	var out map[string]any
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/kpis", tok, nil, &out); code != http.StatusForbidden || out["code"] != "admin_2fa_required" {
		t.Fatalf("/admin/kpis before 2FA: %d %v, want 403 admin_2fa_required", code, out)
	}

	// Enrol.
	var setup struct {
		Secret string `json:"secret"`
	}
	if code := doReqJSON(t, srv, http.MethodPost, "/auth/2fa/setup", tok, map[string]any{}, &setup); code != http.StatusOK || setup.Secret == "" {
		t.Fatalf("2fa setup: %d", code)
	}
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	must(t, err)
	if c := doReqJSON(t, srv, http.MethodPost, "/auth/2fa/enable", tok, map[string]string{"code": code}, nil); c != http.StatusOK {
		t.Fatalf("2fa enable: %d", c)
	}
	me = nil
	doReqJSON(t, srv, http.MethodGet, "/me", tok, nil, &me)
	if _, set := me["adminTwoFactorRequired"]; set {
		t.Fatalf("/me still asks for 2FA after enrolling: %v", me["adminTwoFactorRequired"])
	}
	if c := doReqJSON(t, srv, http.MethodGet, "/admin/kpis", tok, nil, nil); c != http.StatusOK {
		t.Fatalf("/admin/kpis after 2FA: %d", c)
	}

	// Admins can't switch it off while it's required.
	out = nil
	if c := doReqJSON(t, srv, http.MethodPost, "/auth/2fa/disable", tok, map[string]string{"code": "000000"}, &out); c != http.StatusConflict || out["code"] != "admin_2fa_required" {
		t.Fatalf("2fa disable: %d %v, want 409 admin_2fa_required", c, out)
	}

	// Explicit audit: guide rate limit keeps its own entry, no generic one.
	before, err := store.GetGuideRateLimitRPM(ctx)
	must(t, err)
	if c := doReqJSON(t, srv, http.MethodPut, "/admin/local-guide/rate-limit", tok, map[string]int{"rateLimitRPM": before}, nil); c != http.StatusOK {
		t.Fatalf("guide rate limit: %d", c)
	}
	// Generic audit: deleting a quest schedule has no entry of its own.
	if c := doReqJSON(t, srv, http.MethodDelete, "/admin/quests/schedules/2099-01-01", tok, nil, nil); c >= 400 {
		t.Fatalf("delete quest schedule: %d", c)
	}
	// Failed writes are not logged.
	doReqJSON(t, srv, http.MethodPut, "/admin/local-guide/rate-limit", tok, map[string]int{"rateLimitRPM": 0}, nil)
	// Marking notifications read is not worth an entry.
	doReqJSON(t, srv, http.MethodPost, "/admin/notifications/read", tok, map[string]any{}, nil)

	// Super-admin resets another admin's 2FA.
	must(t, store.EnableUserTOTP(ctx, other.ID, "enc-secret"))
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/access-control/users/"+other.ID+"/reset-2fa", tok, map[string]string{}, nil); c != http.StatusBadRequest {
		t.Fatalf("reset without reason: %d, want 400", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/access-control/users/"+super.ID+"/reset-2fa", tok, map[string]string{"reason": "test"}, nil); c != http.StatusConflict {
		t.Fatalf("reset own 2FA: %d, want 409", c)
	}
	if c := doReqJSON(t, srv, http.MethodPost, "/admin/access-control/users/"+other.ID+"/reset-2fa", tok, map[string]string{"reason": "lost phone"}, nil); c != http.StatusOK {
		t.Fatalf("reset other admin's 2FA: %d", c)
	}
	got, err := store.UserByID(ctx, other.ID)
	must(t, err)
	if got.TOTPEnabled {
		t.Fatal("other admin still has 2FA on after reset")
	}
	var admins []map[string]any
	doReqJSON(t, srv, http.MethodGet, "/admin/access-control/admins", tok, nil, &admins)
	seen := false
	for _, a := range admins {
		if a["id"] == super.ID {
			seen = true
			if a["totpEnabled"] != true {
				t.Errorf("admins list totpEnabled for super = %v, want true", a["totpEnabled"])
			}
		}
	}
	if !seen {
		t.Error("super-admin missing from the admins list")
	}

	entries, err := store.AdminAuditLogs(ctx, 0, "", super.ID, 100)
	must(t, err)
	counts := map[string]int{}
	var generic domain.AdminAuditLog
	for _, e := range entries {
		counts[e.Action]++
		if e.Action == "admin.write" {
			generic = e
		}
	}
	for _, want := range []string{"admin.2fa_enabled", "local_guide.rate_limit", "admin.2fa_reset"} {
		if counts[want] != 1 {
			t.Errorf("audit %s: %d entries, want 1 (all: %v)", want, counts[want], counts)
		}
	}
	if counts["admin.write"] != 1 {
		t.Fatalf("generic audit entries = %d, want 1 (quest schedule only); all: %v", counts["admin.write"], counts)
	}
	var meta struct {
		Method string            `json:"method"`
		Route  string            `json:"route"`
		Params map[string]string `json:"params"`
	}
	must(t, json.Unmarshal(generic.Metadata, &meta))
	if generic.TargetType != "quests" || generic.TargetID != "2099-01-01" || meta.Method != "DELETE" ||
		meta.Route != "/admin/quests/schedules/{date}" || meta.Params["date"] != "2099-01-01" {
		t.Errorf("generic entry = %+v meta %+v", generic, meta)
	}
}
