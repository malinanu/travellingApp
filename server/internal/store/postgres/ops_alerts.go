package postgres

import (
	"context"
	"time"
)

// Internal alerts (migration 175; httpapi's ops_alerts.go).

// OpsAlertSettings returns the admin's on/off switches by key. A key with
// no row is missing from the map and uses the code default.
func (s *Store) OpsAlertSettings(ctx context.Context) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `SELECT alert_key, enabled FROM ops_alert_settings`)
	if err != nil {
		return nil, wrapErr("OpsAlertSettings: select from ops_alert_settings", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		var on bool
		if err := rows.Scan(&k, &on); err != nil {
			return nil, wrapErr("OpsAlertSettings: read row", err)
		}
		out[k] = on
	}
	return out, rows.Err()
}

// SetOpsAlertSetting switches one alert or channel on or off.
func (s *Store) SetOpsAlertSetting(ctx context.Context, key string, enabled bool, by string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO ops_alert_settings (alert_key, enabled, updated_by, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (alert_key) DO UPDATE SET enabled = EXCLUDED.enabled,
			updated_by = EXCLUDED.updated_by, updated_at = now()`, key, enabled, by)
	return wrapErr("SetOpsAlertSetting: insert into ops_alert_settings", err)
}

// OpsAlertState is what the alerts task last saw and sent for one alert.
type OpsAlertState struct {
	Key        string     `json:"key"`
	Active     bool       `json:"active"`
	Items      []string   `json:"-"`
	Detail     string     `json:"detail"`
	Since      *time.Time `json:"since,omitempty"`
	LastSentAt *time.Time `json:"lastSentAt,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// OpsAlertStates returns every alert's state by key.
func (s *Store) OpsAlertStates(ctx context.Context) (map[string]OpsAlertState, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT alert_key, active, items, detail, since, last_sent_at, last_error, updated_at
		FROM ops_alert_state`)
	if err != nil {
		return nil, wrapErr("OpsAlertStates: select from ops_alert_state", err)
	}
	defer rows.Close()
	out := map[string]OpsAlertState{}
	for rows.Next() {
		var st OpsAlertState
		if err := rows.Scan(&st.Key, &st.Active, &st.Items, &st.Detail, &st.Since, &st.LastSentAt, &st.LastError, &st.UpdatedAt); err != nil {
			return nil, wrapErr("OpsAlertStates: read row", err)
		}
		out[st.Key] = st
	}
	return out, rows.Err()
}

// SaveOpsAlertState writes one alert's state.
func (s *Store) SaveOpsAlertState(ctx context.Context, st OpsAlertState) error {
	items := st.Items
	if items == nil {
		items = []string{}
	}
	if len(st.Detail) > 2000 {
		st.Detail = st.Detail[:2000]
	}
	if len(st.LastError) > 500 {
		st.LastError = st.LastError[:500]
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO ops_alert_state (alert_key, active, items, detail, since, last_sent_at, last_error, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (alert_key) DO UPDATE SET active = EXCLUDED.active, items = EXCLUDED.items,
			detail = EXCLUDED.detail, since = EXCLUDED.since, last_sent_at = EXCLUDED.last_sent_at,
			last_error = EXCLUDED.last_error, updated_at = now()`,
		st.Key, st.Active, items, st.Detail, st.Since, st.LastSentAt, st.LastError)
	return wrapErr("SaveOpsAlertState: insert into ops_alert_state", err)
}

// OpsAlertReadings are the counts the alerts task checks that no other
// report already reads.
type OpsAlertReadings struct {
	// WebhookRejections is payment webhooks refused in the spike window.
	WebhookRejections int
	// SMSFailed and WhatsAppFailed are failed sends (codes and other
	// messages) in the phone failure window.
	SMSFailed      int
	WhatsAppFailed int
	// OutboxFailed is outbox events that gave up, with when the newest of
	// them was created (zero when none).
	OutboxFailed int
	OutboxLatest time.Time
}

// OpsAlertReadings reads them in one round trip. Each sub-select uses an
// existing index (received_at, created_at or status).
func (s *Store) OpsAlertReadings(ctx context.Context, webhookSince, phoneSince time.Time) (OpsAlertReadings, error) {
	var r OpsAlertReadings
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM payment_webhook_rejections WHERE received_at > $1),
			(SELECT count(*) FROM message_sends WHERE created_at > $2 AND status = 'failed' AND channel = 'sms'),
			(SELECT count(*) FROM message_sends WHERE created_at > $2 AND status = 'failed' AND channel = 'whatsapp'),
			(SELECT count(*) FROM outbox_events WHERE status = 'failed'),
			(SELECT COALESCE(max(created_at), 'epoch') FROM outbox_events WHERE status = 'failed')`,
		webhookSince, phoneSince,
	).Scan(&r.WebhookRejections, &r.SMSFailed, &r.WhatsAppFailed, &r.OutboxFailed, &r.OutboxLatest)
	return r, wrapErr("OpsAlertReadings: select", err)
}
