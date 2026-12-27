-- Vendor tiers: an admin puts every vendor into one tier (a package in the
-- admin package catalogue, platform_settings 'vendor_packages'), which sets
-- the price the vendor pays and the plan limits. vendors.tier holds the
-- tier's slug. Paying no longer changes it and a lapsed payment no longer
-- moves the vendor anywhere: only an admin changes a tier.
--
-- Every change is kept here with when it happened and who made it, for the
-- admin vendor detail's tier history. source says how it was made:
--   approval  picked while approving the vendor
--   admin     changed on the vendor's detail page
--   bulk      moved with other vendors from the vendors list
--   backfill  set by migration 201 for a vendor whose tier wasn't valid
CREATE TABLE vendor_tier_changes (
    id          BIGSERIAL PRIMARY KEY,
    vendor_id   TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    from_tier   TEXT NOT NULL DEFAULT '',
    to_tier     TEXT NOT NULL,
    source      TEXT NOT NULL CHECK (source IN ('approval','admin','bulk','backfill')),
    reason      TEXT NOT NULL DEFAULT '',
    -- The admin who made it; NULL for the backfill (and kept as NULL if the
    -- admin's account is later deleted, with their email and name below).
    changed_by       TEXT REFERENCES users(id) ON DELETE SET NULL,
    changed_by_email TEXT NOT NULL DEFAULT '',
    changed_by_name  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX vendor_tier_changes_vendor_idx ON vendor_tier_changes (vendor_id, created_at DESC);
