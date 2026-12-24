-- Push delivery log and traveller push settings (ClickUp BG4 part B).

-- One row per device per push: whether FCM took it (sent), refused it
-- (failed, with FCM's error code) or reported the device gone (pruned: the
-- token was deleted). Written by the shared send helper; the admin page
-- (BG5) reads it. Rows older than PUSH_LOG_RETENTION_DAYS (default 30)
-- are deleted by the worker's push_log_retention task.
CREATE TABLE IF NOT EXISTS push_delivery_log (
    id          BIGSERIAL PRIMARY KEY,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- The account the device belongs to. Deleting the account deletes its rows.
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- The vendor the push was for: the vendor whose team got it, or the
    -- vendor whose flash sale it announced. NULL for other pushes.
    vendor_id   TEXT,
    -- user_push_tokens.id of the device when it was sent (kept after the
    -- token is pruned) and its platform. The token itself is not stored.
    device_id   TEXT NOT NULL,
    platform    TEXT NOT NULL DEFAULT '',
    -- What the push was about (its data "type": flash_sale, claim, review,
    -- inspiration_ready, ...).
    kind        TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL CHECK (status IN ('sent', 'failed', 'pruned')),
    error_code  TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_push_delivery_log_created ON push_delivery_log (created_at);
CREATE INDEX IF NOT EXISTS idx_push_delivery_log_user ON push_delivery_log (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_push_delivery_log_vendor ON push_delivery_log (vendor_id, created_at DESC)
    WHERE vendor_id IS NOT NULL;

-- A traveller's push switches. No row means the defaults: everything on.
-- news is shown to travellers as "Offers & promotions" (admin campaigns).
CREATE TABLE IF NOT EXISTS user_push_settings (
    user_id      TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    bookings     BOOLEAN NOT NULL DEFAULT true,
    flash_sales  BOOLEAN NOT NULL DEFAULT true,
    inspiration  BOOLEAN NOT NULL DEFAULT true,
    news         BOOLEAN NOT NULL DEFAULT true,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
