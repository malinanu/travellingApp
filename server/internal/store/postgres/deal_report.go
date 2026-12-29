package postgres

import (
	"context"
	"time"
)

// Deals 7/8: the monthly deals report. The three numbers come from
// DealMonthNumbers (deal_numbers.go, shared with the vendor's offer stats
// and admin); this file adds the breakdowns and the once-a-month record.

// DealReportBreakdown is a month's staff-scanned visits (of coupons claimed
// in the month, as DealMonthNumbers counts them) by hour of day and day of
// the week of the scan, and the customers behind them.
type DealReportBreakdown struct {
	Hours    [24]int
	Weekdays [7]int // Monday first
	// NewCustomers had no scanned visit at the vendor before the month;
	// ReturningCustomers did.
	NewCustomers, ReturningCustomers int
}

// VendorDealReportBreakdown reads vendorID's breakdown for coupons claimed
// in [from, to). Sri Lanka time.
func (s *Store) VendorDealReportBreakdown(ctx context.Context, vendorID string, from, to time.Time) (DealReportBreakdown, error) {
	var b DealReportBreakdown
	rows, err := s.Pool.Query(ctx, `
		SELECT extract(hour FROM redeemed_at AT TIME ZONE 'Asia/Colombo')::int,
		       extract(isodow FROM redeemed_at AT TIME ZONE 'Asia/Colombo')::int,
		       count(*)
		FROM claims
		WHERE vendor_id = $1 AND status = 'redeemed' AND redeemed_at IS NOT NULL
		  AND claimed_at >= $2 AND claimed_at < $3
		GROUP BY 1, 2`, vendorID, from, to)
	if err != nil {
		return b, wrapErr("VendorDealReportBreakdown: select from claims", err)
	}
	for rows.Next() {
		var h, d, n int
		if err := rows.Scan(&h, &d, &n); err != nil {
			rows.Close()
			return b, wrapErr("VendorDealReportBreakdown: read row", err)
		}
		if h >= 0 && h < 24 && d >= 1 && d <= 7 {
			b.Hours[h] += n
			b.Weekdays[d-1] += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return b, wrapErr("VendorDealReportBreakdown: read rows", err)
	}
	err = s.Pool.QueryRow(ctx, `
		WITH visitors AS (
			SELECT DISTINCT traveller_id FROM claims
			WHERE vendor_id = $1 AND status = 'redeemed' AND traveller_id <> ''
			  AND claimed_at >= $2 AND claimed_at < $3
		)
		SELECT count(*) FILTER (WHERE NOT EXISTS (
		           SELECT 1 FROM claims p WHERE p.vendor_id = $1 AND p.traveller_id = v.traveller_id
		             AND p.status = 'redeemed' AND p.redeemed_at < $2)),
		       count(*) FILTER (WHERE EXISTS (
		           SELECT 1 FROM claims p WHERE p.vendor_id = $1 AND p.traveller_id = v.traveller_id
		             AND p.status = 'redeemed' AND p.redeemed_at < $2))
		FROM visitors v`, vendorID, from, to).Scan(&b.NewCustomers, &b.ReturningCustomers)
	return b, wrapErr("VendorDealReportBreakdown: query visitors", err)
}

// DealReportVendorIDs lists approved vendors with a coupon claimed in
// [from, to): the only ones a monthly deals report can say anything to.
func (s *Store) DealReportVendorIDs(ctx context.Context, from, to time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT c.vendor_id FROM claims c
		JOIN vendors v ON v.id = c.vendor_id AND v.status = 'approved'
		WHERE c.status <> 'void' AND c.claimed_at >= $1 AND c.claimed_at < $2
		ORDER BY 1`, from, to)
	if err != nil {
		return nil, wrapErr("DealReportVendorIDs: select from claims", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("DealReportVendorIDs: read row", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ClaimVendorDealReport records that vendorID's report for month (its
// first day) is going out; false when it already went.
func (s *Store) ClaimVendorDealReport(ctx context.Context, vendorID string, month time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO vendor_deal_report_sends (vendor_id, month)
		VALUES ($1, $2::date) ON CONFLICT DO NOTHING`, vendorID, month.Format("2006-01-02"))
	if err != nil {
		return false, wrapErr("ClaimVendorDealReport: insert into vendor_deal_report_sends", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ReleaseVendorDealReport undoes a claim when the send failed, so the next
// pass retries.
func (s *Store) ReleaseVendorDealReport(ctx context.Context, vendorID string, month time.Time) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM vendor_deal_report_sends WHERE vendor_id = $1 AND month = $2::date`,
		vendorID, month.Format("2006-01-02"))
	return wrapErr("ReleaseVendorDealReport: delete from vendor_deal_report_sends", err)
}

// HasPublishedDeal reports whether vendorID has ever put a deal out (any
// offer that isn't a draft).
func (s *Store) HasPublishedDeal(ctx context.Context, vendorID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM offers WHERE vendor_id = $1 AND status <> 'draft')`, vendorID).Scan(&ok)
	return ok, wrapErr("HasPublishedDeal: select", err)
}
