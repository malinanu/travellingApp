-- Real vendor analytics. Until now /vendor/dashboard, /vendor/reports and
-- /vendor/growth served vendor_blobs rows that only gendata ever wrote, so
-- every number a vendor saw was invented. These tables hold what actually
-- happened; the handlers aggregate them (see vendor_analytics.go).

-- One row per traveller interaction with a place, sent in batches by the app
-- (POST /analytics/events) or written server-side (offer views).
-- vendor_id is copied from places.vendor_id at insert time so vendor rollups
-- don't need a join, and so history stays attributed if a place is relinked.
-- user_id is only kept when the traveller has usage analytics switched on
-- (users.usage_analytics); the event itself is counted either way, because
-- an anonymous count is what the vendor is paying to see.
CREATE TABLE place_events (
    id         BIGSERIAL PRIMARY KEY,
    place_id   TEXT NOT NULL,
    vendor_id  TEXT REFERENCES vendors(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN
               ('impression','profile_view','directions','call','website','social','offer_view')),
    source     TEXT NOT NULL DEFAULT '' CHECK (source IN
               ('','map','list','search','guide','trip','link','drawer')),
    user_id    TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX place_events_vendor_created_idx ON place_events (vendor_id, created_at)
    WHERE vendor_id IS NOT NULL;
CREATE INDEX place_events_place_created_idx ON place_events (place_id, created_at);

-- Flash-sale sends. Replaces growth blob flash.lastSentMins, a stored number
-- that never counted up, so after one send the button stayed locked forever.
CREATE TABLE vendor_flash_sales (
    id           BIGSERIAL PRIMARY KEY,
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    discount_pct INT NOT NULL,
    sent_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX vendor_flash_sales_vendor_idx ON vendor_flash_sales (vendor_id, sent_at DESC);

-- One row per vendor per report week, inserted before the email is sent, so
-- the hourly scheduler and API restarts can't send the same week twice.
CREATE TABLE vendor_report_sends (
    vendor_id  TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    week_start DATE NOT NULL,
    sent_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (vendor_id, week_start)
);

-- The weekly report gets its own opt-out, on by default. notify_growth_tips
-- defaults to false (005), so reusing it would have meant nobody got one.
ALTER TABLE users ADD COLUMN notify_weekly_report BOOLEAN NOT NULL DEFAULT true;

-- Check-ins are counted per vendor via places; they had no place index.
CREATE INDEX IF NOT EXISTS checkins_place_created_idx ON checkins (place_id, created_at);
