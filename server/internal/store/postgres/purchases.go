package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Purchase purposes.
const (
	PurchaseAdCampaign = "ad_campaign"
	PurchaseContent    = "content"
)

// Purchase is a one-off payment for something that isn't a booking: an ad
// campaign, or unlocking paid content. Its id is the gateway order id.
type Purchase struct {
	ID               string            `json:"id"`
	UserID           string            `json:"userId"`
	Purpose          string            `json:"purpose"`
	SubjectID        string            `json:"subjectId"`
	Description      string            `json:"description"`
	Gateway          string            `json:"gateway"`
	AmountMinor      int64             `json:"amountMinor"`
	Currency         string            `json:"currency"`
	Status           string            `json:"status"`
	GatewayPaymentID string            `json:"-"`
	CheckoutURL      string            `json:"-"`
	CheckoutFields   map[string]string `json:"-"`
	CheckoutMethod   string            `json:"-"`
	PaidAt           *time.Time        `json:"paidAt,omitempty"`
	CreatedAt        time.Time         `json:"createdAt"`
}

func (s *Store) CreatePurchase(ctx context.Context, p Purchase) error {
	fields, err := json.Marshal(p.CheckoutFields)
	if err != nil {
		return wrapErr("CreatePurchase: encode json", err)
	}
	if p.CheckoutMethod == "" {
		p.CheckoutMethod = "POST"
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO purchases (id, user_id, purpose, subject_id, description, gateway, amount_minor, currency,
			checkout_url, checkout_fields, checkout_method)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		p.ID, p.UserID, p.Purpose, p.SubjectID, p.Description, p.Gateway, p.AmountMinor, p.Currency,
		p.CheckoutURL, fields, p.CheckoutMethod)
	return wrapErr("CreatePurchase: insert into purchases", err)
}

const purchaseCols = `id, user_id, purpose, subject_id, description, gateway, amount_minor, currency, status,
	gateway_payment_id, checkout_url, checkout_fields, checkout_method, paid_at, created_at`

func scanPurchase(row pgx.Row) (Purchase, error) {
	var p Purchase
	var fields []byte
	var userID *string
	err := row.Scan(&p.ID, &userID, &p.Purpose, &p.SubjectID, &p.Description, &p.Gateway, &p.AmountMinor, &p.Currency, &p.Status,
		&p.GatewayPaymentID, &p.CheckoutURL, &fields, &p.CheckoutMethod, &p.PaidAt, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, wrapErr("scanPurchase: read row", err)
	}
	if userID != nil {
		p.UserID = *userID
	}
	_ = json.Unmarshal(fields, &p.CheckoutFields)
	return p, nil
}

func (s *Store) PurchaseByID(ctx context.Context, id string) (Purchase, error) {
	return scanPurchase(s.Pool.QueryRow(ctx, `SELECT `+purchaseCols+` FROM purchases WHERE id=$1`, id))
}

// HasPaidPurchase reports whether the user has paid for this subject.
func (s *Store) HasPaidPurchase(ctx context.Context, userID, purpose, subjectID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM purchases WHERE user_id=$1 AND purpose=$2 AND subject_id=$3 AND status='paid')`,
		userID, purpose, subjectID).Scan(&ok)
	return ok, wrapErr("HasPaidPurchase: select", err)
}

// PurchaseEvent is a verified gateway notification about a purchase.
type PurchaseEvent struct {
	Gateway          string
	OrderID          string
	GatewayPaymentID string
	Status           string // payments.EventStatus values
	AmountMinor      int64
	Currency         string
}

// PurchaseOutcome is what applying a notification did.
type PurchaseOutcome struct {
	Purchase  Purchase
	NewlyPaid bool
	Problem   string
}

// ApplyPurchaseEvent records a gateway notification for a purchase, once.
// A success only counts when the amount and currency match what was
// charged; it then marks the purchase paid and delivers what was bought in
// the same transaction (the ad campaign is paid and scheduled). A failure
// or cancellation marks a still-open purchase failed.
func (s *Store) ApplyPurchaseEvent(ctx context.Context, ev PurchaseEvent) (PurchaseOutcome, error) {
	var out PurchaseOutcome
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return out, wrapErr("ApplyPurchaseEvent: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	p, err := scanPurchase(tx.QueryRow(ctx, `SELECT `+purchaseCols+` FROM purchases WHERE id=$1 AND gateway=$2 FOR UPDATE`, ev.OrderID, ev.Gateway))
	if err != nil {
		return out, err
	}
	out.Purchase = p
	switch ev.Status {
	case "succeeded":
		if p.Status == "paid" {
			return out, nil // already applied
		}
		if ev.AmountMinor != p.AmountMinor || ev.Currency != p.Currency {
			out.Problem = "amount or currency does not match the purchase"
			return out, ErrPaymentMismatch
		}
		if _, err := tx.Exec(ctx, `UPDATE purchases SET status='paid', gateway_payment_id=$2, paid_at=now(), updated_at=now() WHERE id=$1`,
			p.ID, ev.GatewayPaymentID); err != nil {
			return out, wrapErr("ApplyPurchaseEvent: update purchases", err)
		}
		switch p.Purpose {
		case PurchaseAdCampaign:
			if _, err := tx.Exec(ctx, `UPDATE ad_campaigns SET paid_at=now(), payment_ref=$2,
				status = CASE WHEN status='pending_payment' THEN 'scheduled' ELSE status END, updated_at=now()
				WHERE id=$1 AND paid_at IS NULL`, p.SubjectID, "purchase:"+p.ID); err != nil {
				return out, wrapErr("ApplyPurchaseEvent: update ad_campaigns", err)
			}
		case PurchaseVendorBoost:
			if err := activatePaidBoost(ctx, tx, p.SubjectID, p.ID); err != nil {
				return out, err
			}
		case PurchaseContent:
			if _, err := tx.Exec(ctx, `INSERT INTO content_unlocks (user_id, content_id, purchase_id) VALUES ($1,$2,$3)
				ON CONFLICT (user_id, content_id) DO NOTHING`, p.UserID, p.SubjectID, p.ID); err != nil {
				return out, wrapErr("ApplyPurchaseEvent: insert into content_unlocks", err)
			}
		}
		out.NewlyPaid = true
		out.Purchase.Status = "paid"
	case "failed", "cancelled":
		if p.Status == "created" {
			if _, err := tx.Exec(ctx, `UPDATE purchases SET status='failed', updated_at=now() WHERE id=$1`, p.ID); err != nil {
				return out, wrapErr("ApplyPurchaseEvent: update purchases", err)
			}
			out.Purchase.Status = "failed"
		}
	case "chargeback":
		if p.Status == "paid" {
			if _, err := tx.Exec(ctx, `UPDATE purchases SET status='refunded', updated_at=now() WHERE id=$1`, p.ID); err != nil {
				return out, wrapErr("ApplyPurchaseEvent: update purchases", err)
			}
			out.Purchase.Status = "refunded"
			out.Problem = "chargeback on a paid purchase"
		}
	}
	return out, tx.Commit(ctx)
}
