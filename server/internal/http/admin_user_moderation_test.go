package httpapi_test

// Suspend, ban and reinstate (admin_user_moderation.go). Real Postgres like
// the other admin tests; skips when it can't connect.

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

func TestAdminSuspendBanReinstate(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{"super@modtest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_id LIKE 'usr_mod_%'`)
		store.Pool.Exec(ctx, `DELETE FROM media WHERE id LIKE 'med_mod_%'`)
		store.Pool.Exec(ctx, `DELETE FROM reviews WHERE id LIKE 'rev_mod_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_mod_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_mod_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	now := time.Now()
	for _, u := range []domain.User{
		{ID: "usr_mod_super", Email: "super@modtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_mod_admin", Email: "admin@modtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_mod_trav", Email: "trav@modtest.dev", Name: "Mod Traveller", Role: domain.RoleTraveller},
	} {
		u.PasswordHash, u.CreatedAt = pw, now
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@modtest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@modtest.dev", "testpass123")
	travTok := loginAs(t, srv, "trav@modtest.dev", "testpass123")

	post := func(tok, path string, body map[string]any) (int, map[string]any) {
		t.Helper()
		var out map[string]any
		code := doReqJSON(t, srv, http.MethodPost, path, tok, body, &out)
		return code, out
	}
	login := func() (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"email": "trav@modtest.dev", "password": "testpass123"})
		res, err := http.Post(srv.URL+"/auth/login", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}

	// An admin without users.suspend is refused.
	if code, _ := post(adminTok, "/admin/users/usr_mod_trav/suspend", map[string]any{"days": 3, "reason": "spam"}); code != http.StatusForbidden {
		t.Fatalf("suspend without permission: %d, want 403", code)
	}
	// Admin accounts can't be suspended here.
	if code, _ := post(superTok, "/admin/users/usr_mod_admin/suspend", map[string]any{"days": 3, "reason": "x"}); code != http.StatusBadRequest {
		t.Fatalf("suspend an admin: %d, want 400", code)
	}
	if code, _ := post(superTok, "/admin/users/usr_mod_trav/suspend", map[string]any{"days": 0, "reason": "spam"}); code != http.StatusBadRequest {
		t.Fatalf("suspend 0 days: %d, want 400", code)
	}

	// Suspend: the existing token stops working and sign-in is refused.
	if code, out := post(superTok, "/admin/users/usr_mod_trav/suspend", map[string]any{"days": 3, "reason": "Spam reviews"}); code != http.StatusOK {
		t.Fatalf("suspend: %d %v", code, out)
	}
	if code := doReq(t, srv, http.MethodGet, "/me", travTok, nil); code != http.StatusUnauthorized {
		t.Fatalf("old token after suspend: %d, want 401", code)
	}
	code, out := login()
	if code != http.StatusForbidden || out["code"] != "account_suspended" || out["suspendedUntil"] == nil {
		t.Fatalf("login while suspended: %d %v", code, out)
	}

	// A suspension past its date is lifted on the next sign-in.
	store.Pool.Exec(ctx, `UPDATE users SET suspended_until = now() - interval '1 minute' WHERE id = 'usr_mod_trav'`)
	if code, out := login(); code != http.StatusOK {
		t.Fatalf("login after suspension ended: %d %v", code, out)
	}
	st, err := store.UserAccountStanding(ctx, "usr_mod_trav")
	must(t, err)
	if st.Status != domain.AccountActive {
		t.Fatalf("status after expiry = %s, want active", st.Status)
	}

	// Ban with hideContent hides their review and photo from the place.
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_mod_a", Name: "Mod Cafe", Data: json.RawMessage(`{"category":"coffee","lat":6.9,"lng":79.8}`)}))
	must(t, store.UpsertReview(ctx, domain.Review{ID: "rev_mod_a", PlaceID: "plc_mod_a", TravellerID: "usr_mod_trav", Rating: 1, Text: "bad", CreatedAt: now}))
	_, err = store.Pool.Exec(ctx, `INSERT INTO media (id, owner_type, owner_id, kind, role, object_key, url, content_type, uploaded_by)
		VALUES ('med_mod_a', 'review', 'rev_mod_a', 'image', 'review', 'k/mod_a', 'https://x/mod_a', 'image/jpeg', 'usr_mod_trav')`)
	must(t, err)
	if code, out := post(superTok, "/admin/users/usr_mod_trav/ban", map[string]any{"reason": "Harassment", "hideContent": true}); code != http.StatusOK || out["reviewsHidden"] != float64(1) || out["photosHidden"] != float64(1) {
		t.Fatalf("ban: %d %v", code, out)
	}
	if reviews, _ := store.ReviewsByPlace(ctx, "plc_mod_a"); len(reviews) != 0 {
		t.Fatalf("banned author's review still listed: %+v", reviews)
	}
	if photos, _ := store.ReviewPhotos(ctx, []string{"rev_mod_a"}); len(photos["rev_mod_a"]) != 0 {
		t.Fatalf("banned author's photo still listed")
	}
	if code, out := login(); code != http.StatusForbidden || out["code"] != "account_banned" {
		t.Fatalf("login while banned: %d %v", code, out)
	}

	// The users list filters by status.
	var banned []map[string]any
	if code := doReqJSON(t, srv, http.MethodGet, "/admin/users?status=banned&q=modtest", superTok, nil, &banned); code != http.StatusOK || len(banned) != 1 || banned[0]["accountStatus"] != "banned" {
		t.Fatalf("filter banned: %d %v", code, banned)
	}

	// Reinstate with showContent brings everything back.
	if code, out := post(superTok, "/admin/users/usr_mod_trav/reinstate", map[string]any{"reason": "Appeal accepted", "showContent": true}); code != http.StatusOK || out["reviewsShown"] != float64(1) {
		t.Fatalf("reinstate: %d %v", code, out)
	}
	if code, out := login(); code != http.StatusOK {
		t.Fatalf("login after reinstate: %d %v", code, out)
	}
	if reviews, _ := store.ReviewsByPlace(ctx, "plc_mod_a"); len(reviews) != 1 {
		t.Fatalf("review not back after reinstate: %d", len(reviews))
	}

	// Every action is in the audit log with its reason.
	logs, err := store.AuditLogsByTarget(ctx, "user", "usr_mod_trav", 20)
	must(t, err)
	seen := map[string]bool{}
	for _, l := range logs {
		var meta map[string]any
		json.Unmarshal(l.Metadata, &meta)
		if meta["reason"] == "" || meta["reason"] == nil {
			t.Errorf("audit %s has no reason", l.Action)
		}
		seen[l.Action] = true
	}
	for _, a := range []string{"user.suspend", "user.ban", "user.reinstate"} {
		if !seen[a] {
			t.Errorf("audit log missing %s (have %v)", a, seen)
		}
	}
}
