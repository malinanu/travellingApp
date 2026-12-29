package postgres

// Queries behind the lifecycle, digest and website emails (email plan
// E12). The emails themselves are built and queued in
// internal/http/email_lifecycle*.go.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ---- sign-in devices ----

// SessionDevice is one device a user signed in from before.
type SessionDevice struct {
	Client      string
	DeviceLabel string
}

// OtherSessionDevices lists the devices of the user's other sessions
// (active or ended, most recent first, at most limit), so the caller can
// tell whether this sign-in is from a device seen before. An empty list
// means this is the account's first sign-in.
func (s *Store) OtherSessionDevices(ctx context.Context, userID, exceptSessionID string, limit int) ([]SessionDevice, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT client, device_label FROM user_sessions
		WHERE user_id = $1 AND id <> $2
		ORDER BY created_at DESC LIMIT $3`, userID, exceptSessionID, limit)
	if err != nil {
		return nil, wrapErr("OtherSessionDevices: select from user_sessions", err)
	}
	defer rows.Close()
	var out []SessionDevice
	for rows.Next() {
		var d SessionDevice
		if err := rows.Scan(&d.Client, &d.DeviceLabel); err != nil {
			return nil, wrapErr("OtherSessionDevices: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---- review requests ----

// BookingsForReviewRequest lists finished bookings that ended between
// endedAfter and endedBefore, whose traveller hasn't reviewed the place
// since the booking started and hasn't had a review request for it yet.
// A booking counts as finished when the vendor marked it completed, or it
// was confirmed and checked in.
func (s *Store) BookingsForReviewRequest(ctx context.Context, endedAfter, endedBefore time.Time, idempotencyPrefix string, limit int) ([]domain.Booking, error) {
	if limit <= 0 {
		limit = 500
	}
	return s.bookingList(ctx, `
		SELECT `+bookingCols+bookingFrom+`
		WHERE (b.status = 'completed' OR (b.status = 'confirmed' AND b.checked_in_at IS NOT NULL))
		AND b.end_at >= $1 AND b.end_at < $2
		AND COALESCE(u.email, '') <> ''
		AND NOT EXISTS (SELECT 1 FROM reviews r
			WHERE r.place_id = b.place_id AND r.traveller_id = b.traveller_id AND r.created_at >= b.start_at)
		AND NOT EXISTS (SELECT 1 FROM email_messages m WHERE m.idempotency_key = $3 || b.id)
		ORDER BY b.end_at
		LIMIT $4`, endedAfter, endedBefore, idempotencyPrefix, limit)
}

// ---- claims digest ----

// VendorClaimsDay is one vendor's offer claims over one day.
type VendorClaimsDay struct {
	VendorID   string
	VendorName string
	Claimed    int
	Redeemed   int
	TopOffer   string
	TopOfferN  int
}

// VendorClaimsForDay lists every approved vendor that had at least one
// offer claimed in [from, to), with how many were claimed and redeemed in
// that time and the most claimed offer.
func (s *Store) VendorClaimsForDay(ctx context.Context, from, to time.Time) ([]VendorClaimsDay, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH day AS (
			SELECT c.vendor_id,
				count(*) FILTER (WHERE c.claimed_at >= $1 AND c.claimed_at < $2) AS claimed,
				count(*) FILTER (WHERE c.redeemed_at >= $1 AND c.redeemed_at < $2) AS redeemed
			FROM claims c
			WHERE c.vendor_id IS NOT NULL AND c.status <> 'void'
			  AND ((c.claimed_at >= $1 AND c.claimed_at < $2) OR (c.redeemed_at >= $1 AND c.redeemed_at < $2))
			GROUP BY c.vendor_id
		), top AS (
			SELECT DISTINCT ON (c.vendor_id) c.vendor_id,
				COALESCE(NULLIF(o.title, ''), c.offer_label) AS title, count(*) AS n
			FROM claims c LEFT JOIN offers o ON o.id = c.offer_id
			WHERE c.vendor_id IS NOT NULL AND c.status <> 'void' AND c.claimed_at >= $1 AND c.claimed_at < $2
			GROUP BY c.vendor_id, COALESCE(NULLIF(o.title, ''), c.offer_label)
			ORDER BY c.vendor_id, count(*) DESC, 2
		)
		SELECT d.vendor_id, v.name, d.claimed, d.redeemed, COALESCE(t.title, ''), COALESCE(t.n, 0)
		FROM day d
		JOIN vendors v ON v.id = d.vendor_id
		LEFT JOIN top t ON t.vendor_id = d.vendor_id
		WHERE v.status = 'approved' AND d.claimed > 0
		ORDER BY d.vendor_id`, from, to)
	if err != nil {
		return nil, wrapErr("VendorClaimsForDay: query day", err)
	}
	defer rows.Close()
	var out []VendorClaimsDay
	for rows.Next() {
		var d VendorClaimsDay
		if err := rows.Scan(&d.VendorID, &d.VendorName, &d.Claimed, &d.Redeemed, &d.TopOffer, &d.TopOfferN); err != nil {
			return nil, wrapErr("VendorClaimsForDay: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ---- daily digest runs ----

// EmailDigestDone reports whether the digest kind already went out for day.
func (s *Store) EmailDigestDone(ctx context.Context, kind string, day time.Time) (bool, error) {
	var done bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM email_digest_runs WHERE kind = $1 AND day = $2::date)`,
		kind, day.Format("2006-01-02")).Scan(&done)
	return done, wrapErr("EmailDigestDone: select", err)
}

// MarkEmailDigestDone records that the digest kind went out for day.
func (s *Store) MarkEmailDigestDone(ctx context.Context, kind string, day time.Time) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO email_digest_runs (kind, day) VALUES ($1, $2::date) ON CONFLICT DO NOTHING`,
		kind, day.Format("2006-01-02"))
	return wrapErr("MarkEmailDigestDone: insert into email_digest_runs", err)
}

// ---- plan renewals ----

// SubscriptionsEndingBetween lists paid plans whose current period ends in
// (from, to] and that haven't had the email with this idempotency prefix
// for that period end: renewing PayHere plans and plans set to end.
func (s *Store) SubscriptionsEndingBetween(ctx context.Context, from, to time.Time, idempotencyPrefix string) ([]domain.VendorSubscription, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+vendorSubCols+` FROM vendor_subscriptions vs
		WHERE vs.current_period_end > $1 AND vs.current_period_end <= $2
		  AND (vs.status = 'cancelled' OR (vs.status = 'active' AND (vs.cancel_at_period_end OR vs.provider = 'payhere')))
		  AND NOT EXISTS (SELECT 1 FROM email_messages m
			WHERE m.idempotency_key = $3 || vs.vendor_id || ':' || to_char(vs.current_period_end AT TIME ZONE 'UTC', 'YYYY-MM-DD'))
		ORDER BY vs.current_period_end`, from, to, idempotencyPrefix)
	if err != nil {
		return nil, wrapErr("SubscriptionsEndingBetween: query", err)
	}
	defer rows.Close()
	var out []domain.VendorSubscription
	for rows.Next() {
		sub, err := scanVendorSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// ---- ops digest ----

// OpsDigestCounts is what the morning ops digest reports.
type OpsDigestCounts struct {
	VendorApplications int // waiting for review
	OpenReports        int
	OpenSupport        int
	RefundsToAction    int // failed, or waiting for finance to pay back by hand
	PayoutDrafts       int // drafted, waiting for approval
	PayoutsFailed      int
	PaymentIssues      int // open payment reconciliation flags
	EmailsBounced      int // bounced or complained since
	EmailsFailed       int // failed since
	JobBacklog         int // background jobs waiting to run
	JobsDiscarded      int // background jobs that gave up, since
}

// OpsDigestCounts reads the digest's numbers in one round trip. "since"
// bounds the counts of things that happened (bounces, failed jobs);
// the rest are what is open now.
func (s *Store) OpsDigestCounts(ctx context.Context, since time.Time) (OpsDigestCounts, error) {
	var c OpsDigestCounts
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM vendors WHERE status = 'pending'),
			(SELECT count(*) FROM content_reports WHERE status = 'open'),
			(SELECT count(*) FROM support_tickets WHERE status = 'open'),
			(SELECT count(*) FROM refunds WHERE status IN ('failed', 'manual')),
			(SELECT count(*) FROM payouts WHERE status = 'draft'),
			(SELECT count(*) FROM payouts WHERE status = 'failed'),
			(SELECT count(*) FROM payment_recon_flags WHERE resolved_at IS NULL),
			(SELECT count(*) FROM email_messages WHERE status IN ('bounced', 'complained') AND updated_at >= $1),
			(SELECT count(*) FROM email_messages WHERE status = 'failed' AND updated_at >= $1),
			(SELECT count(*) FROM river_job WHERE state IN ('available', 'retryable')),
			(SELECT count(*) FROM river_job WHERE state = 'discarded' AND finalized_at >= $1)`, since).Scan(
		&c.VendorApplications, &c.OpenReports, &c.OpenSupport, &c.RefundsToAction, &c.PayoutDrafts, &c.PayoutsFailed,
		&c.PaymentIssues, &c.EmailsBounced, &c.EmailsFailed, &c.JobBacklog, &c.JobsDiscarded)
	return c, wrapErr("OpsDigestCounts: select", err)
}

// ---- newsletter double opt-in ----

// NewsletterConfirmed reports whether the address already confirmed a
// newsletter sign-up.
func (s *Store) NewsletterConfirmed(ctx context.Context, email string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public_leads
		WHERE kind = 'newsletter' AND lower(email) = lower($1) AND confirmed_at IS NOT NULL
		AND unsubscribed_at IS NULL)`, email).Scan(&ok)
	return ok, wrapErr("NewsletterConfirmed: select", err)
}

// CreateNewsletterLead stores a newsletter sign-up waiting for its
// confirm link (tokenHash, valid until expiresAt). An address already on
// the list keeps its one row (the admin Website leads page counts one
// subscriber per address): it gets the new link, and if it had
// unsubscribed it must confirm again before it counts.
func (s *Store) CreateNewsletterLead(ctx context.Context, id, email, source, tokenHash string, expiresAt time.Time) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE public_leads SET confirm_token_hash = $2, confirm_expires_at = $3,
			confirmed_at = CASE WHEN unsubscribed_at IS NOT NULL THEN NULL ELSE confirmed_at END,
			unsubscribed_at = NULL, unsubscribe_source = ''
		WHERE id = (SELECT id FROM public_leads WHERE kind = 'newsletter' AND lower(email) = lower($1)
			ORDER BY created_at DESC LIMIT 1)`, email, tokenHash, expiresAt)
	if err != nil {
		return wrapErr("CreateNewsletterLead: update public_leads", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO public_leads (id, kind, email, source, confirm_token_hash, confirm_expires_at)
		VALUES ($1, 'newsletter', $2, $3, $4, $5)`, id, email, source, tokenHash, expiresAt)
	return wrapErr("CreateNewsletterLead: insert into public_leads", err)
}

// ErrNewsletterTokenExpired is returned for a confirm link past its time.
var ErrNewsletterTokenExpired = errors.New("store: newsletter confirm link expired")

// ConfirmNewsletter confirms the sign-up whose token hashes to tokenHash
// and returns its address. Confirming twice is fine; an unknown token is
// ErrNotFound and an expired one ErrNewsletterTokenExpired.
func (s *Store) ConfirmNewsletter(ctx context.Context, tokenHash string, now time.Time) (string, error) {
	var email string
	var expires *time.Time
	var confirmed *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT email, confirm_expires_at, confirmed_at FROM public_leads
		WHERE kind = 'newsletter' AND confirm_token_hash = $1`, tokenHash).Scan(&email, &expires, &confirmed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", wrapErr("ConfirmNewsletter: select from public_leads", err)
	}
	if confirmed != nil {
		return email, nil
	}
	if expires != nil && now.After(*expires) {
		return "", ErrNewsletterTokenExpired
	}
	_, err = s.Pool.Exec(ctx, `UPDATE public_leads SET confirmed_at = $2 WHERE confirm_token_hash = $1 AND confirmed_at IS NULL`,
		tokenHash, now)
	return email, wrapErr("ConfirmNewsletter: update public_leads", err)
}
