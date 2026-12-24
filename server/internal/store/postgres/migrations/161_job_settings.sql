-- Admin overrides for the worker's scheduled tasks (river_jobs.go,
-- job_settings.go): pause one, or run it on another interval than its
-- JOB_INTERVAL_<NAME> / code default. No row means "no override". The
-- worker re-reads this table every JOB_SETTINGS_POLL, so a change applies
-- without a redeploy.
CREATE TABLE IF NOT EXISTS job_settings (
    kind           TEXT PRIMARY KEY,           -- scheduled task name
    paused         BOOLEAN NOT NULL DEFAULT false,
    interval_secs  INT CHECK (interval_secs IS NULL OR interval_secs > 0),
    updated_by     TEXT NOT NULL DEFAULT '',   -- admin user id
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
