package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/bgjobs"
)

// Email categories decide which suppressions apply.
const (
	EmailSecurity      = "security"      // password reset, sign-in changes, setup links
	EmailTransactional = "transactional" // bookings, billing, support
	EmailNotification  = "notification"  // reports and other optional mail
	EmailMarketing     = "marketing"     // news and offers (none sent yet)
)

// Email statuses. queued → sent → delivered is the happy path; the
// provider's webhooks move a message to delivery_delayed, bounced or
// complained. suppressed and skipped mean nothing was sent.
const (
	EmailQueued          = "queued"
	EmailSent            = "sent"
	EmailDeliveryDelayed = "delivery_delayed"
	EmailDelivered       = "delivered"
	EmailBounced         = "bounced"
	EmailComplained      = "complained"
	EmailFailed          = "failed"
	EmailSuppressed      = "suppressed" // the address is on the suppression list
	EmailSkipped         = "skipped"    // no email provider configured
)

// Suppression reasons.
const (
	SuppressHardBounce = "hard_bounce"
	SuppressComplaint  = "complaint"
	SuppressManual     = "manual"
)

// ErrNoJobQueue is returned by QueueEmail when the store has no job
// inserter (CLI tools, tests without River).
var ErrNoJobQueue = errors.New("store: no job queue configured")

// NewEmail is one email to log and queue.
type NewEmail struct {
	Key      string // catalogue key, e.g. "auth.password_reset"
	Category string
	To       string
	ToUserID string
	Subject  string
	HTML     string
	Text     string
	// IdempotencyKey makes queueing the same email twice a no-op (a
	// scheduler pass that runs again). Left empty, every call is new.
	IdempotencyKey string
}

// EmailMessage is one row of the email log.
type EmailMessage struct {
	ID                string     `json:"id"`
	Key               string     `json:"key"`
	Category          string     `json:"category"`
	To                string     `json:"to"`
	ToUserID          string     `json:"toUserId,omitempty"`
	Subject           string     `json:"subject"`
	HTML              string     `json:"html,omitempty"`
	Text              string     `json:"text,omitempty"`
	IdempotencyKey    string     `json:"-"`
	Status            string     `json:"status"`
	Provider          string     `json:"provider"`
	ProviderMessageID string     `json:"providerMessageId,omitempty"`
	Error             string     `json:"error,omitempty"`
	Detail            string     `json:"detail,omitempty"`
	Attempts          int        `json:"attempts"`
	CreatedAt         time.Time  `json:"createdAt"`
	SentAt            *time.Time `json:"sentAt,omitempty"`
	DeliveredAt       *time.Time `json:"deliveredAt,omitempty"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	// BodiesClearedAt is when the stored bodies were dropped: after 30
	// days, or as soon as a security email is finished with.
	BodiesClearedAt *time.Time `json:"bodiesClearedAt,omitempty"`
}

func newEmailID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "eml_" + hex.EncodeToString(b)
}

// NormalizeEmailAddress is the form suppressions are keyed by.
func NormalizeEmailAddress(addr string) string {
	return strings.ToLower(strings.TrimSpace(addr))
}

// QueueEmail logs an email and queues the job that sends it, in one
// transaction. queued is false when an email with the same idempotency key
// already exists; its id is returned and nothing new is queued.
func (s *Store) QueueEmail(ctx context.Context, e NewEmail) (id string, queued bool, err error) {
	if s.Jobs == nil {
		return "", false, ErrNoJobQueue
	}
	switch e.Category {
	case EmailSecurity, EmailTransactional, EmailNotification, EmailMarketing:
	default:
		return "", false, fmt.Errorf("store: unknown email category %q", e.Category)
	}
	id = newEmailID()
	if e.IdempotencyKey == "" {
		e.IdempotencyKey = id
	}
	var toUser *string
	if e.ToUserID != "" {
		toUser = &e.ToUserID
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", false, wrapErr("QueueEmail: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `
		INSERT INTO email_messages (id, email_key, category, to_address, to_user_id, subject, html, text_body, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id`,
		id, e.Key, e.Category, strings.TrimSpace(e.To), toUser, e.Subject, e.HTML, e.Text, e.IdempotencyKey).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx, `SELECT id FROM email_messages WHERE idempotency_key = $1`, e.IdempotencyKey).Scan(&id); err != nil {
			return "", false, wrapErr("QueueEmail: select from email_messages", err)
		}
		return id, false, tx.Commit(ctx)
	}
	if err != nil {
		return "", false, wrapErr("QueueEmail: insert into email_messages", err)
	}
	if _, err := s.Jobs.InsertTx(ctx, tx, bgjobs.EmailMessage{MessageID: id}, nil); err != nil {
		return "", false, fmt.Errorf("queue email job: %w", err)
	}
	return id, true, tx.Commit(ctx)
}

// LogDirectEmail records an email the caller sends itself, right away
// (setup links shown on the admin's screen need the send result). Finish
// it with MarkEmailSent or MarkEmailFailed.
func (s *Store) LogDirectEmail(ctx context.Context, e NewEmail) (string, error) {
	id := newEmailID()
	var toUser *string
	if e.ToUserID != "" {
		toUser = &e.ToUserID
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO email_messages (id, email_key, category, to_address, to_user_id, subject, html, text_body, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $1)`,
		id, e.Key, e.Category, strings.TrimSpace(e.To), toUser, e.Subject, e.HTML, e.Text)
	return id, wrapErr("LogDirectEmail: insert into email_messages", err)
}

const emailCols = `id, email_key, category, to_address, COALESCE(to_user_id, ''), subject, html, text_body,
	idempotency_key, status, provider, COALESCE(provider_message_id, ''), error, detail, attempts,
	created_at, sent_at, delivered_at, updated_at, bodies_cleared_at`

// emailSummaryCols is emailCols without the bodies, for lists.
const emailSummaryCols = `id, email_key, category, to_address, COALESCE(to_user_id, ''), subject, '', '',
	idempotency_key, status, provider, COALESCE(provider_message_id, ''), error, detail, attempts,
	created_at, sent_at, delivered_at, updated_at, bodies_cleared_at`

func scanEmail(row pgx.Row) (EmailMessage, error) {
	var m EmailMessage
	err := row.Scan(&m.ID, &m.Key, &m.Category, &m.To, &m.ToUserID, &m.Subject, &m.HTML, &m.Text,
		&m.IdempotencyKey, &m.Status, &m.Provider, &m.ProviderMessageID, &m.Error, &m.Detail, &m.Attempts,
		&m.CreatedAt, &m.SentAt, &m.DeliveredAt, &m.UpdatedAt, &m.BodiesClearedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, wrapErr("scanEmail: read row", err)
}

// EmailByID returns one logged email.
func (s *Store) EmailByID(ctx context.Context, id string) (EmailMessage, error) {
	return scanEmail(s.Pool.QueryRow(ctx, `SELECT `+emailCols+` FROM email_messages WHERE id = $1`, id))
}

// StartEmailAttempt counts a send attempt.
func (s *Store) StartEmailAttempt(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE email_messages SET attempts = attempts + 1, updated_at = now() WHERE id = $1`, id)
	return wrapErr("StartEmailAttempt: update email_messages", err)
}

// securityBodyClear drops a security email's bodies once it is finished
// with: they hold live reset links, setup links and PINs, which nobody
// should be able to read back out of the log.
const securityBodyClear = `html = CASE WHEN category = 'security' THEN '' ELSE html END,
			text_body = CASE WHEN category = 'security' THEN '' ELSE text_body END,
			bodies_cleared_at = CASE WHEN category = 'security' THEN COALESCE(bodies_cleared_at, now()) ELSE bodies_cleared_at END`

// MarkEmailSent records a send the provider accepted. A webhook that
// already moved the message further on (delivered) is left alone.
func (s *Store) MarkEmailSent(ctx context.Context, id, provider, providerID string) error {
	var pid *string
	if providerID != "" {
		pid = &providerID
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE email_messages SET
			status = CASE WHEN status IN ('queued', 'failed') THEN 'sent' ELSE status END,
			provider = $2, provider_message_id = COALESCE($3, provider_message_id),
			error = '', sent_at = COALESCE(sent_at, now()), updated_at = now(),
			`+securityBodyClear+`
		WHERE id = $1`, id, provider, pid)
	return wrapErr("MarkEmailSent: exec", err)
}

// MarkEmailFailed records a failed attempt. final marks the message failed
// for good; otherwise it stays queued for River's next retry.
func (s *Store) MarkEmailFailed(ctx context.Context, id, provider, errText string, final bool) error {
	status := EmailQueued
	if final {
		status = EmailFailed
	}
	if len(errText) > 1000 {
		errText = errText[:1000]
	}
	q := `UPDATE email_messages SET status = $2, provider = $3, error = $4, updated_at = now()
		WHERE id = $1 AND status IN ('queued', 'failed')`
	if final {
		q = `UPDATE email_messages SET status = $2, provider = $3, error = $4, updated_at = now(),
			` + securityBodyClear + `
		WHERE id = $1 AND status IN ('queued', 'failed')`
	}
	_, err := s.Pool.Exec(ctx, q, id, status, provider, errText)
	return wrapErr("MarkEmailFailed: exec", err)
}

// MarkEmailNotSent records that a queued email was not sent (suppressed
// or skipped), with why.
func (s *Store) MarkEmailNotSent(ctx context.Context, id, status, detail string) error {
	if status != EmailSuppressed && status != EmailSkipped {
		return fmt.Errorf("store: %q is not a not-sent status", status)
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE email_messages SET status = $2, detail = $3, updated_at = now(),
			`+securityBodyClear+`
		WHERE id = $1 AND status = 'queued'`, id, status, detail)
	return wrapErr("MarkEmailNotSent: exec", err)
}

// EmailSuppression returns the suppression reason for an address, or ""
// when it isn't suppressed.
func (s *Store) EmailSuppression(ctx context.Context, address string) (string, error) {
	var reason string
	err := s.Pool.QueryRow(ctx, `SELECT reason FROM email_suppressions WHERE address = $1`,
		NormalizeEmailAddress(address)).Scan(&reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return reason, wrapErr("EmailSuppression: select from email_suppressions", err)
}

// SuppressionBlocks reports whether a suppression reason stops an email of
// this category. A complaint still lets security email through: someone
// who marked a booking email as spam may still need a password reset.
func SuppressionBlocks(reason, category string) bool {
	switch reason {
	case "":
		return false
	case SuppressComplaint:
		return category != EmailSecurity
	default:
		return true
	}
}

// AddEmailSuppression puts an address on the suppression list. A hard
// bounce or manual entry replaces a complaint (it blocks more); otherwise
// the first entry stays.
func (s *Store) AddEmailSuppression(ctx context.Context, address, reason, source, detail, createdBy string) error {
	address = NormalizeEmailAddress(address)
	if address == "" {
		return errors.New("store: empty suppression address")
	}
	var by *string
	if createdBy != "" {
		by = &createdBy
	}
	if len(detail) > 500 {
		detail = detail[:500]
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO email_suppressions (address, reason, source, detail, created_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (address) DO UPDATE SET
			reason = EXCLUDED.reason, source = EXCLUDED.source, detail = EXCLUDED.detail,
			created_by = EXCLUDED.created_by, created_at = now()
		WHERE email_suppressions.reason = 'complaint' AND EXCLUDED.reason <> 'complaint'`,
		address, reason, source, detail, by)
	return wrapErr("AddEmailSuppression: insert into email_suppressions", err)
}

// RemoveEmailSuppression takes an address off the list. It reports
// whether there was one.
func (s *Store) RemoveEmailSuppression(ctx context.Context, address string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM email_suppressions WHERE address = $1`, NormalizeEmailAddress(address))
	return tag.RowsAffected() > 0, wrapErr("RemoveEmailSuppression: delete from email_suppressions", err)
}

// emailStatusRank orders statuses so a late or repeated webhook never moves
// a message backwards (a "sent" arriving after "delivered").
var emailStatusRank = map[string]int{
	EmailQueued: 0, EmailSent: 1, EmailDeliveryDelayed: 2, EmailDelivered: 3,
	EmailFailed: 4, EmailBounced: 4, EmailComplained: 5,
}

// EmailStatusRank exposes the ordering for callers that map webhook
// events.
func EmailStatusRank(status string) (int, bool) {
	r, ok := emailStatusRank[status]
	return r, ok
}

// ApplyEmailEvent moves the message the provider knows as providerID to
// status, unless it is already at or past it. It returns the message's
// address and category, and found=false when no logged message has that
// provider id (mail sent before the log existed, or by another system on
// the same provider account).
func (s *Store) ApplyEmailEvent(ctx context.Context, providerID, status, detail string, at time.Time) (found bool, err error) {
	rank, ok := emailStatusRank[status]
	if !ok {
		return false, fmt.Errorf("store: unknown email status %q", status)
	}
	ranks := make([]string, 0, len(emailStatusRank))
	for st, r := range emailStatusRank {
		if r < rank {
			ranks = append(ranks, st)
		}
	}
	if at.IsZero() {
		at = time.Now()
	}
	var id string
	err = s.Pool.QueryRow(ctx, `SELECT id FROM email_messages WHERE provider_message_id = $1`, providerID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, wrapErr("ApplyEmailEvent: select from email_messages", err)
	}
	if len(detail) > 500 {
		detail = detail[:500]
	}
	_, err = s.Pool.Exec(ctx, `
		UPDATE email_messages SET
			status = $2,
			detail = CASE WHEN $3 <> '' THEN $3 ELSE detail END,
			delivered_at = CASE WHEN $2 = 'delivered' THEN $4 ELSE delivered_at END,
			updated_at = now()
		WHERE id = $1 AND status = ANY($5)`, id, status, detail, at, ranks)
	return true, wrapErr("ApplyEmailEvent: update email_messages", err)
}

// PruneEmailLog clears message bodies older than bodyAge (they hold reset
// links and personal details) and deletes log rows older than rowAge.
func (s *Store) PruneEmailLog(ctx context.Context, bodyAge, rowAge time.Duration) (cleared, deleted int64, err error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE email_messages SET html = '', text_body = '', bodies_cleared_at = now()
		WHERE bodies_cleared_at IS NULL AND created_at < now() - make_interval(secs => $1)`, bodyAge.Seconds())
	if err != nil {
		return 0, 0, wrapErr("PruneEmailLog: update email_messages", err)
	}
	cleared = tag.RowsAffected()
	tag, err = s.Pool.Exec(ctx, `DELETE FROM email_messages WHERE created_at < now() - make_interval(secs => $1)`, rowAge.Seconds())
	if err != nil {
		return cleared, 0, wrapErr("PruneEmailLog: delete from email_messages", err)
	}
	return cleared, tag.RowsAffected(), nil
}

// EmailFilter narrows the email log for the admin viewer.
type EmailFilter struct {
	Status    string
	Key       string
	Category  string
	Recipient string    // a whole address matches exactly; anything else is a substring
	Since     time.Time // created at or after
	Until     time.Time // created before
	Before    string    // id of the last row of the previous page
	Limit     int
}

func (f EmailFilter) where() (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if f.Status != "" {
		add("status = $%d", f.Status)
	}
	if f.Key != "" {
		add("email_key = $%d", f.Key)
	}
	if f.Category != "" {
		add("category = $%d", f.Category)
	}
	if r := NormalizeEmailAddress(f.Recipient); r != "" {
		if strings.Contains(r, "@") && !strings.HasPrefix(r, "@") && !strings.HasSuffix(r, "@") {
			add("lower(to_address) = $%d", r)
		} else {
			add(`lower(to_address) LIKE '%%' || $%d || '%%' ESCAPE '\'`, likeEscape(r))
		}
	}
	if !f.Since.IsZero() {
		add("created_at >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("created_at < $%d", f.Until)
	}
	if f.Before != "" {
		add("(created_at, id) < (SELECT created_at, id FROM email_messages WHERE id = $%d)", f.Before)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ListEmails returns logged emails newest first, without their bodies.
func (s *Store) ListEmails(ctx context.Context, f EmailFilter) ([]EmailMessage, error) {
	if f.Limit <= 0 || f.Limit > 10000 {
		f.Limit = 100
	}
	where, args := f.where()
	rows, err := s.Pool.Query(ctx, `SELECT `+emailSummaryCols+` FROM email_messages`+where+
		fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT %d`, f.Limit), args...)
	if err != nil {
		return nil, wrapErr("ListEmails: query", err)
	}
	defer rows.Close()
	out := []EmailMessage{}
	for rows.Next() {
		m, err := scanEmail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// EmailStatusCounts counts logged emails by status since a time.
func (s *Store) EmailStatusCounts(ctx context.Context, since time.Time) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT status, count(*) FROM email_messages WHERE created_at >= $1 GROUP BY status`, since)
	if err != nil {
		return nil, wrapErr("EmailStatusCounts: select from email_messages", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, wrapErr("EmailStatusCounts: read row", err)
		}
		out[st] = n
	}
	return out, rows.Err()
}

// SuppressedAddress is one row of the suppression list.
type SuppressedAddress struct {
	Address        string    `json:"address"`
	Reason         string    `json:"reason"`
	Source         string    `json:"source"`
	Detail         string    `json:"detail,omitempty"`
	CreatedBy      string    `json:"createdBy,omitempty"`
	CreatedByEmail string    `json:"createdByEmail,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

// ListEmailSuppressions returns suppressed addresses newest first; query
// matches part of the address.
func (s *Store) ListEmailSuppressions(ctx context.Context, query string, limit int) ([]SuppressedAddress, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT es.address, es.reason, es.source, es.detail, COALESCE(es.created_by, ''), COALESCE(u.email, ''), es.created_at
		FROM email_suppressions es
		LEFT JOIN users u ON u.id = es.created_by
		WHERE $1 = '' OR es.address LIKE '%' || $1 || '%' ESCAPE '\'
		ORDER BY es.created_at DESC, es.address
		LIMIT `+fmt.Sprint(limit), likeEscape(NormalizeEmailAddress(query)))
	if err != nil {
		return nil, wrapErr("ListEmailSuppressions: query", err)
	}
	defer rows.Close()
	out := []SuppressedAddress{}
	for rows.Next() {
		var a SuppressedAddress
		if err := rows.Scan(&a.Address, &a.Reason, &a.Source, &a.Detail, &a.CreatedBy, &a.CreatedByEmail, &a.CreatedAt); err != nil {
			return nil, wrapErr("ListEmailSuppressions: read row", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SuppressedAddressByAddress returns one suppression, or ErrNotFound.
func (s *Store) SuppressedAddressByAddress(ctx context.Context, address string) (SuppressedAddress, error) {
	var a SuppressedAddress
	err := s.Pool.QueryRow(ctx, `
		SELECT es.address, es.reason, es.source, es.detail, COALESCE(es.created_by, ''), COALESCE(u.email, ''), es.created_at
		FROM email_suppressions es LEFT JOIN users u ON u.id = es.created_by
		WHERE es.address = $1`, NormalizeEmailAddress(address)).
		Scan(&a.Address, &a.Reason, &a.Source, &a.Detail, &a.CreatedBy, &a.CreatedByEmail, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, wrapErr("SuppressedAddressByAddress: select from email_suppressions", err)
}
