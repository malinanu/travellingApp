-- Email log and suppression list (email system phase 1).
--
-- Every email goes through email_messages: the row is written in the same
-- transaction that queues its River job (the job carries only the id), so
-- what was sent, to whom, and what happened to it can be looked up later.
-- Bodies are cleared after 30 days by the email_retention task; the row
-- itself stays a year.
CREATE TABLE IF NOT EXISTS email_messages (
    id                  TEXT PRIMARY KEY,
    email_key           TEXT NOT NULL,
    category            TEXT NOT NULL CHECK (category IN ('security', 'transactional', 'notification')),
    to_address          TEXT NOT NULL,
    to_user_id          TEXT,
    subject             TEXT NOT NULL,
    html                TEXT NOT NULL DEFAULT '',
    text_body           TEXT NOT NULL DEFAULT '',
    idempotency_key     TEXT NOT NULL UNIQUE,
    status              TEXT NOT NULL DEFAULT 'queued' CHECK (status IN (
                            'queued', 'sent', 'delivery_delayed', 'delivered', 'bounced',
                            'complained', 'failed', 'suppressed', 'skipped')),
    provider            TEXT NOT NULL DEFAULT '',
    provider_message_id TEXT,
    error               TEXT NOT NULL DEFAULT '',
    detail              TEXT NOT NULL DEFAULT '',
    attempts            INT NOT NULL DEFAULT 0,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at             TIMESTAMPTZ,
    delivered_at        TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    bodies_cleared_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS email_messages_created_idx ON email_messages (created_at DESC);
CREATE INDEX IF NOT EXISTS email_messages_to_idx ON email_messages (lower(to_address), created_at DESC);
CREATE INDEX IF NOT EXISTS email_messages_status_idx ON email_messages (status, created_at DESC);
CREATE INDEX IF NOT EXISTS email_messages_key_idx ON email_messages (email_key, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS email_messages_provider_id_idx ON email_messages (provider_message_id)
    WHERE provider_message_id IS NOT NULL;

-- Addresses Spotto must not email. A hard bounce or a manual entry blocks
-- every email; a spam complaint blocks all but security email (password
-- reset, sign-in changes), which the person may still need.
CREATE TABLE IF NOT EXISTS email_suppressions (
    address    TEXT PRIMARY KEY CHECK (address = lower(address)),
    reason     TEXT NOT NULL CHECK (reason IN ('hard_bounce', 'complaint', 'manual')),
    source     TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    created_by TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
