-- 207_vendor_deal_reports.sql
-- Deals 7/8: the monthly deals report emailed to vendors.
--
-- One row per vendor per report month, inserted before the email is
-- queued, so the hourly River pass and restarts can't send a month twice
-- (the email's idempotency key backs this up). A failed send deletes its
-- row so the next pass retries.

CREATE TABLE IF NOT EXISTS vendor_deal_report_sends (
    vendor_id TEXT NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    month     DATE NOT NULL, -- first day of the month, Sri Lankan time
    sent_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (vendor_id, month)
);

-- New vs returning customers looks up each customer's earlier scanned
-- visits at the vendor.
CREATE INDEX IF NOT EXISTS claims_vendor_traveller_redeemed_idx
    ON claims (vendor_id, traveller_id, redeemed_at) WHERE status = 'redeemed';
