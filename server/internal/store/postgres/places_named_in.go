package postgres

import (
	"context"

	"github.com/spotto/server/internal/domain"
)

// PlacesNamedIn returns up to limit visible places whose name (at least 4
// letters, any case) appears in text, in id order. The Local Guide uses it
// to find the spots a reply mentions without loading every spot: only the
// name column is scanned, and no embeddings are read.
func (s *Store) PlacesNamedIn(ctx context.Context, text string, limit int) ([]domain.Place, error) {
	if text == "" || limit <= 0 {
		return nil, nil
	}
	return s.scanPlaces(ctx, `
		SELECT p.id, p.name, p.vendor_id, p.data, NULL::jsonb FROM places p
		WHERE `+placeVisibleWhere+`
		  AND length(btrim(p.name)) >= 4
		  AND strpos(lower($1), lower(btrim(p.name))) > 0
		ORDER BY p.id LIMIT $2`, text, limit)
}
