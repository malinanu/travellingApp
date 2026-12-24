-- Reel extraction queue for admins (BG11, internal/http/reel_queue.go).
--
-- error keeps the message a traveller sees on the link card; error_detail
-- is the technical reason (yt-dlp's or Gemini's last line), shown only in
-- admin, so a dead Instagram cookie or a blocked IP can be told apart from
-- a private post.
ALTER TABLE link_extractions
    ADD COLUMN IF NOT EXISTS error_detail TEXT NOT NULL DEFAULT '';

-- Newest failures first on the admin queue page.
CREATE INDEX IF NOT EXISTS link_extractions_status_updated_idx
    ON link_extractions (status, updated_at DESC);

-- Last result of the reel cookie check (scheduled task reel_cookie_check).
-- One row per platform that needs a logged-in session (Instagram today).
CREATE TABLE IF NOT EXISTS reel_cookie_health (
    platform           TEXT PRIMARY KEY,
    state              TEXT NOT NULL,                -- ok | expiring | dead | not_configured
    detail             TEXT NOT NULL DEFAULT '',
    session_expires_at TIMESTAMPTZ,                  -- expiry of the sessionid cookie, if known
    file_modified_at   TIMESTAMPTZ,                  -- when the cookies file last changed
    checked_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    state_since        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT reel_cookie_health_state_check
        CHECK (state IN ('ok', 'expiring', 'dead', 'not_configured'))
);
