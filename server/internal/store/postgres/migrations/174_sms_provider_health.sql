-- SMS and WhatsApp code log, provider failure rates and the text.lk
-- balance check (BG16, internal/http/sms_health.go).
--
-- message_sends already holds one row per send (kind, channel, provider,
-- result, error; never the code). This adds an index for the per-provider
-- failure rates and the admin send log, and a table for the last balance
-- reading of each SMS provider that reports one (text.lk today).
CREATE INDEX IF NOT EXISTS message_sends_provider_created_idx
    ON message_sends (provider, created_at DESC);

-- Last result of the scheduled task textlk_balance.
CREATE TABLE IF NOT EXISTS sms_balance_health (
    provider     TEXT PRIMARY KEY,
    state        TEXT NOT NULL,               -- ok | low | error | not_configured
    balance      DOUBLE PRECISION,            -- parsed amount; NULL when unreadable
    balance_text TEXT NOT NULL DEFAULT '',    -- as the provider wrote it
    threshold    DOUBLE PRECISION NOT NULL DEFAULT 0,
    detail       TEXT NOT NULL DEFAULT '',
    checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    state_since  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT sms_balance_health_state_check
        CHECK (state IN ('ok', 'low', 'error', 'not_configured'))
);
