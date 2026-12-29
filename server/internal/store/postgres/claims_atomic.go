package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

var (
	// ErrClaimRedeemed means the traveller already used a deal at this place.
	ErrClaimRedeemed = errors.New("offer already redeemed at this place")
	// ErrOfferLimitReached means the offer has handed out all its codes.
	ErrOfferLimitReached = errors.New("offer has reached its claim limit")
)

// ClaimOnce issues c unless the traveller already holds a coupon for it,
// all in one transaction so a double tap or parallel requests can't hand
// out two codes, and a deal can't go past its coupon limit.
//
// For a claim of a known deal (c.OfferID set) it's one coupon per traveller
// per deal: an open coupon for that deal is returned as is, a used one
// refuses with ErrClaimRedeemed, and an expired unused one lets the
// traveller claim again. A claim with no deal keeps the older rule of one
// coupon per traveller per place.
//
// Two locks make it safe: a transaction advisory lock per traveller+place
// serialises one traveller's claims there, and a row lock on the offer
// serialises the coupon count against offerLimit (ignored when <= 0 or
// c.OfferID is nil). The count is the deal's coupons in use (claimed and
// not expired, or redeemed); with c.PeriodStart set only that day's window
// is counted (a per-day limit).
//
// It returns the claim and true when it inserted c. When the traveller
// already holds an open coupon, it returns that claim and false. A unique
// violation (a code collision) is returned as is, so the caller can retry
// with a fresh code.
func (s *Store) ClaimOnce(ctx context.Context, c domain.Claim, offerLimit int) (domain.Claim, bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.Claim{}, false, wrapErr("ClaimOnce: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('claim:' || $1 || ':' || $2, 0))`,
		c.TravellerID, c.PlaceID); err != nil {
		return domain.Claim{}, false, wrapErr("ClaimOnce: select", err)
	}

	if c.OfferID != nil {
		_, err := scanClaim(tx.QueryRow(ctx,
			`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 AND c.offer_id=$2 AND c.status='redeemed' LIMIT 1`,
			c.TravellerID, *c.OfferID))
		switch {
		case err == nil:
			return domain.Claim{}, false, ErrClaimRedeemed
		case !errors.Is(err, ErrNotFound):
			return domain.Claim{}, false, err
		}
		open, err := scanClaim(tx.QueryRow(ctx,
			`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 AND c.offer_id=$2 AND c.status='claimed'
			   AND (c.expires_at IS NULL OR c.expires_at > $3)
			 ORDER BY c.claimed_at DESC LIMIT 1`,
			c.TravellerID, *c.OfferID, c.ClaimedAt))
		switch {
		case err == nil:
			return open, false, tx.Commit(ctx)
		case !errors.Is(err, ErrNotFound):
			return domain.Claim{}, false, err
		}
	} else {
		existing, err := scanClaim(tx.QueryRow(ctx,
			`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 AND c.place_id=$2 AND c.status IN ('claimed','redeemed') ORDER BY c.claimed_at DESC LIMIT 1`,
			c.TravellerID, c.PlaceID))
		switch {
		case err == nil && existing.Status == domain.ClaimClaimed &&
			(existing.ExpiresAt == nil || existing.ExpiresAt.After(c.ClaimedAt)):
			return existing, false, tx.Commit(ctx)
		case err == nil && existing.Status == domain.ClaimRedeemed:
			return domain.Claim{}, false, ErrClaimRedeemed
		case err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, pgx.ErrNoRows):
			return domain.Claim{}, false, err
		}
	}

	if c.OfferID != nil && offerLimit > 0 {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM offers WHERE id=$1 FOR UPDATE`, *c.OfferID); err != nil {
			return domain.Claim{}, false, wrapErr("ClaimOnce: select from offers", err)
		}
		var n int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM claims
			WHERE offer_id=$1 AND `+couponInUse+`
			  AND ($3::timestamptz IS NULL OR period_start = $3)`,
			*c.OfferID, c.ClaimedAt, c.PeriodStart).Scan(&n); err != nil {
			return domain.Claim{}, false, wrapErr("ClaimOnce: query row", err)
		}
		if n >= offerLimit {
			return domain.Claim{}, false, ErrOfferLimitReached
		}
	}

	if _, err := tx.Exec(ctx, insertClaimSQL, insertClaimArgs(c)...); err != nil {
		return domain.Claim{}, false, wrapErr("ClaimOnce: exec", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Claim{}, false, wrapErr("ClaimOnce: commit", err)
	}
	return c, true, nil
}

// couponInUse is the WHERE clause for a coupon that takes one from its
// deal's limit at $2: used, or claimed and not yet expired. An expired
// unused coupon goes back to the deal.
const couponInUse = `(status = 'redeemed' OR (status = 'claimed' AND (expires_at IS NULL OR expires_at > $2)))`

// FillCouponsLeft sets CouponsLeft on each offer with a coupon limit: the
// limit less the coupons in use now (for a per-day limit, in the current
// day's window; outside it the next window starts with the full limit).
func (s *Store) FillCouponsLeft(ctx context.Context, offers []domain.Offer, now time.Time) error {
	var ids []string
	var periods []*time.Time
	idx := map[string]int{}
	for i := range offers {
		o := &offers[i]
		o.CouponsLeft = nil
		if o.Limit <= 0 {
			continue
		}
		left := o.Limit
		o.CouponsLeft = &left
		period := o.CouponPeriodStart(now)
		if o.LimitPer == domain.LimitPerDay && period == nil {
			continue // outside today's window: the next one starts full
		}
		idx[o.ID] = i
		ids = append(ids, o.ID)
		periods = append(periods, period)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, count(c.id)
		FROM unnest($1::text[], $3::timestamptz[]) AS t(id, ps)
		LEFT JOIN claims c ON c.offer_id = t.id
		  AND (t.ps IS NULL OR c.period_start = t.ps)
		  AND (c.status = 'redeemed' OR (c.status = 'claimed' AND (c.expires_at IS NULL OR c.expires_at > $2)))
		GROUP BY t.id`, ids, now, periods)
	if err != nil {
		return wrapErr("FillCouponsLeft: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return wrapErr("FillCouponsLeft: read row", err)
		}
		if i, ok := idx[id]; ok {
			left := max(offers[i].Limit-n, 0)
			offers[i].CouponsLeft = &left
		}
	}
	return wrapErr("FillCouponsLeft: read rows", rows.Err())
}

// ExpireCoupons marks unused coupons expired once their window has ended
// (expires_at passed), and unused coupons of deals that have ended. Codes
// that came with a booking are left alone: they last while the booking
// does. It returns how many it expired.
func (s *Store) ExpireCoupons(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE claims SET status = 'expired'
		WHERE status = 'claimed' AND expires_at IS NOT NULL AND expires_at <= $1`, now)
	if err != nil {
		return 0, wrapErr("ExpireCoupons: update claims", err)
	}
	n := tag.RowsAffected()
	tag, err = s.Pool.Exec(ctx, `
		UPDATE claims c SET status = 'expired'
		FROM offers o
		WHERE c.offer_id = o.id AND c.status = 'claimed' AND o.status = 'ended'
		  AND NOT EXISTS (SELECT 1 FROM booking_offers b WHERE b.claim_id = c.id)`)
	if err != nil {
		return n, wrapErr("ExpireCoupons: update claims", err)
	}
	return n + tag.RowsAffected(), nil
}
