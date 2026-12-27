-- 199_deal_coupon_scans.sql
-- Deals 3/8: staff scan the customer's coupon QR to confirm a visit.
--
-- claims.redeemed_by is the vendor team member who scanned (confirmed) the
-- coupon; claims.redeemed_at (existing) is when.
-- deal_scans keeps every coupon scan at the counter, counted or refused,
-- with why (already_redeemed, outside_window, wrong_vendor, expired,
-- unknown...), so a refused scan can be looked into and repeated unknown
-- codes from one account can be spotted.

ALTER TABLE claims ADD COLUMN IF NOT EXISTS redeemed_by TEXT;

CREATE TABLE IF NOT EXISTS deal_scans (
    id         BIGSERIAL PRIMARY KEY,
    vendor_id  TEXT NOT NULL,
    scanned_by TEXT NOT NULL DEFAULT '',
    claim_id   TEXT,
    result     TEXT NOT NULL,
    via        TEXT NOT NULL DEFAULT '', -- 'qr' (DEAL- token) or 'code' (typed SPOTTO- code)
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS deal_scans_vendor_idx ON deal_scans (vendor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS deal_scans_claim_idx ON deal_scans (claim_id) WHERE claim_id IS NOT NULL;
