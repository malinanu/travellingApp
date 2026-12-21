-- Exchange rates fetched from a public source by the worker's fx_refresh
-- task. Finance sees them beside the rate it set; the task applies one
-- itself only to keep an existing rate from going stale (see fx_refresh.go).
CREATE TABLE IF NOT EXISTS fx_rate_suggestions (
    currency            TEXT PRIMARY KEY CHECK (currency ~ '^[A-Z]{3}$'),
    lkr_per_unit_micros BIGINT NOT NULL CHECK (lkr_per_unit_micros > 0),
    source              TEXT NOT NULL DEFAULT '',
    fetched_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
