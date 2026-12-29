package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Trips on the server (user_trips, trip_stops, trip_items, trip_feedback;
// migration 140). Every read and write is scoped to the trip's owner: a
// trip that isn't the caller's reads as ErrNotFound.

// tripRegion is a trip area the app knows, with its centre. Same list and
// order as kRegionCoordinates in app/lib/data/catalog/trip_catalog.dart,
// and as the region list in migration 140.
type tripRegion struct {
	id       string
	lat, lng float64
}

var tripRegions = []tripRegion{
	{"colombo", 6.9271, 79.8612}, {"negombo", 7.2008, 79.8737}, {"galle", 6.0535, 80.2210},
	{"unawatuna", 6.0174, 80.2489}, {"ahangama", 5.9736, 80.3653}, {"weligama", 5.9750, 80.4297},
	{"mirissa", 5.9483, 80.4716}, {"hiriketiya", 5.9638, 80.7069}, {"tangalle", 6.0240, 80.7911},
	{"bentota", 6.4216, 79.9956}, {"hikkaduwa", 6.1395, 80.1063}, {"ella", 6.8667, 81.0466},
	{"kandy", 7.2906, 80.6337}, {"nuwara-eliya", 6.9497, 80.7891}, {"sigiriya", 7.9570, 80.7603},
	{"dambulla", 7.8742, 80.6511}, {"anuradhapura", 8.3114, 80.4037}, {"polonnaruwa", 7.9403, 81.0188},
	{"trincomalee", 8.5874, 81.2152}, {"arugam-bay", 6.8406, 81.8364}, {"pasikudah", 7.9261, 81.5614},
	{"yala", 6.3728, 81.5169}, {"udawalawe", 6.4389, 80.8886}, {"jaffna", 9.6615, 80.0255},
}

// TripRegionCentre returns the centre of a known trip area id.
func TripRegionCentre(id string) (lat, lng float64, ok bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, r := range tripRegions {
		if r.id == id {
			return r.lat, r.lng, true
		}
	}
	return 0, 0, false
}

// tripRegionForLocation matches a typed location ("Nuwara Eliya") to an
// area id the way the app's tripRegionCoords does.
func tripRegionForLocation(loc string) string {
	loc = strings.ToLower(strings.TrimSpace(loc))
	if loc == "" {
		return ""
	}
	for _, r := range tripRegions {
		if loc == r.id || strings.Contains(loc, strings.ReplaceAll(r.id, "-", " ")) {
			return r.id
		}
	}
	return ""
}

// maxTripDays bounds how many days a trip document can describe.
const maxTripDays = 400

// TripDocSummary is what the server reads out of an app trip document.
type TripDocSummary struct {
	Name      string
	StartDate string // "" unless a real YYYY-MM-DD date
	EndDate   string
	Days      int
}

type tripDocDay struct {
	Location string `json:"location"`
	RegionID string `json:"regionId"`
}

type tripDocSegment struct {
	Location string `json:"location"`
	RegionID string `json:"regionId"`
	StartDay int    `json:"startDay"`
	EndDay   int    `json:"endDay"`
}

// parseTripDoc reads a trip document leniently: a field of the wrong type
// is ignored rather than failing the whole document.
func parseTripDoc(doc json.RawMessage) (TripDocSummary, []tripDocDay, []tripDocSegment) {
	var top struct {
		Name      json.RawMessage `json:"name"`
		StartDate json.RawMessage `json:"startDate"`
		Days      json.RawMessage `json:"days"`
		Segments  json.RawMessage `json:"segments"`
	}
	var sum TripDocSummary
	if json.Unmarshal(doc, &top) != nil {
		return sum, nil, nil
	}
	_ = json.Unmarshal(top.Name, &sum.Name)
	var start string
	_ = json.Unmarshal(top.StartDate, &start)
	var rawDays []json.RawMessage
	_ = json.Unmarshal(top.Days, &rawDays)
	days := make([]tripDocDay, len(rawDays))
	for i, rd := range rawDays {
		_ = json.Unmarshal(rd, &days[i])
	}
	var rawSegs []json.RawMessage
	_ = json.Unmarshal(top.Segments, &rawSegs)
	segs := make([]tripDocSegment, 0, len(rawSegs))
	for _, rs := range rawSegs {
		var sg tripDocSegment
		if json.Unmarshal(rs, &sg) == nil && sg.StartDay >= 1 && sg.EndDay >= sg.StartDay {
			segs = append(segs, sg)
		}
	}
	n := len(days)
	for _, sg := range segs {
		if sg.EndDay > n {
			n = sg.EndDay
		}
	}
	if n > maxTripDays {
		n = maxTripDays
	}
	sum.Days = n
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(start)); err == nil {
		sum.StartDate = t.Format("2006-01-02")
		if n > 0 {
			sum.EndDate = t.AddDate(0, 0, n-1).Format("2006-01-02")
		}
	}
	return sum, days, segs
}

// SummarizeTripDoc reads the name, dates and length of a trip document.
func SummarizeTripDoc(doc json.RawMessage) TripDocSummary {
	sum, _, _ := parseTripDoc(doc)
	return sum
}

// DeriveTripStops turns a trip document's segments and day locations into
// ordered stops. A day's place is its segment's (when a segment covers
// it), else the day's own, as the app shows it (Trip.effectiveLocation /
// effectiveRegionId). Back-to-back days in the same place make one stop;
// a day with no place ends the stop. Stops get dates only when the trip
// has a real start date. Same rule as the backfill in migration 140.
func DeriveTripStops(tripID string, doc json.RawMessage) []domain.TripStop {
	sum, days, segs := parseTripDoc(doc)
	start, startErr := time.Parse("2006-01-02", sum.StartDate)
	type dayPlace struct{ dest, loc, key string }
	place := func(i int) dayPlace {
		var loc, rid string
		if i < len(days) {
			loc, rid = days[i].Location, days[i].RegionID
		}
		for _, sg := range segs {
			if i+1 >= sg.StartDay && i+1 <= sg.EndDay {
				if strings.TrimSpace(sg.Location) != "" {
					loc = sg.Location
				}
				if strings.TrimSpace(sg.RegionID) != "" {
					rid = sg.RegionID
				}
				break
			}
		}
		p := dayPlace{dest: strings.ToLower(strings.TrimSpace(rid)), loc: strings.TrimSpace(loc)}
		if p.dest == "" {
			p.dest = tripRegionForLocation(p.loc)
		}
		p.key = p.dest
		if p.key == "" {
			p.key = strings.ToLower(p.loc)
		}
		return p
	}
	stops := []domain.TripStop{}
	var cur *domain.TripStop
	var curKey string
	for i := 0; i < sum.Days; i++ {
		p := place(i)
		if p.key == "" {
			cur = nil
			continue
		}
		if cur == nil || p.key != curKey {
			stops = append(stops, domain.TripStop{
				ID:            fmt.Sprintf("%s-s%d", tripID, len(stops)),
				DestinationID: p.dest,
			})
			cur, curKey = &stops[len(stops)-1], p.key
			if lat, lng, ok := TripRegionCentre(p.dest); ok {
				cur.Lat, cur.Lng = &lat, &lng
			}
			if startErr == nil {
				cur.StartDate = start.AddDate(0, 0, i).Format("2006-01-02")
			}
		}
		if cur.BaseLabel == "" {
			cur.BaseLabel = p.loc
		}
		if startErr == nil {
			cur.EndDate = start.AddDate(0, 0, i).Format("2006-01-02")
		}
	}
	return stops
}

// tripQuerier is what both the pool and a transaction offer.
type tripQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const userTripCols = `id, owner_id, name, COALESCE(to_char(start_date, 'YYYY-MM-DD'), ''),
	COALESCE(to_char(end_date, 'YYYY-MM-DD'), ''), party, interests, budget_tier, pace, is_current,
	created_at, updated_at`

func scanUserTrip(row pgx.Row, withDoc bool) (domain.UserTrip, error) {
	var t domain.UserTrip
	dest := []any{&t.ID, &t.OwnerID, &t.Name, &t.StartDate, &t.EndDate, &t.Party, &t.Interests,
		&t.BudgetTier, &t.Pace, &t.IsCurrent, &t.CreatedAt, &t.UpdatedAt}
	var doc []byte
	if withDoc {
		dest = append(dest, &doc)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return t, ErrNotFound
		}
		return t, wrapErr("scanUserTrip: read row", err)
	}
	if t.Interests == nil {
		t.Interests = []string{}
	}
	if withDoc && len(doc) > 0 {
		t.Doc = json.RawMessage(doc)
	}
	t.Stops = []domain.TripStop{}
	t.Items = []domain.TripItem{}
	return t, nil
}

const tripItemCols = `id, trip_id, to_char(date, 'YYYY-MM-DD'), slot, time_min, COALESCE(place_id, ''),
	COALESCE(content_id, ''), COALESCE(custom, ''), by_user, skipped, created_at`

func scanTripItem(row pgx.Row) (domain.TripItem, string, error) {
	var it domain.TripItem
	var tripID string
	err := row.Scan(&it.ID, &tripID, &it.Date, &it.Slot, &it.Time, &it.PlaceID, &it.ContentID,
		&it.Custom, &it.By, &it.Skipped, &it.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, tripID, ErrNotFound
	}
	return it, tripID, wrapErr("scanTripItem: read row", err)
}

// attachStopsAndItems fills each trip's stops and items.
func attachStopsAndItems(ctx context.Context, q tripQuerier, trips []domain.UserTrip) error {
	if len(trips) == 0 {
		return nil
	}
	ids := make([]string, len(trips))
	byID := make(map[string]*domain.UserTrip, len(trips))
	for i := range trips {
		ids[i] = trips[i].ID
		byID[trips[i].ID] = &trips[i]
	}
	rows, err := q.Query(ctx, `
		SELECT trip_id, id, destination_id, lat, lng, COALESCE(to_char(start_date, 'YYYY-MM-DD'), ''),
			COALESCE(to_char(end_date, 'YYYY-MM-DD'), ''), base_label
		FROM trip_stops WHERE trip_id = ANY($1) ORDER BY trip_id, position`, ids)
	if err != nil {
		return wrapErr("attachStopsAndItems: select from trip_stops", err)
	}
	for rows.Next() {
		var tripID string
		var st domain.TripStop
		if err := rows.Scan(&tripID, &st.ID, &st.DestinationID, &st.Lat, &st.Lng, &st.StartDate, &st.EndDate, &st.BaseLabel); err != nil {
			rows.Close()
			return wrapErr("attachStopsAndItems: read row", err)
		}
		if t := byID[tripID]; t != nil {
			t.Stops = append(t.Stops, st)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return wrapErr("attachStopsAndItems: read rows", err)
	}
	rows, err = q.Query(ctx, `SELECT `+tripItemCols+` FROM trip_items WHERE trip_id = ANY($1)
		ORDER BY trip_id, date, time_min NULLS LAST, created_at`, ids)
	if err != nil {
		return wrapErr("attachStopsAndItems: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		it, tripID, err := scanTripItem(rows)
		if err != nil {
			return err
		}
		if t := byID[tripID]; t != nil {
			t.Items = append(t.Items, it)
		}
	}
	return wrapErr("attachStopsAndItems: read rows", rows.Err())
}

// ListUserTrips returns the owner's trips, current first, then newest
// edited, with stops and items (no documents).
func (s *Store) ListUserTrips(ctx context.Context, ownerID string) ([]domain.UserTrip, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+userTripCols+` FROM user_trips WHERE owner_id=$1
		ORDER BY is_current DESC, updated_at DESC LIMIT 200`, ownerID)
	if err != nil {
		return nil, wrapErr("ListUserTrips: query", err)
	}
	out := []domain.UserTrip{}
	for rows.Next() {
		t, err := scanUserTrip(rows, false)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("ListUserTrips: read rows", err)
	}
	if err := attachStopsAndItems(ctx, s.Pool, out); err != nil {
		return nil, err
	}
	return out, nil
}

// UserTripByID returns one of the owner's trips with its stops, items and
// document; another user's trip is ErrNotFound.
func (s *Store) UserTripByID(ctx context.Context, ownerID, id string) (domain.UserTrip, error) {
	return userTripByID(ctx, s.Pool, ownerID, id)
}

func userTripByID(ctx context.Context, q tripQuerier, ownerID, id string) (domain.UserTrip, error) {
	t, err := scanUserTrip(q.QueryRow(ctx, `SELECT `+userTripCols+`, doc FROM user_trips WHERE id=$1 AND owner_id=$2`,
		id, ownerID), true)
	if err != nil {
		return t, err
	}
	trips := []domain.UserTrip{t}
	if err := attachStopsAndItems(ctx, q, trips); err != nil {
		return t, err
	}
	return trips[0], nil
}

func interestsOrEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// CreateUserTrip stores a new trip for t.OwnerID with its stops. When
// t.IsCurrent it becomes the owner's current trip.
func (s *Store) CreateUserTrip(ctx context.Context, t domain.UserTrip) (domain.UserTrip, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return t, wrapErr("CreateUserTrip: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if t.IsCurrent {
		if _, err := tx.Exec(ctx, `UPDATE user_trips SET is_current=false WHERE owner_id=$1 AND is_current`, t.OwnerID); err != nil {
			return t, wrapErr("CreateUserTrip: update user_trips", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_trips (id, owner_id, name, start_date, end_date, party, interests, budget_tier, pace, is_current, doc)
		VALUES ($1, $2, $3, NULLIF($4, '')::date, NULLIF($5, '')::date, $6, $7, $8, $9, $10, $11)`,
		t.ID, t.OwnerID, t.Name, t.StartDate, t.EndDate, t.Party, interestsOrEmpty(t.Interests), t.BudgetTier, t.Pace,
		t.IsCurrent, orEmptyObj(t.Doc)); err != nil {
		return t, wrapErr("CreateUserTrip: insert into user_trips", err)
	}
	if err := replaceTripStopsTx(ctx, tx, t.ID, t.Stops); err != nil {
		return t, err
	}
	out, err := userTripByID(ctx, tx, t.OwnerID, t.ID)
	if err != nil {
		return t, err
	}
	return out, tx.Commit(ctx)
}

// UpdateUserTrip saves a trip's details (name, dates, party, interests,
// budget, pace, current flag). doc replaces the stored document when not
// nil; stops replace the trip's stops when not nil.
func (s *Store) UpdateUserTrip(ctx context.Context, t domain.UserTrip, doc json.RawMessage, stops []domain.TripStop) (domain.UserTrip, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return t, wrapErr("UpdateUserTrip: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := lockOwnTrip(ctx, tx, t.OwnerID, t.ID); err != nil {
		return t, err
	}
	if t.IsCurrent {
		if _, err := tx.Exec(ctx, `UPDATE user_trips SET is_current=false WHERE owner_id=$1 AND is_current AND id<>$2`,
			t.OwnerID, t.ID); err != nil {
			return t, wrapErr("UpdateUserTrip: update user_trips", err)
		}
	}
	var docArg any
	if doc != nil {
		docArg = []byte(doc)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE user_trips SET name=$3, start_date=NULLIF($4, '')::date, end_date=NULLIF($5, '')::date, party=$6,
			interests=$7, budget_tier=$8, pace=$9, is_current=$10, doc=COALESCE($11::jsonb, doc), updated_at=now()
		WHERE id=$1 AND owner_id=$2`,
		t.ID, t.OwnerID, t.Name, t.StartDate, t.EndDate, t.Party, interestsOrEmpty(t.Interests), t.BudgetTier, t.Pace,
		t.IsCurrent, docArg); err != nil {
		return t, wrapErr("UpdateUserTrip: update user_trips", err)
	}
	if stops != nil {
		if err := replaceTripStopsTx(ctx, tx, t.ID, stops); err != nil {
			return t, err
		}
	}
	out, err := userTripByID(ctx, tx, t.OwnerID, t.ID)
	if err != nil {
		return t, err
	}
	return out, tx.Commit(ctx)
}

// lockOwnTrip locks the owner's trip row for the rest of the transaction,
// or returns ErrNotFound.
func lockOwnTrip(ctx context.Context, tx pgx.Tx, ownerID, id string) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM user_trips WHERE id=$1 AND owner_id=$2 FOR UPDATE`, id, ownerID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return wrapErr("lockOwnTrip: select from user_trips", err)
}

func replaceTripStopsTx(ctx context.Context, tx pgx.Tx, tripID string, stops []domain.TripStop) error {
	if _, err := tx.Exec(ctx, `DELETE FROM trip_stops WHERE trip_id=$1`, tripID); err != nil {
		return wrapErr("replaceTripStopsTx: delete from trip_stops", err)
	}
	for i, st := range stops {
		if _, err := tx.Exec(ctx, `
			INSERT INTO trip_stops (id, trip_id, position, destination_id, lat, lng, start_date, end_date, base_label)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::date, NULLIF($8, '')::date, $9)`,
			st.ID, tripID, i, st.DestinationID, st.Lat, st.Lng, st.StartDate, st.EndDate, st.BaseLabel); err != nil {
			return wrapErr("replaceTripStopsTx: insert into trip_stops", err)
		}
	}
	return nil
}

// ReplaceTripStops replaces all of the owner's trip's stops, in order.
func (s *Store) ReplaceTripStops(ctx context.Context, ownerID, tripID string, stops []domain.TripStop) (domain.UserTrip, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.UserTrip{}, wrapErr("ReplaceTripStops: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := lockOwnTrip(ctx, tx, ownerID, tripID); err != nil {
		return domain.UserTrip{}, err
	}
	if err := replaceTripStopsTx(ctx, tx, tripID, stops); err != nil {
		return domain.UserTrip{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_trips SET updated_at=now() WHERE id=$1`, tripID); err != nil {
		return domain.UserTrip{}, wrapErr("ReplaceTripStops: update user_trips", err)
	}
	out, err := userTripByID(ctx, tx, ownerID, tripID)
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

// DeleteUserTrip deletes one of the owner's trips with its stops, items and
// feedback. Deleting the current trip also clears the old single-trip row
// (`trips`), so the admin traveller map stops showing it.
func (s *Store) DeleteUserTrip(ctx context.Context, ownerID, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("DeleteUserTrip: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var wasCurrent bool
	err = tx.QueryRow(ctx, `DELETE FROM user_trips WHERE id=$1 AND owner_id=$2 RETURNING is_current`, id, ownerID).Scan(&wasCurrent)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return wrapErr("DeleteUserTrip: delete from user_trips", err)
	}
	if wasCurrent {
		if _, err := tx.Exec(ctx, `DELETE FROM trips WHERE owner_id=$1`, ownerID); err != nil {
			return wrapErr("DeleteUserTrip: delete from trips", err)
		}
	}
	return wrapErr("DeleteUserTrip: commit", tx.Commit(ctx))
}

// AddTripItem adds an item to the owner's trip; it.ID is the new id.
func (s *Store) AddTripItem(ctx context.Context, ownerID, tripID string, it domain.TripItem) (domain.TripItem, error) {
	row := s.Pool.QueryRow(ctx, `
		WITH t AS (UPDATE user_trips SET updated_at=now() WHERE id=$2 AND owner_id=$3 RETURNING id)
		INSERT INTO trip_items (id, trip_id, date, slot, time_min, place_id, content_id, custom, by_user)
		SELECT $1, t.id, $4::date, $5, $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''), $10 FROM t
		RETURNING `+tripItemCols,
		it.ID, tripID, ownerID, it.Date, it.Slot, it.Time, it.PlaceID, it.ContentID, it.Custom, it.By)
	out, _, err := scanTripItem(row)
	return out, err
}

// UpdateTripItem changes an item's time (when setTime) and skipped flag
// (when not nil).
func (s *Store) UpdateTripItem(ctx context.Context, ownerID, tripID, itemID string, setTime bool, timeMin *int, skipped *bool) (domain.TripItem, error) {
	row := s.Pool.QueryRow(ctx, `
		WITH t AS (UPDATE user_trips SET updated_at=now() WHERE id=$1 AND owner_id=$2 RETURNING id)
		UPDATE trip_items i SET
			time_min = CASE WHEN $4::bool THEN $5::int ELSE i.time_min END,
			skipped = COALESCE($6::bool, i.skipped)
		FROM t WHERE i.trip_id = t.id AND i.id = $3
		RETURNING i.id, i.trip_id, to_char(i.date, 'YYYY-MM-DD'), i.slot, i.time_min, COALESCE(i.place_id, ''),
			COALESCE(i.content_id, ''), COALESCE(i.custom, ''), i.by_user, i.skipped, i.created_at`,
		tripID, ownerID, itemID, setTime, timeMin, skipped)
	out, _, err := scanTripItem(row)
	return out, err
}

// DeleteTripItem removes an item from the owner's trip.
func (s *Store) DeleteTripItem(ctx context.Context, ownerID, tripID, itemID string) error {
	tag, err := s.Pool.Exec(ctx, `
		WITH t AS (UPDATE user_trips SET updated_at=now() WHERE id=$1 AND owner_id=$2 RETURNING id)
		DELETE FROM trip_items i USING t WHERE i.trip_id = t.id AND i.id = $3`, tripID, ownerID, itemID)
	if err != nil {
		return wrapErr("DeleteTripItem: delete from trip_items", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AddTripFeedback records a pick, skip or swap on the owner's trip.
func (s *Store) AddTripFeedback(ctx context.Context, ownerID string, fb domain.TripFeedback) (domain.TripFeedback, error) {
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO trip_feedback (trip_id, user_id, place_id, action, slot, date)
		SELECT ut.id, $2, $3, $4, $5, NULLIF($6, '')::date FROM user_trips ut WHERE ut.id=$1 AND ut.owner_id=$2
		RETURNING id, created_at`,
		fb.TripID, ownerID, fb.PlaceID, fb.Action, fb.Slot, fb.Date).Scan(&fb.ID, &fb.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return fb, ErrNotFound
	}
	fb.UserID = ownerID
	return fb, err
}

// TripFeedbackFor returns the picks, skips and swaps on the owner's trip,
// oldest first (at most the newest 1000); another user's trip has none.
func (s *Store) TripFeedbackFor(ctx context.Context, ownerID, tripID string) ([]domain.TripFeedback, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, trip_id, user_id, place_id, action, slot, COALESCE(to_char(date, 'YYYY-MM-DD'), ''), created_at
		FROM (
			SELECT f.* FROM trip_feedback f JOIN user_trips ut ON ut.id = f.trip_id
			WHERE f.trip_id=$1 AND ut.owner_id=$2
			ORDER BY f.created_at DESC, f.id DESC LIMIT 1000
		) x ORDER BY created_at, id`, tripID, ownerID)
	if err != nil {
		return nil, wrapErr("TripFeedbackFor: select", err)
	}
	defer rows.Close()
	out := []domain.TripFeedback{}
	for rows.Next() {
		var fb domain.TripFeedback
		if err := rows.Scan(&fb.ID, &fb.TripID, &fb.UserID, &fb.PlaceID, &fb.Action, &fb.Slot, &fb.Date, &fb.CreatedAt); err != nil {
			return nil, wrapErr("TripFeedbackFor: read row", err)
		}
		out = append(out, fb)
	}
	return out, rows.Err()
}

// CurrentTripDoc returns the document of the owner's current trip.
func (s *Store) CurrentTripDoc(ctx context.Context, ownerID string) (json.RawMessage, error) {
	var doc []byte
	err := s.Pool.QueryRow(ctx, `SELECT doc FROM user_trips WHERE owner_id=$1 AND is_current`, ownerID).Scan(&doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return json.RawMessage(doc), wrapErr("CurrentTripDoc: select from user_trips", err)
}

// SaveCurrentTripDoc stores the app's whole trip document as the owner's
// current trip (creating it as newID when there is none): name and dates
// come from the document, and its segments and day locations replace the
// trip's stops when they name any place. The old single-trip row (`trips`)
// is written too, from legacy, for the readers that still use it.
func (s *Store) SaveCurrentTripDoc(ctx context.Context, ownerID, newID string, doc json.RawMessage, legacy domain.Trip) (domain.UserTrip, error) {
	sum := SummarizeTripDoc(doc)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.UserTrip{}, wrapErr("SaveCurrentTripDoc: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, `
		INSERT INTO user_trips (id, owner_id, name, start_date, end_date, is_current, doc)
		VALUES ($1, $2, $3, NULLIF($4, '')::date, NULLIF($5, '')::date, true, $6)
		ON CONFLICT (owner_id) WHERE is_current DO UPDATE SET
			name=EXCLUDED.name, start_date=EXCLUDED.start_date, end_date=EXCLUDED.end_date,
			doc=EXCLUDED.doc, updated_at=now()
		RETURNING id`,
		newID, ownerID, sum.Name, sum.StartDate, sum.EndDate, []byte(doc)).Scan(&id); err != nil {
		return domain.UserTrip{}, wrapErr("SaveCurrentTripDoc: insert into user_trips", err)
	}
	if stops := DeriveTripStops(id, doc); len(stops) > 0 {
		if err := replaceTripStopsTx(ctx, tx, id, stops); err != nil {
			return domain.UserTrip{}, err
		}
	}
	legacy.OwnerID = ownerID
	if err := upsertLegacyTrip(ctx, tx, legacy); err != nil {
		return domain.UserTrip{}, err
	}
	out, err := userTripByID(ctx, tx, ownerID, id)
	if err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

func upsertLegacyTrip(ctx context.Context, e execer, t domain.Trip) error {
	_, err := e.Exec(ctx, `
		INSERT INTO trips (owner_id, name, code, start_date, collab, days, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (owner_id) DO UPDATE SET
			name=EXCLUDED.name, code=EXCLUDED.code, start_date=EXCLUDED.start_date,
			collab=EXCLUDED.collab, days=EXCLUDED.days, updated_at=now()`,
		t.OwnerID, t.Name, t.Code, t.StartDate, jsonb(t.Collab), orEmptyArr(t.Days))
	return wrapErr("upsertLegacyTrip: insert into trips", err)
}

// LatLngBox is a latitude/longitude rectangle.
type LatLngBox struct {
	MinLat, MaxLat, MinLng, MaxLng float64
}

// PublishedEventsOverlapping lists published events with a location inside
// box that run during [from, to): starting before `to` and not ended
// before `from` (an event without an end time runs at its start).
func (s *Store) PublishedEventsOverlapping(ctx context.Context, from, to time.Time, box LatLngBox, limit int) ([]domain.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT`+eventSelectCols+` FROM events
		WHERE status = $1 AND starts_at < $3 AND COALESCE(ends_at, starts_at) >= $2
		  AND NOT (lat = 0 AND lng = 0)
		  AND lat BETWEEN $4 AND $5 AND lng BETWEEN $6 AND $7
		ORDER BY starts_at ASC LIMIT $8`,
		domain.EventPublished, from, to, box.MinLat, box.MaxLat, box.MinLng, box.MaxLng, limit)
	if err != nil {
		return nil, wrapErr("PublishedEventsOverlapping: query", err)
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ScheduledOccurrencesBetween lists the scheduled occurrences of the given
// services that start in [from, to), soonest first.
func (s *Store) ScheduledOccurrencesBetween(ctx context.Context, serviceIDs []string, from, to time.Time) ([]domain.ServiceOccurrence, error) {
	out := []domain.ServiceOccurrence{}
	if len(serviceIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+occurrenceCols+` FROM service_occurrences
		WHERE service_id = ANY($1) AND status = 'scheduled' AND start_at >= $2 AND start_at < $3
		ORDER BY start_at`, serviceIDs, from, to)
	if err != nil {
		return nil, wrapErr("ScheduledOccurrencesBetween: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scanOccurrence(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
