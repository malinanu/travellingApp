-- 071_paid_content_search.sql
-- Paid audio guides and stories: a price (0 = free) and the length of the
-- free preview; who has unlocked what. Plus trigram indexes for the
-- unified search (content titles, place names).

ALTER TABLE content_items ADD COLUMN IF NOT EXISTS price_minor     BIGINT  NOT NULL DEFAULT 0;
ALTER TABLE content_items ADD COLUMN IF NOT EXISTS currency        TEXT    NOT NULL DEFAULT 'LKR';
ALTER TABLE content_items ADD COLUMN IF NOT EXISTS preview_seconds INTEGER NOT NULL DEFAULT 60;
DO $$ BEGIN
    ALTER TABLE content_items ADD CONSTRAINT content_items_price_ck CHECK (price_minor >= 0 AND preview_seconds BETWEEN 0 AND 600);
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

-- What a traveller has bought. Kept when the purchase row loses its buyer
-- (account deletion removes these rows with the user).
CREATE TABLE IF NOT EXISTS content_unlocks (
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content_id   TEXT NOT NULL REFERENCES content_items(id) ON DELETE CASCADE,
    purchase_id  TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, content_id)
);

CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX IF NOT EXISTS content_items_title_trgm_idx ON content_items USING gin (lower(title) gin_trgm_ops);
CREATE INDEX IF NOT EXISTS places_name_trgm_idx ON places USING gin (lower(name) gin_trgm_ops);
