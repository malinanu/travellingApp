package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
)

const vendorSubCols = `vendor_id, package_slug, billing_interval, status, amount, currency, provider,
	payhere_subscription_id, current_period_end, cancel_at_period_end, last_payment_failed_at, created_at, updated_at`

func scanVendorSub(row pgx.Row) (domain.VendorSubscription, error) {
	var s domain.VendorSubscription
	err := row.Scan(&s.VendorID, &s.PackageSlug, &s.Interval, &s.Status, &s.Amount, &s.Currency, &s.Provider,
		&s.PayHereSubscriptionID, &s.CurrentPeriodEnd, &s.CancelAtPeriodEnd, &s.LastPaymentFailedAt, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, wrapErr("scanVendorSub: read row", err)
}

// VendorSubscription returns the vendor's plan, or ErrNotFound when the
// vendor has never had one (i.e. is on the free package).
func (s *Store) VendorSubscription(ctx context.Context, vendorID string) (domain.VendorSubscription, error) {
	return scanVendorSub(s.Pool.QueryRow(ctx, `SELECT `+vendorSubCols+` FROM vendor_subscriptions WHERE vendor_id = $1`, vendorID))
}

// CreatePaymentOrder records a checkout before the vendor is sent to PayHere.
func (s *Store) CreatePaymentOrder(ctx context.Context, o domain.PaymentOrder) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO payment_orders (order_id, kind, vendor_id, user_id, package_slug, billing_interval, amount_cents, currency, status)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7, $8, 'pending')`,
		o.OrderID, o.Kind, o.VendorID, o.UserID, o.PackageSlug, o.Interval, o.AmountCents, o.Currency)
	return wrapErr("CreatePaymentOrder: insert into payment_orders", err)
}

func (s *Store) PaymentOrder(ctx context.Context, orderID string) (domain.PaymentOrder, error) {
	var o domain.PaymentOrder
	var slug, interval *string
	err := s.Pool.QueryRow(ctx, `
		SELECT order_id, kind, vendor_id, user_id, package_slug, billing_interval, amount_cents, currency, status, created_at
		FROM payment_orders WHERE order_id = $1`, orderID).Scan(
		&o.OrderID, &o.Kind, &o.VendorID, &o.UserID, &slug, &interval, &o.AmountCents, &o.Currency, &o.Status, &o.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	if slug != nil {
		o.PackageSlug = *slug
	}
	if interval != nil {
		o.Interval = *interval
	}
	return o, wrapErr("PaymentOrder: select from payment_orders", err)
}

// BillingPaymentEvent is a verified PayHere notification, already matched to its
// order, ready to apply.
type BillingPaymentEvent struct {
	Order             domain.PaymentOrder
	ProviderPaymentID string // empty for notifications with no payment (e.g. a cancellation)
	SubscriptionID    string
	StatusCode        int    // PayHere: 2 success, 0 pending, -1 cancelled, -2 failed, -3 chargedback
	ItemRecStatus     string // recurring: -1 means the customer cancelled the subscription
	AmountCents       int64
	Currency          string
	Raw               map[string]string
	Description       string
	// Card details, for preapproval orders.
	Method, CardNo, CardExpiry, HolderName, TokenEnc string
}

// BillingPaymentOutcome says what applying an event did.
type BillingPaymentOutcome struct {
	Duplicate bool // this payment_id was already processed
	Activated bool // a plan is now active (new, renewed or switched)
	// Stale: a payment for a recurring plan the vendor has since replaced.
	// It's recorded in the ledger but doesn't change the plan.
	Stale bool
	// CancelSubscriptionID is a PayHere subscription that should be cancelled
	// now (the plan it paid for was replaced), or "".
	CancelSubscriptionID string
	// CancelQueued is true when the cancel of CancelSubscriptionID was
	// queued as a background job in the same transaction (Store.Jobs set),
	// so the caller has nothing left to do for it.
	CancelQueued bool
	Status       string // the vendor's plan status after the event
}

var txStatusByCode = map[int]string{2: "succeeded", 0: "pending", -1: "cancelled", -2: "failed", -3: "chargedback"}

// recordTransaction writes the ledger row; false means this PayHere payment
// was already recorded with this status (PayHere retries notify until it
// gets a 200). A new status for the same payment is a new row.
func recordTransaction(ctx context.Context, tx pgx.Tx, ev BillingPaymentEvent) (bool, error) {
	raw, _ := json.Marshal(ev.Raw)
	status := txStatusByCode[ev.StatusCode]
	if status == "" {
		status = "unknown"
	}
	var paymentID *string
	if ev.ProviderPaymentID != "" {
		paymentID = &ev.ProviderPaymentID
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO payment_transactions (id, user_id, vendor_id, amount_cents, currency, status, description,
			provider, provider_payment_id, order_id, status_code, kind, raw)
		VALUES ('tx_' || substr(md5(random()::text), 1, 16), $1, $2, $3, $4, $5, $6, 'payhere', $7, $8, $9, $10, $11)
		ON CONFLICT (provider, provider_payment_id, status_code) WHERE provider_payment_id IS NOT NULL DO NOTHING`,
		ev.Order.UserID, ev.Order.VendorID, ev.AmountCents, ev.Currency, status, ev.Description,
		paymentID, ev.Order.OrderID, ev.StatusCode, ev.Order.Kind, raw)
	if err != nil {
		return false, wrapErr("recordTransaction: insert into payment_transactions", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ApplySubscriptionPayment records a verified notification for a vendor
// subscription order and moves the plan accordingly, all in one
// transaction (the vendor row is locked, so two notifies can't race).
func (s *Store) ApplySubscriptionPayment(ctx context.Context, ev BillingPaymentEvent, now time.Time) (BillingPaymentOutcome, error) {
	var out BillingPaymentOutcome
	if ev.Order.VendorID == nil {
		return out, errors.New("subscription order without vendor")
	}
	vendorID := *ev.Order.VendorID
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return out, wrapErr("ApplySubscriptionPayment: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT 1 FROM vendors WHERE id = $1 FOR UPDATE`, vendorID); err != nil {
		return out, wrapErr("ApplySubscriptionPayment: select from vendors", err)
	}
	fresh, err := recordTransaction(ctx, tx, ev)
	if err != nil {
		return out, err
	}
	if !fresh {
		out.Duplicate = true
		return out, tx.Commit(ctx)
	}

	cur, err := scanVendorSub(tx.QueryRow(ctx, `SELECT `+vendorSubCols+` FROM vendor_subscriptions WHERE vendor_id = $1`, vendorID))
	hasCur := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return out, err
	}
	curSubID := ""
	if hasCur && cur.PayHereSubscriptionID != nil {
		curSubID = *cur.PayHereSubscriptionID
	}
	curLive := hasCur && (cur.Status == domain.SubActive || cur.Status == domain.SubPastDue || cur.Status == domain.SubCancelled)
	// "Ours" = this notification is about the recurring plan currently on file.
	ours := ev.SubscriptionID == "" || curSubID == "" || ev.SubscriptionID == curSubID

	// A renewal of a plan the vendor already replaced: keep the money record,
	// don't touch the plan, and stop that old recurring charge.
	if ev.Order.Status == "paid" && !ours && curLive {
		out.Stale = true
		out.CancelSubscriptionID = ev.SubscriptionID
		out.Status = cur.Status
		return out, s.commitWithCancel(ctx, tx, vendorID, &out)
	}

	switch ev.StatusCode {
	case 2: // success: first payment of a checkout, or a renewal
		start := now
		// A renewal, or paying again for the same package while it still
		// runs, extends from the current period end, so nobody loses paid
		// days. That includes a second checkout paid for a new recurring
		// plan (two tabs, or a double tap): the old plan is cancelled below,
		// but the days it paid for are kept. A plan that already ended (a
		// chargeback expires it early) starts from now.
		if hasCur && curLive && cur.PackageSlug == ev.Order.PackageSlug && cur.CurrentPeriodEnd != nil && cur.CurrentPeriodEnd.After(now) {
			start = *cur.CurrentPeriodEnd
		}
		periodEnd := domain.AddInterval(start, ev.Order.Interval)
		if hasCur && curSubID != "" && ev.SubscriptionID != "" && curSubID != ev.SubscriptionID && curLive {
			out.CancelSubscriptionID = curSubID // the switched-from plan
		}
		var subID *string
		if ev.SubscriptionID != "" {
			subID = &ev.SubscriptionID
		}
		cancelAtEnd := ev.ItemRecStatus == "-1"
		status := domain.SubActive
		if cancelAtEnd {
			status = domain.SubCancelled
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO vendor_subscriptions (vendor_id, package_slug, billing_interval, status, amount, currency,
				provider, payhere_subscription_id, current_period_end, cancel_at_period_end, last_payment_failed_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'payhere', $7, $8, $9, NULL)
			ON CONFLICT (vendor_id) DO UPDATE SET
				package_slug = EXCLUDED.package_slug, billing_interval = EXCLUDED.billing_interval,
				status = EXCLUDED.status, amount = EXCLUDED.amount, currency = EXCLUDED.currency,
				provider = 'payhere',
				payhere_subscription_id = COALESCE(EXCLUDED.payhere_subscription_id, vendor_subscriptions.payhere_subscription_id),
				current_period_end = EXCLUDED.current_period_end,
				cancel_at_period_end = EXCLUDED.cancel_at_period_end,
				last_payment_failed_at = NULL, updated_at = now()`,
			vendorID, ev.Order.PackageSlug, ev.Order.Interval, status, int(ev.Order.AmountCents/100), ev.Order.Currency,
			subID, periodEnd, cancelAtEnd); err != nil {
			return out, wrapErr("ApplySubscriptionPayment: insert into vendor_subscriptions", err)
		}
		// The tier is the admin's call, so paying doesn't change it. The
		// vendor portal only checks out the vendor's own tier.
		if _, err := tx.Exec(ctx, `UPDATE payment_orders SET status = 'paid', updated_at = now() WHERE order_id = $1`, ev.Order.OrderID); err != nil {
			return out, wrapErr("ApplySubscriptionPayment: update payment_orders", err)
		}
		out.Activated, out.Status = true, status
		if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, vendorID, "subscription.activated", map[string]any{
			"vendorId":    vendorID,
			"packageSlug": ev.Order.PackageSlug,
			"interval":    ev.Order.Interval,
			"status":      status,
			"orderId":     ev.Order.OrderID,
			"amountCents": ev.Order.AmountCents,
			"currency":    ev.Order.Currency,
		}); err != nil {
			return out, err
		}

	case -2: // a payment failed
		if hasCur && ours && curLive {
			if _, err := tx.Exec(ctx, `UPDATE vendor_subscriptions SET status = 'past_due', last_payment_failed_at = $2,
				updated_at = now() WHERE vendor_id = $1`, vendorID, now); err != nil {
				return out, wrapErr("ApplySubscriptionPayment: update vendor_subscriptions", err)
			}
			out.Status = domain.SubPastDue
			if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, vendorID, "subscription.past_due", map[string]any{
				"vendorId": vendorID,
				"orderId":  ev.Order.OrderID,
				"status":   out.Status,
			}); err != nil {
				return out, err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_orders SET status = 'failed', updated_at = now()
			WHERE order_id = $1 AND status = 'pending'`, ev.Order.OrderID); err != nil {
			return out, wrapErr("ApplySubscriptionPayment: update payment_orders", err)
		}

	case -3: // charged back: the money went back, so the plan ends now
		if hasCur && ours {
			if err := expireInTx(ctx, tx, vendorID); err != nil {
				return out, err
			}
			out.Status = domain.SubExpired
			if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, vendorID, "subscription.expired", map[string]any{
				"vendorId": vendorID,
				"orderId":  ev.Order.OrderID,
				"status":   out.Status,
				"reason":   "chargeback",
			}); err != nil {
				return out, err
			}
		}

	case -1: // checkout cancelled, or the recurring plan cancelled at PayHere
		if hasCur && ours && curLive && ev.ItemRecStatus == "-1" {
			if _, err := tx.Exec(ctx, `UPDATE vendor_subscriptions SET status = 'cancelled', cancel_at_period_end = true,
				updated_at = now() WHERE vendor_id = $1`, vendorID); err != nil {
				return out, wrapErr("ApplySubscriptionPayment: update vendor_subscriptions", err)
			}
			out.Status = domain.SubCancelled
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_orders SET status = 'cancelled', updated_at = now()
			WHERE order_id = $1 AND status = 'pending'`, ev.Order.OrderID); err != nil {
			return out, wrapErr("ApplySubscriptionPayment: update payment_orders", err)
		}
	}
	return out, s.commitWithCancel(ctx, tx, vendorID, &out)
}

// commitWithCancel queues the PayHere cancel of a replaced plan (if any) in
// tx and commits: the new plan and the job to stop the old one's charges
// are written together or not at all. Without a job inserter (tests, CLI
// tools) the caller is left to cancel it, as CancelQueued stays false.
func (s *Store) commitWithCancel(ctx context.Context, tx pgx.Tx, vendorID string, out *BillingPaymentOutcome) error {
	if out.CancelSubscriptionID != "" && s.Jobs != nil {
		if _, err := s.Jobs.InsertTx(ctx, tx, bgjobs.PayHereCancelSubscription{
			SubscriptionID: out.CancelSubscriptionID, VendorID: vendorID,
		}, nil); err != nil {
			return fmt.Errorf("queue payhere cancel: %w", err)
		}
		out.CancelQueued = true
	}
	return wrapErr("commitWithCancel: commit", tx.Commit(ctx))
}

// expireInTx ends the vendor's paid plan. Their tier stays: only an admin
// changes a tier (vendor_tiers.go).
func expireInTx(ctx context.Context, tx pgx.Tx, vendorID string) error {
	_, err := tx.Exec(ctx, `UPDATE vendor_subscriptions SET status = 'expired', cancel_at_period_end = false,
		updated_at = now() WHERE vendor_id = $1`, vendorID)
	return wrapErr("expireInTx: update vendor_subscriptions", err)
}

// ApplyCardPreapproval records a verified preapproval notification and, on
// success, saves the tokenised card (the first card becomes the default).
// Returns false for a duplicate notification.
func (s *Store) ApplyCardPreapproval(ctx context.Context, ev BillingPaymentEvent, pm domain.PaymentMethod) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, wrapErr("ApplyCardPreapproval: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	fresh, err := recordTransaction(ctx, tx, ev)
	if err != nil || !fresh {
		return false, err
	}
	orderStatus := "failed"
	if ev.StatusCode == 2 && pm.TokenEnc != "" {
		orderStatus = "paid"
		if _, err := tx.Exec(ctx, `
			INSERT INTO payment_methods (id, user_id, provider, method, brand, last4, exp_month, exp_year, holder_name,
				is_default, token_enc, order_id)
			VALUES ($1, $2, 'payhere', $3, $4, $5, $6, $7, $8,
				NOT EXISTS (SELECT 1 FROM payment_methods WHERE user_id = $2), $9, $10)`,
			pm.ID, pm.UserID, pm.Method, pm.Brand, pm.Last4, pm.ExpMonth, pm.ExpYear, pm.HolderName,
			pm.TokenEnc, ev.Order.OrderID); err != nil {
			return false, wrapErr("ApplyCardPreapproval: insert into payment_methods", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE payment_orders SET status = $2, updated_at = now() WHERE order_id = $1`,
		ev.Order.OrderID, orderStatus); err != nil {
		return false, wrapErr("ApplyCardPreapproval: update payment_orders", err)
	}
	return true, tx.Commit(ctx)
}

// ScheduleVendorDowngrade marks a plan to end at its period end (the vendor
// picked the free package or cancelled). Returns the PayHere subscription to
// stop, if any.
func (s *Store) ScheduleVendorDowngrade(ctx context.Context, vendorID string) (string, error) {
	var subID *string
	err := s.Pool.QueryRow(ctx, `
		UPDATE vendor_subscriptions SET status = CASE WHEN status = 'pending' THEN 'expired' ELSE 'cancelled' END,
			cancel_at_period_end = true, updated_at = now()
		WHERE vendor_id = $1 AND status IN ('pending','active','past_due')
		RETURNING payhere_subscription_id`, vendorID).Scan(&subID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil || subID == nil {
		return "", wrapErr("ScheduleVendorDowngrade: update vendor_subscriptions", err)
	}
	return *subID, nil
}

// ExpireLapsedSubscriptions ends paid plans (the vendor's tier stays) when:
//   - a cancelled (or non-renewing, e.g. comped) plan reaches its period end;
//   - a renewing plan's period ended more than `grace` ago with no renewal
//     notification (PayHere never told us it was paid);
//   - a past-due plan has stayed unpaid for longer than `grace`.
//
// Returns the affected vendor IDs.
func (s *Store) ExpireLapsedSubscriptions(ctx context.Context, now time.Time, grace time.Duration) ([]string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("ExpireLapsedSubscriptions: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `
		UPDATE vendor_subscriptions SET status = 'expired', cancel_at_period_end = false, updated_at = now()
		WHERE ((status = 'cancelled' OR (status = 'active' AND cancel_at_period_end)) AND current_period_end <= $1)
		   OR (status = 'active' AND NOT cancel_at_period_end AND current_period_end <= $1 - make_interval(secs => $2))
		   OR (status = 'past_due' AND COALESCE(current_period_end, last_payment_failed_at) <= $1 - make_interval(secs => $2))
		RETURNING vendor_id`, now, grace.Seconds())
	if err != nil {
		return nil, wrapErr("ExpireLapsedSubscriptions: update vendor_subscriptions", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, wrapErr("ExpireLapsedSubscriptions: read row", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, wrapErr("ExpireLapsedSubscriptions: read rows", err)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, id, "subscription.expired", map[string]any{
			"vendorId": id,
			"status":   domain.SubExpired,
			"reason":   "lapsed",
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, wrapErr("ExpireLapsedSubscriptions: commit", err)
	}
	return ids, nil
}

// GrantManualPlan comps a vendor its own tier until `until` with no
// payment (admin action, audited by the caller). provider='manual' keeps it
// out of revenue, and it doesn't renew: it ends at `until`. The tier itself
// doesn't change (see SetVendorTier). If the vendor had a PayHere plan, the
// caller must cancel it (see the returned value of VendorSubscription
// before calling). Returns the comped tier's slug.
func (s *Store) GrantManualPlan(ctx context.Context, vendorID string, until time.Time) (string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", wrapErr("GrantManualPlan: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var slug string
	err = tx.QueryRow(ctx, `SELECT tier FROM vendors WHERE id = $1 FOR UPDATE`, vendorID).Scan(&slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", wrapErr("GrantManualPlan: select from vendors", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO vendor_subscriptions (vendor_id, package_slug, status, amount, provider, current_period_end, cancel_at_period_end)
		VALUES ($1, $2, 'active', 0, 'manual', $3, true)
		ON CONFLICT (vendor_id) DO UPDATE SET package_slug = EXCLUDED.package_slug, status = 'active', amount = 0,
			provider = 'manual', payhere_subscription_id = NULL, current_period_end = EXCLUDED.current_period_end,
			cancel_at_period_end = true, last_payment_failed_at = NULL, updated_at = now()`,
		vendorID, slug, until); err != nil {
		return "", wrapErr("GrantManualPlan: insert into vendor_subscriptions", err)
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, vendorID, "subscription.granted", map[string]any{
		"vendorId":    vendorID,
		"packageSlug": slug,
		"until":       until,
		"provider":    "manual",
	}); err != nil {
		return "", err
	}
	return slug, tx.Commit(ctx)
}

// TransactionsByVendor lists a vendor's billing history, newest first.
func (s *Store) TransactionsByVendor(ctx context.Context, vendorID string, limit int) ([]domain.PaymentTransaction, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, user_id, vendor_id, amount_cents, currency, status, description, provider, provider_payment_id,
			order_id, kind, created_at
		FROM payment_transactions WHERE vendor_id = $1 ORDER BY created_at DESC LIMIT $2`, vendorID, limit)
	if err != nil {
		return nil, wrapErr("TransactionsByVendor: select from payment_transactions", err)
	}
	defer rows.Close()
	out := []domain.PaymentTransaction{}
	for rows.Next() {
		var t domain.PaymentTransaction
		if err := rows.Scan(&t.ID, &t.UserID, &t.VendorID, &t.AmountCents, &t.Currency, &t.Status, &t.Description,
			&t.Provider, &t.ProviderPaymentID, &t.OrderID, &t.Kind, &t.CreatedAt); err != nil {
			return nil, wrapErr("TransactionsByVendor: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevenueSummary is the admin's real revenue view, in LKR.
type RevenueSummary struct {
	MRR             int `json:"mrr"`             // monthly-equivalent of paying plans
	PayingVendors   int `json:"payingVendors"`   // active or past-due PayHere plans
	CompedVendors   int `json:"compedVendors"`   // manual plans (no revenue)
	Revenue30d      int `json:"revenue30d"`      // succeeded payments, last 30 days
	RevenueThisYear int `json:"revenueThisYear"` // succeeded payments since 1 Jan (Colombo)
}

func (s *Store) RevenueSummary(ctx context.Context, now time.Time) (RevenueSummary, error) {
	var r RevenueSummary
	yearStart := time.Date(now.In(domain.ColomboTZ).Year(), 1, 1, 0, 0, 0, 0, domain.ColomboTZ)
	err := s.Pool.QueryRow(ctx, `
		SELECT
			COALESCE(sum(CASE billing_interval WHEN 'yearly' THEN amount / 12 WHEN 'six_month' THEN amount / 6 ELSE amount END)
				FILTER (WHERE provider = 'payhere' AND status IN ('active','past_due') AND NOT cancel_at_period_end), 0),
			count(*) FILTER (WHERE provider = 'payhere' AND status IN ('active','past_due')),
			count(*) FILTER (WHERE provider = 'manual' AND status IN ('active','cancelled')),
			(SELECT (COALESCE(sum(amount_cents), 0) / 100)::bigint FROM payment_transactions
				WHERE status = 'succeeded' AND kind = 'vendor_subscription' AND created_at >= $1::timestamptz - interval '30 days'),
			(SELECT (COALESCE(sum(amount_cents), 0) / 100)::bigint FROM payment_transactions
				WHERE status = 'succeeded' AND kind = 'vendor_subscription' AND created_at >= $2::timestamptz)
		FROM vendor_subscriptions`, now, yearStart).Scan(&r.MRR, &r.PayingVendors, &r.CompedVendors, &r.Revenue30d, &r.RevenueThisYear)
	return r, wrapErr("RevenueSummary: select from vendor_subscriptions", err)
}

// ---- saved cards ----

func (s *Store) PaymentMethodsByUser(ctx context.Context, userID string) ([]domain.PaymentMethod, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, user_id, provider, method, brand, last4, exp_month, exp_year, holder_name, is_default, created_at
		FROM payment_methods WHERE user_id = $1 ORDER BY is_default DESC, created_at DESC`, userID)
	if err != nil {
		return nil, wrapErr("PaymentMethodsByUser: select from payment_methods", err)
	}
	defer rows.Close()
	methods := []domain.PaymentMethod{}
	for rows.Next() {
		var pm domain.PaymentMethod
		if err := rows.Scan(&pm.ID, &pm.UserID, &pm.Provider, &pm.Method, &pm.Brand, &pm.Last4, &pm.ExpMonth,
			&pm.ExpYear, &pm.HolderName, &pm.IsDefault, &pm.CreatedAt); err != nil {
			return nil, wrapErr("PaymentMethodsByUser: read row", err)
		}
		methods = append(methods, pm)
	}
	return methods, rows.Err()
}

// PaymentMethodByID returns one saved card for userID, including its encrypted
// PayHere customer_token for server-side charging.
func (s *Store) PaymentMethodByID(ctx context.Context, userID, id string) (domain.PaymentMethod, error) {
	var pm domain.PaymentMethod
	err := s.Pool.QueryRow(ctx, `
		SELECT id, user_id, provider, method, brand, last4, exp_month, exp_year, holder_name, is_default, token_enc, created_at
		FROM payment_methods WHERE id = $1 AND user_id = $2`, id, userID).
		Scan(&pm.ID, &pm.UserID, &pm.Provider, &pm.Method, &pm.Brand, &pm.Last4, &pm.ExpMonth,
			&pm.ExpYear, &pm.HolderName, &pm.IsDefault, &pm.TokenEnc, &pm.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return pm, ErrNotFound
	}
	return pm, wrapErr("PaymentMethodByID: select from payment_methods", err)
}

// DeletePaymentMethod removes a saved card (and its token). If it was the
// default, the newest remaining card takes over.
func (s *Store) DeletePaymentMethod(ctx context.Context, userID, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("DeletePaymentMethod: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM payment_methods WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return wrapErr("DeletePaymentMethod: delete from payment_methods", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payment_methods SET is_default = true
		WHERE id = (SELECT id FROM payment_methods WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1)
		  AND NOT EXISTS (SELECT 1 FROM payment_methods WHERE user_id = $1 AND is_default)`, userID); err != nil {
		return wrapErr("DeletePaymentMethod: update payment_methods", err)
	}
	return wrapErr("DeletePaymentMethod: commit", tx.Commit(ctx))
}

func (s *Store) SetDefaultPaymentMethod(ctx context.Context, userID, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetDefaultPaymentMethod: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payment_methods WHERE id = $1 AND user_id = $2)`,
		id, userID).Scan(&exists); err != nil {
		return wrapErr("SetDefaultPaymentMethod: select", err)
	}
	if !exists {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE payment_methods SET is_default = (id = $2) WHERE user_id = $1`, userID, id); err != nil {
		return wrapErr("SetDefaultPaymentMethod: update payment_methods", err)
	}
	return wrapErr("SetDefaultPaymentMethod: commit", tx.Commit(ctx))
}

// adminSubscriptions returns one row per vendor for the admin billing views.
// Vendors that never paid show as state "free". `where` is appended after
// the joins and may use $1, $2 for args.
func (s *Store) adminSubscriptions(ctx context.Context, where string, args ...any) ([]domain.Subscription, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT v.id, v.name, v.town,
		       CASE WHEN vs.vendor_id IS NULL OR vs.status = 'expired' THEN v.tier ELSE vs.package_slug END,
		       CASE WHEN vs.provider = 'payhere' AND vs.status IN ('active','past_due') AND NOT vs.cancel_at_period_end
		            THEN CASE vs.billing_interval WHEN 'yearly' THEN vs.amount / 12 WHEN 'six_month' THEN vs.amount / 6 ELSE vs.amount END
		            ELSE 0 END,
		       vs.current_period_end,
		       CASE
		           WHEN vs.vendor_id IS NULL OR vs.status = 'expired' THEN 'free'
		           WHEN vs.status = 'past_due' THEN 'overdue'
		           WHEN vs.status = 'pending' THEN 'pending'
		           WHEN vs.provider = 'manual' THEN 'comp'
		           WHEN vs.status = 'cancelled' OR vs.cancel_at_period_end THEN 'cancelling'
		           WHEN vs.current_period_end < now() + interval '7 days' THEN 'soon'
		           ELSE 'active'
		       END,
		       to_char(COALESCE(vs.created_at, v.submitted_at), 'Mon YYYY'),
		       COALESCE(vs.provider, ''), COALESCE(vs.billing_interval, ''), COALESCE(vs.amount, 0),
		       COALESCE(vs.currency, 'LKR')
		FROM vendors v
		LEFT JOIN vendor_subscriptions vs ON vs.vendor_id = v.id
		`+where, args...)
	if err != nil {
		return nil, wrapErr("adminSubscriptions: query", err)
	}
	defer rows.Close()
	out := []domain.Subscription{}
	for rows.Next() {
		var sub domain.Subscription
		var vendorID string
		if err := rows.Scan(&sub.ID, &sub.Vendor, &sub.Town, &sub.Tier, &sub.MRR, &sub.RenewsAt, &sub.State,
			&sub.Since, &sub.Provider, &sub.Interval, &sub.Amount, &sub.Currency); err != nil {
			return nil, wrapErr("adminSubscriptions: read row", err)
		}
		vendorID = sub.ID
		sub.VendorID = &vendorID
		out = append(out, sub)
	}
	return out, rows.Err()
}

// Subscriptions lists every non-rejected vendor with its plan, paying
// vendors first.
func (s *Store) Subscriptions(ctx context.Context) ([]domain.Subscription, error) {
	return s.adminSubscriptions(ctx, `WHERE v.status <> 'rejected'
		ORDER BY (vs.vendor_id IS NOT NULL AND vs.status <> 'expired') DESC, v.name`)
}
