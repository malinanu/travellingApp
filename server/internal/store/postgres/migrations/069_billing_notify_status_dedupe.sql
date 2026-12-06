-- PayHere can send several notifies for one payment_id as its status moves
-- (pending 0 -> success 2, or success 2 -> chargeback -3). The ledger used to
-- dedupe on (provider, provider_payment_id) alone, so the later status was
-- dropped as a duplicate: a plan paid after a pending notify never activated,
-- and chargebacks were ignored. Dedupe on the status as well; PayHere's
-- retries of the same notify still collapse to one row.
DROP INDEX IF EXISTS payment_transactions_provider_payment_idx;
CREATE UNIQUE INDEX IF NOT EXISTS payment_transactions_provider_payment_status_idx
    ON payment_transactions (provider, provider_payment_id, status_code)
    WHERE provider_payment_id IS NOT NULL;
