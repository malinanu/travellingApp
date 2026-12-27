-- 202_deal_used_answer.sql
-- Deals 4/8: later the same day, ask the customer "Did you use this deal?"
--
-- claims.confirmed_by_customer is the customer's own answer (true = used,
-- false = didn't), kept apart from the staff scan (status 'redeemed',
-- redeemed_at, redeemed_by): a customer's answer never counts as a
-- scanned visit, and never blocks or gives a discount.
-- claims.customer_asked_at is when the question was answered or closed,
-- so each coupon is asked once. NULL confirmed_by_customer with a
-- customer_asked_at means they closed it without answering.

ALTER TABLE claims ADD COLUMN IF NOT EXISTS confirmed_by_customer BOOLEAN;
ALTER TABLE claims ADD COLUMN IF NOT EXISTS customer_asked_at TIMESTAMPTZ;

-- The app's "still to ask" list: a traveller's recent coupons not asked yet.
CREATE INDEX IF NOT EXISTS claims_customer_ask_idx ON claims (traveller_id, claimed_at DESC)
    WHERE customer_asked_at IS NULL;
