-- Data retention (BG13, internal/http/data_retention.go): tables that only
-- grew are pruned daily, each on its own keep period (RETENTION_<NAME>_DAYS).
-- Two of them keep a daily rollup of what is deleted, so history survives
-- as counts. Storage (R2) objects that nothing references are reported
-- weekly; nothing is deleted from storage yet.

-- Daily counts of place_events, written just before a day's raw rows are
-- deleted. One row per place, day (Sri Lanka), kind and source.
CREATE TABLE IF NOT EXISTS place_event_daily (
    day           DATE NOT NULL,             -- Asia/Colombo
    place_id      TEXT NOT NULL,
    vendor_id     TEXT NOT NULL DEFAULT '',  -- '' for spots no business claimed
    kind          TEXT NOT NULL,
    source        TEXT NOT NULL DEFAULT '',
    events        INT NOT NULL DEFAULT 0,    -- every raw row
    counted       INT NOT NULL DEFAULT 0,    -- rows reports count (deduped)
    unique_actors INT NOT NULL DEFAULT 0,    -- distinct people among counted rows
    PRIMARY KEY (day, place_id, vendor_id, kind, source)
);
CREATE INDEX IF NOT EXISTS place_event_daily_vendor_idx
    ON place_event_daily (vendor_id, day) WHERE vendor_id <> '';

-- Daily totals of ai_usage_events, by Pacific day like the admin AI usage
-- chart (Gemini's quotas reset at Pacific midnight).
CREATE TABLE IF NOT EXISTS ai_usage_daily (
    day           DATE NOT NULL,             -- America/Los_Angeles
    feature       TEXT NOT NULL,
    kind          TEXT NOT NULL,
    model         TEXT NOT NULL,
    status        TEXT NOT NULL,
    requests      INT NOT NULL DEFAULT 0,
    items         BIGINT NOT NULL DEFAULT 0,
    input_tokens  BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (day, feature, kind, model, status)
);

-- What the last retention pass did per policy, for the admin page.
CREATE TABLE IF NOT EXISTS data_retention_runs (
    policy        TEXT PRIMARY KEY,
    last_run_at   TIMESTAMPTZ NOT NULL,
    last_deleted  BIGINT NOT NULL DEFAULT 0,
    total_deleted BIGINT NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT ''
);

-- Weekly report of storage objects nothing in the database points at.
CREATE TABLE IF NOT EXISTS r2_orphan_reports (
    id             BIGSERIAL PRIMARY KEY,
    started_at     TIMESTAMPTZ NOT NULL,
    finished_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    status         TEXT NOT NULL CHECK (status IN ('ok', 'error', 'skipped')),
    error          TEXT NOT NULL DEFAULT '',
    objects        BIGINT NOT NULL DEFAULT 0,
    bytes          BIGINT NOT NULL DEFAULT 0,
    referenced     BIGINT NOT NULL DEFAULT 0, -- distinct keys found in the database
    too_new        BIGINT NOT NULL DEFAULT 0, -- unreferenced but inside the grace period
    orphans        BIGINT NOT NULL DEFAULT 0,
    orphan_bytes   BIGINT NOT NULL DEFAULT 0,
    by_prefix      JSONB NOT NULL DEFAULT '[]',
    sample         JSONB NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS r2_orphan_reports_started_idx ON r2_orphan_reports (started_at DESC);
