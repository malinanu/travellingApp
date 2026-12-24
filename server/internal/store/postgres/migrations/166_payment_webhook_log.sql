-- Every payment notification (PayHere billing, booking and purchase
-- notifies, PayHere and PayPal), not only the rejected ones: what came in
-- (secrets masked), whether its signature checked out, what it matched
-- and what the API did with it. Finance reads it in admin and can replay a
-- notification that wasn't applied; replays go back through the same
-- handler, so a notification already applied is never applied twice.
--
-- replay_enc is the original request (headers and body), AES-GCM sealed
-- with the server's encryption key. It is kept only while the entry can
-- still be replayed (not applied, duplicate or ignored) and cleared once a
-- replay applies it. Housekeeping deletes rows past
-- WEBHOOK_LOG_RETENTION_DAYS (default 90).
CREATE TABLE IF NOT EXISTS payment_webhook_log (
    id                  BIGSERIAL PRIMARY KEY,
    endpoint            TEXT NOT NULL,                  -- bookings, billing, purchases
    gateway             TEXT NOT NULL DEFAULT '',
    path                TEXT NOT NULL DEFAULT '',
    signature           TEXT NOT NULL DEFAULT 'none',   -- valid, invalid, error, none
    outcome             TEXT NOT NULL,                  -- applied, duplicate, ignored, failed, bad_signature, ...
    detail              TEXT NOT NULL DEFAULT '',
    http_status         INT NOT NULL DEFAULT 0,
    order_ref           TEXT NOT NULL DEFAULT '',
    subscription_ref    TEXT NOT NULL DEFAULT '',
    event_key           TEXT NOT NULL DEFAULT '',
    content_type        TEXT NOT NULL DEFAULT '',
    headers             JSONB NOT NULL DEFAULT '{}',    -- masked
    payload             TEXT NOT NULL DEFAULT '',       -- masked
    payload_truncated   BOOLEAN NOT NULL DEFAULT false,
    replay_enc          TEXT NOT NULL DEFAULT '',
    remote_ip           TEXT NOT NULL DEFAULT '',
    replay_of           BIGINT REFERENCES payment_webhook_log(id) ON DELETE SET NULL,
    replayed_by         TEXT NOT NULL DEFAULT '',
    replay_count        INT NOT NULL DEFAULT 0,
    last_replay_at      TIMESTAMPTZ,
    last_replay_outcome TEXT NOT NULL DEFAULT '',
    replay_started_at   TIMESTAMPTZ,
    resolved_at         TIMESTAMPTZ,
    received_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS payment_webhook_log_received_idx ON payment_webhook_log (received_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS payment_webhook_log_gateway_idx ON payment_webhook_log (gateway, received_at DESC);
CREATE INDEX IF NOT EXISTS payment_webhook_log_outcome_idx ON payment_webhook_log (outcome, received_at DESC);
CREATE INDEX IF NOT EXISTS payment_webhook_log_order_idx ON payment_webhook_log (order_ref) WHERE order_ref <> '';
CREATE INDEX IF NOT EXISTS payment_webhook_log_replay_of_idx ON payment_webhook_log (replay_of) WHERE replay_of IS NOT NULL;
