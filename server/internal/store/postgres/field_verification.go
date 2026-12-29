package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// VendorFieldCheck returns a vendor's field-check row, or a zero value with
// only VendorID set when staff haven't started one.
func (s *Store) VendorFieldCheck(ctx context.Context, vendorID string) (domain.VendorFieldCheck, error) {
	c := domain.VendorFieldCheck{VendorID: vendorID}
	var method *string
	var updatedAt time.Time
	err := s.Pool.QueryRow(ctx, `
		SELECT method, notes, confirmed_spend_lkr, COALESCE(spend_confirmed_by, ''), spend_confirmed_at,
		       COALESCE(completed_by, ''), completed_at, updated_by, updated_at
		FROM vendor_field_checks WHERE vendor_id = $1`, vendorID).Scan(
		&method, &c.Notes, &c.ConfirmedSpendLKR, &c.SpendConfirmedBy, &c.SpendConfirmedAt,
		&c.CompletedBy, &c.CompletedAt, &c.UpdatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, wrapErr("VendorFieldCheck: select from vendor_field_checks", err)
	}
	if method != nil {
		c.Method = domain.FieldCheckMethod(*method)
	}
	c.UpdatedAt = &updatedAt
	return c, nil
}

// VendorFieldCheckUpdate is a partial change to a vendor's field check. Nil
// fields are left as stored.
type VendorFieldCheckUpdate struct {
	Method *domain.FieldCheckMethod
	Notes  *string
	// ConfirmedSpendLKR set to a pointer to 0 clears the confirmed spend.
	ConfirmedSpendLKR *int
	Facts             map[string]bool // fact ID → verified
	Photos            map[string]bool // media ID → approved
}

// UpdateVendorFieldCheck applies u for vendor vendorID as staff member by,
// in one transaction.
func (s *Store) UpdateVendorFieldCheck(ctx context.Context, vendorID, by string, u VendorFieldCheckUpdate) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("UpdateVendorFieldCheck: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vendors WHERE id = $1)`, vendorID).Scan(&exists); err != nil {
		return wrapErr("UpdateVendorFieldCheck: select", err)
	}
	if !exists {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO vendor_field_checks (vendor_id, updated_by) VALUES ($1, $2)
		ON CONFLICT (vendor_id) DO UPDATE SET updated_by = EXCLUDED.updated_by, updated_at = now()`,
		vendorID, by); err != nil {
		return wrapErr("UpdateVendorFieldCheck: insert into vendor_field_checks", err)
	}
	if u.Method != nil {
		var m *string
		if *u.Method != "" {
			v := string(*u.Method)
			m = &v
		}
		if _, err := tx.Exec(ctx, `UPDATE vendor_field_checks SET method = $2 WHERE vendor_id = $1`, vendorID, m); err != nil {
			return wrapErr("UpdateVendorFieldCheck: update vendor_field_checks", err)
		}
	}
	if u.Notes != nil {
		if _, err := tx.Exec(ctx, `UPDATE vendor_field_checks SET notes = $2 WHERE vendor_id = $1`, vendorID, *u.Notes); err != nil {
			return wrapErr("UpdateVendorFieldCheck: update vendor_field_checks", err)
		}
	}
	if u.ConfirmedSpendLKR != nil {
		if *u.ConfirmedSpendLKR <= 0 {
			_, err = tx.Exec(ctx, `UPDATE vendor_field_checks
				SET confirmed_spend_lkr = NULL, spend_confirmed_by = NULL, spend_confirmed_at = NULL
				WHERE vendor_id = $1`, vendorID)
		} else {
			_, err = tx.Exec(ctx, `UPDATE vendor_field_checks
				SET confirmed_spend_lkr = $2, spend_confirmed_by = $3, spend_confirmed_at = now()
				WHERE vendor_id = $1`, vendorID, *u.ConfirmedSpendLKR, by)
		}
		if err != nil {
			return err
		}
	}
	for id, verified := range u.Facts {
		if _, err := tx.Exec(ctx, `
			INSERT INTO vendor_fact_checks (vendor_id, fact_id, verified, verified_by, verified_at)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (vendor_id, fact_id) DO UPDATE
			SET verified = EXCLUDED.verified, verified_by = EXCLUDED.verified_by, verified_at = now()`,
			vendorID, id, verified, by); err != nil {
			return wrapErr("UpdateVendorFieldCheck: insert into vendor_fact_checks", err)
		}
	}
	for id, approved := range u.Photos {
		tag, err := tx.Exec(ctx, `
			INSERT INTO vendor_photo_checks (vendor_id, media_id, approved, checked_by, checked_at)
			SELECT $1, m.id, $3, $4, now() FROM media m
			WHERE m.id = $2 AND m.owner_type = 'vendor' AND m.owner_id = $1
			ON CONFLICT (vendor_id, media_id) DO UPDATE
			SET approved = EXCLUDED.approved, checked_by = EXCLUDED.checked_by, checked_at = now()`,
			vendorID, id, approved, by)
		if err != nil {
			return wrapErr("UpdateVendorFieldCheck: insert into vendor_photo_checks", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
	}
	return wrapErr("UpdateVendorFieldCheck: commit", tx.Commit(ctx))
}

// SetVendorFieldCheckComplete marks the check finished (done=true) or
// reopens it. Finishing also stamps verifiedBy/verifiedAt on the vendor's
// profile.factVerification, which only staff may set (see
// sanitizeFactVerification); reopening clears them. Only those two keys
// are touched, so a vendor's concurrent profile save is not lost.
func (s *Store) SetVendorFieldCheckComplete(ctx context.Context, vendorID, by string, done bool) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetVendorFieldCheckComplete: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if done {
		_, err = tx.Exec(ctx, `
			INSERT INTO vendor_field_checks (vendor_id, completed_by, completed_at, updated_by)
			VALUES ($1, $2, now(), $2)
			ON CONFLICT (vendor_id) DO UPDATE
			SET completed_by = EXCLUDED.completed_by, completed_at = now(),
			    updated_by = EXCLUDED.updated_by, updated_at = now()`, vendorID, by)
		if err != nil {
			return wrapErr("SetVendorFieldCheckComplete: insert into vendor_field_checks", err)
		}
		_, err = tx.Exec(ctx, `
			UPDATE vendors SET profile = jsonb_set(
				COALESCE(profile, '{}'::jsonb), '{factVerification}',
				COALESCE(profile->'factVerification', '{}'::jsonb)
					|| jsonb_build_object('verifiedBy', $2::text,
					                      'verifiedAt', to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')),
				true)
			WHERE id = $1`, vendorID, by)
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE vendor_field_checks
			SET completed_by = NULL, completed_at = NULL, updated_by = $2, updated_at = now()
			WHERE vendor_id = $1`, vendorID, by)
		if err != nil {
			return wrapErr("SetVendorFieldCheckComplete: update vendor_field_checks", err)
		}
		_, err = tx.Exec(ctx, `
			UPDATE vendors SET profile = jsonb_set(profile, '{factVerification}',
				(profile->'factVerification') - 'verifiedBy' - 'verifiedAt')
			WHERE id = $1 AND jsonb_typeof(profile->'factVerification') = 'object'`, vendorID)
	}
	if err != nil {
		return err
	}
	return wrapErr("SetVendorFieldCheckComplete: commit", tx.Commit(ctx))
}

// VendorFactChecks lists staff's fact decisions for a vendor.
func (s *Store) VendorFactChecks(ctx context.Context, vendorID string) ([]domain.VendorFactCheck, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT fact_id, verified, verified_by, verified_at FROM vendor_fact_checks
		WHERE vendor_id = $1 ORDER BY fact_id`, vendorID)
	if err != nil {
		return nil, wrapErr("VendorFactChecks: select from vendor_fact_checks", err)
	}
	defer rows.Close()
	out := []domain.VendorFactCheck{}
	for rows.Next() {
		var f domain.VendorFactCheck
		if err := rows.Scan(&f.FactID, &f.Verified, &f.VerifiedBy, &f.VerifiedAt); err != nil {
			return nil, wrapErr("VendorFactChecks: read row", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// VendorPhotoChecks lists staff's photo decisions for a vendor.
func (s *Store) VendorPhotoChecks(ctx context.Context, vendorID string) ([]domain.VendorPhotoCheck, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT media_id, approved, checked_by, checked_at FROM vendor_photo_checks
		WHERE vendor_id = $1 ORDER BY media_id`, vendorID)
	if err != nil {
		return nil, wrapErr("VendorPhotoChecks: select from vendor_photo_checks", err)
	}
	defer rows.Close()
	out := []domain.VendorPhotoCheck{}
	for rows.Next() {
		var p domain.VendorPhotoCheck
		if err := rows.Scan(&p.MediaID, &p.Approved, &p.CheckedBy, &p.CheckedAt); err != nil {
			return nil, wrapErr("VendorPhotoChecks: read row", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// VerifiedFactIDsByVendor returns, for each vendor in ids, the fact IDs
// staff marked verified. Facts the vendor no longer claims are filtered out
// by the caller (see Server.VerifiedFactIDs). Vendors with none are absent.
func (s *Store) VerifiedFactIDsByVendor(ctx context.Context, ids []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT vendor_id, fact_id FROM vendor_fact_checks
		WHERE vendor_id = ANY($1) AND verified
		ORDER BY vendor_id, fact_id`, ids)
	if err != nil {
		return nil, wrapErr("VerifiedFactIDsByVendor: select from vendor_fact_checks", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v, f string
		if err := rows.Scan(&v, &f); err != nil {
			return nil, wrapErr("VerifiedFactIDsByVendor: read row", err)
		}
		out[v] = append(out[v], f)
	}
	return out, rows.Err()
}

// FieldVerifiedVendorIDs returns which of ids have a completed field check.
func (s *Store) FieldVerifiedVendorIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT vendor_id FROM vendor_field_checks
		WHERE vendor_id = ANY($1) AND completed_at IS NOT NULL`, ids)
	if err != nil {
		return nil, wrapErr("FieldVerifiedVendorIDs: select from vendor_field_checks", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, wrapErr("FieldVerifiedVendorIDs: read row", err)
		}
		out[v] = true
	}
	return out, rows.Err()
}
