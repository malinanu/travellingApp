package httpapi_test

// Plan limits from the package catalogue: bookable services need a plan
// with reservations, flash sales are capped per month, and team invites
// are capped by the plan's team seats.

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
	"github.com/spotto/server/internal/store/postgres"
)

func TestPlanLimits(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close) // runs after the data cleanup below (cleanups run last-in first-out)
	ctx := context.Background()

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM vendor_invites WHERE vendor_id LIKE 'ven_plan_%'`,
			`DELETE FROM bookable_services WHERE vendor_id LIKE 'ven_plan_%'`,
			`DELETE FROM vendor_flash_sales WHERE vendor_id LIKE 'ven_plan_%'`,
			`DELETE FROM users WHERE id LIKE 'usr_plan_%'`,
			`DELETE FROM vendors WHERE id LIKE 'ven_plan_%'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup: %v", err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	owner := func(tier string) string {
		vid := "ven_plan_" + tier
		must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vid, Name: "Plan " + tier, Category: "restaurants", Town: "Galle",
			Status: domain.VendorApproved, Tier: tier, Flags: []string{}, SubmittedAt: now, Lat: 6.03, Lng: 80.21}))
		email := "owner_" + tier + "@plan.test"
		must(t, store.CreateUser(ctx, domain.User{ID: "usr_plan_" + tier, Email: email, PasswordHash: pw, Role: domain.RoleVendor,
			VendorID: &vid, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
		return loginAs(t, srv, email, "testpass123")
	}
	starterTk, growthTk, proTk := owner("starter"), owner("growth"), owner("pro")

	t.Run("bookable services need a plan with reservations", func(t *testing.T) {
		body := map[string]any{"name": "Dinner table", "type": "table", "capacity": 10}
		if code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/services", starterTk, body); code != http.StatusPaymentRequired {
			t.Fatalf("starter: want 402, got %d %v", code, res)
		}
		if code, res := doJSON(t, http.MethodPost, srv.URL+"/vendor/services", growthTk, body); code != http.StatusCreated {
			t.Fatalf("growth: want 201, got %d %v", code, res)
		}
	})

	t.Run("flash sales follow the plan's monthly allowance", func(t *testing.T) {
		if code, _ := doJSON(t, http.MethodPost, srv.URL+"/vendor/growth/flash-sale", starterTk, map[string]int{"discountPct": 15}); code != http.StatusPaymentRequired {
			t.Fatalf("starter flash sale: want 402, got %d", code)
		}
		// The growth plan allows 2 a month.
		monthStart := now.Add(-30 * 24 * time.Hour)
		insert := func(ago time.Duration) {
			must(t, func() error {
				_, err := store.Pool.Exec(ctx, `INSERT INTO vendor_flash_sales (vendor_id, discount_pct, sent_at) VALUES ('ven_plan_growth', 10, $1)`, now.Add(-ago))
				return err
			}())
		}
		insert(40 * 24 * time.Hour) // before the window: doesn't count
		insert(10 * time.Hour)
		res, err := store.RecordFlashSaleIfAllowed(ctx, "ven_plan_growth", 10, 3*time.Hour, 2, monthStart)
		if err != nil || res != postgres.FlashSaleRecorded {
			t.Fatalf("second of two: got %v %v", res, err)
		}
		res, _ = store.RecordFlashSaleIfAllowed(ctx, "ven_plan_growth", 10, 3*time.Hour, 2, monthStart)
		if res != postgres.FlashSaleCoolingDown {
			t.Fatalf("right after a send: want cooldown, got %v", res)
		}
		must(t, func() error {
			_, err := store.Pool.Exec(ctx, `UPDATE vendor_flash_sales SET sent_at = now() - interval '5 hours' WHERE vendor_id = 'ven_plan_growth' AND sent_at > now() - interval '1 hour'`)
			return err
		}())
		res, _ = store.RecordFlashSaleIfAllowed(ctx, "ven_plan_growth", 10, 3*time.Hour, 2, monthStart)
		if res != postgres.FlashSaleMonthlyLimit {
			t.Fatalf("third this month: want monthly limit, got %v", res)
		}
		res, _ = store.RecordFlashSaleIfAllowed(ctx, "ven_plan_growth", 10, 3*time.Hour, -1, monthStart)
		if res != postgres.FlashSaleRecorded {
			t.Fatalf("unlimited plan: want recorded, got %v", res)
		}
	})

	t.Run("team invites stop at the plan's seats", func(t *testing.T) {
		invite := func(tk string) (int, map[string]any) {
			return doJSON(t, http.MethodPost, srv.URL+"/vendor/team/invite", tk, map[string]any{"role": "staff"})
		}
		// Starter has one seat; an expired invite doesn't hold it.
		must(t, store.CreateVendorInvite(ctx, domain.VendorInvite{ID: "inv_plan_old", VendorID: "ven_plan_starter", Code: "PLANOLD1",
			Role: "staff", CreatedBy: "usr_plan_starter", CreatedAt: now.Add(-10 * 24 * time.Hour), ExpiresAt: now.Add(-3 * 24 * time.Hour)}))
		code, first := invite(starterTk)
		if code != http.StatusCreated {
			t.Fatalf("first starter invite: want 201, got %d %v", code, first)
		}
		if code, res := invite(starterTk); code != http.StatusPaymentRequired {
			t.Fatalf("second starter invite: want 402, got %d %v", code, res)
		}
		var ent struct {
			Usage struct {
				TeamSeats int `json:"teamSeats"`
			} `json:"usage"`
		}
		getAuthJSON(t, srv, "/vendor/entitlements", starterTk, &ent)
		if ent.Usage.TeamSeats != 1 {
			t.Fatalf("seats in use: want 1, got %d", ent.Usage.TeamSeats)
		}
		// Revoking the pending invite frees the seat.
		if code, _ := doJSON(t, http.MethodDelete, srv.URL+"/vendor/team/invites/"+first["id"].(string), starterTk, nil); code != http.StatusOK {
			t.Fatalf("revoke: %d", code)
		}
		if code, _ := invite(starterTk); code != http.StatusCreated {
			t.Fatalf("invite after revoke: want 201, got %d", code)
		}
		// Pro is unlimited.
		for i := 0; i < 4; i++ {
			if code, _ := invite(proTk); code != http.StatusCreated {
				t.Fatalf("pro invite %d: want 201, got %d", i, code)
			}
		}
	})
}
