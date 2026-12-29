package postgres

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/spotto/server/internal/domain"
)

// Shared Support inbox (migration 180): traveller and vendor tickets as
// threads, with assignees, an SLA clock, internal notes and canned replies.

const supportTicketSelect = `
	SELECT t.id, t.vendor_id, COALESCE(v.name, ''), t.user_id, COALESCE(u.email, ''), COALESCE(u.name, ''),
	       t.subject, t.message, t.status, t.admin_reply, t.replied_by, t.replied_at, t.created_at, t.updated_at,
	       t.audience, t.category, t.booking_id, COALESCE(b.code, ''), t.place_id, COALESCE(p.name, ''),
	       t.assignee_id, COALESCE(a.name, ''), t.awaiting_since
	FROM support_tickets t
	LEFT JOIN vendors v ON v.id = t.vendor_id
	LEFT JOIN users u ON u.id = t.user_id
	LEFT JOIN bookings b ON b.id = t.booking_id
	LEFT JOIN places p ON p.id = t.place_id AND t.place_id <> ''
	LEFT JOIN users a ON a.id = t.assignee_id`

func scanSupportTicket(row pgx.Row) (domain.SupportTicket, error) {
	var t domain.SupportTicket
	err := row.Scan(
		&t.ID, &t.VendorID, &t.VendorName, &t.UserID, &t.UserEmail, &t.UserName,
		&t.Subject, &t.Message, &t.Status, &t.AdminReply, &t.RepliedBy, &t.RepliedAt, &t.CreatedAt, &t.UpdatedAt,
		&t.Audience, &t.Category, &t.BookingID, &t.BookingCode, &t.PlaceID, &t.PlaceName,
		&t.AssigneeID, &t.AssigneeName, &t.AwaitingSince,
	)
	return t, wrapErr("scanSupportTicket: read row", err)
}

func collectSupportTickets(rows pgx.Rows) ([]domain.SupportTicket, error) {
	defer rows.Close()
	out := []domain.SupportTicket{}
	for rows.Next() {
		t, err := scanSupportTicket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateSupportTicketThread opens a ticket and writes its first message in
// one transaction. Audience defaults to vendor when VendorID is set, else
// traveller; Category defaults to "other". The ticket starts waiting on
// staff, so the SLA clock runs from now.
func (s *Store) CreateSupportTicketThread(ctx context.Context, t domain.SupportTicket, attachmentURL string) (domain.SupportTicket, error) {
	if t.ID == "" {
		t.ID = opsID("tkt")
	}
	if t.Audience == "" {
		t.Audience = domain.SupportAudienceTraveller
		if t.VendorID != nil {
			t.Audience = domain.SupportAudienceVendor
		}
	}
	if t.Category == "" {
		t.Category = "other"
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return t, wrapErr("CreateSupportTicketThread: begin transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO support_tickets (id, vendor_id, user_id, subject, message, audience, category, booking_id, place_id, awaiting_since)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())`,
		t.ID, t.VendorID, t.UserID, t.Subject, t.Message, t.Audience, t.Category, t.BookingID, t.PlaceID,
	); err != nil {
		return t, wrapErr("CreateSupportTicketThread: insert into support_tickets", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO support_ticket_messages (id, ticket_id, author_id, author_kind, body, attachment_url)
		VALUES ($1, $2, $3, 'user', $4, $5)`,
		opsID("tmsg"), t.ID, t.UserID, t.Message, attachmentURL,
	); err != nil {
		return t, wrapErr("CreateSupportTicketThread: insert into support_ticket_messages", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return t, wrapErr("CreateSupportTicketThread: commit", err)
	}
	return s.SupportTicketByID(ctx, t.ID)
}

// SupportTicketByID returns one ticket with its joined names.
func (s *Store) SupportTicketByID(ctx context.Context, id string) (domain.SupportTicket, error) {
	t, err := scanSupportTicket(s.Pool.QueryRow(ctx, supportTicketSelect+` WHERE t.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ListUserSupportTickets lists one person's tickets of an audience, newest
// activity first.
func (s *Store) ListUserSupportTickets(ctx context.Context, userID, audience string, limit int) ([]domain.SupportTicket, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, supportTicketSelect+`
		WHERE t.user_id=$1 AND t.audience=$2
		ORDER BY t.updated_at DESC
		LIMIT $3`, userID, audience, limit)
	if err != nil {
		return nil, wrapErr("ListUserSupportTickets: query", err)
	}
	return collectSupportTickets(rows)
}

// CountUserTicketsSince counts the tickets a person opened since a time
// (the per-day cap on new tickets).
func (s *Store) CountUserTicketsSince(ctx context.Context, userID, audience string, since time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		SELECT count(*) FROM support_tickets WHERE user_id=$1 AND audience=$2 AND created_at >= $3`,
		userID, audience, since).Scan(&n)
	return n, wrapErr("CountUserTicketsSince: select from support_tickets", err)
}

// ListSupportInbox lists tickets for the admin inbox. Tickets waiting on
// staff come first, longest-waiting first; the rest by latest activity.
func (s *Store) ListSupportInbox(ctx context.Context, f domain.SupportTicketFilter) ([]domain.SupportTicket, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 100
	}
	where := []string{"true"}
	args := []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.Audience != "" {
		add("t.audience = ?", f.Audience)
	}
	if f.Category != "" {
		add("t.category = ?", f.Category)
	}
	if f.Status != "" {
		add("t.status = ?", f.Status)
	}
	switch f.Assignee {
	case "":
	case "none":
		where = append(where, "t.assignee_id IS NULL")
	default:
		add("t.assignee_id = ?", f.Assignee)
	}
	if f.OverdueBefore != nil {
		add("t.status = 'open' AND t.awaiting_since < ?", *f.OverdueBefore)
	}
	args = append(args, f.Limit)
	q := supportTicketSelect + `
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY (t.status = 'open') DESC, t.awaiting_since ASC NULLS LAST, t.updated_at DESC
		LIMIT $` + strconv.Itoa(len(args))
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("ListSupportInbox: query", err)
	}
	return collectSupportTickets(rows)
}

// SupportMessages returns a ticket's thread, oldest first. Internal notes
// are left out unless includeInternal is set (staff views only).
func (s *Store) SupportMessages(ctx context.Context, ticketID string, includeInternal bool) ([]domain.SupportMessage, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT m.id, m.ticket_id, m.author_id, COALESCE(u.name, ''), m.author_kind, m.body, m.internal, m.attachment_url, m.created_at
		FROM support_ticket_messages m
		LEFT JOIN users u ON u.id = m.author_id
		WHERE m.ticket_id=$1 AND ($2 OR NOT m.internal)
		ORDER BY m.created_at, m.id`, ticketID, includeInternal)
	if err != nil {
		return nil, wrapErr("SupportMessages: select from support_ticket_messages", err)
	}
	defer rows.Close()
	out := []domain.SupportMessage{}
	for rows.Next() {
		var m domain.SupportMessage
		if err := rows.Scan(&m.ID, &m.TicketID, &m.AuthorID, &m.AuthorName, &m.AuthorKind, &m.Body, &m.Internal, &m.AttachmentURL, &m.CreatedAt); err != nil {
			return nil, wrapErr("SupportMessages: read row", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddSupportUserMessage adds the ticket owner's reply. It reopens the
// ticket (waiting on staff again) and starts the SLA clock if it wasn't
// running. ErrNotFound when the ticket isn't the user's.
func (s *Store) AddSupportUserMessage(ctx context.Context, ticketID, userID, audience, body, attachmentURL string) (domain.SupportMessage, error) {
	m := domain.SupportMessage{ID: opsID("tmsg"), TicketID: ticketID, AuthorID: &userID, AuthorKind: "user", Body: body, AttachmentURL: attachmentURL}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return m, wrapErr("AddSupportUserMessage: begin transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE support_tickets
		SET status='open', awaiting_since=COALESCE(awaiting_since, now()), updated_at=now()
		WHERE id=$1 AND user_id=$2 AND audience=$3`, ticketID, userID, audience)
	if err != nil {
		return m, wrapErr("AddSupportUserMessage: update support_tickets", err)
	}
	if tag.RowsAffected() == 0 {
		return m, ErrNotFound
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO support_ticket_messages (id, ticket_id, author_id, author_kind, body, attachment_url)
		VALUES ($1, $2, $3, 'user', $4, $5)
		RETURNING created_at`, m.ID, ticketID, userID, body, attachmentURL).Scan(&m.CreatedAt); err != nil {
		return m, wrapErr("AddSupportUserMessage: insert into support_ticket_messages", err)
	}
	return m, tx.Commit(ctx)
}

// AddSupportStaffMessage adds a staff reply or internal note. A reply sets
// the status (answered = waiting on user, or closed), stops the SLA clock
// and keeps the legacy admin_reply columns current for the vendor portal.
// A note changes nothing on the ticket.
func (s *Store) AddSupportStaffMessage(ctx context.Context, ticketID, adminID, body string, internal bool, status string) (domain.SupportTicket, domain.SupportMessage, error) {
	m := domain.SupportMessage{ID: opsID("tmsg"), TicketID: ticketID, AuthorID: &adminID, AuthorKind: "staff", Body: body, Internal: internal}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.SupportTicket{}, m, wrapErr("AddSupportStaffMessage: begin transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var found int64
	if internal {
		err = tx.QueryRow(ctx, `SELECT count(*) FROM support_tickets WHERE id=$1`, ticketID).Scan(&found)
	} else {
		if status != domain.SupportStatusClosed {
			status = domain.SupportStatusAnswered
		}
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `
			UPDATE support_tickets
			SET status=$2, awaiting_since=NULL, admin_reply=$3, replied_by=$4, replied_at=now(), updated_at=now()
			WHERE id=$1`, ticketID, status, body, adminID)
		found = tag.RowsAffected()
	}
	if err != nil {
		return domain.SupportTicket{}, m, err
	}
	if found == 0 {
		return domain.SupportTicket{}, m, ErrNotFound
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO support_ticket_messages (id, ticket_id, author_id, author_kind, body, internal)
		VALUES ($1, $2, $3, 'staff', $4, $5)
		RETURNING created_at`, m.ID, ticketID, adminID, body, internal).Scan(&m.CreatedAt); err != nil {
		return domain.SupportTicket{}, m, wrapErr("AddSupportStaffMessage: insert into support_ticket_messages", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.SupportTicket{}, m, wrapErr("AddSupportStaffMessage: commit", err)
	}
	t, err := s.SupportTicketByID(ctx, ticketID)
	return t, m, err
}

// SupportTicketUpdate is an admin change to a ticket's status or assignee.
// A nil field is left as it is; AssigneeID "" unassigns.
type SupportTicketUpdate struct {
	Status     *string
	AssigneeID *string
}

// UpdateSupportTicket changes a ticket's status and/or assignee. Moving to
// open starts the SLA clock if it isn't running; any other status stops it.
func (s *Store) UpdateSupportTicket(ctx context.Context, id string, u SupportTicketUpdate) (domain.SupportTicket, error) {
	var assignee *string
	if u.AssigneeID != nil && *u.AssigneeID != "" {
		assignee = u.AssigneeID
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE support_tickets SET
			status = COALESCE($2, status),
			awaiting_since = CASE
				WHEN $2::text IS NULL THEN awaiting_since
				WHEN $2 = 'open' THEN COALESCE(awaiting_since, now())
				ELSE NULL END,
			assignee_id = CASE WHEN $3 THEN $4 ELSE assignee_id END,
			updated_at = now()
		WHERE id=$1`, id, u.Status, u.AssigneeID != nil, assignee)
	if err != nil {
		return domain.SupportTicket{}, wrapErr("UpdateSupportTicket: update support_tickets", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.SupportTicket{}, ErrNotFound
	}
	return s.SupportTicketByID(ctx, id)
}

// TravellerBookingForSupport returns the booking's place when it belongs to
// the traveller; ErrNotFound otherwise.
func (s *Store) TravellerBookingForSupport(ctx context.Context, userID, bookingID string) (placeID string, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT place_id FROM bookings WHERE id=$1 AND traveller_id=$2`, bookingID, userID).Scan(&placeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return placeID, wrapErr("TravellerBookingForSupport: select from bookings", err)
}

// PlaceExistsForSupport reports whether a place ID is real.
func (s *Store) PlaceExistsForSupport(ctx context.Context, placeID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM places WHERE id=$1)`, placeID).Scan(&ok)
	return ok, wrapErr("PlaceExistsForSupport: select", err)
}

// SupportBooking returns what the admin ticket view shows of a booking.
func (s *Store) SupportBooking(ctx context.Context, bookingID string) (domain.SupportBookingSummary, error) {
	var b domain.SupportBookingSummary
	err := s.Pool.QueryRow(ctx, `
		SELECT b.id, b.code, b.status, b.payment_status, b.amount_minor, b.refunded_minor, b.currency,
		       b.start_at, b.vendor_id, COALESCE(v.name, ''), b.place_id, b.cancelled_at
		FROM bookings b LEFT JOIN vendors v ON v.id = b.vendor_id
		WHERE b.id=$1`, bookingID).Scan(
		&b.ID, &b.Code, &b.Status, &b.PaymentStatus, &b.AmountMinor, &b.RefundedMinor, &b.Currency,
		&b.StartAt, &b.VendorID, &b.VendorName, &b.PlaceID, &b.CancelledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, wrapErr("SupportBooking: select from bookings", err)
}

// ListSupportAssignees lists the admin accounts a ticket can be assigned to.
func (s *Store) ListSupportAssignees(ctx context.Context) ([]domain.SupportAssignee, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, name, email FROM users WHERE role='admin' ORDER BY lower(name), email LIMIT 200`)
	if err != nil {
		return nil, wrapErr("ListSupportAssignees: select from users", err)
	}
	defer rows.Close()
	out := []domain.SupportAssignee{}
	for rows.Next() {
		var a domain.SupportAssignee
		if err := rows.Scan(&a.ID, &a.Name, &a.Email); err != nil {
			return nil, wrapErr("ListSupportAssignees: read row", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// IsAdminUser reports whether a user ID is an admin account.
func (s *Store) IsAdminUser(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND role='admin')`, userID).Scan(&ok)
	return ok, wrapErr("IsAdminUser: select", err)
}

// ListSupportCannedReplies lists saved replies by title.
func (s *Store) ListSupportCannedReplies(ctx context.Context) ([]domain.SupportCannedReply, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, title, body, created_by, created_at, updated_at
		FROM support_canned_replies ORDER BY lower(title) LIMIT 500`)
	if err != nil {
		return nil, wrapErr("ListSupportCannedReplies: select from support_canned_replies", err)
	}
	defer rows.Close()
	out := []domain.SupportCannedReply{}
	for rows.Next() {
		var c domain.SupportCannedReply
		if err := rows.Scan(&c.ID, &c.Title, &c.Body, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, wrapErr("ListSupportCannedReplies: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveSupportCannedReply creates (empty ID) or updates a saved reply.
func (s *Store) SaveSupportCannedReply(ctx context.Context, c domain.SupportCannedReply) (domain.SupportCannedReply, error) {
	var err error
	if c.ID == "" {
		c.ID = opsID("canned")
		err = s.Pool.QueryRow(ctx, `
			INSERT INTO support_canned_replies (id, title, body, created_by) VALUES ($1, $2, $3, $4)
			RETURNING created_by, created_at, updated_at`, c.ID, c.Title, c.Body, c.CreatedBy).
			Scan(&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	} else {
		err = s.Pool.QueryRow(ctx, `
			UPDATE support_canned_replies SET title=$2, body=$3, updated_at=now() WHERE id=$1
			RETURNING created_by, created_at, updated_at`, c.ID, c.Title, c.Body).
			Scan(&c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// DeleteSupportCannedReply removes a saved reply.
func (s *Store) DeleteSupportCannedReply(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM support_canned_replies WHERE id=$1`, id)
	if err != nil {
		return wrapErr("DeleteSupportCannedReply: delete from support_canned_replies", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
