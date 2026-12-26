-- Retention emails (email plan E16): "We miss you" to travellers, growth
-- tips broadcasts to vendors and the monthly vendor statement.

-- The last "We miss you" each traveller got, and the activity it answered
-- (their last sign-in at the time). A traveller gets another only after
-- they come back (newer activity) and go quiet again, so one quiet spell
-- means one email.
CREATE TABLE IF NOT EXISTS traveller_winback_sends (
    user_id        TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    last_active_at TIMESTAMPTZ NOT NULL,
    sent_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS traveller_winback_sends_sent_idx ON traveller_winback_sends (sent_at);

-- One row per vendor per statement month, inserted before the email is
-- queued, so the hourly scheduler and restarts can't send a month twice.
CREATE TABLE IF NOT EXISTS vendor_statement_sends (
    vendor_id TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    month     DATE NOT NULL, -- first day of the month, Sri Lankan time
    sent_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (vendor_id, month)
);

-- Growth tips an admin wrote for vendors. The worker fans a queued one out
-- to every approved business whose owner turned Growth tips on; each email
-- is keyed by broadcast and vendor, so a pass that is interrupted and run
-- again never emails anyone twice.
CREATE TABLE IF NOT EXISTS vendor_tip_broadcasts (
    id           TEXT PRIMARY KEY,
    subject      TEXT NOT NULL,
    body         TEXT NOT NULL,
    button_label TEXT NOT NULL DEFAULT '',
    button_url   TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'sending', 'sent', 'failed')),
    recipients   INT NOT NULL DEFAULT 0,
    error        TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at   TIMESTAMPTZ,
    finished_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS vendor_tip_broadcasts_status_idx ON vendor_tip_broadcasts (status, created_at);
