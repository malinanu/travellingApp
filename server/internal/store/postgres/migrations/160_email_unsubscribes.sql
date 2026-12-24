-- One-click unsubscribe (RFC 8058) for optional email.
--
-- Notification and marketing email carries a signed List-Unsubscribe link.
-- Using it records a row here, and the email worker then skips that
-- category for that user. Security and transactional email (password
-- resets, receipts, bookings) are never unsubscribable and never checked
-- against this table.
CREATE TABLE IF NOT EXISTS email_unsubscribes (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category   TEXT NOT NULL CHECK (category IN ('notification', 'marketing')),
    source     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, category)
);

-- A marketing category, so mail of that kind can be logged and carry the
-- unsubscribe headers once there is any.
ALTER TABLE email_messages DROP CONSTRAINT IF EXISTS email_messages_category_check;
ALTER TABLE email_messages ADD CONSTRAINT email_messages_category_check
    CHECK (category IN ('security', 'transactional', 'notification', 'marketing'));
