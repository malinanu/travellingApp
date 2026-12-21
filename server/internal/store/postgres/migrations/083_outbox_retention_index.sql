-- Retention sweeps and the admin outbox view filter by status and age.
-- Without this, each hourly prune scans the whole table.
CREATE INDEX IF NOT EXISTS outbox_events_status_created_idx
    ON outbox_events (status, created_at);
