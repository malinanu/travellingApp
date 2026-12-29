package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/spotto/server/internal/domain"
)

// ErrSavedContentLimit means the traveller already has the most saved
// guides allowed (SAVED_GUIDES_MAX).
var ErrSavedContentLimit = errors.New("saved guides limit reached")

// SavedContent is one post saved to read later, with the track the
// traveller had picked when they saved it.
type SavedContent struct {
	Item     domain.ContentItem
	Language string
	Depth    string
	SavedAt  time.Time
}

// SaveContent saves a live post for the user, or updates the remembered
// language and depth when it's already saved. A new save is refused with
// ErrSavedContentLimit once the user has max saved; ErrNotFound when the
// post isn't live.
func (s *Store) SaveContent(ctx context.Context, userID, contentID, language, depth string, max int) error {
	var live bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM content_items WHERE id=$1 AND status='published')`,
		contentID).Scan(&live); err != nil {
		return wrapErr("SaveContent: select", err)
	}
	if !live {
		return ErrNotFound
	}
	// Insert only while under the cap; an existing row is always updated.
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO saved_content (user_id, content_id, language, depth)
		SELECT $1, $2, $3, $4
		WHERE EXISTS (SELECT 1 FROM saved_content WHERE user_id=$1 AND content_id=$2)
		   OR (SELECT count(*) FROM saved_content WHERE user_id=$1) < $5
		ON CONFLICT (user_id, content_id) DO UPDATE SET language=EXCLUDED.language, depth=EXCLUDED.depth`,
		userID, contentID, language, depth, max)
	if err != nil {
		return wrapErr("SaveContent: insert into saved_content", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSavedContentLimit
	}
	return nil
}

// UnsaveContent removes a saved post. Removing one that isn't saved is not
// an error.
func (s *Store) UnsaveContent(ctx context.Context, userID, contentID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM saved_content WHERE user_id=$1 AND content_id=$2`, userID, contentID)
	return wrapErr("UnsaveContent: delete from saved_content", err)
}

// SavedContentList lists the user's saved posts that are still live, newest
// save first, up to limit.
func (s *Store) SavedContentList(ctx context.Context, userID string, limit int) ([]SavedContent, error) {
	type pick struct {
		lang, depth string
		at          time.Time
	}
	picks := map[string]pick{}
	rows, err := s.Pool.Query(ctx, `SELECT content_id, language, depth, created_at FROM saved_content WHERE user_id=$1`, userID)
	if err != nil {
		return nil, wrapErr("SavedContentList: select from saved_content", err)
	}
	for rows.Next() {
		var id string
		var p pick
		if err := rows.Scan(&id, &p.lang, &p.depth, &p.at); err != nil {
			rows.Close()
			return nil, wrapErr("SavedContentList: read row", err)
		}
		picks[id] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("SavedContentList: read rows", err)
	}
	out := []SavedContent{}
	if len(picks) == 0 {
		return out, nil
	}
	rows, err = s.Pool.Query(ctx, contentSelect(false)+`
		JOIN saved_content sv ON sv.content_id = c.id AND sv.user_id = $1
		WHERE c.status = 'published' ORDER BY sv.created_at DESC, c.id LIMIT $2`, userID, limit)
	if err != nil {
		return nil, wrapErr("SavedContentList: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanContent(rows)
		if err != nil {
			return nil, err
		}
		p := picks[c.ID]
		out = append(out, SavedContent{Item: c, Language: p.lang, Depth: p.depth, SavedAt: p.at})
	}
	return out, rows.Err()
}
