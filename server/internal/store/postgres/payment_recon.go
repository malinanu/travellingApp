package postgres

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Payment reconciliation (scheduled task payment_reconcile): the queries
// that find money left half-way, and the flags it leaves for the finance
// team (payment_recon_flags, migration 167).

// Recon subject kinds.
const (
	ReconKindBookingPayment      = "booking_payment"
	ReconKindPurchase            = "purchase"
	ReconKindBillingOrder        = "billing_order"
	ReconKindSubscriptionRenewal = "subscription_renewal"
	ReconKindGateway             = "gateway"
)

// ReconFlag is one thing the reconciliation found that a person should
// look at, or (resolved by "system") one fix it made itself.
type ReconFlag struct {
	ID               string     `json:"id"`
	SubjectKind      string     `json:"subjectKind"`
	SubjectID        string     `json:"subjectId"`
	Problem          string     `json:"problem"`
	Gateway          string     `json:"gateway"`
	VendorID         string     `json:"vendorId"`
	VendorName       string     `json:"vendorName"`
	SubjectLabel     string     `json:"subjectLabel"`
	LocalStatus      string     `json:"localStatus"`
	GatewayStatus    string     `json:"gatewayStatus"`
	GatewayPaymentID string     `json:"gatewayPaymentId"`
	AmountMinor      int64      `json:"amountMinor"`
	Currency         string     `json:"currency"`
	Detail           string     `json:"detail"`
	Action           string     `json:"action"`
	StuckSince       *time.Time `json:"stuckSince,omitempty"`
	FirstSeenAt      time.Time  `json:"firstSeenAt"`
	LastSeenAt       time.Time  `json:"lastSeenAt"`
	ResolvedAt       *time.Time `json:"resolvedAt,omitempty"`
	ResolvedBy       string     `json:"resolvedBy"`
	Resolution       string     `json:"resolution"`
}

const reconFlagCols = `f.id, f.subject_kind, f.subject_id, f.problem, f.gateway, f.vendor_id, COALESCE(v.name, ''), f.subject_label,
	f.local_status, f.gateway_status, f.gateway_payment_id, f.amount_minor, f.currency, f.detail, f.action, f.stuck_since,
	f.first_seen_at, f.last_seen_at, f.resolved_at, f.resolved_by, f.resolution`

const reconFlagFrom = ` FROM payment_recon_flags f LEFT JOIN vendors v ON v.id = NULLIF(f.vendor_id, '') `

func scanReconFlag(row pgx.Row) (ReconFlag, error) {
	var f ReconFlag
	err := row.Scan(&f.ID, &f.SubjectKind, &f.SubjectID, &f.Problem, &f.Gateway, &f.VendorID, &f.VendorName, &f.SubjectLabel,
		&f.LocalStatus, &f.GatewayStatus, &f.GatewayPaymentID, &f.AmountMinor, &f.Currency, &f.Detail, &f.Action, &f.StuckSince,
		&f.FirstSeenAt, &f.LastSeenAt, &f.ResolvedAt, &f.ResolvedBy, &f.Resolution)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, wrapErr("scanReconFlag: read row", err)
}

// UpsertReconFlag opens a flag, or, when the same subject already has an
// open flag for the same problem, refreshes it and moves last_seen_at.
// created is true for a new flag.
func (s *Store) UpsertReconFlag(ctx context.Context, f ReconFlag) (created bool, err error) {
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO payment_recon_flags (id, subject_kind, subject_id, problem, gateway, vendor_id, subject_label, local_status,
			gateway_status, gateway_payment_id, amount_minor, currency, detail, action, stuck_since)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (subject_kind, subject_id, problem) WHERE resolved_at IS NULL DO UPDATE SET
			last_seen_at = now(), local_status = EXCLUDED.local_status, gateway_status = EXCLUDED.gateway_status,
			gateway_payment_id = EXCLUDED.gateway_payment_id, amount_minor = EXCLUDED.amount_minor,
			currency = EXCLUDED.currency, detail = EXCLUDED.detail, action = EXCLUDED.action
		RETURNING (xmax = 0)`,
		newStoreID("rcf"), f.SubjectKind, f.SubjectID, f.Problem, f.Gateway, f.VendorID, f.SubjectLabel, f.LocalStatus,
		f.GatewayStatus, f.GatewayPaymentID, f.AmountMinor, f.Currency, f.Detail, f.Action, f.StuckSince).Scan(&created)
	return created, wrapErr("UpsertReconFlag: insert into payment_recon_flags", err)
}

// RecordReconFix records a fix the reconciliation made itself, as a flag
// that is already resolved, so finance can see what changed and why.
func (s *Store) RecordReconFix(ctx context.Context, f ReconFlag, resolution string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO payment_recon_flags (id, subject_kind, subject_id, problem, gateway, vendor_id, subject_label, local_status,
			gateway_status, gateway_payment_id, amount_minor, currency, detail, action, stuck_since,
			resolved_at, resolved_by, resolution)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15, now(), 'system', $16)`,
		newStoreID("rcf"), f.SubjectKind, f.SubjectID, f.Problem, f.Gateway, f.VendorID, f.SubjectLabel, f.LocalStatus,
		f.GatewayStatus, f.GatewayPaymentID, f.AmountMinor, f.Currency, f.Detail, f.Action, f.StuckSince, resolution)
	return wrapErr("RecordReconFix: insert into payment_recon_flags", err)
}

// ReconFlags lists every open flag and those resolved since resolvedSince,
// open ones first, then the most recently seen.
func (s *Store) ReconFlags(ctx context.Context, resolvedSince time.Time, limit int) ([]ReconFlag, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+reconFlagCols+reconFlagFrom+`
		WHERE f.resolved_at IS NULL OR f.resolved_at >= $1
		ORDER BY (f.resolved_at IS NULL) DESC, COALESCE(f.resolved_at, f.last_seen_at) DESC LIMIT $2`, resolvedSince, limit)
	if err != nil {
		return nil, wrapErr("ReconFlags: query", err)
	}
	defer rows.Close()
	out := []ReconFlag{}
	for rows.Next() {
		f, err := scanReconFlag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ReconFlagByID(ctx context.Context, id string) (ReconFlag, error) {
	return scanReconFlag(s.Pool.QueryRow(ctx, `SELECT `+reconFlagCols+reconFlagFrom+`WHERE f.id = $1`, id))
}

// ResolveReconFlag closes an open flag. ErrNotFound when there is no such
// open flag (unknown, or already resolved).
func (s *Store) ResolveReconFlag(ctx context.Context, id, by, resolution string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE payment_recon_flags SET resolved_at = now(), resolved_by = $2, resolution = $3
		WHERE id = $1 AND resolved_at IS NULL`, id, by, resolution)
	if err != nil {
		return wrapErr("ResolveReconFlag: update payment_recon_flags", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ResolveOpenReconFlags closes every open flag of one subject and problem
// (the gateway-unavailable flag once lookups work again).
func (s *Store) ResolveOpenReconFlags(ctx context.Context, kind, subjectID, problem, resolution string) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE payment_recon_flags SET resolved_at = now(), resolved_by = 'system', resolution = $4
		WHERE subject_kind = $1 AND subject_id = $2 AND problem = $3 AND resolved_at IS NULL`, kind, subjectID, problem, resolution)
	if err != nil {
		return 0, wrapErr("ResolveOpenReconFlags: update payment_recon_flags", err)
	}
	return tag.RowsAffected(), nil
}

// ClearSettledReconFlags closes open flags whose subject is no longer
// stuck: its payment, purchase or order has moved on (a late notification
// arrived, an admin applied it, the job fixed it), or the plan renewed or
// ended.
func (s *Store) ClearSettledReconFlags(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE payment_recon_flags f SET resolved_at = now(), resolved_by = 'system', resolution = 'No longer stuck'
		WHERE f.resolved_at IS NULL AND (
			(f.subject_kind = 'booking_payment' AND EXISTS (SELECT 1 FROM payments p WHERE p.id = f.subject_id AND p.status <> 'created'))
			OR (f.subject_kind = 'purchase' AND EXISTS (SELECT 1 FROM purchases p WHERE p.id = f.subject_id AND p.status <> 'created'))
			OR (f.subject_kind = 'billing_order' AND EXISTS (SELECT 1 FROM payment_orders o WHERE o.order_id = f.subject_id AND o.status <> 'pending'))
			OR (f.subject_kind = 'subscription_renewal' AND NOT EXISTS (
				SELECT 1 FROM vendor_subscriptions vs WHERE vs.vendor_id = f.subject_id
				AND vs.status IN ('active','past_due') AND vs.current_period_end <= f.stuck_since))
		)`)
	if err != nil {
		return 0, wrapErr("ClearSettledReconFlags: update payment_recon_flags", err)
	}
	return tag.RowsAffected(), nil
}

// PruneReconFlags deletes flags resolved before `before`.
func (s *Store) PruneReconFlags(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM payment_recon_flags WHERE resolved_at IS NOT NULL AND resolved_at < $1`, before)
	if err != nil {
		return 0, wrapErr("PruneReconFlags: delete from payment_recon_flags", err)
	}
	return tag.RowsAffected(), nil
}

// ReconBookingPayment is a booking checkout that never got a result.
type ReconBookingPayment struct {
	Payment
	BookingCode   string
	BookingStatus string
	VendorID      string
}

// ReconBookingPayments lists booking checkouts still "created" that were
// started between notBefore and olderThan, oldest first.
func (s *Store) ReconBookingPayments(ctx context.Context, olderThan, notBefore time.Time, limit int) ([]ReconBookingPayment, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+prefixCols("p.", paymentCols)+`, b.code, b.status, b.vendor_id
		FROM payments p JOIN bookings b ON b.id = p.booking_id
		WHERE p.status = 'created' AND p.created_at <= $1 AND p.created_at > $2
		ORDER BY p.created_at LIMIT $3`, olderThan, notBefore, limit)
	if err != nil {
		return nil, wrapErr("ReconBookingPayments: query", err)
	}
	defer rows.Close()
	out := []ReconBookingPayment{}
	for rows.Next() {
		var r ReconBookingPayment
		var fields []byte
		if err := rows.Scan(&r.ID, &r.BookingID, &r.Gateway, &r.GatewayOrderID, &r.GatewayPaymentID, &r.AmountMinor,
			&r.Currency, &r.Status, &r.CheckoutURL, &fields, &r.CheckoutMethod, &r.GatewayCheckoutRef,
			&r.BookingAmountMinor, &r.BookingCurrency, &r.FxRateMicros, &r.CreatedAt, &r.UpdatedAt,
			&r.BookingCode, &r.BookingStatus, &r.VendorID); err != nil {
			return nil, wrapErr("ReconBookingPayments: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReconPurchases lists one-off purchases still "created" that were started
// between notBefore and olderThan, oldest first.
func (s *Store) ReconPurchases(ctx context.Context, olderThan, notBefore time.Time, limit int) ([]Purchase, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+purchaseCols+` FROM purchases
		WHERE status = 'created' AND created_at <= $1 AND created_at > $2
		ORDER BY created_at LIMIT $3`, olderThan, notBefore, limit)
	if err != nil {
		return nil, wrapErr("ReconPurchases: query", err)
	}
	defer rows.Close()
	out := []Purchase{}
	for rows.Next() {
		p, err := scanPurchase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ReconBillingOrders lists vendor plan checkouts and card preapprovals
// still "pending" that were started between notBefore and olderThan.
func (s *Store) ReconBillingOrders(ctx context.Context, olderThan, notBefore time.Time, limit int) ([]domain.PaymentOrder, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT order_id, kind, vendor_id, user_id, COALESCE(package_slug, ''), COALESCE(billing_interval, ''),
			amount_cents, currency, status, created_at
		FROM payment_orders
		WHERE status = 'pending' AND created_at <= $1 AND created_at > $2
		ORDER BY created_at LIMIT $3`, olderThan, notBefore, limit)
	if err != nil {
		return nil, wrapErr("ReconBillingOrders: select from payment_orders", err)
	}
	defer rows.Close()
	out := []domain.PaymentOrder{}
	for rows.Next() {
		var o domain.PaymentOrder
		if err := rows.Scan(&o.OrderID, &o.Kind, &o.VendorID, &o.UserID, &o.PackageSlug, &o.Interval,
			&o.AmountCents, &o.Currency, &o.Status, &o.CreatedAt); err != nil {
			return nil, wrapErr("ReconBillingOrders: read row", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// LateRenewal is a renewing PayHere plan whose period ended with no
// renewal recorded.
type LateRenewal struct {
	VendorID       string
	VendorName     string
	PackageSlug    string
	Interval       string
	Status         string
	PeriodEnd      time.Time
	SubscriptionID string
	// OrderID is the checkout of the plan's latest recorded payment, the
	// order PayHere files its renewals under; "" when none is recorded.
	OrderID string
}

// ReconLateRenewals lists PayHere plans still active or past due whose
// period ended between notBefore and lateBefore, oldest first.
func (s *Store) ReconLateRenewals(ctx context.Context, lateBefore, notBefore time.Time, limit int) ([]LateRenewal, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT vs.vendor_id, v.name, vs.package_slug, vs.billing_interval, vs.status, vs.current_period_end,
			COALESCE(vs.payhere_subscription_id, ''),
			COALESCE((SELECT t.order_id FROM payment_transactions t
				WHERE t.vendor_id = vs.vendor_id AND t.kind = 'vendor_subscription' AND t.status = 'succeeded'
				AND t.order_id IS NOT NULL ORDER BY t.created_at DESC LIMIT 1), '')
		FROM vendor_subscriptions vs JOIN vendors v ON v.id = vs.vendor_id
		WHERE vs.provider = 'payhere' AND vs.status IN ('active','past_due') AND NOT vs.cancel_at_period_end
			AND vs.current_period_end <= $1 AND vs.current_period_end > $2
		ORDER BY vs.current_period_end LIMIT $3`, lateBefore, notBefore, limit)
	if err != nil {
		return nil, wrapErr("ReconLateRenewals: select from vendor_subscriptions", err)
	}
	defer rows.Close()
	out := []LateRenewal{}
	for rows.Next() {
		var r LateRenewal
		if err := rows.Scan(&r.VendorID, &r.VendorName, &r.PackageSlug, &r.Interval, &r.Status, &r.PeriodEnd,
			&r.SubscriptionID, &r.OrderID); err != nil {
			return nil, wrapErr("ReconLateRenewals: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// BillingPaymentRecorded reports whether a PayHere payment id already has
// a row in the billing ledger (payment_transactions).
func (s *Store) BillingPaymentRecorded(ctx context.Context, providerPaymentID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payment_transactions
		WHERE provider = 'payhere' AND provider_payment_id = $1)`, providerPaymentID).Scan(&ok)
	return ok, wrapErr("BillingPaymentRecorded: select", err)
}

// VendorHasNewerPaidOrder reports whether the vendor paid for a plan
// through a checkout started after orderID's.
func (s *Store) VendorHasNewerPaidOrder(ctx context.Context, vendorID, orderID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM payment_orders o, payment_orders this
		WHERE this.order_id = $2 AND o.vendor_id = $1 AND o.kind = 'vendor_subscription' AND o.status = 'paid'
			AND o.order_id <> this.order_id AND o.created_at > this.created_at)`, vendorID, orderID).Scan(&ok)
	return ok, wrapErr("VendorHasNewerPaidOrder: select", err)
}

// CancelAbandonedPaymentOrder marks a still-pending plan or card checkout
// cancelled, once the gateway has confirmed nothing was paid. False when
// it was no longer pending.
func (s *Store) CancelAbandonedPaymentOrder(ctx context.Context, orderID string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE payment_orders SET status = 'cancelled', updated_at = now()
		WHERE order_id = $1 AND status = 'pending'`, orderID)
	if err != nil {
		return false, wrapErr("CancelAbandonedPaymentOrder: update payment_orders", err)
	}
	return tag.RowsAffected() == 1, nil
}

// prefixCols qualifies each column of a comma-separated list with a table
// alias: prefixCols("p.", "id, status") is "p.id, p.status".
func prefixCols(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = prefix + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// AdCampaignVendorID is the vendor that runs an ad campaign, or "".
func (s *Store) AdCampaignVendorID(ctx context.Context, campaignID string) string {
	var vendorID string
	if err := s.Pool.QueryRow(ctx, `SELECT advertiser_vendor_id FROM ad_campaigns WHERE id = $1`, campaignID).Scan(&vendorID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		log.Printf("store: look up ad campaign vendor failed (campaign_id=%s): %v", campaignID, err)
	}
	return vendorID
}
