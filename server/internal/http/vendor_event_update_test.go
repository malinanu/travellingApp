package httpapi_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
)

// The vendor portal's Publish / Unpublish toggle sends a status change. A
// body that leaves out the price or the repeat rule must keep them; only a
// field that is sent (even "" or 0) changes them.
func TestVendorEventUpdateKeepsUnsentPriceAndRepeat(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM events WHERE vendor_id = 'ven_evup_1'`,
			`DELETE FROM users WHERE id = 'usr_evup_1'`,
			`DELETE FROM vendors WHERE id = 'ven_evup_1'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup: %v", err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	srv, _ := newMediaTestServer(t, store, true)
	t.Cleanup(srv.Close)

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vid := "ven_evup_1"
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vid, Name: "Event update test", Category: "restaurants", Town: "Galle",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now, Lat: 6.03, Lng: 80.21}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_evup_1", Email: "owner@evup.test", PasswordHash: pw, Role: domain.RoleVendor,
		VendorID: &vid, VendorRole: domain.VendorRoleOwner, CreatedAt: now}))
	tk := loginAs(t, srv, "owner@evup.test", "testpass123")

	code, ev := doJSON(t, http.MethodPost, srv.URL+"/vendor/events", tk, map[string]any{
		"title": "Jazz night", "status": "published", "startsAt": now.Add(48 * time.Hour).UTC().Format(time.RFC3339),
		"recurrenceRule": "weekly", "priceMinor": 150000, "currency": "LKR",
	})
	if code != http.StatusCreated {
		t.Fatalf("create event: want 201, got %d %v", code, ev)
	}
	url := srv.URL + "/vendor/events/" + ev["id"].(string)

	for _, status := range []string{"draft", "published"} {
		code, res := doJSON(t, http.MethodPut, url, tk, map[string]any{"status": status})
		if code != http.StatusOK {
			t.Fatalf("set status %s: want 200, got %d %v", status, code, res)
		}
		if res["status"] != status || res["recurrenceRule"] != "weekly" || res["priceMinor"] != float64(150000) {
			t.Fatalf("after status %s: want weekly and 150000 kept, got %v", status, res)
		}
	}

	// Sent on purpose, the empty values still clear them.
	code, res := doJSON(t, http.MethodPut, url, tk, map[string]any{"recurrenceRule": "", "priceMinor": 0, "status": "published"})
	if code != http.StatusOK {
		t.Fatalf("clear price/repeat: want 200, got %d %v", code, res)
	}
	if _, has := res["recurrenceRule"]; has || res["priceMinor"] != float64(0) {
		t.Fatalf("clear price/repeat: want both cleared, got %v", res)
	}

	if code, res := doJSON(t, http.MethodPut, url, tk, map[string]any{"priceMinor": -5}); code != http.StatusBadRequest {
		t.Fatalf("negative price: want 400, got %d %v", code, res)
	}
}
