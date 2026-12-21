-- Push notifications that admins write and send to a group of app users
-- (ClickUp "Push notification composer"). The table is also the schedule:
-- a row in 'scheduled' whose scheduled_at has passed is claimed and sent.
CREATE TABLE IF NOT EXISTS push_campaigns (
    id             TEXT PRIMARY KEY,
    title          TEXT NOT NULL,
    body           TEXT NOT NULL,
    route          TEXT NOT NULL DEFAULT '',
    audience       JSONB NOT NULL DEFAULT '{}'::jsonb,
    status         TEXT NOT NULL DEFAULT 'draft'
                   CHECK (status IN ('draft', 'scheduled', 'sending', 'sent', 'cancelled', 'failed')),
    scheduled_at   TIMESTAMPTZ,
    started_at     TIMESTAMPTZ,
    finished_at    TIMESTAMPTZ,
    recipients     INT NOT NULL DEFAULT 0,
    devices        INT NOT NULL DEFAULT 0,
    sent_count     INT NOT NULL DEFAULT 0,
    failed_count   INT NOT NULL DEFAULT 0,
    removed_tokens INT NOT NULL DEFAULT 0,
    error          TEXT NOT NULL DEFAULT '',
    created_by     TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_push_campaigns_due
    ON push_campaigns (scheduled_at) WHERE status = 'scheduled';
CREATE INDEX IF NOT EXISTS idx_push_campaigns_created
    ON push_campaigns (created_at DESC);
