package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Business performance report: what Spotto users did with one spot over a
// period, registered business or not, for staff to show the owner on a
// sales visit. Every count is deduped (place_events.counted).

// PlaceEventTotals are one spot's deduped event counts over a period.
type PlaceEventTotals struct {
	Impressions    int `json:"impressions"`
	ProfileViews   int `json:"profileViews"`
	UniqueVisitors int `json:"uniqueVisitors"` // different people who opened the profile
	Directions     int `json:"directions"`
	Calls          int `json:"calls"`
	Websites       int `json:"websites"`
	Socials        int `json:"socials"`
	OfferViews     int `json:"offerViews"`
}

// Actions is every tap that shows intent to visit or get in touch.
func (t PlaceEventTotals) Actions() int { return t.Directions + t.Calls + t.Websites + t.Socials }

// PlaceDay is one Colombo day of a spot's activity.
type PlaceDay struct {
	Day string `json:"day"` // YYYY-MM-DD, Asia/Colombo
	PlaceEventTotals
}

// placeTotalsSelect aggregates counted place_events for place $1 in
// [$2, $3). Unique visitors are different people who opened the profile:
// actor_key where present, else the kept user id. Old anonymous rows can't
// be told apart, so they don't add to it.
const placeTotalsSelect = `
	count(*) FILTER (WHERE kind = 'impression') AS impressions,
	count(*) FILTER (WHERE kind = 'profile_view') AS views,
	count(DISTINCT COALESCE(actor_key, 'u:' || user_id)) FILTER (WHERE kind = 'profile_view') AS uniques,
	count(*) FILTER (WHERE kind = 'directions') AS directions,
	count(*) FILTER (WHERE kind = 'call') AS calls,
	count(*) FILTER (WHERE kind = 'website') AS websites,
	count(*) FILTER (WHERE kind = 'social') AS socials,
	count(*) FILTER (WHERE kind = 'offer_view') AS offer_views`

// PlaceEventTotalsBetween sums one spot's deduped events in [from, to).
func (s *Store) PlaceEventTotalsBetween(ctx context.Context, placeID string, from, to time.Time) (PlaceEventTotals, error) {
	var t PlaceEventTotals
	err := s.Pool.QueryRow(ctx, `SELECT `+placeTotalsSelect+`
		FROM place_events WHERE place_id = $1 AND counted AND created_at >= $2 AND created_at < $3`,
		placeID, from, to).Scan(&t.Impressions, &t.ProfileViews, &t.UniqueVisitors, &t.Directions,
		&t.Calls, &t.Websites, &t.Socials, &t.OfferViews)
	return t, wrapErr("PlaceEventTotalsBetween: query row", err)
}

// PlaceDailySeries returns one zero-filled row per Colombo day in
// [from, to), where from and to are Colombo midnights.
func (s *Store) PlaceDailySeries(ctx context.Context, placeID string, from, to time.Time) ([]PlaceDay, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH days AS (
			SELECT d::date AS day
			FROM generate_series(($2::timestamptz AT TIME ZONE 'Asia/Colombo')::date,
			                     ($3::timestamptz AT TIME ZONE 'Asia/Colombo')::date - 1,
			                     interval '1 day') d
		),
		ev AS (
			SELECT (created_at AT TIME ZONE 'Asia/Colombo')::date AS day, `+placeTotalsSelect+`
			FROM place_events
			WHERE place_id = $1 AND counted AND created_at >= $2 AND created_at < $3
			GROUP BY 1
		)
		SELECT to_char(days.day, 'YYYY-MM-DD'),
		       COALESCE(ev.impressions, 0), COALESCE(ev.views, 0), COALESCE(ev.uniques, 0),
		       COALESCE(ev.directions, 0), COALESCE(ev.calls, 0), COALESCE(ev.websites, 0),
		       COALESCE(ev.socials, 0), COALESCE(ev.offer_views, 0)
		FROM days LEFT JOIN ev ON ev.day = days.day
		ORDER BY days.day`, placeID, from, to)
	if err != nil {
		return nil, wrapErr("PlaceDailySeries: query", err)
	}
	defer rows.Close()
	out := []PlaceDay{}
	for rows.Next() {
		var d PlaceDay
		if err := rows.Scan(&d.Day, &d.Impressions, &d.ProfileViews, &d.UniqueVisitors, &d.Directions,
			&d.Calls, &d.Websites, &d.Socials, &d.OfferViews); err != nil {
			return nil, wrapErr("PlaceDailySeries: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PeerComparison is how one spot did against similar spots nearby: same
// category (or type when it has none), within RadiusKm, not hidden or
// merged. Medians include spots with no activity, so quiet ones pull the
// median down honestly. Available is false below MinBenchmarkCohort peers,
// where a "median" would be close to one competitor's real numbers.
type PeerComparison struct {
	Available     bool    `json:"available"`
	Category      string  `json:"category"`
	RadiusKm      float64 `json:"radiusKm"`
	Peers         int     `json:"peers"`
	MedianViews   float64 `json:"medianViews"`
	MedianActions float64 `json:"medianActions"`
	// BeatsViewsPct / BeatsActionsPct: the share of peers this spot did
	// better than, 0-100.
	BeatsViewsPct   int `json:"beatsViewsPct"`
	BeatsActionsPct int `json:"beatsActionsPct"`
}

// peerRadiiKm are tried in order until one has enough peers.
var peerRadiiKm = []float64{3, 10}

// PlacePeerComparison compares the spot's deduped profile views and action
// taps in [from, to) with similar spots nearby.
func (s *Store) PlacePeerComparison(ctx context.Context, placeID string, lat, lng float64, category string, views, actions int, from, to time.Time) (PeerComparison, error) {
	c := PeerComparison{Category: category}
	if category == "" || (lat == 0 && lng == 0) {
		return c, nil
	}
	for _, radius := range peerRadiiKm {
		c.RadiusKm = radius
		var beatsViews, beatsActions int
		err := s.Pool.QueryRow(ctx, `
			WITH peers AS (
				SELECT p.id FROM places p
				WHERE p.id <> $1 AND p.hidden_at IS NULL AND p.merged_into IS NULL
				  AND COALESCE(NULLIF(p.data->>'categoryId', ''), p.data->>'type', '') = $4
				  AND jsonb_typeof(p.data->'lat') = 'number' AND jsonb_typeof(p.data->'lng') = 'number'
				  AND (p.data->>'lat')::float8 BETWEEN $2 - $5 / 111.32 AND $2 + $5 / 111.32
				  AND 111.32 * sqrt(power((p.data->>'lat')::float8 - $2, 2)
				        + power(((p.data->>'lng')::float8 - $3) * cos(radians($2)), 2)) <= $5
			),
			counts AS (
				SELECT e.place_id,
				       count(*) FILTER (WHERE e.kind = 'profile_view') AS views,
				       count(*) FILTER (WHERE e.kind IN ('directions', 'call', 'website', 'social')) AS actions
				FROM place_events e JOIN peers ON peers.id = e.place_id
				WHERE e.counted AND e.created_at >= $6 AND e.created_at < $7
				GROUP BY 1
			)
			SELECT count(*),
			       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY COALESCE(c.views, 0)), 0),
			       COALESCE(percentile_cont(0.5) WITHIN GROUP (ORDER BY COALESCE(c.actions, 0)), 0),
			       count(*) FILTER (WHERE COALESCE(c.views, 0) < $8),
			       count(*) FILTER (WHERE COALESCE(c.actions, 0) < $9)
			FROM peers LEFT JOIN counts c ON c.place_id = peers.id`,
			placeID, lat, lng, category, radius, from, to, views, actions).
			Scan(&c.Peers, &c.MedianViews, &c.MedianActions, &beatsViews, &beatsActions)
		if err != nil {
			return c, wrapErr("PlacePeerComparison: query peers", err)
		}
		if c.Peers >= MinBenchmarkCohort {
			c.Available = true
			c.BeatsViewsPct = beatsViews * 100 / c.Peers
			c.BeatsActionsPct = beatsActions * 100 / c.Peers
			return c, nil
		}
	}
	// Not enough peers even at the widest radius: report the size only.
	c.MedianViews, c.MedianActions = 0, 0
	return c, nil
}

// MinAreaAudience is the fewest different people the area count may show.
// Below it the report says "fewer than" instead of a number, so a quiet
// area can't point at a handful of individuals.
const MinAreaAudience = 10

// AreaAudienceRadiusKm is how far from the spot the area count looks.
// Presence is stored as ~1.1 km cells (048_traveller_presence), so this is
// roughly "the spot's own cell and the edges of its neighbours", not
// "walked past the door".
const AreaAudienceRadiusKm = 1.0

// AreaAudience is how many Spotto users were around the spot: people who
// opened the app within about AreaAudienceRadiusKm on a day in the period.
// Only travellers with usage analytics on are stored at all (switching it
// off deletes their presence). Counts are aggregate only; Hidden means the
// number of people was below MinAreaAudience and both counts are 0.
type AreaAudience struct {
	RadiusKm   float64 `json:"radiusKm"`
	MinShown   int     `json:"minShown"`
	Hidden     bool    `json:"hidden"`
	People     int     `json:"people"`     // different people over the period
	PersonDays int     `json:"personDays"` // sum over days of people that day
}

// PlaceAreaAudience counts the people near (lat, lng) on Colombo days
// fromDay..toDay inclusive.
func (s *Store) PlaceAreaAudience(ctx context.Context, lat, lng float64, fromDay, toDay time.Time) (AreaAudience, error) {
	a := AreaAudience{RadiusKm: AreaAudienceRadiusKm, MinShown: MinAreaAudience}
	if lat == 0 && lng == 0 {
		a.Hidden = true
		return a, nil
	}
	err := s.Pool.QueryRow(ctx, `
		WITH near AS (
			SELECT DISTINCT tp.user_id, tp.day
			FROM traveller_presence tp JOIN users u ON u.id = tp.user_id
			WHERE tp.day BETWEEN $4::date AND $5::date
			  AND u.usage_analytics AND u.role = 'traveller'
			  AND tp.cell_lat BETWEEN floor(($1 - $3 / 111.32) * 100) AND ceil(($1 + $3 / 111.32) * 100)
			  AND 111.32 * sqrt(power(tp.cell_lat / 100.0 + 0.005 - $1, 2)
			        + power((tp.cell_lng / 100.0 + 0.005 - $2) * cos(radians($1)), 2)) <= $3
		)
		SELECT count(DISTINCT user_id), count(*) FROM near`,
		lat, lng, AreaAudienceRadiusKm, fromDay.Format("2006-01-02"), toDay.Format("2006-01-02")).
		Scan(&a.People, &a.PersonDays)
	if err != nil {
		return a, wrapErr("PlaceAreaAudience: query near", err)
	}
	if a.People < MinAreaAudience {
		a.Hidden, a.People, a.PersonDays = true, 0, 0
	}
	return a, nil
}

// PlaceVendorInfo is the business behind a spot, if any.
type PlaceVendorInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Tier   string `json:"tier"`
}

// PlaceVendor loads the vendor linked to a spot (ok false when none).
func (s *Store) PlaceVendor(ctx context.Context, vendorID string) (PlaceVendorInfo, bool, error) {
	var v PlaceVendorInfo
	err := s.Pool.QueryRow(ctx, `SELECT id, name, status, COALESCE(tier, '') FROM vendors WHERE id = $1`, vendorID).
		Scan(&v.ID, &v.Name, &v.Status, &v.Tier)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, false, nil
	}
	if err != nil {
		return v, false, wrapErr("PlaceVendor: select from vendors", err)
	}
	return v, true, nil
}

// colomboMidnight is t's Colombo calendar day at 00:00.
func colomboMidnight(t time.Time) time.Time {
	t = t.In(domain.ColomboTZ)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, domain.ColomboTZ)
}

// ReportPeriod is a report's window: Days Colombo days ending today.
type ReportPeriod struct {
	Days int
	From time.Time // Colombo midnight, inclusive
	To   time.Time // Colombo midnight after today, exclusive
}

// NewReportPeriod builds the window of `days` days ending today (Colombo),
// and Previous gives the same-length window right before it.
func NewReportPeriod(now time.Time, days int) ReportPeriod {
	to := colomboMidnight(now).AddDate(0, 0, 1)
	return ReportPeriod{Days: days, From: to.AddDate(0, 0, -days), To: to}
}

// Previous is the same-length window just before p.
func (p ReportPeriod) Previous() ReportPeriod {
	return ReportPeriod{Days: p.Days, From: p.From.AddDate(0, 0, -p.Days), To: p.From}
}

// LastDay is the period's final Colombo day.
func (p ReportPeriod) LastDay() time.Time { return p.To.AddDate(0, 0, -1) }
