package postgres

import "fmt"

// wrapErr names the store operation that failed, so a log line reads
// "CreateBooking: insert into bookings: ERROR: duplicate key ..." rather
// than the bare driver text with no hint of which query broke. %w keeps
// errors.Is and errors.As working (pgx.ErrNoRows, *pgconn.PgError,
// context.DeadlineExceeded). A nil error stays nil, so it also wraps a
// direct `return tx.Commit(ctx)`.
//
// Only errors straight from the driver, json or River are wrapped; the
// package's own sentinel errors (ErrNotFound, ErrBookingFull, ...) are
// returned as they are, because callers compare some of them with ==.
func wrapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", op, err)
}
