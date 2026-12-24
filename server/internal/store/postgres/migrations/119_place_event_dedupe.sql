-- Business performance analytics (admin sales report) and repeat-tap
-- merging.
--
-- 1. actor_key: a pseudonym for the person behind an event, kept for every
--    signed-in traveller, also those with usage analytics off. It is
--    sha256(salt || ':' || user id), with the salt below kept only in the
--    database, so it can't be turned back into a user id or matched to one
--    without the salt. It is what lets the same person's repeat taps be
--    merged and lets reports count unique visitors. user_id keeps its old
--    meaning (kept only with usage analytics on).
-- 2. counted: false for a repeat of the same kind of event by the same
--    person on the same place within the dedupe window
--    (platform_settings.analytics_dedupe_minutes, default 30). The row is
--    still written, so raw activity stays auditable, but every report and
--    dashboard counts only counted rows. Rows written before this
--    migration have no actor_key and all count.
-- 3. Events for spots no business has claimed are now kept too (see
--    InsertPlaceEvents), so staff can show an unregistered business its
--    numbers. vendor_id stays NULL on those rows.

ALTER TABLE place_events
    ADD COLUMN IF NOT EXISTS actor_key TEXT,
    ADD COLUMN IF NOT EXISTS counted BOOLEAN NOT NULL DEFAULT true;

-- The dedupe lookup: one person's recent counted events.
CREATE INDEX IF NOT EXISTS place_events_actor_recent_idx
    ON place_events (actor_key, created_at)
    WHERE actor_key IS NOT NULL AND counted;

INSERT INTO platform_settings (key, value)
VALUES ('analytics_dedupe_minutes', '30')
ON CONFLICT (key) DO NOTHING;

INSERT INTO platform_settings (key, value)
VALUES ('analytics_actor_salt',
        to_jsonb(md5(random()::text || clock_timestamp()::text) || md5(random()::text || pg_backend_pid()::text)))
ON CONFLICT (key) DO NOTHING;

-- The daily rollup counts deduped rows only, like the live queries.
DROP MATERIALIZED VIEW IF EXISTS mv_vendor_daily_stats;
CREATE MATERIALIZED VIEW mv_vendor_daily_stats AS
SELECT
    vendor_id,
    (created_at AT TIME ZONE 'Asia/Colombo')::date AS day,
    COUNT(*) FILTER (WHERE kind = 'impression') AS impressions,
    COUNT(*) FILTER (WHERE kind = 'profile_view') AS profile_views,
    COUNT(*) FILTER (WHERE kind = 'directions') AS directions,
    COUNT(*) FILTER (WHERE kind IN ('call', 'website', 'social')) AS contacts,
    COUNT(*) FILTER (WHERE kind = 'offer_view') AS offer_views
FROM place_events
WHERE vendor_id IS NOT NULL AND counted
GROUP BY vendor_id, (created_at AT TIME ZONE 'Asia/Colombo')::date;

CREATE UNIQUE INDEX IF NOT EXISTS mv_vendor_daily_stats_uidx
    ON mv_vendor_daily_stats (vendor_id, day);
