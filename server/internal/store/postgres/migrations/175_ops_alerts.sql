-- Internal alerts (background jobs plan BG15, ops_alerts.go).
--
-- ops_alert_settings: one row per alert or channel an admin has switched
-- on or off on the Background jobs page. A key with no row uses the code
-- default (every alert and both channels on). Keys are alert names (for
-- example job_failures) and channel.email / channel.telegram.
CREATE TABLE IF NOT EXISTS ops_alert_settings (
    alert_key  TEXT PRIMARY KEY,
    enabled    BOOLEAN NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',   -- admin user id
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ops_alert_state: what the ops_alerts task last saw and sent for each
-- alert, so a problem is announced once (and again every OPS_ALERT_REPEAT
-- while it lasts) instead of on every pass. items holds the keys of the
-- things that were wrong (failed job ids, problem codes, a payout run id),
-- so only something new sends again. One small row per alert.
CREATE TABLE IF NOT EXISTS ops_alert_state (
    alert_key    TEXT PRIMARY KEY,
    active       BOOLEAN NOT NULL DEFAULT false,
    items        TEXT[] NOT NULL DEFAULT '{}',
    detail       TEXT NOT NULL DEFAULT '',
    since        TIMESTAMPTZ,              -- when it last became active
    last_sent_at TIMESTAMPTZ,
    last_error   TEXT NOT NULL DEFAULT '', -- why the last send failed, if it did
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
