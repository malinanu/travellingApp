-- 111_post_visit_feedback.sql
-- Post-visit feedback (matching spec section 10). After a redeemed deal QR
-- code or a reservation the app asks once: how the vibe was compared to
-- what the place says (quieter / as expected / livelier), whether they'd go
-- back, and an optional 1-5 star rating. A row is either an answer or a
-- dismissal; one row per visit per user, so the card is asked at most once.
--
-- mode_id is left for vendor modes (a café by day, a bar by night), so
-- answers can later correct each mode's energy on its own.

CREATE TABLE IF NOT EXISTS post_visit_feedback (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    place_id     TEXT NOT NULL,
    vendor_id    TEXT REFERENCES vendors(id) ON DELETE SET NULL,
    mode_id      TEXT,
    visit_kind   TEXT NOT NULL CHECK (visit_kind IN ('claim', 'booking')),
    visit_ref    TEXT NOT NULL,
    visit_time   TIMESTAMPTZ NOT NULL,
    vibe_answer  TEXT CHECK (vibe_answer IN ('quieter', 'as_expected', 'livelier')),
    would_return BOOLEAN,
    rating       SMALLINT CHECK (rating BETWEEN 1 AND 5),
    dismissed    BOOLEAN NOT NULL DEFAULT FALSE,
    answered_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, visit_kind, visit_ref),
    -- An answer has both required questions; a dismissal has no answers.
    CHECK (
        (dismissed AND vibe_answer IS NULL AND would_return IS NULL AND rating IS NULL)
        OR (NOT dismissed AND vibe_answer IS NOT NULL AND would_return IS NOT NULL)
    )
);

-- Vendor portal and admin summaries, and the place rating roll-up.
CREATE INDEX IF NOT EXISTS post_visit_feedback_vendor_idx
    ON post_visit_feedback (vendor_id, created_at DESC) WHERE NOT dismissed;
CREATE INDEX IF NOT EXISTS post_visit_feedback_place_rating_idx
    ON post_visit_feedback (place_id) WHERE rating IS NOT NULL;
