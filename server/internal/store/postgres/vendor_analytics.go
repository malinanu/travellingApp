package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// InsertPlaceEvents stores a batch of traveller interactions in one round
// trip. The join drops unknown place IDs (the app can't invent places);
// spots no business has claimed are kept, with vendor_id NULL, so staff can
// show an unregistered business its numbers (see PlacePerformance).
// vendor_id is copied from the place, and user_id is kept only when that
// user has usage analytics on. Repeat taps by one person are written with
// counted = false (see markCountedEvents). Returns how many rows were
// written.
func (s *Store) InsertPlaceEvents(ctx context.Context, events []domain.PlaceEvent) (int64, error) {
	return s.insertPlaceEvents(ctx, events, true)
}

func (s *Store) insertPlaceEvents(ctx context.Context, events []domain.PlaceEvent, emitOutbox bool) (int64, error) {
	if len(events) == 0 {
		return 0, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("insertPlaceEvents: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	actorKeys, err := placeEventActorKeys(ctx, tx, events)
	if err != nil {
		return 0, err
	}
	counted, err := markCountedTx(ctx, tx, events, actorKeys)
	if err != nil {
		return 0, err
	}

	placeIDs := make([]string, len(events))
	kinds := make([]string, len(events))
	sources := make([]string, len(events))
	userIDs := make([]*string, len(events))
	keys := make([]*string, len(events))
	ats := make([]time.Time, len(events))
	for i, e := range events {
		placeIDs[i], kinds[i], sources[i], ats[i] = e.PlaceID, e.Kind, e.Source, e.At
		if e.UserID != "" {
			u := e.UserID
			userIDs[i] = &u
			if k := actorKeys[e.UserID]; k != "" {
				keys[i] = &k
			}
		}
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO place_events (place_id, vendor_id, kind, source, user_id, created_at, actor_key, counted)
		SELECT e.place_id, p.vendor_id, e.kind, e.source,
		       CASE WHEN u.usage_analytics THEN u.id END, e.at, e.actor_key, e.counted
		FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::timestamptz[], $6::text[], $7::boolean[])
		     AS e(place_id, kind, source, user_id, at, actor_key, counted)
		JOIN places p ON p.id = e.place_id
		LEFT JOIN users u ON u.id = e.user_id`,
		placeIDs, kinds, sources, userIDs, ats, keys, counted)
	if err != nil {
		return 0, wrapErr("insertPlaceEvents: insert into place_events", err)
	}
	n := tag.RowsAffected()
	if n > 0 && emitOutbox {
		if _, err := insertOutboxEvent(ctx, tx, domain.TopicAnalytics, events[0].PlaceID, "analytics.place_events_ingested", map[string]any{
			"accepted":      n,
			"submitted":     len(events),
			"samplePlaceId": events[0].PlaceID,
		}); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, wrapErr("insertPlaceEvents: commit", err)
	}
	return n, nil
}

// RecordOfferView writes an offer_view event for the offer's vendor place, so
// offer views get a date (offers.views is only an all-time counter). Repeat
// views by the same person merge like any other event.
func (s *Store) RecordOfferView(ctx context.Context, offerID, userID string) error {
	rows, err := s.Pool.Query(ctx, `
		SELECT p.id FROM offers o JOIN places p ON p.vendor_id = o.vendor_id WHERE o.id = $1`, offerID)
	if err != nil {
		return wrapErr("RecordOfferView: select from offers", err)
	}
	placeIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return wrapErr("RecordOfferView: read rows", err)
	}
	now := time.Now()
	events := make([]domain.PlaceEvent, 0, len(placeIDs))
	for _, id := range placeIDs {
		events = append(events, domain.PlaceEvent{PlaceID: id, Kind: domain.PlaceEventOfferView, Source: "drawer", UserID: userID, At: now})
	}
	_, err = s.insertPlaceEvents(ctx, events, false)
	return err
}

// colomboDayBounds turns two Colombo calendar dates into the UTC instants
// that bracket them: [from 00:00, to+1 00:00).
func colomboDayBounds(from, to time.Time) (time.Time, time.Time) {
	f := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, domain.ColomboTZ)
	t := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, domain.ColomboTZ).AddDate(0, 0, 1)
	return f, t
}

// VendorDailySeries returns one row per Colombo day from..to inclusive,
// zero-filled, combining app events with claims, redemptions, bookings and
// check-ins. Cancelled bookings and voided claims are not counted.
func (s *Store) VendorDailySeries(ctx context.Context, vendorID string, from, to time.Time) ([]domain.VendorDay, error) {
	start, end := colomboDayBounds(from, to)
	rows, err := s.Pool.Query(ctx, `
		WITH days AS (
			SELECT d::date AS day
			FROM generate_series(($2::timestamptz AT TIME ZONE 'Asia/Colombo')::date,
			                     ($3::timestamptz AT TIME ZONE 'Asia/Colombo')::date - 1,
			                     interval '1 day') d
		),
		ev AS (
			SELECT (created_at AT TIME ZONE 'Asia/Colombo')::date AS day,
			       count(*) FILTER (WHERE kind = 'impression')   AS impressions,
			       count(*) FILTER (WHERE kind = 'profile_view') AS views,
			       count(*) FILTER (WHERE kind = 'directions')   AS directions,
			       count(*) FILTER (WHERE kind = 'call')         AS calls,
			       count(*) FILTER (WHERE kind = 'website')      AS websites,
			       count(*) FILTER (WHERE kind = 'social')       AS socials,
			       count(*) FILTER (WHERE kind = 'offer_view')   AS offer_views
			FROM place_events
			WHERE vendor_id = $1 AND counted AND created_at >= $2 AND created_at < $3
			GROUP BY 1
		),
		cl AS (
			SELECT (claimed_at AT TIME ZONE 'Asia/Colombo')::date AS day, count(*) AS n
			FROM claims
			WHERE vendor_id = $1 AND claimed_at >= $2 AND claimed_at < $3 AND status <> 'void'
			GROUP BY 1
		),
		rd AS (
			SELECT (redeemed_at AT TIME ZONE 'Asia/Colombo')::date AS day, count(*) AS n
			FROM claims
			WHERE vendor_id = $1 AND redeemed_at >= $2 AND redeemed_at < $3 AND status <> 'void'
			GROUP BY 1
		),
		bk AS (
			SELECT (created_at AT TIME ZONE 'Asia/Colombo')::date AS day, count(*) AS n
			FROM bookings
			WHERE vendor_id = $1 AND created_at >= $2 AND created_at < $3 AND status <> 'cancelled'
			GROUP BY 1
		),
		ck AS (
			SELECT (c.created_at AT TIME ZONE 'Asia/Colombo')::date AS day, count(*) AS n
			FROM checkins c JOIN places p ON p.id = c.place_id
			WHERE p.vendor_id = $1 AND c.created_at >= $2 AND c.created_at < $3
			GROUP BY 1
		)
		SELECT days.day,
		       COALESCE(ev.impressions, 0), COALESCE(ev.views, 0), COALESCE(ev.directions, 0),
		       COALESCE(ev.calls, 0), COALESCE(ev.websites, 0), COALESCE(ev.socials, 0),
		       COALESCE(ev.offer_views, 0),
		       COALESCE(cl.n, 0), COALESCE(rd.n, 0), COALESCE(bk.n, 0), COALESCE(ck.n, 0)
		FROM days
		LEFT JOIN ev ON ev.day = days.day
		LEFT JOIN cl ON cl.day = days.day
		LEFT JOIN rd ON rd.day = days.day
		LEFT JOIN bk ON bk.day = days.day
		LEFT JOIN ck ON ck.day = days.day
		ORDER BY days.day`, vendorID, start, end)
	if err != nil {
		return nil, wrapErr("VendorDailySeries: query days", err)
	}
	defer rows.Close()
	var out []domain.VendorDay
	for rows.Next() {
		var d domain.VendorDay
		var day time.Time
		if err := rows.Scan(&day, &d.Impressions, &d.ProfileViews, &d.Directions, &d.Calls,
			&d.Websites, &d.Socials, &d.OfferViews, &d.Claims, &d.Redemptions, &d.Bookings, &d.Checkins); err != nil {
			return nil, wrapErr("VendorDailySeries: read row", err)
		}
		d.Day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, domain.ColomboTZ)
		out = append(out, d)
	}
	return out, rows.Err()
}

// VendorHourly counts visits-intent activity (drawer opens, redemptions and
// check-ins) per Colombo hour of day since `since`. Index = hour 0..23.
func (s *Store) VendorHourly(ctx context.Context, vendorID string, since time.Time) ([24]int, error) {
	var out [24]int
	rows, err := s.Pool.Query(ctx, `
		SELECT h, count(*) FROM (
			SELECT extract(hour FROM created_at AT TIME ZONE 'Asia/Colombo')::int AS h
			FROM place_events WHERE vendor_id = $1 AND kind = 'profile_view' AND counted AND created_at >= $2
			UNION ALL
			SELECT extract(hour FROM redeemed_at AT TIME ZONE 'Asia/Colombo')::int
			FROM claims WHERE vendor_id = $1 AND redeemed_at >= $2 AND status <> 'void'
			UNION ALL
			SELECT extract(hour FROM c.created_at AT TIME ZONE 'Asia/Colombo')::int
			FROM checkins c JOIN places p ON p.id = c.place_id
			WHERE p.vendor_id = $1 AND c.created_at >= $2
		) x GROUP BY h`, vendorID, since)
	if err != nil {
		return out, wrapErr("VendorHourly: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h, n int
		if err := rows.Scan(&h, &n); err != nil {
			return out, wrapErr("VendorHourly: read row", err)
		}
		if h >= 0 && h < 24 {
			out[h] = n
		}
	}
	return out, rows.Err()
}

// MinBenchmarkCohort is the smallest number of approved vendors a category
// needs before its median is shown to anyone. Below it a "median" would be
// close to one competitor's real numbers.
const MinBenchmarkCohort = 5

// WeeklyProfileViews returns `weeks` 7-day profile-view totals ending at
// `end`, oldest first, for the vendor and for the median approved vendor in
// the same category (zeros included, so quiet vendors pull the median down
// honestly). cat is nil when the category has fewer than MinBenchmarkCohort
// approved vendors.
func (s *Store) WeeklyProfileViews(ctx context.Context, vendorID, category string, weeks int, end time.Time) (you []int, cat []float64, err error) {
	you = make([]int, weeks)
	rows, err := s.Pool.Query(ctx, `
		SELECT floor(extract(epoch FROM ($3::timestamptz - created_at)) / 604800)::int AS w, count(*)
		FROM place_events
		WHERE vendor_id = $1 AND kind = 'profile_view' AND counted
		  AND created_at < $3 AND created_at >= $3::timestamptz - make_interval(days => 7 * $2)
		GROUP BY w`, vendorID, weeks, end)
	if err != nil {
		return nil, nil, wrapErr("WeeklyProfileViews: select from place_events", err)
	}
	for rows.Next() {
		var w, n int
		if err := rows.Scan(&w, &n); err != nil {
			rows.Close()
			return nil, nil, wrapErr("WeeklyProfileViews: read row", err)
		}
		if w >= 0 && w < weeks {
			you[weeks-1-w] = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, wrapErr("WeeklyProfileViews: read rows", err)
	}

	var cohort int
	if err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM vendors WHERE status = 'approved' AND category = $1`, category).Scan(&cohort); err != nil {
		return nil, nil, wrapErr("WeeklyProfileViews: select from vendors", err)
	}
	if cohort < MinBenchmarkCohort {
		return you, nil, nil
	}
	cat = make([]float64, weeks)
	rows, err = s.Pool.Query(ctx, `
		WITH v AS (SELECT id FROM vendors WHERE status = 'approved' AND category = $1),
		     w AS (SELECT generate_series(0, $2 - 1) AS w),
		     counts AS (
			SELECT e.vendor_id,
			       floor(extract(epoch FROM ($3::timestamptz - e.created_at)) / 604800)::int AS w,
			       count(*) AS n
			FROM place_events e JOIN v ON v.id = e.vendor_id
			WHERE e.kind = 'profile_view' AND e.counted AND e.created_at < $3
			  AND e.created_at >= $3::timestamptz - make_interval(days => 7 * $2)
			GROUP BY 1, 2
		     )
		SELECT w.w, percentile_cont(0.5) WITHIN GROUP (ORDER BY COALESCE(c.n, 0))
		FROM v CROSS JOIN w
		LEFT JOIN counts c ON c.vendor_id = v.id AND c.w = w.w
		GROUP BY w.w`, category, weeks, end)
	if err != nil {
		return nil, nil, wrapErr("WeeklyProfileViews: query v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var w int
		var median float64
		if err := rows.Scan(&w, &median); err != nil {
			return nil, nil, wrapErr("WeeklyProfileViews: read row", err)
		}
		if w >= 0 && w < weeks {
			cat[weeks-1-w] = median
		}
	}
	return you, cat, rows.Err()
}

// ActiveOfferCount counts a vendor's live offers.
func (s *Store) ActiveOfferCount(ctx context.Context, vendorID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM offers WHERE vendor_id = $1 AND status = 'live'`, vendorID).Scan(&n)
	return n, wrapErr("ActiveOfferCount: select from offers", err)
}

// CommittedOfferCount counts the offers that use one of a vendor's plan
// slots: live, ending and scheduled (and not taken down). excludeID leaves
// out the offer being edited; pass "" to count them all.
func (s *Store) CommittedOfferCount(ctx context.Context, vendorID, excludeID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM offers
		WHERE vendor_id = $1 AND status IN ('live', 'ending', 'scheduled')
		  AND taken_down_at IS NULL AND id <> $2`, vendorID, excludeID).Scan(&n)
	return n, wrapErr("CommittedOfferCount: select from offers", err)
}

// TopOfferSince returns the title and redemptions of the vendor's offer with
// the most redemptions since `since` ("" when none were redeemed).
func (s *Store) TopOfferSince(ctx context.Context, vendorID string, since time.Time) (string, int, error) {
	var title string
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT o.title, count(*) FROM claims c JOIN offers o ON o.id = c.offer_id
		WHERE c.vendor_id = $1 AND c.redeemed_at >= $2 AND c.status <> 'void'
		GROUP BY o.id, o.title ORDER BY count(*) DESC, o.title LIMIT 1`, vendorID, since).Scan(&title, &n)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil
	}
	return title, n, wrapErr("TopOfferSince: select from claims", err)
}

// VendorOwner returns the vendor's owner account. domain.Vendor.Owner is the
// owner's display name, not a user id, so it can't be used for lookups.
func (s *Store) VendorOwner(ctx context.Context, vendorID string) (domain.User, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users
		WHERE vendor_id = $1 AND vendor_role = 'owner' ORDER BY created_at ASC LIMIT 1`, vendorID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, ErrNotFound
	}
	return u, err
}

// LastFlashSale returns when the vendor last sent a flash sale (zero time if
// never).
func (s *Store) LastFlashSale(ctx context.Context, vendorID string) (time.Time, int, error) {
	var at time.Time
	var pct int
	err := s.Pool.QueryRow(ctx, `SELECT sent_at, discount_pct FROM vendor_flash_sales
		WHERE vendor_id = $1 ORDER BY sent_at DESC LIMIT 1`, vendorID).Scan(&at, &pct)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, 0, nil
	}
	return at, pct, wrapErr("LastFlashSale: select from vendor_flash_sales", err)
}

// FlashSaleResult says whether RecordFlashSaleIfAllowed recorded a send.
type FlashSaleResult int

const (
	FlashSaleRecorded FlashSaleResult = iota
	// FlashSaleCoolingDown: one was sent within the cooldown.
	FlashSaleCoolingDown
	// FlashSaleMonthlyLimit: the plan's sends for this month are used up.
	FlashSaleMonthlyLimit
)

// RecordFlashSaleIfAllowed inserts a send unless one exists within cooldown
// or the vendor already sent monthlyLimit since monthStart (a negative
// limit means unlimited). A per-vendor advisory lock makes the checks and
// the insert one step, so two quick taps can't both get through.
func (s *Store) RecordFlashSaleIfAllowed(ctx context.Context, vendorID string, discountPct int, cooldown time.Duration, monthlyLimit int, monthStart time.Time) (FlashSaleResult, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("RecordFlashSaleIfAllowed: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('flash_sale:' || $1))`, vendorID); err != nil {
		return 0, wrapErr("RecordFlashSaleIfAllowed: select", err)
	}
	var recent bool
	var thisMonth int
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(bool_or(sent_at > now() - make_interval(secs => $2)), false),
		       count(*) FILTER (WHERE sent_at >= $3)
		FROM vendor_flash_sales WHERE vendor_id = $1`,
		vendorID, cooldown.Seconds(), monthStart).Scan(&recent, &thisMonth); err != nil {
		return 0, wrapErr("RecordFlashSaleIfAllowed: select from vendor_flash_sales", err)
	}
	if recent {
		return FlashSaleCoolingDown, nil
	}
	if monthlyLimit >= 0 && thisMonth >= monthlyLimit {
		return FlashSaleMonthlyLimit, nil
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO vendor_flash_sales (vendor_id, discount_pct) VALUES ($1, $2)`, vendorID, discountPct); err != nil {
		return 0, wrapErr("RecordFlashSaleIfAllowed: insert into vendor_flash_sales", err)
	}
	return FlashSaleRecorded, tx.Commit(ctx)
}

// FlashSalesSince counts the vendor's flash sale sends since since.
func (s *Store) FlashSalesSince(ctx context.Context, vendorID string, since time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM vendor_flash_sales WHERE vendor_id = $1 AND sent_at >= $2`, vendorID, since).Scan(&n)
	return n, wrapErr("FlashSalesSince: select from vendor_flash_sales", err)
}

// nearbyTravellersCTE selects distinct users whose presence cell (degrees x
// 100, see 048_traveller_presence) on day $4 has its centre within $3 km of
// ($1, $2). A degree of latitude is ~111.32 km; longitude shrinks by cos(lat).
const nearbyTravellersCTE = `
	WITH near AS (
		SELECT DISTINCT tp.user_id
		FROM traveller_presence tp
		WHERE tp.day = $4::date
		  AND tp.cell_lat BETWEEN floor(($1 - $3 / 111.32) * 100) AND ceil(($1 + $3 / 111.32) * 100)
		  AND 111.32 * sqrt(power(tp.cell_lat / 100.0 + 0.005 - $1, 2)
		        + power((tp.cell_lng / 100.0 + 0.005 - $2) * cos(radians($1)), 2)) <= $3
	)`

// FlashReach counts travellers seen near the point today, how many are
// nomads or surfers, and how many have the "nearby flash sales" push
// switch on and so would actually get a flash sale push.
func (s *Store) FlashReach(ctx context.Context, lat, lng, radiusKm float64, day time.Time) (domain.FlashReach, error) {
	var r domain.FlashReach
	err := s.Pool.QueryRow(ctx, nearbyTravellersCTE+`
		SELECT count(*),
		       count(*) FILTER (WHERE u.travel_style ? 'nomad'),
		       count(*) FILTER (WHERE u.travel_style ? 'surf'),
		       count(*) FILTER (WHERE `+flashSaleAudienceSQL+`)
		FROM near JOIN users u ON u.id = near.user_id`,
		lat, lng, radiusKm, day.Format("2006-01-02")).Scan(&r.InRange, &r.Nomads, &r.Surfers, &r.Reachable)
	return r, wrapErr("FlashReach: query row", err)
}

// ClaimVendorReportWeek records that this week's report is being sent.
// Returns false if it was already claimed (sent, or in flight elsewhere).
func (s *Store) ClaimVendorReportWeek(ctx context.Context, vendorID string, weekStart time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO vendor_report_sends (vendor_id, week_start)
		VALUES ($1, $2::date) ON CONFLICT DO NOTHING`, vendorID, weekStart.Format("2006-01-02"))
	if err != nil {
		return false, wrapErr("ClaimVendorReportWeek: insert into vendor_report_sends", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseVendorReportWeek undoes a claim when sending failed, so the next
// scheduler run retries instead of skipping the week.
func (s *Store) ReleaseVendorReportWeek(ctx context.Context, vendorID string, weekStart time.Time) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM vendor_report_sends WHERE vendor_id = $1 AND week_start = $2::date`,
		vendorID, weekStart.Format("2006-01-02"))
	return wrapErr("ReleaseVendorReportWeek: delete from vendor_report_sends", err)
}

// VendorPlaceProfile is a vendor-linked place with the vendor profile its
// opening hours come from.
type VendorPlaceProfile struct {
	PlaceID string
	Profile []byte
	Hours   string
	OpenNow bool
}

// VendorPlaceProfiles lists every place linked to a vendor, with the
// vendor's profile and the hours/openNow currently stored on the place.
func (s *Store) VendorPlaceProfiles(ctx context.Context) ([]VendorPlaceProfile, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT p.id, COALESCE(v.profile, '{}'::jsonb),
		       COALESCE(p.data->>'hours', ''), CASE WHEN jsonb_typeof(p.data->'openNow') = 'boolean' THEN (p.data->>'openNow')::boolean ELSE false END
		FROM places p JOIN vendors v ON v.id = p.vendor_id`)
	if err != nil {
		return nil, wrapErr("VendorPlaceProfiles: select from places", err)
	}
	defer rows.Close()
	var out []VendorPlaceProfile
	for rows.Next() {
		var p VendorPlaceProfile
		if err := rows.Scan(&p.PlaceID, &p.Profile, &p.Hours, &p.OpenNow); err != nil {
			return nil, wrapErr("VendorPlaceProfiles: read row", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPlaceOpenState updates only a place's "hours" and "openNow" fields.
func (s *Store) SetPlaceOpenState(ctx context.Context, placeID, hours string, openNow bool) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE places
		SET data = jsonb_set(jsonb_set(data, '{hours}', to_jsonb($2::text)), '{openNow}', to_jsonb($3::boolean))
		WHERE id = $1`, placeID, hours, openNow)
	return wrapErr("SetPlaceOpenState: update places", err)
}
