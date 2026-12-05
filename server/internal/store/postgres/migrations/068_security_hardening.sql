-- Security hardening from the 2026-12 audit.

-- Presigned uploads the server handed out. /media/confirm consumes the row,
-- so a caller can only confirm a key it was issued itself, for the owner and
-- role it was issued for (before this, any key in the bucket could be named).
CREATE TABLE IF NOT EXISTS pending_uploads (
    object_key  TEXT PRIMARY KEY,
    uploaded_by TEXT NOT NULL,
    owner_type  TEXT NOT NULL,
    owner_id    TEXT NOT NULL,
    role        TEXT NOT NULL,
    expires_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS pending_uploads_expires_idx ON pending_uploads (expires_at);

-- Thumbnail attempts are counted before decoding, so an image that kills the
-- process is not picked up again forever.
ALTER TABLE media ADD COLUMN IF NOT EXISTS thumb_attempts INT NOT NULL DEFAULT 0;

-- At most one in-flight or successful saved-card charge per booking, so a
-- double tap or retry can't charge the card twice.
CREATE UNIQUE INDEX IF NOT EXISTS payments_one_saved_card_charge_idx
    ON payments (booking_id)
    WHERE checkout_method = 'CHARGE' AND status IN ('created', 'succeeded');

-- An admin takedown is final for the vendor: vendor edits and status changes
-- can't bring the offer back (before this, a vendor could set it live again).
ALTER TABLE offers ADD COLUMN IF NOT EXISTS taken_down_at TIMESTAMPTZ;
