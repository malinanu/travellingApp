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

func TestEntitlementsMarkSponsoredSlotKeepsOrganicOrderUnit(t *testing.T) {
	places := []map[string]any{
		{"id": "p1", "name": "Organic First"},
		{"id": "p2", "name": "Organic Second"},
		{"id": "p3", "name": "Sponsored Spot", "isSponsored": true},
		{"id": "p4", "name": "Organic Third"},
		{"id": "p5", "name": "Second Sponsor", "sponsored": true},
	}

	httpapi.ApplySponsoredSlot(places, domain.SponsoredSlotConfig{Slots: 1})

	for i, want := range []string{"p1", "p2", "p3", "p4", "p5"} {
		if places[i]["id"] != want {
			t.Fatalf("order changed at %d: want %s, got %v", i, want, places[i]["id"])
		}
	}
	if places[2]["sponsoredSlot"] != true {
		t.Fatalf("expected sponsoredSlot=true on the first sponsored place")
	}
	for _, i := range []int{0, 1, 3, 4} {
		if _, ok := places[i]["sponsoredSlot"]; ok {
			t.Fatalf("only one place gets the sponsored slot; %v has it too", places[i]["id"])
		}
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

	suffix := time.Now().Format("150405.000000")
	vendorID := "vnd_ent_" + suffix
	now := time.Now()
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Ent Cafe", Category: "coffee", Status: domain.VendorApproved, Tier: "starter", Flags: []string{}, SubmittedAt: now}))
	pw, _ := auth.HashPassword("testpass123")
	email := "ent-" + suffix + "@example.com"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_ent_" + suffix, Email: email, PasswordHash: pw, Role: domain.RoleVendor, VendorID: &vendorID, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
	tok := loginAs(t, srv, email, "testpass123")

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
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("first live offer: want 201, got %d", r1.StatusCode)
	}
	var first domain.Offer
	if err := json.NewDecoder(r1.Body).Decode(&first); err != nil {
		t.Fatal(err)
	}
	r1.Body.Close()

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

	// 3. A scheduled offer also counts toward the limit (no bypass via startsAt).
	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	r3 := postOffer(map[string]any{
		"title":    "Future Scheduled Deal",
		"type":     "Percentage",
		"value":    "25% OFF",
		"status":   "live",
		"startsAt": future,
	})
	r3.Body.Close()
	if r3.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("scheduled offer at the limit: want 402, got %d", r3.StatusCode)
	}

	// 4. Editing the vendor's own live offer at the limit works, and an
	// update without a status keeps the existing one.
	put := func(path string, payload map[string]any) *http.Response {
		b, _ := json.Marshal(payload)
		r, _ := http.NewRequest(http.MethodPut, srv.URL+path, bytes.NewReader(b))
		if payload["__patch"] != nil {
			delete(payload, "__patch")
			b, _ = json.Marshal(payload)
			r, _ = http.NewRequest(http.MethodPatch, srv.URL+path, bytes.NewReader(b))
		}
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	r4 := put("/vendor/offers/"+first.ID, map[string]any{
		"title": "First Live Deal (edited)",
		"type":  "Percentage",
		"value": "15% OFF",
	})
	r4.Body.Close()
	if r4.StatusCode != http.StatusOK {
		t.Fatalf("edit own live offer at limit: want 200, got %d", r4.StatusCode)
	}
	var st string
	if err := store.Pool.QueryRow(ctx, `SELECT status FROM offers WHERE id = $1`, first.ID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != string(domain.OfferLive) {
		t.Fatalf("status after edit without status: want live, got %q", st)
	}

	// 5. Once the live offer is closed, a future offer is created as 'scheduled'.
	r5 := put("/vendor/offers/"+first.ID+"/status", map[string]any{"__patch": true, "status": "ended"})
	r5.Body.Close()
	if r5.StatusCode != http.StatusOK && r5.StatusCode != http.StatusNoContent {
		t.Fatalf("close live offer: got %d", r5.StatusCode)
	}
	r6 := postOffer(map[string]any{
		"title":    "Future Scheduled Deal",
		"type":     "Percentage",
		"value":    "25% OFF",
		"status":   "live",
		"startsAt": future,
	})
	defer r6.Body.Close()
	if r6.StatusCode != http.StatusCreated {
		t.Fatalf("future scheduled offer: want 201, got %d", r6.StatusCode)
	}
	var created domain.Offer
	if err := json.NewDecoder(r6.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.Status != domain.OfferScheduled {
		t.Fatalf("future offer status: want scheduled, got %q", created.Status)
	}
}

// TestOfferSchedulerRules covers the scheduler pass: drafts are never
// activated, due scheduled offers go live within the plan limit, and offers
// over the limit stay scheduled.
func TestOfferSchedulerRules(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	tokens := auth.NewTokens("test-offer-scheduler-secret-1234")
	srv := httpapi.New(store, tokens, config.Config{})

	suffix := time.Now().Format("150405.000000")
	vendorID := "vnd_sch_" + suffix
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Sched Cafe", Category: "coffee", Status: domain.VendorApproved, Tier: "starter", Flags: []string{}, SubmittedAt: time.Now()}))
	past := time.Now().Add(-time.Hour)
	ins := func(id, status string) {
		t.Helper()
		if _, err := store.Pool.Exec(ctx,
			`INSERT INTO offers (id, vendor_id, title, type, value, status, starts_at, ends_at)
			 VALUES ($1, $2, $1, 'Percentage', '10% OFF', $3, $4, $5)`,
			id, vendorID, status, past, time.Now().Add(24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	statusOf := func(id string) string {
		t.Helper()
		var st string
		if err := store.Pool.QueryRow(ctx, `SELECT status FROM offers WHERE id = $1`, id).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	draftID, schedA, schedB := "off_draft_"+suffix, "off_sa_"+suffix, "off_sb_"+suffix
	ins(draftID, "draft")
	ins(schedA, "scheduled")
	ins(schedB, "scheduled")

	if _, err := srv.RunOfferSchedules(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(draftID); got != "draft" {
		t.Fatalf("draft offer: want draft, got %q", got)
	}
	live := 0
	for _, id := range []string{schedA, schedB} {
		switch statusOf(id) {
		case "live":
			live++
		case "scheduled":
		default:
			t.Fatalf("offer %s: unexpected status %q", id, statusOf(id))
		}
	}
	if live != 1 {
		t.Fatalf("starter plan (limit 1): want exactly 1 activated, got %d", live)
	}
}
