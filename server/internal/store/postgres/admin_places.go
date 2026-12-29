package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// AdminPlaceFilter narrows the admin spot list.
type AdminPlaceFilter struct {
	Query  string // name or id, case-insensitive
	Status string // "", "visible", "hidden", "merged"
	Limit  int
	Offset int
}

// AdminPlaces lists places for the admin Spots page, hidden and merged ones
// included, with each place's review count and its vendor's status.
func (s *Store) AdminPlaces(ctx context.Context, f AdminPlaceFilter) ([]domain.AdminPlace, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where := []string{`($1 = '' OR lower(p.name) LIKE '%' || lower($1) || '%' OR p.id = $1)`}
	switch f.Status {
	case "visible":
		where = append(where, `p.hidden_at IS NULL AND p.merged_into IS NULL`)
	case "hidden":
		where = append(where, `p.hidden_at IS NOT NULL AND p.merged_into IS NULL`)
	case "merged":
		where = append(where, `p.merged_into IS NOT NULL`)
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM places p WHERE `+cond, f.Query).Scan(&total); err != nil {
		return nil, 0, wrapErr("AdminPlaces: query row", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT `+adminPlaceCols+`
		FROM places p
		LEFT JOIN vendors v ON v.id = p.vendor_id
		WHERE `+cond+`
		ORDER BY lower(p.name), p.id
		LIMIT $2 OFFSET $3`, f.Query, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, wrapErr("AdminPlaces: query", err)
	}
	defer rows.Close()
	out := []domain.AdminPlace{}
	for rows.Next() {
		p, err := scanAdminPlace(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

const adminPlaceCols = `p.id, p.name, p.vendor_id, COALESCE(v.status, ''), p.data,
	p.hidden_at, p.hidden_reason, p.merged_into, p.merged_at, p.admin_updated_at,
	(SELECT count(*) FROM reviews r WHERE r.place_id = p.id)`

func scanAdminPlace(row pgx.Row) (domain.AdminPlace, error) {
	var p domain.AdminPlace
	var data []byte
	err := row.Scan(&p.ID, &p.Name, &p.VendorID, &p.VendorStatus, &data,
		&p.HiddenAt, &p.HiddenReason, &p.MergedInto, &p.MergedAt, &p.AdminUpdatedAt, &p.Reviews)
	if err != nil {
		return p, wrapErr("scanAdminPlace: read row", err)
	}
	p.Data = json.RawMessage(data)
	var d struct {
		Lat        float64  `json:"lat"`
		Lng        float64  `json:"lng"`
		CategoryID string   `json:"categoryId"`
		Type       string   `json:"type"`
		Region     string   `json:"region"`
		Blurb      string   `json:"blurb"`
		Address    string   `json:"address"`
		Town       string   `json:"town"`
		Source     string   `json:"source"`
		Tags       []string `json:"tags"`
	}
	_ = json.Unmarshal(data, &d)
	p.Lat, p.Lng = d.Lat, d.Lng
	p.CategoryID, p.Type, p.Region = d.CategoryID, d.Type, d.Region
	p.Blurb, p.Address, p.Town, p.Source = d.Blurb, d.Address, d.Town, d.Source
	p.Tags = d.Tags
	if p.Tags == nil {
		p.Tags = []string{}
	}
	if v, ok := domain.PlaceVisitFromData(p.Data); ok {
		p.Visit = &v
	}
	return p, nil
}

// AdminPlaceByID loads any place, hidden or merged, for an admin.
func (s *Store) AdminPlaceByID(ctx context.Context, id string) (domain.AdminPlace, error) {
	p, err := scanAdminPlace(s.Pool.QueryRow(ctx, `
		SELECT `+adminPlaceCols+`
		FROM places p LEFT JOIN vendors v ON v.id = p.vendor_id
		WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// PatchPlaceData merges patch into a place's data (top-level keys) and
// optionally renames it. It clears the place's search embedding so the
// embedding worker rebuilds it from the new text.
func (s *Store) PatchPlaceData(ctx context.Context, id string, name *string, patch map[string]any) error {
	raw, err := json.Marshal(patch)
	if err != nil {
		return wrapErr("PatchPlaceData: encode json", err)
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE places SET
			name = COALESCE($2, name),
			data = COALESCE(data, '{}'::jsonb) || $3::jsonb,
			embedding = NULL, embedding_model = NULL,
			admin_updated_at = now()
		WHERE id = $1`, id, name, raw)
	if err != nil {
		return wrapErr("PatchPlaceData: update places", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetPlaceHidden hides a place from travellers (reason kept for admins) or
// shows it again.
func (s *Store) SetPlaceHidden(ctx context.Context, id string, hidden bool, reason string) error {
	var tag interface{ RowsAffected() int64 }
	var err error
	if hidden {
		tag, err = s.Pool.Exec(ctx, `UPDATE places SET hidden_at = COALESCE(hidden_at, now()), hidden_reason = $2 WHERE id = $1`, id, reason)
	} else {
		tag, err = s.Pool.Exec(ctx, `UPDATE places SET hidden_at = NULL, hidden_reason = '' WHERE id = $1`, id)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// PlaceHasBusinessOwner reports whether the vendor behind a place has a
// real member account (not one of the placeholder owners the Sri Lanka
// import creates). Such a place belongs to a business and must not be
// merged away under it.
func (s *Store) PlaceHasBusinessOwner(ctx context.Context, vendorID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE vendor_id = $1 AND email NOT LIKE 'import\_%@spotto.dev')`, vendorID).Scan(&ok)
	return ok, wrapErr("PlaceHasBusinessOwner: select", err)
}

// PlaceMergeResult counts what moved to the surviving place.
type PlaceMergeResult struct {
	Reviews       int64 `json:"reviews"`
	ReviewsKept   int64 `json:"reviewsKept"` // same traveller reviewed both; left on the merged place
	Photos        int64 `json:"photos"`
	Checkins      int64 `json:"checkins"`
	VibeCheckins  int64 `json:"vibeCheckins"`
	Saves         int64 `json:"saves"`
	Events        int64 `json:"events"`
}

// ErrMergeInvalid is returned for a merge into itself, into a place that is
// itself merged, or of a place already merged.
var ErrMergeInvalid = errors.New("invalid merge")

// MergePlaces moves a duplicate's traveller activity (reviews, contributed
// photos, check-ins, vibe check-ins, saves, events) onto into, then marks
// from as merged so it drops out of every traveller list. from's row stays
// so old links resolve to into. Booking, claim and analytics history keep
// pointing at from, as they happened there.
func (s *Store) MergePlaces(ctx context.Context, fromID, intoID string) (PlaceMergeResult, error) {
	var res PlaceMergeResult
	if fromID == intoID {
		return res, ErrMergeInvalid
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return res, wrapErr("MergePlaces: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	// Lock both rows in id order so two opposite merges can't deadlock.
	rows, err := tx.Query(ctx, `SELECT id, merged_into FROM places WHERE id = ANY($1) ORDER BY id FOR UPDATE`, []string{fromID, intoID})
	if err != nil {
		return res, wrapErr("MergePlaces: select from places", err)
	}
	found := map[string]*string{}
	for rows.Next() {
		var id string
		var merged *string
		if err := rows.Scan(&id, &merged); err != nil {
			rows.Close()
			return res, wrapErr("MergePlaces: read row", err)
		}
		found[id] = merged
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, wrapErr("MergePlaces: read rows", err)
	}
	fm, okFrom := found[fromID]
	im, okInto := found[intoID]
	if !okFrom || !okInto {
		return res, ErrNotFound
	}
	if fm != nil || im != nil {
		return res, ErrMergeInvalid
	}

	exec := func(dst *int64, sql string) error {
		tag, err := tx.Exec(ctx, sql, fromID, intoID)
		if err != nil {
			return fmt.Errorf("%s: %w", strings.Fields(sql)[0]+" "+strings.Fields(sql)[1], err)
		}
		if dst != nil {
			*dst += tag.RowsAffected()
		}
		return nil
	}
	steps := []struct {
		dst *int64
		sql string
	}{
		{&res.Reviews, `UPDATE reviews r SET place_id = $2,
			vendor_id = (SELECT vendor_id FROM places WHERE id = $2)
			WHERE r.place_id = $1 AND NOT EXISTS (
				SELECT 1 FROM reviews o WHERE o.place_id = $2 AND o.traveller_id = r.traveller_id)`},
		{&res.Photos, `UPDATE media SET owner_id = $2 WHERE owner_type = 'place' AND owner_id = $1`},
		{&res.Checkins, `UPDATE checkins SET place_id = $2 WHERE place_id = $1`},
		{&res.VibeCheckins, `UPDATE vibe_checkins SET place_id = $2 WHERE place_id = $1`},
		{nil, `DELETE FROM saved_places s WHERE s.place_id = $1 AND EXISTS (
				SELECT 1 FROM saved_places o WHERE o.place_id = $2 AND o.user_id = s.user_id)`},
		{&res.Saves, `UPDATE saved_places SET place_id = $2 WHERE place_id = $1`},
		{&res.Events, `UPDATE events SET place_id = $2 WHERE place_id = $1`},
		{nil, `UPDATE places SET merged_into = $2, merged_at = now(), admin_updated_at = now() WHERE id = $1`},
	}
	for _, st := range steps {
		if err := exec(st.dst, st.sql); err != nil {
			return res, err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM reviews WHERE place_id = $1`, fromID).Scan(&res.ReviewsKept); err != nil {
		return res, wrapErr("MergePlaces: select from reviews", err)
	}
	return res, tx.Commit(ctx)
}

// MergedPlaceTarget follows merged_into from id to the place that survived
// (a few hops at most). It returns ErrNotFound if id was never merged.
func (s *Store) MergedPlaceTarget(ctx context.Context, id string) (string, error) {
	cur := id
	for i := 0; i < 5; i++ {
		var next *string
		err := s.Pool.QueryRow(ctx, `SELECT merged_into FROM places WHERE id = $1`, cur).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		if err != nil {
			return "", wrapErr("MergedPlaceTarget: select from places", err)
		}
		if next == nil {
			if cur == id {
				return "", ErrNotFound
			}
			return cur, nil
		}
		cur = *next
	}
	return cur, nil
}

