package httpapi

// Vendor subscriptions and saved cards, paid through PayHere.
//
// Nothing here ever trusts the browser or app to say a payment happened.
// Checkout only creates a pending order and signs the fields PayHere needs;
// a plan changes only when PayHere's server-to-server notify callback
// arrives with a valid signature for an order we created, with the amount
// and currency we asked for.

import (
	"context"
	"errors"
	"fmt"
	"github.com/spotto/server/internal/bgjobs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/payhere"
	"github.com/spotto/server/internal/store/postgres"
)

// maxNotifyBody bounds PayHere's form callback, far above its real size.
const maxNotifyBody = 64 << 10

func (s *Server) requirePayHere(w http.ResponseWriter) bool {
	if !s.PayHere.Configured() || s.PublicAPIURL == "" {
		writeErr(w, http.StatusServiceUnavailable, "Online payments aren't set up yet. Please contact "+brand.Name+" to change your plan.")
		return false
	}
	return true
}

// splitName gives PayHere the first/last name it requires.
func splitName(name string) (string, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return brand.Name, "Customer"
	}
	first, last, ok := strings.Cut(name, " ")
	if !ok || strings.TrimSpace(last) == "" {
		return first, "-"
	}
	return first, strings.TrimSpace(last)
}

// payHereRecurrence is PayHere's charging frequency for a billing interval.
// PayHere takes "<number> <Week|Month|Year>" with a singular unit, so the
// six-month package recurs natively as "6 Month".
func payHereRecurrence(interval string) string {
	switch interval {
	case domain.IntervalYearly:
		return "1 Year"
	case domain.IntervalSixMonth:
		return "6 Month"
	}
	return "1 Month"
}

// planItemName is the line PayHere shows at checkout and we keep on the
// payment record: "Spotto Growth plan (every 6 months)".
func planItemName(pkgName, interval string) string {
	return fmt.Sprintf("%s %s plan (%s)", brand.Name, pkgName, domain.IntervalLabel(interval))
}

func newOrderID(prefix string) string {
	return prefix + "_" + strings.TrimPrefix(newID(""), "_")
}

// ---- vendor billing ----

// handleVendorBilling: the vendor's tier (set by an admin) with its price,
// their current paid plan and their payment history. packages is the full
// tier list, kept for older portal builds; the portal shows only the
// vendor's own tier.
func (s *Server) handleVendorBilling(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var sub *domain.VendorSubscription
	if cur, err := s.Store.VendorSubscription(ctx, v.ID); err == nil {
		sub = &cur
	} else if !errors.Is(err, postgres.ErrNotFound) {
		storeErr(w, err)
		return
	}
	txs, err := s.Store.TransactionsByVendor(ctx, v.ID, 24)
	if err != nil {
		storeErr(w, err)
		return
	}
	pkgs, err := s.Store.GetVendorPackages(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	tier, _ := pkgs.Tier(v.Tier)
	writeJSON(w, http.StatusOK, map[string]any{
		"currentPackage":  tier.Slug,
		"tier":            tier,
		"subscription":    sub,
		"transactions":    txs,
		"packages":        pkgs.Packages,
		"paymentsEnabled": s.PayHere.Configured() && s.PublicAPIURL != "",
		"canCancelOnline": s.PayHere.CanManageSubscriptions(),
		"sandbox":         s.PayHere.Configured() && s.PayHere.Sandbox(),
	})
}

// handleVendorCheckout starts a PayHere recurring checkout for the
// vendor's own tier, on the interval they pick. A vendor can't buy another
// tier: an admin sets it. The response is a form the vendor portal
// auto-submits to PayHere.
func (s *Server) handleVendorCheckout(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Package  string `json:"package"`
		Interval string `json:"interval"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Interval == "" {
		req.Interval = domain.IntervalMonthly
	}
	if !domain.ValidInterval(req.Interval) {
		writeErr(w, http.StatusBadRequest, "The billing interval must be monthly, six_month or yearly.")
		return
	}
	ctx := r.Context()
	pkgs, err := s.Store.GetVendorPackages(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	pkg, _ := pkgs.Tier(v.Tier)
	if req.Package != "" && !strings.EqualFold(req.Package, pkg.Slug) {
		writeErr(w, http.StatusConflict, "Your tier is set by the "+brand.Name+" team, so you can only pay for "+pkg.Name+". Contact us to change it.")
		return
	}
	if !s.requirePayHere(w) {
		return
	}
	if cur, err := s.Store.VendorSubscription(ctx, v.ID); err == nil &&
		cur.Status == domain.SubActive && !cur.CancelAtPeriodEnd &&
		cur.PackageSlug == pkg.Slug && cur.Interval == req.Interval && cur.Provider == "payhere" {
		writeErr(w, http.StatusConflict, "You're already on this plan.")
		return
	}
	if !pkg.Offers(req.Interval) {
		writeErr(w, http.StatusBadRequest, "This plan can't be paid for that interval. Please pick another one.")
		return
	}
	price := pkg.Price(req.Interval)
	owner, err := s.Store.UserByID(ctx, c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	order := domain.PaymentOrder{
		OrderID: newOrderID("sub"), Kind: domain.OrderVendorSubscription,
		VendorID: &v.ID, UserID: &owner.ID, PackageSlug: pkg.Slug, Interval: req.Interval,
		AmountCents: int64(price) * 100, Currency: domain.PackageCurrency,
	}
	if err := s.Store.CreatePaymentOrder(ctx, order); err != nil {
		storeErr(w, fmt.Errorf("billing checkout vendor=%s: create order %s: %w", v.ID, order.OrderID, err))
		return
	}
	first, last := splitName(owner.Name)
	phone := owner.Phone
	if phone == "" {
		phone = "0000000000" // PayHere requires a phone; it isn't used for card payments
	}
	returnURL := s.VendorAppURL + "/subscription?checkout=" + order.OrderID
	fields := map[string]string{
		"merchant_id": s.PayHere.MerchantID(),
		"return_url":  returnURL,
		"cancel_url":  returnURL + "&cancelled=1",
		"notify_url":  s.PublicAPIURL + "/billing/payhere/notify",
		"order_id":    order.OrderID,
		"items":       planItemName(pkg.Name, req.Interval),
		"currency":    order.Currency,
		"amount":      payhere.FormatAmount(order.AmountCents),
		"recurrence":  payHereRecurrence(req.Interval),
		"duration":    "Forever",
		"first_name":  first,
		"last_name":   last,
		"email":       owner.Email,
		"phone":       phone,
		"address":     v.Town,
		"city":        v.Town,
		"country":     "Sri Lanka",
		"custom_1":    v.ID,
		"hash":        s.PayHere.CheckoutHash(order.OrderID, order.AmountCents, order.Currency),
	}
	if fields["address"] == "" {
		fields["address"], fields["city"] = "Sri Lanka", "Colombo"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"action":  s.PayHere.CheckoutURL(),
		"fields":  fields,
		"orderId": order.OrderID,
	})
}

// handleVendorCancel stops renewal: the paid plan runs to the end of the
// period already paid for, then ends. The vendor's tier doesn't change.
func (s *Server) handleVendorCancel(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cur, err := s.Store.VendorSubscription(ctx, v.ID)
	if errors.Is(err, postgres.ErrNotFound) || (err == nil && (cur.Status == domain.SubExpired || cur.CancelAtPeriodEnd)) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "free_or_already_cancelled"})
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	// Stop the charge at PayHere first: if that fails, nothing changes here
	// and the vendor can retry, rather than us showing "cancelled" while
	// PayHere keeps billing them.
	if cur.Provider == "payhere" && cur.PayHereSubscriptionID != nil {
		if !s.PayHere.CanManageSubscriptions() {
			writeErr(w, http.StatusServiceUnavailable,
				"Online cancellation isn't set up yet. Please contact "+brand.Name+" and we'll cancel your plan for you.")
			return
		}
		if err := s.PayHere.CancelSubscription(ctx, *cur.PayHereSubscriptionID); err != nil {
			writeUpstreamErr(w, http.StatusBadGateway, fmt.Errorf("cancel PayHere subscription vendor=%s: %w", v.ID, err), "billing cancel", "We couldn't reach PayHere to cancel. Please try again in a few minutes.")
			return
		}
	}
	if _, err := s.Store.ScheduleVendorDowngrade(ctx, v.ID); err != nil {
		storeErr(w, fmt.Errorf("billing cancel vendor=%s: schedule downgrade: %w", v.ID, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled", "activeUntil": cur.CurrentPeriodEnd})
}

// ---- PayHere callback ----

// handlePayHereNotify is PayHere's server-to-server callback for every
// payment, renewal, failure and card preapproval. Unauthenticated by design;
// trust comes from the md5sig signed with our merchant secret.
func (s *Server) handlePayHereNotify(w http.ResponseWriter, r *http.Request) {
	if !s.PayHere.Configured() {
		log.Printf("billing: PayHere notification refused: PayHere isn't configured on this server")
		writeErr(w, http.StatusServiceUnavailable, "Payments aren't set up on this server.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxNotifyBody)
	if err := r.ParseForm(); err != nil {
		s.recordWebhookRejection(r, webhookBilling, "payhere", rejectBadRequest, "", err)
		writeErr(w, http.StatusBadRequest, "The notification body couldn't be read.")
		return
	}
	n, err := payhere.ParseNotification(r.PostForm)
	if err != nil {
		s.recordWebhookRejection(r, webhookBilling, "payhere", rejectBadRequest, notifyOrderRef(r), err)
		// The parse error can echo the sender's input, so it goes to the
		// webhook log, not the response.
		writeErr(w, http.StatusBadRequest, "The notification is missing fields or has invalid ones.")
		return
	}
	if err := s.PayHere.VerifyNotify(n); err != nil {
		s.recordWebhookRejection(r, webhookBilling, "payhere", rejectBadSignature, n.OrderID, err)
		writeErr(w, http.StatusForbidden, "The notification couldn't be verified.")
		return
	}
	noteWebhookVerified(r, n.OrderID, n.SubscriptionID, n.PaymentID)
	ctx := r.Context()
	order, err := s.Store.PaymentOrder(ctx, n.OrderID)
	if errors.Is(err, postgres.ErrNotFound) {
		// Signed by PayHere but not an order we made: nothing to apply, and
		// a retry won't change that, so acknowledge it.
		s.recordWebhookRejection(r, webhookBilling, "payhere", rejectUnknownOrder, n.OrderID,
			fmt.Errorf("signed notification for unknown order (payment %s)", n.PaymentID))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
		return
	}
	if err != nil {
		storeErr(w, err) // 5xx: PayHere retries
		return
	}
	amount, amountErr := payhere.ParseAmount(n.Amount)
	if n.Currency != order.Currency ||
		(order.Kind == domain.OrderVendorSubscription && (amountErr != nil || amount != order.AmountCents)) {
		s.recordWebhookRejection(r, webhookBilling, "payhere", rejectAmountMismatch, order.OrderID,
			fmt.Errorf("notified %s %s, order is %d %s", n.Amount, n.Currency, order.AmountCents, order.Currency))
		writeJSON(w, http.StatusOK, map[string]string{"status": "mismatch"})
		return
	}
	ev := postgres.BillingPaymentEvent{
		Order: order, ProviderPaymentID: n.PaymentID, SubscriptionID: n.SubscriptionID,
		StatusCode: n.StatusCode, ItemRecStatus: n.ItemRecStatus, AmountCents: amount, Currency: n.Currency,
		Raw: n.Raw, Method: n.Method, CardNo: n.CardNo, CardExpiry: n.CardExpiry, HolderName: n.CardHolderName,
	}
	switch order.Kind {
	case domain.OrderVendorSubscription:
		s.applyVendorPayment(ctx, w, ev)
	case domain.OrderCardPreapproval:
		s.applyCardPreapproval(ctx, w, ev, n.CustomerToken)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": "ignored"})
	}
}

func (s *Server) applyVendorPayment(ctx context.Context, w http.ResponseWriter, ev postgres.BillingPaymentEvent) {
	ev.Description = planItemName(ev.Order.PackageSlug, ev.Order.Interval)
	out, err := s.Store.ApplySubscriptionPayment(ctx, ev, time.Now())
	if err != nil {
		storeErr(w, fmt.Errorf("billing: apply payment order=%s: %w", ev.Order.OrderID, err))
		return
	}
	vendorID := *ev.Order.VendorID
	// Normally the cancel was queued in the same transaction as the new
	// plan (Store.Jobs); this only covers a store without a job inserter.
	if out.CancelSubscriptionID != "" && !out.CancelQueued {
		s.enqueue(ctx, bgjobs.PayHereCancelSubscription{SubscriptionID: out.CancelSubscriptionID, VendorID: vendorID}, nil)
	}
	if !out.Duplicate && !out.Stale && (out.Activated || out.Status == domain.SubExpired) {
		// The vendor's tier changed, and with it their sponsored placement.
		s.resyncVendorPlaceByID(ctx, vendorID)
	}
	if !out.Duplicate && !out.Stale {
		switch {
		case out.Activated:
			invoice := s.documentEmailLink("Download your invoice (PDF)", func() (postgres.Document, error) { return s.issueSubscriptionInvoice(ctx, ev) })
			s.emailVendorOwner(ctx, vendorID, outEmail{Key: emailBillingPlanActive,
				Subject: "Your " + brand.Name + " plan is active", HTML: billingActiveEmail(ev, invoice),
				IdempotencyKey: billingEmailKey(emailBillingPlanActive, ev)})
		case ev.StatusCode == payhere.StatusFailed && out.Status == domain.SubPastDue:
			s.emailVendorOwner(ctx, vendorID, outEmail{Key: emailBillingFailed,
				Subject: "Your " + brand.Name + " payment didn't go through", HTML: billingFailedEmail(s.VendorAppURL + "/subscription"),
				IdempotencyKey: billingEmailKey(emailBillingFailed, ev)})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "duplicate": out.Duplicate})
}

func (s *Server) applyCardPreapproval(ctx context.Context, w http.ResponseWriter, ev postgres.BillingPaymentEvent, customerToken string) {
	ev.Description = "Card saved for in-app payments"
	pm := domain.PaymentMethod{ID: newID("pm")}
	if ev.Order.UserID != nil {
		pm.UserID = *ev.Order.UserID
	}
	if ev.StatusCode == payhere.StatusSuccess && customerToken != "" && pm.UserID != "" {
		enc, err := auth.EncryptSecret(s.TOTPKey, customerToken)
		if err != nil {
			storeErr(w, fmt.Errorf("billing: encrypt card token order=%s: %w", ev.Order.OrderID, err))
			return
		}
		pm.TokenEnc = enc
		pm.Method = ev.Method
		pm.Brand = cardBrand(ev.Method)
		pm.Last4 = lastDigits(ev.CardNo, 4)
		pm.ExpMonth, pm.ExpYear = parseCardExpiry(ev.CardExpiry)
		pm.HolderName = ev.HolderName
	}
	fresh, err := s.Store.ApplyCardPreapproval(ctx, ev, pm)
	if err != nil {
		storeErr(w, fmt.Errorf("billing: apply preapproval order=%s: %w", ev.Order.OrderID, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "duplicate": !fresh})
}

func cardBrand(method string) string {
	switch strings.ToUpper(method) {
	case "VISA":
		return "Visa"
	case "MASTER", "MASTERCARD":
		return "Mastercard"
	case "AMEX":
		return "American Express"
	case "":
		return "Card"
	default:
		return method
	}
}

func lastDigits(masked string, n int) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, masked)
	if len(digits) <= n {
		return digits
	}
	return digits[len(digits)-n:]
}

// parseCardExpiry reads PayHere's "MM/YY".
func parseCardExpiry(s string) (int, int) {
	m, y, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok {
		return 0, 0
	}
	month, err1 := strconv.Atoi(m)
	year, err2 := strconv.Atoi(y)
	if err1 != nil || err2 != nil || month < 1 || month > 12 {
		return 0, 0
	}
	if year < 100 {
		year += 2000
	}
	return month, year
}

// billingEmailKey makes a repeated gateway notification for the same
// payment queue its email once. Billing email isn't gated by the owner's
// payout notification setting: it's about their plan, not their payouts.
func billingEmailKey(key string, ev postgres.BillingPaymentEvent) string {
	ref := ev.ProviderPaymentID
	if ref == "" {
		ref = ev.Order.OrderID
	}
	return key + ":" + ref
}

// ---- saved cards (travellers) ----

func (s *Server) handleListPaymentMethods(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	methods, err := s.Store.PaymentMethodsByUser(r.Context(), c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, methods)
}

// handlePreapproveCard returns the parameters for PayHere's mobile SDK in
// preapproval mode: the traveller types their card into PayHere's own
// screen, and PayHere's notify callback gives us a token to charge later.
// Card numbers never pass through Spotto. The SDK takes no hash (the app is
// whitelisted by package name instead) and no amount (pre-approve only).
func (s *Server) handlePreapproveCard(w http.ResponseWriter, r *http.Request) {
	if !s.requirePayHere(w) {
		return
	}
	c := auth.FromContext(r.Context())
	ctx := r.Context()
	u, err := s.Store.UserByID(ctx, c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	order := domain.PaymentOrder{
		OrderID: newOrderID("card"), Kind: domain.OrderCardPreapproval, UserID: &u.ID,
		AmountCents: 0, Currency: domain.PackageCurrency,
	}
	if err := s.Store.CreatePaymentOrder(ctx, order); err != nil {
		storeErr(w, err)
		return
	}
	first, last := splitName(u.Name)
	phone := u.Phone
	if phone == "" {
		phone = "0000000000"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sandbox":     s.PayHere.Sandbox(),
		"preapprove":  true,
		"merchant_id": s.PayHere.MerchantID(),
		"notify_url":  s.PublicAPIURL + "/billing/payhere/notify",
		"order_id":    order.OrderID,
		"items":       "Save card for " + brand.Name + " bookings",
		"currency":    order.Currency,
		"first_name":  first,
		"last_name":   last,
		"email":       u.Email,
		"phone":       phone,
		"address":     "Sri Lanka",
		"city":        "Colombo",
		"country":     "Sri Lanka",
	})
}

func (s *Server) handleDeletePaymentMethod(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.DeletePaymentMethod(r.Context(), c.Subject, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleSetDefaultPaymentMethod(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.SetDefaultPaymentMethod(r.Context(), c.Subject, chi.URLParam(r, "id")); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "default_updated"})
}

// ---- admin ----

// handleAdminGrantPlan comps a vendor its tier for some days, with no
// payment (e.g. a launch partner). Comps don't renew and don't count as
// revenue. A comp never changes the tier: package, if sent, must be the
// vendor's tier (change the tier first with PUT /admin/vendors/{id}/tier).
func (s *Server) handleAdminGrantPlan(w http.ResponseWriter, r *http.Request) {
	vendorID := chi.URLParam(r, "id")
	var req struct {
		Package string `json:"package"`
		Days    int    `json:"days"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	pkgs, err := s.Store.GetVendorPackages(ctx)
	if err != nil {
		storeErr(w, err)
		return
	}
	cur, err := s.Store.VendorTier(ctx, vendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	tier, _ := pkgs.Tier(cur)
	if req.Package != "" && !strings.EqualFold(req.Package, tier.Slug) {
		writeErr(w, http.StatusBadRequest, "A comp covers the vendor's own tier ("+tier.Name+"). Change the tier first.")
		return
	}
	if req.Days < 1 || req.Days > 366 {
		writeErr(w, http.StatusBadRequest, "The comp must last between 1 and 366 days.")
		return
	}
	if cur, err := s.Store.VendorSubscription(ctx, vendorID); err == nil &&
		cur.Provider == "payhere" && (cur.Status == domain.SubActive || cur.Status == domain.SubPastDue) && !cur.CancelAtPeriodEnd {
		writeErr(w, http.StatusConflict, "This vendor pays through PayHere. Ask them to cancel first, or the comp would overlap a paid plan.")
		return
	}
	until := time.Now().AddDate(0, 0, req.Days)
	slug, err := s.Store.GrantManualPlan(ctx, vendorID, until)
	if err != nil {
		storeErr(w, err)
		return
	}
	s.resyncVendorPlaceByID(ctx, vendorID)
	s.logAdminAction(ctx, "subscription.grant", "vendor", vendorID, map[string]any{"package": slug, "days": req.Days})
	writeJSON(w, http.StatusOK, map[string]any{"status": "granted", "until": until})
}

// ---- emails ----

// invoice links the PDF invoice (documents.go), empty for none.
func billingActiveEmail(ev postgres.BillingPaymentEvent, invoice mail.Button) string {
	e := billingActiveMail(liveEmailCopy, ev)
	e.Document = invoice
	return renderEmail(e)
}

func billingActiveMail(src copySource, ev postgres.BillingPaymentEvent) mail.Email {
	return mailEmail(copyOf(src, emailBillingPlanActive, copyVars{
		"plan": ev.Order.PackageSlug, "renews": domain.IntervalLabel(ev.Order.Interval),
		"amount": payhere.FormatAmount(ev.AmountCents), "period": domain.IntervalNoun(ev.Order.Interval),
	}))
}

func billingFailedEmail(billingURL string) string {
	return renderEmail(billingFailedMail(liveEmailCopy, billingURL))
}

func billingFailedMail(src copySource, billingURL string) mail.Email {
	return mailEmail(copyOf(src, emailBillingFailed, copyVars{"billing_url": billingURL}))
}

// billingPlanEndedEmail tells the owner their paid plan ended.
func billingPlanEndedEmail(plansURL string) string {
	return renderEmail(billingPlanEndedMail(liveEmailCopy, plansURL))
}

func billingPlanEndedMail(src copySource, plansURL string) mail.Email {
	return mailEmail(copyOf(src, emailBillingPlanEnded, copyVars{"plans_url": plansURL}))
}
