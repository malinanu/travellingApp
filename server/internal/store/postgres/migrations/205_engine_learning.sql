-- 205_engine_learning.sql
-- Core engine 8/9, the parts #198 left: the post-visit push, and learning
-- from behaviour (switched off until an admin turns it on).
--
-- post_visit_pushes: one row per visit a "How was …?" push went out for,
-- so the post_visit_push job sends at most one per visit.
--
-- user_match_profiles.learned_sliders: learned drift of energy / style /
-- crowd ({"energy": 0.2, ...}), kept apart from the onboarding values so a
-- new onboarding answer never loses it and weekly decay shrinks only it.
-- user_match_profiles.occasion_picks: time block -> occasion -> picks
-- (decayed weekly), for the personal occasion order.
-- learned_affinity (migration 116) holds the learned tag deltas.
--
-- engine_learning_state: the engine_learning job's place in engine_events
-- (the last event id it learned from) and when it last decayed.

CREATE TABLE IF NOT EXISTS post_visit_pushes (
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    visit_kind TEXT NOT NULL,
    visit_ref  TEXT NOT NULL,
    sent_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, visit_kind, visit_ref)
);
CREATE INDEX IF NOT EXISTS post_visit_pushes_sent_idx ON post_visit_pushes (sent_at);

ALTER TABLE user_match_profiles ADD COLUMN IF NOT EXISTS learned_sliders JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE user_match_profiles ADD COLUMN IF NOT EXISTS occasion_picks  JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS engine_learning_state (
    id            SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    last_event_id BIGINT NOT NULL DEFAULT 0,
    last_decay_at TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO engine_learning_state (id) VALUES (1) ON CONFLICT DO NOTHING;
