-- The admin growth chart (AdminGrowthSeries) counts the last 30 days to 12
-- weeks of each table. These indexes let it read just that window instead
-- of scanning every row ever written.
CREATE INDEX IF NOT EXISTS users_created_at_idx ON users (created_at);
CREATE INDEX IF NOT EXISTS place_events_created_user_idx ON place_events (created_at, user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS claims_claimed_at_idx ON claims (claimed_at);
CREATE INDEX IF NOT EXISTS claims_redeemed_at_idx ON claims (redeemed_at) WHERE redeemed_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS payment_transactions_succeeded_created_idx ON payment_transactions (created_at) WHERE status = 'succeeded';
