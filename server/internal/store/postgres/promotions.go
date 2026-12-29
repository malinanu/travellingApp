package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// PurchaseVendorBoost is a one-off payment for a profile boost.
const PurchaseVendorBoost = "vendor_boost"

// Boost statuses.
const (
	BoostPendingPayment = "pending_payment"
	BoostActive         = "active"
	BoostEnded          = "ended"
)

// Promotion credit kinds: what an included promotion was spent on.
const (
	CreditBoost    = "boost"
	CreditCampaign = "campaign"
)

var (
	// ErrNoIncludedPromotions means the vendor's package includes none.
	ErrNoIncludedPromotions = errors.New("package includes no promotions")
	// ErrPromotionLimit means this month's included promotions are used up.
	ErrPromotionLimit = errors.New("included promotions used up this month")
	// ErrCampaignNotPayable means the campaign isn't this vendor's, isn't
	// waiting for payment, or was already paid.
	ErrCampaignNotPayable = errors.New("campaign is not waiting for payment")
	// ErrCampaignTooLarge means the campaign buys more impressions than an
	// included promotion covers.
	ErrCampaignTooLarge = errors.New("campaign is larger than an included promotion covers")
)

// VendorBoost puts a vendor's place first among sponsored places for a
// number of days. A paid boost waits for payment; an included one starts
// straight away, or when the vendor's current boost ends.
type VendorBoost struct {
	ID         string     `json:"id"`
	VendorID   string     `json:"vendorId"`
	Source     string     `json:"source"`
	Status     string     `json:"status"`
	Days       int        `json:"days"`
	StartsAt   *time.Time `json:"startsAt,omitempty"`
	EndsAt     *time.Time `json:"endsAt,omitempty"`
	PurchaseID string     `json:"-"`
	CreatedAt  time.Time  `json:"createdAt"`
}

const boostCols = `id, vendor_id, source, status, days, starts_at, ends_at, purchase_id, created_at`

func scanBoost(row pgx.Row) (VendorBoost, error) {
	var b VendorBoost
	err := row.Scan(&b.ID, &b.VendorID, &b.Source, &b.Status, &b.Days, &b.StartsAt, &b.EndsAt, &b.PurchaseID, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, wrapErr("scanBoost: read row", err)
}

// lockPromotions serialises a vendor's promotion spending and returns how
// many included promotions they used since monthStart. limit -1 is
// unlimited, 0 none.
func lockPromotions(ctx context.Context, tx pgx.Tx, vendorID string, limit int, monthStart time.Time) error {
	if limit == 0 {
		return ErrNoIncludedPromotions
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('promo_credit:' || $1))`, vendorID); err != nil {
		return wrapErr("lockPromotions: select", err)
	}
	var used int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM vendor_promotion_credits WHERE vendor_id=$1 AND used_at >= $2`,
		vendorID, monthStart).Scan(&used); err != nil {
		return wrapErr("lockPromotions: select from vendor_promotion_credits", err)
	}
	if limit > 0 && used >= limit {
		return ErrPromotionLimit
	}
	return nil
}

// boostStart is when a new boost for the vendor starts: now, or when their
// last active boost ends, so boosts queue up instead of overlapping.
const boostStartSQL = `greatest(now(), coalesce((SELECT max(ends_at) FROM vendor_boosts WHERE vendor_id=$1 AND status='active'), now()))`

// UseIncludedBoost spends one of this month's included promotions on a
// boost of days days, atomically with the allowance check.
func (s *Store) UseIncludedBoost(ctx context.Context, boostID, creditID, vendorID, actor string, days, limit int, monthStart time.Time) (VendorBoost, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return VendorBoost{}, wrapErr("UseIncludedBoost: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := lockPromotions(ctx, tx, vendorID, limit, monthStart); err != nil {
		return VendorBoost{}, err
	}
	b, err := scanBoost(tx.QueryRow(ctx, `
		INSERT INTO vendor_boosts (id, vendor_id, source, status, days, starts_at, ends_at, created_by)
		SELECT $2, $1, 'included', 'active', $3::int, st, st + make_interval(days => $3::int), $4
		FROM (SELECT `+boostStartSQL+` AS st) q
		RETURNING `+boostCols, vendorID, boostID, days, actor))
	if err != nil {
		return VendorBoost{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO vendor_promotion_credits (id, vendor_id, kind, subject_id) VALUES ($1,$2,$3,$4)`,
		creditID, vendorID, CreditBoost, b.ID); err != nil {
		return VendorBoost{}, wrapErr("UseIncludedBoost: insert into vendor_promotion_credits", err)
	}
	return b, tx.Commit(ctx)
}

// CreatePendingBoost records a paid boost waiting for its payment.
func (s *Store) CreatePendingBoost(ctx context.Context, boostID, vendorID, actor string, days int) (VendorBoost, error) {
	return scanBoost(s.Pool.QueryRow(ctx, `
		INSERT INTO vendor_boosts (id, vendor_id, source, status, days, created_by)
		VALUES ($1, $2, 'paid', 'pending_payment', $3, $4)
		RETURNING `+boostCols, boostID, vendorID, days, actor))
}

// SetBoostPurchase links a pending boost to its checkout.
func (s *Store) SetBoostPurchase(ctx context.Context, boostID, purchaseID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendor_boosts SET purchase_id=$2, updated_at=now() WHERE id=$1 AND status='pending_payment'`,
		boostID, purchaseID)
	return wrapErr("SetBoostPurchase: update vendor_boosts", err)
}

// activatePaidBoost starts a paid boost once its payment lands.
func activatePaidBoost(ctx context.Context, tx pgx.Tx, boostID, purchaseID string) error {
	var vendorID string
	err := tx.QueryRow(ctx, `SELECT vendor_id FROM vendor_boosts WHERE id=$1 AND status='pending_payment' FOR UPDATE`, boostID).Scan(&vendorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already active, or not a boost we know
	}
	if err != nil {
		return wrapErr("activatePaidBoost: select from vendor_boosts", err)
	}
	// Take the vendor's promotion lock (as UseIncludedBoost does) before
	// working out the start: two boosts paid at the same moment would
	// otherwise both read the same last end and run side by side, so the
	// vendor would pay for 14 days and get 7.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('promo_credit:' || $1))`, vendorID); err != nil {
		return wrapErr("activatePaidBoost: select", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE vendor_boosts b SET status='active', starts_at=q.st, ends_at=q.st + make_interval(days => b.days),
			purchase_id=$3, updated_at=now()
		FROM (SELECT `+boostStartSQL+` AS st) q
		WHERE b.id=$2`, vendorID, boostID, purchaseID)
	return wrapErr("activatePaidBoost: exec", err)
}

// UseIncludedCampaign spends one of this month's included promotions to
// pay for an ad campaign that is waiting for payment, if it buys no more
// than maxImpressions. The campaign is then scheduled like a paid one.
func (s *Store) UseIncludedCampaign(ctx context.Context, creditID, vendorID, campaignID string, maxImpressions, limit int, monthStart time.Time) error {
	if maxImpressions <= 0 {
		return ErrCampaignTooLarge
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("UseIncludedCampaign: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := lockPromotions(ctx, tx, vendorID, limit, monthStart); err != nil {
		return err
	}
	var impressions int
	err = tx.QueryRow(ctx, `SELECT total_impressions FROM ad_campaigns
		WHERE id=$1 AND advertiser_vendor_id=$2 AND status='pending_payment' AND paid_at IS NULL FOR UPDATE`,
		campaignID, vendorID).Scan(&impressions)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCampaignNotPayable
	}
	if err != nil {
		return wrapErr("UseIncludedCampaign: select from ad_campaigns", err)
	}
	if impressions > maxImpressions {
		return ErrCampaignTooLarge
	}
	if _, err := tx.Exec(ctx, `UPDATE ad_campaigns SET paid_at=now(), payment_ref=$2, status='scheduled', updated_at=now()
		WHERE id=$1`, campaignID, "credit:"+creditID); err != nil {
		return wrapErr("UseIncludedCampaign: update ad_campaigns", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO vendor_promotion_credits (id, vendor_id, kind, subject_id) VALUES ($1,$2,$3,$4)`,
		creditID, vendorID, CreditCampaign, campaignID); err != nil {
		return wrapErr("UseIncludedCampaign: insert into vendor_promotion_credits", err)
	}
	return wrapErr("UseIncludedCampaign: commit", tx.Commit(ctx))
}

// PromotionCreditsUsedSince counts the included promotions the vendor
// spent since since.
func (s *Store) PromotionCreditsUsedSince(ctx context.Context, vendorID string, since time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM vendor_promotion_credits WHERE vendor_id=$1 AND used_at >= $2`,
		vendorID, since).Scan(&n)
	return n, wrapErr("PromotionCreditsUsedSince: select from vendor_promotion_credits", err)
}

// BoostedUntil is when the vendor's last active boost ends, or nil when
// their place isn't boosted now.
func (s *Store) BoostedUntil(ctx context.Context, vendorID string) (*time.Time, error) {
	var until *time.Time
	err := s.Pool.QueryRow(ctx, `
		SELECT max(ends_at) FROM vendor_boosts
		WHERE vendor_id=$1 AND status='active' AND ends_at > now()
		  AND EXISTS (SELECT 1 FROM vendor_boosts b2 WHERE b2.vendor_id=$1 AND b2.status='active'
		              AND b2.starts_at <= now() AND b2.ends_at > now())`, vendorID).Scan(&until)
	return until, wrapErr("BoostedUntil: select from vendor_boosts", err)
}

// EndExpiredBoosts ends the boosts whose time is up and returns the
// vendors whose place should be refreshed.
func (s *Store) EndExpiredBoosts(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		UPDATE vendor_boosts SET status='ended', updated_at=now()
		WHERE status='active' AND ends_at <= $1
		RETURNING vendor_id`, now)
	if err != nil {
		return nil, wrapErr("EndExpiredBoosts: update vendor_boosts", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("EndExpiredBoosts: read row", err)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// BoostByID reads one boost.
func (s *Store) BoostByID(ctx context.Context, id string) (VendorBoost, error) {
	return scanBoost(s.Pool.QueryRow(ctx, `SELECT `+boostCols+` FROM vendor_boosts WHERE id=$1`, id))
}
