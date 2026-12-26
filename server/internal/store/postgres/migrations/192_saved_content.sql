-- "Save to read later" for audio guides and stories (Inspiration Board,
-- Saved tab). One row per traveller and post; language and depth remember
-- the track they had picked, so the guide reopens on the same choice.
CREATE TABLE IF NOT EXISTS saved_content (
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content_id TEXT NOT NULL REFERENCES content_items(id) ON DELETE CASCADE,
    language   TEXT NOT NULL DEFAULT '',
    depth      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, content_id)
);
CREATE INDEX IF NOT EXISTS saved_content_user_created_idx ON saved_content (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS saved_content_content_idx ON saved_content (content_id);
