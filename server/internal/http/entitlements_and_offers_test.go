package httpapi_test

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

func TestEntitlementsResolutionUnit(t *testing.T) {
	cfg := domain.DefaultPackagesConfig()

	starter := httpapi.ResolveEntitlementsForPackages("", cfg)
	if starter.Tier != "starter" {
		t.Fatalf("empty tier -> want starter, got %q", starter.Tier)
	}
	if starter.ActiveOffersLimit != 1 {
		t.Fatalf("starter ActiveOffersLimit: want 1, got %d", starter.ActiveOffersLimit)
	}
	if starter.SponsoredSlot {
		t.Fatalf("starter SponsoredSlot: want false, got true")
	}

	growth := httpapi.ResolveEntitlementsForPackages("growth", cfg)
	if !growth.SponsoredSlot {
		t.Fatalf("growth SponsoredSlot: want true")
	}
	if growth.ActiveOffersLimit < 2 && growth.ActiveOffersLimit != -1 {
		t.Fatalf("growth ActiveOffersLimit: expected >1 or -1, got %d", growth.ActiveOffersLimit)
	}

	pro := httpapi.ResolveEntitlementsForPackages("pro", cfg)
	if !pro.SponsoredSlot || pro.ActiveOffersLimit != -1 {
		t.Fatalf("pro entitlements mismatch: %+v", pro)
	}
}

func TestEntitlementsPromoteSponsoredSlotUnit(t *testing.T) {
	places := []map[string]any{
		{"id": "p1", "name": "Organic First"},
		{"id": "p2", "name": "Organic Second"},
		{"id": "p3", "name": "Sponsored Spot", "isSponsored": true},
		{"id": "p4", "name": "Organic Third"},
	}

	httpapi.PromoteSponsoredSlot(places)

	if places[0]["id"] != "p3" {
		t.Fatalf("expected sponsored place p3 at index 0, got %v", places[0]["id"])
	}
	if places[0]["sponsoredSlot"] != true {
		t.Fatalf("expected sponsoredSlot=true on promoted place")
	}
	if places[1]["id"] != "p1" || places[2]["id"] != "p2" || places[3]["id"] != "p4" {
		t.Fatalf("organic order not preserved: %v, %v, %v", places[1]["id"], places[2]["id"], places[3]["id"])
	}
}

func TestEntitlementsAndOfferScheduleIntegration(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-entitlements-secret-key-1234")
	cfg := config.Config{CORSOrigins: []string{"*"}}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	t.Cleanup(srv.Close)

	userID := "usr_ent_" + time.Now().Format("150405.000")
	vendorID := "vnd_ent_" + time.Now().Format("150405.000")
	if _, err := store.Pool.Exec(ctx,
		`INSERT INTO users (id, email, name, role) VALUES ($1, $2, 'Ent Owner', 'vendor') ON CONFLICT DO NOTHING`,
		userID, userID+"@example.com",
	); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx,
		`INSERT INTO vendors (id, owner_id, name, category, status, tier) VALUES ($1, $2, 'Ent Cafe', 'cafe', 'approved', 'starter') ON CONFLICT DO NOTHING`,
		vendorID, userID,
	); err != nil {
		t.Fatal(err)
	}

	tok, err := tokens.Issue(domain.User{ID: userID, Role: domain.RoleVendor})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GET /vendor/entitlements returns starter limits.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/vendor/entitlements", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /vendor/entitlements: want 200, got %d", res.StatusCode)
	}

	// 2. First live offer succeeds; second live offer on starter tier returns 402.
	postOffer := func(payload map[string]any) *http.Response {
		b, _ := json.Marshal(payload)
		r, _ := http.NewRequest(http.MethodPost, srv.URL+"/vendor/offers", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	r1 := postOffer(map[string]any{
		"title":               "First Live Deal",
		"type":                "Percentage",
		"value":               "15% OFF",
		"status":              "live",
		"terms":               "Valid weekdays",
		"category":            "happy_hour",
		"reservationRequired": true,
	})
	r1.Body.Close()
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("first live offer: want 201, got %d", r1.StatusCode)
	}

	r2 := postOffer(map[string]any{
		"title":  "Second Live Deal",
		"type":   "Percentage",
		"value":  "20% OFF",
		"status": "live",
	})
	r2.Body.Close()
	if r2.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("second live offer on starter: want 402, got %d", r2.StatusCode)
	}

	// 3. Future startsAt schedules the offer as 'scheduled'.
	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	r3 := postOffer(map[string]any{
		"title":    "Future Scheduled Deal",
		"type":     "Percentage",
		"value":    "25% OFF",
		"status":   "live",
		"startsAt": future,
	})
	defer r3.Body.Close()
	if r3.StatusCode != http.StatusCreated {
		t.Fatalf("future scheduled offer: want 201, got %d", r3.StatusCode)
	}
	var created domain.Offer
	if err := json.NewDecoder(r3.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.Status != domain.OfferScheduled {
		t.Fatalf("future offer status: want scheduled, got %q", created.Status)
	}
}
