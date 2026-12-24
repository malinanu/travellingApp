package httpapi_test

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/payhere"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/payments/fake"
	phgw "github.com/spotto/server/internal/payments/payhere"
)

// paidFixture is a fixture with a paid per-person session service at
// LKR 2,000, 24h free cancellation and 50% back later.
func fakeGateway(t *testing.T, f *bookingFixture) *fake.Gateway {
	t.Helper()
	g, _ := f.api.Payments.Get("fake")
	gw, ok := g.(*fake.Gateway)
	if !ok {
		t.Fatalf("tests expect the fake gateway, got %T", g)
	}
	return gw
}

func paidFixture(t *testing.T, capacity int) (*bookingFixture, domain.BookableService, *fake.Gateway) {
	f := newBookingFixture(t, "gyms", nil)
	gw := fakeGateway(t, f)
	svc := f.service(domain.BookableService{Type: domain.BookingTypeSession, DurationMins: 60, Capacity: capacity,
		PartySizeMin: 1, PartySizeMax: 4, PricingMode: domain.PricingPerPerson, PriceMinor: 200000, Currency: "LKR",
		FreeCancelHours: 24, LateCancelRefundPct: 50})
	return f, svc, gw
}

type paidBooking struct {
	id, code, paymentID string
	amount              int64
}

func (f *bookingFixture) bookPaid(t *testing.T, token, serviceID, startAt string, party int) (paidBooking, int) {
	t.Helper()
	status, out := doJSON(t, http.MethodPost, f.url("/bookings"), token, map[string]any{
		"placeId": f.placeID, "serviceId": serviceID, "startAt": startAt, "partySize": party})
	if status != http.StatusCreated {
		return paidBooking{}, status
	}
	co, _ := out["checkout"].(map[string]any)
	if co == nil {
		t.Fatalf("a paid booking must come with checkout details: %v", out)
	}
	return paidBooking{id: out["id"].(string), code: out["code"].(string), paymentID: co["paymentId"].(string),
		amount: int64(out["amountMinor"].(float64))}, status
}

// notify posts a gateway notification, signed unless sign is false.
func (f *bookingFixture) notify(t *testing.T, gw *fake.Gateway, orderID, status, eventID string, amountMinor int64, sign bool) int {
	t.Helper()
	fields := map[string]string{"order_id": orderID, "payment_id": "gwpay_" + orderID, "status": status,
		"amount": payments.FormatAmount(amountMinor), "currency": "LKR", "event_id": eventID}
	if sign {
		fields["signature"] = gw.Sign(fields)
	} else {
		fields["signature"] = "forged"
	}
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	res, err := http.Post(f.url("/payments/fake/notify"), "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	must(t, err)
	res.Body.Close()
	return res.StatusCode
}

func (f *bookingFixture) bookingRow(t *testing.T, id string) domain.Booking {
	t.Helper()
	b, err := f.store.BookingByID(f.ctx, id)
	must(t, err)
	return b
}

func (f *bookingFixture) ledgerSum(t *testing.T, bookingID, kind string) (int64, int) {
	t.Helper()
	var sum int64
	var n int
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT COALESCE(sum(amount_minor),0), count(*) FROM ledger_entries WHERE booking_id=$1 AND kind=$2`, bookingID, kind).Scan(&sum, &n))
	return sum, n
}

func TestPaymentHappyPathAndIdempotency(t *testing.T) {
	f, svc, gw := paidFixture(t, 5)
	b, status := f.bookPaid(t, f.travATk, svc.ID, slot(3), 2)
	if status != http.StatusCreated || b.amount != 400000 {
		t.Fatalf("create: %d amount %d", status, b.amount)
	}

	// The checkout page forwards to the gateway with a signed form.
	res, err := http.Get(f.url("/payments/checkout/" + b.paymentID))
	must(t, err)
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(page), `name="order_id" value="`+b.paymentID+`"`) {
		t.Errorf("checkout page: %d %s", res.StatusCode, page)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "form-action") || !strings.Contains(csp, "nonce-") {
		t.Errorf("checkout page CSP: %q", csp)
	}

	if got := f.notify(t, gw, b.paymentID, "succeeded", "ev1", b.amount, false); got != http.StatusBadRequest {
		t.Errorf("forged notification: want 400, got %d", got)
	}
	if row := f.bookingRow(t, b.id); row.Status != domain.BookingAwaitingPayment {
		t.Fatalf("a forged notification must change nothing, status %s", row.Status)
	}

	for i := 0; i < 2; i++ { // the gateway retries: same event twice
		if got := f.notify(t, gw, b.paymentID, "succeeded", "ev1", b.amount, true); got != http.StatusOK {
			t.Fatalf("notify: %d", got)
		}
	}
	row := f.bookingRow(t, b.id)
	if row.Status != domain.BookingConfirmed || row.PaymentStatus != domain.PaymentPaid || row.HoldExpiresAt != nil {
		t.Errorf("after payment: %s / %s", row.Status, row.PaymentStatus)
	}
	net, n := f.ledgerSum(t, b.id, "booking_net")
	if n != 1 || net != row.VendorNetMinor || net != 360000 {
		t.Errorf("ledger: want one booking_net of 360000 (10%% commission), got %d entries summing %d", n, net)
	}
	// A different notification for the same paid order is also harmless.
	f.notify(t, gw, b.paymentID, "succeeded", "ev2", b.amount, true)
	if _, n := f.ledgerSum(t, b.id, "booking_net"); n != 1 {
		t.Errorf("second notification must not double the ledger, got %d entries", n)
	}

	_, st := doJSON(t, http.MethodGet, f.url("/bookings/"+b.id+"/status"), f.travATk, nil)
	if st["status"] != "confirmed" || st["paymentStatus"] != "paid" || st["code"] != b.code {
		t.Errorf("status endpoint: %v", st)
	}
	if code, _ := doJSON(t, http.MethodGet, f.url("/bookings/"+b.id+"/status"), f.travBTk, nil); code != http.StatusNotFound {
		t.Errorf("someone else's booking status: want 404, got %d", code)
	}
}

func TestPaymentAmountMismatchIsNotApplied(t *testing.T) {
	f, svc, gw := paidFixture(t, 5)
	b, _ := f.bookPaid(t, f.travATk, svc.ID, slot(3), 1)
	f.notify(t, gw, b.paymentID, "succeeded", "evx", b.amount-100, true)
	if row := f.bookingRow(t, b.id); row.Status != domain.BookingAwaitingPayment {
		t.Errorf("a short payment must not confirm the booking, got %s", row.Status)
	}
}

func TestPaymentHoldExpiryAndLatePayment(t *testing.T) {
	f, svc, gw := paidFixture(t, 1)
	start := slot(4)
	a, _ := f.bookPaid(t, f.travATk, svc.ID, start, 1)
	if _, code := f.bookPaid(t, f.travBTk, svc.ID, start, 1); code != http.StatusConflict {
		t.Fatalf("a live hold takes the only seat: want 409, got %d", code)
	}
	expire := func(id string) {
		f.store.Pool.Exec(f.ctx, `UPDATE bookings SET hold_expires_at=now()-interval '1 minute' WHERE id=$1`, id)
		_, err := f.store.ExpireBookingHolds(f.ctx)
		must(t, err)
	}
	expire(a.id)
	if row := f.bookingRow(t, a.id); row.Status != domain.BookingExpired {
		t.Fatalf("hold should expire, got %s", row.Status)
	}
	b, code := f.bookPaid(t, f.travBTk, svc.ID, start, 1)
	if code != http.StatusCreated {
		t.Fatalf("seat freed by expiry: want 201, got %d", code)
	}
	// A's payment arrives late, but B holds the seat now: A is refunded.
	f.notify(t, gw, a.paymentID, "succeeded", "late_a", a.amount, true)
	if row := f.bookingRow(t, a.id); row.Status != domain.BookingExpired || row.PaymentStatus != domain.PaymentRefunded {
		t.Errorf("late payment for a taken seat: want expired+refunded, got %s/%s", row.Status, row.PaymentStatus)
	}
	if gw.RefundCount() == 0 {
		t.Error("the late payment should have been refunded through the gateway")
	}
	if _, n := f.ledgerSum(t, a.id, "booking_net"); n != 0 {
		t.Error("a refunded late payment owes the vendor nothing")
	}
	// B's hold also lapses, then B pays late while the seat is free: kept.
	expire(b.id)
	f.notify(t, gw, b.paymentID, "succeeded", "late_b", b.amount, true)
	if row := f.bookingRow(t, b.id); row.Status != domain.BookingConfirmed || row.PaymentStatus != domain.PaymentPaid {
		t.Errorf("late payment with the seat still free: want confirmed/paid, got %s/%s", row.Status, row.PaymentStatus)
	}
}

func TestPaymentCancellationRefunds(t *testing.T) {
	f, svc, gw := paidFixture(t, 10)
	pay := func(token, start string) paidBooking {
		b, code := f.bookPaid(t, token, svc.ID, start, 1)
		if code != http.StatusCreated {
			t.Fatalf("create: %d", code)
		}
		f.notify(t, gw, b.paymentID, "succeeded", "ev_"+b.id, b.amount, true)
		return b
	}

	// Well before the start: full refund, vendor's whole net reversed.
	early := pay(f.travATk, slot(5))
	_, preview := doJSON(t, http.MethodGet, f.url("/bookings/"+early.id+"/cancel-preview"), f.travATk, nil)
	if preview["refundMinor"].(float64) != 200000 || preview["fullRefund"] != true {
		t.Errorf("preview inside the free window: %v", preview)
	}
	_, out := doJSON(t, http.MethodPost, f.url("/bookings/"+early.id+"/cancel"), f.travATk, nil)
	if out["refundMinor"].(float64) != 200000 {
		t.Errorf("full refund expected: %v", out)
	}
	if rev, _ := f.ledgerSum(t, early.id, "refund_reversal"); rev != -180000 {
		t.Errorf("reversal should take back the whole net 180000, got %d", rev)
	}
	row := f.bookingRow(t, early.id)
	if row.PaymentStatus != domain.PaymentRefunded || row.CommissionMinor != 0 || row.VendorNetMinor != 0 {
		t.Errorf("after a full refund nobody keeps anything: %+v", row)
	}

	// Inside 24h: half back; the reversal and commission shrink pro rata.
	late := pay(f.travATk, time.Now().Add(5*time.Hour).Truncate(time.Hour).Format(time.RFC3339))
	_, out = doJSON(t, http.MethodPost, f.url("/bookings/"+late.id+"/cancel"), f.travATk, nil)
	if out["refundMinor"].(float64) != 100000 {
		t.Errorf("late cancel should refund 50%%: %v", out)
	}
	if rev, _ := f.ledgerSum(t, late.id, "refund_reversal"); rev != -90000 {
		t.Errorf("half refund reverses half the net: want -90000, got %d", rev)
	}
	if row := f.bookingRow(t, late.id); row.PaymentStatus != domain.PaymentPartiallyRefunded || row.CommissionMinor != 10000 || row.VendorNetMinor != 90000 {
		t.Errorf("after a half refund: commission %d net %d status %s", row.CommissionMinor, row.VendorNetMinor, row.PaymentStatus)
	}

	// The vendor cancelling always refunds everything, even late.
	vend := pay(f.travBTk, time.Now().Add(3*time.Hour).Truncate(time.Hour).Format(time.RFC3339))
	_, out = doJSON(t, http.MethodPost, f.url("/vendor/bookings/"+vend.id+"/cancel"), f.vendorTk, nil)
	if out["refundMinor"].(float64) != 200000 {
		t.Errorf("vendor cancel should refund in full: %v", out)
	}

	// A gateway that can't refund leaves it for the finance team.
	gw.RefundsUnsupported = true
	defer func() { gw.RefundsUnsupported = false }()
	manual := pay(f.travATk, slot(6))
	doJSON(t, http.MethodPost, f.url("/bookings/"+manual.id+"/cancel"), f.travATk, nil)
	var status string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT status FROM refunds WHERE booking_id=$1`, manual.id).Scan(&status))
	if status != "manual" {
		t.Errorf("unsupported gateway refund: want manual, got %s", status)
	}

	// An unpaid hold just goes away, nothing to refund.
	held, _ := f.bookPaid(t, f.travATk, svc.ID, slot(7), 1)
	_, out = doJSON(t, http.MethodPost, f.url("/bookings/"+held.id+"/cancel"), f.travATk, nil)
	if out["status"] != "cancelled" || out["refundMinor"].(float64) != 0 {
		t.Errorf("cancel unpaid hold: %v", out)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/bookings/"+held.id+"/cancel"), f.travATk, nil); code != http.StatusConflict {
		t.Errorf("cancelling twice: want 409, got %d", code)
	}
}

func TestPaymentPerGuestFeeOnCheckIn(t *testing.T) {
	f := newBookingFixture(t, "restaurants", nil)
	svc := f.service(domain.BookableService{Type: domain.BookingTypeTable, DurationMins: 90, Capacity: 10, PartySizeMin: 1, PartySizeMax: 8})
	book := func(party, day int) (string, string) {
		_, out := doJSON(t, http.MethodPost, f.url("/bookings"), f.travATk, map[string]any{
			"placeId": f.placeID, "serviceId": svc.ID, "startAt": slot(day), "partySize": party})
		return out["id"].(string), out["code"].(string)
	}
	seatedID, seatedCode := book(4, 2)
	first := validate(t, f.srv, f.vendorTk, seatedCode)
	if first["result"] != "valid" {
		t.Fatalf("check-in: %v", first)
	}
	fee, n := f.ledgerSum(t, seatedID, "per_guest_fee")
	row := f.bookingRow(t, seatedID)
	if n != 1 || fee != -4*row.FeePerGuestMinor || row.CommissionMinor != 4*row.FeePerGuestMinor {
		t.Errorf("4 seated guests: want one fee of %d, got %d entries summing %d (commission %d)", -4*row.FeePerGuestMinor, n, fee, row.CommissionMinor)
	}
	validate(t, f.srv, f.vendorTk, seatedCode)
	if _, n := f.ledgerSum(t, seatedID, "per_guest_fee"); n != 1 {
		t.Errorf("scanning twice must not charge twice, got %d entries", n)
	}

	noShowID, _ := book(2, 3)
	doJSON(t, http.MethodPatch, f.url("/vendor/bookings/"+noShowID+"/status"), f.vendorTk, map[string]any{"status": "no_show"})
	if _, n := f.ledgerSum(t, noShowID, "per_guest_fee"); n != 0 {
		t.Error("a no-show costs the vendor nothing")
	}

	manualID, _ := book(3, 4)
	doJSON(t, http.MethodPatch, f.url("/vendor/bookings/"+manualID+"/status"), f.vendorTk, map[string]any{"status": "completed"})
	if fee, n := f.ledgerSum(t, manualID, "per_guest_fee"); n != 1 || fee >= 0 {
		t.Errorf("marking seated by hand charges the fee like a scan: %d entries, %d", n, fee)
	}

	bal, err := f.store.VendorBalance(f.ctx, f.vendor.ID)
	must(t, err)
	if bal.PayableMinor != -7*row.FeePerGuestMinor {
		t.Errorf("vendor owes the fees for 7 seated guests: want %d, got %d", -7*row.FeePerGuestMinor, bal.PayableMinor)
	}
}

func TestBookingChargeSavedCard(t *testing.T) {
	f, svc, _ := paidFixture(t, 5)

	// A local stand-in for PayHere's Charging API, answering in its real
	// response shape: top-level status 1 = request accepted, data.status_code
	// is the payment outcome (2 success, 0 pending, -2 failed).
	var mode atomic.Value
	mode.Store("ok")
	payhereSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/merchant/v1/oauth/token" {
			_, _ = w.Write([]byte(`{"access_token":"ph_tok_1","expires_in":3600}`))
			return
		}
		if r.URL.Path != "/merchant/v1/payment/charge" {
			t.Errorf("unexpected PayHere path %s", r.URL.Path)
			return
		}
		var body map[string]any
		must(t, json.NewDecoder(r.Body).Decode(&body))
		if body["customer_token"] != "cust_tok_saved" || body["currency"] != "LKR" {
			t.Errorf("unexpected PayHere charge body: %+v", body)
		}
		order, _ := body["order_id"].(string)
		amount, _ := body["amount"].(float64)
		currency, code := "LKR", 2
		switch mode.Load().(string) {
		case "declined":
			_, _ = w.Write([]byte(`{"status":-1,"msg":"Card declined"}`))
			return
		case "failed":
			code = -2
		case "pending":
			code = 0
		case "short":
			amount -= 1
		case "usd":
			currency = "USD"
		}
		out, _ := json.Marshal(map[string]any{"status": 1, "msg": "Automatic payment charged successfully", "data": map[string]any{
			"order_id": order, "payment_id": 320025071278, "currency": currency, "amount": amount,
			"status_code": code, "status_message": "x"}})
		_, _ = w.Write(out)
	}))
	defer payhereSrv.Close()

	const merchantSecret = "test-secret"
	f.api.PayHere = payhere.New(payhere.Config{
		MerchantID:     "1211149",
		MerchantSecret: merchantSecret,
		AppID:          "app_1",
		AppSecret:      "app_secret",
		BaseURL:        payhereSrv.URL,
	})
	// Register the real PayHere booking gateway next to the fake one so its
	// signed notify can settle a pending saved-card charge.
	fakeGW, _ := f.api.Payments.Get("fake")
	f.api.Payments = payments.NewRegistry(fakeGW, phgw.New(phgw.Config{MerchantID: "1211149", MerchantSecret: merchantSecret, Sandbox: true}))

	// Seed a saved card for travA.
	pmID := "pm_test_" + f.suffix
	enc, err := auth.EncryptSecret(f.api.TOTPKey, "cust_tok_saved")
	must(t, err)
	_, err = f.store.Pool.Exec(f.ctx, `
		INSERT INTO payment_methods (id, user_id, provider, method, brand, last4, exp_month, exp_year, holder_name, is_default, token_enc)
		VALUES ($1, $2, 'payhere', 'VISA', 'Visa', '4242', 12, 2030, 'Trav A', true, $3)`,
		pmID, f.travAID, enc)
	must(t, err)
	t.Cleanup(func() {
		_, _ = f.store.Pool.Exec(f.ctx, `DELETE FROM payment_methods WHERE id = $1`, pmID)
	})
	charge := func(bookingID, pm string) (int, map[string]any) {
		return doJSON(t, http.MethodPost, f.url("/bookings/"+bookingID+"/charge"), f.travATk, map[string]any{"paymentMethodId": pm})
	}
	book := func(hours int) paidBooking {
		b, status := f.bookPaid(t, f.travATk, svc.ID, slot(hours), 2)
		if status != http.StatusCreated {
			t.Fatalf("bookPaid: %d", status)
		}
		return b
	}

	// 0. The switch is off by default: no saved-card option and the charge
	// endpoint refuses, even with the Charging API credentials set.
	b1 := book(5)
	savedCards := func() bool {
		var opts struct {
			SavedCards bool `json:"savedCards"`
		}
		if code := getAuthJSON(t, f.srv, "/payments/options?amountMinor=400000", f.travATk, &opts); code != http.StatusOK {
			t.Fatalf("payment options: %d", code)
		}
		return opts.SavedCards
	}
	if savedCards() {
		t.Errorf("savedCards must be false while PAYHERE_CHARGING_ENABLED is off")
	}
	if code, _ := charge(b1.id, pmID); code != http.StatusServiceUnavailable {
		t.Errorf("charge with the switch off: want 503, got %d", code)
	}
	if row, _ := f.store.BookingByID(f.ctx, b1.id); row.Status != domain.BookingAwaitingPayment {
		t.Errorf("refused charge must leave the booking awaiting payment, got %s", row.Status)
	}
	f.api.PayHereChargingEnabled = true
	if !savedCards() {
		t.Errorf("savedCards must be true with the switch on and credentials set")
	}

	// 1. Unknown or other user's saved card -> 404.
	if code, _ := charge(b1.id, "pm_missing"); code != http.StatusNotFound {
		t.Errorf("missing card: want 404, got %d", code)
	}

	// 2. Declined (top-level status -1) and failed (status_code -2) -> 402,
	// booking stays awaiting_payment and can be retried.
	for _, m := range []string{"declined", "failed"} {
		mode.Store(m)
		if code, _ := charge(b1.id, pmID); code != http.StatusPaymentRequired {
			t.Errorf("%s card: want 402, got %d", m, code)
		}
		if row := f.bookingRow(t, b1.id); row.Status != domain.BookingAwaitingPayment {
			t.Errorf("%s charge must keep booking awaiting_payment, got %s", m, row.Status)
		}
	}

	// 3. status_code 2 -> 200, booking confirmed, PayHere's payment_id stored.
	mode.Store("ok")
	code, out := charge(b1.id, pmID)
	if code != http.StatusOK || out["status"] != string(domain.BookingConfirmed) || out["paidWith"] != "payhere" {
		t.Fatalf("approved charge: code=%d out=%v", code, out)
	}
	if row := f.bookingRow(t, b1.id); row.Status != domain.BookingConfirmed {
		t.Errorf("booking after saved-card charge: want confirmed, got %s", row.Status)
	}
	var gwPayID string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT gateway_payment_id FROM payments WHERE booking_id=$1 AND status='succeeded'`, b1.id).Scan(&gwPayID))
	if gwPayID != "320025071278" {
		t.Errorf("gateway_payment_id: want PayHere's payment_id, got %q", gwPayID)
	}

	// 4. Answer doesn't match the booking (short amount, other currency):
	// not confirmed from the API response; 202 and wait for the notify.
	for i, m := range []string{"short", "usd"} {
		b := book(7 + i)
		mode.Store(m)
		if code, _ := charge(b.id, pmID); code != http.StatusAccepted {
			t.Errorf("%s answer: want 202, got %d", m, code)
		}
		if row := f.bookingRow(t, b.id); row.Status != domain.BookingAwaitingPayment {
			t.Errorf("%s answer must not confirm the booking, got %s", m, row.Status)
		}
	}

	// 5. Pending (status_code 0) -> 202; a second charge is refused while it's
	// in flight; PayHere's signed notify (2) then confirms the booking.
	b5 := book(10)
	mode.Store("pending")
	if code, _ := charge(b5.id, pmID); code != http.StatusAccepted {
		t.Fatalf("pending charge: want 202, got %d", code)
	}
	if row := f.bookingRow(t, b5.id); row.Status != domain.BookingAwaitingPayment {
		t.Fatalf("pending charge must not confirm yet, got %s", row.Status)
	}
	mode.Store("ok")
	if code, _ := charge(b5.id, pmID); code != http.StatusConflict {
		t.Errorf("second charge while pending: want 409, got %d", code)
	}
	var orderID string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT gateway_order_id FROM payments WHERE booking_id=$1 AND gateway='payhere'`, b5.id).Scan(&orderID))
	phNotify := func(code, sig string) int {
		form := url.Values{"merchant_id": {"1211149"}, "order_id": {orderID}, "payment_id": {"320025071299"},
			"payhere_amount": {payments.FormatAmount(b5.amount)}, "payhere_currency": {"LKR"}, "status_code": {code}}
		if sig == "" {
			sig = phSign(form, merchantSecret)
		}
		form.Set("md5sig", sig)
		res, err := http.Post(f.url("/payments/payhere/notify"), "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
		must(t, err)
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	if code := phNotify("2", strings.Repeat("0", 32)); code != http.StatusBadRequest {
		t.Errorf("forged PayHere notify: want 400, got %d", code)
	}
	if row := f.bookingRow(t, b5.id); row.Status != domain.BookingAwaitingPayment {
		t.Fatalf("forged notify changed the booking: %s", row.Status)
	}
	if code := phNotify("2", ""); code != http.StatusOK {
		t.Fatalf("signed PayHere notify: want 200, got %d", code)
	}
	if row := f.bookingRow(t, b5.id); row.Status != domain.BookingConfirmed {
		t.Errorf("booking after PayHere notify: want confirmed, got %s", row.Status)
	}
}

// phSign is PayHere's notify md5sig: MD5(merchant_id + order_id +
// payhere_amount + payhere_currency + status_code + MD5(secret)), uppercased.
func phSign(f url.Values, secret string) string {
	up := func(s string) string { sum := md5.Sum([]byte(s)); return strings.ToUpper(hex.EncodeToString(sum[:])) }
	return up(f.Get("merchant_id") + f.Get("order_id") + f.Get("payhere_amount") + f.Get("payhere_currency") + f.Get("status_code") + up(secret))
}
