package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Trip analytics for the Command Center's "Trips & visitors" page:
// GET /admin/trips/analytics (settings.view). Read-only counts over the
// trip tables from migration 140 (user_trips, trip_stops, trip_feedback).
// Until that migration has run, the tables don't exist; the endpoint then
// answers zeros with "available": false instead of an error, so the admin
// page can say "not available yet".

// adminTripAnalytics is the response body.
type adminTripAnalytics struct {
	Available        bool                     `json:"available"`
	TripsCreated7d   int                      `json:"tripsCreated7d"`
	TripsCreated30d  int                      `json:"tripsCreated30d"`
	ActiveTripsToday int                      `json:"activeTripsToday"`
	TopDestinations  []tripDestinationCount   `json:"topDestinations"`
	SlotFeedback     []tripSlotFeedbackCounts `json:"slotFeedback"`
}

type tripDestinationCount struct {
	DestinationID string `json:"destinationId"`
	Stops         int    `json:"stops"`
}

type tripSlotFeedbackCounts struct {
	Slot  string `json:"slot"`
	Picks int    `json:"picks"`
	Skips int    `json:"skips"`
}

// tripTopDestinationsLimit caps the "top destinations" list.
const tripTopDestinationsLimit = 10

// tripAnalyticsSource reads the three parts of the report. The Postgres
// implementation is pgTripAnalytics; tests use a fake.
type tripAnalyticsSource interface {
	tripCounts(ctx context.Context) (created7d, created30d, activeToday int, err error)
	topDestinations(ctx context.Context, limit int) ([]tripDestinationCount, error)
	slotFeedback(ctx context.Context) ([]tripSlotFeedbackCounts, error)
}

// unavailableTripAnalytics is the answer before the trip tables exist.
func unavailableTripAnalytics() adminTripAnalytics {
	return adminTripAnalytics{
		Available:       false,
		TopDestinations: []tripDestinationCount{},
		SlotFeedback:    []tripSlotFeedbackCounts{},
	}
}

// isUndefinedTable reports whether err is Postgres saying a table doesn't
// exist (SQLSTATE 42P01), i.e. migration 140 hasn't run yet.
func isUndefinedTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

// buildTripAnalytics runs the report. A missing trip table gives the
// unavailable answer with no error; any other failure is returned.
func buildTripAnalytics(ctx context.Context, src tripAnalyticsSource) (adminTripAnalytics, error) {
	out := unavailableTripAnalytics()
	var err error
	out.TripsCreated7d, out.TripsCreated30d, out.ActiveTripsToday, err = src.tripCounts(ctx)
	if err != nil {
		return tripAnalyticsErr(fmt.Errorf("trip analytics: counts: %w", err))
	}
	dests, err := src.topDestinations(ctx, tripTopDestinationsLimit)
	if err != nil {
		return tripAnalyticsErr(fmt.Errorf("trip analytics: top destinations: %w", err))
	}
	slots, err := src.slotFeedback(ctx)
	if err != nil {
		return tripAnalyticsErr(fmt.Errorf("trip analytics: slot feedback: %w", err))
	}
	if dests != nil {
		out.TopDestinations = dests
	}
	if slots != nil {
		out.SlotFeedback = slots
	}
	out.Available = true
	return out, nil
}

func tripAnalyticsErr(err error) (adminTripAnalytics, error) {
	if isUndefinedTable(err) {
		return unavailableTripAnalytics(), nil
	}
	return adminTripAnalytics{}, err
}

// pgTripAnalytics reads the report from Postgres. "Today" is the Sri Lanka
// date, since trips are planned in local days.
type pgTripAnalytics struct{ pool *pgxpool.Pool }

func (p pgTripAnalytics) tripCounts(ctx context.Context) (int, int, int, error) {
	var c7, c30, active int
	err := p.pool.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE created_at >= now() - interval '7 days'),
			count(*) FILTER (WHERE created_at >= now() - interval '30 days'),
			count(*) FILTER (WHERE start_date <= (now() AT TIME ZONE 'Asia/Colombo')::date
				AND COALESCE(end_date, start_date) >= (now() AT TIME ZONE 'Asia/Colombo')::date)
		FROM user_trips`).Scan(&c7, &c30, &active)
	return c7, c30, active, err
}

func (p pgTripAnalytics) topDestinations(ctx context.Context, limit int) ([]tripDestinationCount, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT destination_id, count(*)
		FROM trip_stops
		WHERE destination_id IS NOT NULL AND destination_id <> ''
		GROUP BY destination_id
		ORDER BY count(*) DESC, destination_id
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tripDestinationCount{}
	for rows.Next() {
		var d tripDestinationCount
		if err := rows.Scan(&d.DestinationID, &d.Stops); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// slotFeedback counts picks and skips per slot over the last 30 days.
func (p pgTripAnalytics) slotFeedback(ctx context.Context) ([]tripSlotFeedbackCounts, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT slot,
			count(*) FILTER (WHERE action = 'pick'),
			count(*) FILTER (WHERE action = 'skip')
		FROM trip_feedback
		WHERE created_at >= now() - interval '30 days'
		GROUP BY slot
		ORDER BY slot`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tripSlotFeedbackCounts{}
	for rows.Next() {
		var s tripSlotFeedbackCounts
		if err := rows.Scan(&s.Slot, &s.Picks, &s.Skips); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// handleAdminTripAnalytics: GET /admin/trips/analytics.
func (s *Server) handleAdminTripAnalytics(w http.ResponseWriter, r *http.Request) {
	if s.Store == nil || s.Store.Pool == nil {
		writeJSON(w, http.StatusOK, unavailableTripAnalytics())
		return
	}
	out, err := buildTripAnalytics(r.Context(), pgTripAnalytics{pool: s.Store.Pool})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// registerAdminTripRoutes adds the trip analytics route to the admin group.
func (s *Server) registerAdminTripRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission("settings.view")).Get("/admin/trips/analytics", s.handleAdminTripAnalytics)
}
