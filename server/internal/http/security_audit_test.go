package httpapi_test

// Regression tests for the 2026-12 security audit fixes (batch 1). Same
// real-Postgres pattern as the other integration tests.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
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
