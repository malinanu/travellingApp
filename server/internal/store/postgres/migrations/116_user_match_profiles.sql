-- Locals onboarding (U1–U7) and the matching UserProfile (Matching &
-- Onboarding Spec, sections 2 and 4). One row per user, written by
-- PUT /me/match-profile. The API computes every column except answers from
-- the answers (internal/matchprofile), applying the skip defaults, so the
-- matching engine can read plain values.
--
-- answers: the user's own picks (photo tiles, this-or-that pairs, interest
--   chips, ...), kept so "My vibe" reopens with them and a later answer
--   recomputes what depends on it.
-- affinity: tag_id -> 0..1 from onboarding (photos +0.25 each, interests
--   at least 0.8). learned_affinity: deltas from behaviour, filled later
--   (spec section 10), kept apart so weekly decay can shrink only them.
-- skipped_questions: U1..U7, or a part (U4.style, U6.alcohol) when only
--   part of a question was answered.
CREATE TABLE IF NOT EXISTS user_match_profiles (
    user_id                 TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    home_area               TEXT NOT NULL,
    home_area_defaulted     BOOLEAN NOT NULL DEFAULT false,
    work_area               TEXT,
    usual_company           TEXT[] NOT NULL DEFAULT '{comp_friends}',
    energy                  NUMERIC(2,1) NOT NULL DEFAULT 3.0 CHECK (energy BETWEEN 1.0 AND 5.0),
    style                   NUMERIC(2,1) NOT NULL DEFAULT 3.0 CHECK (style BETWEEN 1.0 AND 5.0),
    crowd                   NUMERIC(2,1) NOT NULL DEFAULT 3.0 CHECK (crowd BETWEEN 1.0 AND 5.0),
    affinity                JSONB NOT NULL DEFAULT '{}'::jsonb,
    learned_affinity        JSONB NOT NULL DEFAULT '{}'::jsonb,
    budget_tier             SMALLINT NOT NULL DEFAULT 2 CHECK (budget_tier BETWEEN 1 AND 4),
    dietary                 TEXT[] NOT NULL DEFAULT '{}',
    alcohol                 TEXT NOT NULL DEFAULT 'sometimes' CHECK (alcohol IN ('yes', 'sometimes', 'no')),
    value_tags              TEXT[] NOT NULL DEFAULT '{}',
    must_haves              TEXT[] NOT NULL DEFAULT '{}',
    answers                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    skipped_questions       TEXT[] NOT NULL DEFAULT '{}',
    profile_completion      SMALLINT NOT NULL DEFAULT 0 CHECK (profile_completion BETWEEN 0 AND 100),
    onboarding_completed_at TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
