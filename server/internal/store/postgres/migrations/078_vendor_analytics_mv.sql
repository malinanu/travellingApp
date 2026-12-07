-- Pre-aggregated daily vendor interaction stats for fast vendor analytics.
CREATE MATERIALIZED VIEW IF NOT EXISTS mv_vendor_daily_stats AS
SELECT
    vendor_id,
    (created_at AT TIME ZONE 'Asia/Colombo')::date AS day,
    COUNT(*) FILTER (WHERE kind = 'impression') AS impressions,
    COUNT(*) FILTER (WHERE kind = 'profile_view') AS profile_views,
    COUNT(*) FILTER (WHERE kind = 'directions') AS directions,
    COUNT(*) FILTER (WHERE kind IN ('call', 'website', 'social')) AS contacts,
    COUNT(*) FILTER (WHERE kind = 'offer_view') AS offer_views
FROM place_events
WHERE vendor_id IS NOT NULL
GROUP BY vendor_id, (created_at AT TIME ZONE 'Asia/Colombo')::date;

CREATE UNIQUE INDEX IF NOT EXISTS mv_vendor_daily_stats_uidx
    ON mv_vendor_daily_stats (vendor_id, day);
