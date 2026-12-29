package postgres

// Processing queues (background jobs plan BG12): the admin page that shows
// uploads and checks the background workers couldn't finish (failed image
// thumbnails, business-registration certificate reads and eROC checks)
// and every audio guide transcript with its status, and lets an admin send
// a stuck one round again. The workers themselves are unchanged
// (thumbnail_worker.go, br_cert_scheduler.go, transcript_job.go): a retry
// only puts the row back into the state their next pass picks up.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ThumbnailQueue is the thumbnail worker's backlog and its failures.
type ThumbnailQueue struct {
	Pending           int64             `json:"pending"`
	OldestPendingSecs float64           `json:"oldestPendingSecs"`
	Failed            int64             `json:"failed"`
	FailedItems       []FailedThumbnail `json:"failedItems"`
}

// FailedThumbnail is one image the worker gave up on.
type FailedThumbnail struct {
	ID          string    `json:"id"`
	OwnerType   string    `json:"ownerType"`
	OwnerID     string    `json:"ownerId"`
	OwnerName   string    `json:"ownerName,omitempty"` // vendor name, for vendor images
	Role        string    `json:"role"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	Attempts    int       `json:"attempts"`
	Error       string    `json:"error"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ThumbnailQueue reads the thumbnail backlog and up to limit failed images,
// newest first.
func (s *Store) ThumbnailQueue(ctx context.Context, limit int) (ThumbnailQueue, error) {
	q := ThumbnailQueue{FailedItems: []FailedThumbnail{}}
	if err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE thumb_status = 'pending'),
		       COALESCE(EXTRACT(EPOCH FROM now() - min(created_at) FILTER (WHERE thumb_status = 'pending')), 0)::float8,
		       count(*) FILTER (WHERE thumb_status = 'error')
		FROM media WHERE kind = 'image' AND status = 'ready' AND thumb_status IN ('pending', 'error')`).
		Scan(&q.Pending, &q.OldestPendingSecs, &q.Failed); err != nil {
		return q, wrapErr("ThumbnailQueue: select from media", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.id, m.owner_type, m.owner_id, COALESCE(v.name, ''), m.role, m.content_type, m.size,
		       m.thumb_attempts, m.thumb_error, m.created_at
		FROM media m
		LEFT JOIN vendors v ON m.owner_type = 'vendor' AND v.id = m.owner_id
		WHERE m.kind = 'image' AND m.status = 'ready' AND m.thumb_status = 'error'
		ORDER BY m.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return q, wrapErr("ThumbnailQueue: select from media", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f FailedThumbnail
		if err := rows.Scan(&f.ID, &f.OwnerType, &f.OwnerID, &f.OwnerName, &f.Role, &f.ContentType, &f.Size,
			&f.Attempts, &f.Error, &f.CreatedAt); err != nil {
			return q, wrapErr("ThumbnailQueue: read row", err)
		}
		q.FailedItems = append(q.FailedItems, f)
	}
	return q, rows.Err()
}

// RetryThumbnail puts a failed image back in the thumbnail worker's queue
// with fresh tries. ok is false when the image isn't a failed one (already
// retried, done, deleted, or not an image).
func (s *Store) RetryThumbnail(ctx context.Context, mediaID string) (ok bool, err error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE media SET thumb_status = 'pending', thumb_attempts = 0, thumb_error = ''
		WHERE id = $1 AND kind = 'image' AND status = 'ready' AND thumb_status = 'error'`, mediaID)
	if err != nil {
		return false, wrapErr("RetryThumbnail: update media", err)
	}
	return tag.RowsAffected() > 0, nil
}

// BRCertQueue is the certificate read (OCR) and eROC check backlog.
type BRCertQueue struct {
	OCRPending    int64             `json:"ocrPending"`
	OCRFailed     int64             `json:"ocrFailed"`
	VerifyPending int64             `json:"verifyPending"`
	ManualReview  int64             `json:"manualReview"`
	Invalid       int64             `json:"invalid"`
	Items         []BRCertQueueItem `json:"items"`
}

// BRCertQueueItem is one vendor waiting on, or stuck at, a step.
type BRCertQueueItem struct {
	VendorID     string `json:"vendorId"`
	VendorName   string `json:"vendorName"`
	VendorStatus string `json:"vendorStatus"`
	CertNumber   string `json:"certNumber"`
	OCRStatus    string `json:"ocrStatus"`
	OCRError     string `json:"ocrError,omitempty"`
	VerifyStatus string `json:"verifyStatus"`
	// Message is the last eROC answer or error.
	Message  string `json:"message,omitempty"`
	Attempts int    `json:"attempts"`
	// Retryable: a step failed or ended without a clear answer, so Retry
	// does something (see RetryBRCert).
	Retryable bool `json:"retryable"`
}

// brCertQueueWhere selects vendors with a certificate step waiting or stuck.
const brCertQueueWhere = `(br_cert_ocr_status IN ('pending', 'error')
	OR br_cert_verify_status IN ('pending', 'manual_review', 'invalid'))`

// BRCertQueue reads the counts and up to limit vendors, the ones a person
// has to act on (failed read, manual review, invalid) first.
func (s *Store) BRCertQueue(ctx context.Context, limit int) (BRCertQueue, error) {
	q := BRCertQueue{Items: []BRCertQueueItem{}}
	if err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE br_cert_ocr_status = 'pending'),
		       count(*) FILTER (WHERE br_cert_ocr_status = 'error'),
		       count(*) FILTER (WHERE br_cert_verify_status = 'pending'),
		       count(*) FILTER (WHERE br_cert_verify_status = 'manual_review'),
		       count(*) FILTER (WHERE br_cert_verify_status = 'invalid')
		FROM vendors WHERE `+brCertQueueWhere).
		Scan(&q.OCRPending, &q.OCRFailed, &q.VerifyPending, &q.ManualReview, &q.Invalid); err != nil {
		return q, wrapErr("BRCertQueue: query row", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, name, status, br_cert_number, br_cert_ocr_status, br_cert_ocr_error,
		       br_cert_verify_status, br_cert_message, br_cert_attempts
		FROM vendors WHERE `+brCertQueueWhere+`
		ORDER BY (br_cert_ocr_status = 'error' OR br_cert_verify_status IN ('manual_review', 'invalid')) DESC,
		         submitted_at DESC NULLS LAST, id
		LIMIT $1`, limit)
	if err != nil {
		return q, wrapErr("BRCertQueue: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it BRCertQueueItem
		if err := rows.Scan(&it.VendorID, &it.VendorName, &it.VendorStatus, &it.CertNumber, &it.OCRStatus, &it.OCRError,
			&it.VerifyStatus, &it.Message, &it.Attempts); err != nil {
			return q, wrapErr("BRCertQueue: read row", err)
		}
		it.Retryable = brCertRetryable(it.OCRStatus, it.VerifyStatus, it.CertNumber)
		q.Items = append(q.Items, it)
	}
	return q, rows.Err()
}

// brCertRetryable says whether RetryBRCert would change anything.
func brCertRetryable(ocrStatus, verifyStatus, certNumber string) bool {
	if ocrStatus == string(domain.BRCertOCRError) {
		return true
	}
	return certNumber != "" &&
		(verifyStatus == string(domain.BRCertVerifyManualReview) || verifyStatus == string(domain.BRCertVerifyInvalid))
}

// BRCertRetry says which steps RetryBRCert queued again.
type BRCertRetry struct {
	OCR    bool `json:"ocr"`
	Verify bool `json:"verify"`
}

// ErrNothingToRetry means the row isn't in a failed state.
var ErrNothingToRetry = errors.New("nothing to retry")

// RetryBRCert sends a vendor's failed certificate steps round again: a
// failed read goes back to the OCR queue (only while the certificate file
// is still there), and a check that ended in manual review or invalid goes
// back to the eROC queue with fresh tries. ErrNotFound: no such vendor;
// ErrNothingToRetry: no step had failed.
func (s *Store) RetryBRCert(ctx context.Context, vendorID string) (BRCertRetry, error) {
	var out BRCertRetry
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return out, wrapErr("RetryBRCert: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var ocrStatus, verifyStatus, number string
	var hasDoc bool
	err = tx.QueryRow(ctx, `
		SELECT br_cert_ocr_status, br_cert_verify_status, br_cert_number,
		       EXISTS (SELECT 1 FROM media WHERE owner_type = 'vendor' AND owner_id = vendors.id
		               AND role = 'br_cert' AND status = 'ready')
		FROM vendors WHERE id = $1 FOR UPDATE`, vendorID).Scan(&ocrStatus, &verifyStatus, &number, &hasDoc)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, wrapErr("RetryBRCert: select from vendors", err)
	}
	if ocrStatus == string(domain.BRCertOCRError) && hasDoc {
		if _, err := tx.Exec(ctx, `UPDATE vendors SET br_cert_ocr_status = $2, br_cert_ocr_error = '' WHERE id = $1`,
			vendorID, domain.BRCertOCRPending); err != nil {
			return out, wrapErr("RetryBRCert: update vendors", err)
		}
		out.OCR = true
	}
	if number != "" && (verifyStatus == string(domain.BRCertVerifyManualReview) || verifyStatus == string(domain.BRCertVerifyInvalid)) {
		if _, err := tx.Exec(ctx, `
			UPDATE vendors SET br_cert_verify_status = $2, br_cert_attempts = 0, br_cert_message = '', br_cert_company_name = ''
			WHERE id = $1`, vendorID, domain.BRCertVerifyPending); err != nil {
			return out, wrapErr("RetryBRCert: update vendors", err)
		}
		out.Verify = true
	}
	if !out.OCR && !out.Verify {
		return out, ErrNothingToRetry
	}
	return out, tx.Commit(ctx)
}

// TranscriptQueueItem is one audio post and its transcript's state.
type TranscriptQueueItem struct {
	ContentID     string `json:"contentId"`
	Title         string `json:"title"`
	ContentStatus string `json:"contentStatus"`
	// Status is queued, working, done, failed, or none (the post has audio
	// but no transcript was ever asked for, e.g. uploaded while transcripts
	// were off).
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	Error       string     `json:"error,omitempty"`
	Language    string     `json:"language,omitempty"`
	DurationSec float64    `json:"durationSec,omitempty"`
	Lines       int        `json:"lines"`
	Edited      bool       `json:"edited,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// TranscriptStatusCount is how many audio posts are in one state.
type TranscriptStatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

// TranscriptNone is the status of an audio post with no transcript row.
const TranscriptNone = "none"

// TranscriptQueue lists audio posts (not archived) with their transcript
// state, failed and waiting ones first, then most recently changed; status
// filters to one state when not empty.
func (s *Store) TranscriptQueue(ctx context.Context, status string, limit int) ([]TranscriptStatusCount, []TranscriptQueueItem, error) {
	counts := []TranscriptStatusCount{}
	rows, err := s.Pool.Query(ctx, `
		SELECT COALESCE(t.status, 'none'), count(*)
		FROM content_items c LEFT JOIN content_transcripts t ON t.content_id = c.id
		WHERE c.type = 'audio' AND c.audio_path <> '' AND c.status <> 'archived'
		GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, nil, wrapErr("TranscriptQueue: select from content_items", err)
	}
	for rows.Next() {
		var c TranscriptStatusCount
		if err := rows.Scan(&c.Status, &c.Count); err != nil {
			rows.Close()
			return nil, nil, wrapErr("TranscriptQueue: read row", err)
		}
		counts = append(counts, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, wrapErr("TranscriptQueue: read rows", err)
	}

	items := []TranscriptQueueItem{}
	rows, err = s.Pool.Query(ctx, `
		SELECT c.id, c.title, c.status, COALESCE(t.status, 'none'), COALESCE(t.attempts, 0), COALESCE(t.error, ''),
		       COALESCE(t.language, ''), COALESCE(t.duration_sec, 0),
		       COALESCE(jsonb_array_length(t.segments), 0), COALESCE(t.edited, false), t.updated_at
		FROM content_items c LEFT JOIN content_transcripts t ON t.content_id = c.id
		WHERE c.type = 'audio' AND c.audio_path <> '' AND c.status <> 'archived'
		  AND ($1 = '' OR COALESCE(t.status, 'none') = $1)
		ORDER BY CASE COALESCE(t.status, 'none') WHEN 'failed' THEN 0 WHEN 'none' THEN 1
		              WHEN 'working' THEN 2 WHEN 'queued' THEN 3 ELSE 4 END,
		         COALESCE(t.updated_at, c.created_at) DESC
		LIMIT $2`, status, limit)
	if err != nil {
		return nil, nil, wrapErr("TranscriptQueue: select from content_items", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it TranscriptQueueItem
		if err := rows.Scan(&it.ContentID, &it.Title, &it.ContentStatus, &it.Status, &it.Attempts, &it.Error,
			&it.Language, &it.DurationSec, &it.Lines, &it.Edited, &it.UpdatedAt); err != nil {
			return nil, nil, wrapErr("TranscriptQueue: read row", err)
		}
		items = append(items, it)
	}
	return counts, items, rows.Err()
}

// TranscriptRetryTarget reads what a transcript retry needs: the post's
// audio upload and its transcript status (TranscriptNone when it has none).
// ErrNotFound when there's no audio post with audio under that id.
func (s *Store) TranscriptRetryTarget(ctx context.Context, contentID string) (audioPath, status string, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT c.audio_path, COALESCE(t.status, 'none')
		FROM content_items c LEFT JOIN content_transcripts t ON t.content_id = c.id
		WHERE c.id = $1 AND c.type = 'audio' AND c.audio_path <> ''`, contentID).Scan(&audioPath, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return audioPath, status, wrapErr("TranscriptRetryTarget: select from content_items", err)
}
