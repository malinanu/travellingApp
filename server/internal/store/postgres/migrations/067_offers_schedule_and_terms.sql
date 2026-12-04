-- 067_offers_schedule_and_terms.sql
-- Adds real TIMESTAMPTZ schedule columns (starts_at / ends_at) alongside the
-- legacy display strings (start_at / end_at), plus offer terms, category, and
-- reservation_required flag.

ALTER TABLE offers ADD COLUMN IF NOT EXISTS starts_at TIMESTAMPTZ;
ALTER TABLE offers ADD COLUMN IF NOT EXISTS ends_at TIMESTAMPTZ;
ALTER TABLE offers ADD COLUMN IF NOT EXISTS terms TEXT NOT NULL DEFAULT '';
ALTER TABLE offers ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT '';
ALTER TABLE offers ADD COLUMN IF NOT EXISTS reservation_required BOOLEAN NOT NULL DEFAULT FALSE;

CREATE INDEX IF NOT EXISTS offers_schedule_status_idx
    ON offers (status, starts_at, ends_at)
    WHERE status IN ('draft', 'scheduled', 'live', 'ending');
