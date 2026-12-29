package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// PendingUpload is a presigned upload the server issued and hasn't yet seen
// confirmed.
type PendingUpload struct {
	ObjectKey  string
	UploadedBy string
	OwnerType  string
	OwnerID    string
	Role       string
	ExpiresAt  time.Time
}

// InsertPendingUpload records an issued presign, and clears the caller's
// expired ones so the table doesn't grow from abandoned uploads.
func (s *Store) InsertPendingUpload(ctx context.Context, p PendingUpload) error {
	if _, err := s.Pool.Exec(ctx,
		`DELETE FROM pending_uploads WHERE uploaded_by=$1 AND expires_at < now()`, p.UploadedBy); err != nil {
		return wrapErr("InsertPendingUpload: delete from pending_uploads", err)
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO pending_uploads (object_key, uploaded_by, owner_type, owner_id, role, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6)`,
		p.ObjectKey, p.UploadedBy, p.OwnerType, p.OwnerID, p.Role, p.ExpiresAt)
	return wrapErr("InsertPendingUpload: insert into pending_uploads", err)
}

// ConsumePendingUpload atomically removes and returns the unexpired pending
// upload for key issued to userID. ErrNotFound means the key was never
// issued to this user, has expired, or was already confirmed.
func (s *Store) ConsumePendingUpload(ctx context.Context, key, userID string) (PendingUpload, error) {
	var p PendingUpload
	err := s.Pool.QueryRow(ctx, `
		DELETE FROM pending_uploads
		WHERE object_key=$1 AND uploaded_by=$2 AND expires_at > now()
		RETURNING object_key, uploaded_by, owner_type, owner_id, role, expires_at`,
		key, userID).Scan(&p.ObjectKey, &p.UploadedBy, &p.OwnerType, &p.OwnerID, &p.Role, &p.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, wrapErr("ConsumePendingUpload: delete from pending_uploads", err)
}

// MediaKeyExists reports whether a media row already points at key.
func (s *Store) MediaKeyExists(ctx context.Context, key string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM media WHERE object_key=$1)`, key).Scan(&ok)
	return ok, wrapErr("MediaKeyExists: select", err)
}

// SetPaymentFailed marks a still-open payment failed (e.g. a declined
// saved-card charge), which frees the booking for another attempt.
func (s *Store) SetPaymentFailed(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE payments SET status='failed', updated_at=now() WHERE id=$1 AND status='created'`, id)
	return wrapErr("SetPaymentFailed: update payments", err)
}

// ResetPasswordWithToken applies a password reset in one transaction:
// consumes the reset token (failing with ErrNotFound if a concurrent request
// already used it), sets the password, invalidates every other outstanding
// reset token for the user, and signs the user out everywhere, so a stolen
// refresh token stops working once the owner resets.
func (s *Store) ResetPasswordWithToken(ctx context.Context, tokenID, userID, passwordHash string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("ResetPasswordWithToken: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx,
		`DELETE FROM password_reset_tokens WHERE id=$1 AND user_id=$2 AND used_at IS NULL AND expires_at > now()`,
		tokenID, userID)
	if err != nil {
		return wrapErr("ResetPasswordWithToken: delete from password_reset_tokens", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := revokeUserTx(ctx, tx, userID, passwordHash); err != nil {
		return err
	}
	return wrapErr("ResetPasswordWithToken: commit", tx.Commit(ctx))
}

// SetPasswordAndSignOut sets a password and ends every session and reset
// token for the user (used when an operator or the boot seed sets one).
func (s *Store) SetPasswordAndSignOut(ctx context.Context, userID, passwordHash string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetPasswordAndSignOut: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if err := revokeUserTx(ctx, tx, userID, passwordHash); err != nil {
		return err
	}
	return wrapErr("SetPasswordAndSignOut: commit", tx.Commit(ctx))
}

func revokeUserTx(ctx context.Context, tx pgx.Tx, userID, passwordHash string) error {
	tag, err := tx.Exec(ctx,
		`UPDATE users SET password_hash=$2, token_version=token_version+1 WHERE id=$1`, userID, passwordHash)
	if err != nil {
		return wrapErr("revokeUserTx: update users", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	for _, q := range []string{
		`DELETE FROM password_reset_tokens WHERE user_id=$1`,
		`UPDATE user_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`,
		`DELETE FROM user_push_tokens WHERE user_id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, userID); err != nil {
			return wrapErr("revokeUserTx: exec", err)
		}
	}
	return nil
}

// GroupMutualMembers returns which of memberIDs have ownerID in their own
// group's member list. A group lists people without asking them, so only a
// mutual listing counts as consent to share contact details and location.
func (s *Store) GroupMutualMembers(ctx context.Context, ownerID string, memberIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(memberIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT owner_id FROM groups
		WHERE owner_id = ANY($1) AND member_ids ? $2`, memberIDs, ownerID)
	if err != nil {
		return nil, wrapErr("GroupMutualMembers: select from groups", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("GroupMutualMembers: read row", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// TokenState returns the user's token_version and whether sessionID (when
// given) is still live, in one query, for the per-request auth check. A
// session that was signed out or revoked from another device ends its access
// tokens immediately rather than when they expire.
func (s *Store) TokenState(ctx context.Context, userID, sessionID string) (version int, sessionLive bool, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT u.token_version,
		       $2 = '' OR EXISTS (SELECT 1 FROM user_sessions s WHERE s.id=$2 AND s.user_id=u.id AND s.revoked_at IS NULL)
		FROM users u WHERE u.id=$1`, userID, sessionID).Scan(&version, &sessionLive)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	return version, sessionLive, wrapErr("TokenState: select from users", err)
}
