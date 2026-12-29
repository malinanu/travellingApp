package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// UserAccountStanding returns userID's moderation state. A suspension whose
// date has passed is lifted here first, so it ends without a scheduler: the
// next sign-in after the date simply finds the account active again.
func (s *Store) UserAccountStanding(ctx context.Context, userID string) (domain.AccountStanding, error) {
	var a domain.AccountStanding
	err := s.Pool.QueryRow(ctx, `
		WITH lifted AS (
			UPDATE users SET account_status = 'active', suspended_until = NULL,
			       status_reason = '', status_by = NULL, status_changed_at = now()
			WHERE id = $1 AND account_status = 'suspended'
			  AND suspended_until IS NOT NULL AND suspended_until <= now()
			RETURNING id
		)
		SELECT CASE WHEN EXISTS (SELECT 1 FROM lifted) THEN 'active' ELSE u.account_status END,
		       CASE WHEN EXISTS (SELECT 1 FROM lifted) THEN NULL ELSE u.suspended_until END,
		       CASE WHEN EXISTS (SELECT 1 FROM lifted) THEN '' ELSE u.status_reason END,
		       u.status_by, u.status_changed_at
		FROM users u WHERE u.id = $1`, userID).
		Scan(&a.Status, &a.SuspendedUntil, &a.Reason, &a.ChangedBy, &a.ChangedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, wrapErr("UserAccountStanding: query users", err)
}

// SetUserAccountStatus moves userID to status. Suspending or banning also
// signs the account out everywhere in the same transaction (token_version
// bump, sessions revoked, push tokens dropped), so the block takes effect at
// once rather than when the current access token expires. until is only
// kept for a suspension.
func (s *Store) SetUserAccountStatus(ctx context.Context, userID string, status domain.AccountStatus, until *time.Time, reason, byAdminID string) error {
	if status != domain.AccountSuspended {
		until = nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetUserAccountStatus: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE users SET account_status = $2, suspended_until = $3, status_reason = $4,
		       status_by = NULLIF($5, ''), status_changed_at = now()
		WHERE id = $1`, userID, string(status), until, reason, byAdminID)
	if err != nil {
		return wrapErr("SetUserAccountStatus: update users", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if status != domain.AccountActive {
		if _, err := tx.Exec(ctx, `UPDATE users SET token_version = token_version + 1 WHERE id = $1`, userID); err != nil {
			return wrapErr("SetUserAccountStatus: update users", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE user_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
			return wrapErr("SetUserAccountStatus: update user_sessions", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_push_tokens WHERE user_id = $1`, userID); err != nil {
			return wrapErr("SetUserAccountStatus: delete from user_push_tokens", err)
		}
	}
	return wrapErr("SetUserAccountStatus: commit", tx.Commit(ctx))
}

// SetUserContentHidden hides (or shows again) everything userID has posted
// publicly: their reviews and the photos they attached to reviews or
// contributed to places. Returns how many reviews and photos changed.
func (s *Store) SetUserContentHidden(ctx context.Context, userID string, hidden bool) (reviews, photos int64, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, 0, wrapErr("SetUserContentHidden: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	reviewSQL := `UPDATE reviews SET hidden_at = now() WHERE traveller_id = $1 AND hidden_at IS NULL`
	photoSQL := `UPDATE media SET status = 'hidden' WHERE uploaded_by = $1 AND role IN ('review', 'contrib') AND status = 'ready'`
	if !hidden {
		reviewSQL = `UPDATE reviews SET hidden_at = NULL WHERE traveller_id = $1 AND hidden_at IS NOT NULL`
		photoSQL = `UPDATE media SET status = 'ready' WHERE uploaded_by = $1 AND role IN ('review', 'contrib') AND status = 'hidden'`
	}
	rt, err := tx.Exec(ctx, reviewSQL, userID)
	if err != nil {
		return 0, 0, wrapErr("SetUserContentHidden: exec", err)
	}
	pt, err := tx.Exec(ctx, photoSQL, userID)
	if err != nil {
		return 0, 0, wrapErr("SetUserContentHidden: exec", err)
	}
	return rt.RowsAffected(), pt.RowsAffected(), tx.Commit(ctx)
}
