package postgres

import (
	"context"
	"strconv"
	"strings"

	"github.com/spotto/server/internal/domain"
)

// ContentUnlocked reports whether the user has bought this post.
func (s *Store) ContentUnlocked(ctx context.Context, userID, contentID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM content_unlocks WHERE user_id=$1 AND content_id=$2)`,
		userID, contentID).Scan(&ok)
	return ok, wrapErr("ContentUnlocked: select", err)
}

// UnlockedContentIDs returns which of ids the user has bought.
func (s *Store) UnlockedContentIDs(ctx context.Context, userID string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if userID == "" || len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT content_id FROM content_unlocks WHERE user_id=$1 AND content_id = ANY($2)`, userID, ids)
	if err != nil {
		return nil, wrapErr("UnlockedContentIDs: select from content_unlocks", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("UnlockedContentIDs: read row", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// UnlockedContent lists the live posts the user has bought, newest
// purchase first (the app's "My guides").
func (s *Store) UnlockedContent(ctx context.Context, userID string) ([]domain.ContentItem, error) {
	rows, err := s.Pool.Query(ctx, contentSelect(false)+`
		JOIN content_unlocks u ON u.content_id = c.id AND u.user_id = $1
		WHERE c.status = 'published' ORDER BY u.created_at DESC LIMIT 200`, userID)
	if err != nil {
		return nil, wrapErr("UnlockedContent: query", err)
	}
	defer rows.Close()
	out := []domain.ContentItem{}
	for rows.Next() {
		c, err := scanContent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetContentPricing sets a post's price (0 = free) and free preview length.
func (s *Store) SetContentPricing(ctx context.Context, id string, priceMinor int64, previewSeconds int) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE content_items SET price_minor=$2, preview_seconds=$3, updated_at=now() WHERE id=$1`,
		id, priceMinor, previewSeconds)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetContentPricing: update content_items", err)
}

// ContentSearch is a parsed search: the words to match and, when the query
// named one ("audio guide", "stories", "itinerary"), the content types the
// user asked for, which rank first.
type ContentSearch struct {
	Terms []string
	Types []string
	Lat   *float64
	Lng   *float64
	Limit int
}

// SearchContent finds live posts by title, summary, tags, region name, or
// the names of the places they're about. Every term must match one of
// those. Posts of the asked-for types rank first, then title matches, then
// nearer regions, then the most played.
func (s *Store) SearchContent(ctx context.Context, q ContentSearch) ([]domain.ContentItem, error) {
	if q.Limit <= 0 || q.Limit > 50 {
		q.Limit = 20
	}
	var conds []string
	args := []any{}
	for _, t := range q.Terms {
		args = append(args, "%"+escapeLike(strings.ToLower(t))+"%")
		n := len(args)
		conds = append(conds, `(lower(c.title) LIKE $`+itoa(n)+` OR lower(c.summary) LIKE $`+itoa(n)+
			` OR lower(COALESCE(rg.name, '')) LIKE $`+itoa(n)+
			` OR EXISTS (SELECT 1 FROM unnest(c.tags) tg WHERE lower(tg) LIKE $`+itoa(n)+`)`+
			` OR EXISTS (SELECT 1 FROM places pl WHERE c.place_ids ? pl.id AND lower(pl.name) LIKE $`+itoa(n)+`))`)
	}
	where := ` WHERE c.status = 'published'`
	if len(conds) > 0 {
		where += ` AND ` + strings.Join(conds, ` AND `)
	} else if len(q.Types) == 0 {
		return []domain.ContentItem{}, nil
	} else {
		args = append(args, q.Types)
		where += ` AND c.type = ANY($` + itoa(len(args)) + `)`
	}
	args = append(args, q.Types)
	typeArg := itoa(len(args))
	titleRank := `0::real` // a bare 0 in ORDER BY means "column 0"
	if len(q.Terms) > 0 {
		args = append(args, strings.ToLower(strings.Join(q.Terms, " ")))
		titleRank = `similarity(lower(c.title), $` + itoa(len(args)) + `)`
	}
	dist := `0::real`
	if q.Lat != nil && q.Lng != nil {
		args = append(args, *q.Lat, *q.Lng)
		la, ln := itoa(len(args)-1), itoa(len(args))
		dist = `COALESCE((rg.lat - $` + la + `)^2 + ((rg.lng - $` + ln + `) * cos(radians($` + la + `)))^2, 99)`
	}
	args = append(args, q.Limit)
	rows, err := s.Pool.Query(ctx, contentSelect(false)+where+`
		ORDER BY (c.type = ANY($`+typeArg+`)) DESC, `+titleRank+` DESC, `+dist+` ASC, c.plays DESC, c.published_at DESC
		LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, wrapErr("SearchContent: query", err)
	}
	defer rows.Close()
	out := []domain.ContentItem{}
	for rows.Next() {
		c, err := scanContent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// placeSearchText is a spot's name, region, address and type in one
// lowercase string, written exactly as migration 214's trigram index so
// the index is used. Search words have no spaces, so one can't match
// across two fields.
const placeSearchText = `lower(coalesce(p.name, '') || ' ' || coalesce(p.data->>'region', '') || ' ' ||
          coalesce(p.data->>'address', '') || ' ' || coalesce(p.data->>'type', ''))`

// SearchPlaceIDs finds visible places whose name, area or type matches
// every term, best name matches first. candidates caps how many matching
// places are ranked (0: all of them): a common word like "beach" can match
// tens of thousands of spots, and ranking them all takes most of a second.
func (s *Store) SearchPlaceIDs(ctx context.Context, terms []string, limit, candidates int) ([]string, error) {
	if len(terms) == 0 {
		return []string{}, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var conds []string
	args := []any{}
	for _, t := range terms {
		args = append(args, "%"+escapeLike(strings.ToLower(t))+"%")
		n := itoa(len(args))
		conds = append(conds, placeSearchText+` LIKE $`+n)
	}
	capped := ""
	if candidates > 0 {
		args = append(args, candidates)
		capped = ` LIMIT $` + itoa(len(args))
	}
	args = append(args, strings.ToLower(strings.Join(terms, " ")), limit)
	rows, err := s.Pool.Query(ctx, `SELECT c.id FROM (SELECT p.id, p.name FROM places p WHERE `+placeVisibleWhere+` AND `+strings.Join(conds, ` AND `)+capped+`) c
		ORDER BY similarity(lower(c.name), $`+itoa(len(args)-1)+`) DESC, c.id LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, wrapErr("SearchPlaceIDs: query", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("SearchPlaceIDs: read row", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func itoa(n int) string { return strconv.Itoa(n) }

// PlacesByIDs returns the visible places among ids, in the order of ids.
// Hidden, merged or unknown ids are left out.
func (s *Store) PlacesByIDs(ctx context.Context, ids []string) ([]domain.Place, error) {
	if len(ids) == 0 {
		return []domain.Place{}, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT p.id, p.name, p.vendor_id, p.data FROM places p WHERE p.id = ANY($1) AND `+placeVisibleWhere, ids)
	if err != nil {
		return nil, wrapErr("PlacesByIDs: query", err)
	}
	defer rows.Close()
	byID := make(map[string]domain.Place, len(ids))
	for rows.Next() {
		var p domain.Place
		if err := rows.Scan(&p.ID, &p.Name, &p.VendorID, &p.Data); err != nil {
			return nil, wrapErr("PlacesByIDs: read row", err)
		}
		byID[p.ID] = p
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("PlacesByIDs: read rows", err)
	}
	out := make([]domain.Place, 0, len(byID))
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}
