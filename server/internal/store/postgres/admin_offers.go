package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/spotto/server/internal/domain"
)

// ListAdminOffers lists offers across all vendors for the admin monitor queue,
// optionally filtered by status ('live', 'ending', 'draft', 'ended') and search query q.
func (s *Store) ListAdminOffers(ctx context.Context, status, q string) ([]domain.AdminOffer, map[string]int, error) {
	counts := map[string]int{}
	cRows, err := s.Pool.Query(ctx, `SELECT status, COUNT(*) FROM offers GROUP BY status`)
	if err != nil {
		return nil, nil, wrapErr("ListAdminOffers: select from offers", err)
	}
	for cRows.Next() {
		var st string
		var n int
		if err := cRows.Scan(&st, &n); err != nil {
			cRows.Close()
			return nil, nil, wrapErr("ListAdminOffers: read row", err)
		}
		counts[st] = n
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return nil, nil, wrapErr("ListAdminOffers: read rows", err)
	}

	var where []string
	var args []any
	if st := strings.TrimSpace(status); st != "" && st != "all" {
		args = append(args, st)
		where = append(where, fmt.Sprintf("o.status = $%d", len(args)))
	}
	if query := strings.TrimSpace(q); query != "" {
		args = append(args, "%"+query+"%")
		where = append(where, fmt.Sprintf("(o.title ILIKE $%d OR v.name ILIKE $%d)", len(args), len(args)))
	}

	sql := `SELECT o.id, o.vendor_id, o.title, o.type, o.value, o.status, o.start_at, o.end_at,
		       o.starts_at, o.ends_at, o.terms, o.category, o.reservation_required,
		       o.lim, o.views, o.updated_at,
		       v.name, v.category, COALESCE(NULLIF(rg.name, ''), v.region_id, ''), v.status
		FROM offers o
		JOIN vendors v ON v.id = o.vendor_id
		LEFT JOIN regions rg ON rg.id = v.region_id`
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY o.updated_at DESC, o.id DESC LIMIT 200"

	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, wrapErr("ListAdminOffers: query", err)
	}
	defer rows.Close()

	out := []domain.AdminOffer{}
	ids := []string{}
	for rows.Next() {
		var row domain.AdminOffer
		if err := rows.Scan(
			&row.ID, &row.VendorID, &row.Title, &row.Type, &row.Value, &row.Status,
			&row.StartAt, &row.EndAt, &row.StartsAt, &row.EndsAt, &row.Terms, &row.Category, &row.ReservationRequired,
			&row.Limit, &row.Views, &row.UpdatedAt,
			&row.VendorName, &row.VendorCategory, &row.VendorRegion, &row.VendorStatus,
		); err != nil {
			return nil, nil, wrapErr("ListAdminOffers: read row", err)
		}
		out = append(out, row)
		ids = append(ids, row.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, wrapErr("ListAdminOffers: read rows", err)
	}
	if len(ids) > 0 {
		claimCounts, err := s.ClaimCountsByOfferIDs(ctx, ids)
		if err != nil {
			return nil, nil, err
		}
		for i := range out {
			c := claimCounts[out[i].ID]
			out[i].Claimed, out[i].Redeemed = c.Claimed, c.Redeemed
		}
	}
	return out, counts, nil
}
