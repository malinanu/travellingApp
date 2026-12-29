package httpapi

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/payments/fake"
	"github.com/spotto/server/internal/store/postgres"
)

// purchaseInfo is how the app or web sends the buyer to pay.
type purchaseInfo struct {
	PurchaseID  string `json:"purchaseId"`
	Gateway     string `json:"gateway"`
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
	URL         string `json:"url"`
	// ReturnURLPrefix is where the gateway sends the buyer back; the app
	// closes its in-app browser when it sees it.
	ReturnURLPrefix string `json:"returnUrlPrefix"`
}

var errNoPurchaseGateway = errors.New("no gateway for one-off purchases")

// purchaseGateway is the gateway one-off purchases go through: the first
// one that charges in LKR and needs no server-side capture (PayHere in
// production, the fake gateway in development and tests).
func (s *Server) purchaseGateway(currency string) payments.Gateway {
	for _, g := range s.Payments.Enabled() {
		if _, capturer := g.(payments.Capturer); capturer {
			continue
		}
		if g.ChargeCurrency() == currency {
			return g
		}
	}
	return nil
}

// startPurchase opens a checkout for a one-off purchase.
func (s *Server) startPurchase(r *http.Request, userID, purpose, subjectID, description string, amountMinor int64, currency string) (*purchaseInfo, error) {
	if amountMinor <= 0 {
		return nil, errors.New("nothing to pay")
	}
	gw := s.purchaseGateway(currency)
	if gw == nil {
		return nil, errNoPurchaseGateway
	}
	base := s.publicBaseURL(r)
	if f, ok := gw.(*fake.Gateway); ok && f.CheckoutBaseURL == "" {
		f.CheckoutBaseURL = base
	}
	p := postgres.Purchase{ID: newID("pur"), UserID: userID, Purpose: purpose, SubjectID: subjectID, Description: description,
		Gateway: gw.Name(), AmountMinor: amountMinor, Currency: currency}
	customer := payments.Customer{}
	if u, err := s.Store.UserByID(r.Context(), userID); err == nil {
		first, last, _ := strings.Cut(strings.TrimSpace(u.Name), " ")
		customer = payments.Customer{FirstName: first, LastName: last, Email: u.Email, Phone: u.Phone}
	} else {
		// The checkout still opens; the buyer types their details there.
		log.Printf("purchases: load buyer details failed, checkout opens without them (user_id=%s): %v", userID, err)
	}
	returnURL := base + "/purchases/return?purchase=" + url.QueryEscape(p.ID)
	session, err := gw.CreateCheckout(r.Context(), payments.CheckoutRequest{
		OrderID: p.ID, AmountMinor: amountMinor, Currency: currency, Description: description, Customer: customer,
		ReturnURL: returnURL, CancelURL: returnURL + "&cancelled=1", NotifyURL: base + "/purchases/" + gw.Name() + "/notify",
	})
	if err != nil {
		return nil, fmt.Errorf("create %s checkout for purchase %s: %w", gw.Name(), p.ID, err)
	}
	p.CheckoutURL, p.CheckoutFields, p.CheckoutMethod = session.URL, session.Fields, payments.CheckoutPost
	if session.Method == payments.CheckoutGet {
		p.CheckoutMethod = payments.CheckoutGet
	}
	if err := s.Store.CreatePurchase(r.Context(), p); err != nil {
		return nil, fmt.Errorf("save purchase %s: %w", p.ID, err)
	}
	return &purchaseInfo{PurchaseID: p.ID, Gateway: gw.Name(), AmountMinor: amountMinor, Currency: currency,
		URL: base + "/purchases/checkout/" + p.ID, ReturnURLPrefix: base + "/purchases/return"}, nil
}

func writePurchaseErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoPurchaseGateway) {
		writeErr(w, http.StatusServiceUnavailable, "Payments aren't available right now.")
		return
	}
	writeUpstreamErr(w, http.StatusBadGateway, err, "purchases: start checkout", "Couldn't start the payment. Please try again.")
}

// handlePurchaseCheckoutPage forwards the buyer to the gateway's hosted
// checkout with the purchase's signed form.
func (s *Server) handlePurchaseCheckoutPage(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.PurchaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("purchase checkout page: load purchase failed (purchase_id=%s): %v", chi.URLParam(r, "id"), err)
	}
	if err != nil || p.Status != "created" {
		writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to "+brand.Name+" to try again.")
		return
	}
	gateway, known := s.Payments.Get(p.Gateway)
	action, err := url.Parse(p.CheckoutURL)
	if !known || err != nil {
		log.Printf("purchase checkout page: can't open checkout (purchase_id=%s gateway=%s known=%t): %v", p.ID, p.Gateway, known, err)
		writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to "+brand.Name+" to try again.")
		return
	}
	if p.CheckoutMethod == payments.CheckoutGet {
		rd, ok := gateway.(payments.Redirector)
		if !ok || !rd.RedirectAllowed(action) {
			writeHTMLMessage(w, http.StatusGone, "This payment link has expired", "Go back to "+brand.Name+" to try again.")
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
	if err := checkoutPageTmpl.Execute(w, map[string]any{"URL": p.CheckoutURL, "Fields": p.CheckoutFields, "Nonce": nonce, "Gateway": gateway.DisplayName()}); err != nil {
		log.Printf("purchase checkout page: render template failed (purchase_id=%s): %v", p.ID, err)
	}
}

// handlePurchaseReturn is where the buyer lands after paying. Only the
// signed notification confirms a payment; the app reads the result from
// GET /me/purchases/{id}.
func (s *Server) handlePurchaseReturn(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("cancelled") == "1" {
		writeHTMLMessage(w, http.StatusOK, "Payment cancelled", "Nothing was charged. Go back to "+brand.Name+" to try again.")
		return
	}
	writeHTMLMessage(w, http.StatusOK, "Thanks! Back to "+brand.Name, "We're confirming your payment. It shows in "+brand.Name+" in a moment.")
}

// handlePurchaseNotify applies the gateway's signed server-to-server result
// for a purchase, once.
func (s *Server) handlePurchaseNotify(w http.ResponseWriter, r *http.Request) {
	gw, ok := s.Payments.Get(chi.URLParam(r, "gateway"))
	if !ok {
		s.recordWebhookRejection(r, webhookPurchases, chi.URLParam(r, "gateway"), rejectUnknownGateway, "", nil)
		writeErr(w, http.StatusNotFound, "This payment gateway isn't known here.")
		return
	}
	ev, err := gw.VerifyNotify(r)
	switch {
	case errors.Is(err, payments.ErrIgnoredEvent):
		noteWebhookVerified(r, "", "", "")
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	case errors.Is(err, payments.ErrBadSignature):
		s.recordWebhookRejection(r, webhookPurchases, gw.Name(), rejectBadSignature, notifyOrderRef(r), err)
		writeErr(w, http.StatusBadRequest, "The payment notification couldn't be verified.")
		return
	case err != nil:
		s.recordWebhookRejection(r, webhookPurchases, gw.Name(), rejectUnverified, notifyOrderRef(r), err)
		writeErr(w, http.StatusServiceUnavailable, "The payment notification couldn't be checked right now. Please send it again later.")
		return
	}
	noteWebhookVerified(r, ev.OrderID, "", ev.EventKey)
	out, err := s.applyPurchaseEvent(r.Context(), postgres.PurchaseEvent{
		Gateway: gw.Name(), OrderID: ev.OrderID, GatewayPaymentID: ev.GatewayPaymentID,
		Status: string(ev.Status), AmountMinor: ev.AmountMinor, Currency: ev.Currency,
	})
	switch {
	case errors.Is(err, postgres.ErrNotFound):
		noteWebhookOutcome(r, rejectUnknownOrder, "")
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	case errors.Is(err, postgres.ErrPaymentMismatch):
		noteWebhookOutcome(r, rejectAmountMismatch, out.Problem)
		log.Printf("purchases: payment doesn't match the purchase (gateway=%s order_id=%s): %s", gw.Name(), ev.OrderID, out.Problem)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	case err != nil:
		// A 5xx makes the gateway send the notification again.
		writeInternalErr(w, err, "purchases: record payment gateway="+gw.Name()+" order="+ev.OrderID)
		return
	}
	if out.Problem != "" {
		log.Printf("purchases: payment applied with a problem (gateway=%s order_id=%s): %s", gw.Name(), ev.OrderID, out.Problem)
	}
	if ev.Status == payments.EventSucceeded && !out.NewlyPaid {
		noteWebhookOutcome(r, webhookDuplicate, "already paid")
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleMyPurchase reports a purchase's status to its buyer (polled while
// they pay).
func (s *Server) handleMyPurchase(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	p, err := s.Store.PurchaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, err, "load my purchase "+chi.URLParam(r, "id"))
		return
	}
	if err != nil || p.UserID != c.Subject {
		writeErr(w, http.StatusNotFound, "That payment couldn't be found.")
		return
	}
	writeJSON(w, http.StatusOK, p)
}
