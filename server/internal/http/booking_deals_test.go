package httpapi_test

// Reserve-to-unlock deals against the real Postgres store: a deal linked to
// a bookable service can't be claimed directly, a booking of that service
// with the offer's id issues the claim code, the code stops working when
// the booking is cancelled, and a scheduled deal can't be claimed early.

import (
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

func TestReserveToUnlockDeals(t *testing.T) {
	store := mustConnect(t)
	defer store.Close()
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	srv := httptest.NewServer(httpapi.New(store, tokens, cfg).Router(cfg))
	defer srv.Close()

	const (
		vendorID = "ven_rtu_test"
		placeID  = "plc_rtu_test"
		svcID    = "svc_rtu_test"
	)
	cleanup := func() {
		store.Pool.Exec(ctx, `DELETE FROM claims WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM bookings WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM offers WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM bookable_services WHERE vendor_id=$1`, vendorID)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id=$1`, placeID)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id IN ('usr_rtu_vendor','usr_rtu_traveller')`)
		store.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, vendorID)
	}
	cleanup()
	defer cleanup()

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	vid := vendorID
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vendorID, Name: "Reserve Test Cafe", Category: "gyms",
		Status: domain.VendorApproved, Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_rtu_vendor", Email: "rtuvendor@edgecase.test", PasswordHash: pw, Role: domain.RoleVendor, VendorID: &vid, CreatedAt: now}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_rtu_traveller", Email: "rtutraveller@edgecase.test", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: placeID, Name: "Reserve Test Cafe", VendorID: &vid, Data: []byte(`{}`)}))
	allDay := domain.ServiceAvailabilityDoc{}
	hours := map[string]map[string]string{}
	for _, day := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		allDay[day] = []domain.ServiceAvailabilityWindow{{Start: "00:00", End: "23:59"}}
		hours[day] = map[string]string{"open": "00:00", "close": "23:59"}
	}
	must(t, store.UpsertBookableService(ctx, domain.BookableService{ID: svcID, VendorID: vendorID, Type: domain.BookingTypeTable,
		Name: "Table for the deal", DurationMins: 60, Capacity: 10, PartySizeMin: 1, PartySizeMax: 6,
		Availability: &allDay, Active: true}))
	profile, _ := json.Marshal(map[string]any{"hours": hours})
	must(t, store.UpdateVendorProfile(ctx, vendorID, profile))

	svc := svcID
	start, end := now.Add(-time.Hour), now.Add(7*24*time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_rtu_live", VendorID: vendorID, Title: "20% off when you reserve",
		Type: "Percentage", Value: "20%", Status: domain.OfferLive, StartsAt: &start, EndsAt: &end,
		Terms: "Dine-in only", ReservationRequired: true, ServiceID: &svc}))
	shortEnd := now.Add(2 * time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_rtu_short", VendorID: vendorID, Title: "Happy hour table",
		Type: "Percentage", Value: "10%", Status: domain.OfferLive, StartsAt: &start, EndsAt: &shortEnd,
		ReservationRequired: true, ServiceID: &svc}))
	later := now.Add(48 * time.Hour)
	must(t, store.UpsertOffer(ctx, domain.Offer{ID: "off_rtu_sched", VendorID: vendorID, Title: "Weekend special",
		Type: "Amount", Value: "Rs 500", Status: domain.OfferScheduled, StartsAt: &later}))

	traveller := loginAs(t, srv, "rtutraveller@edgecase.test", "testpass123")
	vendor := loginAs(t, srv, "rtuvendor@edgecase.test", "testpass123")

	t.Run("direct claim of a reserve-to-unlock deal is refused", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/claims", traveller,
			map[string]any{"placeId": placeID, "offerId": "off_rtu_live", "offerLabel": "x", "offerValue": "y"})
		if status != http.StatusConflict || out["code"] != "reservation_required" || out["serviceId"] != svcID {
			t.Fatalf("want 409 reservation_required with serviceId, got %d %v", status, out)
		}
	})

	t.Run("scheduled deal can't be claimed early", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/claims", traveller,
			map[string]any{"placeId": placeID, "offerId": "off_rtu_sched", "offerLabel": "x", "offerValue": "y"})
		if status != http.StatusConflict || out["code"] != "offer_not_live" {
			t.Fatalf("want 409 offer_not_live, got %d %v", status, out)
		}
	})

	slot := func(h int) string {
		return now.Add(time.Duration(h) * time.Hour).Truncate(time.Hour).Format(time.RFC3339)
	}

	t.Run("booking outside the deal window is refused", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/bookings", traveller,
			map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": slot(48), "partySize": 2, "offerId": "off_rtu_short"})
		if status != http.StatusConflict {
			t.Fatalf("want 409, got %d %v", status, out)
		}
	})

	t.Run("deal can't be unlocked with an unrelated offer", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/bookings", traveller,
			map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": slot(48), "partySize": 2, "offerId": "off_rtu_sched"})
		if status != http.StatusConflict {
			t.Fatalf("want 409, got %d %v", status, out)
		}
	})

	var keepCode, cancelCode, cancelBookingID string
	t.Run("booking with the deal issues its code", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/bookings", traveller,
			map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": slot(48), "partySize": 2, "offerId": "off_rtu_live"})
		if status != http.StatusCreated {
			t.Fatalf("want 201, got %d %v", status, out)
		}
		deal, _ := out["deal"].(map[string]any)
		keepCode, _ = deal["code"].(string)
		if deal["offerId"] != "off_rtu_live" || keepCode == "" || deal["claimStatus"] != "claimed" {
			t.Fatalf("want the deal with a claimed code on the booking, got %v", out["deal"])
		}

		status, out = doJSON(t, http.MethodPost, srv.URL+"/bookings", traveller,
			map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": slot(72), "partySize": 2, "offerId": "off_rtu_live"})
		if status != http.StatusCreated {
			t.Fatalf("second booking: want 201, got %d %v", status, out)
		}
		cancelBookingID, _ = out["id"].(string)
		deal, _ = out["deal"].(map[string]any)
		cancelCode, _ = deal["code"].(string)
		if cancelCode == "" || cancelCode == keepCode {
			t.Fatalf("want a second, different code, got %q (first %q)", cancelCode, keepCode)
		}
	})

	t.Run("my bookings and status show the same code", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/me/bookings", nil)
		req.Header.Set("Authorization", "Bearer "+traveller)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		var list []map[string]any
		must(t, json.NewDecoder(res.Body).Decode(&list))
		found := false
		for _, b := range list {
			if d, ok := b["deal"].(map[string]any); ok && d["code"] == keepCode {
				found = true
			}
		}
		if !found {
			t.Fatalf("want a booking carrying deal code %s in /me/bookings, got %v", keepCode, list)
		}
		status, out := doJSON(t, http.MethodGet, srv.URL+"/bookings/"+cancelBookingID+"/status", traveller, nil)
		deal, _ := out["deal"].(map[string]any)
		if status != http.StatusOK || deal["code"] != cancelCode {
			t.Fatalf("want status with deal code %s, got %d %v", cancelCode, status, out)
		}
	})

	t.Run("cancelled booking's code stops working", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/bookings/"+cancelBookingID+"/cancel", traveller, nil)
		if status != http.StatusOK {
			t.Fatalf("cancel: want 200, got %d %v", status, out)
		}
		res := validate(t, srv, vendor, cancelCode)
		if res["result"] != "booking_cancelled" {
			t.Fatalf("want booking_cancelled, got %v", res)
		}
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/me/claims", nil)
		req.Header.Set("Authorization", "Bearer "+traveller)
		r2, err := http.DefaultClient.Do(req)
		must(t, err)
		defer r2.Body.Close()
		var claims []map[string]any
		must(t, json.NewDecoder(r2.Body).Decode(&claims))
		for _, c := range claims {
			if c["code"] == cancelCode {
				t.Fatalf("cancelled booking's code still listed in /me/claims")
			}
		}
	})

	t.Run("standing booking's code redeems", func(t *testing.T) {
		if res := validate(t, srv, vendor, keepCode); res["result"] != "valid" {
			t.Fatalf("want valid, got %v", res)
		}
	})

	t.Run("vendor can't link someone else's service", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/vendor/offers", vendor, map[string]any{
			"title": "Bad link", "type": "Percentage", "value": "5%", "status": "draft",
			"reservationRequired": true, "serviceId": "svc_does_not_exist",
		})
		if status != http.StatusBadRequest {
			t.Fatalf("want 400, got %d %v", status, out)
		}
	})

	t.Run("service link is dropped when no reservation is required", func(t *testing.T) {
		status, out := doJSON(t, http.MethodPost, srv.URL+"/vendor/offers", vendor, map[string]any{
			"title": "Walk-in deal", "type": "Percentage", "value": "5%", "status": "draft",
			"reservationRequired": false, "serviceId": svcID,
		})
		if status != http.StatusCreated {
			t.Fatalf("want 201, got %d %v", status, out)
		}
		if _, has := out["serviceId"]; has {
			t.Fatalf("want no serviceId on a walk-in deal, got %v", out["serviceId"])
		}
	})
}
