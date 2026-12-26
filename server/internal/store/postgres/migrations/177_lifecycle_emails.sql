-- Lifecycle, digest and website emails (email plan E12).
--
-- email_digest_runs records that a daily digest (the vendor claims digest,
-- the ops digest) went out for a day, so the hourly pass that sends them
-- runs each one once a day. Each email also has its own idempotency key,
-- so a pass that stops half way and runs again sends nobody a second copy.
CREATE TABLE IF NOT EXISTS email_digest_runs (
    kind        TEXT NOT NULL,
    day         DATE NOT NULL,
    finished_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, day)
);

-- The claims digest counts each day's claims across all vendors.
CREATE INDEX IF NOT EXISTS claims_claimed_at_idx ON claims (claimed_at);

-- Newsletter double opt-in: a sign-up from the website gets a confirm link
-- and only counts as a subscriber once confirmed_at is set. The token is
-- stored hashed. Rows from before this change have no token and stay as
-- they were (unconfirmed).
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS confirm_token_hash TEXT;
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS confirm_expires_at TIMESTAMPTZ;
ALTER TABLE public_leads ADD COLUMN IF NOT EXISTS confirmed_at TIMESTAMPTZ;
CREATE UNIQUE INDEX IF NOT EXISTS public_leads_confirm_token_idx
    ON public_leads (confirm_token_hash) WHERE confirm_token_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS public_leads_newsletter_email_idx
    ON public_leads (lower(email)) WHERE kind = 'newsletter';
