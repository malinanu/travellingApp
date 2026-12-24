-- Payout run history and the once-per-week guard (BG9).
--
-- Every automatic payout run (the Monday 03:00 run, or the catch-up that
-- replaces it when the worker was down) and every "Run now" from admin
-- leaves a row here, so finance can see when drafts were made and why a
-- week has none.
--
-- period_start is the Monday 03:00 (Sri Lanka) slot an automatic run
-- belongs to; it is NULL for a manual run. The partial unique index lets
-- each week have at most one running or succeeded automatic run, on any
-- number of workers, so a missed week is caught up exactly once. A failed
-- run doesn't hold the week: a later attempt may claim it.
--
-- Money can't be paid twice whatever this table says: RunPayouts attaches
-- each ledger entry to one payout under a row lock.
CREATE TABLE IF NOT EXISTS payout_runs (
    id                  TEXT PRIMARY KEY,
    trigger             TEXT NOT NULL CHECK (trigger IN ('scheduled', 'catch_up', 'manual')),
    period_start        TIMESTAMPTZ,
    status              TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'succeeded', 'failed')),
    attempt             INT NOT NULL DEFAULT 1,
    started_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at         TIMESTAMPTZ,
    drafted_count       INT NOT NULL DEFAULT 0,
    drafted_total_minor BIGINT NOT NULL DEFAULT 0,
    no_account_count    INT NOT NULL DEFAULT 0,
    below_minimum_count INT NOT NULL DEFAULT 0,
    error               TEXT NOT NULL DEFAULT '',
    triggered_by        TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS payout_runs_one_per_period
    ON payout_runs (period_start)
    WHERE period_start IS NOT NULL AND status IN ('running', 'succeeded');

CREATE INDEX IF NOT EXISTS payout_runs_started_idx ON payout_runs (started_at DESC);

-- Which run drafted a payout (NULL for payouts drafted before this table).
ALTER TABLE payouts ADD COLUMN IF NOT EXISTS run_id TEXT REFERENCES payout_runs(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS payouts_run_id_idx ON payouts (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payouts_created_at_idx ON payouts (created_at);
