package httpapi_test

// Self-service account deletion (DELETE /me), used by the app's Delete
// account button.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestDeleteOwnAccount(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32)}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM saved_places WHERE user_id LIKE 'usr_del_%'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_del_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_del_t", Email: "t@deltest.dev", Name: "T", Role: domain.RoleTraveller},
		{ID: "usr_del_admin", Email: "admin@deltest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	travTok := loginAs(t, srv, "t@deltest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@deltest.dev", "testpass123")

	var out map[string]any
	if code := doReqJSON(t, srv, http.MethodDelete, "/me", adminTok, nil, &out); code != http.StatusConflict || out["code"] != "delete_needs_support" {
		t.Fatalf("admin DELETE /me = %d %v, want 409 delete_needs_support", code, out)
	}
	if _, err := store.UserByID(ctx, "usr_del_admin"); err != nil {
		t.Fatalf("admin account was deleted: %v", err)
	}

	out = nil
	if code := doReqJSON(t, srv, http.MethodDelete, "/me", travTok, nil, &out); code != http.StatusOK || out["deleted"] != true {
		t.Fatalf("traveller DELETE /me = %d %v", code, out)
	}
	if _, err := store.UserByID(ctx, "usr_del_t"); err == nil {
		t.Fatal("traveller still exists after DELETE /me")
	}
	if code := doReqJSON(t, srv, http.MethodGet, "/me", travTok, nil, nil); code == http.StatusOK {
		t.Fatal("deleted traveller's token still works")
	}
}
