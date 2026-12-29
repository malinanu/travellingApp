package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// BookingOffer is the reserve-to-unlock link between a booking and the
// offer it was made for. ClaimID is set once the booking is confirmed and
// the deal's claim code has been issued.
type BookingOffer struct {
	BookingID string
	OfferID   string
	ClaimID   *string
}

// LinkBookingOffer records that bookingID was made to unlock offerID.
// Linking the same booking again is a no-op.
func (s *Store) LinkBookingOffer(ctx context.Context, bookingID, offerID string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO booking_offers (booking_id, offer_id) VALUES ($1, $2)
		ON CONFLICT (booking_id) DO NOTHING`, bookingID, offerID)
	return wrapErr("LinkBookingOffer: insert into booking_offers", err)
}

// BookingOfferByBooking returns the offer link for one booking, or
// ErrNotFound when the booking wasn't made for a deal.
func (s *Store) BookingOfferByBooking(ctx context.Context, bookingID string) (BookingOffer, error) {
	var bo BookingOffer
	err := s.Pool.QueryRow(ctx,
		`SELECT booking_id, offer_id, claim_id FROM booking_offers WHERE booking_id=$1`, bookingID).
		Scan(&bo.BookingID, &bo.OfferID, &bo.ClaimID)
	if errors.Is(err, pgx.ErrNoRows) {
		return bo, ErrNotFound
	}
	return bo, wrapErr("BookingOfferByBooking: select from booking_offers", err)
}

// BookingOffersByBookings returns the offer links for the given bookings,
// keyed by booking id. Bookings without a link are left out.
func (s *Store) BookingOffersByBookings(ctx context.Context, bookingIDs []string) (map[string]BookingOffer, error) {
	out := map[string]BookingOffer{}
	if len(bookingIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT booking_id, offer_id, claim_id FROM booking_offers WHERE booking_id = ANY($1)`, bookingIDs)
	if err != nil {
		return nil, wrapErr("BookingOffersByBookings: select from booking_offers", err)
	}
	defer rows.Close()
	for rows.Next() {
		var bo BookingOffer
		if err := rows.Scan(&bo.BookingID, &bo.OfferID, &bo.ClaimID); err != nil {
			return nil, wrapErr("BookingOffersByBookings: read row", err)
		}
		out[bo.BookingID] = bo
	}
	return out, rows.Err()
}

// ClaimByID returns one claim.
func (s *Store) ClaimByID(ctx context.Context, id string) (domain.Claim, error) {
	return scanClaim(s.Pool.QueryRow(ctx, `SELECT `+claimCols+claimFrom+`WHERE c.id=$1`, id))
}

// IssueBookingDealClaim issues the claim for a booking made to unlock a
// deal, exactly once. It locks the booking's offer link, returns the
// already-issued claim if there is one, and otherwise inserts newClaim and
// records it on the link, all in one transaction, so two confirmations
// racing each other (the payment notify and a status poll, say) can't issue
// two codes. It returns ErrNotFound when the booking has no offer link.
func (s *Store) IssueBookingDealClaim(ctx context.Context, bookingID string, newClaim domain.Claim) (domain.Claim, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.Claim{}, wrapErr("IssueBookingDealClaim: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	var claimID *string
	err = tx.QueryRow(ctx,
		`SELECT claim_id FROM booking_offers WHERE booking_id=$1 FOR UPDATE`, bookingID).Scan(&claimID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Claim{}, ErrNotFound
	}
	if err != nil {
		return domain.Claim{}, wrapErr("IssueBookingDealClaim: select from booking_offers", err)
	}
	if claimID != nil {
		c, err := scanClaim(tx.QueryRow(ctx, `SELECT `+claimCols+claimFrom+`WHERE c.id=$1`, *claimID))
		if err != nil {
			return domain.Claim{}, err
		}
		return c, tx.Commit(ctx)
	}
	c := newClaim
	if _, err := tx.Exec(ctx, insertClaimSQL, insertClaimArgs(c)...); err != nil {
		return domain.Claim{}, wrapErr("IssueBookingDealClaim: exec", err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE booking_offers SET claim_id=$2 WHERE booking_id=$1`, bookingID, c.ID); err != nil {
		return domain.Claim{}, wrapErr("IssueBookingDealClaim: update booking_offers", err)
	}
	return c, tx.Commit(ctx)
}

// BookingStatusForClaim returns the status of the booking a claim was
// issued for, or ErrNotFound when the claim didn't come from a booking.
func (s *Store) BookingStatusForClaim(ctx context.Context, claimID string) (domain.BookingStatus, error) {
	var st domain.BookingStatus
	err := s.Pool.QueryRow(ctx, `
		SELECT b.status FROM booking_offers bo JOIN bookings b ON b.id = bo.booking_id
		WHERE bo.claim_id=$1`, claimID).Scan(&st)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, wrapErr("BookingStatusForClaim: select from booking_offers", err)
}

// DeadBookingClaimIDs returns which of a traveller's claims came from a
// booking that no longer stands (cancelled, expired or a no-show), so the
// app stops showing their codes.
func (s *Store) DeadBookingClaimIDs(ctx context.Context, travellerID string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT bo.claim_id FROM booking_offers bo JOIN bookings b ON b.id = bo.booking_id
		WHERE b.traveller_id=$1 AND bo.claim_id IS NOT NULL
		  AND b.status IN ('cancelled', 'expired', 'no_show')`, travellerID)
	if err != nil {
		return nil, wrapErr("DeadBookingClaimIDs: select from booking_offers", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("DeadBookingClaimIDs: read row", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// BookingDealOpen reports whether a booking in status st still carries its
// deal: a confirmed or completed booking does, anything else doesn't.
func BookingDealOpen(st domain.BookingStatus) bool {
	return st == domain.BookingConfirmed || st == domain.BookingCompleted
}
