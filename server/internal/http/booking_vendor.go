package httpapi

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

func (s *Server) handleVendorServices(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	services, err := s.Store.BookableServicesByVendor(r.Context(), v.ID, false)
	if err != nil {
		storeErr(w, err)
		return
	}
	if services == nil {
		services = []domain.BookableService{}
	}
	writeJSON(w, http.StatusOK, services)
}

// validateServiceType rejects a booking type that isn't one of the known
// enum values, or that the vendor's category doesn't allow (e.g. a bakery,
// or a table-only restaurant trying to offer a "session" service).
func validateServiceType(category string, t domain.BookingType) error {
	if !domain.ValidBookingType(t) {
		return errors.New("The booking type must be session, table, stay, rental, experience or event.")
	}
	allowed := domain.AllowedBookingTypesByCategory(category)
	if len(allowed) == 0 {
		return errors.New("Your business category doesn't take bookings.")
	}
	for _, a := range allowed {
		if a == t {
			return nil
		}
	}
	names := make([]string, len(allowed))
	for i, a := range allowed {
		names[i] = string(a)
	}
	return fmt.Errorf("Your business category only takes %s bookings.", strings.Join(names, " or "))
}

// normalizeService applies defaults and rejects invalid settings shared by
// service create and update.
func normalizeService(svc *domain.BookableService) error {
	if svc.Capacity < 1 {
		svc.Capacity = 1
	}
	switch svc.CapacityUnit {
	case "":
		// Tours, classes and events are sized in people; tables, rooms and
		// cars in bookings.
		svc.CapacityUnit = domain.CapacityBookings
		if svc.Type == domain.BookingTypeExperience || svc.Type == domain.BookingTypeEvent {
			svc.CapacityUnit = domain.CapacityGuests
		}
	case domain.CapacityBookings, domain.CapacityGuests:
	default:
		return errors.New("Capacity must be counted in bookings or guests.")
	}
	if svc.PricingMode == "" {
		svc.PricingMode = domain.PricingFree
	}
	if !domain.ValidPricingMode(svc.PricingMode) {
		return errors.New("The pricing must be free, per person, per booking or per night.")
	}
	if svc.Currency == "" {
		svc.Currency = domain.CurrencyLKR
	}
	if svc.Currency != domain.CurrencyLKR {
		return errors.New("Prices must be in LKR.")
	}
	switch {
	case svc.PriceMinor < 0:
		return errors.New("The price can't be negative.")
	case svc.PricingMode == domain.PricingFree:
		svc.PriceMinor = 0
	case svc.PriceMinor == 0:
		return errors.New("Set a price, or make the service free.")
	case svc.PriceMinor > maxServicePriceMinor:
		return errors.New("That price looks too high. Please check it for an extra zero.")
	}
	if svc.PricingMode == domain.PricingPerNight && svc.Type != domain.BookingTypeStay {
		return errors.New("Per-night pricing is only for stays.")
	}
	switch svc.Scheduling {
	case "":
		svc.Scheduling = domain.SchedulingWeekly
	case domain.SchedulingWeekly, domain.SchedulingOccurrences:
	default:
		return errors.New("Scheduling must be weekly or on set dates (occurrences).")
	}
	switch svc.Type {
	case domain.BookingTypeEvent:
		// An event only ever happens on its dates.
		svc.Scheduling = domain.SchedulingOccurrences
	case domain.BookingTypeStay:
		svc.Scheduling = domain.SchedulingWeekly
	}
	if svc.Scheduling == domain.SchedulingOccurrences && svc.DurationMins <= 0 {
		svc.DurationMins = 120
	}
	cleaned := make([]string, 0, len(svc.BlackoutDates))
	for _, d := range svc.BlackoutDates {
		if _, err := parseLocalDate(d); err != nil {
			return fmt.Errorf("The blackout date %q must look like 2026-12-24.", d)
		}
		cleaned = append(cleaned, d)
	}
	if len(cleaned) > 366 {
		return errors.New("A service can have at most 366 blackout dates.")
	}
	svc.BlackoutDates = cleaned
	if svc.MeetingPoint != nil {
		svc.MeetingPoint.Note = sanitizeText(svc.MeetingPoint.Note, 300)
	}
	if svc.FreeCancelHours < 0 || svc.FreeCancelHours > 24*60 {
		return errors.New("Free cancellation must be between 0 and 1440 hours before the start.")
	}
	if svc.LateCancelRefundPct < 0 || svc.LateCancelRefundPct > 100 {
		return errors.New("The late-cancellation refund must be between 0% and 100%.")
	}
	return nil
}

// maxServicePriceMinor caps a service price at LKR 10 million, well above
// any real booking, to catch typos (an extra zero or two).
const maxServicePriceMinor = 10_000_000_00

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	// Existing services keep working after a downgrade; only new ones
	// need a plan with reservations.
	if !s.requireFeature(w, r, v, featReservations,
		"Your plan doesn't include bookings. Upgrade on the Subscription page to take reservations.") {
		return
	}
	var svc domain.BookableService
	if !readJSON(w, r, &svc) {
		return
	}
	if svc.Name == "" {
		writeErr(w, http.StatusBadRequest, "Please give the service a name.")
		return
	}
	if err := validateServiceType(v.Category, svc.Type); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := normalizeService(&svc); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	svc.ID = newID("svc")
	svc.VendorID = v.ID
	svc.Active = true
	if err := s.Store.UpsertBookableService(r.Context(), svc); err != nil {
		writeInternalErr(w, fmt.Errorf("create service %s vendor=%s: %w", svc.ID, v.ID, err), "create service")
		return
	}
	writeJSON(w, http.StatusCreated, svc)
}

func (s *Server) handleUpdateService(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	existing, err := s.Store.BookableServiceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("update service: load %s: %w", chi.URLParam(r, "id"), err), "update service")
		return
	}
	if err != nil || existing.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That service couldn't be found.")
		return
	}
	var svc domain.BookableService
	if !readJSON(w, r, &svc) {
		return
	}
	if err := validateServiceType(v.Category, svc.Type); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	svc.ID = existing.ID
	svc.VendorID = v.ID
	// Taken down by an admin: edits save, but it stays off (see
	// UpsertBookableService) and the vendor sees why.
	svc.TakenDownAt, svc.TakedownReason = existing.TakenDownAt, existing.TakedownReason
	if svc.TakenDownAt != nil {
		svc.Active = false
	}
	if err := normalizeService(&svc); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Store.UpsertBookableService(r.Context(), svc); err != nil {
		writeInternalErr(w, fmt.Errorf("update service %s vendor=%s: %w", svc.ID, v.ID, err), "update service")
		return
	}
	writeJSON(w, http.StatusOK, svc)
}

// handleDeleteService deletes a service, or archives it when it already has
// bookings so their history keeps its reference (see the store method).
func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	archived, err := s.Store.DeleteBookableService(r.Context(), chi.URLParam(r, "id"), v.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	status := "deleted"
	if archived {
		status = "archived"
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) handleVendorBookings(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	var bookings []domain.Booking
	var err error
	if f, ok := vendorBookingsFilter(r, v.ID); ok {
		bookings, err = s.Store.Bookings(r.Context(), f)
	} else {
		bookings, err = s.Store.BookingsByVendor(r.Context(), v.ID)
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if bookings == nil {
		bookings = []domain.Booking{}
	}
	writeJSON(w, http.StatusOK, bookings)
}

// handleVendorCancelBooking cancels a booking from the vendor side; a paid
// booking is always refunded in full.
func (s *Server) handleVendorCancelBooking(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	b, err := s.Store.BookingByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("vendor cancel booking: load %s: %w", chi.URLParam(r, "id"), err), "vendor cancel booking")
		return
	}
	if err != nil || b.VendorID != v.ID {
		writeErr(w, http.StatusNotFound, "That booking couldn't be found.")
		return
	}
	c := auth.FromContext(r.Context())
	refund, err := s.cancelBooking(r.Context(), b, cancelByVendor, "vendor:"+c.Subject)
	if err != nil {
		writeCancelErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled", "refundMinor": refund.AmountMinor, "currency": b.Currency})
}

// handleSetBookingStatus lets a vendor mark a booking no_show/completed
// by hand, or undo a no-show, â€” covers a phone booking or a no-show whose code was
// never scanned.
func (s *Server) handleSetBookingStatus(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req struct {
		Status domain.BookingStatus `json:"status"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Cancelling goes through POST /vendor/bookings/{id}/cancel, which
	// handles refunds; this endpoint only records how a booking ended, or
	// undoes a no-show marked by mistake (confirmed).
	switch req.Status {
	case domain.BookingCompleted, domain.BookingNoShow, domain.BookingConfirmed:
	default:
		writeErr(w, http.StatusBadRequest, "The status must be completed, no_show or confirmed.")
		return
	}
	if err := s.Store.SetBookingStatus(r.Context(), chi.URLParam(r, "id"), v.ID, req.Status); err != nil {
		if errors.Is(err, postgres.ErrInvalidTransition) {
			writeErr(w, http.StatusConflict, "This booking can no longer be changed.")
			return
		}
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// handleBookingCheckIn is dispatched from handleValidate when a scanned/
// entered code has the "BOOK-" prefix â€” mirrors the claim-redemption
// result shape (valid/already_redeemed/wrong_vendor/unknown, plus
// not_paid and cancelled for bookings that can't be used) so the vendor
// portal's existing Validate page needs no structural change, just new
// copy for r.booking vs r.claim.
func (s *Server) handleBookingCheckIn(w http.ResponseWriter, r *http.Request, v domain.Vendor, code string) {
	booking, err := s.Store.BookingByCode(r.Context(), code)
	if errors.Is(err, postgres.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"result": "unknown"})
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	if booking.VendorID != v.ID {
		writeJSON(w, http.StatusOK, map[string]any{"result": "wrong_vendor"})
		return
	}
	switch booking.Status {
	case domain.BookingConfirmed:
	case domain.BookingAwaitingPayment:
		// The traveller hasn't paid: the booking isn't valid yet.
		writeJSON(w, http.StatusOK, map[string]any{"result": "not_paid", "booking": booking})
		return
	case domain.BookingCancelled, domain.BookingExpired:
		writeJSON(w, http.StatusOK, map[string]any{"result": "cancelled", "booking": booking})
		return
	default: // completed, no_show
		writeJSON(w, http.StatusOK, map[string]any{
			"result":     "already_redeemed",
			"redeemedAt": booking.CheckedInAt,
			"booking":    booking,
		})
		return
	}
	checkedIn, err := s.Store.CheckInBooking(r.Context(), booking.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		// Lost the race with a concurrent check-in.
		if again, err := s.Store.BookingByCode(r.Context(), code); err == nil {
			booking = again
		} else {
			log.Printf("booking check-in vendor=%s booking=%s: reload after a concurrent check-in: %v", v.ID, booking.ID, err)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"result":     "already_redeemed",
			"redeemedAt": booking.CheckedInAt,
			"booking":    booking,
		})
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": "valid", "booking": checkedIn})
}
