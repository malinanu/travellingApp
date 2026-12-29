package postgres

// Website leads (public_leads, migrations 077 and 176): contact form
// messages and newsletter sign-ups from the marketing website, as the
// admin Website leads page reads and updates them.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Contact message follow-up statuses.
const (
	LeadNew     = "new"
	LeadReplied = "replied"
	LeadClosed  = "closed"
)

// Newsletter subscriber states (derived, not stored).
const (
	SubscriberConfirmed    = "confirmed"
	SubscriberUnconfirmed  = "unconfirmed"
	SubscriberUnsubscribed = "unsubscribed"
)

// ValidLeadStatus reports whether s is a contact message status.
func ValidLeadStatus(s string) bool {
	return s == LeadNew || s == LeadReplied || s == LeadClosed
}

// ValidSubscriberState reports whether s is a newsletter subscriber state.
func ValidSubscriberState(s string) bool {
	return s == SubscriberConfirmed || s == SubscriberUnconfirmed || s == SubscriberUnsubscribed
}

// ContactLead is one contact form message.
type ContactLead struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	Who             string     `json:"who"`
	Message         string     `json:"message"`
	Source          string     `json:"source"`
	Status          string     `json:"status"`
	StatusChangedAt *time.Time `json:"statusChangedAt,omitempty"`
	StatusChangedBy string     `json:"statusChangedBy,omitempty"`
	// StatusChangedByEmail is the admin's email, for display.
	StatusChangedByEmail string    `json:"statusChangedByEmail,omitempty"`
	Note                 string    `json:"note,omitempty"`
	CreatedAt            time.Time `json:"createdAt"`
}

// NewsletterLead is one newsletter subscriber.
type NewsletterLead struct {
	ID                string     `json:"id"`
	Email             string     `json:"email"`
	Source            string     `json:"source"`
	State             string     `json:"state"`
	ConfirmedAt       *time.Time `json:"confirmedAt,omitempty"`
	UnsubscribedAt    *time.Time `json:"unsubscribedAt,omitempty"`
	UnsubscribeSource string     `json:"unsubscribeSource,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
}

// LeadFilter narrows a leads list. Status is a contact status or a
// subscriber state, depending on the list. Query matches email, name or
// message text (case-insensitive).
type LeadFilter struct {
	Status string
	Query  string
	Limit  int
	Offset int
}

// likePattern escapes q for ILIKE and wraps it in %.
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func leadLimit(n int) int {
	if n <= 0 {
		return 50
	}
	return n
}

// ListContactLeads returns contact messages, newest first, and how many
// match the filter in all.
func (s *Store) ListContactLeads(ctx context.Context, f LeadFilter) ([]ContactLead, int, error) {
	where := []string{"l.kind = 'contact'"}
	args := []any{}
	if f.Status != "" {
		args = append(args, f.Status)
		where = append(where, fmt.Sprintf("l.status = $%d", len(args)))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, likePattern(q))
		n := len(args)
		where = append(where, fmt.Sprintf("(l.email ILIKE $%d OR l.name ILIKE $%d OR l.message ILIKE $%d)", n, n, n))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM public_leads l WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, wrapErr("ListContactLeads: query row", err)
	}
	args = append(args, leadLimit(f.Limit), f.Offset)
	rows, err := s.Pool.Query(ctx, `
		SELECT l.id, l.name, l.email, l.who, l.message, l.source, l.status, l.status_changed_at,
		       l.status_changed_by, COALESCE(u.email, ''), l.admin_note, l.created_at
		FROM public_leads l
		LEFT JOIN users u ON u.id = NULLIF(l.status_changed_by, '')
		WHERE `+cond+fmt.Sprintf(`
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, wrapErr("ListContactLeads: query", err)
	}
	defer rows.Close()
	out := []ContactLead{}
	for rows.Next() {
		var c ContactLead
		if err := rows.Scan(&c.ID, &c.Name, &c.Email, &c.Who, &c.Message, &c.Source, &c.Status, &c.StatusChangedAt,
			&c.StatusChangedBy, &c.StatusChangedByEmail, &c.Note, &c.CreatedAt); err != nil {
			return nil, 0, wrapErr("ListContactLeads: read row", err)
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// ContactLeadCounts returns contact messages by status (every status is
// present, zero or not).
func (s *Store) ContactLeadCounts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{LeadNew: 0, LeadReplied: 0, LeadClosed: 0}
	rows, err := s.Pool.Query(ctx, `SELECT status, count(*) FROM public_leads WHERE kind = 'contact' GROUP BY status`)
	if err != nil {
		return nil, wrapErr("ContactLeadCounts: select from public_leads", err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, wrapErr("ContactLeadCounts: read row", err)
		}
		out[st] = n
	}
	return out, rows.Err()
}

// ContactLeadStatus returns a contact message's status and note, or
// ErrNotFound.
func (s *Store) ContactLeadStatus(ctx context.Context, id string) (status, note string, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT status, admin_note FROM public_leads WHERE id = $1 AND kind = 'contact'`, id).Scan(&status, &note)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return status, note, wrapErr("ContactLeadStatus: select from public_leads", err)
}

// SetContactLeadStatus sets a contact message's status and note, and
// records who changed it. ErrNotFound when there is no such message.
func (s *Store) SetContactLeadStatus(ctx context.Context, id, status, note, by string) error {
	if !ValidLeadStatus(status) {
		return fmt.Errorf("store: unknown lead status %q", status)
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE public_leads SET status = $2, admin_note = $3, status_changed_at = now(), status_changed_by = $4
		WHERE id = $1 AND kind = 'contact'`, id, status, note, by)
	if err != nil {
		return wrapErr("SetContactLeadStatus: update public_leads", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// subscriberStateSQL is the state of a newsletter row, as SQL.
const subscriberStateSQL = `CASE WHEN unsubscribed_at IS NOT NULL THEN 'unsubscribed'
	WHEN confirmed_at IS NOT NULL THEN 'confirmed' ELSE 'unconfirmed' END`

// ListNewsletterLeads returns newsletter subscribers, newest first, and
// how many match the filter in all. f.Status is a subscriber state.
func (s *Store) ListNewsletterLeads(ctx context.Context, f LeadFilter) ([]NewsletterLead, int, error) {
	where := []string{"kind = 'newsletter'"}
	args := []any{}
	switch f.Status {
	case SubscriberUnsubscribed:
		where = append(where, "unsubscribed_at IS NOT NULL")
	case SubscriberConfirmed:
		where = append(where, "unsubscribed_at IS NULL AND confirmed_at IS NOT NULL")
	case SubscriberUnconfirmed:
		where = append(where, "unsubscribed_at IS NULL AND confirmed_at IS NULL")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, likePattern(q))
		where = append(where, fmt.Sprintf("email ILIKE $%d", len(args)))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM public_leads WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, wrapErr("ListNewsletterLeads: query row", err)
	}
	args = append(args, leadLimit(f.Limit), f.Offset)
	rows, err := s.Pool.Query(ctx, `
		SELECT id, email, source, `+subscriberStateSQL+`, confirmed_at, unsubscribed_at, unsubscribe_source, created_at
		FROM public_leads WHERE `+cond+fmt.Sprintf(`
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, wrapErr("ListNewsletterLeads: query", err)
	}
	defer rows.Close()
	out := []NewsletterLead{}
	for rows.Next() {
		var n NewsletterLead
		if err := rows.Scan(&n.ID, &n.Email, &n.Source, &n.State, &n.ConfirmedAt, &n.UnsubscribedAt, &n.UnsubscribeSource, &n.CreatedAt); err != nil {
			return nil, 0, wrapErr("ListNewsletterLeads: read row", err)
		}
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// NewsletterLeadCounts returns subscribers by state (every state present).
func (s *Store) NewsletterLeadCounts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{SubscriberConfirmed: 0, SubscriberUnconfirmed: 0, SubscriberUnsubscribed: 0}
	rows, err := s.Pool.Query(ctx, `SELECT `+subscriberStateSQL+`, count(*) FROM public_leads WHERE kind = 'newsletter' GROUP BY 1`)
	if err != nil {
		return nil, wrapErr("NewsletterLeadCounts: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, wrapErr("NewsletterLeadCounts: read row", err)
		}
		out[st] = n
	}
	return out, rows.Err()
}

// AddNewsletterLead records a newsletter sign-up. An address that is
// already on the list gets no second row; if it had unsubscribed, signing
// up again subscribes it again (still needing confirmation if it never
// confirmed). The caller can't tell which happened, by design.
func (s *Store) AddNewsletterLead(ctx context.Context, id, email, source string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE public_leads SET unsubscribed_at = NULL, unsubscribe_source = ''
		WHERE kind = 'newsletter' AND lower(email) = lower($1)`, email)
	if err != nil {
		return wrapErr("AddNewsletterLead: update public_leads", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO public_leads (id, kind, email, source) VALUES ($1, 'newsletter', $2, $3)`, id, email, source)
	return wrapErr("AddNewsletterLead: insert into public_leads", err)
}

// UnsubscribeNewsletterLead marks the subscriber with this id (and any
// other row with the same address) unsubscribed. It returns the address,
// or ErrNotFound. Already unsubscribed rows keep their first time.
func (s *Store) UnsubscribeNewsletterLead(ctx context.Context, id, source string) (string, error) {
	var email string
	err := s.Pool.QueryRow(ctx, `SELECT email FROM public_leads WHERE id = $1 AND kind = 'newsletter'`, id).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", wrapErr("UnsubscribeNewsletterLead: select from public_leads", err)
	}
	if len(source) > 50 {
		source = source[:50]
	}
	_, err = s.Pool.Exec(ctx, `
		UPDATE public_leads SET unsubscribed_at = now(), unsubscribe_source = $2
		WHERE kind = 'newsletter' AND lower(email) = lower($1) AND unsubscribed_at IS NULL`, email, source)
	return email, wrapErr("UnsubscribeNewsletterLead: update public_leads", err)
}
