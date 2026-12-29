package httpapi

import (
	"context"
	"errors"
	"fmt"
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
	if o.WindowAt(now) == nil {
		return dealHoursMessage(o, now)
	}
	return ""
}

// dealHoursMessage tells the traveller when a deal with daily hours runs,
// for a claim outside them.
func dealHoursMessage(o domain.Offer, now time.Time) string {
	msg := "This deal runs " + o.DailyWindowLabel() + " each day."
	if next := o.NextWindowStart(now); next != nil {
		at := inSriLanka(*next)
		day := "today"
		if y, m, d := inSriLanka(now).Date(); at.Year() != y || at.Month() != m || at.Day() != d {
			day = "tomorrow"
		}
		msg += " Next from " + at.Format("3:04 PM") + " " + day + "."
	}
	return msg
}

// normalizeOfferWindow checks and tidies a deal's daily hours and limit
// period before it's saved. It writes the error response and returns false
// when they can't be saved.
func normalizeOfferWindow(w http.ResponseWriter, o *domain.Offer) bool {
	o.DailyStart, o.DailyEnd = strings.TrimSpace(o.DailyStart), strings.TrimSpace(o.DailyEnd)
	if o.DailyStart != "" || o.DailyEnd != "" {
		s, ok1 := domain.ParseClock(o.DailyStart)
		e, ok2 := domain.ParseClock(o.DailyEnd)
		if !ok1 || !ok2 {
			writeErr(w, http.StatusBadRequest, "Daily hours need a start and an end time, like 09:00 and 17:30.")
			return false
		}
		if s == e {
			// Same start and end is all day.
			o.DailyStart, o.DailyEnd = "", ""
		} else {
			o.DailyStart = fmt.Sprintf("%02d:%02d", s/60, s%60)
			o.DailyEnd = fmt.Sprintf("%02d:%02d", e/60, e%60)
		}
	}
	switch o.LimitPer {
	case "", domain.LimitPerTotal:
		o.LimitPer = domain.LimitPerTotal
	case domain.LimitPerDay:
	default:
		writeErr(w, http.StatusBadRequest, "The limit must be per total or per day.")
		return false
	}
	if o.Limit < 0 {
		writeErr(w, http.StatusBadRequest, "The limit can't be negative.")
		return false
	}
	return true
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
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("deal service check vendor=%s: load service %s: %w", vendorID, *o.ServiceID, err), "deal service check")
		return false
	}
	if err != nil || svc.VendorID != vendorID {
		writeErr(w, http.StatusBadRequest, "Please pick one of your own bookable services for this deal.")
		return false
	}
	return true
}

// bookingOfferFor checks offerID can be unlocked by booking svc at startAt,
// returning the offer or a message for the traveller.
func (s *Server) bookingOfferFor(ctx context.Context, offerID string, svc domain.BookableService, startAt time.Time) (domain.Offer, string) {
	o, err := s.Store.OfferByID(ctx, offerID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		log.Printf("booking deals: load offer %s for service %s: %v", offerID, svc.ID, err)
	}
	if err != nil || o.VendorID != svc.VendorID || !offerUnlocksWithBooking(o) || *o.ServiceID != svc.ID {
		return o, "This deal can't be unlocked with this booking."
	}
	switch o.Status {
	case domain.OfferLive, domain.OfferEnding, domain.OfferScheduled:
	default:
		return o, "This deal has ended."
	}
	if o.Limit > 0 {
		offers := []domain.Offer{o}
		if err := s.Store.FillCouponsLeft(ctx, offers, time.Now()); err == nil && offers[0].CouponsLeft != nil && *offers[0].CouponsLeft <= 0 {
			return o, "This deal has reached its claim limit."
		}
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
		claim.Token = newCouponToken()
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
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("booking deals: load offer %s for booking %s: %v", link.OfferID, b.ID, err)
		}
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
		log.Printf("booking deals: load links for %d bookings: %v", len(ids), err)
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
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("booking deals: load link for booking %s: %v", b.ID, err)
		}
		return nil
	}
	return s.bookingDealFor(ctx, b, link)
}
