package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/payhere"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/payments/fake"
	"github.com/spotto/server/internal/store/postgres"
)

// checkoutInfo is what the app needs to send the traveller to pay.
type checkoutInfo struct {
	PaymentID string `json:"paymentId"`
	Gateway   string `json:"gateway"`
	// ChargeAmountMinor/ChargeCurrency are what the gateway will take,
	// which differ from the booking's LKR price on gateways that charge
	// another currency.
	ChargeAmountMinor int64  `json:"chargeAmountMinor"`
	ChargeCurrency    string `json:"chargeCurrency"`
	// URL is a page on this API that forwards to the gateway's hosted
	// checkout; the app opens it in a web view or the browser.
	URL string `json:"url"`
	// ReturnURLPrefix is where the gateway sends the traveller back; the
	// app can close its web view when it sees it.
	ReturnURLPrefix string     `json:"returnUrlPrefix"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
}

// bookingWithCheckout is a booking as its traveller sees it, plus, for one
// awaiting payment, how to pay for it. Spotto's commission and the
// vendor's share are business between Spotto and the vendor, so these
// shadowing fields (always nil) keep them out of the traveller's JSON.
type bookingWithCheckout struct {
	domain.Booking
	Checkout *checkoutInfo `json:"checkout,omitempty"`
	// Deal is the reserve-to-unlock deal this booking was made for, with
	// its claim code once the booking is confirmed (see booking_deals.go).
	Deal *bookingDeal `json:"deal,omitempty"`

	// ChargeAmountMinor/ChargeCurrency are what the traveller was charged
	// for a paid booking: the booking's LKR amount, or e.g. USD on PayPal.
	ChargeAmountMinor int64  `json:"chargeAmountMinor,omitempty"`
	ChargeCurrency    string `json:"chargeCurrency,omitempty"`
	PaidWith          string `json:"paidWith,omitempty"`

	CommissionMode    *string `json:"commissionMode,omitempty"`
	CommissionRateBps *int    `json:"commissionRateBps,omitempty"`
	FeePerGuestMinor  *int64  `json:"feePerGuestMinor,omitempty"`
	CommissionMinor   *int64  `json:"commissionMinor,omitempty"`
	VendorNetMinor    *int64  `json:"vendorNetMinor,omitempty"`
}

// travellerBookings is a list of bookings as their traveller sees them,
// each with what was actually charged for it.
func (s *Server) travellerBookings(ctx context.Context, list []domain.Booking) []bookingWithCheckout {
	ids := make([]string, 0, len(list))
	for _, b := range list {
		if b.AmountMinor > 0 {
			ids = append(ids, b.ID)
		}
	}
	paid, err := s.Store.PaidPayments(ctx, ids)
	if err != nil {
		log.Printf("bookings: charged amounts: %v", err)
	}
	out := make([]bookingWithCheckout, len(list))
	for i, b := range list {
		out[i] = withCharge(bookingWithCheckout{Booking: b}, paid)
	}
	s.attachBookingDeals(ctx, out)
	return out
}

// withCharge fills in what was charged for v's booking, from paid (the
// paying payment per booking).
func withCharge(v bookingWithCheckout, paid map[string]postgres.Payment) bookingWithCheckout {
	if p, ok := paid[v.ID]; ok {
		v.ChargeAmountMinor, v.ChargeCurrency, v.PaidWith = p.AmountMinor, p.Currency, p.Gateway
	}
	return v
}

// paidPayment is the payment that paid for b, if any.
func (s *Server) paidPayment(ctx context.Context, b domain.Booking) (postgres.Payment, bool) {
	if b.AmountMinor <= 0 {
		return postgres.Payment{}, false
	}
	paid, err := s.Store.PaidPayments(ctx, []string{b.ID})
	if err != nil {
		log.Printf("payments: load paid payment for booking=%s failed, showing the booking without its charge: %v", b.ID, err)
		return postgres.Payment{}, false
	}
	p, ok := paid[b.ID]
	return p, ok
}

// formatMoney renders minor units: "LKR 4,500", or "USD 16.48" for other
// (two-decimal) currencies.
func formatMoney(minor int64, currency string) string {
	if currency == "" || currency == domain.CurrencyLKR {
		return formatLKR(minor)
	}
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	whole := strings.TrimPrefix(formatLKR(minor/100*100), "LKR ")
	return fmt.Sprintf("%s%s %s.%02d", sign, currency, whole, minor%100)
}

// paidLabel is what a traveller paid for b: "LKR 4,000", or
// "USD 16.48 (LKR 4,000)" when the gateway charged another currency.
func (s *Server) paidLabel(ctx context.Context, b domain.Booking) string {
	if b.AmountMinor <= 0 {
		return ""
	}
	if p, ok := s.paidPayment(ctx, b); ok && p.Currency != b.Currency {
		return formatMoney(p.AmountMinor, p.Currency) + " (" + formatLKR(b.AmountMinor) + ")"
	}
	return formatLKR(b.AmountMinor)
}

// publicBaseURL is this API's own public URL: PUBLIC_API_URL, or (outside
// production only) the request's own host.
func (s *Server) publicBaseURL(r *http.Request) string {
	if s.PublicAPIURL != "" {
		return s.PublicAPIURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// startCheckout opens a payment for a booking awaiting payment, through
// the gateway (and at the amount) q quoted.
func (s *Server) startCheckout(r *http.Request, b domain.Booking, q gatewayQuote) (*checkoutInfo, error) {
	if q.Gateway == nil {
		return nil, errPaymentsUnavailable
	}
	base := s.publicBaseURL(r)
	if f, ok := q.Gateway.(*fake.Gateway); ok && f.CheckoutBaseURL == "" {
		f.CheckoutBaseURL = base
	}
	gw := q.Gateway.Name()
	pay := postgres.Payment{ID: newID("pay"), BookingID: b.ID, Gateway: gw, AmountMinor: q.ChargeMinor, Currency: q.Currency,
		BookingAmountMinor: b.AmountMinor, BookingCurrency: b.Currency, FxRateMicros: q.FxRateMicros}
	pay.GatewayOrderID = pay.ID
	customer := payments.Customer{}
	if me, err := s.Store.UserByID(r.Context(), b.TravellerID); err == nil {
		first, last, _ := strings.Cut(strings.TrimSpace(me.Name), " ")
		customer = payments.Customer{FirstName: first, LastName: last, Email: me.Email, Phone: me.Phone}
	} else {
		log.Printf("payments: load traveller details for booking=%s user=%s failed, checkout opens without them: %v", b.ID, b.TravellerID, err)
	}
	returnURL := base + "/payments/return?booking=" + url.QueryEscape(b.ID) + "&gateway=" + url.QueryEscape(gw)
	session, err := q.Gateway.CreateCheckout(r.Context(), payments.CheckoutRequest{
		OrderID: pay.GatewayOrderID, AmountMinor: q.ChargeMinor, Currency: q.Currency,
		Description: fmt.Sprintf("%s (%s)", b.ServiceName, b.Code), Customer: customer,
		ReturnURL: returnURL, CancelURL: returnURL + "&cancelled=1", NotifyURL: base + "/payments/" + gw + "/notify",
	})
	if err != nil {
		return nil, fmt.Errorf("create %s checkout for booking=%s payment=%s: %w", gw, b.ID, pay.ID, err)
	}
	pay.CheckoutURL, pay.CheckoutFields, pay.GatewayCheckoutRef = session.URL, session.Fields, session.GatewayRef
	pay.CheckoutMethod = payments.CheckoutPost
	if session.Method == payments.CheckoutGet {
		pay.CheckoutMethod = payments.CheckoutGet
	}
	if err := s.Store.CreatePayment(r.Context(), pay); err != nil {
		return nil, fmt.Errorf("save %s payment=%s for booking=%s: %w", gw, pay.ID, b.ID, err)
	}
	return &checkoutInfo{PaymentID: pay.ID, Gateway: gw, ChargeAmountMinor: pay.AmountMinor, ChargeCurrency: pay.Currency,
		URL:             base + "/payments/checkout/" + pay.ID,
		ReturnURLPrefix: base + "/payments/return", ExpiresAt: b.HoldExpiresAt}, nil
}

var errPaymentsUnavailable = errors.New("payments unavailable")

var checkoutPageTmpl = template.Must(template.New("checkout").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + brand.Name + ` · Secure payment</title>
<style>body{font-family:system-ui,sans-serif;background:#faf5ec;color:#123d3a;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}
main{max-width:360px;padding:24px;text-align:center}button{background:#f6b821;color:#123d3a;border:0;border-radius:12px;padding:14px 24px;font-weight:700;font-size:16px}</style>
</head><body><main>
<h1>Taking you to secure payment…</h1>
<p>You pay on {{.Gateway}}'s own page. ` + brand.Name + ` never sees your card details.</p>
<form id="pay" method="post" action="{{.URL}}">{{range $k, $v := .Fields}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<button type="submit">Continue to payment</button></form>
<script nonce="{{.Nonce}}">document.getElementById('pay').submit();</script>
</main></body></html>`))

// handleCheckoutPage forwards the traveller to the gateway's hosted
// checkout with the payment's signed form.
func (s *Server) handleCheckoutPage(w http.ResponseWriter, r *http.Request) {
	pay, err := s.Store.PaymentByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("payments: checkout page: load payment=%s failed: %v", chi.URLParam(r, "id"), err)
	}
	if err != nil || pay.Status != "created" {
		writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to the "+brand.Name+" app to try again.")
		return
	}
	b, err := s.Store.BookingByID(r.Context(), pay.BookingID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("payments: checkout page: load booking=%s for payment=%s failed: %v", pay.BookingID, pay.ID, err)
	}
	if err != nil || b.Status != domain.BookingAwaitingPayment || (b.HoldExpiresAt != nil && b.HoldExpiresAt.Before(time.Now())) {
		writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to the "+brand.Name+" app to try again.")
		return
	}
	gateway, known := s.Payments.Get(pay.Gateway)
	action, err := url.Parse(pay.CheckoutURL)
	if !known || err != nil {
		log.Printf("payments: checkout page: payment=%s gateway=%s known=%t, checkout URL unusable: %v", pay.ID, pay.Gateway, known, err)
		writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to the "+brand.Name+" app to try again.")
		return
	}
	if pay.CheckoutMethod == payments.CheckoutGet {
		// Only ever redirect to a host the gateway vouches for.
		rd, ok := gateway.(payments.Redirector)
		if !ok || !rd.RedirectAllowed(action) {
			log.Printf("payments: refused to redirect payment %s to %s", pay.ID, action.Host)
			writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to the "+brand.Name+" app to try again.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, action.String(), http.StatusSeeOther)
		return
	}
	nonce := randomNonce()
	h := w.Header()
	h.Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-%s'; form-action %s://%s; frame-ancestors 'none'; base-uri 'none'", nonce, action.Scheme, action.Host))
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	gw := gateway.DisplayName()
	if err := checkoutPageTmpl.Execute(w, map[string]any{"URL": pay.CheckoutURL, "Fields": pay.CheckoutFields, "Nonce": nonce, "Gateway": gw}); err != nil {
		log.Printf("payments: checkout page: render payment=%s: %v", pay.ID, err)
	}
}

func randomNonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

var messagePageTmpl = template.Must(template.New("msg").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>` + brand.Name + `</title>
<style>body{font-family:system-ui,sans-serif;background:#faf5ec;color:#123d3a;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}main{max-width:360px;padding:24px;text-align:center}</style>
</head><body><main><h1>{{.Title}}</h1><p>{{.Body}}</p></main></body></html>`))

func writeHTMLMessage(w http.ResponseWriter, status int, title, body string) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := messagePageTmpl.Execute(w, map[string]string{"Title": title, "Body": body}); err != nil {
		log.Printf("payments: render message page %q: %v", title, err)
	}
}

// handlePaymentReturn is where the gateway sends the traveller back. It
// doesn't decide anything: only the signed notification confirms a
// payment, and the app reads the result from the booking's status.
//
// For gateways where Spotto captures the payment itself (PayPal), the
// return carries the gateway's checkout id; Spotto then asks the gateway,
// server to server, to take the money and applies what the gateway
// answers. Nothing in the query string is trusted beyond that id.
func (s *Server) handlePaymentReturn(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("cancelled") == "1" {
		writeHTMLMessage(w, http.StatusOK, "Payment cancelled", "Nothing was charged. Go back to the "+brand.Name+" app to try again.")
		return
	}
	if gw, ok := s.Payments.Get(q.Get("gateway")); ok {
		if _, capturer := gw.(payments.Capturer); capturer && q.Get("token") != "" {
			pay, err := s.Store.PaymentByCheckoutRef(r.Context(), gw.Name(), q.Get("token"))
			if err != nil && !errors.Is(err, postgres.ErrNotFound) {
				log.Printf("payments: return: load %s payment by checkout ref for booking=%s failed: %v", gw.Name(), q.Get("booking"), err)
			}
			if err != nil || pay.BookingID != q.Get("booking") {
				writeHTMLMessage(w, http.StatusNotFound, "We couldn't find that payment", "Go back to the "+brand.Name+" app to check your booking.")
				return
			}
			switch err := s.capturePayment(r.Context(), gw, pay); {
			case errors.Is(err, errHoldLapsed):
				writeHTMLMessage(w, http.StatusOK, "This booking has expired", "Nothing was charged. Go back to the "+brand.Name+" app to book again.")
				return
			case err != nil:
				log.Printf("payments: return: capture %s payment=%s booking=%s failed, waiting for the notification: %v", gw.Name(), pay.ID, pay.BookingID, err)
				writeHTMLMessage(w, http.StatusOK, "We're still confirming your payment", "Check your booking in the "+brand.Name+" app in a few minutes.")
				return
			}
		}
	}
	writeHTMLMessage(w, http.StatusOK, "Thanks! Back to "+brand.Name, "We're confirming your payment. Your booking and its QR code are waiting in the "+brand.Name+" app.")
}

// handlePaymentNotify takes the gateway's server-to-server result. Only a
// correctly signed notification is applied, and each one only once.
func (s *Server) handlePaymentNotify(w http.ResponseWriter, r *http.Request) {
	gw, ok := s.Payments.Get(chi.URLParam(r, "gateway"))
	if !ok {
		s.recordWebhookRejection(r, webhookBookings, chi.URLParam(r, "gateway"), rejectUnknownGateway, "", nil)
		writeErr(w, http.StatusNotFound, "That payment gateway isn't set up here.")
		return
	}
	ev, err := gw.VerifyNotify(r)
	switch {
	case errors.Is(err, payments.ErrIgnoredEvent):
		noteWebhookVerified(r, "", "", "")
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	case errors.Is(err, payments.ErrBadSignature):
		s.recordWebhookRejection(r, webhookBookings, gw.Name(), rejectBadSignature, notifyOrderRef(r), err)
		writeErr(w, http.StatusBadRequest, "The payment notification couldn't be verified.")
		return
	case err != nil:
		// Couldn't check it right now (the gateway's API is down): let
		// the gateway retry later.
		s.recordWebhookRejection(r, webhookBookings, gw.Name(), rejectUnverified, notifyOrderRef(r), err)
		writeErr(w, http.StatusServiceUnavailable, "The notification couldn't be checked right now. Please retry later.")
		return
	}
	noteWebhookVerified(r, ev.OrderID, "", ev.EventKey)
	if ev.Status == payments.EventApproved {
		// Approved but not yet paid: take the money now, in case the
		// traveller never made it back to the return page.
		pay, err := s.Store.PaymentByCheckoutRef(r.Context(), gw.Name(), ev.CheckoutRef)
		if errors.Is(err, postgres.ErrNotFound) {
			log.Printf("payments: %s approval for unknown checkout order=%s event=%s, ignored", gw.Name(), ev.OrderID, ev.EventKey)
			writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
			return
		}
		if err != nil {
			// Don't drop an approved payment over a database blip: the
			// gateway retries a 5xx.
			log.Printf("payments: %s approval order=%s event=%s, load payment: %v", gw.Name(), ev.OrderID, ev.EventKey, err)
			writeErr(w, http.StatusServiceUnavailable, "The notification couldn't be recorded right now. Please retry later.")
			return
		}
		if err := s.capturePayment(r.Context(), gw, pay); err != nil && !errors.Is(err, errHoldLapsed) {
			log.Printf("payments: capture payment=%s order=%s from %s webhook: %v", pay.ID, ev.OrderID, gw.Name(), err)
			writeErr(w, http.StatusServiceUnavailable, "The notification couldn't be recorded right now. Please retry later.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	out, err := s.applyPaymentEvent(r.Context(), gw.Name(), ev)
	noteBookingPaymentApplied(r, out, err)
	if err != nil && !errors.Is(err, postgres.ErrPaymentMismatch) {
		// Let the gateway retry later.
		log.Printf("payments: apply %s notification order=%s event=%s status=%s: %v", gw.Name(), ev.OrderID, ev.EventKey, ev.Status, err)
		writeErr(w, http.StatusInternalServerError, "The payment couldn't be recorded right now. Please retry later.")
		return
	}
	if out.Problem != "" {
		log.Printf("payments: %s notification order=%s event=%s: %s", gw.Name(), ev.OrderID, ev.EventKey, out.Problem)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// applyPaymentEvent applies a verified notification and does the
// follow-up work outside the transaction: confirmation messages, or the
// refund when the booking couldn't be kept.
func (s *Server) applyPaymentEvent(ctx context.Context, gateway string, ev payments.NotifyEvent) (postgres.PaymentOutcome, error) {
	out, err := s.Store.ApplyPaymentEvent(ctx, postgres.PaymentEvent{
		Gateway: gateway, EventKey: ev.EventKey, OrderID: ev.OrderID, GatewayPaymentID: ev.GatewayPaymentID,
		Status: string(ev.Status), AmountMinor: ev.AmountMinor, Currency: ev.Currency, Payload: ev.Raw,
	})
	if err != nil {
		return out, err
	}
	if out.Confirmed {
		s.notifyBookingConfirmed(ctx, out.Booking)
	}
	if out.Refund != nil {
		s.processRefund(ctx, *out.Refund)
	}
	return out, nil
}

// processRefund asks the gateway to pay a recorded refund. A gateway that
// can't refund automatically leaves it for the finance team ("manual").
//
// The refund goes back through the gateway the booking was paid with, in
// the currency it was charged in.
//
// When the gateway pays it, the traveller gets the refund email (T7).
func (s *Server) processRefund(ctx context.Context, rf postgres.Refund) {
	if s.refundAtGateway(ctx, rf) == "succeeded" {
		s.emailRefundProcessed(ctx, rf.ID)
	}
}

// refundAtGateway does processRefund's work without the email, and returns
// the status the refund was left in: succeeded, manual or failed.
// cancelBooking uses it directly because its cancellation email already
// says the money is on its way back.
func (s *Server) refundAtGateway(ctx context.Context, rf postgres.Refund) string {
	gw, ok := s.Payments.Get(rf.Gateway)
	if !ok || rf.GatewayPaymentID == "" {
		s.setRefundStatusLogged(ctx, rf.ID, "manual", "")
		return "manual"
	}
	amount, currency := rf.GatewayAmountMinor, rf.GatewayCurrency
	if currency == "" {
		amount, currency = rf.AmountMinor, rf.Currency
	}
	res, err := gw.Refund(ctx, payments.RefundRequest{IdempotencyKey: rf.ID, OrderID: rf.GatewayOrderID, GatewayPaymentID: rf.GatewayPaymentID,
		AmountMinor: amount, Currency: currency, Reason: rf.Reason})
	switch {
	case errors.Is(err, payments.ErrRefundUnsupported):
		s.setRefundStatusLogged(ctx, rf.ID, "manual", "")
		return "manual"
	case err != nil:
		log.Printf("payments: refund=%s booking=%s via %s (%d %s) failed: %v", rf.ID, rf.BookingID, rf.Gateway, amount, currency, err)
		s.setRefundStatusLogged(ctx, rf.ID, "failed", "")
		s.alertRefundFailed(ctx, rf) // email_lifecycle_send.go
		return "failed"
	default:
		s.setRefundStatusLogged(ctx, rf.ID, "succeeded", res.GatewayRefundID)
		return "succeeded"
	}
}

// setRefundStatusLogged records a refund's outcome. A failure here means
// the money moved (or didn't) but the refund row doesn't say so, which the
// finance team must reconcile by hand, so it is logged loudly.
func (s *Server) setRefundStatusLogged(ctx context.Context, refundID, status, gatewayRefundID string) {
	if err := s.Store.SetRefundStatus(context.WithoutCancel(ctx), refundID, status, gatewayRefundID); err != nil {
		log.Printf("ALERT payments: refund=%s is now %s at the gateway but recording that failed (gateway_refund_id=%s): %v",
			refundID, status, orDash(gatewayRefundID), err)
	}
}

// notifyBookingConfirmed tells the traveller (email) and the vendor's team
// (dashboard notification and push) about a confirmed booking.
func (s *Server) notifyBookingConfirmed(ctx context.Context, b domain.Booking) {
	// A booking made to unlock a deal gets the deal's claim code now.
	s.issueBookingDealClaim(ctx, b)
	serviceName := b.ServiceName
	if serviceName == "" {
		if svc, err := s.Store.BookableServiceByID(ctx, b.ServiceID); err == nil {
			serviceName = svc.Name
		}
	}
	paid := s.paidLabel(ctx, b)
	me, err := s.Store.UserByID(ctx, b.TravellerID)
	if err != nil {
		log.Printf("payments: booking confirmed email, load traveller=%s booking=%s: %v", b.TravellerID, b.ID, err)
	}
	if err == nil && me.Email != "" {
		receipt := s.documentEmailLink("Download your receipt (PDF)", func() (postgres.Document, error) { return s.issueBookingReceipt(ctx, b) })
		_ = s.queueEmail(ctx, outEmail{Key: emailBookingConfirmed, To: me.Email, ToUserID: me.ID,
			Subject: "Your " + brand.Name + " booking is confirmed", HTML: bookingConfirmedEmailHTML(b, serviceName, paid, receipt),
			IdempotencyKey: emailBookingConfirmed + ":" + b.ID})
	}
	s.emailVendorOwner(ctx, b.VendorID, outEmail{Key: emailVendorNewBooking,
		Subject: "New booking: " + serviceName, HTML: vendorNewBookingEmailHTML(b, serviceName, paid, s.VendorAppURL+"/bookings"),
		IdempotencyKey: emailVendorNewBooking + ":" + b.ID})
	sub := fmt.Sprintf("%s, party of %d", inSriLanka(b.StartAt).Format("Jan 2, 3:04 PM"), b.PartySize)
	if b.AmountMinor > 0 {
		sub += ", paid " + formatLKR(b.AmountMinor)
	}
	if err := s.Store.UpsertVendorNotification(ctx, b.VendorID, domain.VendorNotification{
		ID: "notif_booking_" + b.ID, Icon: "Calendar", Tone: "teal",
		Title: "New booking: " + serviceName, Sub: sub, Time: "just now", Unread: true,
	}); err != nil {
		log.Printf("payments: vendor dashboard notification vendor=%s booking=%s: %v", b.VendorID, b.ID, err)
	}
	s.dispatchVendorPush(ctx, b.VendorID, "", "New booking: "+serviceName, sub, map[string]string{"type": "booking", "bookingId": b.ID})
}

// formatLKR renders minor units as "LKR 4,500" (or "LKR 4,500.50").
func formatLKR(minor int64) string {
	whole, cents := minor/100, minor%100
	digits := fmt.Sprint(whole)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if cents != 0 {
		return fmt.Sprintf("LKR %s.%02d", b.String(), cents)
	}
	return "LKR " + b.String()
}

// ---- traveller endpoints ----

// ownBooking loads one of the calling traveller's bookings.
func (s *Server) ownBooking(w http.ResponseWriter, r *http.Request) (domain.Booking, bool) {
	c := auth.FromContext(r.Context())
	b, err := s.Store.BookingByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("load booking=%s for user=%s: %w", chi.URLParam(r, "id"), c.Subject, err), "bookings: own booking")
		return b, false
	}
	if err != nil || b.TravellerID != c.Subject {
		writeErr(w, http.StatusNotFound, "That booking couldn't be found.")
		return b, false
	}
	return b, true
}

// handleBookingStatus is polled by the app while the traveller pays.
func (s *Server) handleBookingStatus(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownBooking(w, r)
	if !ok {
		return
	}
	out := map[string]any{
		"id": b.ID, "code": b.Code, "status": b.Status, "paymentStatus": b.PaymentStatus,
		"holdExpiresAt": b.HoldExpiresAt, "amountMinor": b.AmountMinor, "currency": b.Currency,
	}
	if p, ok := s.paidPayment(r.Context(), b); ok {
		out["chargeAmountMinor"], out["chargeCurrency"], out["paidWith"] = p.AmountMinor, p.Currency, p.Gateway
	}
	if d := s.bookingDealOf(r.Context(), b); d != nil {
		out["deal"] = d
	}
	writeJSON(w, http.StatusOK, out)
}

// handleBookingCheckout opens a new payment attempt for a booking still
// holding its seats (after a failed payment, or if the app was closed).
func (s *Server) handleBookingCheckout(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownBooking(w, r)
	if !ok {
		return
	}
	if b.Status != domain.BookingAwaitingPayment || b.HoldExpiresAt == nil || !b.HoldExpiresAt.After(time.Now()) {
		writeErr(w, http.StatusConflict, "This booking is no longer waiting for payment. Book again to pick a new time.")
		return
	}
	var req struct {
		Gateway string `json:"gateway"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "The request body isn't valid JSON.")
			return
		}
	}
	if req.Gateway == "" {
		// Retry with whatever the traveller chose last time, if it's
		// still on.
		if pays, err := s.Store.PaymentsByBooking(r.Context(), b.ID); err == nil && len(pays) > 0 {
			if _, ok := s.Payments.Get(pays[0].Gateway); ok {
				req.Gateway = pays[0].Gateway
			}
		}
	}
	q, err := s.quoteGateway(r.Context(), req.Gateway, b.AmountMinor, b.Currency)
	if err != nil {
		writePaymentStartErr(w, err)
		return
	}
	co, err := s.startCheckout(r, b, q)
	if err != nil {
		writePaymentStartErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bookingWithCheckout{Booking: b, Checkout: co})
}

// savedCardCharging reports whether travellers can pay a booking with a
// saved card: the switch is on and PayHere's Business App credentials
// for the Charging API are set.
func (s *Server) savedCardCharging() bool {
	return s.PayHereChargingEnabled && s.PayHere.CanCharge()
}

// handleBookingCharge charges a traveller's saved PayHere card token for a
// booking awaiting payment via PayHere's Charging API.
func (s *Server) handleBookingCharge(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownBooking(w, r)
	if !ok {
		return
	}
	if b.Status != domain.BookingAwaitingPayment || b.HoldExpiresAt == nil || !b.HoldExpiresAt.After(time.Now()) {
		writeErr(w, http.StatusConflict, "This booking is no longer waiting for payment. Book again to pick a new time.")
		return
	}
	if !s.savedCardCharging() {
		writeErr(w, http.StatusServiceUnavailable, "Saved-card charging isn't available right now.")
		return
	}
	var req struct {
		PaymentMethodID string `json:"paymentMethodId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.PaymentMethodID) == "" {
		writeErr(w, http.StatusBadRequest, "Choose a saved card to pay with.")
		return
	}
	ctx := r.Context()
	pm, err := s.Store.PaymentMethodByID(ctx, b.TravellerID, strings.TrimSpace(req.PaymentMethodID))
	if errors.Is(err, postgres.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Saved card not found.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if pm.Provider != "payhere" || pm.TokenEnc == "" {
		writeErr(w, http.StatusBadRequest, "This saved card can't be charged directly.")
		return
	}
	token, err := auth.DecryptSecret(s.TOTPKey, pm.TokenEnc)
	if err != nil || token == "" {
		log.Printf("payments: decrypt saved card %s: %v", pm.ID, err)
		writeErr(w, http.StatusInternalServerError, "This saved card can't be used right now. Please pay another way.")
		return
	}
	pay := postgres.Payment{
		ID:                 newID("pay"),
		BookingID:          b.ID,
		Gateway:            "payhere",
		AmountMinor:        b.AmountMinor,
		Currency:           b.Currency,
		BookingAmountMinor: b.AmountMinor,
		BookingCurrency:    b.Currency,
	}
	pay.GatewayOrderID = pay.ID
	// CHARGE marks a saved-card charge; a partial unique index allows only
	// one open or successful one per booking, so a double tap or retry can't
	// charge the card twice.
	pay.CheckoutMethod = "CHARGE"
	if err := s.Store.CreatePayment(ctx, pay); err != nil {
		if postgres.IsUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "A charge for this booking is already being processed.")
			return
		}
		storeErr(w, err)
		return
	}
	res, err := s.PayHere.Charge(ctx, payhere.ChargeRequest{
		OrderID:       pay.GatewayOrderID,
		Items:         fmt.Sprintf("%s (%s)", b.ServiceName, b.Code),
		Currency:      b.Currency,
		AmountCents:   b.AmountMinor,
		CustomerToken: token,
		Custom1:       b.ID,
		NotifyURL:     s.publicBaseURL(r) + "/payments/payhere/notify",
	})
	if err != nil {
		if errors.Is(err, payhere.ErrChargeFailed) {
			log.Printf("payments: saved-card charge declined booking=%s pm=%s: %v", b.ID, pm.ID, err)
			// Declined: nothing was taken, so free the booking for another try.
			// Other errors leave the payment open, since the charge may have
			// gone through; PayHere's notify settles it.
			if ferr := s.Store.SetPaymentFailed(ctx, pay.ID); ferr != nil {
				log.Printf("payments: mark declined charge %s failed: %v", pay.ID, ferr)
			}
			writeErr(w, http.StatusPaymentRequired, "Your saved card couldn't be charged. Please try another card or checkout.")
			return
		}
		if errors.Is(err, payhere.ErrChargePending) {
			// PayHere took the request but hasn't settled the payment; its
			// signed notify will. Leave the payment open.
			log.Printf("payments: saved-card charge pending booking=%s pay=%s: %v", b.ID, pay.ID, err)
			writeErr(w, http.StatusAccepted, "Your payment is being confirmed.")
			return
		}
		log.Printf("payments: saved-card charge error booking=%s pm=%s: %v", b.ID, pm.ID, err)
		writeErr(w, http.StatusBadGateway, "Couldn't reach PayHere to charge your card. Please try again.")
		return
	}
	// Only confirm the booking from the API response when it matches the
	// booking exactly; otherwise PayHere's signed notify, which is checked
	// against the order, decides.
	charged, amtErr := payhere.ParseAmount(res.Amount)
	if (res.Currency != "" && !strings.EqualFold(res.Currency, b.Currency)) ||
		(res.Amount != "" && (amtErr != nil || charged != b.AmountMinor)) ||
		(res.OrderID != "" && res.OrderID != pay.GatewayOrderID) {
		log.Printf("payments: charge %s answered order=%s %s %s, booking wants %s %d; waiting for notify",
			pay.ID, res.OrderID, res.Amount, res.Currency, b.Currency, b.AmountMinor)
		writeErr(w, http.StatusAccepted, "Your payment is being confirmed.")
		return
	}
	gatewayPaymentID := res.PaymentID
	if gatewayPaymentID == "" {
		gatewayPaymentID = pay.GatewayOrderID
	}
	if _, err := s.applyPaymentEvent(ctx, "payhere", payments.NotifyEvent{
		EventKey:         "payhere:charge:" + pay.GatewayOrderID,
		OrderID:          pay.GatewayOrderID,
		GatewayPaymentID: gatewayPaymentID,
		Status:           payments.EventSucceeded,
		AmountMinor:      b.AmountMinor,
		Currency:         b.Currency,
	}); err != nil {
		if errors.Is(err, postgres.ErrPaymentMismatch) {
			// The card was charged but the amount recorded for the payment
			// doesn't match. It's logged on the payment event for finance;
			// don't report success.
			log.Printf("payments: charge %s succeeded but couldn't be applied to booking %s: %v", pay.ID, b.ID, err)
			writeErr(w, http.StatusConflict, "Your payment couldn't be confirmed automatically. Our team will check it; please contact support if your booking isn't confirmed soon.")
			return
		}
		writeInternalErr(w, fmt.Errorf("apply saved-card charge payment=%s booking=%s: %w", pay.ID, b.ID, err), "payments: saved-card charge")
		return
	}
	updated, err := s.Store.BookingByID(ctx, b.ID)
	if err != nil {
		log.Printf("payments: reload booking=%s after saved-card charge payment=%s failed, returning the earlier copy: %v", b.ID, pay.ID, err)
		updated = b
	}
	writeJSON(w, http.StatusOK, bookingWithCheckout{
		Booking:           updated,
		ChargeAmountMinor: b.AmountMinor,
		ChargeCurrency:    b.Currency,
		PaidWith:          "payhere",
	})
}

func writePaymentStartErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPaymentsUnavailable):
		writeErr(w, http.StatusServiceUnavailable, "Online payment isn't available right now.")
		return
	case errors.Is(err, errUnknownGateway):
		writeErr(w, http.StatusBadRequest, "That payment method isn't available. Choose another one.")
		return
	case errors.Is(err, errFxUnavailable):
		writeErr(w, http.StatusConflict, "That payment method isn't available right now. Choose another one.")
		return
	}
	log.Printf("payments: start checkout: %v", err)
	writeErr(w, http.StatusBadGateway, "Couldn't start the payment. Please try again.")
}

// handleCancelPreview tells the traveller what they'd get back before they
// confirm a cancellation.
func (s *Server) handleCancelPreview(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownBooking(w, r)
	if !ok {
		return
	}
	now := time.Now()
	cancellable := (b.Status == domain.BookingConfirmed || b.Status == domain.BookingAwaitingPayment) && b.StartAt.After(now)
	refund := int64(0)
	if cancellable {
		refund = domain.RefundFor(b, now, false)
	}
	freeUntil := b.StartAt.Add(-time.Duration(b.FreeCancelHours) * time.Hour)
	out := map[string]any{
		"cancellable": cancellable, "refundMinor": refund, "currency": b.Currency,
		"paidMinor": b.AmountMinor - b.RefundedMinor, "fullRefund": refund > 0 && refund == b.AmountMinor-b.RefundedMinor,
		"freeCancelUntil": freeUntil,
	}
	// What goes back, and what was paid, in the currency the traveller was
	// charged in (the same as the above unless e.g. PayPal charged USD).
	out["gatewayRefundMinor"], out["gatewayPaidMinor"], out["gatewayCurrency"] = refund, b.AmountMinor-b.RefundedMinor, b.Currency
	if p, ok := s.paidPayment(r.Context(), b); ok && p.Currency != b.Currency {
		out["gatewayRefundMinor"] = domain.ProportionalRefund(refund, p.BookingAmount(), p.AmountMinor)
		out["gatewayPaidMinor"] = domain.ProportionalRefund(b.AmountMinor-b.RefundedMinor, p.BookingAmount(), p.AmountMinor)
		out["gatewayCurrency"] = p.Currency
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- fake gateway (development only) ----

var fakePayTmpl = template.Must(template.New("fakepay").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Test payment</title>
<style>body{font-family:system-ui,sans-serif;background:#faf5ec;color:#123d3a;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0}main{max-width:360px;padding:24px;text-align:center}button{border:0;border-radius:12px;padding:14px 24px;font-weight:700;font-size:16px;margin:6px}</style>
</head><body><main><h1>Test payment</h1><p>No real money moves. Order {{.Order}}: {{.Currency}} {{.Amount}}</p>
<form method="post" action="/payments/fake/complete">
<input type="hidden" name="order_id" value="{{.Order}}"><input type="hidden" name="amount" value="{{.Amount}}"><input type="hidden" name="currency" value="{{.Currency}}">
<button name="status" value="succeeded" style="background:#f6b821">Pay</button><button name="status" value="failed">Decline</button></form>
</main></body></html>`))

// handleFakePay is the fake gateway's "hosted checkout" (development only).
func (s *Server) handleFakePay(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.fakeGateway(); !ok || s.IsProduction {
		writeErr(w, http.StatusNotFound, "Not found.")
		return
	}
	r.ParseForm()
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := fakePayTmpl.Execute(w, map[string]string{"Order": r.PostForm.Get("order_id"), "Amount": r.PostForm.Get("amount"),
		"Currency": r.PostForm.Get("currency")}); err != nil {
		log.Printf("payments: fake gateway: render checkout page: %v", err)
	}
}

// handleFakeComplete plays the gateway's part: it signs and applies the
// notification, then sends the traveller back (development only).
func (s *Server) handleFakeComplete(w http.ResponseWriter, r *http.Request) {
	g, ok := s.fakeGateway()
	if !ok || s.IsProduction {
		writeErr(w, http.StatusNotFound, "Not found.")
		return
	}
	r.ParseForm()
	status := r.PostForm.Get("status")
	fields := map[string]string{"order_id": r.PostForm.Get("order_id"), "payment_id": "fakepay_" + randomHexID(),
		"status": status, "amount": r.PostForm.Get("amount"), "currency": r.PostForm.Get("currency"), "event_id": randomHexID()}
	fields["signature"] = g.Sign(fields)
	form := url.Values{}
	for k, v := range fields {
		form.Set(k, v)
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	orderID := r.PostForm.Get("order_id")
	if strings.HasPrefix(orderID, "pur_") {
		// A one-off purchase (ad campaign, paid content), not a booking.
		if ev, err := g.VerifyNotify(req); err == nil {
			if _, err := s.applyPurchaseEvent(r.Context(), postgres.PurchaseEvent{Gateway: g.Name(), OrderID: ev.OrderID,
				GatewayPaymentID: ev.GatewayPaymentID, Status: string(ev.Status), AmountMinor: ev.AmountMinor, Currency: ev.Currency}); err != nil {
				log.Printf("payments: fake gateway: apply purchase order=%s: %v", orderID, err)
			}
		} else {
			log.Printf("payments: fake gateway: verify purchase order=%s: %v", orderID, err)
		}
		target := "/purchases/return?purchase=" + url.QueryEscape(orderID)
		if status != "succeeded" {
			target += "&cancelled=1"
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	if ev, err := g.VerifyNotify(req); err == nil {
		if _, err := s.applyPaymentEvent(r.Context(), g.Name(), ev); err != nil {
			log.Printf("payments: fake gateway: apply payment order=%s: %v", orderID, err)
		}
	} else {
		log.Printf("payments: fake gateway: verify payment order=%s: %v", orderID, err)
	}
	// Send the traveller back to this API's own return page for the
	// booking: never to a URL taken from the request.
	target := "/payments/return"
	if pay, err := s.Store.PaymentByID(r.Context(), r.PostForm.Get("order_id")); err == nil {
		target += "?booking=" + url.QueryEscape(pay.BookingID)
		if status != "succeeded" {
			target += "&cancelled=1"
		}
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func randomHexID() string { return strings.TrimPrefix(newID("x"), "x_") }

// handlePaymentOptions lists how a traveller can pay amountMinor (LKR),
// with what each gateway would charge.
func (s *Server) handlePaymentOptions(w http.ResponseWriter, r *http.Request) {
	amount, err := strconv.ParseInt(r.URL.Query().Get("amountMinor"), 10, 64)
	if err != nil || amount <= 0 || amount > 100_000_000_00 {
		writeErr(w, http.StatusBadRequest, "The amount must be a positive number in minor units (amountMinor).")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"currency": domain.CurrencyLKR, "amountMinor": amount,
		"options": s.paymentOptions(r.Context(), amount), "savedCards": s.savedCardCharging()})
}
