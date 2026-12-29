package postgres

import "context"

// ApprovedVendorIDsWithoutPlace lists approved businesses that have a
// location but no spot on the map, oldest first, at most limit of them.
// A business approved before the approval step made its spot stayed off
// the map until it added a deal or saved its profile.
func (s *Store) ApprovedVendorIDsWithoutPlace(ctx context.Context, limit int) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT v.id FROM vendors v
		WHERE v.status = 'approved'
		  AND NOT (v.lat = 0 AND v.lng = 0)
		  AND NOT EXISTS (SELECT 1 FROM places p WHERE p.vendor_id = v.id)
		ORDER BY v.submitted_at, v.id
		LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("ApprovedVendorIDsWithoutPlace: select from vendors", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("ApprovedVendorIDsWithoutPlace: read row", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
