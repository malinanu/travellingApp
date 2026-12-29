package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Admin oversight of bookable services: every vendor's experiences, events,
// tables, rooms and rentals in one list, with takedown and reinstate.

// ErrServiceAlreadyTakenDown is returned when taking down a service that is
// already down (or archived); ErrServiceNotTakenDown when reinstating one
// that isn't down.
var (
	ErrServiceAlreadyTakenDown = errors.New("service is already taken down")
	ErrServiceNotTakenDown     = errors.New("service is not taken down")
)

// Admin service status buckets, derived from active/archived/taken down.
const (
	AdminServiceLive      = "live"       // active, bookable
	AdminServicePaused    = "paused"     // switched off by the vendor
	AdminServiceTakenDown = "taken_down" // taken down by an admin
	AdminServiceArchived  = "archived"   // deleted by the vendor after bookings
)

// adminServiceStatusSQL maps a bookable_services row (alias sv) to one of
// the status buckets above.
const adminServiceStatusSQL = `CASE
	WHEN sv.taken_down_at IS NOT NULL THEN 'taken_down'
	WHEN sv.archived_at IS NOT NULL THEN 'archived'
	WHEN sv.active THEN 'live'
	ELSE 'paused' END`

// AdminServiceFilter narrows the admin services list; zero values mean any.
type AdminServiceFilter struct {
	VendorID string
	Category string // vendor category id
	Area     string // vendor town or region, case-insensitive
	Status   string // live | paused | taken_down | archived | "" (all but archived) | all
	Type     domain.BookingType
	Query    string // service or vendor name
	MinPrice *int64 // minor units
	MaxPrice *int64
	// HasBookings: nil any, true only services ever booked, false never booked.
	HasBookings *bool
	Limit       int
	Offset      int
}

// AdminServiceRow is one service in the admin list.
type AdminServiceRow struct {
	Service        domain.BookableService `json:"service"`
	Status         string                 `json:"status"`
	VendorName     string                 `json:"vendorName"`
	VendorCategory string                 `json:"vendorCategory"`
	VendorTown     string                 `json:"vendorTown"`
	VendorRegion   string                 `json:"vendorRegion"`
	VendorStatus   string                 `json:"vendorStatus"`
	// BookingsTotal counts every booking ever made; UpcomingBookings those
	// still confirmed or awaiting payment that haven't started.
	BookingsTotal    int        `json:"bookingsTotal"`
	UpcomingBookings int        `json:"upcomingBookings"`
	NextOccurrenceAt *time.Time `json:"nextOccurrenceAt,omitempty"`
}

// AdminServicesPage is a page of rows plus status counts for the tabs.
type AdminServicesPage struct {
	Items  []AdminServiceRow `json:"items"`
	Total  int               `json:"total"`
	Counts map[string]int    `json:"counts"`
}

func prefixedServiceCols(alias string) string {
	parts := strings.Split(serviceCols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// adminServiceWhere builds the WHERE clause (without status) shared by the
// list and its status counts.
func adminServiceWhere(f AdminServiceFilter) (string, []any) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.VendorID != "" {
		add("sv.vendor_id = ?", f.VendorID)
	}
	if f.Category != "" {
		add("v.category = ?", f.Category)
	}
	if a := strings.TrimSpace(f.Area); a != "" {
		add("(lower(v.town) = lower(?) OR lower(COALESCE(v.region_id, '')) = lower(?))", a)
	}
	if f.Type != "" {
		add("sv.type = ?", string(f.Type))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add("(sv.name ILIKE ? OR v.name ILIKE ?)", "%"+q+"%")
	}
	if f.MinPrice != nil {
		add("sv.price_minor >= ?", *f.MinPrice)
	}
	if f.MaxPrice != nil {
		add("sv.price_minor <= ?", *f.MaxPrice)
	}
	if f.HasBookings != nil {
		if *f.HasBookings {
			where = append(where, "EXISTS (SELECT 1 FROM bookings bk WHERE bk.service_id = sv.id)")
		} else {
			where = append(where, "NOT EXISTS (SELECT 1 FROM bookings bk WHERE bk.service_id = sv.id)")
		}
	}
	if len(where) == 0 {
		return "TRUE", args
	}
	return strings.Join(where, " AND "), args
}

// ListAdminServices lists services across vendors for the admin
// Experiences page, newest change first, with booking counts.
func (s *Store) ListAdminServices(ctx context.Context, f AdminServiceFilter) (AdminServicesPage, error) {
	page := AdminServicesPage{Items: []AdminServiceRow{}, Counts: map[string]int{}}
	where, args := adminServiceWhere(f)

	cRows, err := s.Pool.Query(ctx, `
		SELECT `+adminServiceStatusSQL+` AS st, count(*)
		FROM bookable_services sv JOIN vendors v ON v.id = sv.vendor_id
		WHERE `+where+` GROUP BY st`, args...)
	if err != nil {
		return page, wrapErr("ListAdminServices: query", err)
	}
	for cRows.Next() {
		var st string
		var n int
		if err := cRows.Scan(&st, &n); err != nil {
			cRows.Close()
			return page, wrapErr("ListAdminServices: read row", err)
		}
		page.Counts[st] = n
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return page, wrapErr("ListAdminServices: read rows", err)
	}

	switch f.Status {
	case "all":
	case AdminServiceLive, AdminServicePaused, AdminServiceTakenDown, AdminServiceArchived:
		args = append(args, f.Status)
		where += fmt.Sprintf(" AND "+adminServiceStatusSQL+" = $%d", len(args))
	default: // "" or unknown: everything but archived
		where += " AND sv.archived_at IS NULL"
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM bookable_services sv JOIN vendors v ON v.id = sv.vendor_id WHERE `+where, args...).Scan(&page.Total); err != nil {
		return page, wrapErr("ListAdminServices: query row", err)
	}

	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	rows, err := s.Pool.Query(ctx, `
		SELECT `+prefixedServiceCols("sv")+`,
			`+adminServiceStatusSQL+`,
			v.name, v.category, v.town, COALESCE(v.region_id, ''), v.status,
			(SELECT count(*) FROM bookings bk WHERE bk.service_id = sv.id),
			(SELECT count(*) FROM bookings bk WHERE bk.service_id = sv.id AND bk.start_at > now()
				AND (bk.status = 'confirmed' OR (bk.status = 'awaiting_payment' AND bk.hold_expires_at > now()))),
			(SELECT min(o.start_at) FROM service_occurrences o WHERE o.service_id = sv.id AND o.status = 'scheduled' AND o.start_at > now())
		FROM bookable_services sv JOIN vendors v ON v.id = sv.vendor_id
		WHERE `+where+`
		ORDER BY sv.updated_at DESC, sv.id
		LIMIT $`+fmt.Sprint(len(args)-1)+` OFFSET $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return page, wrapErr("ListAdminServices: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r AdminServiceRow
		svc, err := scanBookableService(serviceRowScanner{rows: rows, extra: []any{
			&r.Status, &r.VendorName, &r.VendorCategory, &r.VendorTown, &r.VendorRegion, &r.VendorStatus,
			&r.BookingsTotal, &r.UpcomingBookings, &r.NextOccurrenceAt,
		}})
		if err != nil {
			return page, err
		}
		r.Service = svc
		page.Items = append(page.Items, r)
	}
	return page, rows.Err()
}

// serviceRowScanner lets scanBookableService read the service columns of a
// row that carries extra columns after them: the extras are appended to
// the scan destinations.
type serviceRowScanner struct {
	rows  pgx.Rows
	extra []any
}

func (r serviceRowScanner) Scan(dest ...any) error {
	return wrapErr("Scan: read row", r.rows.Scan(append(dest, r.extra...)...))
}

// AdminServiceBookingCounts counts a service's bookings by status.
func (s *Store) AdminServiceBookingCounts(ctx context.Context, serviceID string) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT status, count(*) FROM bookings WHERE service_id=$1 GROUP BY status`, serviceID)
	if err != nil {
		return nil, wrapErr("AdminServiceBookingCounts: select from bookings", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, wrapErr("AdminServiceBookingCounts: read row", err)
		}
		out[st] = n
	}
	return out, rows.Err()
}

// RecentBookingsForService lists a service's latest bookings (by start),
// newest first.
func (s *Store) RecentBookingsForService(ctx context.Context, serviceID string, limit int) ([]domain.Booking, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	return s.bookingList(ctx, `SELECT `+bookingCols+bookingFrom+`
		WHERE b.service_id=$1 ORDER BY b.start_at DESC LIMIT $2`, serviceID, limit)
}

// UpcomingBookingsForService lists a service's bookings that haven't
// started and still hold a place (confirmed, or awaiting payment).
func (s *Store) UpcomingBookingsForService(ctx context.Context, serviceID string) ([]domain.Booking, error) {
	return s.bookingList(ctx, `SELECT `+bookingCols+bookingFrom+`
		WHERE b.service_id=$1 AND b.start_at > now() AND b.status IN ('confirmed','awaiting_payment')
		ORDER BY b.start_at`, serviceID)
}

// AdminPlaceReport is an open traveller report on a vendor's map place.
type AdminPlaceReport struct {
	ID        string    `json:"id"`
	Reason    string    `json:"reason"`
	Details   string    `json:"details"`
	CreatedAt time.Time `json:"createdAt"`
}

// OpenReportsForVendorPlace lists open traveller reports on the vendor's
// map place, newest first. Reports are filed against places, not services,
// so this is the closest signal for a service.
func (s *Store) OpenReportsForVendorPlace(ctx context.Context, vendorID string, limit int) ([]AdminPlaceReport, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT r.id, r.reason, r.details, r.created_at
		FROM content_reports r
		JOIN places p ON p.id = r.place_id AND p.vendor_id = $1
		WHERE r.status = 'open'
		ORDER BY r.created_at DESC LIMIT $2`, vendorID, limit)
	if err != nil {
		return nil, wrapErr("OpenReportsForVendorPlace: select from content_reports", err)
	}
	defer rows.Close()
	out := []AdminPlaceReport{}
	for rows.Next() {
		var r AdminPlaceReport
		if err := rows.Scan(&r.ID, &r.Reason, &r.Details, &r.CreatedAt); err != nil {
			return nil, wrapErr("OpenReportsForVendorPlace: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ServiceTakedown is what a takedown changed.
type ServiceTakedown struct {
	Service domain.BookableService
	// OccurrencesCancelled counts future dates nobody had booked, called off
	// so they can't be booked if the service comes back without review.
	OccurrencesCancelled int
}

// TakeDownService takes a service down at once: it goes inactive (so it
// drops out of every traveller list and can't be booked), the vendor's own
// on/off choice is remembered for a reinstate, and future dates with no
// live booking are cancelled. Dates with bookings are kept unless
// allDates, for a caller that is cancelling those bookings as well.
func (s *Store) TakeDownService(ctx context.Context, id, reason, by string, allDates bool) (ServiceTakedown, error) {
	var out ServiceTakedown
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE bookable_services SET taken_down_at=now(), takedown_reason=$2, taken_down_by=$3,
				active_before_takedown=active, active=false, updated_at=now()
			WHERE id=$1 AND taken_down_at IS NULL AND archived_at IS NULL`, id, reason, by)
		if err != nil {
			return wrapErr("TakeDownService: update bookable_services", err)
		}
		if tag.RowsAffected() == 0 {
			if _, err := scanBookableService(tx.QueryRow(ctx, `SELECT `+serviceCols+` FROM bookable_services WHERE id=$1`, id)); err != nil {
				return err
			}
			return ErrServiceAlreadyTakenDown
		}
		tag, err = tx.Exec(ctx, `
			UPDATE service_occurrences o SET status='cancelled'
			WHERE o.service_id=$1 AND o.status='scheduled' AND o.start_at > now()
			  AND ($2 OR NOT EXISTS (SELECT 1 FROM bookings b WHERE b.occurrence_id=o.id
				AND (b.status='confirmed' OR (b.status='awaiting_payment' AND b.hold_expires_at > now()))))`, id, allDates)
		if err != nil {
			return wrapErr("TakeDownService: update service_occurrences", err)
		}
		out.OccurrencesCancelled = int(tag.RowsAffected())
		out.Service, err = scanBookableService(tx.QueryRow(ctx, `SELECT `+serviceCols+` FROM bookable_services WHERE id=$1`, id))
		return err
	})
	return out, err
}

// ReinstateService lifts a takedown: the service goes back to the on/off
// state the vendor last chose. Dates cancelled by the takedown stay
// cancelled; the vendor adds new ones.
func (s *Store) ReinstateService(ctx context.Context, id string) (domain.BookableService, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE bookable_services SET active=COALESCE(active_before_takedown, false),
			taken_down_at=NULL, takedown_reason='', taken_down_by='', active_before_takedown=NULL, updated_at=now()
		WHERE id=$1 AND taken_down_at IS NOT NULL`, id)
	if err != nil {
		return domain.BookableService{}, wrapErr("ReinstateService: update bookable_services", err)
	}
	svc, err := s.BookableServiceByID(ctx, id)
	if err != nil {
		return svc, err
	}
	if tag.RowsAffected() == 0 {
		return svc, ErrServiceNotTakenDown
	}
	return svc, nil
}

// ServiceTakenDownBy is who took a service down ("admin:<user id>"), or ""
// when it isn't down.
func (s *Store) ServiceTakenDownBy(ctx context.Context, id string) (string, error) {
	var by string
	err := s.Pool.QueryRow(ctx, `SELECT taken_down_by FROM bookable_services WHERE id=$1`, id).Scan(&by)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return by, wrapErr("ServiceTakenDownBy: select from bookable_services", err)
}
