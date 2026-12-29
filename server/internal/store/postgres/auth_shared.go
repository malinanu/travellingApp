package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuthAttemptCount returns the failures recorded against keyHash in its
// current window (0 when there is none or it has expired).
func (s *Store) AuthAttemptCount(ctx context.Context, keyHash string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx,
		`SELECT count FROM auth_attempts WHERE key_hash = $1 AND reset_at > now()`, keyHash).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, wrapErr("AuthAttemptCount: select from auth_attempts", err)
}

// AuthAttemptRecord counts one failure against keyHash, starting a fresh
// window of the given length when the previous one has expired, and returns
// the new count. It is a single upsert, so concurrent instances can't lose
// increments.
func (s *Store) AuthAttemptRecord(ctx context.Context, keyHash string, window time.Duration) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO auth_attempts (key_hash, count, reset_at)
		VALUES ($1, 1, now() + make_interval(secs => $2))
		ON CONFLICT (key_hash) DO UPDATE SET
			count    = CASE WHEN auth_attempts.reset_at <= now() THEN 1 ELSE auth_attempts.count + 1 END,
			reset_at = CASE WHEN auth_attempts.reset_at <= now() THEN EXCLUDED.reset_at ELSE auth_attempts.reset_at END
		RETURNING count`, keyHash, window.Seconds()).Scan(&n)
	return n, wrapErr("AuthAttemptRecord: insert into auth_attempts", err)
}

// AuthAttemptReset clears keyHash's counter (after a successful attempt).
func (s *Store) AuthAttemptReset(ctx context.Context, keyHash string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM auth_attempts WHERE key_hash = $1`, keyHash)
	return wrapErr("AuthAttemptReset: delete from auth_attempts", err)
}

// PutAuthExchangeCode stores a sealed login payload under codeHash until
// expiresAt.
func (s *Store) PutAuthExchangeCode(ctx context.Context, codeHash string, sealed []byte, expiresAt time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO auth_exchange_codes (code_hash, payload, expires_at) VALUES ($1, $2, $3)`,
		codeHash, sealed, expiresAt)
	return wrapErr("PutAuthExchangeCode: insert into auth_exchange_codes", err)
}

// TakeAuthExchangeCode deletes codeHash and returns its payload if it had not
// expired. The delete-returning makes a code redeemable exactly once even
// when two instances race.
func (s *Store) TakeAuthExchangeCode(ctx context.Context, codeHash string) ([]byte, bool, error) {
	var sealed []byte
	var expiresAt time.Time
	err := s.Pool.QueryRow(ctx,
		`DELETE FROM auth_exchange_codes WHERE code_hash = $1 RETURNING payload, expires_at`, codeHash).
		Scan(&sealed, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, wrapErr("TakeAuthExchangeCode: delete from auth_exchange_codes", err)
	}
	if !time.Now().Before(expiresAt) {
		return nil, false, nil
	}
	return sealed, true, nil
}

// PruneAuthState deletes expired attempt windows and exchange codes.
func (s *Store) PruneAuthState(ctx context.Context, now time.Time) (int64, error) {
	a, err := s.Pool.Exec(ctx, `DELETE FROM auth_attempts WHERE reset_at <= $1`, now)
	if err != nil {
		return 0, wrapErr("PruneAuthState: delete from auth_attempts", err)
	}
	c, err := s.Pool.Exec(ctx, `DELETE FROM auth_exchange_codes WHERE expires_at <= $1`, now)
	if err != nil {
		return a.RowsAffected(), wrapErr("PruneAuthState: delete from auth_exchange_codes", err)
	}
	return a.RowsAffected() + c.RowsAffected(), nil
}
