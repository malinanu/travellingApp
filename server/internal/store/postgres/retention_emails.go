package postgres

// Store side of the retention emails (email plan E16): who gets a "We miss
// you", the numbers on a vendor's monthly statement, and growth tips
// broadcasts.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ---- "We miss you" ----

// WinbackCandidate is a traveller who has gone quiet and may get a "We
// miss you" email.
type WinbackCandidate struct {
	UserID       string
	Email        string
	Name         string
	LastActiveAt time.Time
}

// WinbackCandidates lists travellers whose last activity (their newest
// sign-in session use, or sign-up) is before quietSince, newest first, up
// to limit. Only travellers who can get marketing email are listed: an
// active account with a confirmed address, the app's Personalised offers
// switch on (their opt-in to marketing) and News and offers emails not
// turned off. Anyone who already got one for this quiet spell is left out:
// they come back in only after newer activity.
func (s *Store) WinbackCandidates(ctx context.Context, quietSince time.Time, limit int) ([]WinbackCandidate, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `
		WITH quiet AS (
			SELECT u.id, u.email, u.name,
			       GREATEST(u.created_at, COALESCE((SELECT MAX(us.last_used_at) FROM user_sessions us WHERE us.user_id = u.id), u.created_at)) AS last_active
			FROM users u
			WHERE u.role = 'traveller' AND u.account_status = 'active'
			  AND u.email <> '' AND u.email_verified_at IS NOT NULL
			  AND u.personalised_offers
			  AND NOT EXISTS (SELECT 1 FROM email_unsubscribes eu WHERE eu.user_id = u.id AND eu.category = $3)
		)
		SELECT q.id, q.email, q.name, q.last_active
		FROM quiet q
		LEFT JOIN traveller_winback_sends w ON w.user_id = q.id
		WHERE q.last_active < $1 AND (w.user_id IS NULL OR w.last_active_at < q.last_active)
		ORDER BY q.last_active DESC
		LIMIT $2`, quietSince, limit, EmailMarketing)
	if err != nil {
		return nil, wrapErr("WinbackCandidates: query quiet", err)
	}
	defer rows.Close()
	var out []WinbackCandidate
	for rows.Next() {
		var c WinbackCandidate
		if err := rows.Scan(&c.UserID, &c.Email, &c.Name, &c.LastActiveAt); err != nil {
			return nil, wrapErr("WinbackCandidates: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ClaimWinback records that the traveller is getting a "We miss you" for
// the quiet spell that followed lastActive. It reports false when one was
// already claimed for this spell (another pass got there first).
func (s *Store) ClaimWinback(ctx context.Context, userID string, lastActive time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO traveller_winback_sends (user_id, last_active_at) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET last_active_at = EXCLUDED.last_active_at, sent_at = now()
		WHERE traveller_winback_sends.last_active_at < EXCLUDED.last_active_at`, userID, lastActive)
	if err != nil {
		return false, wrapErr("ClaimWinback: insert into traveller_winback_sends", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseWinback undoes a claim when the email couldn't be queued, so the
// next pass tries again.
func (s *Store) ReleaseWinback(ctx context.Context, userID string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM traveller_winback_sends WHERE user_id = $1`, userID)
	return wrapErr("ReleaseWinback: delete from traveller_winback_sends", err)
}

// WinbacksSentSince counts "We miss you" emails claimed since t, for the
// daily cap.
func (s *Store) WinbacksSentSince(ctx context.Context, t time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM traveller_winback_sends WHERE sent_at >= $1`, t).Scan(&n)
	return n, wrapErr("WinbacksSentSince: select from traveller_winback_sends", err)
}

// ---- monthly vendor statement ----

// StatementPayout is one payout paid during a statement's month.
type StatementPayout struct {
	ID            string    `json:"id"`
	PaidAt        time.Time `json:"paidAt"`
	AmountMinor   int64     `json:"amountMinor"`
	BankReference string    `json:"bankReference,omitempty"`
}

// VendorMonthStatement is one vendor's month: bookings that took place,
// the money recorded, the payouts paid and what was still owed at the end.
// All money is minor units of Currency.
type VendorMonthStatement struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"` // exclusive
	Currency string    `json:"currency"`

	// Bookings whose start falls in the month.
	Bookings  int `json:"bookings"` // confirmed, completed or no-show
	CheckedIn int `json:"checkedIn"`
	NoShows   int `json:"noShows"`
	Cancelled int `json:"cancelled"`
	Guests    int `json:"guests"`

	// Paid bookings whose money was recorded in the month (their
	// "booking paid" ledger line).
	PaidBookings    int   `json:"paidBookings"`
	GrossMinor      int64 `json:"grossMinor"`
	CommissionMinor int64 `json:"commissionMinor"`

	// Ledger lines recorded in the month, by kind.
	BookingNetMinor   int64             `json:"bookingNetMinor"`
	PerGuestFeesMinor int64             `json:"perGuestFeesMinor"`
	RefundsMinor      int64             `json:"refundsMinor"`
	AdjustmentsMinor  int64             `json:"adjustmentsMinor"`
	EarningsMinor     int64             `json:"earningsMinor"` // the sum of the four
	LedgerEntries     int               `json:"ledgerEntries"`
	Payouts           []StatementPayout `json:"payouts"`
	PaidOutMinor      int64             `json:"paidOutMinor"`
	// BalanceMinor is what Spotto owed the vendor at the end of the month
	// (negative: what the vendor owed Spotto), counting every line not
	// settled by a payout paid before then.
	BalanceMinor int64 `json:"balanceMinor"`
}

// HasActivity reports whether anything happened in the month; an empty
// month gets no statement email.
func (m VendorMonthStatement) HasActivity() bool {
	return m.Bookings+m.Cancelled > 0 || m.LedgerEntries > 0 || len(m.Payouts) > 0
}

// VendorMonthStatement builds the statement for [from, to).
func (s *Store) VendorMonthStatement(ctx context.Context, vendorID string, from, to time.Time) (VendorMonthStatement, error) {
	m := VendorMonthStatement{From: from, To: to, Currency: domain.CurrencyLKR, Payouts: []StatementPayout{}}
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE status IN ('confirmed', 'completed', 'no_show')),
		       COUNT(*) FILTER (WHERE status IN ('confirmed', 'completed', 'no_show') AND checked_in_at IS NOT NULL),
		       COUNT(*) FILTER (WHERE status = 'no_show'),
		       COUNT(*) FILTER (WHERE status = 'cancelled'),
		       COALESCE(SUM(party_size) FILTER (WHERE status IN ('confirmed', 'completed', 'no_show')), 0)
		FROM bookings WHERE vendor_id = $1 AND start_at >= $2 AND start_at < $3`, vendorID, from, to).
		Scan(&m.Bookings, &m.CheckedIn, &m.NoShows, &m.Cancelled, &m.Guests)
	if err != nil {
		return m, wrapErr("VendorMonthStatement: select from bookings", err)
	}
	err = s.Pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(b.amount_minor), 0), COALESCE(SUM(b.commission_minor), 0), COALESCE(MAX(l.currency), '')
		FROM ledger_entries l JOIN bookings b ON b.id = l.booking_id
		WHERE l.vendor_id = $1 AND l.kind = $4 AND l.created_at >= $2 AND l.created_at < $3`,
		vendorID, from, to, LedgerBookingNet).Scan(&m.PaidBookings, &m.GrossMinor, &m.CommissionMinor, new(string))
	if err != nil {
		return m, wrapErr("VendorMonthStatement: select from ledger_entries", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT kind, currency, COUNT(*), COALESCE(SUM(amount_minor), 0)
		FROM ledger_entries WHERE vendor_id = $1 AND created_at >= $2 AND created_at < $3
		GROUP BY kind, currency`, vendorID, from, to)
	if err != nil {
		return m, wrapErr("VendorMonthStatement: select from ledger_entries", err)
	}
	for rows.Next() {
		var kind, cur string
		var n int
		var sum int64
		if err := rows.Scan(&kind, &cur, &n, &sum); err != nil {
			rows.Close()
			return m, wrapErr("VendorMonthStatement: read row", err)
		}
		if cur != "" {
			m.Currency = cur
		}
		m.LedgerEntries += n
		switch kind {
		case LedgerBookingNet:
			m.BookingNetMinor += sum
		case LedgerPerGuestFee:
			m.PerGuestFeesMinor += sum
		case LedgerRefundReversal:
			m.RefundsMinor += sum
		default:
			m.AdjustmentsMinor += sum
		}
		m.EarningsMinor += sum
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return m, wrapErr("VendorMonthStatement: read rows", err)
	}
	prow, err := s.Pool.Query(ctx, `
		SELECT id, paid_at, amount_minor, bank_reference FROM payouts
		WHERE vendor_id = $1 AND status = 'paid' AND paid_at >= $2 AND paid_at < $3
		ORDER BY paid_at`, vendorID, from, to)
	if err != nil {
		return m, wrapErr("VendorMonthStatement: select from payouts", err)
	}
	for prow.Next() {
		var p StatementPayout
		if err := prow.Scan(&p.ID, &p.PaidAt, &p.AmountMinor, &p.BankReference); err != nil {
			prow.Close()
			return m, wrapErr("VendorMonthStatement: read row", err)
		}
		m.Payouts = append(m.Payouts, p)
		m.PaidOutMinor += p.AmountMinor
	}
	prow.Close()
	if err := prow.Err(); err != nil {
		return m, wrapErr("VendorMonthStatement: read rows", err)
	}
	err = s.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(l.amount_minor), 0)
		FROM ledger_entries l LEFT JOIN payouts p ON p.id = l.payout_id
		WHERE l.vendor_id = $1 AND l.created_at < $2
		  AND (p.id IS NULL OR p.status <> 'paid' OR p.paid_at IS NULL OR p.paid_at >= $2)`, vendorID, to).Scan(&m.BalanceMinor)
	return m, wrapErr("VendorMonthStatement: select from ledger_entries", err)
}

// ClaimVendorStatement records that the vendor's statement for month
// (its first day) is being sent; false means it already was.
func (s *Store) ClaimVendorStatement(ctx context.Context, vendorID string, month time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO vendor_statement_sends (vendor_id, month)
		VALUES ($1, $2::date) ON CONFLICT DO NOTHING`, vendorID, month.Format("2006-01-02"))
	if err != nil {
		return false, wrapErr("ClaimVendorStatement: insert into vendor_statement_sends", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseVendorStatement undoes a claim when sending failed, so the next
// pass retries instead of skipping the month.
func (s *Store) ReleaseVendorStatement(ctx context.Context, vendorID string, month time.Time) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM vendor_statement_sends WHERE vendor_id = $1 AND month = $2::date`,
		vendorID, month.Format("2006-01-02"))
	return wrapErr("ReleaseVendorStatement: delete from vendor_statement_sends", err)
}

// ---- growth tips broadcasts ----

// Growth tips broadcast states.
const (
	TipBroadcastQueued  = "queued"
	TipBroadcastSending = "sending"
	TipBroadcastSent    = "sent"
	TipBroadcastFailed  = "failed"
)

// TipBroadcast is one growth tips email an admin wrote for vendors.
type TipBroadcast struct {
	ID          string     `json:"id"`
	Subject     string     `json:"subject"`
	Body        string     `json:"body"`
	ButtonLabel string     `json:"buttonLabel,omitempty"`
	ButtonURL   string     `json:"buttonUrl,omitempty"`
	Status      string     `json:"status"`
	Recipients  int        `json:"recipients"`
	Error       string     `json:"error,omitempty"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

const tipBroadcastCols = `id, subject, body, button_label, button_url, status, recipients, error, created_by, created_at, started_at, finished_at`

func scanTipBroadcast(row pgx.Row) (TipBroadcast, error) {
	var b TipBroadcast
	err := row.Scan(&b.ID, &b.Subject, &b.Body, &b.ButtonLabel, &b.ButtonURL, &b.Status, &b.Recipients, &b.Error,
		&b.CreatedBy, &b.CreatedAt, &b.StartedAt, &b.FinishedAt)
	return b, wrapErr("scanTipBroadcast: read row", err)
}

// CreateTipBroadcast queues a broadcast for the worker.
func (s *Store) CreateTipBroadcast(ctx context.Context, b TipBroadcast) (TipBroadcast, error) {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	b.ID = "tip_" + hex.EncodeToString(raw)
	return scanTipBroadcast(s.Pool.QueryRow(ctx, `
		INSERT INTO vendor_tip_broadcasts (id, subject, body, button_label, button_url, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+tipBroadcastCols,
		b.ID, b.Subject, b.Body, b.ButtonLabel, b.ButtonURL, b.CreatedBy))
}

// TipBroadcasts lists the newest broadcasts first.
func (s *Store) TipBroadcasts(ctx context.Context, limit int) ([]TipBroadcast, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+tipBroadcastCols+` FROM vendor_tip_broadcasts ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("TipBroadcasts: query", err)
	}
	defer rows.Close()
	out := []TipBroadcast{}
	for rows.Next() {
		b, err := scanTipBroadcast(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ClaimNextTipBroadcast marks the oldest queued broadcast as sending and
// returns it. A broadcast left sending for longer than staleAfter (its
// worker stopped) is claimed again; its emails are keyed, so nobody gets
// a second copy. ok is false when there is nothing to send.
func (s *Store) ClaimNextTipBroadcast(ctx context.Context, staleAfter time.Duration) (b TipBroadcast, ok bool, err error) {
	b, err = scanTipBroadcast(s.Pool.QueryRow(ctx, `
		UPDATE vendor_tip_broadcasts SET status = $1, started_at = now()
		WHERE id = (SELECT id FROM vendor_tip_broadcasts
		            WHERE status = $2 OR (status = $1 AND started_at < now() - make_interval(secs => $3))
		            ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+tipBroadcastCols, TipBroadcastSending, TipBroadcastQueued, staleAfter.Seconds()))
	if errors.Is(err, pgx.ErrNoRows) {
		return TipBroadcast{}, false, nil
	}
	return b, err == nil, err
}

// FinishTipBroadcast records how a broadcast ended. An empty errText
// means it was sent.
func (s *Store) FinishTipBroadcast(ctx context.Context, id string, recipients int, errText string) error {
	status := TipBroadcastSent
	if errText != "" {
		status = TipBroadcastFailed
	}
	if len(errText) > 500 {
		errText = errText[:500]
	}
	_, err := s.Pool.Exec(ctx, `UPDATE vendor_tip_broadcasts SET status = $2, recipients = $3, error = $4, finished_at = now() WHERE id = $1`,
		id, status, recipients, errText)
	return wrapErr("FinishTipBroadcast: update vendor_tip_broadcasts", err)
}

// TipRecipient is the owner of an approved business who wants growth tips.
type TipRecipient struct {
	VendorID   string
	VendorName string
	UserID     string
	Email      string
}

// GrowthTipRecipients lists, for every approved business, its first owner
// when that owner has an email address and Growth tips switched on.
func (s *Store) GrowthTipRecipients(ctx context.Context) ([]TipRecipient, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT ON (v.id) v.id, v.name, u.id, u.email, u.notify_growth_tips
		FROM vendors v JOIN users u ON u.vendor_id = v.id AND u.vendor_role = 'owner'
		WHERE v.status = $1
		ORDER BY v.id, u.created_at ASC`, string(domain.VendorApproved))
	if err != nil {
		return nil, wrapErr("GrowthTipRecipients: select from vendors", err)
	}
	defer rows.Close()
	var out []TipRecipient
	for rows.Next() {
		var r TipRecipient
		var on bool
		if err := rows.Scan(&r.VendorID, &r.VendorName, &r.UserID, &r.Email, &on); err != nil {
			return nil, wrapErr("GrowthTipRecipients: read row", err)
		}
		if on && r.Email != "" {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}
