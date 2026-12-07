-- Performance audit (remaining low-priority & event-table indexes):
-- 1. BRIN indexes for append-only time-series event tables (tiny footprint,
--    speeds up date-range scans and retention pruning).
-- 2. Admin trigram indexes for ILIKE '%...%' search on users and offers.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Append-only event tables: BRIN on created_at.
CREATE INDEX IF NOT EXISTS place_events_created_brin_idx ON place_events USING brin (created_at);
CREATE INDEX IF NOT EXISTS ai_usage_events_created_brin_idx ON ai_usage_events USING brin (created_at);

-- Admin search trigram indexes.
CREATE INDEX IF NOT EXISTS users_email_trgm_idx ON users USING gin (email gin_trgm_ops);
CREATE INDEX IF NOT EXISTS users_name_trgm_idx ON users USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS offers_title_trgm_idx ON offers USING gin (title gin_trgm_ops);
