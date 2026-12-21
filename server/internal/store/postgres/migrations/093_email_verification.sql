-- Email verification (email plan E6, T1).
--
-- email_verified_at is set when the user opens the link Spotto mails after
-- a password sign-up or an email change, or straight away when Google or
-- Apple vouched for the address. Changing the email clears it. Nothing is
-- blocked on it yet; the apps can read emailVerified and prompt.
--
-- Existing accounts start unverified: there is no record of which of them
-- ever confirmed their address.
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ;

-- One row per link sent. The token itself is never stored, only its
-- SHA-256, like password_reset_tokens. email is the address the link was
-- sent to: a link only verifies the account while that is still its email.
CREATE TABLE IF NOT EXISTS email_verification_tokens (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS email_verification_tokens_user_idx ON email_verification_tokens (user_id, created_at DESC);
