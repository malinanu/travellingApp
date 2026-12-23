package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// EmailVerificationToken is one confirm-your-email link.
type EmailVerificationToken struct {
	ID        string
	UserID    string
	Email     string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// CreateEmailVerificationToken stores a new link for the user, for the
// given address, and drops the user's earlier links and anyone's expired
// ones, so only the newest link works.
func (s *Store) CreateEmailVerificationToken(ctx context.Context, id, userID, email, tokenHash string, expiresAt time.Time) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM email_verification_tokens WHERE user_id = $1 OR expires_at < now()`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO email_verification_tokens (id, user_id, email, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5)`, id, userID, email, tokenHash, expiresAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// LatestEmailVerificationSentAt is when the user's newest link was made,
// or nil if there is none. Used to slow down resend requests.
func (s *Store) LatestEmailVerificationSentAt(ctx context.Context, userID string) (*time.Time, error) {
	var at *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT max(created_at) FROM email_verification_tokens WHERE user_id = $1`, userID).Scan(&at)
	return at, err
}

// ErrEmailVerificationStale is returned when a link was sent to an address
// the account no longer uses.
var ErrEmailVerificationStale = errors.New("email verification link is for an earlier address")

// VerifyEmailByTokenHash confirms the account the link was sent for, if
// the link has not expired and the account's email is still the address
// it was sent to. It returns the user id. An unknown or expired link is
// ErrNotFound; a link for an address the account has since left is
// ErrEmailVerificationStale. Either way the link is used up.
func (s *Store) VerifyEmailByTokenHash(ctx context.Context, tokenHash string) (string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var t EmailVerificationToken
	err = tx.QueryRow(ctx, `DELETE FROM email_verification_tokens WHERE token_hash = $1
		RETURNING id, user_id, email, expires_at, created_at`, tokenHash).
		Scan(&t.ID, &t.UserID, &t.Email, &t.ExpiresAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if time.Now().After(t.ExpiresAt) {
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return "", ErrNotFound
	}
	tag, err := tx.Exec(ctx, `UPDATE users SET email_verified_at = COALESCE(email_verified_at, now())
		WHERE id = $1 AND lower(email) = lower($2)`, t.UserID, t.Email)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return "", ErrEmailVerificationStale
	}
	if _, err := tx.Exec(ctx, `DELETE FROM email_verification_tokens WHERE user_id = $1`, t.UserID); err != nil {
		return "", err
	}
	return t.UserID, tx.Commit(ctx)
}

// MarkEmailVerified records that a trusted identity provider (Google,
// Apple) vouched for the address, as long as it is still the account's
// email.
func (s *Store) MarkEmailVerified(ctx context.Context, userID, email string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET email_verified_at = now()
		WHERE id = $1 AND lower(email) = lower($2) AND email_verified_at IS NULL`, userID, email)
	return err
}
