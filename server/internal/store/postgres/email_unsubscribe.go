package postgres

import (
	"context"
	"fmt"
)

// Unsubscribable reports whether mail of this category can be turned off
// with the one-click List-Unsubscribe link. Security and transactional
// mail (resets, receipts, bookings) always goes out.
func Unsubscribable(category string) bool {
	return category == EmailNotification || category == EmailMarketing
}

// AddEmailUnsubscribe records that the user wants no more email of this
// category. Doing it twice is a no-op, and a user that no longer exists
// is ignored (there is no one left to email).
func (s *Store) AddEmailUnsubscribe(ctx context.Context, userID, category, source string) error {
	if !Unsubscribable(category) {
		return fmt.Errorf("store: %q email can't be unsubscribed from", category)
	}
	if len(source) > 50 {
		source = source[:50]
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO email_unsubscribes (user_id, category, source)
		SELECT $1, $2, $3 WHERE EXISTS (SELECT 1 FROM users WHERE id = $1)
		ON CONFLICT (user_id, category) DO NOTHING`, userID, category, source)
	return err
}

// EmailUnsubscribed reports whether the user turned off email of this
// category. It is always false for categories that can't be turned off.
func (s *Store) EmailUnsubscribed(ctx context.Context, userID, category string) (bool, error) {
	if userID == "" || !Unsubscribable(category) {
		return false, nil
	}
	var out bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM email_unsubscribes WHERE user_id = $1 AND category = $2)`,
		userID, category).Scan(&out)
	return out, err
}
