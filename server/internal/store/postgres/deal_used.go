package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Deals 4/8: "Did you use this deal?" (migration 202). The customer's
// answer is stored on the claim (confirmed_by_customer) next to, never in
// place of, the staff scan (status 'redeemed').

// ErrDealAsked means the coupon was already answered or closed.
var ErrDealAsked = errors.New("deal question already answered")

// PendingDealChecks lists userID's coupons that can be asked about on
// their own at now, newest first (at most limit): claimed in the last
// VisitFeedbackWindow, due by ask.DueAt, not asked yet, not void.
//
// When feedbackCard is true (the post-visit card is on), coupons whose
// visit gets that card are left to it, so the customer gets one prompt: a
// scanned coupon not yet answered or closed on the card, and a coupon that
// came with a booking (asked on the booking's card). With the card off,
// a booking's coupon is asked from the booking's start plus ask.Delay.
func (s *Store) PendingDealChecks(ctx context.Context, userID string, now time.Time, ask domain.DealUsedAsk, feedbackCard bool, limit int) ([]domain.PendingDealCheck, error) {
	if limit <= 0 {
		limit = 3
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT c.id, COALESCE(p.id, c.place_id), COALESCE(NULLIF(p.name, ''), ven.name, ''),
		       c.offer_label, c.claimed_at
		FROM claims c
		LEFT JOIN vendors ven ON ven.id = c.vendor_id
		LEFT JOIN places p ON p.id = c.place_id
		LEFT JOIN booking_offers bo ON bo.claim_id = c.id
		LEFT JOIN bookings b ON b.id = bo.booking_id
		WHERE c.traveller_id = $1
		  AND c.customer_asked_at IS NULL
		  AND c.status IN ('claimed', 'redeemed', 'expired')
		  AND c.claimed_at > $2::timestamptz - make_interval(secs => $3)
		  AND (
			-- A coupon of its own: from the claim's due time.
			(bo.booking_id IS NULL
			 AND GREATEST(c.claimed_at + make_interval(secs => $4),
			              LEAST(COALESCE(c.expires_at, c.claimed_at + make_interval(secs => $5)),
			                    c.claimed_at + make_interval(secs => $5))) <= $2
			 AND NOT ($6 AND c.status = 'redeemed' AND NOT EXISTS (
				SELECT 1 FROM post_visit_feedback f
				WHERE f.user_id = $1 AND f.visit_kind = 'claim' AND f.visit_ref = c.id)))
			OR
			-- A booking's coupon, only with the card off: after the visit.
			(bo.booking_id IS NOT NULL AND NOT $6
			 AND b.status IN ('confirmed', 'completed')
			 AND COALESCE(b.checked_in_at, b.start_at) + make_interval(secs => $4) <= $2)
		  )
		ORDER BY c.claimed_at DESC
		LIMIT $7`,
		userID, now, domain.VisitFeedbackWindow.Seconds(), ask.Delay.Seconds(), ask.MaxWait.Seconds(), feedbackCard, limit)
	if err != nil {
		return nil, wrapErr("PendingDealChecks: select from claims", err)
	}
	defer rows.Close()
	out := []domain.PendingDealCheck{}
	for rows.Next() {
		var p domain.PendingDealCheck
		if err := rows.Scan(&p.ClaimID, &p.PlaceID, &p.Name, &p.DealLabel, &p.ClaimedAt); err != nil {
			return nil, wrapErr("PendingDealChecks: read row", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AnswerDealUsed stores userID's answer for one of their coupons: used is
// true (used it), false (didn't) or nil (closed without answering). Only
// the first answer is kept: later ones get ErrDealAsked. ErrNotFound means
// it isn't a coupon of theirs that can be asked about. The coupon's status
// (and so the discount and the staff scan) is never touched.
func (s *Store) AnswerDealUsed(ctx context.Context, userID, claimID string, used *bool, now time.Time) (domain.Claim, error) {
	c, err := scanClaim(s.Pool.QueryRow(ctx, `
		WITH upd AS (
			UPDATE claims SET confirmed_by_customer = $3, customer_asked_at = $4
			WHERE id = $1 AND traveller_id = $2 AND customer_asked_at IS NULL AND status <> 'void'
			RETURNING *
		)
		SELECT `+claimCols+` FROM upd c`+claimJoins, claimID, userID, used, now))
	if !errors.Is(err, ErrNotFound) {
		return c, err
	}
	var asked bool
	qerr := s.Pool.QueryRow(ctx, `SELECT customer_asked_at IS NOT NULL FROM claims
		WHERE id = $1 AND traveller_id = $2`, claimID, userID).Scan(&asked)
	if qerr == nil && asked {
		return c, ErrDealAsked
	}
	return c, ErrNotFound
}

// ScannedVisits counts vendorID's coupons scanned (confirmed) by staff with
// redeemed_at in [from, to). This is the visit count that matters for the
// free period's visits and the vendor's numbers: a customer saying they
// used a deal (confirmed_by_customer) never counts here, and neither does
// a claim alone.
func (s *Store) ScannedVisits(ctx context.Context, vendorID string, from, to time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM claims
		WHERE vendor_id = $1 AND status = 'redeemed' AND redeemed_at >= $2 AND redeemed_at < $3`,
		vendorID, from, to).Scan(&n)
	return n, wrapErr("ScannedVisits: select from claims", err)
}

// DealUsedCounts counts vendorID's coupons claimed in [from, to) whose
// customer answered "Did you use this deal?" yes or no.
func (s *Store) DealUsedCounts(ctx context.Context, vendorID string, from, to time.Time) (domain.DealUsedCounts, error) {
	var c domain.DealUsedCounts
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE confirmed_by_customer),
			count(*) FILTER (WHERE confirmed_by_customer = false)
		FROM claims WHERE vendor_id = $1 AND claimed_at >= $2 AND claimed_at < $3`,
		vendorID, from, to).Scan(&c.UsedYes, &c.UsedNo)
	return c, wrapErr("DealUsedCounts: select from claims", err)
}

// VisitDealClaimID is the coupon a post-visit card's visit came with: the
// claim itself for a claim visit, the booking's deal coupon for a booking
// (empty when it had none).
func (s *Store) VisitDealClaimID(ctx context.Context, visitKind, visitRef string) (string, error) {
	switch visitKind {
	case domain.VisitKindClaim:
		return visitRef, nil
	case domain.VisitKindBooking:
		var id *string
		err := s.Pool.QueryRow(ctx, `SELECT claim_id FROM booking_offers WHERE booking_id = $1`, visitRef).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) || id == nil {
			return "", nil
		}
		return *id, wrapErr("VisitDealClaimID: select from booking_offers", err)
	}
	return "", nil
}
