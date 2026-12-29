package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ErrSignupOrderMismatch means a reorder list doesn't name every option of
// its kind exactly once (usually a stale admin page).
var ErrSignupOrderMismatch = errors.New("the order doesn't match the current options")

const signupOptionCols = `kind, slug, label, blurb, icon, category, sort_order, active, translations`

func scanSignupOption(row pgx.Row) (domain.SignupOption, error) {
	var o domain.SignupOption
	var kind string
	var raw []byte
	if err := row.Scan(&kind, &o.Slug, &o.Label, &o.Blurb, &o.Icon, &o.Category, &o.SortOrder, &o.Active, &raw); err != nil {
		return o, wrapErr("scanSignupOption: read row", err)
	}
	o.Kind = domain.SignupOptionKind(kind)
	o.Translations = map[string]domain.SignupOptionTranslation{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &o.Translations)
	}
	return o, nil
}

// ListSignupOptions returns options ordered by kind, sort order and slug.
// Archived options are included only when includeArchived is true (admin).
func (s *Store) ListSignupOptions(ctx context.Context, includeArchived bool) ([]domain.SignupOption, error) {
	q := `SELECT ` + signupOptionCols + ` FROM signup_options`
	if !includeArchived {
		q += ` WHERE active`
	}
	q += ` ORDER BY kind, sort_order, slug`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, wrapErr("ListSignupOptions: query", err)
	}
	defer rows.Close()
	out := []domain.SignupOption{}
	for rows.Next() {
		o, err := scanSignupOption(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// GetSignupOption returns one option, archived or not.
func (s *Store) GetSignupOption(ctx context.Context, kind domain.SignupOptionKind, slug string) (domain.SignupOption, error) {
	o, err := scanSignupOption(s.Pool.QueryRow(ctx,
		`SELECT `+signupOptionCols+` FROM signup_options WHERE kind=$1 AND slug=$2`, string(kind), slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// CreateSignupOption inserts o at the end of its kind's list (SortOrder is
// set here). It returns a unique violation (see IsUniqueViolation) when
// the slug is taken, archived options included.
func (s *Store) CreateSignupOption(ctx context.Context, o domain.SignupOption) (domain.SignupOption, error) {
	tr, err := json.Marshal(o.Translations)
	if err != nil {
		return o, wrapErr("CreateSignupOption: encode json", err)
	}
	return scanSignupOption(s.Pool.QueryRow(ctx, `
		INSERT INTO signup_options (kind, slug, label, blurb, icon, category, sort_order, active, translations)
		VALUES ($1, $2, $3, $4, $5, $6,
		        COALESCE((SELECT MAX(sort_order) FROM signup_options WHERE kind = $1), 0) + 10,
		        TRUE, $7)
		RETURNING `+signupOptionCols,
		string(o.Kind), o.Slug, o.Label, o.Blurb, o.Icon, o.Category, tr))
}

// UpdateSignupOption changes the editable text fields. Kind, slug, order
// and active state are left alone (they have their own calls).
func (s *Store) UpdateSignupOption(ctx context.Context, o domain.SignupOption) (domain.SignupOption, error) {
	tr, err := json.Marshal(o.Translations)
	if err != nil {
		return o, wrapErr("UpdateSignupOption: encode json", err)
	}
	out, err := scanSignupOption(s.Pool.QueryRow(ctx, `
		UPDATE signup_options
		   SET label=$3, blurb=$4, icon=$5, category=$6, translations=$7, updated_at=now()
		 WHERE kind=$1 AND slug=$2
		RETURNING `+signupOptionCols,
		string(o.Kind), o.Slug, o.Label, o.Blurb, o.Icon, o.Category, tr))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// SetSignupOptionActive archives (false) or restores (true) an option.
func (s *Store) SetSignupOptionActive(ctx context.Context, kind domain.SignupOptionKind, slug string, active bool) (domain.SignupOption, error) {
	out, err := scanSignupOption(s.Pool.QueryRow(ctx, `
		UPDATE signup_options SET active=$3, updated_at=now()
		 WHERE kind=$1 AND slug=$2
		RETURNING `+signupOptionCols, string(kind), slug, active))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// ReorderSignupOptions sets the order of a kind's options to slugs, which
// must name every option of that kind exactly once (archived ones too), so
// a stale admin page can't silently drop or duplicate positions.
func (s *Store) ReorderSignupOptions(ctx context.Context, kind domain.SignupOptionKind, slugs []string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("ReorderSignupOptions: begin transaction", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// Lock the kind's rows so two reorders can't interleave.
	rows, err := tx.Query(ctx, `SELECT slug FROM signup_options WHERE kind=$1 FOR UPDATE`, string(kind))
	if err != nil {
		return wrapErr("ReorderSignupOptions: select from signup_options", err)
	}
	have := map[string]bool{}
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			rows.Close()
			return wrapErr("ReorderSignupOptions: read row", err)
		}
		have[slug] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return wrapErr("ReorderSignupOptions: read rows", err)
	}
	if len(slugs) != len(have) {
		return fmt.Errorf("%w: the list has %d options, expected %d", ErrSignupOrderMismatch, len(slugs), len(have))
	}
	seen := map[string]bool{}
	for _, slug := range slugs {
		if !have[slug] || seen[slug] {
			return fmt.Errorf("%w: %q is unknown or repeated", ErrSignupOrderMismatch, slug)
		}
		seen[slug] = true
	}
	for i, slug := range slugs {
		if _, err := tx.Exec(ctx,
			`UPDATE signup_options SET sort_order=$3, updated_at=now() WHERE kind=$1 AND slug=$2 AND sort_order<>$3`,
			string(kind), slug, (i+1)*10); err != nil {
			return wrapErr("ReorderSignupOptions: update signup_options", err)
		}
	}
	return wrapErr("ReorderSignupOptions: commit", tx.Commit(ctx))
}
