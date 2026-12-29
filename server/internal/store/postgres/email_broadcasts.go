package postgres

// Email broadcasts (email plan E14): admin-written announcements and
// newsletters. See internal/http/email_broadcasts.go for the flow.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/domain"
)

// ErrBroadcastState: the broadcast isn't in a status that allows this
// (editing one that already went out, scheduling a cancelled one).
var ErrBroadcastState = errors.New("email broadcast can't do that in its current state")

// Why a snapshotted recipient was not sent the email after all.
const (
	BroadcastSkipInactive     = "account not active"
	BroadcastSkipUnsubscribed = "unsubscribed from the newsletter"
	BroadcastSkipNoAddress    = "no email address"
)

const broadcastCols = `b.id, b.subject, b.preheader, b.title, b.body, b.button_label, b.button_url, b.note,
	b.audience, b.status, b.scheduled_at, b.started_at, b.finished_at, b.recipients, b.error,
	COALESCE(b.created_by, ''), COALESCE(NULLIF(u.name, ''), u.email, ''), b.created_at, b.updated_at`

func scanBroadcast(row pgx.Row) (domain.EmailBroadcast, error) {
	var b domain.EmailBroadcast
	var aud []byte
	err := row.Scan(&b.ID, &b.Subject, &b.Preheader, &b.Title, &b.Body, &b.ButtonLabel, &b.ButtonURL, &b.Note,
		&aud, &b.Status, &b.ScheduledAt, &b.StartedAt, &b.FinishedAt, &b.Recipients, &b.Error,
		&b.CreatedBy, &b.CreatedByName, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, wrapErr("scanBroadcast: read row", err)
	}
	_ = json.Unmarshal(aud, &b.Audience)
	return b, nil
}

// CreateEmailBroadcast stores a new draft.
func (s *Store) CreateEmailBroadcast(ctx context.Context, b domain.EmailBroadcast) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO email_broadcasts (id, subject, preheader, title, body, button_label, button_url, note, audience, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'draft', NULLIF($10, ''))`,
		b.ID, b.Subject, b.Preheader, b.Title, b.Body, b.ButtonLabel, b.ButtonURL, b.Note, jsonb(b.Audience), b.CreatedBy)
	return wrapErr("CreateEmailBroadcast: insert into email_broadcasts", err)
}

// UpdateEmailBroadcastDraft rewrites a draft's copy and audience. Only
// drafts change; anything else returns ErrBroadcastState.
func (s *Store) UpdateEmailBroadcastDraft(ctx context.Context, b domain.EmailBroadcast) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE email_broadcasts SET subject=$2, preheader=$3, title=$4, body=$5, button_label=$6, button_url=$7,
		       note=$8, audience=$9, updated_at=now()
		WHERE id=$1 AND status='draft'`,
		b.ID, b.Subject, b.Preheader, b.Title, b.Body, b.ButtonLabel, b.ButtonURL, b.Note, jsonb(b.Audience))
	if err != nil {
		return wrapErr("UpdateEmailBroadcastDraft: update email_broadcasts", err)
	}
	if tag.RowsAffected() == 0 {
		return s.broadcastMissingOr(ctx, b.ID)
	}
	return nil
}

func (s *Store) broadcastMissingOr(ctx context.Context, id string) error {
	var exists bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM email_broadcasts WHERE id=$1)`, id).Scan(&exists); err != nil {
		return wrapErr("broadcastMissingOr: select", err)
	}
	if !exists {
		return ErrNotFound
	}
	return ErrBroadcastState
}

// EmailBroadcast loads one broadcast with its stats.
func (s *Store) EmailBroadcast(ctx context.Context, id string) (domain.EmailBroadcast, error) {
	b, err := scanBroadcast(s.Pool.QueryRow(ctx, `
		SELECT `+broadcastCols+` FROM email_broadcasts b
		LEFT JOIN users u ON u.id = b.created_by WHERE b.id=$1`, id))
	if err != nil {
		return b, err
	}
	list := []domain.EmailBroadcast{b}
	if err := s.fillBroadcastStats(ctx, list); err != nil {
		return b, err
	}
	return list[0], nil
}

// EmailBroadcasts lists broadcasts newest first, with stats.
func (s *Store) EmailBroadcasts(ctx context.Context, limit int) ([]domain.EmailBroadcast, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT `+broadcastCols+` FROM email_broadcasts b
		LEFT JOIN users u ON u.id = b.created_by
		ORDER BY b.created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("EmailBroadcasts: query", err)
	}
	out := []domain.EmailBroadcast{}
	for rows.Next() {
		b, err := scanBroadcast(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("EmailBroadcasts: read rows", err)
	}
	return out, s.fillBroadcastStats(ctx, out)
}

// fillBroadcastStats counts each broadcast's emails by what happened to
// them, from the recipients and the email log.
func (s *Store) fillBroadcastStats(ctx context.Context, list []domain.EmailBroadcast) error {
	if len(list) == 0 {
		return nil
	}
	idx := make(map[string]int, len(list))
	ids := make([]string, 0, len(list))
	for i, b := range list {
		idx[b.ID] = i
		ids = append(ids, b.ID)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT r.broadcast_id,
		       count(*) FILTER (WHERE r.email_id IS NULL AND r.skipped_reason IS NULL),
		       count(*) FILTER (WHERE m.status = 'queued'),
		       count(*) FILTER (WHERE m.status IN ('sent', 'delivery_delayed', 'delivered', 'bounced', 'complained')),
		       count(*) FILTER (WHERE m.status IN ('delivered', 'complained')),
		       count(*) FILTER (WHERE m.status = 'bounced'),
		       count(*) FILTER (WHERE m.status = 'complained'),
		       count(*) FILTER (WHERE m.status = 'failed'),
		       count(*) FILTER (WHERE r.skipped_reason IS NOT NULL OR m.status IN ('suppressed', 'skipped')),
		       count(*) FILTER (WHERE r.unsubscribed_at IS NOT NULL)
		FROM email_broadcast_recipients r
		LEFT JOIN email_messages m ON m.id = r.email_id
		WHERE r.broadcast_id = ANY($1)
		GROUP BY r.broadcast_id`, ids)
	if err != nil {
		return wrapErr("fillBroadcastStats: select from email_broadcast_recipients", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var unqueued, queued int
		var st domain.BroadcastStats
		if err := rows.Scan(&id, &unqueued, &queued, &st.Sent, &st.Delivered, &st.Bounced, &st.Complained,
			&st.Failed, &st.NotSent, &st.Unsubscribed); err != nil {
			return wrapErr("fillBroadcastStats: read row", err)
		}
		i, ok := idx[id]
		if !ok {
			continue
		}
		// Recipients a stopped broadcast never reached are not coming.
		st.Waiting = queued
		if list[i].Status == domain.BroadcastStopped {
			st.NotSent += unqueued
		} else {
			st.Waiting += unqueued
		}
		list[i].Stats = st
	}
	return wrapErr("fillBroadcastStats: read rows", rows.Err())
}

// ScheduleEmailBroadcast moves a draft to scheduled for sendAt.
func (s *Store) ScheduleEmailBroadcast(ctx context.Context, id string, sendAt time.Time) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE email_broadcasts SET status='scheduled', scheduled_at=$2, updated_at=now()
		WHERE id=$1 AND status='draft'`, id, sendAt)
	if err != nil {
		return wrapErr("ScheduleEmailBroadcast: update email_broadcasts", err)
	}
	if tag.RowsAffected() == 0 {
		return s.broadcastMissingOr(ctx, id)
	}
	return nil
}

// CancelEmailBroadcast takes a scheduled broadcast back to draft, cancels
// a draft, or stops one that is sending (the recipients not yet queued
// don't get it). It returns the new status.
func (s *Store) CancelEmailBroadcast(ctx context.Context, id string) (string, error) {
	var status string
	err := s.Pool.QueryRow(ctx, `
		UPDATE email_broadcasts
		SET status = CASE status WHEN 'scheduled' THEN 'draft' WHEN 'sending' THEN 'stopped' ELSE 'cancelled' END,
		    scheduled_at = CASE status WHEN 'sending' THEN scheduled_at ELSE NULL END,
		    finished_at = CASE status WHEN 'sending' THEN now() ELSE finished_at END,
		    updated_at = now()
		WHERE id=$1 AND status IN ('draft', 'scheduled', 'sending')
		RETURNING status`, id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", s.broadcastMissingOr(ctx, id)
	}
	return status, wrapErr("CancelEmailBroadcast: update email_broadcasts", err)
}

// StartEmailBroadcast claims a broadcast for sending and snapshots its
// audience into email_broadcast_recipients, in one transaction. from is
// the status it must be in: draft for "send now", scheduled (and due by
// now) for the scheduler. Only one caller wins; the others get
// ErrBroadcastState. It returns the recipient count.
func (s *Store) StartEmailBroadcast(ctx context.Context, id, from string, now time.Time, verifiedOnly bool) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("StartEmailBroadcast: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var raw []byte
	err = tx.QueryRow(ctx, `
		UPDATE email_broadcasts SET status='sending', started_at=now(), scheduled_at=COALESCE(scheduled_at, now()),
		       error='', updated_at=now()
		WHERE id=$1 AND status=$2 AND ($2 <> 'scheduled' OR scheduled_at <= $3)
		RETURNING audience`, id, from, now).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, s.broadcastMissingOr(ctx, id)
	}
	if err != nil {
		return 0, wrapErr("StartEmailBroadcast: update email_broadcasts", err)
	}
	var seg domain.AudienceSegment
	if err := json.Unmarshal(raw, &seg); err != nil {
		return 0, fmt.Errorf("broadcast %s audience: %w", id, err)
	}
	q, args, err := broadcastAudienceSQL(seg, verifiedOnly, []any{id})
	if err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO email_broadcast_recipients (broadcast_id, recipient_key, user_id, lead_id)
		SELECT $1, a.recipient_key, a.user_id, a.lead_id FROM (`+q+`) a
		ON CONFLICT DO NOTHING`, args...)
	if err != nil {
		return 0, fmt.Errorf("broadcast %s snapshot: %w", id, err)
	}
	n := int(tag.RowsAffected())
	if _, err := tx.Exec(ctx, `UPDATE email_broadcasts SET recipients=$2 WHERE id=$1`, id, n); err != nil {
		return 0, wrapErr("StartEmailBroadcast: update email_broadcasts", err)
	}
	return n, tx.Commit(ctx)
}

// DueEmailBroadcasts lists scheduled broadcasts whose time has come.
func (s *Store) DueEmailBroadcasts(ctx context.Context, now time.Time) ([]string, error) {
	return s.broadcastIDs(ctx, `SELECT id FROM email_broadcasts WHERE status='scheduled' AND scheduled_at <= $1
		ORDER BY scheduled_at LIMIT 20`, now)
}

// SendingEmailBroadcasts lists broadcasts that still have emails to queue.
func (s *Store) SendingEmailBroadcasts(ctx context.Context) ([]string, error) {
	return s.broadcastIDs(ctx, `SELECT id FROM email_broadcasts WHERE status='sending' ORDER BY started_at LIMIT 20`)
}

func (s *Store) broadcastIDs(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("broadcastIDs: query", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("broadcastIDs: read row", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BroadcastEmailBuilder makes the email for one recipient.
type BroadcastEmailBuilder func(r domain.BroadcastRecipient) NewEmail

// QueueBroadcastBatch queues the next not-yet-queued recipients of a
// sending broadcast. Each gets an email log row and an email.message job
// scheduled spacing apart, on the broadcast's send clock (next_send_at),
// filling the time up to now+lookahead. So the pace is one email per
// spacing however often this runs, and the provider never sees a burst.
// At most maxBatch are queued per call. Broadcast jobs run at the lowest
// priority, so password resets and bookings queued meanwhile go first.
// Recipients who can no longer get it are marked skipped. It returns how
// many were queued and whether any are left.
func (s *Store) QueueBroadcastBatch(ctx context.Context, broadcastID string, now time.Time, spacing, lookahead time.Duration, maxBatch int, build BroadcastEmailBuilder) (queued int, more bool, err error) {
	if s.Jobs == nil {
		return 0, false, ErrNoJobQueue
	}
	if spacing <= 0 {
		spacing = time.Second
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, false, wrapErr("QueueBroadcastBatch: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	// Lock the broadcast so a Stop waits for this batch, and two workers
	// never queue the same broadcast at once.
	var status string
	var next *time.Time
	if err := tx.QueryRow(ctx, `SELECT status, next_send_at FROM email_broadcasts WHERE id=$1 FOR UPDATE`, broadcastID).
		Scan(&status, &next); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, ErrNotFound
		}
		return 0, false, wrapErr("QueueBroadcastBatch: select from email_broadcasts", err)
	}
	if status != domain.BroadcastSending {
		return 0, false, nil
	}
	clock := now
	if next != nil && next.After(now) {
		clock = *next
	}
	limit := int(now.Add(lookahead).Sub(clock) / spacing)
	if limit > maxBatch {
		limit = maxBatch
	}
	if limit <= 0 {
		return 0, true, nil
	}
	type pending struct {
		rec    domain.BroadcastRecipient
		active bool
		left   bool // newsletter subscriber who unsubscribed since
	}
	rows, err := tx.Query(ctx, `
		SELECT r.recipient_key, COALESCE(r.user_id, ''), COALESCE(r.lead_id, ''),
		       COALESCE(u.email, l.email, ''),
		       COALESCE(u.account_status = 'active', true),
		       COALESCE(l.unsubscribed_at IS NOT NULL, false)
		FROM email_broadcast_recipients r
		LEFT JOIN users u ON u.id = r.user_id
		LEFT JOIN public_leads l ON l.id = r.lead_id
		WHERE r.broadcast_id = $1 AND r.email_id IS NULL AND r.skipped_reason IS NULL
		ORDER BY r.recipient_key
		LIMIT $2`, broadcastID, limit+1)
	if err != nil {
		return 0, false, wrapErr("QueueBroadcastBatch: select from email_broadcast_recipients", err)
	}
	var batch []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.rec.Key, &p.rec.UserID, &p.rec.LeadID, &p.rec.Address, &p.active, &p.left); err != nil {
			rows.Close()
			return 0, false, wrapErr("QueueBroadcastBatch: read row", err)
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, wrapErr("QueueBroadcastBatch: read rows", err)
	}
	if len(batch) > limit {
		batch, more = batch[:limit], true
	}
	for _, p := range batch {
		reason := ""
		switch {
		case strings.TrimSpace(p.rec.Address) == "":
			reason = BroadcastSkipNoAddress
		case !p.active:
			reason = BroadcastSkipInactive
		case p.left:
			reason = BroadcastSkipUnsubscribed
		}
		if reason != "" {
			if _, err := tx.Exec(ctx, `UPDATE email_broadcast_recipients SET skipped_reason=$3
				WHERE broadcast_id=$1 AND recipient_key=$2`, broadcastID, p.rec.Key, reason); err != nil {
				return 0, false, wrapErr("QueueBroadcastBatch: update email_broadcast_recipients", err)
			}
			continue
		}
		id, inserted, err := insertEmailTx(ctx, tx, build(p.rec))
		if err != nil {
			return 0, false, err
		}
		if inserted {
			if _, err := s.Jobs.InsertTx(ctx, tx, bgjobs.EmailMessage{MessageID: id},
				&river.InsertOpts{ScheduledAt: clock, Priority: 4}); err != nil {
				return 0, false, fmt.Errorf("queue broadcast email job: %w", err)
			}
			clock = clock.Add(spacing)
		}
		if _, err := tx.Exec(ctx, `UPDATE email_broadcast_recipients SET email_id=$3, queued_at=now()
			WHERE broadcast_id=$1 AND recipient_key=$2`, broadcastID, p.rec.Key, id); err != nil {
			return 0, false, wrapErr("QueueBroadcastBatch: update email_broadcast_recipients", err)
		}
		queued++
	}
	if _, err := tx.Exec(ctx, `UPDATE email_broadcasts SET next_send_at=$2, updated_at=now() WHERE id=$1`, broadcastID, clock); err != nil {
		return 0, false, wrapErr("QueueBroadcastBatch: update email_broadcasts", err)
	}
	return queued, more, tx.Commit(ctx)
}

// insertEmailTx writes one email log row; an existing row with the same
// idempotency key is returned instead (inserted false).
func insertEmailTx(ctx context.Context, tx pgx.Tx, e NewEmail) (id string, inserted bool, err error) {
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
	err = tx.QueryRow(ctx, `
		INSERT INTO email_messages (id, email_key, category, to_address, to_user_id, subject, html, text_body, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (idempotency_key) DO NOTHING
		RETURNING id`,
		id, e.Key, e.Category, strings.TrimSpace(e.To), toUser, e.Subject, e.HTML, e.Text, e.IdempotencyKey).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id FROM email_messages WHERE idempotency_key = $1`, e.IdempotencyKey).Scan(&id)
		return id, false, wrapErr("insertEmailTx: select from email_messages", err)
	}
	return id, err == nil, wrapErr("insertEmailTx: insert into email_messages", err)
}

// FinishEmailBroadcastIfDone marks a sending broadcast sent once every
// recipient is queued or skipped.
func (s *Store) FinishEmailBroadcastIfDone(ctx context.Context, id string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE email_broadcasts SET status='sent', finished_at=now(), updated_at=now()
		WHERE id=$1 AND status='sending' AND NOT EXISTS (
			SELECT 1 FROM email_broadcast_recipients
			WHERE broadcast_id=$1 AND email_id IS NULL AND skipped_reason IS NULL)`, id)
	if err != nil {
		return false, wrapErr("FinishEmailBroadcastIfDone: update email_broadcasts", err)
	}
	return tag.RowsAffected() > 0, nil
}

// BroadcastRecipientLink is what an unsubscribe link from a broadcast
// points at.
type BroadcastRecipientLink struct {
	UserID       string
	LeadID       string
	Kind         string // the broadcast's audience kind
	Unsubscribed bool   // this recipient used this broadcast's link
}

// BroadcastRecipient loads one recipient of a broadcast.
func (s *Store) BroadcastRecipient(ctx context.Context, broadcastID, key string) (BroadcastRecipientLink, error) {
	var l BroadcastRecipientLink
	err := s.Pool.QueryRow(ctx, `
		SELECT COALESCE(r.user_id, ''), COALESCE(r.lead_id, ''), COALESCE(b.audience->>'kind', ''), r.unsubscribed_at IS NOT NULL
		FROM email_broadcast_recipients r JOIN email_broadcasts b ON b.id = r.broadcast_id
		WHERE r.broadcast_id=$1 AND r.recipient_key=$2`, broadcastID, key).Scan(&l.UserID, &l.LeadID, &l.Kind, &l.Unsubscribed)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, wrapErr("BroadcastRecipient: select from email_broadcast_recipients", err)
}

// SetBroadcastRecipientUnsubscribed records (or, for Undo, clears) that a
// recipient unsubscribed through this broadcast's link.
func (s *Store) SetBroadcastRecipientUnsubscribed(ctx context.Context, broadcastID, key string, unsubscribed bool) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE email_broadcast_recipients
		SET unsubscribed_at = CASE WHEN $3 THEN COALESCE(unsubscribed_at, now()) ELSE NULL END
		WHERE broadcast_id=$1 AND recipient_key=$2`, broadcastID, key, unsubscribed)
	return wrapErr("SetBroadcastRecipientUnsubscribed: update email_broadcast_recipients", err)
}

// SetNewsletterUnsubscribed unsubscribes (or resubscribes) the newsletter
// subscriber leadID: every newsletter sign-up with the same address, so a
// second sign-up row can't keep them on the list.
func (s *Store) SetNewsletterUnsubscribed(ctx context.Context, leadID string, unsubscribed bool, source string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE public_leads l
		SET unsubscribed_at = CASE WHEN $2 THEN COALESCE(l.unsubscribed_at, now()) ELSE NULL END,
		    unsubscribe_source = CASE WHEN $2 THEN $3 ELSE '' END
		FROM public_leads me
		WHERE me.id = $1 AND l.kind = 'newsletter' AND lower(l.email) = lower(me.email)`, leadID, unsubscribed, source)
	return wrapErr("SetNewsletterUnsubscribed: update public_leads", err)
}

// BroadcastAudienceSize counts who a segment reaches now.
func (s *Store) BroadcastAudienceSize(ctx context.Context, seg domain.AudienceSegment, verifiedOnly bool) (int, error) {
	q, args, err := broadcastAudienceSQL(seg, verifiedOnly, nil)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.Pool.QueryRow(ctx, `SELECT count(*) FROM (`+q+`) a`, args...).Scan(&n)
	return n, wrapErr("BroadcastAudienceSize: query row", err)
}

// BroadcastOption is one choice for an audience filter, with how many
// opted-in people it covers.
type BroadcastOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// BroadcastAudienceOptions are the filter choices the composer offers,
// read from the data so they match what is stored: trip destinations,
// traveller home countries and interests, vendor plans and categories.
func (s *Store) BroadcastAudienceOptions(ctx context.Context) (map[string][]BroadcastOption, error) {
	queries := map[string]string{
		"areas": `SELECT id, name, 0 FROM destinations WHERE active ORDER BY sort, name`,
		"countries": `SELECT country, country, count(*) FROM users
			WHERE role='traveller' AND account_status='active' AND country <> ''
			GROUP BY country ORDER BY count(*) DESC, country LIMIT 100`,
		"interests": `SELECT i, i, count(*) FROM users u, jsonb_array_elements_text(u.interests) i
			WHERE u.role='traveller' AND u.account_status='active' AND jsonb_typeof(u.interests)='array' AND i <> ''
			GROUP BY i ORDER BY count(*) DESC, i LIMIT 100`,
		"plans": `SELECT tier, tier, count(*) FROM vendors WHERE tier <> '' GROUP BY tier ORDER BY tier`,
		"categories": `SELECT v.category, COALESCE(NULLIF(c.label, ''), v.category), count(*)
			FROM vendors v LEFT JOIN vendor_categories c ON c.id = v.category
			WHERE v.category <> '' GROUP BY v.category, c.label ORDER BY count(*) DESC, v.category LIMIT 100`,
		"statuses": `SELECT status, status, count(*) FROM vendors GROUP BY status ORDER BY status`,
	}
	out := make(map[string][]BroadcastOption, len(queries))
	for name, q := range queries {
		rows, err := s.Pool.Query(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("broadcast options %s: %w", name, err)
		}
		list := []BroadcastOption{}
		for rows.Next() {
			var o BroadcastOption
			if err := rows.Scan(&o.Value, &o.Label, &o.Count); err != nil {
				rows.Close()
				return nil, wrapErr("BroadcastAudienceOptions: read row", err)
			}
			list = append(list, o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, wrapErr("BroadcastAudienceOptions: read rows", err)
		}
		out[name] = list
	}
	return out, nil
}

// broadcastAudienceSQL builds a SELECT of (recipient_key, user_id,
// lead_id) for everyone a segment reaches. Its placeholders continue after
// prefix, which is returned at the front of args. Only opted-in people are
// ever selected, and suppressed addresses are left out.
func broadcastAudienceSQL(seg domain.AudienceSegment, verifiedOnly bool, prefix []any) (string, []any, error) {
	args := append([]any{}, prefix...)
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	const notSuppressed = `NOT EXISTS (SELECT 1 FROM email_suppressions es WHERE es.address = lower(btrim(%s)))`
	var where []string
	switch seg.Kind {
	case domain.AudienceTravellers:
		where = []string{
			`u.role = 'traveller'`, `u.account_status = 'active'`, `btrim(u.email) <> ''`,
			`NOT EXISTS (SELECT 1 FROM email_unsubscribes eu WHERE eu.user_id = u.id AND eu.category = 'marketing')`,
			fmt.Sprintf(notSuppressed, "u.email"),
		}
		if verifiedOnly {
			where = append(where, `u.email_verified_at IS NOT NULL`)
		}
		if len(seg.Countries) > 0 {
			where = append(where, `u.country = ANY(`+arg(seg.Countries)+`::text[])`)
		}
		if len(seg.Interests) > 0 {
			where = append(where, `jsonb_typeof(u.interests) = 'array' AND u.interests ?| `+arg(seg.Interests)+`::text[]`)
		}
		if len(seg.Areas) > 0 {
			where = append(where, `EXISTS (SELECT 1 FROM user_trips ut JOIN trip_stops ts ON ts.trip_id = ut.id
				WHERE ut.owner_id = u.id AND ts.destination_id = ANY(`+arg(seg.Areas)+`::text[])
				  AND COALESCE(ts.end_date, ut.end_date, current_date) >= current_date)`)
		}
		if seg.LastActiveDays > 0 {
			where = append(where, `EXISTS (SELECT 1 FROM user_sessions us WHERE us.user_id = u.id
				AND us.last_used_at > now() - make_interval(days => `+arg(seg.LastActiveDays)+`::int))`)
		}
		return `SELECT 'u:' || u.id AS recipient_key, u.id AS user_id, NULL::text AS lead_id FROM users u
			WHERE ` + strings.Join(where, " AND "), args, nil
	case domain.AudienceVendors:
		statuses := seg.Statuses
		if len(statuses) == 0 {
			statuses = []string{string(domain.VendorApproved)}
		}
		where = []string{
			`u.role = 'vendor'`, `u.vendor_role = 'owner'`, `u.account_status = 'active'`, `btrim(u.email) <> ''`,
			`u.notify_growth_tips`, fmt.Sprintf(notSuppressed, "u.email"),
			`v.status = ANY(` + arg(statuses) + `::text[])`,
		}
		if len(seg.Plans) > 0 {
			where = append(where, `v.tier = ANY(`+arg(seg.Plans)+`::text[])`)
		}
		if len(seg.Categories) > 0 {
			where = append(where, `v.category = ANY(`+arg(seg.Categories)+`::text[])`)
		}
		return `SELECT 'u:' || u.id AS recipient_key, u.id AS user_id, NULL::text AS lead_id
			FROM users u JOIN vendors v ON v.id = u.vendor_id
			WHERE ` + strings.Join(where, " AND "), args, nil
	case domain.AudienceNewsletter:
		return `SELECT DISTINCT ON (lower(btrim(l.email))) 'l:' || l.id AS recipient_key, NULL::text AS user_id, l.id AS lead_id
			FROM public_leads l
			WHERE l.kind = 'newsletter' AND l.confirmed_at IS NOT NULL AND l.unsubscribed_at IS NULL
			  AND btrim(l.email) <> '' AND ` + fmt.Sprintf(notSuppressed, "l.email") + `
			ORDER BY lower(btrim(l.email)), l.created_at`, args, nil
	}
	return "", nil, fmt.Errorf("unknown broadcast audience %q", seg.Kind)
}
