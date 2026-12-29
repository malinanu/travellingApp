package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// WebhookLogEntry is one payment notification as it reached the API. The
// payload and headers are stored with secrets masked; ReplayEnc (never
// sent to admin) is the sealed original, kept while it can be replayed.
type WebhookLogEntry struct {
	ID               int64             `json:"id"`
	Endpoint         string            `json:"endpoint"`
	Gateway          string            `json:"gateway"`
	Path             string            `json:"path"`
	Signature        string            `json:"signature"`
	Outcome          string            `json:"outcome"`
	Detail           string            `json:"detail"`
	HTTPStatus       int               `json:"httpStatus"`
	OrderRef         string            `json:"orderRef"`
	SubscriptionRef  string            `json:"subscriptionRef"`
	EventKey         string            `json:"eventKey"`
	ContentType      string            `json:"contentType"`
	Headers          map[string]string `json:"headers,omitempty"`
	Payload          string            `json:"payload,omitempty"`
	PayloadTruncated bool              `json:"payloadTruncated"`
	ReplayEnc        string            `json:"-"`
	RemoteIP         string            `json:"remoteIp"`
	ReplayOf         *int64            `json:"replayOf,omitempty"`
	ReplayedBy       string            `json:"replayedBy,omitempty"`
	ReplayCount      int               `json:"replayCount"`
	LastReplayAt     *time.Time        `json:"lastReplayAt,omitempty"`
	LastReplay       string            `json:"lastReplayOutcome,omitempty"`
	ResolvedAt       *time.Time        `json:"resolvedAt,omitempty"`
	ReceivedAt       time.Time         `json:"receivedAt"`

	// Replayable: a sealed original is kept and nothing applied it yet.
	Replayable bool `json:"replayable"`
	// What the order reference matched, for links in admin.
	BookingID   string `json:"bookingId,omitempty"`
	BookingCode string `json:"bookingCode,omitempty"`
	VendorID    string `json:"vendorId,omitempty"`
	OrderKind   string `json:"orderKind,omitempty"`
}

// WebhookLogFilter narrows the admin list. Empty fields match anything.
type WebhookLogFilter struct {
	Gateway  string
	Endpoint string
	Outcome  string
	OrderRef string
	Since    time.Time
	Until    time.Time
	BeforeID int64
	Limit    int
}

// ErrWebhookNotReplayable: the entry has no sealed original, was already
// applied, or another replay of it is running.
var ErrWebhookNotReplayable = errors.New("webhook entry can't be replayed")

// webhookSettled are outcomes after which a replay could change nothing.
var webhookSettled = []string{"applied", "duplicate", "ignored"}

// WebhookSettled reports whether an outcome means the notification needs
// nothing more (so its sealed original isn't kept).
func WebhookSettled(outcome string) bool {
	for _, o := range webhookSettled {
		if o == outcome {
			return true
		}
	}
	return false
}

// RecordWebhookLog stores one notification and returns its id. Text
// fields come from whoever sent the request, so they are clipped.
func (s *Store) RecordWebhookLog(ctx context.Context, e WebhookLogEntry) (int64, error) {
	headers := map[string]string{}
	for k, v := range e.Headers {
		headers[clip(k, 64)] = clip(v, 512)
	}
	hj, _ := json.Marshal(headers)
	if WebhookSettled(e.Outcome) {
		e.ReplayEnc = ""
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `INSERT INTO payment_webhook_log (endpoint, gateway, path, signature, outcome, detail,
			http_status, order_ref, subscription_ref, event_key, content_type, headers, payload, payload_truncated,
			replay_enc, remote_ip, replay_of, replayed_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING id`,
		clip(e.Endpoint, 32), clip(e.Gateway, 32), clip(e.Path, 200), clip(e.Signature, 16), clip(e.Outcome, 32),
		clip(e.Detail, 500), e.HTTPStatus, clip(e.OrderRef, 100), clip(e.SubscriptionRef, 100), clip(e.EventKey, 200),
		clip(e.ContentType, 100), hj, clip(e.Payload, 70<<10), e.PayloadTruncated, e.ReplayEnc, clip(e.RemoteIP, 64),
		e.ReplayOf, clip(e.ReplayedBy, 64)).Scan(&id)
	return id, wrapErr("RecordWebhookLog: insert into payment_webhook_log", err)
}

const webhookLogCols = `l.id, l.endpoint, l.gateway, l.path, l.signature, l.outcome, l.detail, l.http_status,
	l.order_ref, l.subscription_ref, l.event_key, l.content_type, l.headers, l.payload_truncated, l.remote_ip,
	l.replay_of, l.replayed_by, l.replay_count, l.last_replay_at, l.last_replay_outcome, l.resolved_at, l.received_at,
	l.replay_enc <> '' AND l.replay_of IS NULL AND l.resolved_at IS NULL,
	COALESCE(b.id, ''), COALESCE(b.code, ''), COALESCE(b.vendor_id, po.vendor_id, ac.advertiser_vendor_id, ''),
	COALESCE(po.kind, pu.purpose, CASE WHEN b.id IS NOT NULL THEN 'booking' END, '')`

// The order reference is resolved per endpoint: a booking payment, a
// billing order (subscription or saved card), or a one-off purchase.
const webhookLogFrom = ` FROM payment_webhook_log l
	LEFT JOIN payments p ON l.endpoint = 'bookings' AND l.order_ref <> '' AND p.gateway = l.gateway AND p.gateway_order_id = l.order_ref
	LEFT JOIN bookings b ON b.id = p.booking_id
	LEFT JOIN payment_orders po ON l.endpoint = 'billing' AND l.order_ref <> '' AND po.order_id = l.order_ref
	LEFT JOIN purchases pu ON l.endpoint = 'purchases' AND l.order_ref <> '' AND pu.id = l.order_ref
	LEFT JOIN ad_campaigns ac ON pu.purpose = 'ad_campaign' AND ac.id = pu.subject_id `

func scanWebhookLog(row pgx.Row, withPayload bool) (WebhookLogEntry, error) {
	var e WebhookLogEntry
	var hj []byte
	dest := []any{&e.ID, &e.Endpoint, &e.Gateway, &e.Path, &e.Signature, &e.Outcome, &e.Detail, &e.HTTPStatus,
		&e.OrderRef, &e.SubscriptionRef, &e.EventKey, &e.ContentType, &hj, &e.PayloadTruncated, &e.RemoteIP,
		&e.ReplayOf, &e.ReplayedBy, &e.ReplayCount, &e.LastReplayAt, &e.LastReplay, &e.ResolvedAt, &e.ReceivedAt,
		&e.Replayable, &e.BookingID, &e.BookingCode, &e.VendorID, &e.OrderKind}
	if withPayload {
		dest = append(dest, &e.Payload, &e.ReplayEnc)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return e, ErrNotFound
		}
		return e, wrapErr("scanWebhookLog: read row", err)
	}
	if len(hj) > 0 {
		_ = json.Unmarshal(hj, &e.Headers)
	}
	return e, nil
}

// WebhookLogs lists notifications newest first, without their payloads.
func (s *Store) WebhookLogs(ctx context.Context, f WebhookLogFilter) ([]WebhookLogEntry, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.Gateway != "" {
		add("l.gateway = $%d", f.Gateway)
	}
	if f.Endpoint != "" {
		add("l.endpoint = $%d", f.Endpoint)
	}
	switch f.Outcome {
	case "":
	case "needs_attention":
		// Not applied and not replayed into place since.
		where = append(where, "l.outcome NOT IN ('applied','duplicate','ignored') AND l.resolved_at IS NULL AND l.replay_of IS NULL")
	default:
		add("l.outcome = $%d", f.Outcome)
	}
	if f.OrderRef != "" {
		add("l.order_ref = $%d", f.OrderRef)
	}
	if !f.Since.IsZero() {
		add("l.received_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("l.received_at < $%d", f.Until)
	}
	if f.BeforeID > 0 {
		add("l.id < $%d", f.BeforeID)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := s.Pool.Query(ctx, `SELECT `+webhookLogCols+webhookLogFrom+`WHERE `+strings.Join(where, " AND ")+
		fmt.Sprintf(` ORDER BY l.received_at DESC, l.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return nil, wrapErr("WebhookLogs: query", err)
	}
	defer rows.Close()
	list := []WebhookLogEntry{}
	for rows.Next() {
		e, err := scanWebhookLog(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

// WebhookLogByID is one entry with its masked payload and sealed original.
func (s *Store) WebhookLogByID(ctx context.Context, id int64) (WebhookLogEntry, error) {
	return scanWebhookLog(s.Pool.QueryRow(ctx, `SELECT `+webhookLogCols+`, l.payload, l.replay_enc`+webhookLogFrom+`WHERE l.id = $1`, id), true)
}

// WebhookReplays lists the replays of one entry, newest first.
func (s *Store) WebhookReplays(ctx context.Context, id int64) ([]WebhookLogEntry, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+webhookLogCols+webhookLogFrom+`WHERE l.replay_of = $1 ORDER BY l.id DESC LIMIT 50`, id)
	if err != nil {
		return nil, wrapErr("WebhookReplays: query", err)
	}
	defer rows.Close()
	list := []WebhookLogEntry{}
	for rows.Next() {
		e, err := scanWebhookLog(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

// ClaimWebhookReplay marks an entry as being replayed, so two admins (or
// a double click) can't replay it at once. A claim older than staleAfter
// (a replay that crashed) can be taken over. Returns the entry with its
// sealed original, or ErrWebhookNotReplayable / ErrNotFound.
func (s *Store) ClaimWebhookReplay(ctx context.Context, id int64, staleAfter time.Duration) (WebhookLogEntry, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE payment_webhook_log SET replay_started_at = now()
		WHERE id = $1 AND replay_enc <> '' AND replay_of IS NULL AND resolved_at IS NULL
		  AND outcome NOT IN ('applied','duplicate','ignored')
		  AND (replay_started_at IS NULL OR replay_started_at < now() - make_interval(secs => $2))`,
		id, staleAfter.Seconds())
	if err != nil {
		return WebhookLogEntry{}, wrapErr("ClaimWebhookReplay: update payment_webhook_log", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.WebhookLogByID(ctx, id); err != nil {
			return WebhookLogEntry{}, err
		}
		return WebhookLogEntry{}, ErrWebhookNotReplayable
	}
	return s.WebhookLogByID(ctx, id)
}

// FinishWebhookReplay records a replay's outcome on the original entry and
// releases the claim. resolved (the replay applied it) also drops the
// sealed original, since it is no longer needed.
func (s *Store) FinishWebhookReplay(ctx context.Context, id int64, outcome string, resolved bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE payment_webhook_log SET replay_started_at = NULL,
			replay_count = replay_count + 1, last_replay_at = now(), last_replay_outcome = $2,
			resolved_at = CASE WHEN $3 THEN now() ELSE resolved_at END,
			replay_enc = CASE WHEN $3 THEN '' ELSE replay_enc END
		WHERE id = $1`, id, clip(outcome, 32), resolved)
	return wrapErr("FinishWebhookReplay: update payment_webhook_log", err)
}

// WebhookLogCount is how many notifications of one kind came in.
type WebhookLogCount struct {
	Gateway string `json:"gateway"`
	Outcome string `json:"outcome"`
	Count   int64  `json:"count"`
}

// WebhookLogCounts counts notifications since since by gateway and outcome.
func (s *Store) WebhookLogCounts(ctx context.Context, since time.Time) ([]WebhookLogCount, error) {
	rows, err := s.Pool.Query(ctx, `SELECT gateway, outcome, count(*) FROM payment_webhook_log
		WHERE received_at >= $1 AND replay_of IS NULL GROUP BY 1,2 ORDER BY 3 DESC`, since)
	if err != nil {
		return nil, wrapErr("WebhookLogCounts: select from payment_webhook_log", err)
	}
	defer rows.Close()
	out := []WebhookLogCount{}
	for rows.Next() {
		var c WebhookLogCount
		if err := rows.Scan(&c.Gateway, &c.Outcome, &c.Count); err != nil {
			return nil, wrapErr("WebhookLogCounts: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// PruneWebhookLog deletes notifications received before cutoff.
func (s *Store) PruneWebhookLog(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM payment_webhook_log WHERE received_at < $1`, cutoff)
	if err != nil {
		return 0, wrapErr("PruneWebhookLog: delete from payment_webhook_log", err)
	}
	return tag.RowsAffected(), nil
}
