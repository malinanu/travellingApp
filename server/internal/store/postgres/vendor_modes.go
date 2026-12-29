package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/vendormodes"
)

// ErrModeOrderMismatch means a reorder list doesn't name each of the
// vendor's modes exactly once (usually a stale page).
var ErrModeOrderMismatch = errors.New("the order doesn't match the current modes")

const vendorModeCols = `id, vendor_id, name, days, to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI'),
	occasions, company, energy, style, crowd, vibe_tags, mode_facts, spend_per_person_lkr, budget_tier,
	position, created_at, updated_at`

func scanVendorMode(row pgx.Row) (domain.VendorMode, error) {
	var m domain.VendorMode
	var energy, style, crowd, tier, pos int16
	err := row.Scan(&m.ID, &m.VendorID, &m.Name, &m.Days, &m.Start, &m.End,
		&m.Occasions, &m.Company, &energy, &style, &crowd, &m.VibeTags, &m.ModeFacts,
		&m.SpendPerPersonLKR, &tier, &pos, &m.CreatedAt, &m.UpdatedAt)
	m.Energy, m.Style, m.Crowd, m.BudgetTier, m.Position = int(energy), int(style), int(crowd), int(tier), int(pos)
	for _, p := range []*[]string{&m.Days, &m.Occasions, &m.Company, &m.VibeTags, &m.ModeFacts} {
		if *p == nil {
			*p = []string{}
		}
	}
	return m, err
}

func collectVendorModes(rows pgx.Rows) ([]domain.VendorMode, error) {
	defer rows.Close()
	out := []domain.VendorMode{}
	for rows.Next() {
		m, err := scanVendorMode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// VendorModes returns a vendor's modes in their display order.
func (s *Store) VendorModes(ctx context.Context, vendorID string) ([]domain.VendorMode, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorModeCols+` FROM vendor_modes
		WHERE vendor_id=$1 ORDER BY position, created_at, id`, vendorID)
	if err != nil {
		return nil, wrapErr("VendorModes: query", err)
	}
	return collectVendorModes(rows)
}

// VendorModesFor returns the modes of several vendors, keyed by vendor ID,
// each list in display order.
func (s *Store) VendorModesFor(ctx context.Context, vendorIDs []string) (map[string][]domain.VendorMode, error) {
	out := map[string][]domain.VendorMode{}
	if len(vendorIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorModeCols+` FROM vendor_modes
		WHERE vendor_id = ANY($1) ORDER BY vendor_id, position, created_at, id`, vendorIDs)
	if err != nil {
		return nil, wrapErr("VendorModesFor: query", err)
	}
	modes, err := collectVendorModes(rows)
	if err != nil {
		return nil, err
	}
	for _, m := range modes {
		out[m.VendorID] = append(out[m.VendorID], m)
	}
	return out, nil
}

// ActiveModesAt returns, for each vendor that has one, the complete mode
// that is on at t (Sri Lanka time; midnight-crossing windows count for the
// day they start). This is what matching stage 1 calls. Vendors with no
// modes, or none on at t, are absent from the map; the caller decides how
// to fall back for them.
func (s *Store) ActiveModesAt(ctx context.Context, vendorIDs []string, t time.Time) (map[string]domain.VendorMode, error) {
	all, err := s.VendorModesFor(ctx, vendorIDs)
	if err != nil {
		return nil, err
	}
	out := map[string]domain.VendorMode{}
	for vid, modes := range all {
		if m, ok := vendormodes.ActiveMode(modes, t); ok {
			out[vid] = m
		}
	}
	return out, nil
}

// vendorModesLock serialises mode writes for one vendor inside tx, so two
// saves can't both pass the overlap and 1-to-3 checks.
func vendorModesLock(ctx context.Context, tx pgx.Tx, vendorID string) error {
	var id string
	return wrapErr("vendorModesLock: select from vendors", tx.QueryRow(ctx, `SELECT id FROM vendors WHERE id=$1 FOR UPDATE`, vendorID).Scan(&id))
}

func modesInTx(ctx context.Context, tx pgx.Tx, vendorID string) ([]domain.VendorMode, error) {
	rows, err := tx.Query(ctx, `SELECT `+vendorModeCols+` FROM vendor_modes
		WHERE vendor_id=$1 ORDER BY position, created_at, id`, vendorID)
	if err != nil {
		return nil, wrapErr("modesInTx: query", err)
	}
	return collectVendorModes(rows)
}

const insertVendorMode = `INSERT INTO vendor_modes (id, vendor_id, name, days, start_time, end_time,
	occasions, company, energy, style, crowd, vibe_tags, mode_facts, spend_per_person_lkr, budget_tier, position)
	VALUES ($1,$2,$3,$4,$5::time,$6::time,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`

func insertMode(ctx context.Context, tx pgx.Tx, m domain.VendorMode) error {
	_, err := tx.Exec(ctx, insertVendorMode, m.ID, m.VendorID, m.Name, m.Days, m.Start, m.End,
		m.Occasions, m.Company, m.Energy, m.Style, m.Crowd, m.VibeTags, m.ModeFacts,
		m.SpendPerPersonLKR, m.BudgetTier, m.Position)
	return wrapErr("insertMode: exec", err)
}

// SaveVendorMode creates (m.ID not among the vendor's modes) or replaces
// one mode, after checking the whole set with vendormodes.CheckSet. A new
// mode goes last. Returns the saved mode.
func (s *Store) SaveVendorMode(ctx context.Context, m domain.VendorMode) (domain.VendorMode, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return m, wrapErr("SaveVendorMode: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := vendorModesLock(ctx, tx, m.VendorID); err != nil {
		return m, err
	}
	existing, err := modesInTx(ctx, tx, m.VendorID)
	if err != nil {
		return m, err
	}
	set := make([]domain.VendorMode, 0, len(existing)+1)
	found := false
	maxPos := -1
	for _, e := range existing {
		if e.Position > maxPos {
			maxPos = e.Position
		}
		if e.ID == m.ID {
			found = true
			m.Position, m.CreatedAt = e.Position, e.CreatedAt
			set = append(set, m)
			continue
		}
		set = append(set, e)
	}
	if !found {
		m.Position = maxPos + 1
		set = append(set, m)
	}
	if err := vendormodes.CheckSet(set); err != nil {
		return m, err
	}
	if found {
		_, err = tx.Exec(ctx, `UPDATE vendor_modes SET name=$3, days=$4, start_time=$5::time, end_time=$6::time,
			occasions=$7, company=$8, energy=$9, style=$10, crowd=$11, vibe_tags=$12, mode_facts=$13,
			spend_per_person_lkr=$14, budget_tier=$15, updated_at=now()
			WHERE id=$1 AND vendor_id=$2`, m.ID, m.VendorID, m.Name, m.Days, m.Start, m.End,
			m.Occasions, m.Company, m.Energy, m.Style, m.Crowd, m.VibeTags, m.ModeFacts,
			m.SpendPerPersonLKR, m.BudgetTier)
	} else {
		err = insertMode(ctx, tx, m)
	}
	if err != nil {
		return m, err
	}
	saved, err := scanVendorMode(tx.QueryRow(ctx, `SELECT `+vendorModeCols+` FROM vendor_modes WHERE id=$1`, m.ID))
	if err != nil {
		return m, err
	}
	return saved, tx.Commit(ctx)
}

// ReplaceVendorModes swaps a vendor's whole set of modes (staff edit),
// keeping the given order. IDs already in use by the vendor are kept so
// links and analytics stay stable; the rest are created.
func (s *Store) ReplaceVendorModes(ctx context.Context, vendorID string, modes []domain.VendorMode) ([]domain.VendorMode, error) {
	if err := vendormodes.CheckSet(modes); err != nil {
		return nil, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("ReplaceVendorModes: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := vendorModesLock(ctx, tx, vendorID); err != nil {
		return nil, err
	}
	existing, err := modesInTx(ctx, tx, vendorID)
	if err != nil {
		return nil, err
	}
	created := map[string]time.Time{}
	for _, e := range existing {
		created[e.ID] = e.CreatedAt
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vendor_modes WHERE vendor_id=$1`, vendorID); err != nil {
		return nil, wrapErr("ReplaceVendorModes: delete from vendor_modes", err)
	}
	for i, m := range modes {
		m.VendorID, m.Position = vendorID, i
		if err := insertMode(ctx, tx, m); err != nil {
			return nil, err
		}
		if at, ok := created[m.ID]; ok {
			if _, err := tx.Exec(ctx, `UPDATE vendor_modes SET created_at=$2 WHERE id=$1`, m.ID, at); err != nil {
				return nil, wrapErr("ReplaceVendorModes: update vendor_modes", err)
			}
		}
	}
	out, err := modesInTx(ctx, tx, vendorID)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}

// DeleteVendorMode removes one of the vendor's modes.
func (s *Store) DeleteVendorMode(ctx context.Context, vendorID, modeID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM vendor_modes WHERE id=$1 AND vendor_id=$2`, modeID, vendorID)
	if err != nil {
		return wrapErr("DeleteVendorMode: delete from vendor_modes", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderVendorModes sets the display order; ids must name each of the
// vendor's modes exactly once.
func (s *Store) ReorderVendorModes(ctx context.Context, vendorID string, ids []string) ([]domain.VendorMode, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("ReorderVendorModes: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := vendorModesLock(ctx, tx, vendorID); err != nil {
		return nil, err
	}
	existing, err := modesInTx(ctx, tx, vendorID)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, e := range existing {
		have[e.ID] = true
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !have[id] || seen[id] {
			return nil, ErrModeOrderMismatch
		}
		seen[id] = true
	}
	if len(seen) != len(have) {
		return nil, ErrModeOrderMismatch
	}
	for i, id := range ids {
		if _, err := tx.Exec(ctx, `UPDATE vendor_modes SET position=$3 WHERE id=$1 AND vendor_id=$2`, id, vendorID, i); err != nil {
			return nil, wrapErr("ReorderVendorModes: update vendor_modes", err)
		}
	}
	out, err := modesInTx(ctx, tx, vendorID)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}

// VendorModesSubmittedAt is when the vendor last pressed "Submit for
// review" on their modes (nil if never).
func (s *Store) VendorModesSubmittedAt(ctx context.Context, vendorID string) (*time.Time, error) {
	var at *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT modes_submitted_at FROM vendors WHERE id=$1`, vendorID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return at, wrapErr("VendorModesSubmittedAt: select from vendors", err)
}

// MarkVendorModesSubmitted stamps "Submit for review" now.
func (s *Store) MarkVendorModesSubmitted(ctx context.Context, vendorID string) (time.Time, error) {
	var at time.Time
	err := s.Pool.QueryRow(ctx, `UPDATE vendors SET modes_submitted_at=now() WHERE id=$1 RETURNING modes_submitted_at`, vendorID).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return at, ErrNotFound
	}
	return at, wrapErr("MarkVendorModesSubmitted: update vendors", err)
}

// UpdateVendorPlaceFacts writes the place-level facts, cuisines, dietary
// options and values into the vendor profile JSON (keys facts, cuisines,
// dietaryOptions, values), leaving the rest of the profile as it is.
func (s *Store) UpdateVendorPlaceFacts(ctx context.Context, vendorID string, f domain.VendorPlaceFacts) (json.RawMessage, error) {
	patch, err := json.Marshal(f)
	if err != nil {
		return nil, wrapErr("UpdateVendorPlaceFacts: encode json", err)
	}
	var profile json.RawMessage
	err = s.Pool.QueryRow(ctx, `UPDATE vendors SET profile = COALESCE(profile, '{}'::jsonb) || $2::jsonb
		WHERE id=$1 RETURNING profile`, vendorID, patch).Scan(&profile)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return profile, wrapErr("UpdateVendorPlaceFacts: update vendors", err)
}
