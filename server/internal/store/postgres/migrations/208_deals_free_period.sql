-- 208_deals_free_period.sql
-- Deals 6/8: track when a vendor's free period for deals ends.
--
-- The free period ends at the admin-set number of staff-scanned visits in
-- a calendar month (default 30), or the admin-set months after the
-- vendor's first deal (default 6), whichever comes first. After that a
-- vendor needs its tier's subscription for new deals; its listing stays.
--
-- vendor_free_periods keeps, per vendor:
--   first_deal_at    when its first deal went out (published or scheduled)
--   ended_at         when the free period ended; once set it stays ended
--   end_reason       'visits' or 'months'
--   warned_month     the month ('2027-01', Sri Lanka time) a heads-up about
--                    visits was sent, so it goes once a month
--   warned_days_at   when the heads-up about the months running out went
--   ended_notified_at when the vendor and admins were told it ended
--
-- Vendors that already have a deal out start their months now, so nobody
-- loses deals the day this ships.

CREATE TABLE IF NOT EXISTS vendor_free_periods (
    vendor_id         TEXT PRIMARY KEY REFERENCES vendors(id) ON DELETE CASCADE,
    first_deal_at     TIMESTAMPTZ,
    ended_at          TIMESTAMPTZ,
    end_reason        TEXT NOT NULL DEFAULT '' CHECK (end_reason IN ('', 'visits', 'months')),
    warned_month      TEXT NOT NULL DEFAULT '',
    warned_days_at    TIMESTAMPTZ,
    ended_notified_at TIMESTAMPTZ,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The hourly sweep looks at vendors whose free period is still running.
CREATE INDEX IF NOT EXISTS vendor_free_periods_open_idx ON vendor_free_periods (vendor_id)
    WHERE first_deal_at IS NOT NULL AND ended_at IS NULL;

INSERT INTO vendor_free_periods (vendor_id, first_deal_at)
SELECT DISTINCT o.vendor_id, now()
FROM offers o
WHERE o.status IN ('live', 'scheduled', 'ending', 'ended')
ON CONFLICT (vendor_id) DO NOTHING;

-- Counting a month's staff-confirmed visits (deal_scans result 'valid').
CREATE INDEX IF NOT EXISTS deal_scans_valid_idx ON deal_scans (vendor_id, created_at)
    WHERE result = 'valid';
