package httpapi_test

// The override memory endpoints against the real store (skips without a
// database, see mustConnect).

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

func overrideCall(t *testing.T, srv *httptest.Server, token, method, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	if body == nil {
		b = nil
	}
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestOverrideSuggestionEndpoints(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	const id, email = "usr_test_override_memory", "override-memory@onboarding.test"
	_ = store.DeleteUser(ctx, id)
	must(t, store.CreateUser(ctx, domain.User{ID: id, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	t.Cleanup(func() { _ = store.DeleteUser(context.Background(), id) })
	token := loginAs(t, srv, email, "testpass123")

	premium := map[string]any{"key": "budget_tier", "value": "3"}
	post := func(session string, overrides ...map[string]any) {
		t.Helper()
		if overrides == nil {
			overrides = []map[string]any{}
		}
		st, out := overrideCall(t, srv, token, http.MethodPost, "/me/override-events",
			map[string]any{"session_id": session, "overrides": overrides})
		if st != http.StatusNoContent {
			t.Fatalf("POST /me/override-events: %d %v", st, out)
		}
		time.Sleep(5 * time.Millisecond) // distinct session start times
	}
	suggestion := func() map[string]any {
		t.Helper()
		st, out := overrideCall(t, srv, token, http.MethodGet, "/me/override-suggestion", nil)
		if st != http.StatusOK {
			t.Fatalf("GET /me/override-suggestion: %d %v", st, out)
		}
		s, _ := out["suggestion"].(map[string]any)
		return s
	}

	// Bad input is refused.
	if st, _ := overrideCall(t, srv, token, http.MethodPost, "/me/override-events",
		map[string]any{"session_id": "x", "overrides": []any{}}); st != http.StatusBadRequest {
		t.Fatalf("short session id: %d", st)
	}
	if st, _ := overrideCall(t, srv, token, http.MethodPost, "/me/override-events",
		map[string]any{"session_id": "sess_bad_value", "overrides": []any{map[string]any{"key": "budget_tier", "value": "7"}}}); st != http.StatusBadRequest {
		t.Fatalf("bad value: %d", st)
	}

	// 2 of 3 sessions: nothing; the same session reported twice counts once.
	post("sess_one_00000001", premium)
	post("sess_one_00000001", premium)
	post("sess_two_00000002")
	post("sess_three_000003", premium)
	if s := suggestion(); s != nil {
		t.Fatalf("2 sessions suggested %v", s)
	}
	// 3 of the last 4: ask.
	post("sess_four_0000004", premium)
	s := suggestion()
	if s == nil || s["key"] != "budget_tier" || s["value"] != "3" || s["current"] != "2" {
		t.Fatalf("want budget 3 suggestion, got %v", s)
	}

	// No thanks: not asked again.
	if st, out := overrideCall(t, srv, token, http.MethodPost, "/me/override-suggestion/decline",
		map[string]any{"key": "budget_tier"}); st != http.StatusNoContent {
		t.Fatalf("decline: %d %v", st, out)
	}
	if s := suggestion(); s != nil {
		t.Fatalf("asked again after No thanks: %v", s)
	}

	// Yes, update: writes the profile.
	st, out := overrideCall(t, srv, token, http.MethodPost, "/me/override-suggestion/accept",
		map[string]any{"key": "company", "value": "comp_couple"})
	if st != http.StatusOK || out["default_company"] != "comp_couple" {
		t.Fatalf("accept company: %d %v", st, out)
	}
	st, out = overrideCall(t, srv, token, http.MethodPost, "/me/override-suggestion/accept", premium)
	if st != http.StatusOK || out["budget_tier"] != float64(3) || out["default_company"] != "comp_couple" {
		t.Fatalf("accept budget: %d %v", st, out)
	}
	if st, _ := overrideCall(t, srv, token, http.MethodGet, "/me/match-profile", nil); st != http.StatusOK {
		t.Fatalf("GET match profile: %d", st)
	}
	if st, _ := overrideCall(t, srv, token, http.MethodPost, "/me/override-suggestion/accept",
		map[string]any{"key": "alcohol", "value": "no"}); st != http.StatusBadRequest {
		t.Fatalf("unknown key accepted: %d", st)
	}
}
