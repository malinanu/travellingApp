package postgres

import (
	"context"
	"strings"
	"time"
)

// WebhookRejection is a payment notification turned away before anything
// was applied.
type WebhookRejection struct {
	ID         int64     `json:"id"`
	Endpoint   string    `json:"endpoint"`
	Gateway    string    `json:"gateway"`
	Reason     string    `json:"reason"`
	Detail     string    `json:"detail"`
	OrderRef   string    `json:"orderRef"`
	RemoteIP   string    `json:"remoteIp"`
	ReceivedAt time.Time `json:"receivedAt"`
}

// WebhookRejectionCount is how many rejections of one kind came in.
type WebhookRejectionCount struct {
	Endpoint string `json:"endpoint"`
	Gateway  string `json:"gateway"`
	Reason   string `json:"reason"`
	Count    int64  `json:"count"`
}

// clip makes sender-supplied text safe to store: valid UTF-8, no NUL
// bytes (Postgres refuses both), at most n bytes.
func clip(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

// RecordWebhookRejection stores one rejection. Fields are clipped, since
// they come from whoever sent the request.
func (s *Store) RecordWebhookRejection(ctx context.Context, r WebhookRejection) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO payment_webhook_rejections (endpoint, gateway, reason, detail, order_ref, remote_ip)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		clip(r.Endpoint, 32), clip(r.Gateway, 32), clip(r.Reason, 32), clip(r.Detail, 300), clip(r.OrderRef, 100), clip(r.RemoteIP, 64))
	return wrapErr("RecordWebhookRejection: insert into payment_webhook_rejections", err)
}

// WebhookRejections lists rejections since since, newest first, and counts
// them by endpoint, gateway and reason.
func (s *Store) WebhookRejections(ctx context.Context, since time.Time, limit int) ([]WebhookRejection, []WebhookRejectionCount, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, endpoint, gateway, reason, detail, order_ref, remote_ip, received_at
		FROM payment_webhook_rejections WHERE received_at >= $1 ORDER BY received_at DESC, id DESC LIMIT $2`, since, limit)
	if err != nil {
		return nil, nil, wrapErr("WebhookRejections: select from payment_webhook_rejections", err)
	}
	defer rows.Close()
	list := []WebhookRejection{}
	for rows.Next() {
		var r WebhookRejection
		if err := rows.Scan(&r.ID, &r.Endpoint, &r.Gateway, &r.Reason, &r.Detail, &r.OrderRef, &r.RemoteIP, &r.ReceivedAt); err != nil {
			return nil, nil, wrapErr("WebhookRejections: read row", err)
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, wrapErr("WebhookRejections: read rows", err)
	}
	crows, err := s.Pool.Query(ctx, `SELECT endpoint, gateway, reason, count(*) FROM payment_webhook_rejections
		WHERE received_at >= $1 GROUP BY 1,2,3 ORDER BY 4 DESC`, since)
	if err != nil {
		return nil, nil, wrapErr("WebhookRejections: select from payment_webhook_rejections", err)
	}
	defer crows.Close()
	counts := []WebhookRejectionCount{}
	for crows.Next() {
		var c WebhookRejectionCount
		if err := crows.Scan(&c.Endpoint, &c.Gateway, &c.Reason, &c.Count); err != nil {
			return nil, nil, wrapErr("WebhookRejections: read row", err)
		}
		counts = append(counts, c)
	}
	return list, counts, crows.Err()
}

// PruneWebhookRejections deletes rejections received before cutoff.
func (s *Store) PruneWebhookRejections(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM payment_webhook_rejections WHERE received_at < $1`, cutoff)
	if err != nil {
		return 0, wrapErr("PruneWebhookRejections: delete from payment_webhook_rejections", err)
	}
	return tag.RowsAffected(), nil
}
