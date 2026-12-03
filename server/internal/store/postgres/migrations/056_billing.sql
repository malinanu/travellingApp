-- Real vendor billing with PayHere, replacing the fake checkout that
-- recorded "succeeded" USD payments without charging anyone.
--
-- One source of truth per vendor: vendor_subscriptions. The old
-- `subscriptions` table (seeded demo rows, Free/Premium, USD "mrr") is
-- folded into it and dropped, and vendors.tier now holds the package slug
-- (starter | growth | pro, see domain/packages.go) instead of Free/Premium.

CREATE TABLE vendor_subscriptions (
    vendor_id               TEXT PRIMARY KEY REFERENCES vendors(id) ON DELETE CASCADE,
    package_slug            TEXT NOT NULL,
    billing_interval        TEXT NOT NULL DEFAULT 'monthly' CHECK (billing_interval IN ('monthly','yearly')),
    -- pending: checkout started, no payment yet. active: paid up.
    -- past_due: a renewal failed; grace period before downgrade.
    -- cancelled: won't renew, still active until current_period_end.
    -- expired: ended, vendor is back on the free package.
    status                  TEXT NOT NULL CHECK (status IN ('pending','active','past_due','cancelled','expired')),
    amount                  INT  NOT NULL DEFAULT 0, -- whole rupees per interval
    currency                TEXT NOT NULL DEFAULT 'LKR',
    provider                TEXT NOT NULL DEFAULT 'payhere' CHECK (provider IN ('payhere','manual')),
    payhere_subscription_id TEXT,
    current_period_end      TIMESTAMPTZ,
    cancel_at_period_end    BOOLEAN NOT NULL DEFAULT false,
    last_payment_failed_at  TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX vendor_subscriptions_status_idx ON vendor_subscriptions (status, current_period_end);

-- Carry over the demo/admin "Premium" rows as manual (comped) Growth plans.
INSERT INTO vendor_subscriptions (vendor_id, package_slug, status, amount, provider, current_period_end, created_at)
SELECT DISTINCT ON (s.vendor_id) s.vendor_id, 'growth',
       CASE WHEN s.state = 'overdue' THEN 'past_due' ELSE 'active' END,
       2900, 'manual', COALESCE(s.renews_at, now() + interval '30 days'), now()
FROM subscriptions s JOIN vendors v ON v.id = s.vendor_id
WHERE s.tier = 'Premium'
ORDER BY s.vendor_id, s.renews_at DESC NULLS LAST;

DROP TABLE subscriptions;

UPDATE vendors SET tier = CASE
    WHEN id IN (SELECT vendor_id FROM vendor_subscriptions WHERE status IN ('active','past_due')) THEN 'growth'
    ELSE 'starter' END;
ALTER TABLE vendors ALTER COLUMN tier SET DEFAULT 'starter';

-- A checkout or card-tokenisation attempt. order_id is what PayHere echoes
-- back in its notify callback, so the callback can be matched to what we
-- asked for, including the exact amount and currency.
CREATE TABLE payment_orders (
    order_id         TEXT PRIMARY KEY,
    kind             TEXT NOT NULL CHECK (kind IN ('vendor_subscription','card_preapproval')),
    vendor_id        TEXT REFERENCES vendors(id) ON DELETE SET NULL,
    user_id          TEXT REFERENCES users(id) ON DELETE SET NULL,
    package_slug     TEXT,
    billing_interval TEXT,
    amount_cents     BIGINT NOT NULL, -- LKR cents; PayHere sends rupees with 2 decimals
    currency         TEXT NOT NULL DEFAULT 'LKR',
    status           TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','paid','failed','cancelled')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX payment_orders_vendor_idx ON payment_orders (vendor_id, created_at DESC);

-- Transactions are the money ledger, so they outlive the user who paid.
ALTER TABLE payment_transactions DROP CONSTRAINT IF EXISTS payment_transactions_user_id_fkey;
ALTER TABLE payment_transactions ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE payment_transactions
    ADD CONSTRAINT payment_transactions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE payment_transactions ALTER COLUMN currency SET DEFAULT 'LKR';
ALTER TABLE payment_transactions
    ADD COLUMN provider            TEXT NOT NULL DEFAULT 'payhere',
    ADD COLUMN provider_payment_id TEXT,
    ADD COLUMN order_id            TEXT REFERENCES payment_orders(order_id) ON DELETE SET NULL,
    ADD COLUMN status_code         INT,
    ADD COLUMN kind                TEXT NOT NULL DEFAULT 'vendor_subscription',
    ADD COLUMN raw                 JSONB NOT NULL DEFAULT '{}';
-- PayHere retries its notify callback; one row per PayHere payment.
CREATE UNIQUE INDEX payment_transactions_provider_payment_idx
    ON payment_transactions (provider, provider_payment_id) WHERE provider_payment_id IS NOT NULL;
CREATE INDEX payment_transactions_vendor_idx ON payment_transactions (vendor_id, created_at DESC);
-- Rows written by the old fake checkout never moved money; keep them out
-- of revenue.
DELETE FROM payment_transactions WHERE provider_payment_id IS NULL;

-- Saved cards: PayHere tokens only. The old endpoint took full card numbers
-- into our API (PCI scope) and nothing was ever charged, so those rows are
-- removed rather than migrated.
DELETE FROM payment_methods;
ALTER TABLE payment_methods
    ADD COLUMN provider   TEXT NOT NULL DEFAULT 'payhere',
    ADD COLUMN method     TEXT NOT NULL DEFAULT '', -- VISA, MASTER, AMEX ...
    ADD COLUMN token_enc  TEXT NOT NULL DEFAULT '', -- PayHere customer_token, AES-GCM encrypted
    ADD COLUMN order_id   TEXT REFERENCES payment_orders(order_id) ON DELETE SET NULL;
