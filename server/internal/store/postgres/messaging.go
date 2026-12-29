package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/messaging"
)

// MessagingSettings reads the WhatsApp/SMS routing the admin dashboard
// sets, or the defaults (WhatsApp off, everything by SMS) until then.
func (s *Store) MessagingSettings(ctx context.Context) (messaging.Settings, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'messaging'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return messaging.DefaultSettings(), nil
	}
	if err != nil {
		return messaging.DefaultSettings(), wrapErr("MessagingSettings: select from platform_settings", err)
	}
	var st messaging.Settings
	if err := json.Unmarshal(raw, &st); err != nil {
		return messaging.DefaultSettings(), wrapErr("MessagingSettings: decode json", err)
	}
	return st.Normalize(), nil
}

func (s *Store) SetMessagingSettings(ctx context.Context, st messaging.Settings) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('messaging', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, jsonb(st.Normalize()))
	return wrapErr("SetMessagingSettings: insert into platform_settings", err)
}

// WhatsAppOptedIn reports whether phoneKey has a standing opt-in.
func (s *Store) WhatsAppOptedIn(ctx context.Context, phoneKey string) (bool, error) {
	var in bool
	err := s.Pool.QueryRow(ctx, `SELECT opted_in FROM whatsapp_consents WHERE phone_key = $1`, phoneKey).Scan(&in)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return in, wrapErr("WhatsAppOptedIn: select from whatsapp_consents", err)
}

// SetWhatsAppConsent records an opt-in or opt-out for phoneKey.
func (s *Store) SetWhatsAppConsent(ctx context.Context, phoneKey string, optIn bool, source string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO whatsapp_consents (phone_key, opted_in, source) VALUES ($1, $2, $3)
		ON CONFLICT (phone_key) DO UPDATE SET opted_in = EXCLUDED.opted_in, source = EXCLUDED.source, updated_at = now()`,
		phoneKey, optIn, source)
	return wrapErr("SetWhatsAppConsent: insert into whatsapp_consents", err)
}

// LogMessageSend records a send and prunes rows older than 30 days.
func (s *Store) LogMessageSend(ctx context.Context, r messaging.SendRecord) error {
	var msgID any
	if r.ProviderMessageID != "" {
		msgID = r.ProviderMessageID
	}
	errText := r.Error
	if len(errText) > 500 {
		errText = errText[:500]
	}
	if _, err := s.Pool.Exec(ctx, `
		INSERT INTO message_sends (kind, channel, provider, phone_key, provider_message_id, status, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (provider_message_id) WHERE provider_message_id IS NOT NULL DO NOTHING`,
		r.Kind, r.Channel, r.Provider, r.PhoneKey, msgID, r.Status, errText); err != nil {
		return wrapErr("LogMessageSend: insert into message_sends", err)
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM message_sends WHERE created_at < now() - interval '30 days'`)
	return wrapErr("LogMessageSend: delete from message_sends", err)
}

// UpdateMessageStatus applies a delivery status from Meta's webhook. A
// status only moves forward (sent, delivered, read), except failed, which
// always wins; Meta retries webhooks and can deliver them out of order.
// It reports whether a row matched.
func (s *Store) UpdateMessageStatus(ctx context.Context, providerMessageID, status, errText string) (bool, error) {
	if len(errText) > 500 {
		errText = errText[:500]
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE message_sends SET status = $2, error = CASE WHEN $3 <> '' THEN $3 ELSE error END, updated_at = now()
		WHERE provider_message_id = $1
		  AND status <> 'failed'
		  AND ($2 = 'failed' OR array_position(ARRAY['sent','delivered','read','played'], $2)
		                      > coalesce(array_position(ARRAY['sent','delivered','read','played'], status), 0))`,
		providerMessageID, status, errText)
	if err != nil {
		return false, wrapErr("UpdateMessageStatus: update message_sends", err)
	}
	return tag.RowsAffected() > 0, nil
}

// MessageSendCounts is sends in the last 24 hours by channel and status.
type MessageSendCounts map[string]map[string]int

func (s *Store) MessageSendsLast24h(ctx context.Context) (MessageSendCounts, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT channel, status, count(*) FROM message_sends
		WHERE created_at > now() - interval '1 day' GROUP BY channel, status`)
	if err != nil {
		return nil, wrapErr("MessageSendsLast24h: select from message_sends", err)
	}
	defer rows.Close()
	out := MessageSendCounts{}
	for rows.Next() {
		var ch, st string
		var n int
		if err := rows.Scan(&ch, &st, &n); err != nil {
			return nil, wrapErr("MessageSendsLast24h: read row", err)
		}
		if out[ch] == nil {
			out[ch] = map[string]int{}
		}
		out[ch][st] = n
	}
	return out, rows.Err()
}
