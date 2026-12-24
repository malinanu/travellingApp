package httpapi_test

// GET/PUT /me/match-profile against the real store (skips without a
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

func matchProfileCall(t *testing.T, srv *httptest.Server, token, method string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+"/me/match-profile", rd)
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

func TestMatchProfileEndpoints(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	pw, _ := auth.HashPassword("testpass123")
	const id, email = "usr_test_match_profile", "match-profile@onboarding.test"
	_ = store.DeleteUser(ctx, id)
	must(t, store.CreateUser(ctx, domain.User{ID: id, Email: email, PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: time.Now()}))
	t.Cleanup(func() { _ = store.DeleteUser(context.Background(), id) })
	token := loginAs(t, srv, email, "testpass123")

	// Before onboarding: a working default profile, not a 404.
	code, got := matchProfileCall(t, srv, token, http.MethodGet, nil)
	if code != http.StatusOK || got["exists"] != false || got["home_area"] != "area_colombo_03" || got["budget_tier"] != 2.0 {
		t.Fatalf("GET before save: %d %v", code, got)
	}

	// Skip everything but U1 (spec: U0 "Skip for now" → U1 → Home).
	code, got = matchProfileCall(t, srv, token, http.MethodPut, map[string]any{
		"answers":           map[string]any{"home_area": "area_colombo_07"},
		"skipped_questions": []string{"U2", "U3", "U4", "U5", "U6", "U7"},
		"complete":          true,
	})
	if code != http.StatusOK {
		t.Fatalf("PUT: %d %v", code, got)
	}
	if got["exists"] != true || got["onboarding_completed_at"] == nil || got["profile_completion"] != 14.0 ||
		got["energy"] != 3.0 || got["default_company"] != "comp_friends" || got["alcohol"] != "sometimes" {
		t.Fatalf("after skip-all PUT: %v", got)
	}
	completedAt := got["onboarding_completed_at"]

	// Edit my vibe: a partial update with the spec's example answers.
	code, got = matchProfileCall(t, srv, token, http.MethodPut, map[string]any{
		"answers": map[string]any{
			"photo_tiles":  []string{"T1", "T5", "T7", "T9", "T404"},
			"this_or_that": map[string]string{"energy": "both", "style": "left", "crowd": "left"},
			"interests":    []string{"int_live_music", "int_made_up"},
		},
		"complete": true,
	})
	if code != http.StatusOK {
		t.Fatalf("partial PUT: %d %v", code, got)
	}
	if got["energy"] != 2.9 || got["style"] != 1.6 || got["crowd"] != 1.8 || got["home_area"] != "area_colombo_07" {
		t.Fatalf("sliders/area after partial PUT: %v", got)
	}
	words := got["vibe_words"].(map[string]any)
	if words["energy"] != "Easy buzz" || words["style"] != "Casual" || words["crowd"] != "Local favourites" {
		t.Fatalf("vibe words: %v", words)
	}
	aff := got["affinity"].(map[string]any)
	if aff["feat_live_music"] != 0.8 || aff["vibe_chill"] != 0.5 {
		t.Fatalf("affinity: %v", aff)
	}
	answers := got["answers"].(map[string]any)
	if tiles := answers["photo_tiles"].([]any); len(tiles) != 4 {
		t.Fatalf("unknown tile kept: %v", tiles)
	}
	if got["onboarding_completed_at"] != completedAt {
		t.Fatalf("onboarding_completed_at moved: %v -> %v", completedAt, got["onboarding_completed_at"])
	}

	// Bad single values are refused and change nothing.
	code, _ = matchProfileCall(t, srv, token, http.MethodPut, map[string]any{"answers": map[string]any{"budget_tier": 9}})
	if code != http.StatusBadRequest {
		t.Fatalf("budget 9: %d, want 400", code)
	}
	code, got = matchProfileCall(t, srv, token, http.MethodGet, nil)
	if code != http.StatusOK || got["budget_tier"] != 2.0 || got["energy"] != 2.9 {
		t.Fatalf("GET after refused PUT: %d %v", code, got)
	}
	if got["user_kind"] != "local" || got["visit_until"] != nil {
		t.Fatalf("user kind before switching: %v / %v", got["user_kind"], got["visit_until"])
	}

	// Visiting: user_kind and visit_until round-trip; U1 leaves the skipped list.
	code, got = matchProfileCall(t, srv, token, http.MethodPut, map[string]any{
		"user_kind": "visitor", "visit_until": "2027-01-31", "complete": true,
	})
	if code != http.StatusOK || got["user_kind"] != "visitor" || got["visit_until"] != "2027-01-31" {
		t.Fatalf("visitor PUT: %d %v", code, got)
	}
	for _, q := range got["skipped_questions"].([]any) {
		if q == "U1" {
			t.Fatalf("U1 listed for a visitor: %v", got["skipped_questions"])
		}
	}
	code, _ = matchProfileCall(t, srv, token, http.MethodPut, map[string]any{"user_kind": "tourist"})
	if code != http.StatusBadRequest {
		t.Fatalf("user_kind tourist: %d, want 400", code)
	}
}
