package httpapi_test

// Plan limits on vendor content: upcoming published events, gallery photos
// and the promo reel follow the admin-managed package catalogue.

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

func TestPlanContentLimits(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM media WHERE owner_id LIKE 'ven_pcl_%'`,
			`DELETE FROM events WHERE vendor_id LIKE 'ven_pcl_%'`,
			`DELETE FROM places WHERE vendor_id LIKE 'ven_pcl_%'`,
			`DELETE FROM users WHERE id LIKE 'usr_pcl_%'`,
			`DELETE FROM vendors WHERE id LIKE 'ven_pcl_%'`,
			`DELETE FROM platform_settings WHERE key = 'vendor_packages'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup: %v", err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	// Admin-set allowances, smaller than the defaults so the test is short:
	// the limits must come from the catalogue, not from code.
	cfg := domain.DefaultPackagesConfig()
	two, three := 2, 3
	for i := range cfg.Packages {
		if cfg.Packages[i].Slug == "starter" {
			cfg.Packages[i].ActiveEvents, cfg.Packages[i].GalleryPhotos = &two, &three
		}
	}
	must(t, store.SaveVendorPackages(ctx, cfg))

	srv, up := newMediaTestServer(t, store, true)
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	owner := func(tier string) (string, string) {
		vid := "ven_pcl_" + tier
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vid, Name: "PCL " + tier, Category: "restaurants", Town: "Galle",
			Status: domain.VendorApproved, Tier: tier, Flags: []string{}, SubmittedAt: now, Lat: 6.03, Lng: 80.21}))
		email := "owner_" + tier + "@pcl.test"
		must(t, store.CreateUser(ctx, domain.User{ID: "usr_pcl_" + tier, Email: email, PasswordHash: pw, Role: domain.RoleVendor,
			VendorID: &vid, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
		return vid, loginAs(t, srv, email, "testpass123")
	}
	starterID, starterTk := owner("starter")
	growthID, growthTk := owner("growth")
	_, proTk := owner("pro")

	event := func(title, status string, startsIn time.Duration) map[string]any {
		return map[string]any{"title": title, "status": status, "startsAt": now.Add(startsIn).UTC().Format(time.RFC3339)}
	}
	wantPlanLimit := func(t *testing.T, code int, res map[string]any, limit string) {
		t.Helper()
		if code != http.StatusPaymentRequired || res["code"] != "plan_limit" || res["limit"] != limit || res["upgradePath"] != "/subscription" {
			t.Fatalf("want 402 plan_limit/%s, got %d %v", limit, code, res)
		}
		if msg, _ := res["error"].(string); msg == "" {
			t.Fatalf("402 without a message the portal can show: %v", res)
		}
	}

	t.Run("published events follow the plan's allowance", func(t *testing.T) {
		for i := 1; i <= 2; i++ {
			if code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", starterTk, event(fmt.Sprintf("Night %d", i), "published", 24*time.Hour)); code != http.StatusCreated {
				t.Fatalf("starter event %d: want 201, got %d %v", i, code, res)
			}
		}
		code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", starterTk, event("Night 3", "published", 24*time.Hour))
		wantPlanLimit(t, code, res, "events")

		// Drafts and past events take no slot.
		code, draft := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", starterTk, event("Draft night", "draft", 24*time.Hour))
		if code != http.StatusCreated {
			t.Fatalf("starter draft: want 201, got %d %v", code, draft)
		}
		if code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", starterTk, event("Last week", "published", -7*24*time.Hour)); code != http.StatusCreated {
			t.Fatalf("starter past event: want 201, got %d %v", code, res)
		}

		// Publishing the draft is refused while the slots are full.
		draftURL := srv.URL + "/vendor/events/" + draft["id"].(string)
		code, res = doJSON(t, http.MethodPut, draftURL, starterTk, map[string]any{"status": "published"})
		wantPlanLimit(t, code, res, "events")

		// Editing an event that already holds a slot is fine.
		code, list := doJSONArray(t, http.MethodGet, srv.URL+"/vendor/events", starterTk)
		if code != http.StatusOK {
			t.Fatalf("list events: %d", code)
		}
		for _, ev := range list {
			if ev["title"] == "Night 1" {
				if code, res := doJSON(t, http.MethodPut, srv.URL+"/vendor/events/"+ev["id"].(string), starterTk, map[string]any{"title": "Night 1 (updated)", "status": "published"}); code != http.StatusOK {
					t.Fatalf("edit published event: want 200, got %d %v", code, res)
				}
			}
		}

		// Pro is unlimited.
		for i := 1; i <= 4; i++ {
			if code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", proTk, event(fmt.Sprintf("Pro night %d", i), "published", 24*time.Hour)); code != http.StatusCreated {
				t.Fatalf("pro event %d: want 201, got %d %v", i, code, res)
			}
		}

		// Entitlements show the allowance and usage.
		code, ent := doJSON(t, http.MethodGet, srv.URL+"/vendor/entitlements", starterTk, nil)
		if code != http.StatusOK {
			t.Fatalf("entitlements: %d", code)
		}
		e, _ := ent["entitlements"].(map[string]any)
		u, _ := ent["usage"].(map[string]any)
		if e["activeEventsLimit"] != float64(2) || u["activeEvents"] != float64(2) || e["promoReel"] != false {
			t.Fatalf("entitlements: %v", ent)
		}
	})

	presign := func(tk, vid, role, contentType string) (int, map[string]any) {
		return doJSON(t, http.MethodPost, srv.URL+"/media/presign", tk, map[string]any{
			"ownerType": "vendor", "ownerId": vid, "role": role, "contentType": contentType, "size": 1000})
	}

	t.Run("promo reel needs a plan with it", func(t *testing.T) {
		code, res := presign(starterTk, starterID, "promo", "video/mp4")
		wantPlanLimit(t, code, res, "promo_reel")
		if code, res := presign(growthTk, growthID, "promo", "video/mp4"); code != http.StatusOK {
			t.Fatalf("growth promo: want 200, got %d %v", code, res)
		}
	})

	t.Run("gallery photos follow the plan's allowance", func(t *testing.T) {
		addGallery := func(id string) {
			must(t, store.InsertMedia(ctx, domain.Media{ID: id, OwnerType: "vendor", OwnerID: starterID, Kind: "image", Role: "gallery",
				ObjectKey: "vendor/" + starterID + "/" + id + ".jpg", URL: "/media/raw/vendor/" + starterID + "/" + id + ".jpg",
				ContentType: "image/jpeg", Size: 10, Status: "ready", CreatedAt: now}))
		}
		addGallery("med_pcl_g1")
		addGallery("med_pcl_g2")

		// Two of three used: a presign goes through, but if another photo
		// lands before confirm, confirm refuses and removes the upload.
		code, pre := presign(starterTk, starterID, "gallery", "image/jpeg")
		if code != http.StatusOK {
			t.Fatalf("starter gallery presign at 2/3: want 200, got %d %v", code, pre)
		}
		addGallery("med_pcl_g3")
		key := pre["key"].(string)
		code, res := doJSON(t, http.MethodPost, srv.URL+"/media/confirm", starterTk, map[string]any{
			"key": key, "ownerType": "vendor", "ownerId": starterID, "role": "gallery"})
		wantPlanLimit(t, code, res, "gallery_photos")
		deleted := false
		for _, k := range up.deleted {
			if k == key {
				deleted = true
			}
		}
		if !deleted {
			t.Fatalf("refused upload was not removed from storage")
		}

		code, res = presign(starterTk, starterID, "gallery", "image/jpeg")
		wantPlanLimit(t, code, res, "gallery_photos")

		// The cover isn't a gallery photo, and deleting a photo frees a slot.
		if code, res := presign(starterTk, starterID, "cover", "image/jpeg"); code != http.StatusOK {
			t.Fatalf("starter cover: want 200, got %d %v", code, res)
		}
		if code, res := doJSON(t, http.MethodDelete, srv.URL+"/media/med_pcl_g1", starterTk, nil); code != http.StatusOK {
			t.Fatalf("delete gallery photo: %d %v", code, res)
		}
		if code, res := presign(starterTk, starterID, "gallery", "image/jpeg"); code != http.StatusOK {
			t.Fatalf("starter gallery after delete: want 200, got %d %v", code, res)
		}
	})
}
