package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/spotto/server/internal/domain"
)

func newVariantID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "cav_" + hex.EncodeToString(b[:])
}

// UpsertAudioVariant inserts or replaces a language + depth audio variant for a content item.
func (s *Store) UpsertAudioVariant(ctx context.Context, v domain.AudioVariant) (domain.AudioVariant, error) {
	if v.ID == "" {
		v.ID = newVariantID()
	}
	if v.Depth == "" {
		v.Depth = domain.AudioDepthStandard
	}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO content_audio_variants (id, content_id, language, depth, audio_path, audio_seconds, read_later_text, is_ai_voice, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (content_id, language, depth) DO UPDATE SET
			audio_path = EXCLUDED.audio_path,
			audio_seconds = EXCLUDED.audio_seconds,
			read_later_text = EXCLUDED.read_later_text,
			is_ai_voice = EXCLUDED.is_ai_voice,
			status = EXCLUDED.status,
			reviewed_by = NULL,
			reviewed_at = NULL
		RETURNING id, content_id, language, depth, audio_path, audio_seconds, read_later_text, is_ai_voice, status, reviewed_by, reviewed_at, created_at`,
		v.ID, v.ContentID, v.Language, v.Depth, v.AudioURL, v.AudioSeconds, v.ReadLaterText, v.IsAIVoice, v.Status,
	).Scan(
		&v.ID, &v.ContentID, &v.Language, &v.Depth, &v.AudioURL, &v.AudioSeconds, &v.ReadLaterText, &v.IsAIVoice,
		&v.Status, &v.ReviewedBy, &v.ReviewedAt, &v.CreatedAt,
	)
	return v, wrapErr("UpsertAudioVariant: insert into content_audio_variants", err)
}

// ListAudioVariants returns audio variants for a content item. When approvedOnly
// is true, only variants with status='approved' are returned.
func (s *Store) ListAudioVariants(ctx context.Context, contentID string, approvedOnly bool) ([]domain.AudioVariant, error) {
	q := `SELECT id, content_id, language, depth, audio_path, audio_seconds, read_later_text, is_ai_voice, status, reviewed_by, reviewed_at, created_at
		  FROM content_audio_variants
		  WHERE content_id=$1`
	if approvedOnly {
		q += ` AND status='approved'`
	}
	q += ` ORDER BY language ASC, CASE depth WHEN 'quick' THEN 1 WHEN 'standard' THEN 2 ELSE 3 END ASC`
	rows, err := s.Pool.Query(ctx, q, contentID)
	if err != nil {
		return nil, wrapErr("ListAudioVariants: query", err)
	}
	defer rows.Close()
	out := []domain.AudioVariant{}
	for rows.Next() {
		var v domain.AudioVariant
		if err := rows.Scan(
			&v.ID, &v.ContentID, &v.Language, &v.Depth, &v.AudioURL, &v.AudioSeconds, &v.ReadLaterText, &v.IsAIVoice,
			&v.Status, &v.ReviewedBy, &v.ReviewedAt, &v.CreatedAt,
		); err != nil {
			return nil, wrapErr("ListAudioVariants: read row", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ReviewAudioVariant updates an audio variant's review status ('approved' or 'rejected').
func (s *Store) ReviewAudioVariant(ctx context.Context, contentID, variantID, reviewerID, status string) (domain.AudioVariant, error) {
	var v domain.AudioVariant
	err := s.Pool.QueryRow(ctx, `
		UPDATE content_audio_variants
		SET status=$3, reviewed_by=$4, reviewed_at=now()
		WHERE id=$2 AND content_id=$1
		RETURNING id, content_id, language, depth, audio_path, audio_seconds, read_later_text, is_ai_voice, status, reviewed_by, reviewed_at, created_at`,
		contentID, variantID, status, reviewerID,
	).Scan(
		&v.ID, &v.ContentID, &v.Language, &v.Depth, &v.AudioURL, &v.AudioSeconds, &v.ReadLaterText, &v.IsAIVoice,
		&v.Status, &v.ReviewedBy, &v.ReviewedAt, &v.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, wrapErr("ReviewAudioVariant: update content_audio_variants", err)
}
