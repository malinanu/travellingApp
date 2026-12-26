-- Processing queues page (background jobs plan BG12).
--
-- Why a thumbnail or a certificate read failed, so the admin page can show
-- it next to the Retry button. Both are cleared when the step is retried
-- or succeeds.
ALTER TABLE media ADD COLUMN IF NOT EXISTS thumb_error TEXT NOT NULL DEFAULT '';
ALTER TABLE vendors ADD COLUMN IF NOT EXISTS br_cert_ocr_error TEXT NOT NULL DEFAULT '';

-- The page lists failed thumbnails newest first.
CREATE INDEX IF NOT EXISTS media_thumb_error_idx ON media (created_at DESC)
    WHERE kind = 'image' AND thumb_status = 'error';
