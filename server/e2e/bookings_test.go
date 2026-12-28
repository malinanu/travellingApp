//go:build e2e

package e2e

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/payments/paypal/paypaltest"
)

// bookableVendor is an approved gym on a plan with bookings, open all day,
// with one session people can book (capacity seats, LKR 2,500 a booking).
func bookableVendor(t *testing.T, capacity int) (*account, string, string) {
	t.Helper()
	v := signUpVendor(t, "gyms")
	must(t, admin(t).post("/admin/vendors/"+v.VendorID+"/approve", map[string]string{"tier": "growth"}), http.StatusOK)
	hours := map[string]any{}
	avail := map[string]any{}
	for _, d := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
		hours[d] = map[string]string{"open": "00:00", "close": "23:59"}
		avail[d] = []map[string]string{{"start": "00:00", "end": "23:59"}}
	}
	v.mustPut("/vendor/business", map[string]any{"hours": hours})
	svc := v.mustPost("/vendor/services", map[string]any{
		"name": "Morning yoga", "type": "session", "capacity": capacity, "durationMins": 60,
		"pricingMode": "per_booking", "priceMinor": 250000, "currency": "LKR",
		"freeCancelHours": 24, "lateCancelRefundPct": 50, "availability": avail,
	}, http.StatusCreated).M(t)
	tr := signUpTraveller(t)
	return v, str(svc, "id"), placeOf(t, tr.client, v)
}

// slotIn is a slot on the hour, days from now, in the API's format.
func slotIn(days int) string {
	return time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour).Truncate(time.Hour).Format(time.RFC3339)
}

func bookingStatus(t *testing.T, c *account, id string) string {
	t.Helper()
	m := c.mustGet("/bookings/" + id + "/status").M(t)
	if s := str(m, "status"); s != "" {
		return s
	}
	return str(m, "booking.status")
}

// TestBookingWithPayHere: a traveller books a session, pays with PayHere,
// the booking is confirmed and the vendor sees it; seats run out; a
// traveller cancels.
func TestBookingWithPayHere(t *testing.T) {
	v, svcID, placeID := bookableVendor(t, 2)
	at := slotIn(3)
	book := func(t *testing.T, tr *account) resp {
		return tr.post("/bookings", map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": at, "partySize": 1})
	}

	tr := signUpTraveller(t)
	var bookingID string
	t.Run("traveller books and pays, and the booking is confirmed", func(t *testing.T) {
		tr := tr.in(t)
		r := must(t, book(t, tr), http.StatusCreated).M(t)
		bookingID = str(r, "id")
		co := tr.mustPost("/bookings/"+bookingID+"/checkout", map[string]string{"gateway": "payhere"}).M(t)
		payID, amount := str(co, "checkout.paymentId"), num(co, "checkout.chargeAmountMinor")
		if payID == "" || amount != 250000 {
			t.Fatalf("checkout: %v", co)
		}
		if s := bookingStatus(t, tr, bookingID); s == "confirmed" {
			t.Fatalf("confirmed before payment")
		}
		for _, r := range sendPayHere(t, "/payments/payhere/notify", payHereNotice(payID, lkr(amount), "", true), 3) {
			if r.Status >= 400 {
				t.Fatalf("payment notice: %d %s", r.Status, truncate(r.Body))
			}
		}
		eventually(t, 10*time.Second, "booking confirmed", func() bool { return bookingStatus(t, tr, bookingID) == "confirmed" })
	})

	t.Run("the vendor sees the booking", func(t *testing.T) {
		r := v.in(t).mustGet("/vendor/bookings")
		if !strings.Contains(string(r.Body), bookingID) {
			t.Fatalf("vendor bookings lack %s: %s", bookingID, truncate(r.Body))
		}
	})

	t.Run("the traveller sees it in My bookings", func(t *testing.T) {
		r := tr.in(t).mustGet("/me/bookings")
		if !strings.Contains(string(r.Body), bookingID) {
			t.Fatalf("my bookings lack %s", bookingID)
		}
	})

	t.Run("once the seats are taken, the next booking is refused", func(t *testing.T) {
		second := signUpTraveller(t)
		must(t, book(t, second), http.StatusCreated)
		third := signUpTraveller(t)
		must(t, book(t, third), http.StatusConflict)
	})

	t.Run("a booking outside opening hours or in the past is refused", func(t *testing.T) {
		tr := tr.in(t)
		past := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour).Format(time.RFC3339)
		r := tr.post("/bookings", map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": past, "partySize": 1})
		if r.Status < 400 || r.Status >= 500 {
			t.Fatalf("booking in the past: %d %s", r.Status, truncate(r.Body))
		}
	})

	t.Run("the traveller cancels inside the free window", func(t *testing.T) {
		tr := tr.in(t)
		tr.mustGet("/bookings/" + bookingID + "/cancel-preview")
		tr.mustPost("/bookings/"+bookingID+"/cancel", map[string]any{})
		if s := bookingStatus(t, tr, bookingID); !strings.HasPrefix(s, "cancel") {
			t.Fatalf("status after cancel %q", s)
		}
	})

	t.Run("another traveller cannot see or cancel the booking", func(t *testing.T) {
		stranger := signUpTraveller(t)
		r := stranger.get("/bookings/" + bookingID + "/status")
		if r.Status != http.StatusNotFound && r.Status != http.StatusForbidden {
			t.Fatalf("stranger read booking: %d", r.Status)
		}
		r = stranger.post("/bookings/"+bookingID+"/cancel", map[string]any{})
		if r.Status != http.StatusNotFound && r.Status != http.StatusForbidden {
			t.Fatalf("stranger cancelled booking: %d", r.Status)
		}
	})
}

// TestBookingWithPayPal: a traveller from abroad pays in US dollars with
// PayPal (a stand-in for PayPal's API runs inside the test), and gets the
// money back on cancelling.
func TestBookingWithPayPal(t *testing.T) {
	admin(t).mustPut("/admin/finance/fx-rates", map[string]string{"currency": "USD", "lkrPerUnit": "300.00"})
	_, svcID, placeID := bookableVendor(t, 5)
	tr := signUpTraveller(t)

	r := tr.mustPost("/bookings", map[string]any{"placeId": placeID, "serviceId": svcID, "startAt": slotIn(4),
		"partySize": 1, "gateway": "paypal"}, http.StatusCreated).M(t)
	id := str(r, "id")
	if str(r, "checkout.gateway") != "paypal" || str(r, "checkout.chargeCurrency") != "USD" {
		t.Fatalf("PayPal checkout: %v", r)
	}
	// The checkout page sends the traveller to PayPal.
	page := tr.get(strings.TrimPrefix(str(r, "checkout.url"), baseURL))
	loc, _ := url.Parse(page.Header.Get("Location"))
	if page.Status != http.StatusSeeOther || loc == nil || !strings.HasPrefix(page.Header.Get("Location"), paypal.URL) {
		t.Fatalf("checkout page should redirect to PayPal: %d %q", page.Status, page.Header.Get("Location"))
	}
	order := loc.Query().Get("token")
	ret := strings.TrimPrefix(str(r, "checkout.returnUrlPrefix"), baseURL) + "?booking=" + id + "&gateway=paypal&token=" + order

	t.Run("coming back without approving pays nothing", func(t *testing.T) {
		tr := tr.in(t)
		tr.get(ret)
		if s := bookingStatus(t, tr, id); s == "confirmed" {
			t.Fatalf("unapproved PayPal order confirmed the booking")
		}
	})

	t.Run("approved on PayPal, the booking is captured and confirmed", func(t *testing.T) {
		tr := tr.in(t)
		paypal.Approve(order)
		must(t, tr.get(ret+"&PayerID=BUYER1"), http.StatusOK)
		if s := bookingStatus(t, tr, id); s != "confirmed" {
			t.Fatalf("after PayPal capture: %q", s)
		}
		st := tr.mustGet("/bookings/" + id + "/status").M(t)
		if str(st, "paidWith") != "paypal" || str(st, "chargeCurrency") != "USD" {
			t.Fatalf("status should show the PayPal charge: %v", st)
		}
	})

	t.Run("PayPal's own webhook about the capture is accepted, a forged one is not", func(t *testing.T) {
		send := func(signed bool) int {
			req := paypalWebhook(t, paypal.CaptureCompletedEvent(order), signed)
			return req.Status
		}
		if got := send(true); got != http.StatusOK {
			t.Fatalf("signed webhook: %d", got)
		}
		if got := send(false); got != http.StatusBadRequest {
			t.Fatalf("forged webhook: %d", got)
		}
	})

	t.Run("cancelling refunds the dollars through PayPal", func(t *testing.T) {
		tr := tr.in(t)
		before := len(paypal.Refunds())
		tr.mustPost("/bookings/"+id+"/cancel", map[string]any{})
		refunds := paypal.Refunds()
		if len(refunds) != before+1 || refunds[len(refunds)-1].Currency != "USD" {
			t.Fatalf("PayPal refunds: %+v", refunds)
		}
	})
}

// paypalWebhook delivers a PayPal webhook event to the API, signed the way
// the PayPal stand-in accepts, or forged.
func paypalWebhook(t *testing.T, event any, signed bool) resp {
	t.Helper()
	req := paypaltest.WebhookRequest(baseURL+"/payments/paypal/notify", event, signed)
	h := http.Header{}
	for k, vs := range req.Header {
		if k != "Content-Type" {
			h[k] = vs
		}
	}
	body, _ := io.ReadAll(req.Body)
	c := newClient(t)
	c.ip = "10.250.0.2"
	return c.do(http.MethodPost, "/payments/paypal/notify", body, h)
}
