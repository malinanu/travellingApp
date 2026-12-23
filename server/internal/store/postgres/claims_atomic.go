package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

var (
	// ErrClaimRedeemed means the traveller already used a deal at this place.
	ErrClaimRedeemed = errors.New("offer already redeemed at this place")
	// ErrOfferLimitReached means the offer has handed out all its codes.
	ErrOfferLimitReached = errors.New("offer has reached its claim limit")
)

// ClaimOnce issues c unless the traveller already holds a claim at that
// place, all in one transaction so a double tap or parallel requests can't
// hand out two codes, and an offer can't go past its claim limit.
//
// Two locks make it safe: a transaction advisory lock per traveller+place
// serialises claims at one place, and a row lock on the offer serialises
// the claim count against offerLimit (ignored when <= 0 or c.OfferID is nil).
//
// It returns the claim and true when it inserted c. When the traveller
// already holds an unredeemed claim there, it returns that claim and false.
// A unique violation (a code collision) is returned as is, so the caller
// can retry with a fresh code.
func (s *Store) ClaimOnce(ctx context.Context, c domain.Claim, offerLimit int) (domain.Claim, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.Claim{}, false, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('claim:' || $1 || ':' || $2, 0))`,
		c.TravellerID, c.PlaceID); err != nil {
		return domain.Claim{}, false, err
	}

	existing, err := scanClaim(tx.QueryRow(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 AND c.place_id=$2 ORDER BY c.claimed_at DESC LIMIT 1`,
		c.TravellerID, c.PlaceID))
	switch {
	case err == nil && existing.Status == domain.ClaimClaimed:
		return existing, false, tx.Commit(ctx)
	case err == nil && existing.Status == domain.ClaimRedeemed:
		return domain.Claim{}, false, ErrClaimRedeemed
	case err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, pgx.ErrNoRows):
		return domain.Claim{}, false, err
	}

	if c.OfferID != nil && offerLimit > 0 {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM offers WHERE id=$1 FOR UPDATE`, *c.OfferID); err != nil {
			return domain.Claim{}, false, err
		}
		var n int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM claims WHERE offer_id=$1`, *c.OfferID).Scan(&n); err != nil {
			return domain.Claim{}, false, err
		}
		if n >= offerLimit {
			return domain.Claim{}, false, ErrOfferLimitReached
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO claims (id, code, place_id, offer_id, offer_label, offer_value, vendor_id, traveller_id, status, claimed_at, redeemed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		c.ID, c.Code, c.PlaceID, c.OfferID, c.OfferLabel, c.OfferValue, c.VendorID, c.TravellerID,
		c.Status, c.ClaimedAt, c.RedeemedAt); err != nil {
		return domain.Claim{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Claim{}, false, err
	}
	return c, true, nil
}
