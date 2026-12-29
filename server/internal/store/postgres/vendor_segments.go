package postgres

import (
	"context"

	"github.com/spotto/server/internal/domain"
)

// GetVendorSegments lists every segment (hidden ones too), in sort order.
func (s *Store) GetVendorSegments(ctx context.Context) ([]domain.VendorSegmentInfo, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, label, pin_tone, sort_order, onboardable, active
		FROM vendor_segments
		ORDER BY sort_order, label`)
	if err != nil {
		return nil, wrapErr("GetVendorSegments: select from vendor_segments", err)
	}
	defer rows.Close()
	out := []domain.VendorSegmentInfo{}
	for rows.Next() {
		var sg domain.VendorSegmentInfo
		if err := rows.Scan(&sg.ID, &sg.Label, &sg.PinTone, &sg.Sort, &sg.Onboardable, &sg.Active); err != nil {
			return nil, wrapErr("GetVendorSegments: read row", err)
		}
		out = append(out, sg)
	}
	return out, rows.Err()
}

// CreateVendorSegment inserts a segment; a duplicate id is a unique-violation error.
func (s *Store) CreateVendorSegment(ctx context.Context, sg domain.VendorSegmentInfo) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_segments (id, label, pin_tone, sort_order, onboardable, active)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		string(sg.ID), sg.Label, sg.PinTone, sg.Sort, sg.Onboardable, sg.Active)
	return wrapErr("CreateVendorSegment: insert into vendor_segments", err)
}

// UpdateVendorSegment changes a segment's label, pin tone, sort and switches.
func (s *Store) UpdateVendorSegment(ctx context.Context, sg domain.VendorSegmentInfo) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vendor_segments
		SET label = $2, pin_tone = $3, sort_order = $4, onboardable = $5, active = $6, updated_at = now()
		WHERE id = $1`,
		string(sg.ID), sg.Label, sg.PinTone, sg.Sort, sg.Onboardable, sg.Active)
	if err != nil {
		return wrapErr("UpdateVendorSegment: update vendor_segments", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetReviewDimensions lists the review sub-rating questions, in sort order.
func (s *Store) GetReviewDimensions(ctx context.Context) ([]domain.ReviewDimension, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, label, icon, sort_order, active
		FROM review_dimensions
		ORDER BY sort_order, label`)
	if err != nil {
		return nil, wrapErr("GetReviewDimensions: select from review_dimensions", err)
	}
	defer rows.Close()
	out := []domain.ReviewDimension{}
	for rows.Next() {
		var d domain.ReviewDimension
		if err := rows.Scan(&d.ID, &d.Label, &d.Icon, &d.Sort, &d.Active); err != nil {
			return nil, wrapErr("GetReviewDimensions: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// textArray is v as a never-NULL text array.
func textArray(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
