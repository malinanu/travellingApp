-- Traveller moderation: an admin can suspend (until a date) or ban an
-- account, and reinstate it. Non-active accounts can't sign in; their
-- sessions are revoked at the moment of the action (see
-- SetUserAccountStatus). A suspension past its date is lifted the next
-- time the account signs in (UserAccountStatus), so no scheduler is needed.
ALTER TABLE users ADD COLUMN IF NOT EXISTS account_status TEXT NOT NULL DEFAULT 'active';
ALTER TABLE users ADD COLUMN IF NOT EXISTS suspended_until TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_by TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_changed_at TIMESTAMPTZ;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_account_status_check') THEN
        ALTER TABLE users ADD CONSTRAINT users_account_status_check
            CHECK (account_status IN ('active', 'suspended', 'banned'));
    END IF;
END
$$;

CREATE INDEX IF NOT EXISTS users_account_status_idx ON users (account_status) WHERE account_status <> 'active';

-- A banned author's reviews and photos can be hidden in one step and shown
-- again on reinstate. Reviews get a hidden_at stamp; photos move to the new
-- 'hidden' media status, which every public media query already skips
-- (they all filter status = 'ready').
ALTER TABLE reviews ADD COLUMN IF NOT EXISTS hidden_at TIMESTAMPTZ;
ALTER TABLE media DROP CONSTRAINT IF EXISTS media_status_check;
ALTER TABLE media ADD CONSTRAINT media_status_check CHECK (status IN ('ready', 'hidden')) NOT VALID;
