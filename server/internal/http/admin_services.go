package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

// Admin oversight of bookable services (the admin "Experiences" page):
// every vendor's experiences, events, tables, rooms and rentals, with a
// takedown that pulls one from travellers at once and a reinstate.

// Admin permissions for services (see MasterCommandCenterFeatures).
const (
	PermServicesView     = "services.view"
	PermServicesTakedown = "services.takedown"
)

// Defaults for the admin service detail, overridable per request.
const (
	adminServiceRecentBookings = 20
	adminServiceOccurrences    = 50
	adminServicePhotos         = 8
	adminServiceReports        = 10
)

func (s *Server) registerServiceAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermServicesView)).Get("/admin/services", s.handleAdminServices)
	r.With(s.RequireAdminPermission(PermServicesView)).Get("/admin/services/{id}", s.handleAdminService)
	r.With(s.RequireAdminPermission(PermServicesTakedown)).Post("/admin/services/{id}/takedown", s.handleAdminServiceTakedown)
	r.With(s.RequireAdminPermission(PermServicesTakedown)).Post("/admin/services/{id}/reinstate", s.handleAdminServiceReinstate)
}

// parseAdminServiceFilter reads the list filters from the query string.
// Prices are in minor units (cents) of the service's currency.
func parseAdminServiceFilter(r *http.Request) (postgres.AdminServiceFilter, string) {
	q := r.URL.Query()
	f := postgres.AdminServiceFilter{
		VendorID: strings.TrimSpace(q.Get("vendorId")),
		Category: strings.TrimSpace(q.Get("category")),
		Area:     strings.TrimSpace(q.Get("area")),
		Status:   strings.TrimSpace(q.Get("status")),
		Query:    strings.TrimSpace(q.Get("q")),
	}
	switch f.Status {
	case "", "all", postgres.AdminServiceLive, postgres.AdminServicePaused, postgres.AdminServiceTakenDown, postgres.AdminServiceArchived:
	default:
		return f, "status must be live, paused, taken_down, archived or all"
	}
	if t := strings.TrimSpace(q.Get("type")); t != "" {
		if !domain.ValidBookingType(domain.BookingType(t)) {
			return f, "unknown service type"
		}
		f.Type = domain.BookingType(t)
	}
	for _, p := range []struct {
		key string
		dst **int64
	}{{"minPriceMinor", &f.MinPrice}, {"maxPriceMinor", &f.MaxPrice}} {
		raw := strings.TrimSpace(q.Get(p.key))
		if raw == "" {
			continue
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return f, p.key + " must be a whole number of cents, 0 or more."
		}
		*p.dst = &n
	}
	switch q.Get("hasBookings") {
	case "true", "1", "yes":
		t := true
		f.HasBookings = &t
	case "false", "0", "no":
		no := false
		f.HasBookings = &no
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	return f, ""
}

// handleAdminServices lists services across every vendor with booking
// counts, filtered by vendor, category, area, status, type, price and
// whether anyone has booked them.
func (s *Server) handleAdminServices(w http.ResponseWriter, r *http.Request) {
	f, msg := parseAdminServiceFilter(r)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	page, err := s.Store.ListAdminServices(r.Context(), f)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// adminServiceStatus is the status bucket of one service (see the store's
// adminServiceStatusSQL).
func adminServiceStatus(svc domain.BookableService) string {
	switch {
	case svc.TakenDownAt != nil:
		return postgres.AdminServiceTakenDown
	case svc.ArchivedAt != nil:
		return postgres.AdminServiceArchived
	case svc.Active:
		return postgres.AdminServiceLive
	}
	return postgres.AdminServicePaused
}

// handleAdminService is one service with what an admin needs to judge it:
// the vendor, the vendor's photos, upcoming dates, booking counts, recent
// bookings and open traveller reports on the vendor's place.
func (s *Server) handleAdminService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	svc, err := s.Store.BookableServiceByID(ctx, chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return
	}
	v, err := s.Store.VendorByID(ctx, svc.VendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	occurrences := []domain.ServiceOccurrence{}
	if svc.Scheduling == domain.SchedulingOccurrences {
		if occurrences, err = s.Store.OccurrencesWithRemaining(ctx, svc, time.Now(), true, adminServiceOccurrences); err != nil {
			storeErr(w, err)
			return
		}
	}
	counts, err := s.Store.AdminServiceBookingCounts(ctx, svc.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	recent, err := s.Store.RecentBookingsForService(ctx, svc.ID, adminServiceRecentBookings)
	if err != nil {
		storeErr(w, err)
		return
	}
	if recent == nil {
		recent = []domain.Booking{}
	}
	upcoming, err := s.Store.UpcomingBookingsForService(ctx, svc.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	reports, err := s.Store.OpenReportsForVendorPlace(ctx, svc.VendorID, adminServiceReports)
	if err != nil {
		storeErr(w, err)
		return
	}
	photos, err := s.Store.MediaByOwner(ctx, "vendor", svc.VendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	if len(photos) > adminServicePhotos {
		photos = photos[:adminServicePhotos]
	}
	photos = s.signMediaList(photos)
	if photos == nil {
		photos = []domain.Media{}
	}
	takenDownBy := ""
	if svc.TakenDownAt != nil {
		if by, err := s.Store.ServiceTakenDownBy(ctx, svc.ID); err == nil {
			takenDownBy = s.adminActorLabel(ctx, by)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service": svc,
		"status":  adminServiceStatus(svc),
		"vendor": map[string]any{
			"id": v.ID, "name": v.Name, "category": v.Category, "town": v.Town, "status": v.Status,
		},
		"photos":           photos,
		"occurrences":      occurrences,
		"bookingCounts":    counts,
		"upcomingBookings": len(upcoming),
		"recentBookings":   recent,
		"reports":          reports,
		"takenDownBy":      takenDownBy,
	})
}

// adminActorLabel turns "admin:<user id>" into the admin's name or email.
func (s *Server) adminActorLabel(ctx context.Context, by string) string {
	id := strings.TrimPrefix(by, "admin:")
	if id == "" {
		return ""
	}
	u, err := s.Store.UserByID(ctx, id)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("admin actor label: load user=%s: %v", id, err)
		}
		return ""
	}
	if u.Name != "" {
		return u.Name
	}
	return u.Email
}

// handleAdminServiceTakedown takes a service down: travellers stop seeing
// it and can't book it at once, unbooked future dates are cancelled, and
// the vendor is emailed the reason. Existing bookings stand (the vendor
// honours them or cancels them, which refunds in full) unless the admin
// asks to cancel them too, which needs the bookings.manage permission and
// refunds every guest in full.
func (s *Server) handleAdminServiceTakedown(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Reason         string `json:"reason"`
		CancelBookings bool   `json:"cancelBookings"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	reason := sanitizeText(req.Reason, adminReasonMax)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "Please give a reason for the takedown. It is emailed to the business.")
		return
	}
	c := auth.FromContext(ctx)
	if req.CancelBookings {
		u, err := s.Store.UserByID(ctx, c.Subject)
		if err != nil {
			storeErr(w, fmt.Errorf("service takedown: load admin user=%s: %w", c.Subject, err))
			return
		}
		if !s.hasAdminPermission(ctx, u.ID, u.Email, PermBookingsManage) {
			writeErr(w, http.StatusForbidden, "Cancelling the bookings needs the Cancel bookings permission. Take it down without cancelling, or ask a super-admin.")
			return
		}
	}
	actor := "admin:" + c.Subject
	td, err := s.Store.TakeDownService(ctx, chi.URLParam(r, "id"), reason, actor, req.CancelBookings)
	if errors.Is(err, postgres.ErrServiceAlreadyTakenDown) {
		writeErr(w, http.StatusConflict, "This service is already taken down or was deleted by the business.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	svc := td.Service
	upcoming, err := s.Store.UpcomingBookingsForService(ctx, svc.ID)
	if err != nil {
		// The takedown itself went through; report what we know.
		log.Printf("service takedown service=%s: load upcoming bookings (none cancelled): %v", svc.ID, err)
	}
	cancelled, failed := 0, 0
	if req.CancelBookings {
		for _, b := range upcoming {
			if _, err := s.cancelBooking(ctx, b, cancelByAdmin, actor); err != nil {
				log.Printf("service takedown service=%s: cancel booking=%s: %v", svc.ID, b.ID, err)
				failed++
			} else {
				cancelled++
			}
		}
	}
	kept := len(upcoming) - cancelled
	s.logAdminAction(ctx, "service.takedown", "service", svc.ID, map[string]any{
		"vendorId":             svc.VendorID,
		"name":                 svc.Name,
		"reason":               reason,
		"occurrencesCancelled": td.OccurrencesCancelled,
		"bookingsCancelled":    cancelled,
		"bookingsFailed":       failed,
		"bookingsKept":         kept,
	})
	s.emailServiceTakenDown(ctx, svc, reason, kept, cancelled)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":               postgres.AdminServiceTakenDown,
		"occurrencesCancelled": td.OccurrencesCancelled,
		"bookingsCancelled":    cancelled,
		"bookingsFailed":       failed,
		"bookingsKept":         kept,
	})
}

// handleAdminServiceReinstate lifts a takedown: the service returns to the
// on/off state the vendor last chose, and the vendor is told.
func (s *Server) handleAdminServiceReinstate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	svc, err := s.Store.ReinstateService(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, postgres.ErrServiceNotTakenDown) {
		writeErr(w, http.StatusConflict, "This service isn't taken down.")
		return
	}
	if err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(ctx, "service.reinstate", "service", svc.ID, map[string]any{
		"vendorId": svc.VendorID,
		"name":     svc.Name,
		"active":   svc.Active,
	})
	s.emailServiceReinstated(ctx, svc)
	writeJSON(w, http.StatusOK, map[string]any{"status": adminServiceStatus(svc), "active": svc.Active})
}

// ---- vendor emails ----

func (s *Server) emailServiceTakenDown(ctx context.Context, svc domain.BookableService, reason string, kept, cancelled int) {
	at := time.Now()
	if svc.TakenDownAt != nil {
		at = *svc.TakenDownAt
	}
	s.emailVendorOwner(ctx, svc.VendorID, outEmail{Key: emailVendorServiceTakenDown,
		Subject:        "Your " + brand.Name + " listing was taken down",
		HTML:           renderEmail(serviceTakenDownMail(liveEmailCopy, svc.Name, reason, kept, cancelled, s.VendorAppURL+"/services")),
		IdempotencyKey: fmt.Sprintf("%s:%s:%d", emailVendorServiceTakenDown, svc.ID, at.UnixMicro())})
}

func (s *Server) emailServiceReinstated(ctx context.Context, svc domain.BookableService) {
	s.emailVendorOwner(ctx, svc.VendorID, outEmail{Key: emailVendorServiceReinstated,
		Subject:        "Your " + brand.Name + " listing is back",
		HTML:           renderEmail(serviceReinstatedMail(liveEmailCopy, svc.Name, svc.Active, s.VendorAppURL+"/services")),
		IdempotencyKey: fmt.Sprintf("%s:%s:%d", emailVendorServiceReinstated, svc.ID, svc.UpdatedAt.UnixMicro())})
}

// serviceTakenDownMail tells the vendor an admin took a listing down, with
// the admin's note and what happened to its bookings.
func serviceTakenDownMail(src copySource, name, reason string, kept, cancelled int, portalURL string) mail.Email {
	c := copyOf(src, emailVendorServiceTakenDown, copyVars{"service": name})
	intro := c.P("intro")
	if reason != "" {
		intro = append(intro, "Note from the "+brand.Name+" team:", reason)
	}
	details := []mail.Detail{{Label: "Listing", Value: name}}
	if cancelled > 0 {
		details = append(details, mail.Detail{Label: "Bookings cancelled and refunded in full", Value: strconv.Itoa(cancelled)})
	}
	if kept > 0 {
		details = append(details, mail.Detail{Label: "Upcoming bookings that still stand", Value: strconv.Itoa(kept)})
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     intro,
		Details:   details,
		Button:    mail.Button{Label: c.T("button"), URL: portalURL},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}

// serviceReinstatedMail tells the vendor a taken-down listing is back.
func serviceReinstatedMail(src copySource, name string, active bool, portalURL string) mail.Email {
	c := copyOf(src, emailVendorServiceReinstated, copyVars{"service": name})
	state := "Bookable again"
	if !active {
		state = "Back, but switched off: switch it on when you're ready"
	}
	return mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   []mail.Detail{{Label: "Listing", Value: name}, {Label: "Status", Value: state}},
		Button:    mail.Button{Label: c.T("button"), URL: portalURL},
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
}
