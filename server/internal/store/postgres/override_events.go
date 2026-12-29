package postgres

import (
	"context"
	"time"

	"github.com/spotto/server/internal/overridememory"
)

// overrideEventsKeep is how long override_events rows are kept. Only the
// last 5 sessions matter; older rows are dropped for the same user when
// they report again.
const overrideEventsKeep = 180 * 24 * time.Hour

// RecordOverrideEvents stores the session-start marker for sessionID and
// one row per override (repeats are ignored), and drops this user's rows
// older than overrideEventsKeep.
func (s *Store) RecordOverrideEvents(ctx context.Context, userID, sessionID string, overrides []overridememory.Override) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("RecordOverrideEvents: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	rows := append([]overridememory.Override{{}}, overrides...)
	for _, o := range rows {
		if _, err := tx.Exec(ctx, `
			INSERT INTO override_events (user_id, session_id, override_key, override_value)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id, session_id, override_key, override_value) DO NOTHING`,
			userID, sessionID, o.Key, o.Value); err != nil {
			return wrapErr("RecordOverrideEvents: insert into override_events", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM override_events WHERE user_id=$1 AND created_at < $2`,
		userID, time.Now().Add(-overrideEventsKeep)); err != nil {
		return wrapErr("RecordOverrideEvents: delete from override_events", err)
	}
	return wrapErr("RecordOverrideEvents: commit", tx.Commit(ctx))
}

// RecentOverrideEvents returns every row of the user's newest n sessions
// (by when each started).
func (s *Store) RecentOverrideEvents(ctx context.Context, userID string, n int) ([]overridememory.Event, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH recent AS (
			SELECT session_id FROM override_events WHERE user_id=$1
			GROUP BY session_id ORDER BY min(created_at) DESC, session_id DESC LIMIT $2
		)
		SELECT e.session_id, e.override_key, e.override_value, e.created_at
		FROM override_events e JOIN recent r ON r.session_id = e.session_id
		WHERE e.user_id=$1
		ORDER BY e.created_at`, userID, n)
	if err != nil {
		return nil, wrapErr("RecentOverrideEvents: query override_events", err)
	}
	defer rows.Close()
	out := []overridememory.Event{}
	for rows.Next() {
		var e overridememory.Event
		if err := rows.Scan(&e.SessionID, &e.Key, &e.Value, &e.At); err != nil {
			return nil, wrapErr("RecentOverrideEvents: read row", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// OverrideSnoozes returns key -> snoozed_until for the user.
func (s *Store) OverrideSnoozes(ctx context.Context, userID string) (map[string]time.Time, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT override_key, snoozed_until FROM override_suggestion_snoozes WHERE user_id=$1`, userID)
	if err != nil {
		return nil, wrapErr("OverrideSnoozes: select from override_suggestion_snoozes", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var k string
		var t time.Time
		if err := rows.Scan(&k, &t); err != nil {
			return nil, wrapErr("OverrideSnoozes: read row", err)
		}
		out[k] = t
	}
	return out, rows.Err()
}

// SnoozeOverrideSuggestion stops suggesting key until until.
func (s *Store) SnoozeOverrideSuggestion(ctx context.Context, userID, key string, until time.Time) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO override_suggestion_snoozes (user_id, override_key, snoozed_until)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, override_key) DO UPDATE SET snoozed_until = EXCLUDED.snoozed_until`,
		userID, key, until)
	return wrapErr("SnoozeOverrideSuggestion: insert into override_suggestion_snoozes", err)
}
