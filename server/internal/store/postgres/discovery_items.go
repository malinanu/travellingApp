package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/discovery"
)

// Admin edits to the app's discovery slots (migration 184,
// internal/discovery).

const discoveryItemsSQL = `
	SELECT slot, item_key, label, subtitle, icon, query, moment, tags, sort_order,
	       COALESCE(to_char(starts_on, 'YYYY-MM-DD'), ''), COALESCE(to_char(ends_on, 'YYYY-MM-DD'), ''),
	       area_ids, translations, hidden
	FROM discovery_items ORDER BY slot, sort_order, item_key`

func scanDiscoveryItems(rows pgx.Rows, err error) ([]discovery.Item, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []discovery.Item{}
	for rows.Next() {
		var it discovery.Item
		var tr []byte
		if err := rows.Scan(&it.Slot, &it.Key, &it.Label, &it.Subtitle, &it.Icon, &it.Query, &it.Moment, &it.Tags,
			&it.SortOrder, &it.StartsOn, &it.EndsOn, &it.Areas, &tr, &it.Hidden); err != nil {
			return nil, wrapErr("scanDiscoveryItems: read row", err)
		}
		it.Translations = map[string]discovery.Translation{}
		if len(tr) > 0 {
			_ = json.Unmarshal(tr, &it.Translations)
		}
		if it.Tags == nil {
			it.Tags = []string{}
		}
		if it.Areas == nil {
			it.Areas = []string{}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListDiscoveryItems returns every stored edit, all slots, hidden ones
// included.
func (s *Store) ListDiscoveryItems(ctx context.Context) ([]discovery.Item, error) {
	return scanDiscoveryItems(s.Pool.Query(ctx, discoveryItemsSQL))
}

// DiscoveryEdit is what an edit of the discovery items writes: whole rows
// to insert or replace, and rows (slot + key) to delete.
type DiscoveryEdit struct {
	Upserts []discovery.Item
	Deletes []discovery.Item
}

// EditDiscoveryItems runs change on the current edits inside one
// transaction holding an exclusive lock, so two admins can't overwrite each
// other. An error from change aborts with nothing written. It returns every
// stored edit after the change.
func (s *Store) EditDiscoveryItems(ctx context.Context, change func(current []discovery.Item) (DiscoveryEdit, error)) ([]discovery.Item, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("EditDiscoveryItems: begin transaction", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('discovery_items'))`); err != nil {
		return nil, wrapErr("EditDiscoveryItems: select", err)
	}
	current, err := scanDiscoveryItems(tx.Query(ctx, discoveryItemsSQL))
	if err != nil {
		return nil, err
	}
	edit, err := change(current)
	if err != nil {
		return nil, err
	}
	for _, it := range edit.Deletes {
		if _, err := tx.Exec(ctx, `DELETE FROM discovery_items WHERE slot = $1 AND item_key = $2`, it.Slot, it.Key); err != nil {
			return nil, wrapErr("EditDiscoveryItems: delete from discovery_items", err)
		}
	}
	for _, it := range edit.Upserts {
		tags, areas := it.Tags, it.Areas
		if tags == nil {
			tags = []string{}
		}
		if areas == nil {
			areas = []string{}
		}
		tr := it.Translations
		if tr == nil {
			tr = map[string]discovery.Translation{}
		}
		trJSON, err := json.Marshal(tr)
		if err != nil {
			return nil, wrapErr("EditDiscoveryItems: encode json", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO discovery_items (slot, item_key, label, subtitle, icon, query, moment, tags, sort_order,
				starts_on, ends_on, area_ids, translations, hidden)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, '')::date, NULLIF($11, '')::date, $12, $13, $14)
			ON CONFLICT (slot, item_key) DO UPDATE SET
				label = EXCLUDED.label, subtitle = EXCLUDED.subtitle, icon = EXCLUDED.icon, query = EXCLUDED.query,
				moment = EXCLUDED.moment, tags = EXCLUDED.tags, sort_order = EXCLUDED.sort_order,
				starts_on = EXCLUDED.starts_on, ends_on = EXCLUDED.ends_on, area_ids = EXCLUDED.area_ids,
				translations = EXCLUDED.translations, hidden = EXCLUDED.hidden, updated_at = now()`,
			it.Slot, it.Key, it.Label, it.Subtitle, it.Icon, it.Query, it.Moment, tags, it.SortOrder,
			it.StartsOn, it.EndsOn, areas, trJSON, it.Hidden); err != nil {
			return nil, wrapErr("EditDiscoveryItems: insert into discovery_items", err)
		}
	}
	after, err := scanDiscoveryItems(tx.Query(ctx, discoveryItemsSQL))
	if err != nil {
		return nil, err
	}
	return after, tx.Commit(ctx)
}
