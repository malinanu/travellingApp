package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// Trip destinations (migration 141_destinations.sql).

const destinationCols = `id, name, region, lat, lng, radius_km, best_months, tags, area_ids, blurb, image_url, sort, active, updated_at, aliases, signature_tags, show_in_weather, region_id`

func scanDestination(row pgx.Row) (domain.Destination, error) {
	var d domain.Destination
	var months []int32
	err := row.Scan(&d.ID, &d.Name, &d.Region, &d.Lat, &d.Lng, &d.RadiusKm, &months, &d.Tags, &d.AreaIDs,
		&d.Blurb, &d.ImageURL, &d.Sort, &d.Active, &d.UpdatedAt, &d.Aliases, &d.SignatureTags, &d.ShowInWeather, &d.RegionID)
	if err != nil {
		return d, wrapErr("scanDestination: read row", err)
	}
	d.BestMonths = make([]int, 0, len(months))
	for _, m := range months {
		d.BestMonths = append(d.BestMonths, int(m))
	}
	if d.Tags == nil {
		d.Tags = []string{}
	}
	if d.AreaIDs == nil {
		d.AreaIDs = []string{}
	}
	if d.Aliases == nil {
		d.Aliases = []string{}
	}
	if d.SignatureTags == nil {
		d.SignatureTags = []string{}
	}
	return d, nil
}

func int32s(in []int) []int32 {
	out := make([]int32, 0, len(in))
	for _, v := range in {
		out = append(out, int32(v))
	}
	return out
}

// ListDestinations returns destinations by sort order, then id. Inactive
// ones are included only when includeInactive is true (admin).
func (s *Store) ListDestinations(ctx context.Context, includeInactive bool) ([]domain.Destination, error) {
	q := `SELECT ` + destinationCols + ` FROM destinations`
	if !includeInactive {
		q += ` WHERE active`
	}
	q += ` ORDER BY sort, id`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, wrapErr("ListDestinations: query", err)
	}
	defer rows.Close()
	out := []domain.Destination{}
	for rows.Next() {
		d, err := scanDestination(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetDestination returns one destination, active or not.
func (s *Store) GetDestination(ctx context.Context, id string) (domain.Destination, error) {
	d, err := scanDestination(s.Pool.QueryRow(ctx, `SELECT `+destinationCols+` FROM destinations WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// CreateDestination inserts d. A zero Sort puts it at the end of the list.
// It returns a unique violation (see IsUniqueViolation) when the id is
// taken, inactive destinations included.
func (s *Store) CreateDestination(ctx context.Context, d domain.Destination) (domain.Destination, error) {
	return scanDestination(s.Pool.QueryRow(ctx, `
		INSERT INTO destinations (id, name, region, lat, lng, radius_km, best_months, tags, area_ids, blurb, image_url, sort, active,
		                          aliases, signature_tags, show_in_weather, region_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
		        CASE WHEN $12::int = 0 THEN COALESCE((SELECT MAX(sort) FROM destinations), 0) + 10 ELSE $12::int END,
		        $13, $14, $15, $16, $17)
		RETURNING `+destinationCols,
		d.ID, d.Name, d.Region, d.Lat, d.Lng, d.RadiusKm, int32s(d.BestMonths), d.Tags, d.AreaIDs,
		d.Blurb, d.ImageURL, d.Sort, d.Active, nonNilStrings(d.Aliases), nonNilStrings(d.SignatureTags), d.ShowInWeather, d.RegionID))
}

// UpdateDestination replaces every editable field of the destination with
// d.ID (the id itself never changes).
func (s *Store) UpdateDestination(ctx context.Context, d domain.Destination) (domain.Destination, error) {
	out, err := scanDestination(s.Pool.QueryRow(ctx, `
		UPDATE destinations
		   SET name=$2, region=$3, lat=$4, lng=$5, radius_km=$6, best_months=$7, tags=$8, area_ids=$9,
		       blurb=$10, image_url=$11, sort=$12, active=$13,
		       aliases=$14, signature_tags=$15, show_in_weather=$16, region_id=$17, updated_at=now()
		 WHERE id=$1
		RETURNING `+destinationCols,
		d.ID, d.Name, d.Region, d.Lat, d.Lng, d.RadiusKm, int32s(d.BestMonths), d.Tags, d.AreaIDs,
		d.Blurb, d.ImageURL, d.Sort, d.Active, nonNilStrings(d.Aliases), nonNilStrings(d.SignatureTags), d.ShowInWeather, d.RegionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// DeactivateDestination hides a destination from the app and trip ideas.
// Rows are never deleted: trip stops keep pointing at the id.
func (s *Store) DeactivateDestination(ctx context.Context, id string) (domain.Destination, error) {
	out, err := scanDestination(s.Pool.QueryRow(ctx, `
		UPDATE destinations SET active=false, updated_at=now() WHERE id=$1
		RETURNING `+destinationCols, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// SyncDestinationRegion makes the area's regions row (d.RegionID) carry its
// name and coordinates, creating it when missing, so ads targeting, geo
// analytics and content regions list the same areas as the app. Counters
// (travelers, vendors) and the old x/y map position are left alone.
func (s *Store) SyncDestinationRegion(ctx context.Context, d domain.Destination) error {
	if d.RegionID == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO regions (id, name, lat, lng) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, lat = EXCLUDED.lat, lng = EXCLUDED.lng`,
		d.RegionID, d.Name, d.Lat, d.Lng)
	return wrapErr("SyncDestinationRegion: insert into regions", err)
}
