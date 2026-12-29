package httpapi

// Payment reconciliation (BG8): a daily pass, scheduled task
// payment_reconcile, that looks for money left half-way and checks it
// against the gateway's own records:
//
//   - booking checkouts, one-off purchases and vendor plan checkouts still
//     pending well after they started;
//   - renewing PayHere plans whose period ended with no renewal recorded.
//
// It never charges, captures or refunds anyone. It reads the gateway
// (payments.StatusLooker), corrects only local state the gateway confirms,
// and flags everything else for the finance team with the action to take
// (payment_recon_flags, shown on admin Finance > Payment issues):
//
//   - nothing paid at the gateway: the checkout is closed locally;
//   - paid at the gateway, not recorded, where recording it has no side
//     effect on money (a purchase, a plan checkout or renewal that fits
//     the vendor's plan on file): recorded, exactly as the gateway's late
//     notification would have, and listed as fixed;
//   - paid at the gateway for a booking: flagged. Applying it can refund
//     the traveller (the booking may be gone), so an admin decides
//     (Apply payment) instead of the job;
//   - anything else (approved but never captured, amount mismatch,
//     refunded or charged back at the gateway, still pending there, a
//     renewal PayHere never took, a gateway that can't be checked):
//     flagged.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/store/postgres"
)

// paymentReconTask is the scheduled task's name (JOB_INTERVAL_PAYMENT_RECONCILE
// changes how often it runs, or "off" stops it).
const paymentReconTask = "payment_reconcile"

const paymentReconInterval = 24 * time.Hour

// Problem codes on payment_recon_flags. Stable: the admin page maps them.
const (
	reconPaidNotRecorded    = "paid_not_recorded"
	reconPaidMoreThanOnce   = "paid_more_than_once"
	reconAmountMismatch     = "amount_mismatch"
	reconApprovedNotCapture = "approved_not_captured"
	reconGatewayPending     = "gateway_pending"
	reconRefundedAtGateway  = "refunded_at_gateway"
	reconChargebackAtGW     = "chargeback_at_gateway"
	reconUnknownStatus      = "unknown_gateway_status"
	reconRenewalMissing     = "renewal_missing"
	reconLookupUnavailable  = "lookup_unavailable"
	// Fix records (resolved by "system"), never open.
	reconFixedPaid = "fixed_recorded_payment"
)

// reconConfig holds the reconciliation's limits. Every one can be set in
// the worker's environment (Portainer) without a code change.
type reconConfig struct {
	// StuckAfter is how old a pending checkout must be before it counts
	// as stuck (PAYMENT_RECON_STUCK_AFTER). Longer than any booking hold
	// and than PayPal's window for approving an order (about 3 hours), so
	// a traveller still on the gateway's page is never touched.
	StuckAfter time.Duration
	// RenewalLateAfter is how long past its period end a renewing plan may
	// go without a renewal before it is checked (PAYMENT_RECON_RENEWAL_LATE_AFTER).
	RenewalLateAfter time.Duration
	// LookBack is the oldest checkout or period end looked at
	// (PAYMENT_RECON_LOOKBACK).
	LookBack time.Duration
	// Batch caps how many of each kind one pass checks (PAYMENT_RECON_BATCH).
	Batch int
	// Retention is how long resolved flags are kept (PAYMENT_RECON_RETENTION).
	Retention time.Duration
	// LookupTimeout bounds one gateway call (PAYMENT_RECON_LOOKUP_TIMEOUT).
	LookupTimeout time.Duration
}

func defaultReconConfig() reconConfig {
	return reconConfig{
		StuckAfter:       6 * time.Hour,
		RenewalLateAfter: 24 * time.Hour,
		LookBack:         30 * 24 * time.Hour,
		Batch:            200,
		Retention:        180 * 24 * time.Hour,
		LookupTimeout:    20 * time.Second,
	}
}

// reconConfigFromEnv reads the limits, keeping the default for any value
// that is unset or doesn't parse.
func reconConfigFromEnv(getenv func(string) string) reconConfig {
	c := defaultReconConfig()
	dur := func(key string, dst *time.Duration, min time.Duration) {
		raw := strings.TrimSpace(getenv(key))
		if raw == "" {
			return
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d < min {
			log.Printf("payment recon: ignoring %s=%q (want a Go duration of at least %s)", key, raw, min)
			return
		}
		*dst = d
	}
	dur("PAYMENT_RECON_STUCK_AFTER", &c.StuckAfter, 30*time.Minute)
	dur("PAYMENT_RECON_RENEWAL_LATE_AFTER", &c.RenewalLateAfter, time.Hour)
	dur("PAYMENT_RECON_LOOKBACK", &c.LookBack, 24*time.Hour)
	dur("PAYMENT_RECON_RETENTION", &c.Retention, 24*time.Hour)
	dur("PAYMENT_RECON_LOOKUP_TIMEOUT", &c.LookupTimeout, time.Second)
	if raw := strings.TrimSpace(getenv("PAYMENT_RECON_BATCH")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 5000 {
			c.Batch = n
		} else {
			log.Printf("payment recon: ignoring PAYMENT_RECON_BATCH=%q (want 1-5000)", raw)
		}
	}
	if c.LookBack <= c.StuckAfter {
		c.LookBack = c.StuckAfter + 24*time.Hour
	}
	return c
}

// reconVerdict is what to do with one stuck checkout.
type reconVerdict int

const (
	// verdictMarkNotPaid: the gateway confirms nothing was paid, so the
	// checkout is closed locally.
	verdictMarkNotPaid reconVerdict = iota + 1
	// verdictApplyPaid: the gateway confirms the money was taken, and
	// recording it changes nothing but local state.
	verdictApplyPaid
	// verdictFlag: a person must look.
	verdictFlag
)

type reconDecision struct {
	Verdict reconVerdict
	Problem string
	Detail  string
	Paid    payments.LookupPayment
}

// decideCheckout reads a gateway lookup of a checkout the app still shows
// as pending, expecting amountMinor in currency. autoApply says whether a
// confirmed payment may be recorded without a person.
func decideCheckout(res payments.LookupResult, amountMinor int64, currency string, autoApply bool) reconDecision {
	switch res.Status {
	case payments.LookupNotPaid:
		return reconDecision{Verdict: verdictMarkNotPaid}
	case payments.LookupPaid:
		var paid []payments.LookupPayment
		for _, p := range res.Payments {
			if p.Status == payments.LookupPaid {
				paid = append(paid, p)
			}
		}
		p := paid[0]
		if len(paid) > 1 {
			return reconDecision{Verdict: verdictFlag, Problem: reconPaidMoreThanOnce, Paid: p,
				Detail: fmt.Sprintf("The gateway took %d payments for this one checkout.", len(paid))}
		}
		if p.AmountMinor != amountMinor || !strings.EqualFold(p.Currency, currency) {
			return reconDecision{Verdict: verdictFlag, Problem: reconAmountMismatch, Paid: p,
				Detail: fmt.Sprintf("The gateway took %s %s; the app expected %s %s.",
					payments.FormatAmount(p.AmountMinor), p.Currency, payments.FormatAmount(amountMinor), currency)}
		}
		if autoApply {
			return reconDecision{Verdict: verdictApplyPaid, Paid: p}
		}
		return reconDecision{Verdict: verdictFlag, Problem: reconPaidNotRecorded, Paid: p,
			Detail: "The gateway took the payment, but its notification never reached the app."}
	case payments.LookupApproved:
		return reconDecision{Verdict: verdictFlag, Problem: reconApprovedNotCapture,
			Detail: "The payer approved the payment but it was never captured, so no money moved."}
	case payments.LookupPending:
		return reconDecision{Verdict: verdictFlag, Problem: reconGatewayPending,
			Detail: "The gateway still shows this payment as in progress."}
	case payments.LookupRefunded:
		return reconDecision{Verdict: verdictFlag, Problem: reconRefundedAtGateway,
			Detail: "The gateway shows this payment refunded, but the app never recorded it as paid."}
	case payments.LookupChargeback:
		return reconDecision{Verdict: verdictFlag, Problem: reconChargebackAtGW,
			Detail: "The gateway shows a chargeback on a payment the app never recorded as paid."}
	}
	return reconDecision{Verdict: verdictFlag, Problem: reconUnknownStatus,
		Detail: fmt.Sprintf("The gateway reported status %q, which the app doesn't recognise.", res.RawStatus)}
}

// reconActionText is the action to take for a flag, as the admin page
// shows it.
func reconActionText(kind, problem string) string {
	switch problem {
	case reconPaidNotRecorded:
		switch kind {
		case postgres.ReconKindBookingPayment:
			return "Press Apply payment to record it, as the gateway's notification would have: the booking is confirmed, or, if it can no longer be honoured, the traveller is refunded automatically."
		case postgres.ReconKindBillingOrder:
			return "The vendor has a newer plan or a saved card was set up: check the order in the PayHere dashboard and either grant the plan in admin or refund the vendor from PayHere."
		}
		return "Check the payment in the gateway dashboard, then deliver what was bought or refund it there."
	case reconPaidMoreThanOnce:
		return "Refund the extra payment from the gateway dashboard, then resolve this."
	case reconAmountMismatch:
		return "Compare the amount in the gateway dashboard with the order; refund it there or agree the difference with the payer."
	case reconApprovedNotCapture:
		return "The app doesn't capture late approvals; the approval lapses at PayPal by itself. Ask the traveller to book again if they still want it."
	case reconGatewayPending:
		return "Wait for the gateway to settle it; if it stays pending, check it in the gateway dashboard."
	case reconRefundedAtGateway, reconChargebackAtGW:
		return "Nothing was delivered for it in the app. Confirm in the gateway dashboard that the money went back, then resolve this."
	case reconRenewalMissing:
		return "Check the subscription in the PayHere dashboard (card expired, cancelled, failed) and contact the vendor. If nothing arrives, the plan moves to Free when the grace period ends."
	case reconLookupUnavailable:
		return "Set the gateway's API credentials (for PayHere: a Business App with the Payment Retrieval API permission, PAYHERE_APP_ID and PAYHERE_APP_SECRET), or check these checkouts in the gateway dashboard by hand."
	}
	return "Look the payment up in the gateway dashboard and settle it there."
}

// paymentReconciler runs one pass. lookup finds the gateway's status API
// (tests replace it); now is the clock.
type paymentReconciler struct {
	s      *Server
	cfg    reconConfig
	lookup func(gateway string) (payments.StatusLooker, error)
	now    func() time.Time

	// Per pass: gateways that couldn't be checked (and how many checkouts
	// that left unchecked), and gateways that answered.
	unavailable map[string]error
	unchecked   map[string]int
	answered    map[string]bool
	stats       reconStats
}

type reconStats struct {
	Checked, MarkedNotPaid, Applied, Flagged, NewFlags, Unchecked, Errors int
}

// errNoLooker means the gateway has no status API the app can call.
var errNoLooker = fmt.Errorf("%w: no status API for this gateway", payments.ErrLookupUnavailable)

// reconLooker is the status API for a gateway's checkouts: PayHere through
// the merchant API client (it needs the Business App credentials), the
// others through their own gateway when it can look orders up.
func (s *Server) reconLooker(gateway string) (payments.StatusLooker, error) {
	if gateway == "payhere" {
		if s.PayHere == nil || !s.PayHere.CanLookup() {
			return nil, fmt.Errorf("%w: PAYHERE_APP_ID/PAYHERE_APP_SECRET not set", payments.ErrLookupUnavailable)
		}
		return s.PayHere, nil
	}
	gw, ok := s.Payments.Get(gateway)
	if !ok {
		return nil, fmt.Errorf("%w: gateway %q isn't configured", payments.ErrLookupUnavailable, gateway)
	}
	if l, ok := gw.(payments.StatusLooker); ok {
		return l, nil
	}
	return nil, errNoLooker
}

func (s *Server) newPaymentReconciler() *paymentReconciler {
	return &paymentReconciler{s: s, cfg: reconConfigFromEnv(os.Getenv), lookup: s.reconLooker, now: time.Now}
}

// runPaymentReconcile is the scheduled task.
func (s *Server) runPaymentReconcile(ctx context.Context) error {
	st, err := s.newPaymentReconciler().Run(ctx)
	s.alertPaymentIssues(ctx, st.NewFlags, time.Now()) // email_lifecycle_send.go
	return err
}

// Run makes one pass. Only database errors fail it; a gateway that can't
// be reached is counted and flagged, and the next pass tries again.
func (r *paymentReconciler) Run(ctx context.Context) (reconStats, error) {
	r.unavailable, r.unchecked, r.answered = map[string]error{}, map[string]int{}, map[string]bool{}
	r.stats = reconStats{}
	now := r.now()
	olderThan, notBefore := now.Add(-r.cfg.StuckAfter), now.Add(-r.cfg.LookBack)
	st := r.s.Store

	var errs []error
	if list, err := st.ReconBookingPayments(ctx, olderThan, notBefore, r.cfg.Batch); err != nil {
		errs = append(errs, fmt.Errorf("booking payments: %w", err))
	} else {
		for _, p := range list {
			if err := r.bookingPayment(ctx, p); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if list, err := st.ReconPurchases(ctx, olderThan, notBefore, r.cfg.Batch); err != nil {
		errs = append(errs, fmt.Errorf("purchases: %w", err))
	} else {
		for _, p := range list {
			if err := r.purchase(ctx, p); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if list, err := st.ReconBillingOrders(ctx, olderThan, notBefore, r.cfg.Batch); err != nil {
		errs = append(errs, fmt.Errorf("billing orders: %w", err))
	} else {
		for _, o := range list {
			if err := r.billingOrder(ctx, o); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if list, err := st.ReconLateRenewals(ctx, now.Add(-r.cfg.RenewalLateAfter), notBefore, r.cfg.Batch); err != nil {
		errs = append(errs, fmt.Errorf("renewals: %w", err))
	} else {
		for _, lr := range list {
			if err := r.renewal(ctx, lr); err != nil {
				errs = append(errs, err)
			}
		}
	}

	// One flag per gateway that couldn't be checked; closed once it answers.
	for gw, n := range r.unchecked {
		if r.answered[gw] {
			continue
		}
		cause := ""
		if err := r.unavailable[gw]; err != nil {
			cause = err.Error()
		}
		if _, err := st.UpsertReconFlag(ctx, postgres.ReconFlag{SubjectKind: postgres.ReconKindGateway, SubjectID: gw,
			Problem: reconLookupUnavailable, Gateway: gw, SubjectLabel: r.s.gatewayLabel(gw),
			Detail: fmt.Sprintf("%d stuck checkout(s) couldn't be checked at %s: %s", n, r.s.gatewayLabel(gw), cause),
			Action: reconActionText(postgres.ReconKindGateway, reconLookupUnavailable)}); err != nil {
			errs = append(errs, err)
		}
	}
	for gw := range r.answered {
		if _, err := st.ResolveOpenReconFlags(ctx, postgres.ReconKindGateway, gw, reconLookupUnavailable,
			"Gateway lookups work again"); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := st.ClearSettledReconFlags(ctx); err != nil {
		errs = append(errs, fmt.Errorf("clear settled flags: %w", err))
	}
	if _, err := st.PruneReconFlags(ctx, now.Add(-r.cfg.Retention)); err != nil {
		errs = append(errs, fmt.Errorf("prune flags: %w", err))
	}
	s := r.stats
	log.Printf("payment recon: %d checked, %d closed as unpaid, %d recorded as paid, %d flagged (%d new), %d unchecked, %d lookup errors",
		s.Checked, s.MarkedNotPaid, s.Applied, s.Flagged, s.NewFlags, s.Unchecked, s.Errors)
	return s, errors.Join(errs...)
}

// lookupOrder asks the gateway about one checkout. ok is false when it
// couldn't be checked; the pass goes on.
func (r *paymentReconciler) lookupOrder(ctx context.Context, gateway, ref string) (payments.LookupResult, bool) {
	if gateway == "fake" {
		return payments.LookupResult{}, false // test gateway outside production: nothing to check
	}
	if _, down := r.unavailable[gateway]; down {
		r.unchecked[gateway]++
		r.stats.Unchecked++
		return payments.LookupResult{}, false
	}
	looker, err := r.lookup(gateway)
	if err == nil && ref == "" {
		err = errors.New("no gateway reference stored for this checkout")
	}
	var res payments.LookupResult
	if err == nil {
		lctx, cancel := context.WithTimeout(ctx, r.cfg.LookupTimeout)
		res, err = looker.LookupOrder(lctx, ref)
		cancel()
	}
	switch {
	case err == nil:
		r.answered[gateway] = true
		r.stats.Checked++
		return res, true
	case errors.Is(err, payments.ErrLookupUnavailable):
		r.unavailable[gateway] = err
		r.unchecked[gateway]++
		r.stats.Unchecked++
	default:
		r.stats.Errors++
		log.Printf("payment recon: look up %s checkout ref=%s failed, left for the next pass: %v", gateway, orDash(ref), err)
	}
	return payments.LookupResult{}, false
}

func (r *paymentReconciler) flag(ctx context.Context, f postgres.ReconFlag) error {
	if f.Action == "" {
		f.Action = reconActionText(f.SubjectKind, f.Problem)
	}
	created, err := r.s.Store.UpsertReconFlag(ctx, f)
	if err != nil {
		return fmt.Errorf("flag %s %s: %w", f.SubjectKind, f.SubjectID, err)
	}
	r.stats.Flagged++
	if created {
		r.stats.NewFlags++
	}
	return nil
}

func (r *paymentReconciler) recordFix(ctx context.Context, f postgres.ReconFlag, resolution string) {
	f.Problem = reconFixedPaid
	r.stats.Applied++
	if err := r.s.Store.RecordReconFix(ctx, f, resolution); err != nil {
		log.Printf("payment recon: payment was recorded but saving the fix note failed (%s=%s): %v", f.SubjectKind, f.SubjectID, err)
	}
}

// paypalOrderFromURL reads PayPal's order id from its approval link
// (…/checkoutnow?token=ORDER), for checkouts that didn't store it.
func paypalOrderFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("token")
}

// bookingPayment checks one booking checkout. A confirmed payment is only
// flagged: applying it may refund the traveller, which is an admin's call.
func (r *paymentReconciler) bookingPayment(ctx context.Context, p postgres.ReconBookingPayment) error {
	ref := p.GatewayOrderID
	if p.Gateway != "payhere" {
		ref = p.GatewayCheckoutRef
	}
	res, ok := r.lookupOrder(ctx, p.Gateway, ref)
	if !ok {
		return nil
	}
	d := decideCheckout(res, p.AmountMinor, p.Currency, false)
	if d.Verdict == verdictMarkNotPaid {
		_, err := r.s.Store.ApplyPaymentEvent(ctx, postgres.PaymentEvent{
			Gateway: p.Gateway, EventKey: "recon:" + p.Gateway + ":" + p.GatewayOrderID + ":not_paid", OrderID: p.GatewayOrderID,
			Status: string(payments.EventCancelled), Payload: map[string]string{"source": "reconciliation", "gateway_status": res.RawStatus},
		})
		if err != nil {
			return fmt.Errorf("close booking payment %s: %w", p.ID, err)
		}
		r.stats.MarkedNotPaid++
		return nil
	}
	since := p.CreatedAt
	return r.flag(ctx, postgres.ReconFlag{SubjectKind: postgres.ReconKindBookingPayment, SubjectID: p.ID, Problem: d.Problem,
		Gateway: p.Gateway, VendorID: p.VendorID, SubjectLabel: "Booking " + p.BookingCode, LocalStatus: p.Status,
		GatewayStatus: res.RawStatus, GatewayPaymentID: d.Paid.GatewayPaymentID, AmountMinor: p.AmountMinor, Currency: p.Currency,
		Detail: d.Detail, StuckSince: &since})
}

// purchase checks one ad campaign or paid-content checkout. Recording a
// confirmed payment only delivers what was bought, so the job does it.
func (r *paymentReconciler) purchase(ctx context.Context, p postgres.Purchase) error {
	ref := p.ID
	if p.Gateway == "paypal" {
		ref = paypalOrderFromURL(p.CheckoutURL)
	}
	res, ok := r.lookupOrder(ctx, p.Gateway, ref)
	if !ok {
		return nil
	}
	d := decideCheckout(res, p.AmountMinor, p.Currency, true)
	since := p.CreatedAt
	f := postgres.ReconFlag{SubjectKind: postgres.ReconKindPurchase, SubjectID: p.ID, Problem: d.Problem, Gateway: p.Gateway,
		SubjectLabel: p.Description, LocalStatus: p.Status, GatewayStatus: res.RawStatus, GatewayPaymentID: d.Paid.GatewayPaymentID,
		AmountMinor: p.AmountMinor, Currency: p.Currency, Detail: d.Detail, StuckSince: &since}
	if p.Purpose == postgres.PurchaseAdCampaign {
		f.VendorID = r.s.Store.AdCampaignVendorID(ctx, p.SubjectID)
	}
	switch d.Verdict {
	case verdictMarkNotPaid:
		if _, err := r.s.Store.ApplyPurchaseEvent(ctx, postgres.PurchaseEvent{Gateway: p.Gateway, OrderID: p.ID,
			Status: string(payments.EventCancelled)}); err != nil && !errors.Is(err, postgres.ErrNotFound) {
			return fmt.Errorf("close purchase %s: %w", p.ID, err)
		}
		r.stats.MarkedNotPaid++
		return nil
	case verdictApplyPaid:
		out, err := r.s.applyPurchaseEvent(ctx, postgres.PurchaseEvent{Gateway: p.Gateway, OrderID: p.ID,
			GatewayPaymentID: d.Paid.GatewayPaymentID, Status: string(payments.EventSucceeded),
			AmountMinor: d.Paid.AmountMinor, Currency: d.Paid.Currency})
		if errors.Is(err, postgres.ErrPaymentMismatch) {
			f.Problem, f.Detail = reconAmountMismatch, out.Problem
			return r.flag(ctx, f)
		}
		if err != nil {
			return fmt.Errorf("record purchase %s: %w", p.ID, err)
		}
		if out.NewlyPaid {
			f.LocalStatus = out.Purchase.Status
			r.recordFix(ctx, f, "Recorded as paid: the gateway confirmed payment "+d.Paid.GatewayPaymentID)
		}
		return nil
	}
	return r.flag(ctx, f)
}

// billingOrder checks one vendor plan checkout or card preapproval at
// PayHere. A confirmed first payment is recorded only when the vendor has
// no other plan with a PayHere subscription on file and nothing newer
// paid, so recording it can't touch another live plan.
func (r *paymentReconciler) billingOrder(ctx context.Context, o domain.PaymentOrder) error {
	res, ok := r.lookupOrder(ctx, "payhere", o.OrderID)
	if !ok {
		return nil
	}
	vendorID := ""
	if o.VendorID != nil {
		vendorID = *o.VendorID
	}
	autoApply := false
	if o.Kind == domain.OrderVendorSubscription && vendorID != "" {
		safe, err := r.planOrderSafeToApply(ctx, vendorID, o.OrderID)
		if err != nil {
			return err
		}
		autoApply = safe
	}
	d := decideCheckout(res, o.AmountCents, o.Currency, autoApply)
	since := o.CreatedAt
	label := "Saved card set-up"
	if o.Kind == domain.OrderVendorSubscription {
		label = planItemName(o.PackageSlug, o.Interval)
	}
	f := postgres.ReconFlag{SubjectKind: postgres.ReconKindBillingOrder, SubjectID: o.OrderID, Problem: d.Problem, Gateway: "payhere",
		VendorID: vendorID, SubjectLabel: label, LocalStatus: o.Status, GatewayStatus: res.RawStatus,
		GatewayPaymentID: d.Paid.GatewayPaymentID, AmountMinor: o.AmountCents, Currency: o.Currency, Detail: d.Detail, StuckSince: &since}
	switch d.Verdict {
	case verdictMarkNotPaid:
		if _, err := r.s.Store.CancelAbandonedPaymentOrder(ctx, o.OrderID); err != nil {
			return fmt.Errorf("close billing order %s: %w", o.OrderID, err)
		}
		r.stats.MarkedNotPaid++
		return nil
	case verdictApplyPaid:
		out, err := r.s.applyReconciledPlanPayment(ctx, o, d.Paid, "")
		if err != nil {
			return fmt.Errorf("record billing order %s: %w", o.OrderID, err)
		}
		if !out.Duplicate {
			f.LocalStatus = "paid"
			r.recordFix(ctx, f, "Plan activated: PayHere confirmed payment "+d.Paid.GatewayPaymentID)
		}
		return nil
	}
	return r.flag(ctx, f)
}

// planOrderSafeToApply reports whether recording a late first payment for
// this plan checkout can only start the plan it paid for.
func (r *paymentReconciler) planOrderSafeToApply(ctx context.Context, vendorID, orderID string) (bool, error) {
	newer, err := r.s.Store.VendorHasNewerPaidOrder(ctx, vendorID, orderID)
	if err != nil {
		return false, fmt.Errorf("check newer paid orders vendor=%s order=%s: %w", vendorID, orderID, err)
	}
	if newer {
		return false, nil
	}
	cur, err := r.s.Store.VendorSubscription(ctx, vendorID)
	if errors.Is(err, postgres.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("load subscription vendor=%s: %w", vendorID, err)
	}
	live := cur.Status == domain.SubActive || cur.Status == domain.SubPastDue || cur.Status == domain.SubCancelled
	return !(live && cur.PayHereSubscriptionID != nil && *cur.PayHereSubscriptionID != ""), nil
}

// renewal checks a renewing PayHere plan that ended with no renewal on
// record. A renewal PayHere took for the plan's own checkout, at its own
// price, that the app never recorded, is recorded; otherwise it's flagged.
func (r *paymentReconciler) renewal(ctx context.Context, lr postgres.LateRenewal) error {
	since := lr.PeriodEnd
	f := postgres.ReconFlag{SubjectKind: postgres.ReconKindSubscriptionRenewal, SubjectID: lr.VendorID, Problem: reconRenewalMissing,
		Gateway: "payhere", VendorID: lr.VendorID, SubjectLabel: planItemName(lr.PackageSlug, lr.Interval), LocalStatus: lr.Status,
		StuckSince: &since}
	graceEnds := lr.PeriodEnd.Add(domain.BillingGracePeriod).In(colomboTZ()).Format("2 Jan 2006")
	if lr.OrderID == "" {
		f.Detail = "No renewal arrived, and the app has no recorded payment to look the plan up by at PayHere. Grace ends " + graceEnds + "."
		return r.flag(ctx, f)
	}
	order, err := r.s.Store.PaymentOrder(ctx, lr.OrderID)
	if err != nil {
		return fmt.Errorf("renewal order %s: %w", lr.OrderID, err)
	}
	f.AmountMinor, f.Currency = order.AmountCents, order.Currency
	res, ok := r.lookupOrder(ctx, "payhere", lr.OrderID)
	if !ok {
		f.Detail = "No renewal arrived, and PayHere couldn't be checked. Grace ends " + graceEnds + "."
		return r.flag(ctx, f)
	}
	f.GatewayStatus = res.RawStatus
	var missing []payments.LookupPayment
	for _, p := range res.Payments {
		if p.Status != payments.LookupPaid {
			continue
		}
		recorded, err := r.s.Store.BillingPaymentRecorded(ctx, p.GatewayPaymentID)
		if err != nil {
			return fmt.Errorf("renewal vendor=%s order=%s: check payment %s recorded: %w", lr.VendorID, lr.OrderID, p.GatewayPaymentID, err)
		}
		if !recorded {
			missing = append(missing, p)
		}
	}
	switch {
	case len(missing) == 0:
		f.Detail = "PayHere shows no renewal payment that the app hasn't recorded. Grace ends " + graceEnds + "."
		return r.flag(ctx, f)
	case len(missing) > 1:
		f.Problem, f.GatewayPaymentID = reconPaidNotRecorded, missing[0].GatewayPaymentID
		f.Detail = fmt.Sprintf("PayHere took %d payments for this plan that the app never recorded.", len(missing))
		f.Action = "Check the payments in the PayHere dashboard, extend the plan in admin (Grant plan) for what was paid, and resolve this."
		return r.flag(ctx, f)
	}
	p := missing[0]
	f.GatewayPaymentID = p.GatewayPaymentID
	if p.AmountMinor != order.AmountCents || !strings.EqualFold(p.Currency, order.Currency) ||
		order.PackageSlug != lr.PackageSlug || order.Interval != lr.Interval {
		f.Problem = reconAmountMismatch
		f.Detail = fmt.Sprintf("PayHere took %s %s for this plan; its checkout was %s %s (%s).", payments.FormatAmount(p.AmountMinor), p.Currency,
			payments.FormatAmount(order.AmountCents), order.Currency, planItemName(order.PackageSlug, order.Interval))
		return r.flag(ctx, f)
	}
	out, err := r.s.applyReconciledPlanPayment(ctx, order, p, lr.SubscriptionID)
	if err != nil {
		return fmt.Errorf("record renewal vendor=%s: %w", lr.VendorID, err)
	}
	if !out.Duplicate {
		f.LocalStatus = out.Status
		r.recordFix(ctx, f, "Renewal recorded: PayHere confirmed payment "+p.GatewayPaymentID)
	}
	return nil
}

func colomboTZ() *time.Location {
	if loc, err := time.LoadLocation("Asia/Colombo"); err == nil {
		return loc
	}
	return time.FixedZone("Asia/Colombo", 5*3600+1800)
}

// applyReconciledPlanPayment records a PayHere plan payment the
// reconciliation found, through the same path as PayHere's notification,
// with the same follow-up (placement resync, plan-active email). It never
// asks PayHere to cancel anything.
func (s *Server) applyReconciledPlanPayment(ctx context.Context, o domain.PaymentOrder, p payments.LookupPayment, subscriptionID string) (postgres.BillingPaymentOutcome, error) {
	ev := postgres.BillingPaymentEvent{
		Order: o, ProviderPaymentID: p.GatewayPaymentID, SubscriptionID: subscriptionID, StatusCode: 2,
		AmountCents: p.AmountMinor, Currency: p.Currency, Description: planItemName(o.PackageSlug, o.Interval),
		Raw: map[string]string{"source": "reconciliation", "payment_id": p.GatewayPaymentID, "status": p.RawStatus},
	}
	out, err := s.Store.ApplySubscriptionPayment(ctx, ev, time.Now())
	if err != nil || out.Duplicate || out.Stale || o.VendorID == nil {
		return out, err
	}
	if out.Activated {
		s.resyncVendorPlaceByID(ctx, *o.VendorID)
		invoice := s.documentEmailLink("Download your invoice (PDF)", func() (postgres.Document, error) { return s.issueSubscriptionInvoice(ctx, ev) })
		s.emailVendorOwner(ctx, *o.VendorID, outEmail{Key: emailBillingPlanActive,
			Subject: "Your " + brand.Name + " plan is active", HTML: billingActiveEmail(ev, invoice),
			IdempotencyKey: billingEmailKey(emailBillingPlanActive, ev)})
	}
	return out, nil
}

// ---- admin ----

// handleAdminPaymentRecon lists what the reconciliation flagged: every
// open flag, and those resolved in the last `days` days (default 14).
func (s *Server) handleAdminPaymentRecon(w http.ResponseWriter, r *http.Request) {
	days := 14
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v >= 1 && v <= 180 {
		days = v
	}
	list, err := s.Store.ReconFlags(r.Context(), time.Now().AddDate(0, 0, -days), 300)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleAdminPaymentReconAction resolves a flag ("resolve", with an
// optional note) or, for a booking payment the gateway confirmed, records
// it ("apply"). Apply asks the gateway again first and goes through the
// same path as the gateway's own notification, so the booking is
// confirmed, or refunded if it can no longer be honoured.
func (s *Server) handleAdminPaymentReconAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Note string `json:"note"`
	}
	if r.ContentLength > 0 && !readJSON(w, r, &body) {
		return
	}
	note := strings.TrimSpace(body.Note)
	if len(note) > 500 {
		note = note[:500]
	}
	f, err := s.Store.ReconFlagByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	if f.ResolvedAt != nil {
		writeErr(w, http.StatusConflict, "This flag is already resolved.")
		return
	}
	by := "admin"
	if c := auth.FromContext(r.Context()); c != nil {
		by = c.Subject
	}
	switch chi.URLParam(r, "action") {
	case "resolve":
		resolution := "Resolved by an admin"
		if note != "" {
			resolution += ": " + note
		}
		if err := s.Store.ResolveReconFlag(r.Context(), f.ID, by, resolution); err != nil {
			storeErr(w, err)
			return
		}
		s.logAdminAction(r.Context(), "payment_recon.resolve", "payment_recon_flag", f.ID,
			map[string]any{"kind": f.SubjectKind, "subject": f.SubjectID, "problem": f.Problem, "note": note})
		writeJSON(w, http.StatusOK, map[string]string{"status": "resolved"})
	case "apply":
		s.applyReconBookingPayment(w, r, f, by, note)
	default:
		writeErr(w, http.StatusNotFound, "Unknown action. Use resolve or apply.")
	}
}

func (s *Server) applyReconBookingPayment(w http.ResponseWriter, r *http.Request, f postgres.ReconFlag, by, note string) {
	ctx := r.Context()
	if f.SubjectKind != postgres.ReconKindBookingPayment || f.Problem != reconPaidNotRecorded {
		writeErr(w, http.StatusBadRequest, "Only a booking payment the gateway confirmed can be applied.")
		return
	}
	pay, err := s.Store.PaymentByID(ctx, f.SubjectID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if pay.Status != "created" && pay.Status != "cancelled" && pay.Status != "failed" {
		writeErr(w, http.StatusConflict, "This payment is already "+pay.Status+".")
		return
	}
	ref := pay.GatewayOrderID
	if pay.Gateway != "payhere" {
		ref = pay.GatewayCheckoutRef
	}
	looker, err := s.reconLooker(pay.Gateway)
	if err != nil {
		log.Printf("payment recon: apply payment=%s: no status lookup for gateway %s: %v", pay.ID, pay.Gateway, err)
		writeErr(w, http.StatusServiceUnavailable, "The gateway can't be checked right now. Please try again later.")
		return
	}
	lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	res, err := looker.LookupOrder(lctx, ref)
	cancel()
	if err != nil {
		log.Printf("payment recon: apply payment=%s: look up %s ref=%s failed: %v", pay.ID, pay.Gateway, orDash(ref), err)
		writeErr(w, http.StatusServiceUnavailable, "The gateway can't be checked right now. Please try again later.")
		return
	}
	d := decideCheckout(res, pay.AmountMinor, pay.Currency, true)
	if d.Verdict != verdictApplyPaid {
		writeErr(w, http.StatusConflict, "The gateway no longer shows exactly this payment as taken. Check it in the gateway dashboard.")
		return
	}
	key := "payhere:" + pay.GatewayOrderID + ":" + d.Paid.GatewayPaymentID + ":2"
	if pay.Gateway != "payhere" {
		key = pay.Gateway + ":capture:" + d.Paid.GatewayPaymentID + ":" + strings.ToLower(d.Paid.RawStatus)
	}
	out, err := s.applyPaymentEvent(ctx, pay.Gateway, payments.NotifyEvent{
		EventKey: key, OrderID: pay.GatewayOrderID, GatewayPaymentID: d.Paid.GatewayPaymentID,
		Status: payments.EventSucceeded, AmountMinor: d.Paid.AmountMinor, Currency: d.Paid.Currency,
		Raw: map[string]string{"source": "reconciliation", "applied_by": by, "gateway_status": d.Paid.RawStatus},
	})
	if err != nil && !errors.Is(err, postgres.ErrPaymentMismatch) {
		writeInternalErr(w, fmt.Errorf("apply payment=%s flag=%s: %w", pay.ID, f.ID, err), "payment recon: apply")
		return
	}
	result := "booking confirmed"
	switch {
	case out.Duplicate:
		result = "already recorded"
	case out.Refund != nil:
		result = "booking no longer available, traveller refunded"
	case out.Problem != "":
		result = out.Problem
	}
	resolution := "Payment applied by an admin: " + result
	if note != "" {
		resolution += " (" + note + ")"
	}
	if err := s.Store.ResolveReconFlag(ctx, f.ID, by, resolution); err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("payment recon: payment=%s applied but resolving flag=%s failed: %v", pay.ID, f.ID, err)
	}
	s.logAdminAction(ctx, "payment_recon.apply", "payment", pay.ID, map[string]any{
		"flag": f.ID, "gatewayPaymentId": d.Paid.GatewayPaymentID, "result": result, "note": note})
	writeJSON(w, http.StatusOK, map[string]string{"status": "applied", "result": result})
}
