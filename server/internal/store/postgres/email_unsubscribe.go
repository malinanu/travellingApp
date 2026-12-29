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
	return wrapErr("AddEmailUnsubscribe: insert into email_unsubscribes", err)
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
	return out, wrapErr("EmailUnsubscribed: select", err)
}

// RemoveEmailUnsubscribe turns email of this category back on for the
// user (re-subscribe, or undo right after unsubscribing). Doing it when
// nothing was turned off is a no-op.
func (s *Store) RemoveEmailUnsubscribe(ctx context.Context, userID, category string) error {
	if !Unsubscribable(category) {
		return fmt.Errorf("store: %q email can't be unsubscribed from", category)
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM email_unsubscribes WHERE user_id = $1 AND category = $2`, userID, category)
	return wrapErr("RemoveEmailUnsubscribe: delete from email_unsubscribes", err)
}

// EmailUnsubscribedCategories returns the categories the user turned off.
func (s *Store) EmailUnsubscribedCategories(ctx context.Context, userID string) (map[string]bool, error) {
	rows, err := s.Pool.Query(ctx, `SELECT category FROM email_unsubscribes WHERE user_id = $1`, userID)
	if err != nil {
		return nil, wrapErr("EmailUnsubscribedCategories: select from email_unsubscribes", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, wrapErr("EmailUnsubscribedCategories: read row", err)
		}
		out[c] = true
	}
	return out, rows.Err()
}

// notifyPrefColumns are the users columns behind the vendor account page's
// notification toggles, by preference name. Only these can be set by
// SetNotificationPref.
var notifyPrefColumns = map[string]string{
	"redemptions":   "notify_redemptions",
	"reviews":       "notify_reviews",
	"payouts":       "notify_payouts",
	"growth_tips":   "notify_growth_tips",
	"weekly_report": "notify_weekly_report",
}

// IsNotifyPref reports whether pref names one of the users notify_* toggles.
func IsNotifyPref(pref string) bool {
	_, ok := notifyPrefColumns[pref]
	return ok
}

// SetNotificationPref turns one notification toggle on or off, leaving
// the others as they are (an unsubscribe link changes only its own).
func (s *Store) SetNotificationPref(ctx context.Context, userID, pref string, on bool) error {
	col, ok := notifyPrefColumns[pref]
	if !ok {
		return fmt.Errorf("store: unknown notification preference %q", pref)
	}
	// col comes from the fixed map above, never from the caller.
	_, err := s.Pool.Exec(ctx, `UPDATE users SET `+col+` = $2 WHERE id = $1`, userID, on)
	return wrapErr("SetNotificationPref: exec", err)
}
