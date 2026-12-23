package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// Reserve-to-unlock deals.
//
// A vendor can mark an offer "reservation required" and link it to one of
// their bookable services (Offer.ServiceID). Such a deal can't be claimed
// directly: the traveller books the linked service with the offer's id
// (POST /bookings {offerId}), optionally at a time inside the offer's
// starts_at/ends_at window, and the deal's claim code is issued once the
// booking is confirmed (at once for a free booking, on payment for a paid
// one). The code comes back on the booking as "deal". If the booking is
// later cancelled, expires or is marked a no-show, the code stops working.

// bookingDeal is the deal a booking unlocks, as the traveller sees it on the
// booking. Code and ClaimStatus are only set once the booking is confirmed.
type bookingDeal struct {
	OfferID     string             `json:"offerId"`
	Title       string             `json:"title"`
	Value       string             `json:"value"`
	Terms       string             `json:"terms,omitempty"`
	Code        string             `json:"code,omitempty"`
	ClaimStatus domain.ClaimStatus `json:"claimStatus,omitempty"`
}

// offerClaimableNow explains why an offer can't be claimed at now, or
// returns "" when it can.
func offerClaimableNow(o domain.Offer, now time.Time) string {
	switch o.Status {
	case domain.OfferLive, domain.OfferEnding:
	case domain.OfferScheduled:
		if o.StartsAt != nil {
			return "This deal starts " + inSriLanka(*o.StartsAt).Format("Mon 2 Jan, 3:04 PM") + "."
		}
		return "This deal hasn't started yet."
	default:
		return "This deal has ended."
	}
	if o.StartsAt != nil && now.Before(*o.StartsAt) {
		return "This deal starts " + inSriLanka(*o.StartsAt).Format("Mon 2 Jan, 3:04 PM") + "."
	}
	if o.EndsAt != nil && !now.Before(*o.EndsAt) {
		return "This deal has ended."
	}
	return ""
}

// offerUnlocksWithBooking reports whether o is a reserve-to-unlock deal,
// claimed only through a booking of its linked service.
func offerUnlocksWithBooking(o domain.Offer) bool {
	return o.ReservationRequired && o.ServiceID != nil && *o.ServiceID != ""
}

// normalizeOfferService checks the service an offer links to belongs to
// vendorID, and drops the link when the offer doesn't require a
// reservation. It writes the error response and returns false when the
// link is invalid.
func (s *Server) normalizeOfferService(w http.ResponseWriter, r *http.Request, vendorID string, o *domain.Offer) bool {
	if o.ServiceID != nil {
		trimmed := strings.TrimSpace(*o.ServiceID)
		o.ServiceID = &trimmed
	}
	if !o.ReservationRequired || o.ServiceID == nil || *o.ServiceID == "" {
		o.ServiceID = nil
		return true
	}
	svc, err := s.Store.BookableServiceByID(r.Context(), *o.ServiceID)
	if err != nil || svc.VendorID != vendorID {
		writeErr(w, http.StatusBadRequest, "pick one of your own bookable services for this deal")
		return false
	}
	return true
}

// bookingOfferFor checks offerID can be unlocked by booking svc at startAt,
// returning the offer or a message for the traveller.
func (s *Server) bookingOfferFor(ctx context.Context, offerID string, svc domain.BookableService, startAt time.Time) (domain.Offer, string) {
	o, err := s.Store.OfferByID(ctx, offerID)
	if err != nil || o.VendorID != svc.VendorID || !offerUnlocksWithBooking(o) || *o.ServiceID != svc.ID {
		return o, "This deal can't be unlocked with this booking."
	}
	switch o.Status {
	case domain.OfferLive, domain.OfferEnding, domain.OfferScheduled:
	default:
		return o, "This deal has ended."
	}
	if o.Limit > 0 && o.Claimed >= o.Limit {
		return o, "This deal has reached its claim limit."
	}
	if o.StartsAt != nil && startAt.Before(*o.StartsAt) {
		return o, "This deal is for bookings from " + inSriLanka(*o.StartsAt).Format("Mon 2 Jan, 3:04 PM") + ". Pick a later time."
	}
	if o.EndsAt != nil && !startAt.Before(*o.EndsAt) {
		return o, "This deal is for bookings before " + inSriLanka(*o.EndsAt).Format("Mon 2 Jan, 3:04 PM") + ". Pick an earlier time."
	}
	return o, ""
}

// issueBookingDealClaim issues the deal claim for a confirmed booking that
// was made to unlock an offer. It's safe to call more than once (the store
// issues one claim per booking) and does nothing for other bookings.
func (s *Server) issueBookingDealClaim(ctx context.Context, b domain.Booking) (domain.Claim, bool) {
	if !postgres.BookingDealOpen(b.Status) {
		return domain.Claim{}, false
	}
	link, err := s.Store.BookingOfferByBooking(ctx, b.ID)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("booking deals: link for %s: %v", b.ID, err)
		}
		return domain.Claim{}, false
	}
	if link.ClaimID != nil {
		c, err := s.Store.ClaimByID(ctx, *link.ClaimID)
		if err != nil {
			log.Printf("booking deals: claim %s: %v", *link.ClaimID, err)
			return domain.Claim{}, false
		}
		return c, true
	}
	o, err := s.Store.OfferByID(ctx, link.OfferID)
	if err != nil {
		log.Printf("booking deals: offer %s for %s: %v", link.OfferID, b.ID, err)
		return domain.Claim{}, false
	}
	vendorID := b.VendorID
	claim := domain.Claim{
		ID:          newID("clm"),
		PlaceID:     b.PlaceID,
		OfferID:     &o.ID,
		OfferLabel:  o.Title,
		OfferValue:  o.Value,
		VendorID:    &vendorID,
		TravellerID: b.TravellerID,
		Status:      domain.ClaimClaimed,
		ClaimedAt:   time.Now(),
	}
	for range 5 {
		claim.Code = newClaimCode()
		c, err := s.Store.IssueBookingDealClaim(ctx, b.ID, claim)
		if err == nil {
			return c, true
		}
		if !postgres.IsUniqueViolation(err) {
			log.Printf("booking deals: issue claim for %s: %v", b.ID, err)
			return domain.Claim{}, false
		}
	}
	log.Printf("booking deals: issue claim for %s: no free code", b.ID)
	return domain.Claim{}, false
}

// bookingDealFor builds the deal view for one booking, issuing its claim
// first if the booking is confirmed and the claim is still missing (a
// confirmation that failed to issue it is repaired here). It returns nil
// for bookings that weren't made for a deal.
func (s *Server) bookingDealFor(ctx context.Context, b domain.Booking, link postgres.BookingOffer) *bookingDeal {
	o, err := s.Store.OfferByID(ctx, link.OfferID)
	if err != nil {
		return nil
	}
	d := &bookingDeal{OfferID: o.ID, Title: o.Title, Value: o.Value, Terms: o.Terms}
	if !postgres.BookingDealOpen(b.Status) {
		return d
	}
	if c, ok := s.issueBookingDealClaim(ctx, b); ok {
		d.Code, d.ClaimStatus = c.Code, c.Status
	}
	return d
}

// attachBookingDeals fills in the deal on each booking made to unlock one.
func (s *Server) attachBookingDeals(ctx context.Context, list []bookingWithCheckout) {
	ids := make([]string, len(list))
	for i, b := range list {
		ids[i] = b.ID
	}
	links, err := s.Store.BookingOffersByBookings(ctx, ids)
	if err != nil {
		log.Printf("booking deals: links: %v", err)
		return
	}
	for i := range list {
		if link, ok := links[list[i].ID]; ok {
			list[i].Deal = s.bookingDealFor(ctx, list[i].Booking, link)
		}
	}
}

// bookingDealOf returns the deal for one booking, or nil.
func (s *Server) bookingDealOf(ctx context.Context, b domain.Booking) *bookingDeal {
	link, err := s.Store.BookingOfferByBooking(ctx, b.ID)
	if err != nil {
		return nil
	}
	return s.bookingDealFor(ctx, b, link)
}
