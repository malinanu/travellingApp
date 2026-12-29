package postgres

import (
	"context"
	"time"

	"github.com/spotto/server/internal/domain"
)

// DealNumbersFilter picks the coupons for DealMonthNumbers: claimed in
// [From, To), of one vendor (VendorID) or of every vendor (empty).
type DealNumbersFilter struct {
	VendorID string
	From, To time.Time
}

// DealMonthNumbers is the one query behind every deal number (Deals 5/8:
// the vendor's offer stats and the admin's view of every vendor; Deals 7/8:
// the monthly report): per vendor, deal and month (Sri Lanka time) of
// claiming, the coupons claimed, those the customer said they used, and
// those staff scanned. Voided coupons count nowhere. Coupons with no deal
// (older place-level codes) are under OfferID "". Ordered by vendor, month,
// then deal title.
func (s *Store) DealMonthNumbers(ctx context.Context, f DealNumbersFilter) ([]domain.DealMonthNumbers, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT c.vendor_id, COALESCE(c.offer_id, ''),
		       COALESCE(NULLIF(max(o.title), ''), NULLIF(max(c.offer_label), ''), ''),
		       to_char(c.claimed_at AT TIME ZONE 'Asia/Colombo', 'YYYY-MM') AS month,
		       count(*),
		       count(*) FILTER (WHERE c.confirmed_by_customer),
		       count(*) FILTER (WHERE c.status = 'redeemed')
		FROM claims c
		LEFT JOIN offers o ON o.id = c.offer_id
		WHERE c.vendor_id IS NOT NULL AND c.status <> 'void'
		  AND ($1 = '' OR c.vendor_id = $1)
		  AND c.claimed_at >= $2 AND c.claimed_at < $3
		GROUP BY c.vendor_id, COALESCE(c.offer_id, ''), month
		ORDER BY c.vendor_id, month, 3`, f.VendorID, f.From, f.To)
	if err != nil {
		return nil, wrapErr("DealMonthNumbers: select from claims", err)
	}
	defer rows.Close()
	var out []domain.DealMonthNumbers
	for rows.Next() {
		var n domain.DealMonthNumbers
		if err := rows.Scan(&n.VendorID, &n.OfferID, &n.OfferTitle, &n.Month,
			&n.Claimed, &n.CustomerConfirmed, &n.StaffScanned); err != nil {
			return nil, wrapErr("DealMonthNumbers: read row", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
