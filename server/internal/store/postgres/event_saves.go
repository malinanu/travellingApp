package postgres

import (
	"context"

	"github.com/spotto/server/internal/domain"
)

// SaveEvent records that a traveller saved an event. Saving twice is a
// no-op.
func (s *Store) SaveEvent(ctx context.Context, userID, eventID string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO event_saves (event_id, user_id) VALUES ($1, $2)
		ON CONFLICT (event_id, user_id) DO NOTHING`, eventID, userID)
	return wrapErr("SaveEvent: insert into event_saves", err)
}

// UnsaveEvent removes a traveller's save. Removing one that isn't there is
// a no-op.
func (s *Store) UnsaveEvent(ctx context.Context, userID, eventID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM event_saves WHERE event_id=$1 AND user_id=$2`, eventID, userID)
	return wrapErr("UnsaveEvent: delete from event_saves", err)
}

// SavedEvents lists the events a traveller saved that are still
// published, newest save first, at most limit.
func (s *Store) SavedEvents(ctx context.Context, userID string, limit int) ([]domain.Event, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT`+eventSelectCols+` FROM events
		JOIN (
			SELECT event_id, created_at AS saved_at FROM event_saves WHERE user_id=$1
		) es ON es.event_id = events.id
		WHERE status=$2
		ORDER BY es.saved_at DESC
		LIMIT $3`, userID, domain.EventPublished, limit)
	if err != nil {
		return nil, wrapErr("SavedEvents: query", err)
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

// EventSaverIDs pages through the travellers who saved an event, in user
// id order after afterUserID ("" for the first page).
func (s *Store) EventSaverIDs(ctx context.Context, eventID, afterUserID string, limit int) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT user_id FROM event_saves
		WHERE event_id=$1 AND user_id > $2
		ORDER BY user_id
		LIMIT $3`, eventID, afterUserID, limit)
	if err != nil {
		return nil, wrapErr("EventSaverIDs: select from event_saves", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("EventSaverIDs: read row", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DeleteDraftEvent deletes an event only while it is a draft. It returns
// ErrNotFound when there is no such draft (missing, or not a draft).
func (s *Store) DeleteDraftEvent(ctx context.Context, eventID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM events WHERE id=$1 AND status=$2`, eventID, domain.EventDraft)
	if err != nil {
		return wrapErr("DeleteDraftEvent: delete from events", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
