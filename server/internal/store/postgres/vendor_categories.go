package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/spotto/server/internal/domain"
)

// GetVendorCategories retrieves all vendor categories, ordered by their
// segment's sort, then their own sort, then label. Each carries its
// segment's label and sort (empty/0 for a segment vendor_segments lacks).
func (s *Store) GetVendorCategories(ctx context.Context) ([]domain.VendorCategory, error) {
	const q = `
		SELECT c.id, c.label, c.segment, c.icon, c.relevant_vibe_dimensions, c.booking_type, c.allowed_booking_types,
		       c.review_dimensions, c.sort_order, c.active, COALESCE(sg.label, ''), COALESCE(sg.sort_order, 0), NOT COALESCE(sg.active, TRUE)
		FROM vendor_categories c
		LEFT JOIN vendor_segments sg ON sg.id = c.segment
		ORDER BY COALESCE(sg.sort_order, 1000), c.segment, c.sort_order, c.label
	`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, wrapErr("GetVendorCategories: query", err)
	}
	defer rows.Close()

	var categories []domain.VendorCategory
	for rows.Next() {
		var c domain.VendorCategory
		var bookingType *string
		var allowed []string
		var active bool
		if err := rows.Scan(&c.ID, &c.Label, &c.Segment, &c.Icon, &c.RelevantVibeDimensions, &bookingType, &allowed,
			&c.ReviewDimensions, &c.Sort, &active, &c.SegmentLabel, &c.SegmentSort, &c.SegmentHidden); err != nil {
			return nil, wrapErr("GetVendorCategories: read row", err)
		}
		c.Inactive = !active
		if c.ReviewDimensions == nil {
			c.ReviewDimensions = []string{}
		}
		for _, a := range allowed {
			c.AllowedBookingTypes = append(c.AllowedBookingTypes, domain.BookingType(a))
		}
		if bookingType != nil {
			c.BookingType = domain.BookingType(*bookingType)
		}
		categories = append(categories, c)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("GetVendorCategories: read rows", err)
	}
	return categories, nil
}

// CreateVendorCategory inserts a new category.
func (s *Store) CreateVendorCategory(ctx context.Context, c domain.VendorCategory) error {
	const q = `
		INSERT INTO vendor_categories (id, label, segment, icon, relevant_vibe_dimensions, booking_type, allowed_booking_types,
		                               review_dimensions, sort_order, active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`
	var bt *string
	if c.BookingType != "" {
		s := string(c.BookingType)
		bt = &s
	}
	review := c.ReviewDimensions // nil (not sent) -> default questions; empty -> none
	if review == nil {
		review = domain.DefaultReviewDimensions
	}
	_, err := s.Pool.Exec(ctx, q, c.ID, c.Label, string(c.Segment), c.Icon, c.RelevantVibeDimensions, bt, allowedTypesArg(c),
		review, c.Sort, !c.Inactive)
	return wrapErr("CreateVendorCategory: exec", err)
}

// EnsureVendorCategories inserts any of cats that don't exist yet and leaves
// existing rows untouched, so an admin's label/icon edits survive restarts.
// A seed category with no review questions gets the column default
// (domain.DefaultReviewDimensions).
// Run on API startup so a database that never had the full taxonomy seeded
// (only the legacy migration rows) still gets every category.
func (s *Store) EnsureVendorCategories(ctx context.Context, cats []domain.VendorCategory) (int, error) {
	const q = `
		INSERT INTO vendor_categories (id, label, segment, icon, relevant_vibe_dimensions, booking_type, allowed_booking_types,
		                               review_dimensions)
		VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8::text[], $9::text[]))
		ON CONFLICT (id) DO NOTHING
	`
	added := 0
	for _, c := range cats {
		var bt *string
		if c.BookingType != "" {
			b := string(c.BookingType)
			bt = &b
		}
		var review []string // nil -> NULL -> default list
		if len(c.ReviewDimensions) > 0 {
			review = c.ReviewDimensions
		}
		tag, err := s.Pool.Exec(ctx, q, c.ID, c.Label, string(c.Segment), c.Icon, c.RelevantVibeDimensions, bt, allowedTypesArg(c),
			review, domain.DefaultReviewDimensions)
		if err != nil {
			return added, wrapErr("EnsureVendorCategories: exec", err)
		}
		added += int(tag.RowsAffected())
	}
	return added, nil
}

// UpdateVendorCategoryRecord updates an existing category.
func (s *Store) UpdateVendorCategoryRecord(ctx context.Context, c domain.VendorCategory) error {
	const q = `
		UPDATE vendor_categories
		SET label = $2, segment = $3, icon = $4, relevant_vibe_dimensions = $5, booking_type = $6, allowed_booking_types = $7,
		    review_dimensions = $8, sort_order = $9, active = $10, updated_at = NOW()
		WHERE id = $1
	`
	var bt *string
	if c.BookingType != "" {
		s := string(c.BookingType)
		bt = &s
	}
	cmd, err := s.Pool.Exec(ctx, q, c.ID, c.Label, string(c.Segment), c.Icon, c.RelevantVibeDimensions, bt, allowedTypesArg(c),
		textArray(c.ReviewDimensions), c.Sort, !c.Inactive)
	if err != nil {
		return wrapErr("UpdateVendorCategoryRecord: exec", err)
	}
	if cmd.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteVendorCategory removes a category. It will fail if in use due to FK constraints.
func (s *Store) DeleteVendorCategory(ctx context.Context, id string) error {
	const q = `DELETE FROM vendor_categories WHERE id = $1`
	cmd, err := s.Pool.Exec(ctx, q, id)
	if err != nil {
		return wrapErr("DeleteVendorCategory: exec", err)
	}
	if cmd.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DropImportedVendorNameSuffix renames businesses the Sri Lanka importer
// called "<place name> Vendor" back to their place's name. Only an exact
// match is touched, so a business genuinely named "... Vendor" stays. Safe
// to run on every start: once renamed nothing matches.
func (s *Store) DropImportedVendorNameSuffix(ctx context.Context) (int, error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vendors v SET name = p.name
		FROM places p
		WHERE p.vendor_id = v.id AND p.name <> '' AND v.name = p.name || ' Vendor'`)
	if err != nil {
		return 0, wrapErr("DropImportedVendorNameSuffix: update vendors", err)
	}
	return int(tag.RowsAffected()), nil
}

// RecategorizeUncategorizedVendors gives every business still filed under
// the catch-all "uncategorized" category (migration 032 put every empty
// category there — mostly places from an early import) its real category,
// worked out from its map place: the place's own categoryId when that's a
// known category, else its type and tags (domain.CategoryForPlaceData, as
// the importer does today). The place's categoryId and pin colour are
// brought in line too. Businesses without a place are left alone. Safe to
// run on every start: once they're fixed nothing matches. Needs the
// category cache loaded (domain.InitVendorCategories).
func (s *Store) RecategorizeUncategorizedVendors(ctx context.Context) (int, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT ON (v.id) v.id, v.category, p.id, p.data
		FROM vendors v JOIN places p ON p.vendor_id = v.id
		WHERE v.category IN ('uncategorized', 'general', '')
		ORDER BY v.id, p.id`)
	if err != nil {
		return 0, wrapErr("RecategorizeUncategorizedVendors: select from vendors", err)
	}
	type pending struct {
		vendorID, oldCategory, placeID string
		data                           []byte
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.vendorID, &p.oldCategory, &p.placeID, &p.data); err != nil {
			rows.Close()
			return 0, wrapErr("RecategorizeUncategorizedVendors: read row", err)
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, wrapErr("RecategorizeUncategorizedVendors: read rows", err)
	}

	fixed := 0
	for _, p := range todo {
		var data map[string]any
		if err := json.Unmarshal(p.data, &data); err != nil || data == nil {
			data = map[string]any{}
		}
		id, _ := data["categoryId"].(string)
		cat, ok := domain.CategoryByID(id)
		if !ok || cat.ID == "uncategorized" || cat.ID == "general" {
			if cat, ok = domain.CategoryByID(domain.CategoryForPlaceData(data)); !ok {
				continue
			}
		}
		data["categoryId"] = cat.ID
		data["color"] = domain.PinColorForSegment(cat.Segment)
		b, err := json.Marshal(data)
		if err != nil {
			return fixed, wrapErr("RecategorizeUncategorizedVendors: encode json", err)
		}
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			return fixed, wrapErr("RecategorizeUncategorizedVendors: begin transaction", err)
		}
		tag, err := tx.Exec(ctx, `UPDATE vendors SET category=$2 WHERE id=$1 AND category=$3`, p.vendorID, cat.ID, p.oldCategory)
		if err == nil && tag.RowsAffected() == 1 {
			_, err = tx.Exec(ctx, `UPDATE places SET data=$2 WHERE id=$1`, p.placeID, b)
		}
		if err != nil {
			tx.Rollback(ctx)
			return fixed, wrapErr(fmt.Sprintf("RecategorizeUncategorizedVendors: update vendor %s / place %s", p.vendorID, p.placeID), err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fixed, wrapErr("RecategorizeUncategorizedVendors: commit", err)
		}
		if tag.RowsAffected() == 1 {
			fixed++
		}
	}
	return fixed, nil
}

// Point is a lat/lng with a weight: one business, or one place's count of
// traveller actions.
type Point struct {
	Lat, Lng float64
	Weight   int
}

func collectPoints(ctx context.Context, s *Store, sql string, args ...any) ([]Point, error) {
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapErr("collectPoints: query", err)
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.Lat, &p.Lng, &p.Weight); err != nil {
			return nil, wrapErr("collectPoints: read row", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// allowedTypesArg is c's allowed booking types as a text array, always
// including its main BookingType.
func allowedTypesArg(c domain.VendorCategory) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(t domain.BookingType) {
		if t != "" && !seen[string(t)] {
			seen[string(t)] = true
			out = append(out, string(t))
		}
	}
	add(c.BookingType)
	for _, t := range c.AllowedBookingTypes {
		add(t)
	}
	return out
}
