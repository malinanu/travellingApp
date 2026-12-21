-- Vendor notifications stored a pre-formatted time string in the server's
-- clock (UTC), so vendors saw times 5h30m behind, and the list was ordered
-- by a random id. created_at lets the API show Sri Lankan time and list the
-- newest first. Older rows keep their text and have no created_at.
ALTER TABLE vendor_notifications ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS vendor_notifications_vendor_created_idx
    ON vendor_notifications (vendor_id, created_at DESC NULLS LAST);
