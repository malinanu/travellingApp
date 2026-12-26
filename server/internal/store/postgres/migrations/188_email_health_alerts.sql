-- Email health alerts (email plan E15).
--
-- The email_health scheduled task works out the bounce and spam-complaint
-- rates over a rolling window from email_messages. When a rate passes its
-- limit it opens an alert here (one open alert per metric at a time), the
-- ops inbox and super-admins get an email, and the Command Center shows a
-- banner until the rate falls back under the limit.
CREATE TABLE IF NOT EXISTS email_health_alerts (
    id              TEXT PRIMARY KEY,
    metric          TEXT NOT NULL CHECK (metric IN ('bounce', 'complaint')),
    threshold       DOUBLE PRECISION NOT NULL,
    rate            DOUBLE PRECISION NOT NULL,  -- latest rate seen while open
    peak_rate       DOUBLE PRECISION NOT NULL,
    sent            INT NOT NULL,               -- emails sent in the window, latest check
    affected        INT NOT NULL,               -- bounced or complained in the window, latest check
    window_secs     INT NOT NULL,
    opened_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_checked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    notified_at     TIMESTAMPTZ,
    resolved_at     TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS email_health_alerts_open_idx ON email_health_alerts (metric)
    WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS email_health_alerts_opened_idx ON email_health_alerts (opened_at DESC);
