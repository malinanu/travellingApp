package postgres

// Deals 8/8: loyalty cards (domain/loyalty.go).

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// LoyaltyProgram returns a vendor's loyalty card setup, ErrNotFound when it
// never set one up.
func (s *Store) LoyaltyProgram(ctx context.Context, vendorID string) (domain.LoyaltyProgram, error) {
	p := domain.LoyaltyProgram{VendorID: vendorID}
	err := s.Pool.QueryRow(ctx, `SELECT stamps_needed, reward, active, updated_at FROM loyalty_programs WHERE vendor_id = $1`,
		vendorID).Scan(&p.StampsNeeded, &p.Reward, &p.Active, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, wrapErr("LoyaltyProgram: select from loyalty_programs", err)
}

// SetLoyaltyProgram saves a vendor's loyalty card setup. The caller
// validates it.
func (s *Store) SetLoyaltyProgram(ctx context.Context, p domain.LoyaltyProgram) (domain.LoyaltyProgram, error) {
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO loyalty_programs (vendor_id, stamps_needed, reward, active, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (vendor_id) DO UPDATE SET stamps_needed = EXCLUDED.stamps_needed,
			reward = EXCLUDED.reward, active = EXCLUDED.active, updated_at = now()
		RETURNING updated_at`, p.VendorID, p.StampsNeeded, p.Reward, p.Active).Scan(&p.UpdatedAt)
	return p, wrapErr("SetLoyaltyProgram: insert into loyalty_programs", err)
}

const loyaltyCardCols = `id, vendor_id, traveller_id, stamps, stamps_needed, reward, status, started_at,
	last_stamp_at, completed_at, redeemed_at`

func scanLoyaltyCard(row pgx.Row) (domain.LoyaltyCard, error) {
	var c domain.LoyaltyCard
	err := row.Scan(&c.ID, &c.VendorID, &c.TravellerID, &c.Stamps, &c.StampsNeeded, &c.Reward, &c.Status,
		&c.StartedAt, &c.LastStampAt, &c.CompletedAt, &c.RedeemedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, wrapErr("scanLoyaltyCard: read row", err)
}

// OpenLoyaltyCard returns a traveller's card at a vendor that is still
// collecting or has its reward waiting, ErrNotFound when there is none.
func (s *Store) OpenLoyaltyCard(ctx context.Context, vendorID, travellerID string) (domain.LoyaltyCard, error) {
	return scanLoyaltyCard(s.Pool.QueryRow(ctx, `SELECT `+loyaltyCardCols+` FROM loyalty_cards
		WHERE vendor_id = $1 AND traveller_id = $2 AND status <> 'redeemed'`, vendorID, travellerID))
}

// IssueLoyaltyQR stores a new personal QR token (by its hash) for a
// traveller at a vendor, working until expiresAt, and retires (marks used)
// the traveller's earlier unused tokens there.
func (s *Store) IssueLoyaltyQR(ctx context.Context, tokenHash, travellerID, vendorID string, expiresAt time.Time) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("IssueLoyaltyQR: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE loyalty_qr_tokens SET used_at = now()
		WHERE traveller_id = $1 AND vendor_id = $2 AND used_at IS NULL`, travellerID, vendorID); err != nil {
		return wrapErr("IssueLoyaltyQR: update loyalty_qr_tokens", err)
	}
	// Old used and expired tokens aren't needed for anything.
	if _, err := tx.Exec(ctx, `DELETE FROM loyalty_qr_tokens WHERE expires_at < now() - interval '1 day'`); err != nil {
		return wrapErr("IssueLoyaltyQR: delete from loyalty_qr_tokens", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO loyalty_qr_tokens (token_hash, traveller_id, vendor_id, expires_at)
		VALUES ($1, $2, $3, $4)`, tokenHash, travellerID, vendorID, expiresAt); err != nil {
		return wrapErr("IssueLoyaltyQR: insert into loyalty_qr_tokens", err)
	}
	return wrapErr("IssueLoyaltyQR: commit", tx.Commit(ctx))
}

// Loyalty QR token checks (UseLoyaltyQR).
var (
	ErrLoyaltyQRUsed    = errors.New("loyalty qr already used")
	ErrLoyaltyQRExpired = errors.New("loyalty qr expired")
)

// UseLoyaltyQR uses up a personal QR token at now and returns whose it is
// and for which vendor: ErrNotFound for an unknown token, ErrLoyaltyQRUsed
// when it was already scanned or replaced by a newer one,
// ErrLoyaltyQRExpired once it ran out. Two scans at once use it once.
func (s *Store) UseLoyaltyQR(ctx context.Context, tokenHash string, now time.Time) (travellerID, vendorID string, err error) {
	err = s.Pool.QueryRow(ctx, `UPDATE loyalty_qr_tokens SET used_at = $2
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2
		RETURNING traveller_id, vendor_id`, tokenHash, now).Scan(&travellerID, &vendorID)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return travellerID, vendorID, wrapErr("UseLoyaltyQR: update loyalty_qr_tokens", err)
	}
	var used *time.Time
	var expires time.Time
	err = s.Pool.QueryRow(ctx, `SELECT traveller_id, vendor_id, used_at, expires_at FROM loyalty_qr_tokens WHERE token_hash = $1`,
		tokenHash).Scan(&travellerID, &vendorID, &used, &expires)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", "", ErrNotFound
	case err != nil:
		return "", "", err
	case used != nil:
		return travellerID, vendorID, ErrLoyaltyQRUsed
	default:
		return travellerID, vendorID, ErrLoyaltyQRExpired
	}
}

// LoyaltyScan is one staff scan of a traveller's loyalty card.
type LoyaltyScan struct {
	VendorID    string
	TravellerID string
	ScannedBy   string
	// Program is the vendor's setup, for a card that starts now.
	Program domain.LoyaltyProgram
	// Offered: the card is offered now (a stamp may be added). A waiting
	// reward can be given either way.
	Offered bool
	// Gap is the shortest time between two stamps.
	Gap time.Duration
	// SameVisit links the stamp to a coupon the traveller used this close
	// before it.
	SameVisit time.Duration
	Now       time.Time
	// NewCardID is the id a card that starts with this scan gets.
	NewCardID string
}

// ScanLoyalty applies a staff scan to the traveller's open card under a
// row lock, so two phones scanning at once can't add two stamps or give a
// reward twice: it gives a waiting reward, or adds a stamp (starting a card
// if needed) unless one was added inside Gap or the card isn't offered.
// It returns the result (domain.LoyaltyScan*), the card after the scan and
// the coupon claim of the same visit, if a stamp was added and there was
// one.
func (s *Store) ScanLoyalty(ctx context.Context, in LoyaltyScan) (string, domain.LoyaltyCard, *string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", domain.LoyaltyCard{}, nil, wrapErr("ScanLoyalty: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	// Serialises scans of one traveller's card at one vendor, including
	// the first one, before a card row exists to lock.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('loyalty:' || $1 || ':' || $2, 0))`,
		in.VendorID, in.TravellerID); err != nil {
		return "", domain.LoyaltyCard{}, nil, wrapErr("ScanLoyalty: select", err)
	}
	card, err := scanLoyaltyCard(tx.QueryRow(ctx, `SELECT `+loyaltyCardCols+` FROM loyalty_cards
		WHERE vendor_id = $1 AND traveller_id = $2 AND status <> 'redeemed' FOR UPDATE`, in.VendorID, in.TravellerID))
	var open *domain.LoyaltyCard
	switch {
	case err == nil:
		open = &card
	case !errors.Is(err, ErrNotFound):
		return "", domain.LoyaltyCard{}, nil, err
	}
	var lastStamp *time.Time
	if err := tx.QueryRow(ctx, `SELECT max(created_at) FROM loyalty_stamps WHERE vendor_id = $1 AND traveller_id = $2`,
		in.VendorID, in.TravellerID).Scan(&lastStamp); err != nil {
		return "", domain.LoyaltyCard{}, nil, wrapErr("ScanLoyalty: select from loyalty_stamps", err)
	}
	step := domain.LoyaltyScanStep(open, lastStamp, in.Offered, in.Gap, in.Now)
	switch step {
	case domain.LoyaltyScanRewardGiven:
		card, err = scanLoyaltyCard(tx.QueryRow(ctx, `UPDATE loyalty_cards
			SET status = 'redeemed', redeemed_at = $2, redeemed_by = $3
			WHERE id = $1 AND status = 'reward_ready' RETURNING `+loyaltyCardCols, card.ID, in.Now, in.ScannedBy))
		if err != nil {
			return "", domain.LoyaltyCard{}, nil, err
		}
		return step, card, nil, tx.Commit(ctx)
	case domain.LoyaltyScanPaused, domain.LoyaltyScanTooSoon:
		if open == nil {
			card = domain.LoyaltyCard{VendorID: in.VendorID, StampsNeeded: in.Program.StampsNeeded, Reward: in.Program.Reward,
				Status: domain.LoyaltyCollecting}
		}
		return step, card, nil, nil
	}

	if open == nil {
		card, err = scanLoyaltyCard(tx.QueryRow(ctx, `INSERT INTO loyalty_cards
			(id, vendor_id, traveller_id, stamps_needed, reward, started_at) VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING `+loyaltyCardCols, in.NewCardID, in.VendorID, in.TravellerID,
			in.Program.StampsNeeded, in.Program.Reward, in.Now))
		if err != nil {
			return "", domain.LoyaltyCard{}, nil, err
		}
		step = domain.LoyaltyScanStep(&card, lastStamp, true, in.Gap, in.Now)
	}
	// The coupon of the same visit: the traveller's latest staff-confirmed
	// coupon scan at this vendor inside SameVisit that no other stamp is
	// linked to.
	var visitClaim *string
	err = tx.QueryRow(ctx, `SELECT ds.claim_id FROM deal_scans ds JOIN claims c ON c.id = ds.claim_id
		WHERE ds.vendor_id = $1 AND ds.result = 'valid' AND c.traveller_id = $2
		  AND ds.created_at > $3 AND ds.created_at <= $4
		  AND NOT EXISTS (SELECT 1 FROM loyalty_stamps ls WHERE ls.visit_claim_id = ds.claim_id)
		ORDER BY ds.created_at DESC LIMIT 1`, in.VendorID, in.TravellerID, in.Now.Add(-in.SameVisit), in.Now).Scan(&visitClaim)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", domain.LoyaltyCard{}, nil, wrapErr("ScanLoyalty: select from deal_scans", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO loyalty_stamps (card_id, vendor_id, traveller_id, scanned_by, visit_claim_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, card.ID, in.VendorID, in.TravellerID, in.ScannedBy, visitClaim, in.Now); err != nil {
		return "", domain.LoyaltyCard{}, nil, wrapErr("ScanLoyalty: insert into loyalty_stamps", err)
	}
	card, err = scanLoyaltyCard(tx.QueryRow(ctx, `UPDATE loyalty_cards SET stamps = stamps + 1, last_stamp_at = $2,
			status = CASE WHEN stamps + 1 >= stamps_needed THEN 'reward_ready' ELSE status END,
			completed_at = CASE WHEN stamps + 1 >= stamps_needed THEN $2 ELSE completed_at END
		WHERE id = $1 RETURNING `+loyaltyCardCols, card.ID, in.Now))
	if err != nil {
		return "", domain.LoyaltyCard{}, nil, err
	}
	return step, card, visitClaim, tx.Commit(ctx)
}

// LoyaltyStats is what a vendor sees about its loyalty card.
type LoyaltyStats struct {
	// Holders are travellers with an open card; RewardsWaiting of them
	// have a full card.
	Holders        int `json:"holders"`
	RewardsWaiting int `json:"rewardsWaiting"`
	// This calendar month (Sri Lanka time).
	StampsThisMonth       int `json:"stampsThisMonth"`
	RewardsGivenThisMonth int `json:"rewardsGivenThisMonth"`
	StampsWithCouponMonth int `json:"stampsWithCouponThisMonth"`
	// AwayCounts: open cards by stamps still needed (0 = reward waiting).
	AwayCounts map[int]int `json:"-"`
}

// LoyaltyStatsFor counts a vendor's loyalty cards and this month's stamps
// and rewards from monthStart.
func (s *Store) LoyaltyStatsFor(ctx context.Context, vendorID string, monthStart time.Time) (LoyaltyStats, error) {
	st := LoyaltyStats{AwayCounts: map[int]int{}}
	rows, err := s.Pool.Query(ctx, `SELECT GREATEST(stamps_needed - stamps, 0), count(*) FROM loyalty_cards
		WHERE vendor_id = $1 AND status <> 'redeemed' GROUP BY 1`, vendorID)
	if err != nil {
		return st, wrapErr("LoyaltyStatsFor: select from loyalty_cards", err)
	}
	for rows.Next() {
		var away, n int
		if err := rows.Scan(&away, &n); err != nil {
			rows.Close()
			return st, wrapErr("LoyaltyStatsFor: read row", err)
		}
		st.AwayCounts[away] = n
		st.Holders += n
		if away == 0 {
			st.RewardsWaiting += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, wrapErr("LoyaltyStatsFor: read rows", err)
	}
	err = s.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM loyalty_stamps WHERE vendor_id = $1 AND created_at >= $2),
		(SELECT count(*) FROM loyalty_stamps WHERE vendor_id = $1 AND created_at >= $2 AND visit_claim_id IS NOT NULL),
		(SELECT count(*) FROM loyalty_cards WHERE vendor_id = $1 AND redeemed_at >= $2)`,
		vendorID, monthStart).Scan(&st.StampsThisMonth, &st.StampsWithCouponMonth, &st.RewardsGivenThisMonth)
	return st, wrapErr("LoyaltyStatsFor: select", err)
}
