package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Repeat-tap merging for place_events (119_place_event_dedupe).
//
// One person tapping a business's phone number three times in a row is one
// call tap, not three. Every event from a signed-in traveller carries an
// actor_key (a salted hash of the user id); an event is written with
// counted = false when the same person already has a counted event of the
// same kind on the same place less than the dedupe window away. The window
// is measured from the last counted event, so someone who keeps tapping all
// afternoon counts once per window, not once forever. Reports and
// dashboards count only counted rows; the rest stay for auditing.
//
// Done on the server, so it holds for every app build and for events
// written server-side (offer views).

// DefaultDedupeMinutes is the window used when the setting is missing.
const DefaultDedupeMinutes = 30

// MaxDedupeMinutes caps the admin setting at a day.
const MaxDedupeMinutes = 24 * 60

// DedupeMinutes returns the repeat-tap window staff set (0 = merging off).
func (s *Store) DedupeMinutes(ctx context.Context) (int, error) {
	return dedupeMinutes(ctx, s.Pool)
}

// SetDedupeMinutes saves the repeat-tap window. It applies to events
// written from then on; rows already stored keep their counted flag.
func (s *Store) SetDedupeMinutes(ctx context.Context, minutes int) error {
	b, _ := json.Marshal(minutes)
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('analytics_dedupe_minutes', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, b)
	return wrapErr("SetDedupeMinutes: insert into platform_settings", err)
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func dedupeMinutes(ctx context.Context, q queryRower) (int, error) {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'analytics_dedupe_minutes'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultDedupeMinutes, nil
	}
	if err != nil {
		return DefaultDedupeMinutes, wrapErr("dedupeMinutes: select from platform_settings", err)
	}
	var m int
	if err := json.Unmarshal(raw, &m); err != nil || m < 0 {
		return DefaultDedupeMinutes, nil
	}
	if m > MaxDedupeMinutes {
		m = MaxDedupeMinutes
	}
	return m, nil
}

// placeEventActorKeys maps each user id in the batch to its actor key,
// sha256(salt || ':' || user id) with the salt from platform_settings. With
// no salt (a database the migration hasn't reached) the map is empty and
// every event counts, as before.
func placeEventActorKeys(ctx context.Context, tx pgx.Tx, events []domain.PlaceEvent) (map[string]string, error) {
	seen := map[string]bool{}
	var users []string
	for _, e := range events {
		if e.UserID != "" && !seen[e.UserID] {
			seen[e.UserID] = true
			users = append(users, e.UserID)
		}
	}
	out := map[string]string{}
	if len(users) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT u, encode(sha256(convert_to((s.value #>> '{}') || ':' || u, 'UTF8')), 'hex')
		FROM unnest($1::text[]) AS u
		JOIN platform_settings s ON s.key = 'analytics_actor_salt'`, users)
	if err != nil {
		return nil, wrapErr("placeEventActorKeys: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u, k string
		if err := rows.Scan(&u, &k); err != nil {
			return nil, wrapErr("placeEventActorKeys: read row", err)
		}
		out[u] = k
	}
	return out, rows.Err()
}

// markCountedTx decides each event's counted flag against the counted
// events already stored for the same people. A per-person advisory lock
// makes the check and the insert one step, so two batches from the same
// phone arriving together can't both count the same tap.
func markCountedTx(ctx context.Context, tx pgx.Tx, events []domain.PlaceEvent, actorKeys map[string]string) ([]bool, error) {
	counted := make([]bool, len(events))
	for i := range counted {
		counted[i] = true
	}
	if len(actorKeys) == 0 {
		return counted, nil
	}
	minutes, err := dedupeMinutes(ctx, tx)
	if err != nil {
		return nil, err
	}
	if minutes == 0 {
		return counted, nil
	}
	window := time.Duration(minutes) * time.Minute

	keys := make([]string, 0, len(actorKeys))
	for _, k := range actorKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys) // fixed lock order, so two batches can't deadlock
	for _, k := range keys {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('place_events_actor:' || $1))`, k); err != nil {
			return nil, wrapErr("markCountedTx: select", err)
		}
	}

	var minAt, maxAt time.Time
	placeSet := map[string]bool{}
	var places []string
	for i, e := range events {
		if i == 0 || e.At.Before(minAt) {
			minAt = e.At
		}
		if i == 0 || e.At.After(maxAt) {
			maxAt = e.At
		}
		if !placeSet[e.PlaceID] {
			placeSet[e.PlaceID] = true
			places = append(places, e.PlaceID)
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT actor_key, place_id, kind, created_at FROM place_events
		WHERE actor_key = ANY($1) AND counted
		  AND created_at > $2 AND created_at < $3 AND place_id = ANY($4)`,
		keys, minAt.Add(-window), maxAt.Add(window), places)
	if err != nil {
		return nil, wrapErr("markCountedTx: select from place_events", err)
	}
	prior := map[dedupeKey][]time.Time{}
	for rows.Next() {
		var k dedupeKey
		var at time.Time
		if err := rows.Scan(&k.Actor, &k.PlaceID, &k.Kind, &at); err != nil {
			rows.Close()
			return nil, wrapErr("markCountedTx: read row", err)
		}
		prior[k] = append(prior[k], at)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("markCountedTx: read rows", err)
	}
	return markCounted(events, actorKeys, prior, window), nil
}

// dedupeKey is one person's events of one kind on one place.
type dedupeKey struct {
	Actor, PlaceID, Kind string
}

// markCounted is the pure part of the merge: events are taken in time order,
// and one counts unless a counted event with the same key (stored, or
// earlier in this batch) lies less than window away from it, on either
// side, so a late batch from a phone that was offline merges too. Events
// with no actor key (anonymous, or no salt) always count.
func markCounted(events []domain.PlaceEvent, actorKeys map[string]string, prior map[dedupeKey][]time.Time, window time.Duration) []bool {
	counted := make([]bool, len(events))
	order := make([]int, len(events))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return events[order[a]].At.Before(events[order[b]].At) })
	if prior == nil {
		prior = map[dedupeKey][]time.Time{}
	}
	for _, i := range order {
		e := events[i]
		actor := actorKeys[e.UserID]
		if e.UserID == "" || actor == "" || window <= 0 {
			counted[i] = true
			continue
		}
		k := dedupeKey{Actor: actor, PlaceID: e.PlaceID, Kind: e.Kind}
		dup := false
		for _, t := range prior[k] {
			d := e.At.Sub(t)
			if d < 0 {
				d = -d
			}
			if d < window {
				dup = true
				break
			}
		}
		if !dup {
			counted[i] = true
			prior[k] = append(prior[k], e.At)
		}
	}
	return counted
}
