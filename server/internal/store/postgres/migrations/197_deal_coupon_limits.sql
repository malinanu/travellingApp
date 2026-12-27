-- 197_deal_coupon_limits.sql
-- Deals 1/8: coupon limit and time window on offers.
--
-- offers.lim (the coupon limit) and starts_at/ends_at (the schedule) exist
-- already. This adds:
--   * daily_start/daily_end: "HH:MM" Sri Lankan time, the hours a deal runs
--     each day (for example 14:00-17:00). Empty means all day.
--   * limit_per: what lim counts, 'total' (default, as before) or 'day'.
--   * claims.expires_at: when an unused coupon stops working (the end of
--     the window it was claimed in, or the deal's end).
--   * claims.period_start: the day's window a coupon of a per-day deal was
--     claimed in, so that day's coupons can be counted.
--   * claim status 'expired' for unused coupons past expires_at.

ALTER TABLE offers ADD COLUMN IF NOT EXISTS daily_start TEXT NOT NULL DEFAULT '';
ALTER TABLE offers ADD COLUMN IF NOT EXISTS daily_end   TEXT NOT NULL DEFAULT '';
ALTER TABLE offers ADD COLUMN IF NOT EXISTS limit_per   TEXT NOT NULL DEFAULT 'total';
ALTER TABLE offers ADD CONSTRAINT offers_limit_per_check
    CHECK (limit_per IN ('total', 'day')) NOT VALID;

ALTER TABLE claims ADD COLUMN IF NOT EXISTS expires_at   TIMESTAMPTZ;
ALTER TABLE claims ADD COLUMN IF NOT EXISTS period_start TIMESTAMPTZ;

ALTER TABLE claims DROP CONSTRAINT IF EXISTS claims_status_check;
ALTER TABLE claims ADD CONSTRAINT claims_status_check
    CHECK (status IN ('claimed', 'redeemed', 'void', 'expired')) NOT VALID;

-- The offer_schedules job expires unused coupons whose window ended.
CREATE INDEX IF NOT EXISTS claims_expiring_idx ON claims (expires_at)
    WHERE status = 'claimed' AND expires_at IS NOT NULL;
-- Counting a deal's coupons in use (total or for one day's window).
CREATE INDEX IF NOT EXISTS claims_offer_period_idx ON claims (offer_id, period_start)
    WHERE offer_id IS NOT NULL AND status IN ('claimed', 'redeemed');
