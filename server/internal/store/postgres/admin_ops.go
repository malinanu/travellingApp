package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spotto/server/internal/domain"
)

func opsID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

// CreateContentReport stores a new traveller report.
func (s *Store) CreateContentReport(ctx context.Context, r domain.ContentReport) (domain.ContentReport, error) {
	if r.ID == "" {
		r.ID = opsID("rep")
	}
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO content_reports (id, target_type, target_id, place_id, reporter_id, reason, details)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, target_type, target_id, place_id, reporter_id, reason, details, status, created_at`,
		r.ID, r.TargetType, r.TargetID, r.PlaceID, r.ReporterID, r.Reason, r.Details,
	).Scan(&r.ID, &r.TargetType, &r.TargetID, &r.PlaceID, &r.ReporterID, &r.Reason, &r.Details, &r.Status, &r.CreatedAt)
	return r, wrapErr("CreateContentReport: insert into content_reports", err)
}

// ListContentReports lists reports for the admin moderation queue.
func (s *Store) ListContentReports(ctx context.Context, status string, limit int) ([]domain.ContentReport, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT r.id, r.target_type, r.target_id, r.place_id, r.reporter_id, COALESCE(u.name, ''),
		       r.reason, r.details, r.status, r.resolved_by, r.resolution_note, r.resolved_at, r.created_at,
		       COALESCE(au.id, ''), COALESCE(au.name, ''), COALESCE(au.account_status, '')
		FROM content_reports r
		LEFT JOIN users u ON u.id = r.reporter_id
		LEFT JOIN users au ON au.id = CASE r.target_type
			WHEN 'review' THEN (SELECT rv.traveller_id FROM reviews rv WHERE rv.id = r.target_id)
			WHEN 'photo' THEN (SELECT m.uploaded_by FROM media m WHERE m.id = r.target_id)
		END
		WHERE ($1 = '' OR r.status = $1)
		ORDER BY r.created_at DESC
		LIMIT $2`, status, limit)
	if err != nil {
		return nil, wrapErr("ListContentReports: select from content_reports", err)
	}
	defer rows.Close()
	out := []domain.ContentReport{}
	for rows.Next() {
		var item domain.ContentReport
		if err := rows.Scan(
			&item.ID, &item.TargetType, &item.TargetID, &item.PlaceID, &item.ReporterID, &item.ReporterName,
			&item.Reason, &item.Details, &item.Status, &item.ResolvedBy, &item.ResolutionNote, &item.ResolvedAt, &item.CreatedAt,
			&item.AuthorID, &item.AuthorName, &item.AuthorStatus,
		); err != nil {
			return nil, wrapErr("ListContentReports: read row", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ResolveContentReport updates a report's status and resolution metadata.
func (s *Store) ResolveContentReport(ctx context.Context, id, adminID, status, note string) (domain.ContentReport, error) {
	var item domain.ContentReport
	err := s.Pool.QueryRow(ctx, `
		UPDATE content_reports
		SET status=$2, resolved_by=$3, resolution_note=$4, resolved_at=now()
		WHERE id=$1
		RETURNING id, target_type, target_id, place_id, reporter_id, reason, details, status, resolved_by, resolution_note, resolved_at, created_at`,
		id, status, adminID, note,
	).Scan(
		&item.ID, &item.TargetType, &item.TargetID, &item.PlaceID, &item.ReporterID,
		&item.Reason, &item.Details, &item.Status, &item.ResolvedBy, &item.ResolutionNote, &item.ResolvedAt, &item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, ErrNotFound
	}
	return item, wrapErr("ResolveContentReport: update content_reports", err)
}

// CreateSupportTicket creates a vendor support ticket (and its thread; see
// CreateSupportTicketThread).
func (s *Store) CreateSupportTicket(ctx context.Context, t domain.SupportTicket) (domain.SupportTicket, error) {
	return s.CreateSupportTicketThread(ctx, t, "")
}

// ListVendorSupportTickets returns support tickets submitted by a vendor.
func (s *Store) ListVendorSupportTickets(ctx context.Context, vendorID string) ([]domain.SupportTicket, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, vendor_id, user_id, subject, message, status, admin_reply, replied_by, replied_at, created_at, updated_at
		FROM support_tickets
		WHERE vendor_id=$1
		ORDER BY updated_at DESC
		LIMIT 50`, vendorID)
	if err != nil {
		return nil, wrapErr("ListVendorSupportTickets: select from support_tickets", err)
	}
	defer rows.Close()
	out := []domain.SupportTicket{}
	for rows.Next() {
		var t domain.SupportTicket
		if err := rows.Scan(
			&t.ID, &t.VendorID, &t.UserID, &t.Subject, &t.Message, &t.Status,
			&t.AdminReply, &t.RepliedBy, &t.RepliedAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, wrapErr("ListVendorSupportTickets: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AdminGrowthSeries returns daily or weekly growth time-series across users,
// vendors, claims, redemptions, bookings, and payment revenue. Weekly
// buckets start on Mondays (Sri Lanka time). The vendors table keeps no
// approval time, so approved vendors are counted in the bucket they signed
// up in (submitted_at).
func (s *Store) AdminGrowthSeries(ctx context.Context, granularity string, days int) ([]domain.AdminGrowthPoint, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	step := "1 day"
	trunc := "day"
	labelFmt := "Mon 2"
	// offsetDays is how far before the current bucket the first one starts.
	// It has to be a whole number of steps, or the generated buckets fall
	// between the date_trunc values they are joined to.
	offsetDays := days - 1
	if granularity == "weekly" {
		step = "1 week"
		trunc = "week"
		labelFmt = "Jan 2"
		if days < 56 {
			days = 84
		}
		weeks := (days + 6) / 7
		offsetDays = (weeks - 1) * 7
	}

	rows, err := s.Pool.Query(ctx, `
		WITH buckets AS (
			SELECT generate_series(
				date_trunc($1, now() AT TIME ZONE 'Asia/Colombo') - make_interval(days => $2::int),
				date_trunc($1, now() AT TIME ZONE 'Asia/Colombo'),
				$3::interval
			) AS b
		),
		-- The chart's first bucket as a moment in time: each count below
		-- reads only rows from then on, through the indexes in migration 213,
		-- instead of grouping every row ever written.
		lo AS (
			SELECT (date_trunc($1, now() AT TIME ZONE 'Asia/Colombo') - make_interval(days => $2::int)) AT TIME ZONE 'Asia/Colombo' AS t
		),
		u AS (
			SELECT date_trunc($1, created_at AT TIME ZONE 'Asia/Colombo') AS b, count(*)::int AS c
			FROM users WHERE created_at >= (SELECT t FROM lo) GROUP BY 1
		),
		au AS (
			SELECT date_trunc($1, created_at AT TIME ZONE 'Asia/Colombo') AS b, count(DISTINCT user_id)::int AS c
			FROM place_events WHERE user_id IS NOT NULL AND created_at >= (SELECT t FROM lo) GROUP BY 1
		),
		v AS (
			SELECT date_trunc($1, submitted_at AT TIME ZONE 'Asia/Colombo') AS b, count(*)::int AS c
			FROM vendors WHERE status='approved' AND submitted_at >= (SELECT t FROM lo) GROUP BY 1
		),
		cl AS (
			SELECT date_trunc($1, claimed_at AT TIME ZONE 'Asia/Colombo') AS b, count(*)::int AS c
			FROM claims WHERE claimed_at >= (SELECT t FROM lo) GROUP BY 1
		),
		rd AS (
			SELECT date_trunc($1, redeemed_at AT TIME ZONE 'Asia/Colombo') AS b, count(*)::int AS c
			FROM claims WHERE redeemed_at >= (SELECT t FROM lo) GROUP BY 1
		),
		bk AS (
			SELECT date_trunc($1, created_at AT TIME ZONE 'Asia/Colombo') AS b, count(*)::int AS c
			FROM bookings WHERE created_at >= (SELECT t FROM lo) GROUP BY 1
		),
		rev AS (
			SELECT date_trunc($1, created_at AT TIME ZONE 'Asia/Colombo') AS b, COALESCE(sum(amount_cents), 0)::bigint AS c
			FROM payment_transactions WHERE status='succeeded' AND created_at >= (SELECT t FROM lo) GROUP BY 1
		)
		SELECT buckets.b::date,
		       COALESCE(u.c, 0), COALESCE(au.c, 0), COALESCE(v.c, 0),
		       COALESCE(cl.c, 0), COALESCE(rd.c, 0), COALESCE(bk.c, 0), COALESCE(rev.c, 0)
		FROM buckets
		LEFT JOIN u ON u.b = buckets.b
		LEFT JOIN au ON au.b = buckets.b
		LEFT JOIN v ON v.b = buckets.b
		LEFT JOIN cl ON cl.b = buckets.b
		LEFT JOIN rd ON rd.b = buckets.b
		LEFT JOIN bk ON bk.b = buckets.b
		LEFT JOIN rev ON rev.b = buckets.b
		ORDER BY buckets.b ASC`,
		trunc, offsetDays, step)
	if err != nil {
		return nil, wrapErr("AdminGrowthSeries: query buckets", err)
	}
	defer rows.Close()
	out := []domain.AdminGrowthPoint{}
	for rows.Next() {
		var dt time.Time
		var pt domain.AdminGrowthPoint
		if err := rows.Scan(
			&dt, &pt.NewUsers, &pt.ActiveUsers, &pt.ApprovedVendors,
			&pt.Claims, &pt.Redemptions, &pt.Bookings, &pt.RevenueMinor,
		); err != nil {
			return nil, wrapErr("AdminGrowthSeries: read row", err)
		}
		pt.Bucket = dt.Format(labelFmt)
		out = append(out, pt)
	}
	return out, rows.Err()
}
