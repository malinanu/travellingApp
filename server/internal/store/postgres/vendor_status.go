package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ChangeVendorStatus sets a vendor's status and returns the status it had
// before, read under the same row lock, so two admins pressing the same
// button at once see one change and one no-op (and only one email goes
// out). ErrNotFound if there is no such vendor.
func (s *Store) ChangeVendorStatus(ctx context.Context, id string, status domain.VendorStatus) (domain.VendorStatus, error) {
	var prev domain.VendorStatus
	err := s.Pool.QueryRow(ctx, `
		WITH old AS (SELECT id, status FROM vendors WHERE id = $1 FOR UPDATE)
		UPDATE vendors v SET status = $2 FROM old WHERE v.id = old.id
		RETURNING old.status`, id, status).Scan(&prev)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return prev, wrapErr("ChangeVendorStatus: update vendors", err)
}
