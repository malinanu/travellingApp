-- Last run of each scheduled task (river_jobs.go), kept past River's own
-- 24-hour retention of finished jobs so a weekly task's last run, and a
-- task that stopped running, show in the admin job-health view.
CREATE TABLE IF NOT EXISTS scheduled_task_runs (
    task           TEXT PRIMARY KEY,
    last_started_at TIMESTAMPTZ NOT NULL,
    last_ok_at     TIMESTAMPTZ,
    last_error_at  TIMESTAMPTZ,
    last_error     TEXT NOT NULL DEFAULT '',
    last_duration_ms INT NOT NULL DEFAULT 0,
    failures_in_row INT NOT NULL DEFAULT 0
);
