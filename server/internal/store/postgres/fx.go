package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// FxRate returns the exchange rate finance set for currency.
func (s *Store) FxRate(ctx context.Context, currency string) (domain.FxRate, error) {
	var r domain.FxRate
	err := s.Pool.QueryRow(ctx, `SELECT currency, lkr_per_unit_micros, set_by, set_at FROM fx_rates WHERE currency=$1`, currency).
		Scan(&r.Currency, &r.LKRPerUnitMicros, &r.SetBy, &r.SetAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, wrapErr("FxRate: select from fx_rates", err)
}

// FxRates lists every exchange rate set.
func (s *Store) FxRates(ctx context.Context) ([]domain.FxRate, error) {
	rows, err := s.Pool.Query(ctx, `SELECT currency, lkr_per_unit_micros, set_by, set_at FROM fx_rates ORDER BY currency`)
	if err != nil {
		return nil, wrapErr("FxRates: select from fx_rates", err)
	}
	defer rows.Close()
	out := []domain.FxRate{}
	for rows.Next() {
		var r domain.FxRate
		if err := rows.Scan(&r.Currency, &r.LKRPerUnitMicros, &r.SetBy, &r.SetAt); err != nil {
			return nil, wrapErr("FxRates: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetFxRate stores a new rate for currency, stamped now.
func (s *Store) SetFxRate(ctx context.Context, currency string, lkrPerUnitMicros int64, setBy string) (domain.FxRate, error) {
	var r domain.FxRate
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO fx_rates (currency, lkr_per_unit_micros, set_by, set_at) VALUES ($1,$2,$3,now())
		ON CONFLICT (currency) DO UPDATE SET lkr_per_unit_micros=EXCLUDED.lkr_per_unit_micros, set_by=EXCLUDED.set_by, set_at=now()
		RETURNING currency, lkr_per_unit_micros, set_by, set_at`, currency, lkrPerUnitMicros, setBy).
		Scan(&r.Currency, &r.LKRPerUnitMicros, &r.SetBy, &r.SetAt)
	return r, wrapErr("SetFxRate: insert into fx_rates", err)
}

// SetFxSuggestion stores the latest rate fetched from a public source.
func (s *Store) SetFxSuggestion(ctx context.Context, currency string, lkrPerUnitMicros int64, source string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO fx_rate_suggestions (currency, lkr_per_unit_micros, source, fetched_at) VALUES ($1,$2,$3,now())
		ON CONFLICT (currency) DO UPDATE SET lkr_per_unit_micros=EXCLUDED.lkr_per_unit_micros, source=EXCLUDED.source, fetched_at=now()`,
		currency, lkrPerUnitMicros, source)
	return wrapErr("SetFxSuggestion: insert into fx_rate_suggestions", err)
}

// FxSuggestions lists the latest fetched rate per currency.
func (s *Store) FxSuggestions(ctx context.Context) ([]domain.FxSuggestion, error) {
	rows, err := s.Pool.Query(ctx, `SELECT currency, lkr_per_unit_micros, source, fetched_at FROM fx_rate_suggestions ORDER BY currency`)
	if err != nil {
		return nil, wrapErr("FxSuggestions: select from fx_rate_suggestions", err)
	}
	defer rows.Close()
	out := []domain.FxSuggestion{}
	for rows.Next() {
		var r domain.FxSuggestion
		if err := rows.Scan(&r.Currency, &r.LKRPerUnitMicros, &r.Source, &r.FetchedAt); err != nil {
			return nil, wrapErr("FxSuggestions: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
