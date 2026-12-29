package postgres

import (
	"context"
	"time"
)

// OpsCount is one live count behind the admin dashboard's "Needs attention"
// tiles and bell buckets, with the time of its newest row (zero when none).
type OpsCount struct {
	Count  int       `json:"count"`
	Latest time.Time `json:"latest"`
}

// OpsAttentionCounts holds the operational counts admins act on. Every
// field is read live, so a tile can never drift from the page it links to.
type OpsAttentionCounts struct {
	OpenSupportTickets   OpsCount `json:"openSupportTickets"`
	OpenReports          OpsCount `json:"openReports"`
	EmailFailures24h     OpsCount `json:"emailFailures24h"`
	WebhookRejections24h OpsCount `json:"webhookRejections24h"`
	PaymentIssues24h     OpsCount `json:"paymentIssues24h"`
	OutboxFailed         OpsCount `json:"outboxFailed"`
	PushFailed7d         OpsCount `json:"pushFailed7d"`
	PushScheduled        OpsCount `json:"pushScheduled"`
	// NextPushAt is the soonest scheduled push campaign (zero when none).
	NextPushAt time.Time `json:"nextPushAt"`
}

// OpsAttentionCounts reads every count in one round trip. Each sub-select
// uses an existing index (status or received_at/created_at).
func (s *Store) OpsAttentionCounts(ctx context.Context) (OpsAttentionCounts, error) {
	var c OpsAttentionCounts
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM support_tickets WHERE status = 'open'),
			(SELECT COALESCE(max(created_at), 'epoch') FROM support_tickets WHERE status = 'open'),
			(SELECT count(*) FROM content_reports WHERE status = 'open'),
			(SELECT COALESCE(max(created_at), 'epoch') FROM content_reports WHERE status = 'open'),
			(SELECT count(*) FROM email_messages
				WHERE status IN ('failed', 'bounced', 'complained') AND created_at > now() - interval '24 hours'),
			(SELECT COALESCE(max(updated_at), 'epoch') FROM email_messages
				WHERE status IN ('failed', 'bounced', 'complained') AND created_at > now() - interval '24 hours'),
			(SELECT count(*) FROM payment_webhook_rejections WHERE received_at > now() - interval '24 hours'),
			(SELECT COALESCE(max(received_at), 'epoch') FROM payment_webhook_rejections WHERE received_at > now() - interval '24 hours'),
			(SELECT count(*) FROM payment_events WHERE outcome <> '' AND received_at > now() - interval '24 hours'),
			(SELECT COALESCE(max(received_at), 'epoch') FROM payment_events WHERE outcome <> '' AND received_at > now() - interval '24 hours'),
			(SELECT count(*) FROM outbox_events WHERE status = 'failed'),
			(SELECT COALESCE(max(created_at), 'epoch') FROM outbox_events WHERE status = 'failed'),
			(SELECT count(*) FROM push_campaigns WHERE status = 'failed' AND updated_at > now() - interval '7 days'),
			(SELECT COALESCE(max(updated_at), 'epoch') FROM push_campaigns WHERE status = 'failed' AND updated_at > now() - interval '7 days'),
			(SELECT count(*) FROM push_campaigns WHERE status = 'scheduled'),
			(SELECT COALESCE(max(updated_at), 'epoch') FROM push_campaigns WHERE status = 'scheduled'),
			(SELECT COALESCE(min(scheduled_at), 'epoch') FROM push_campaigns WHERE status = 'scheduled')`,
	).Scan(
		&c.OpenSupportTickets.Count, &c.OpenSupportTickets.Latest,
		&c.OpenReports.Count, &c.OpenReports.Latest,
		&c.EmailFailures24h.Count, &c.EmailFailures24h.Latest,
		&c.WebhookRejections24h.Count, &c.WebhookRejections24h.Latest,
		&c.PaymentIssues24h.Count, &c.PaymentIssues24h.Latest,
		&c.OutboxFailed.Count, &c.OutboxFailed.Latest,
		&c.PushFailed7d.Count, &c.PushFailed7d.Latest,
		&c.PushScheduled.Count, &c.PushScheduled.Latest,
		&c.NextPushAt,
	)
	return c, wrapErr("OpsAttentionCounts: select", err)
}

// AdminNotificationsLastRead is when adminID last marked the bell read
// (the Unix epoch when never).
func (s *Store) AdminNotificationsLastRead(ctx context.Context, adminID string) (time.Time, error) {
	var t time.Time
	err := s.Pool.QueryRow(ctx,
		`SELECT COALESCE((SELECT last_read_at FROM admin_notification_reads WHERE admin_id=$1), '1970-01-01')`, adminID,
	).Scan(&t)
	return t, wrapErr("AdminNotificationsLastRead: select", err)
}
