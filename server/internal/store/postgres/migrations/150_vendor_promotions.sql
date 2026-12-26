-- 150_vendor_promotions.sql
-- Package promotions: profile boosts (a vendor's place is shown first among
-- sponsored places for a few days) and the included promotions a package
-- gives each Colombo calendar month, spent on a boost or on a small ad
-- campaign. Any vendor can also pay for a boost one-off, so purchases gain
-- the 'vendor_boost' purpose. Existing rows are untouched.

CREATE TABLE IF NOT EXISTS vendor_boosts (
    id           TEXT PRIMARY KEY,
    vendor_id    TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    source       TEXT NOT NULL CHECK (source IN ('included', 'paid')),
    status       TEXT NOT NULL DEFAULT 'pending_payment' CHECK (status IN ('pending_payment', 'active', 'ended', 'cancelled')),
    days         INTEGER NOT NULL CHECK (days > 0),
    starts_at    TIMESTAMPTZ,
    ends_at      TIMESTAMPTZ,
    purchase_id  TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at IS NULL OR starts_at IS NULL OR ends_at > starts_at)
);
CREATE INDEX IF NOT EXISTS vendor_boosts_vendor_idx ON vendor_boosts (vendor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS vendor_boosts_active_idx ON vendor_boosts (ends_at) WHERE status = 'active';

-- One row per included promotion spent. kind says what it went on and
-- subject_id names the boost or the ad campaign.
CREATE TABLE IF NOT EXISTS vendor_promotion_credits (
    id          TEXT PRIMARY KEY,
    vendor_id   TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('boost', 'campaign')),
    subject_id  TEXT NOT NULL,
    used_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, subject_id)
);
CREATE INDEX IF NOT EXISTS vendor_promotion_credits_vendor_idx ON vendor_promotion_credits (vendor_id, used_at DESC);

ALTER TABLE purchases DROP CONSTRAINT IF EXISTS purchases_purpose_check;
ALTER TABLE purchases ADD CONSTRAINT purchases_purpose_check
    CHECK (purpose IN ('ad_campaign', 'content', 'vendor_boost'));
