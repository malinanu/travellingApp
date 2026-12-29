package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// EventFilter narrows public or admin event queries.
type EventFilter struct {
	Status   domain.EventStatus
	Category string
	RegionID string
	PlaceID  string
	Query    string
	Tag      string // one tag, matched exactly (tags are stored lower-case)
	From     *time.Time
	To       *time.Time
	Limit    int
}

const eventSelectCols = `
	id, COALESCE(vendor_id, ''), COALESCE(place_id, ''), title, description, category,
	starts_at, ends_at, recurrence_rule, price_minor, currency, cover_url, status,
	is_community, lat, lng, region_id, venue_name, created_by, created_at, updated_at,
	ticket_url, tags, featured`

func scanEvent(row pgx.Row) (domain.Event, error) {
	var e domain.Event
	var endsAt sql.NullTime
	err := row.Scan(
		&e.ID, &e.VendorID, &e.PlaceID, &e.Title, &e.Description, &e.Category,
		&e.StartsAt, &endsAt, &e.RecurrenceRule, &e.PriceMinor, &e.Currency, &e.CoverURL, &e.Status,
		&e.IsCommunity, &e.Lat, &e.Lng, &e.RegionID, &e.VenueName, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt,
		&e.TicketURL, &e.Tags, &e.Featured,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return e, ErrNotFound
		}
		return e, wrapErr("scanEvent: read row", err)
	}
	if endsAt.Valid {
		t := endsAt.Time
		e.EndsAt = &t
	}
	if e.Tags == nil {
		e.Tags = []string{}
	}
	return e, nil
}

func nullableStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func (s *Store) CreateEvent(ctx context.Context, e domain.Event) (domain.Event, error) {
	if e.Currency == "" {
		e.Currency = "LKR"
	}
	if e.Status == "" {
		e.Status = domain.EventDraft
	}
	if e.Category == "" {
		e.Category = "general"
	}
	if e.Tags == nil {
		e.Tags = []string{}
	}
	row := s.Pool.QueryRow(ctx, `
		INSERT INTO events (
			id, vendor_id, place_id, title, description, category,
			starts_at, ends_at, recurrence_rule, price_minor, currency, cover_url, status,
			is_community, lat, lng, region_id, venue_name, created_by,
			ticket_url, tags, featured
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, $13,
			$14, $15, $16, $17, $18, $19,
			$20, $21, $22
		)
		RETURNING`+eventSelectCols,
		e.ID, nullableStr(e.VendorID), nullableStr(e.PlaceID), e.Title, e.Description, e.Category,
		e.StartsAt, e.EndsAt, e.RecurrenceRule, e.PriceMinor, e.Currency, e.CoverURL, e.Status,
		e.IsCommunity, e.Lat, e.Lng, e.RegionID, e.VenueName, e.CreatedBy,
		e.TicketURL, e.Tags, e.Featured,
	)
	return scanEvent(row)
}

func (s *Store) UpdateEvent(ctx context.Context, e domain.Event) (domain.Event, error) {
	if e.Tags == nil {
		e.Tags = []string{}
	}
	row := s.Pool.QueryRow(ctx, `
		UPDATE events SET
			title=$2, description=$3, category=$4,
			starts_at=$5, ends_at=$6, recurrence_rule=$7,
			price_minor=$8, currency=$9, cover_url=$10, status=$11,
			lat=$12, lng=$13, region_id=$14, venue_name=$15,
			place_id=$16, ticket_url=$17, tags=$18, featured=$19,
			updated_at=now()
		WHERE id=$1
		RETURNING`+eventSelectCols,
		e.ID, e.Title, e.Description, e.Category,
		e.StartsAt, e.EndsAt, e.RecurrenceRule,
		e.PriceMinor, e.Currency, e.CoverURL, e.Status,
		e.Lat, e.Lng, e.RegionID, e.VenueName,
		nullableStr(e.PlaceID), e.TicketURL, e.Tags, e.Featured,
	)
	return scanEvent(row)
}

func (s *Store) EventByID(ctx context.Context, id string) (domain.Event, error) {
	return scanEvent(s.Pool.QueryRow(ctx, `SELECT`+eventSelectCols+` FROM events WHERE id=$1`, id))
}

func (s *Store) DeleteVendorEvent(ctx context.Context, vendorID, eventID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM events WHERE id=$1 AND vendor_id=$2`, eventID, vendorID)
	if err != nil {
		return wrapErr("DeleteVendorEvent: delete from events", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetEventStatus(ctx context.Context, eventID string, status domain.EventStatus) (domain.Event, error) {
	row := s.Pool.QueryRow(ctx, `
		UPDATE events SET status=$2, updated_at=now()
		WHERE id=$1
		RETURNING`+eventSelectCols,
		eventID, status,
	)
	return scanEvent(row)
}

func (s *Store) ListVendorEvents(ctx context.Context, vendorID string) ([]domain.Event, error) {
	rows, err := s.Pool.Query(ctx, `SELECT`+eventSelectCols+` FROM events WHERE vendor_id=$1 ORDER BY starts_at DESC`, vendorID)
	if err != nil {
		return nil, wrapErr("ListVendorEvents: query", err)
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]domain.Event, error) {
	var conds []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.Status != "" {
		conds = append(conds, "status = "+arg(f.Status))
	}
	if f.Category != "" {
		conds = append(conds, "lower(category) = lower("+arg(f.Category)+")")
	}
	if f.RegionID != "" {
		conds = append(conds, "region_id = "+arg(f.RegionID))
	}
	if f.PlaceID != "" {
		conds = append(conds, "place_id = "+arg(f.PlaceID))
	}
	if f.From != nil {
		conds = append(conds, "starts_at >= "+arg(*f.From))
	}
	if f.To != nil {
		conds = append(conds, "starts_at <= "+arg(*f.To))
	}
	if f.Query != "" {
		pat := "%" + strings.ToLower(strings.TrimSpace(f.Query)) + "%"
		conds = append(conds, "(lower(title) LIKE "+arg(pat)+" OR lower(description) LIKE "+arg(pat)+" OR lower(venue_name) LIKE "+arg(pat)+
			" OR lower(array_to_string(tags, ' ')) LIKE "+arg(pat)+")")
	}
	if f.Tag != "" {
		conds = append(conds, arg(strings.ToLower(strings.TrimSpace(f.Tag)))+" = ANY(tags)")
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT` + eventSelectCols + ` FROM events` + where + ` ORDER BY starts_at ASC LIMIT ` + arg(limit)
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("ListEvents: query", err)
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
