-- Payment notifications (PayHere, PayPal and other gateway webhooks) that
-- were turned away before anything was applied: a bad signature, a form
-- that couldn't be read, an unknown order or an amount that didn't match.
-- Finance reads them in admin; housekeeping prunes them after 90 days.
-- Only the fields needed to trace a notification are kept, never the body.
CREATE TABLE IF NOT EXISTS payment_webhook_rejections (
    id          BIGSERIAL PRIMARY KEY,
    endpoint    TEXT NOT NULL,                -- bookings, billing, purchases
    gateway     TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL,                -- bad_signature, bad_request, ...
    detail      TEXT NOT NULL DEFAULT '',
    order_ref   TEXT NOT NULL DEFAULT '',
    remote_ip   TEXT NOT NULL DEFAULT '',
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS payment_webhook_rejections_received_idx ON payment_webhook_rejections (received_at DESC);
