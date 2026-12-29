package postgres

import (
	"context"

	"github.com/spotto/server/internal/domain"
)

// MediaStatusGoogleCopy marks the seeded photos that were copied from
// Google Maps (migration 217). They are hidden everywhere and wait for the
// worker's seed_photo_purge task.
const MediaStatusGoogleCopy = "google_copy"

// seedImportUploader is who cmd/importsrilanka records as the uploader.
const seedImportUploader = "system-import"

// GoogleCopyMedia lists up to limit seeded Google photo copies, oldest
// first. Only rows the seed import made are ever returned, never a vendor
// or team upload.
func (s *Store) GoogleCopyMedia(ctx context.Context, limit int) ([]domain.Media, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+mediaCols+` FROM media
		WHERE status = $1 AND uploaded_by = $2
		ORDER BY created_at, id LIMIT $3`, MediaStatusGoogleCopy, seedImportUploader, limit)
	if err != nil {
		return nil, wrapErr("GoogleCopyMedia: query", err)
	}
	defer rows.Close()
	out := []domain.Media{}
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CountGoogleCopyMedia counts the seeded Google photo copies still kept.
func (s *Store) CountGoogleCopyMedia(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM media WHERE status = $1 AND uploaded_by = $2`,
		MediaStatusGoogleCopy, seedImportUploader).Scan(&n)
	return n, wrapErr("CountGoogleCopyMedia: count", err)
}

// DeleteGoogleCopyMedia removes one seeded Google photo copy's row, and
// only if it still is one. It reports whether a row went.
func (s *Store) DeleteGoogleCopyMedia(ctx context.Context, id string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM media WHERE id = $1 AND status = $2 AND uploaded_by = $3`,
		id, MediaStatusGoogleCopy, seedImportUploader)
	if err != nil {
		return false, wrapErr("DeleteGoogleCopyMedia: delete", err)
	}
	return tag.RowsAffected() > 0, nil
}
