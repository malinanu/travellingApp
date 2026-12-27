package httpapi_test

// Rules added when the closed vendor features were made production-ready:
// sponsored placement follows the package catalogue, vendor registration
// keeps modes/factVerification, vendors can't self-verify, and the place's
// hours/openNow are refreshed as the clock moves.

import (
	"context"
	"encoding/json"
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

func TestSponsoredSlotFollowsPackageFeatures(t *testing.T) {
	cfg := domain.DefaultPackagesConfig()
	for i, p := range cfg.Packages {
		switch p.Slug {
		case "growth":
			// Growth without any sponsorship feature: no sponsored slot.
			var kept []domain.PackageFeature
			for _, f := range p.Features {
				if f.ID != domain.FeatSponsoredSlot && f.ID != "feat_vip_top_spot" && f.ID != "feat_quest_sponsorship" {
					kept = append(kept, f)
				}
			}
			cfg.Packages[i].Features = kept
		case "starter":
			// Starter given the sponsored slot by an admin: sponsored.
			cfg.Packages[i].Features = append(cfg.Packages[i].Features, domain.PackageFeature{ID: domain.FeatSponsoredSlot})
		}
	}
	if httpapi.ResolveEntitlementsForPackages("growth", cfg).SponsoredSlot {
		t.Fatal("growth without sponsorship features must not get a sponsored slot")
	}
	if !httpapi.ResolveEntitlementsForPackages("starter", cfg).SponsoredSlot {
		t.Fatal("starter with the sponsored slot feature must get a sponsored slot")
	}
	if !httpapi.ResolveEntitlementsForPackages("pro", cfg).SponsoredSlot {
		t.Fatal("pro keeps its sponsored slot")
	}
}

func vendorProfile(t *testing.T, api *httpapi.Server, vendorID string) map[string]any {
	t.Helper()
	var raw []byte
	must(t, api.Store.Pool.QueryRow(context.Background(), `SELECT COALESCE(profile, '{}'::jsonb) FROM vendors WHERE id=$1`, vendorID).Scan(&raw))
	out := map[string]any{}
	must(t, json.Unmarshal(raw, &out))
	return out
}

func TestVendorRegistrationKeepsModesAndVerification(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)
	ctx := context.Background()

	status, body := postJSON(t, srv.URL+"/auth/register", map[string]any{
		"email": fmt.Sprintf("modes-%d@example.com", time.Now().UnixNano()), "password": "Modes-Test-Pass-1",
		"name": "Modes Owner", "role": "vendor", "businessName": "Modes Cafe", "category": "coffee",
		"town": "Weligama", "lat": 5.97, "lng": 80.43,
		"modes": []string{"dine_in", "takeaway", "dine_in", "Bad Mode!"},
		"factVerification": map[string]any{
			"businessNameConfirmed": true, "hoursConfirmed": true, "notes": "all good",
			"verifiedBy": "self", "verifiedAt": "2026-01-01T00:00:00Z", "unknownKey": true,
		},
	})
	if status != http.StatusCreated {
		t.Fatalf("register: %d %v", status, body)
	}
	token := body["token"].(string)
	_, me := call(t, srv, http.MethodGet, "/me", token, nil)
	vendorID, _ := me["vendorId"].(string)
	if vendorID == "" {
		t.Fatalf("registered vendor has no vendorId: %v", me)
	}

	p := vendorProfile(t, api, vendorID)
	modes, _ := p["modes"].([]any)
	if len(modes) != 2 || modes[0] != "dine_in" || modes[1] != "takeaway" {
		t.Fatalf("modes: want [dine_in takeaway], got %v", p["modes"])
	}
	fv, _ := p["factVerification"].(map[string]any)
	if fv == nil || fv["businessNameConfirmed"] != true || fv["hoursConfirmed"] != true || fv["notes"] != "all good" {
		t.Fatalf("factVerification not kept: %v", p["factVerification"])
	}
	for _, k := range []string{"verifiedBy", "verifiedAt", "unknownKey"} {
		if _, ok := fv[k]; ok {
			t.Fatalf("factVerification must not keep vendor-supplied %q: %v", k, fv)
		}
	}

	// An admin verifies the vendor; the vendor then edits their checklist and
	// tries to change who verified them. The admin fields must survive.
	if _, err := store.Pool.Exec(ctx, `UPDATE vendors SET status='approved',
		profile = jsonb_set(profile, '{factVerification,verifiedBy}', '"admin_1"') WHERE id=$1`, vendorID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `UPDATE vendors SET
		profile = jsonb_set(profile, '{factVerification,verifiedAt}', '"2026-12-01T00:00:00Z"') WHERE id=$1`, vendorID); err != nil {
		t.Fatal(err)
	}
	st := doReq(t, srv, http.MethodPut, "/vendor/business", token, map[string]any{
		"factVerification": map[string]any{"contactConfirmed": true, "verifiedBy": "me", "verifiedAt": "2030-01-01T00:00:00Z"},
	})
	if st != http.StatusOK {
		t.Fatalf("PUT /vendor/business: %d", st)
	}
	fv, _ = vendorProfile(t, api, vendorID)["factVerification"].(map[string]any)
	if fv["verifiedBy"] != "admin_1" || fv["verifiedAt"] != "2026-12-01T00:00:00Z" {
		t.Fatalf("vendor overwrote admin verification fields: %v", fv)
	}
	if fv["contactConfirmed"] != true {
		t.Fatalf("vendor checklist edit not saved: %v", fv)
	}

	// An update that leaves factVerification out keeps the stored one.
	if st := doReq(t, srv, http.MethodPut, "/vendor/business", token, map[string]any{"blurb": "Fresh coffee"}); st != http.StatusOK {
		t.Fatalf("PUT /vendor/business without factVerification: %d", st)
	}
	fv, _ = vendorProfile(t, api, vendorID)["factVerification"].(map[string]any)
	if fv["verifiedBy"] != "admin_1" || fv["contactConfirmed"] != true {
		t.Fatalf("factVerification lost on an unrelated update: %v", fv)
	}
}

func TestRefreshPlaceHoursFollowsTheClock(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	srv := httptest.NewServer(api.Router(cfg))
	t.Cleanup(srv.Close)

	colombo, err := time.LoadLocation("Asia/Colombo")
	must(t, err)
	suffix := time.Now().Format("150405.000000")
	vendorID := "ven_ph_" + suffix
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Clock Cafe", Category: "coffee", Status: domain.VendorApproved,
		Tier: "starter", Flags: []string{}, SubmittedAt: time.Now()}))
	pw, _ := auth.HashPassword("testpass123")
	email := "clock-" + suffix + "@example.com"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_ph_" + suffix, Email: email, PasswordHash: pw, Role: domain.RoleVendor,
		VendorID: &vendorID, VendorRole: domain.VendorRoleOwner, CreatedAt: time.Now()}))
	tok := loginAs(t, srv, email, "testpass123")

	// Open 09:00-17:00 every day.
	hours := map[string]any{}
	for _, d := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		hours[d] = map[string]any{"open": "09:00", "close": "17:00"}
	}
	if st := doReq(t, srv, http.MethodPut, "/vendor/business", tok, map[string]any{"hours": hours}); st != http.StatusOK {
		t.Fatalf("PUT /vendor/business: %d", st)
	}
	openNow := func() bool {
		var open bool
		must(t, store.Pool.QueryRow(ctx, `SELECT COALESCE((data->>'openNow')::boolean, false) FROM places WHERE vendor_id=$1`, vendorID).Scan(&open))
		return open
	}

	day := time.Now().In(colombo)
	morning := time.Date(day.Year(), day.Month(), day.Day(), 10, 0, 0, 0, colombo)
	evening := time.Date(day.Year(), day.Month(), day.Day(), 20, 0, 0, 0, colombo)

	api.RefreshPlaceHours(ctx, morning)
	if !openNow() {
		t.Fatal("10:00 Colombo: want openNow=true")
	}
	api.RefreshPlaceHours(ctx, evening)
	if openNow() {
		t.Fatal("20:00 Colombo: want openNow=false")
	}
}
