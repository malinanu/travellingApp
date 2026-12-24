package httpapi_test

// Regression tests for the 2026-12 security audit fixes (batch 1). Same
// real-Postgres pattern as the other integration tests.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

// H1: /media/confirm only accepts keys the caller was issued by presign.
func TestMediaConfirmRequiresIssuedKey(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	purgeMediaTestData(t, store, ctx)
	t.Cleanup(func() {
		purgeMediaTestData(t, store, ctx)
		store.Pool.Exec(ctx, `DELETE FROM pending_uploads WHERE uploaded_by LIKE 'usr_media_%'`)
	})

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	v1 := domain.Vendor{ID: "ven_media_1", Name: "Media One", Category: "coffee", Town: "Ella", Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: now}
	must(t, store.UpsertVendor(ctx, v1))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_media_owner1", Email: "owner1@mediatest.dev", PasswordHash: pw, Role: domain.RoleVendor, VendorID: &v1.ID, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_media_traveller", Email: "traveller@mediatest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_media_curated", Name: "Contrib Spot", Data: []byte("{}")}))

	srv, up := newMediaTestServer(t, store, true)
	defer srv.Close()
	owner := loginAs(t, srv, "owner1@mediatest.dev", "testpass123")
	traveller := loginAs(t, srv, "traveller@mediatest.dev", "testpass123")

	// The vendor uploads a private document.
	var pre map[string]any
	if code := doReqJSON(t, srv, http.MethodPost, "/media/presign", owner, map[string]any{"ownerType": "vendor", "ownerId": v1.ID, "role": "doc", "contentType": "application/pdf", "size": 1000}, &pre); code != http.StatusOK {
		t.Fatalf("presign: %d", code)
	}
	vendorKey := pre["key"].(string)

	t.Run("another user can't confirm the vendor's key as their own", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/media/confirm", traveller, map[string]any{"key": vendorKey, "ownerType": "user", "ownerId": "usr_media_traveller", "role": "avatar"})
		if code != http.StatusForbidden {
			t.Fatalf("want 403, got %d", code)
		}
		// A failing role used to make the server delete the named object.
		code = doReq(t, srv, http.MethodPost, "/media/confirm", traveller, map[string]any{"key": vendorKey, "ownerType": "user", "ownerId": "usr_media_traveller", "role": "promo"})
		if code != http.StatusForbidden {
			t.Fatalf("want 403, got %d", code)
		}
		for _, k := range up.deleted {
			if k == vendorKey {
				t.Fatal("the vendor's object was deleted by another user")
			}
		}
	})

	t.Run("the issued key can't be confirmed under another role", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/media/confirm", owner, map[string]any{"key": vendorKey, "ownerType": "vendor", "ownerId": v1.ID, "role": "cover"})
		if code != http.StatusForbidden {
			t.Fatalf("want 403, got %d", code)
		}
	})

	t.Run("the owner confirms once; a replay is refused", func(t *testing.T) {
		// The mismatched attempt above consumed the issue, so presign again.
		doReqJSON(t, srv, http.MethodPost, "/media/presign", owner, map[string]any{"ownerType": "vendor", "ownerId": v1.ID, "role": "doc", "contentType": "application/pdf", "size": 1000}, &pre)
		key := pre["key"].(string)
		body := map[string]any{"key": key, "ownerType": "vendor", "ownerId": v1.ID, "role": "doc"}
		if code := doReq(t, srv, http.MethodPost, "/media/confirm", owner, body); code != http.StatusOK {
			t.Fatalf("confirm: %d", code)
		}
		if code := doReq(t, srv, http.MethodPost, "/media/confirm", owner, body); code != http.StatusForbidden {
			t.Fatalf("replay: want 403, got %d", code)
		}
	})

	t.Run("travellers can't presign single-value roles on a place", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/media/presign", traveller, map[string]any{"ownerType": "place", "ownerId": "plc_media_curated", "role": "cover", "contentType": "image/jpeg", "size": 1000})
		if code != http.StatusForbidden {
			t.Fatalf("want 403, got %d", code)
		}
	})

	t.Run("owner ids with path characters are rejected", func(t *testing.T) {
		code := doReq(t, srv, http.MethodPost, "/media/presign", traveller, map[string]any{"ownerType": "place", "ownerId": "../vendor/ven_media_1", "role": "contrib", "contentType": "image/jpeg", "size": 1000})
		if code != http.StatusBadRequest {
			t.Fatalf("want 400, got %d", code)
		}
	})
}

// H3: a password reset ends every session, so a stolen refresh token dies.
func TestPasswordResetRevokesRefreshTokens(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	run := time.Now().UnixNano()
	email := fmt.Sprintf("reset%d@edgecase.test", run)
	pw, _ := auth.HashPassword("testpass123")
	u := domain.User{ID: fmt.Sprintf("usr_reset_%d", run), Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}
	must(t, store.CreateUser(ctx, u))
	t.Cleanup(func() { store.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID) })

	_, login := doJSON(t, http.MethodPost, srv.URL+"/auth/login", "", map[string]string{"email": email, "password": "testpass123"})
	stolen, _ := login["refreshToken"].(string)
	if stolen == "" {
		t.Fatal("no refresh token")
	}

	raw := fmt.Sprintf("rawtoken%d", run)
	sum := sha256.Sum256([]byte(raw))
	must(t, store.CreatePasswordResetToken(ctx, fmt.Sprintf("prt_%d", run), u.ID, hex.EncodeToString(sum[:]), time.Now().Add(time.Hour)))
	if code, out := doJSON(t, http.MethodPost, srv.URL+"/auth/reset-password", "", map[string]string{"token": raw, "newPassword": "a-much-better-pass-42"}); code != http.StatusOK {
		t.Fatalf("reset: %d %v", code, out)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/auth/refresh", "", map[string]string{"refreshToken": stolen}); code != http.StatusUnauthorized {
		t.Fatalf("refresh after reset: want 401, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, srv.URL+"/auth/reset-password", "", map[string]string{"token": raw, "newPassword": "another-good-pass-43"}); code != http.StatusBadRequest {
		t.Fatalf("token reuse: want 400, got %d", code)
	}
}

// H2: listing someone in your group doesn't reveal their email or position
// unless they listed you back.
func TestGroupMembersNeedMutualListing(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	run := time.Now().UnixNano()
	pw, _ := auth.HashPassword("testpass123")
	mk := func(tag string) domain.User {
		u := domain.User{ID: fmt.Sprintf("usr_grp_%s_%d", tag, run), Email: fmt.Sprintf("grp%s%d@edgecase.test", tag, run), Name: tag, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}
		must(t, store.CreateUser(ctx, u))
		return u
	}
	stalker, victim := mk("stalker"), mk("victim")
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM groups WHERE owner_id = ANY($1)`, []string{stalker.ID, victim.ID})
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []string{stalker.ID, victim.ID})
	})
	sTok := loginAs(t, srv, stalker.Email, "testpass123")
	vTok := loginAs(t, srv, victim.Email, "testpass123")

	// The victim shares location and has a fresh position.
	doJSON(t, http.MethodPut, srv.URL+"/me/privacy", vTok, map[string]any{"shareLocation": true})
	if code, _ := doJSON(t, http.MethodPut, srv.URL+"/me/location", vTok, map[string]any{"lat": 6.9, "lng": 79.86}); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("location: %d", code)
	}

	member := func() map[string]any {
		_, g := doJSON(t, http.MethodGet, srv.URL+"/me/group", sTok, nil)
		ms, _ := g["members"].([]any)
		if len(ms) != 1 {
			t.Fatalf("want 1 member, got %v", g)
		}
		return ms[0].(map[string]any)
	}

	doJSON(t, http.MethodPut, srv.URL+"/me/group", sTok, map[string]any{"name": "x", "code": "", "memberIds": []string{victim.ID}})
	m := member()
	if m["email"] != "" || m["lat"] != nil {
		t.Fatalf("one-sided listing leaked details: %v", m)
	}

	doJSON(t, http.MethodPut, srv.URL+"/me/group", vTok, map[string]any{"name": "y", "code": "", "memberIds": []string{stalker.ID}})
	m = member()
	if m["email"] != victim.Email || m["lat"] == nil {
		t.Fatalf("mutual listing should share details: %v", m)
	}

	doJSON(t, http.MethodPut, srv.URL+"/me/privacy", vTok, map[string]any{"visibleToGroup": false})
	if m = member(); m["email"] != "" || m["lat"] != nil {
		t.Fatalf("visibleToGroup=false still shared details: %v", m)
	}
}

// H6: every admin route that isn't on the any-admin list refuses an admin
// who holds no permissions. A new route without a permission fails here.
func TestAdminRoutesNamePermissions(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{}
	h := httpapi.New(store, tokens, cfg).Router(cfg)
	srv := httptest.NewServer(h)
	defer srv.Close()

	run := time.Now().UnixNano()
	pw, _ := auth.HashPassword("testpass123")
	u := domain.User{ID: fmt.Sprintf("usr_noperm_%d", run), Email: fmt.Sprintf("noperm%d@edgecase.test", run), PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}
	must(t, store.CreateUser(ctx, u))
	t.Cleanup(func() { store.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, u.ID) })
	tok := loginAs(t, srv, u.Email, "testpass123")

	anyAdmin := map[string]bool{
		"GET /admin/kpis": true, "GET /admin/analytics": true, "GET /admin/search": true,
		"GET /admin/content/review-count": true, "GET /admin/growth": true,
		"GET /admin/notifications": true, "POST /admin/notifications/read": true,
		"GET /admin/ops/attention":          true,
		"GET /admin/access-control/catalog": true,
	}
	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("router is %T, not chi.Routes", h)
	}
	checked := 0
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/admin") || anyAdmin[method+" "+route] {
			return nil
		}
		path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(route, "x")
		var body any
		if method != http.MethodGet && method != http.MethodDelete {
			body = map[string]any{}
		}
		// One request per admin route, now past the global per-IP limit
		// (rate_limit_rpm, 200 by default), so each request comes from its
		// own address through the loopback proxy header; the limiter would
		// otherwise answer 429 before the permission check runs.
		if code := doReqFrom(t, srv, method, path, tok, body, fmt.Sprintf("198.51.%d.%d", 100+checked/250, 1+checked%250)); code != http.StatusForbidden {
			t.Errorf("%s %s: admin without permissions got %d, want 403", method, route, code)
		}
		checked++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d admin routes checked; the walk is broken", checked)
	}
}

// grantAllAdmin gives a test admin every Command Center permission, for
// tests about what an admin can do rather than who may do it.
func grantAllAdmin(t *testing.T, store *postgres.Store, userID string) {
	t.Helper()
	if _, err := store.Pool.Exec(context.Background(), `UPDATE users SET admin_permissions='{*}' WHERE id=$1`, userID); err != nil {
		t.Fatalf("grant admin permissions: %v", err)
	}
}

// Batch 2: operator setup links, email change, vendor team, sessions, takedown.
func TestAuditBatch2(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()
	run := time.Now().UnixNano()
	superEmail := fmt.Sprintf("super%d@edgecase.test", run)
	cfg := config.Config{AdminAppURL: "http://admin.test", VendorAppURL: "http://vendor.test", SuperAdminEmails: []string{superEmail}}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	venID := fmt.Sprintf("ven_b2_%d", run)
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: venID, Name: "B2", Category: "coffee", Town: "Ella", Status: domain.VendorApproved, Tier: "growth", Flags: []string{}, SubmittedAt: time.Now()}))
	mk := func(tag string, role domain.Role, vrole string) domain.User {
		u := domain.User{ID: fmt.Sprintf("usr_b2_%s_%d", tag, run), Email: fmt.Sprintf("b2%s%d@edgecase.test", tag, run), PasswordHash: pw, Role: role, VendorRole: vrole, CreatedAt: time.Now()}
		if role == domain.RoleVendor {
			u.VendorID = &venID
		}
		must(t, store.CreateUser(ctx, u))
		return u
	}
	super := domain.User{ID: fmt.Sprintf("usr_b2_super_%d", run), Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}
	must(t, store.CreateUser(ctx, super))
	owner := mk("owner", domain.RoleVendor, domain.VendorRoleOwner)
	staff := mk("staff", domain.RoleVendor, domain.VendorRoleStaff)
	trav := mk("trav", domain.RoleTraveller, "")
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, venID)
		store.Pool.Exec(ctx, `DELETE FROM vendor_invites WHERE vendor_id=$1`, venID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE $1 OR email LIKE $2`, fmt.Sprintf("usr_b2_%%_%d", run), fmt.Sprintf("%%%d@edgecase.test", run))
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, venID)
	})
	superTok := loginAs(t, srv, superEmail, "testpass123")
	ownerTok := loginAs(t, srv, owner.Email, "testpass123")
	staffTok := loginAs(t, srv, staff.Email, "testpass123")

	t.Run("new operators get a setup link, never a default password", func(t *testing.T) {
		email := fmt.Sprintf("b2op%d@edgecase.test", run)
		code, out := doJSON(t, http.MethodPost, srv.URL+"/admin/access-control/users", superTok, map[string]any{"email": email, "reason": "new hire"})
		if code != http.StatusCreated {
			t.Fatalf("add operator: %d %v", code, out)
		}
		if link, _ := out["setupLink"].(string); !strings.HasPrefix(link, "http://admin.test/login?resetToken=") {
			t.Errorf("want a setup link when mail is off, got %v", out)
		}
		if code, _ := doJSON(t, http.MethodPost, srv.URL+"/auth/login", "", map[string]string{"email": email, "password": "spotto123"}); code == http.StatusOK {
			t.Error("the old default password still works")
		}
	})

	t.Run("promoting an existing account locks out whoever registered it", func(t *testing.T) {
		code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/access-control/users", superTok, map[string]any{"email": trav.Email, "reason": "promote"})
		if code != http.StatusOK {
			t.Fatalf("promote: %d", code)
		}
		if code, _ := doJSON(t, http.MethodPost, srv.URL+"/auth/login", "", map[string]string{"email": trav.Email, "password": "testpass123"}); code == http.StatusOK {
			t.Error("the pre-registered password still signs in to the new admin account")
		}
	})

	t.Run("email change needs the password and can't take a super-admin address", func(t *testing.T) {
		newEmail := fmt.Sprintf("b2moved%d@edgecase.test", run)
		if code, _ := doJSON(t, http.MethodPut, srv.URL+"/me/contact", ownerTok, map[string]any{"name": "x", "email": newEmail}); code != http.StatusBadRequest {
			t.Errorf("contact email change: want 400, got %d", code)
		}
		if code, _ := doJSON(t, http.MethodPut, srv.URL+"/me/email", ownerTok, map[string]any{"email": newEmail, "currentPassword": "wrong"}); code != http.StatusUnauthorized {
			t.Errorf("wrong password: want 401, got %d", code)
		}
		if code, _ := doJSON(t, http.MethodPut, srv.URL+"/me/email", ownerTok, map[string]any{"email": superEmail + ".x", "currentPassword": "testpass123"}); code != http.StatusOK {
			t.Errorf("valid change: got %d", code)
		}
		if code, _ := doJSON(t, http.MethodPut, srv.URL+"/me/email", staffTok, map[string]any{"email": strings.ToUpper(superEmail), "currentPassword": "testpass123"}); code != http.StatusConflict {
			t.Errorf("super-admin address: want 409, got %d", code)
		}
	})

	t.Run("staff can't see invite codes", func(t *testing.T) {
		ownerTok = loginAs(t, srv, superEmail+".x", "testpass123")
		if code, _ := doJSON(t, http.MethodPost, srv.URL+"/vendor/team/invite", ownerTok, map[string]any{"role": "manager"}); code != http.StatusCreated {
			t.Fatalf("invite: %d", code)
		}
		_, team := doJSON(t, http.MethodGet, srv.URL+"/vendor/team", staffTok, nil)
		for _, inv := range team["invites"].([]any) {
			if c := inv.(map[string]any)["code"]; c != "" && c != nil {
				t.Fatalf("staff saw invite code %v", c)
			}
		}
	})

	t.Run("removed members and signed-out sessions lose access at once", func(t *testing.T) {
		if code, _ := doJSON(t, http.MethodDelete, srv.URL+"/vendor/team/members/"+staff.ID, ownerTok, nil); code != http.StatusOK && code != http.StatusNoContent {
			t.Fatalf("remove: %d", code)
		}
		if code, _ := doJSON(t, http.MethodGet, srv.URL+"/vendor/team", staffTok, nil); code != http.StatusUnauthorized {
			t.Errorf("removed member: want 401, got %d", code)
		}
		_, login := doJSON(t, http.MethodPost, srv.URL+"/auth/login", "", map[string]string{"email": superEmail + ".x", "password": "testpass123"})
		access, refresh := login["token"].(string), login["refreshToken"].(string)
		doJSON(t, http.MethodPost, srv.URL+"/auth/logout", "", map[string]string{"refreshToken": refresh})
		if code, _ := doJSON(t, http.MethodGet, srv.URL+"/me", access, nil); code != http.StatusUnauthorized {
			t.Errorf("access token after logout: want 401, got %d", code)
		}
	})

	t.Run("vendors can't undo an admin offer takedown", func(t *testing.T) {
		code, offer := doJSON(t, http.MethodPost, srv.URL+"/vendor/offers", ownerTok, map[string]any{"title": "Deal", "type": "percent", "value": "10", "status": "live"})
		if code != http.StatusCreated {
			t.Fatalf("create offer: %d %v", code, offer)
		}
		id := offer["id"].(string)
		if code, _ := doJSON(t, http.MethodPost, srv.URL+"/admin/offers/"+id+"/takedown", superTok, map[string]any{"reason": "spam"}); code != http.StatusOK {
			t.Fatalf("takedown: %d", code)
		}
		doJSON(t, http.MethodPatch, srv.URL+"/vendor/offers/"+id+"/status", ownerTok, map[string]any{"status": "live"})
		doJSON(t, http.MethodPut, srv.URL+"/vendor/offers/"+id, ownerTok, map[string]any{"title": "Deal", "type": "percent", "value": "10", "status": "live"})
		var st string
		store.Pool.QueryRow(ctx, `SELECT status FROM offers WHERE id=$1`, id).Scan(&st)
		if st != "ended" {
			t.Errorf("taken-down offer is %q again", st)
		}
		if code, _ := doJSON(t, http.MethodPatch, srv.URL+"/vendor/offers/"+id+"/status", ownerTok, map[string]any{"status": "bogus"}); code != http.StatusBadRequest {
			t.Errorf("unknown status: want 400, got %d", code)
		}
	})
}

// doReqFrom is doReq sent as if from client ip: srv's peer is loopback, a
// trusted proxy, so the limiters key on X-Forwarded-For.
func doReqFrom(t *testing.T, srv *httptest.Server, method, path, token string, body any, ip string) int {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+path, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}
