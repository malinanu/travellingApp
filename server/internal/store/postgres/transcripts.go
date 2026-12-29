package postgres

// Audio guide transcripts (migration 050). A row per audio post holds its
// state (queued, working, done, failed) and the finished lines; the work
// itself is a River job (bgjobs.Transcript) that the worker runs, inserted
// in the same transaction that queues the row. The attempts and
// lease_until columns are left from the old polling transcriber:
// attempts still counts tries, lease_until is no longer used.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
)

// QueueTranscript asks for a fresh transcript of a post's audio upload,
// replacing whatever transcript the post had, and queues the job that
// makes it in the same transaction (without a job queue, as in some
// tests, only the row is written).
func (s *Store) QueueTranscript(ctx context.Context, contentID, audioPath string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("QueueTranscript: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO content_transcripts (content_id, audio_path) VALUES ($1, $2)
		ON CONFLICT (content_id) DO UPDATE SET audio_path=EXCLUDED.audio_path, status='queued',
			attempts=0, error='', lease_until=NULL, language='', duration_sec=0, segments='[]',
			text='', edited=false, created_at=now(), updated_at=now()`, contentID, audioPath); err != nil {
		return wrapErr("QueueTranscript: insert into content_transcripts", err)
	}
	if s.Jobs != nil {
		if _, err := s.Jobs.InsertTx(ctx, tx, bgjobs.Transcript{ContentID: contentID, AudioPath: audioPath}, nil); err != nil {
			return fmt.Errorf("queue transcript job: %w", err)
		}
	}
	return wrapErr("QueueTranscript: commit", tx.Commit(ctx))
}

// WaitingTranscripts lists the transcripts still queued or being worked on
// that were last touched before [before] (a backfill for rows whose job
// was lost, or that the old transcriber service left behind). Rows that
// have already taken [maxAttempts] tries are marked failed instead.
func (s *Store) WaitingTranscripts(ctx context.Context, before time.Time, maxAttempts, limit int) ([]bgjobs.Transcript, error) {
	if _, err := s.Pool.Exec(ctx, `
		UPDATE content_transcripts SET status='failed', lease_until=NULL, updated_at=now(),
			error='Transcription stopped while working on this recording too many times.'
		WHERE status IN ('queued','working') AND attempts >= $1 AND updated_at < $2`, maxAttempts, before); err != nil {
		return nil, wrapErr("WaitingTranscripts: update content_transcripts", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT content_id, audio_path FROM content_transcripts
		WHERE status IN ('queued','working') AND updated_at < $1
		ORDER BY created_at LIMIT $2`, before, limit)
	if err != nil {
		return nil, wrapErr("WaitingTranscripts: select from content_transcripts", err)
	}
	defer rows.Close()
	var out []bgjobs.Transcript
	for rows.Next() {
		var t bgjobs.Transcript
		if err := rows.Scan(&t.ContentID, &t.AudioPath); err != nil {
			return nil, wrapErr("WaitingTranscripts: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteTranscript(ctx context.Context, contentID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM content_transcripts WHERE content_id=$1`, contentID)
	return wrapErr("DeleteTranscript: delete from content_transcripts", err)
}

// Transcript is a post's transcript, or nil when it has none.
func (s *Store) Transcript(ctx context.Context, contentID string) (*domain.ContentTranscript, error) {
	var t domain.ContentTranscript
	var segments []byte
	err := s.Pool.QueryRow(ctx, `
		SELECT status, language, duration_sec, segments, edited, error, updated_at
		FROM content_transcripts WHERE content_id=$1`, contentID).
		Scan(&t.Status, &t.Language, &t.DurationSec, &segments, &t.Edited, &t.Error, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapErr("Transcript: select from content_transcripts", err)
	}
	_ = json.Unmarshal(segments, &t.Segments)
	if t.Segments == nil {
		t.Segments = []domain.TranscriptSegment{}
	}
	return &t, nil
}

// StartTranscript marks a transcript as being worked on and counts the
// try. ok is false when there's nothing to do for this job: the post's
// audio was replaced or removed, or the transcript is already done or
// failed (a stale or duplicate job).
func (s *Store) StartTranscript(ctx context.Context, contentID, audioPath string) (ok bool, err error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE content_transcripts SET status='working', attempts=attempts+1, lease_until=NULL, updated_at=now()
		WHERE content_id=$1 AND audio_path=$2 AND status IN ('queued','working')`, contentID, audioPath)
	if err != nil {
		return false, wrapErr("StartTranscript: update content_transcripts", err)
	}
	return tag.RowsAffected() > 0, nil
}

// CompleteTranscript stores a finished transcript. It reports false (and
// stores nothing) when the post's audio was replaced or the job is no
// longer being worked on.
func (s *Store) CompleteTranscript(ctx context.Context, contentID, audioPath, language string, durationSec float64, segments []domain.TranscriptSegment) (bool, error) {
	raw, _ := json.Marshal(segments)
	tag, err := s.Pool.Exec(ctx, `
		UPDATE content_transcripts SET status='done', language=$3, duration_sec=$4, segments=$5,
			text=$6, error='', lease_until=NULL, edited=false, updated_at=now()
		WHERE content_id=$1 AND audio_path=$2 AND status='working'`,
		contentID, audioPath, language, durationSec, raw, joinSegments(segments))
	if err != nil {
		return false, wrapErr("CompleteTranscript: update content_transcripts", err)
	}
	return tag.RowsAffected() > 0, nil
}

// FailTranscript records a failed try. A final one marks the transcript
// failed with [message]; otherwise it goes back to queued, with the
// message kept for reviewers, until the job's next try. It reports false
// when the job wasn't being worked on (a stale job).
func (s *Store) FailTranscript(ctx context.Context, contentID, audioPath, message string, final bool) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE content_transcripts SET status = CASE WHEN $3 THEN 'failed' ELSE 'queued' END,
			lease_until=NULL, error=$4, updated_at=now()
		WHERE content_id=$1 AND audio_path=$2 AND status='working'`,
		contentID, audioPath, final, message)
	if err != nil {
		return false, wrapErr("FailTranscript: update content_transcripts", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ErrTranscriptNotReady means there's no finished transcript to edit.
var ErrTranscriptNotReady = errors.New("transcript isn't ready")

// EditTranscript replaces the text of a finished transcript's lines, one
// string per line in order; the timings stay.
func (s *Store) EditTranscript(ctx context.Context, contentID string, texts []string) (*domain.ContentTranscript, error) {
	t, err := s.Transcript(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if t == nil || t.Status != domain.TranscriptDone || len(texts) != len(t.Segments) {
		return nil, ErrTranscriptNotReady
	}
	for i := range t.Segments {
		t.Segments[i].Text = texts[i]
	}
	raw, _ := json.Marshal(t.Segments)
	if _, err := s.Pool.Exec(ctx, `
		UPDATE content_transcripts SET segments=$2, text=$3, edited=true, updated_at=now()
		WHERE content_id=$1 AND status='done'`, contentID, raw, joinSegments(t.Segments)); err != nil {
		return nil, wrapErr("EditTranscript: update content_transcripts", err)
	}
	return s.Transcript(ctx, contentID)
}

func joinSegments(segments []domain.TranscriptSegment) string {
	parts := make([]string, 0, len(segments))
	for _, sg := range segments {
		if t := strings.TrimSpace(sg.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
