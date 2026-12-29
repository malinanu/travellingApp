package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/coretags"
)

// Core Engine tags (migration 186, internal/coretags).

const (
	coreTagCols = `slug, category, label, synonyms, related, parent, description, translations, sort_order, active, merged_into`
	coreTagsSQL = `SELECT ` + coreTagCols + ` FROM core_tags ORDER BY sort_order, slug`

	// normKeySQL is coretags.NormalizeKey in SQL, applied to the text t.
	normKeySQL = `regexp_replace(replace(lower(btrim(t)), '_', '-'), '\s+', '-', 'g')`
	// placeTagsSQL is a place's data.tags as text rows, whatever the JSON
	// holds (a missing or non-array value reads as none).
	placeTagsSQL = `jsonb_array_elements_text(CASE WHEN jsonb_typeof(p.data->'tags') = 'array' THEN p.data->'tags' ELSE '[]'::jsonb END)`
)

func scanCoreTags(rows pgx.Rows, err error) ([]coretags.Tag, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []coretags.Tag{}
	for rows.Next() {
		var t coretags.Tag
		var tr []byte
		if err := rows.Scan(&t.Slug, &t.Category, &t.Label, &t.Synonyms, &t.Related, &t.Parent,
			&t.Description, &tr, &t.SortOrder, &t.Active, &t.MergedInto); err != nil {
			return nil, wrapErr("scanCoreTags: read row", err)
		}
		if err := json.Unmarshal(tr, &t.Translations); err != nil || t.Translations == nil {
			t.Translations = map[string]string{}
		}
		if t.Synonyms == nil {
			t.Synonyms = []string{}
		}
		if t.Related == nil {
			t.Related = []string{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListCoreTags returns every Core Engine tag, inactive and merged ones
// included.
func (s *Store) ListCoreTags(ctx context.Context) ([]coretags.Tag, error) {
	return scanCoreTags(s.Pool.Query(ctx, coreTagsSQL))
}

// CoreTagRewrite asks EditCoreTags to replace, in every place's data.tags
// and every user's interests, the entries whose normalised form is one of
// Keys with Target (a merge).
type CoreTagRewrite struct {
	Keys   []string
	Target string
}

// CoreTagRewriteCounts says how many rows a rewrite changed.
type CoreTagRewriteCounts struct {
	Places int `json:"places"`
	Users  int `json:"users"`
}

// EditCoreTags runs change on the current tags inside one transaction that
// holds an exclusive lock, so two admins can't overwrite each other. change
// returns the whole tags to insert or replace, and optionally a rewrite to
// run in the same transaction, or an error, which aborts with nothing
// written. It returns every tag after the change.
func (s *Store) EditCoreTags(ctx context.Context, change func(current []coretags.Tag) ([]coretags.Tag, *CoreTagRewrite, error)) ([]coretags.Tag, CoreTagRewriteCounts, error) {
	var counts CoreTagRewriteCounts
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, counts, wrapErr("EditCoreTags: begin transaction", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('core_tags'))`); err != nil {
		return nil, counts, wrapErr("EditCoreTags: select", err)
	}
	current, err := scanCoreTags(tx.Query(ctx, coreTagsSQL))
	if err != nil {
		return nil, counts, err
	}
	upserts, rewrite, err := change(current)
	if err != nil {
		return nil, counts, err
	}
	for _, t := range upserts {
		tr, err := json.Marshal(t.Translations)
		if err != nil {
			return nil, counts, wrapErr("EditCoreTags: encode json", err)
		}
		syn, rel := t.Synonyms, t.Related
		if syn == nil {
			syn = []string{}
		}
		if rel == nil {
			rel = []string{}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO core_tags (`+coreTagCols+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (slug) DO UPDATE SET
				category = EXCLUDED.category, label = EXCLUDED.label, synonyms = EXCLUDED.synonyms,
				related = EXCLUDED.related, parent = EXCLUDED.parent, description = EXCLUDED.description,
				translations = EXCLUDED.translations, sort_order = EXCLUDED.sort_order,
				active = EXCLUDED.active, merged_into = EXCLUDED.merged_into, updated_at = now()`,
			t.Slug, t.Category, t.Label, syn, rel, t.Parent, t.Description, tr, t.SortOrder, t.Active, t.MergedInto); err != nil {
			return nil, counts, wrapErr("EditCoreTags: exec", err)
		}
	}
	if rewrite != nil && len(rewrite.Keys) > 0 {
		if counts, err = rewriteCoreTag(ctx, tx, *rewrite); err != nil {
			return nil, counts, err
		}
	}
	after, err := scanCoreTags(tx.Query(ctx, coreTagsSQL))
	if err != nil {
		return nil, counts, err
	}
	return after, counts, tx.Commit(ctx)
}

// rewriteCoreTag replaces rw.Keys with rw.Target in places' data.tags
// (merged places too, so an un-merge keeps the new tag) and users'
// interests.
func rewriteCoreTag(ctx context.Context, tx pgx.Tx, rw CoreTagRewrite) (CoreTagRewriteCounts, error) {
	var counts CoreTagRewriteCounts
	type row struct {
		id   string
		list []string
	}
	collect := func(sql string) ([]row, error) {
		rows, err := tx.Query(ctx, sql, rw.Keys)
		if err != nil {
			return nil, wrapErr("rewriteCoreTag: query", err)
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			var raw []byte
			if err := rows.Scan(&r.id, &raw); err != nil {
				return nil, wrapErr("rewriteCoreTag: read row", err)
			}
			_ = json.Unmarshal(raw, &r.list)
			out = append(out, r)
		}
		return out, rows.Err()
	}

	places, err := collect(`
		SELECT p.id, p.data->'tags' FROM places p
		WHERE EXISTS (SELECT 1 FROM ` + placeTagsSQL + ` t WHERE ` + normKeySQL + ` = ANY($1))
		ORDER BY p.id FOR UPDATE`)
	if err != nil {
		return counts, err
	}
	for _, p := range places {
		next, changed := coretags.Rewrite(p.list, rw.Keys, rw.Target)
		if !changed {
			continue
		}
		raw, _ := json.Marshal(next)
		if _, err := tx.Exec(ctx, `UPDATE places SET data = jsonb_set(data, '{tags}', $2::jsonb) WHERE id = $1`, p.id, raw); err != nil {
			return counts, wrapErr("rewriteCoreTag: update places", err)
		}
		counts.Places++
	}

	users, err := collect(`
		SELECT u.id, u.interests FROM users u
		WHERE jsonb_typeof(u.interests) = 'array'
		  AND EXISTS (SELECT 1 FROM jsonb_array_elements_text(u.interests) t WHERE ` + normKeySQL + ` = ANY($1))
		ORDER BY u.id FOR UPDATE`)
	if err != nil {
		return counts, err
	}
	for _, u := range users {
		next, changed := coretags.Rewrite(u.list, rw.Keys, rw.Target)
		if !changed {
			continue
		}
		raw, _ := json.Marshal(next)
		if _, err := tx.Exec(ctx, `UPDATE users SET interests = $2::jsonb WHERE id = $1`, u.id, raw); err != nil {
			return counts, wrapErr("rewriteCoreTag: update users", err)
		}
		counts.Users++
	}
	return counts, nil
}

// CoreTagUsage counts, per tag slug, the places (not merged away) whose
// data.tags hold a word that resolves to it. keyToSlug maps each
// normalised word to its tag.
func (s *Store) CoreTagUsage(ctx context.Context, keyToSlug map[string]string) (map[string]int, error) {
	keys := make([]string, 0, len(keyToSlug))
	slugs := make([]string, 0, len(keyToSlug))
	for k, v := range keyToSlug {
		keys = append(keys, k)
		slugs = append(slugs, v)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT m.slug, count(DISTINCT p.id)
		FROM places p
		CROSS JOIN LATERAL `+placeTagsSQL+` t
		JOIN unnest($1::text[], $2::text[]) AS m(key, slug) ON m.key = `+normKeySQL+`
		WHERE p.merged_into IS NULL
		GROUP BY m.slug`, keys, slugs)
	if err != nil {
		return nil, wrapErr("CoreTagUsage: query", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var slug string
		var n int
		if err := rows.Scan(&slug, &n); err != nil {
			return nil, wrapErr("CoreTagUsage: read row", err)
		}
		out[slug] = n
	}
	return out, rows.Err()
}
