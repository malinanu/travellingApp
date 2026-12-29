package postgres

// SMS and WhatsApp send log, per-provider failure rates and the SMS
// balance reading (BG16, internal/http/sms_health.go). message_sends never
// holds a code: only kind, channel, provider, the number's key, the result
// and the provider's error.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MessageProviderStat is sends through one provider and channel since a
// point in time.
type MessageProviderStat struct {
	Provider     string     `json:"provider"`
	Channel      string     `json:"channel"`
	Total        int64      `json:"total"`
	Failed       int64      `json:"failed"`
	LastFailedAt *time.Time `json:"lastFailedAt,omitempty"`
	LastError    string     `json:"lastError,omitempty"`
}

// MessageProviderStats counts sends and failures by provider and channel
// since since. A WhatsApp message Meta later reports as failed counts as
// failed.
func (s *Store) MessageProviderStats(ctx context.Context, since time.Time) ([]MessageProviderStat, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT provider, channel, count(*),
		       count(*) FILTER (WHERE status = 'failed'),
		       max(created_at) FILTER (WHERE status = 'failed'),
		       coalesce((array_agg(error ORDER BY created_at DESC) FILTER (WHERE status = 'failed'))[1], '')
		FROM message_sends
		WHERE created_at > $1
		GROUP BY provider, channel
		ORDER BY provider, channel`, since)
	if err != nil {
		return nil, wrapErr("MessageProviderStats: select from message_sends", err)
	}
	defer rows.Close()
	out := []MessageProviderStat{}
	for rows.Next() {
		var st MessageProviderStat
		if err := rows.Scan(&st.Provider, &st.Channel, &st.Total, &st.Failed, &st.LastFailedAt, &st.LastError); err != nil {
			return nil, wrapErr("MessageProviderStats: read row", err)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// MessageSendRow is one row of the admin send log.
type MessageSendRow struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Channel   string    `json:"channel"`
	Provider  string    `json:"provider"`
	PhoneKey  string    `json:"-"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// MessageSendFilter narrows the send log. Empty fields match everything;
// BeforeID pages back from the given id.
type MessageSendFilter struct {
	Status   string
	Provider string
	Channel  string
	BeforeID int64
	Limit    int
}

// RecentMessageSends lists sends newest first.
func (s *Store) RecentMessageSends(ctx context.Context, f MessageSendFilter) ([]MessageSendRow, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, kind, channel, provider, phone_key, status, error, created_at, updated_at
		FROM message_sends
		WHERE ($1 = '' OR status = $1)
		  AND ($2 = '' OR provider = $2)
		  AND ($3 = '' OR channel = $3)
		  AND ($4 = 0 OR id < $4)
		ORDER BY id DESC
		LIMIT $5`, f.Status, f.Provider, f.Channel, f.BeforeID, f.Limit)
	if err != nil {
		return nil, wrapErr("RecentMessageSends: select from message_sends", err)
	}
	defer rows.Close()
	out := []MessageSendRow{}
	for rows.Next() {
		var r MessageSendRow
		if err := rows.Scan(&r.ID, &r.Kind, &r.Channel, &r.Provider, &r.PhoneKey, &r.Status, &r.Error, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, wrapErr("RecentMessageSends: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SMSBalanceHealth is the last balance reading of one SMS provider.
type SMSBalanceHealth struct {
	Provider    string    `json:"provider"`
	State       string    `json:"state"` // ok | low | error | not_configured
	Balance     *float64  `json:"balance,omitempty"`
	BalanceText string    `json:"balanceText,omitempty"`
	Threshold   float64   `json:"threshold"`
	Detail      string    `json:"detail,omitempty"`
	CheckedAt   time.Time `json:"checkedAt"`
	StateSince  time.Time `json:"stateSince"`
}

// SaveSMSBalanceHealth stores a reading; StateSince moves only when the
// state changes.
func (s *Store) SaveSMSBalanceHealth(ctx context.Context, h SMSBalanceHealth) (SMSBalanceHealth, error) {
	var out SMSBalanceHealth
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO sms_balance_health (provider, state, balance, balance_text, threshold, detail, checked_at, state_since)
		VALUES ($1,$2,$3,$4,$5,$6,now(),now())
		ON CONFLICT (provider) DO UPDATE SET
			state=EXCLUDED.state, balance=EXCLUDED.balance, balance_text=EXCLUDED.balance_text,
			threshold=EXCLUDED.threshold, detail=EXCLUDED.detail, checked_at=now(),
			state_since=CASE WHEN sms_balance_health.state = EXCLUDED.state THEN sms_balance_health.state_since ELSE now() END
		RETURNING provider, state, balance, balance_text, threshold, detail, checked_at, state_since`,
		h.Provider, h.State, h.Balance, clipErr(h.BalanceText, 100), h.Threshold, clipErr(h.Detail, 500)).Scan(
		&out.Provider, &out.State, &out.Balance, &out.BalanceText, &out.Threshold, &out.Detail, &out.CheckedAt, &out.StateSince)
	return out, wrapErr("SaveSMSBalanceHealth: insert into sms_balance_health", err)
}

// SMSBalanceHealth returns the last reading; ErrNotFound before the first.
func (s *Store) SMSBalanceHealth(ctx context.Context, provider string) (SMSBalanceHealth, error) {
	var h SMSBalanceHealth
	err := s.Pool.QueryRow(ctx, `
		SELECT provider, state, balance, balance_text, threshold, detail, checked_at, state_since
		FROM sms_balance_health WHERE provider = $1`, provider).Scan(
		&h.Provider, &h.State, &h.Balance, &h.BalanceText, &h.Threshold, &h.Detail, &h.CheckedAt, &h.StateSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, wrapErr("SMSBalanceHealth: select from sms_balance_health", err)
}
