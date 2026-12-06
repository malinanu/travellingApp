-- 070_ads.sql
-- In-feed ads: campaigns (a vendor promoting itself or an offer, or a brand
-- promoting the venues that carry it), their creatives, the venues a brand
-- campaign points to, daily counters, per-user serving state for frequency
-- caps, and the hide list. Also the one-off purchases table shared by ad
-- campaign checkout and paid content.

CREATE TABLE IF NOT EXISTS ad_campaigns (
    id                    TEXT PRIMARY KEY,
    advertiser_vendor_id  TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    name                  TEXT NOT NULL,
    objective             TEXT NOT NULL CHECK (objective IN ('vendor', 'offer', 'brand')),
    offer_id              TEXT REFERENCES offers(id) ON DELETE SET NULL,
    status                TEXT NOT NULL DEFAULT 'draft' CHECK (status IN
                          ('draft', 'pending_review', 'pending_payment', 'scheduled', 'live', 'paused', 'ended', 'rejected')),
    reject_reason         TEXT NOT NULL DEFAULT '',
    starts_at             TIMESTAMPTZ NOT NULL,
    ends_at               TIMESTAMPTZ NOT NULL,
    placements            TEXT[] NOT NULL DEFAULT '{}',
    keywords              TEXT[] NOT NULL DEFAULT '{}',
    category_ids          TEXT[] NOT NULL DEFAULT '{}',
    region_ids            TEXT[] NOT NULL DEFAULT '{}',
    total_impressions     INTEGER NOT NULL CHECK (total_impressions > 0),
    daily_impression_cap  INTEGER NOT NULL DEFAULT 0,
    impressions_served    INTEGER NOT NULL DEFAULT 0,
    clicks                INTEGER NOT NULL DEFAULT 0,
    -- Age-restricted (alcohol): served only to users who confirmed 18+.
    adults_only           BOOLEAN NOT NULL DEFAULT FALSE,
    price_minor           BIGINT NOT NULL DEFAULT 0,
    currency              TEXT NOT NULL DEFAULT 'LKR',
    paid_at               TIMESTAMPTZ,
    payment_ref           TEXT NOT NULL DEFAULT '',
    reviewed_by           TEXT NOT NULL DEFAULT '',
    reviewed_at           TIMESTAMPTZ,
    created_by            TEXT NOT NULL DEFAULT 'vendor' CHECK (created_by IN ('vendor', 'admin')),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at)
);
CREATE INDEX IF NOT EXISTS ad_campaigns_vendor_idx ON ad_campaigns (advertiser_vendor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ad_campaigns_serving_idx ON ad_campaigns (status, starts_at, ends_at);

CREATE TABLE IF NOT EXISTS ad_creatives (
    id           TEXT PRIMARY KEY,
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('image', 'video')),
    media_url    TEXT NOT NULL,
    poster_url   TEXT NOT NULL DEFAULT '',
    headline     TEXT NOT NULL DEFAULT '',
    body         TEXT NOT NULL DEFAULT '',
    cta          TEXT NOT NULL DEFAULT 'View',
    duration_s   INTEGER NOT NULL DEFAULT 0,
    sort         INTEGER NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (kind = 'image' OR poster_url <> '')
);
CREATE INDEX IF NOT EXISTS ad_creatives_campaign_idx ON ad_creatives (campaign_id, sort);

-- The venues a campaign sends people to. A vendor/offer campaign has one
-- row (the advertiser itself); a brand campaign lists the restaurants and
-- bars that carry the brand. A venue can opt out of a brand campaign.
CREATE TABLE IF NOT EXISTS ad_campaign_venues (
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    offer_note   TEXT NOT NULL DEFAULT '',
    opted_out_at TIMESTAMPTZ,
    added_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (campaign_id, vendor_id)
);
CREATE INDEX IF NOT EXISTS ad_campaign_venues_vendor_idx ON ad_campaign_venues (vendor_id);

-- Daily counters, in Sri Lanka days. No user ids: these are what vendors
-- and admins read.
CREATE TABLE IF NOT EXISTS ad_daily (
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    day          DATE NOT NULL,
    impressions  INTEGER NOT NULL DEFAULT 0,
    clicks       INTEGER NOT NULL DEFAULT 0,
    video_views  INTEGER NOT NULL DEFAULT 0,
    hides        INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (campaign_id, day)
);

CREATE TABLE IF NOT EXISTS ad_venue_clicks (
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    vendor_id    TEXT NOT NULL,
    day          DATE NOT NULL,
    clicks       INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (campaign_id, vendor_id, day)
);

-- Serving state per user and day: the frequency cap, and proof an ad was
-- actually served before an impression or click for it is counted. Kept
-- for two days only (swept by the ad scheduler).
CREATE TABLE IF NOT EXISTS ad_serves (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    day          DATE NOT NULL,
    served       INTEGER NOT NULL DEFAULT 0,
    impressions  INTEGER NOT NULL DEFAULT 0,
    clicks       INTEGER NOT NULL DEFAULT 0,
    last_served_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, campaign_id, day)
);

CREATE TABLE IF NOT EXISTS ad_hides (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    campaign_id  TEXT NOT NULL REFERENCES ad_campaigns(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, campaign_id)
);

-- Users who confirmed they are 18 or older (age-restricted ads).
ALTER TABLE users ADD COLUMN IF NOT EXISTS adult_confirmed_at TIMESTAMPTZ;

-- One-off purchases (not bookings, not subscriptions): paying for an ad
-- campaign, or unlocking paid content.
CREATE TABLE IF NOT EXISTS purchases (
    id                  TEXT PRIMARY KEY,
    -- Kept (without the buyer) when an account is deleted: it is a payment record.
    user_id             TEXT REFERENCES users(id) ON DELETE SET NULL,
    purpose             TEXT NOT NULL CHECK (purpose IN ('ad_campaign', 'content')),
    subject_id          TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    gateway             TEXT NOT NULL,
    amount_minor        BIGINT NOT NULL CHECK (amount_minor > 0),
    currency            TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'paid', 'failed', 'refunded')),
    gateway_payment_id  TEXT NOT NULL DEFAULT '',
    checkout_url        TEXT NOT NULL DEFAULT '',
    checkout_fields     JSONB NOT NULL DEFAULT '{}',
    checkout_method     TEXT NOT NULL DEFAULT 'POST',
    paid_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS purchases_user_idx ON purchases (user_id, created_at DESC);
-- At most one paid purchase per buyer and thing bought.
CREATE UNIQUE INDEX IF NOT EXISTS purchases_one_paid_idx ON purchases (user_id, purpose, subject_id) WHERE status = 'paid';
-- A gateway payment id is only ever applied once.
CREATE UNIQUE INDEX IF NOT EXISTS purchases_gateway_payment_idx ON purchases (gateway, gateway_payment_id) WHERE gateway_payment_id <> '';
