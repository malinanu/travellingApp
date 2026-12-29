package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/taxonomy"
)

// Admin edits to the vibe tag and interest chip lists (migration 168,
// internal/taxonomy/overlay.go).

const (
	taxonomyListItemCols = `list, item_id, label, vendor_label, tags, sort_order, hidden`
	taxonomyListItemsSQL = `SELECT ` + taxonomyListItemCols + ` FROM taxonomy_list_items ORDER BY list, sort_order, item_id`
)

func scanTaxonomyListItems(rows pgx.Rows, err error) ([]taxonomy.OverlayItem, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []taxonomy.OverlayItem{}
	for rows.Next() {
		var it taxonomy.OverlayItem
		if err := rows.Scan(&it.List, &it.ID, &it.Label, &it.VendorLabel, &it.Tags, &it.SortOrder, &it.Hidden); err != nil {
			return nil, wrapErr("scanTaxonomyListItems: read row", err)
		}
		if it.Tags == nil {
			it.Tags = []string{}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListTaxonomyListItems returns every stored edit, both lists, hidden ones
// included.
func (s *Store) ListTaxonomyListItems(ctx context.Context) ([]taxonomy.OverlayItem, error) {
	return scanTaxonomyListItems(s.Pool.Query(ctx, taxonomyListItemsSQL))
}

// EditTaxonomyListItems runs change on the current edits inside one
// transaction that holds an exclusive lock, so two admins can't overwrite
// each other. change returns the rows to insert or replace (each a whole
// item) or an error, which aborts with nothing written. It returns every
// stored edit after the change.
func (s *Store) EditTaxonomyListItems(ctx context.Context, change func(current []taxonomy.OverlayItem) ([]taxonomy.OverlayItem, error)) ([]taxonomy.OverlayItem, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("EditTaxonomyListItems: begin transaction", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('taxonomy_list_items'))`); err != nil {
		return nil, wrapErr("EditTaxonomyListItems: select", err)
	}
	read := func() ([]taxonomy.OverlayItem, error) {
		return scanTaxonomyListItems(tx.Query(ctx, taxonomyListItemsSQL))
	}
	current, err := read()
	if err != nil {
		return nil, err
	}
	upserts, err := change(current)
	if err != nil {
		return nil, err
	}
	for _, it := range upserts {
		tags := it.Tags
		if tags == nil {
			tags = []string{}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO taxonomy_list_items (`+taxonomyListItemCols+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (list, item_id) DO UPDATE SET
				label = EXCLUDED.label, vendor_label = EXCLUDED.vendor_label, tags = EXCLUDED.tags,
				sort_order = EXCLUDED.sort_order, hidden = EXCLUDED.hidden, updated_at = now()`,
			it.List, it.ID, it.Label, it.VendorLabel, tags, it.SortOrder, it.Hidden); err != nil {
			return nil, wrapErr("EditTaxonomyListItems: exec", err)
		}
	}
	after, err := read()
	if err != nil {
		return nil, err
	}
	return after, tx.Commit(ctx)
}
