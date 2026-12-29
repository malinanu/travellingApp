-- Taste profiles, dwell time and traveller types (internal/taste).
--
-- Opt-in: users.taste_learning ("Learn my taste" in the app's privacy
-- settings) is off until the traveller turns it on. Only then is a taste
-- profile kept, dwell time recorded and the traveller grouped with others.
-- Turning it off, or resetting the profile, deletes all of it.
--
-- user_taste_profiles: per traveller, what they do (usual: Core Engine tag
--   slug -> weight, learned slowly with weekly decay) and what they're
--   into right now (mood: learned fast, halves every few hours, so one
--   clubbing night doesn't change who they usually are). What they told
--   us (users.interests) is added when the profile is read.
-- traveller_types: groups of travellers with a similar usual taste, found
--   by clustering. Each has at least the admin's minimum group size, so
--   no type points to a few people.
-- user_traveller_types: which type each opted-in traveller is in.
-- traveller_type_places: each type's heat map, the places its members
--   save, visit, stay at and come back to. A place is listed only once
--   enough different members were there (the admin's minimum).
-- taste_state: the taste_profiles job's cursor in engine_events and when
--   it last decayed and grouped.

ALTER TABLE users ADD COLUMN IF NOT EXISTS taste_learning BOOLEAN NOT NULL DEFAULT false;
-- When it was turned on: only activity from then on is learned from.
ALTER TABLE users ADD COLUMN IF NOT EXISTS taste_learning_at TIMESTAMPTZ;

-- Dwell: the phone reports "N minutes at this saved place" when its
-- nearby-alert geofence is left. No position or trail is sent.
ALTER TABLE engine_events DROP CONSTRAINT IF EXISTS engine_events_kind_check;
ALTER TABLE engine_events ADD CONSTRAINT engine_events_kind_check CHECK (kind IN (
    'impression', 'open_vendor', 'save', 'directions_tap',
    'reservation', 'qr_redeem', 'chip_change', 'override_set',
    'override_removed', 'something_else_query', 'feedback_submitted',
    'prompt_shown', 'prompt_accepted', 'prompt_dismissed', 'dwell'));
-- Dwell rows are kept for a shorter time (RETENTION_DWELL_EVENTS_DAYS).
CREATE INDEX IF NOT EXISTS engine_events_dwell_created_idx
    ON engine_events (created_at) WHERE kind = 'dwell';

CREATE TABLE IF NOT EXISTS user_taste_profiles (
    user_id    TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    usual      JSONB NOT NULL DEFAULT '{}'::jsonb,
    mood       JSONB NOT NULL DEFAULT '{}'::jsonb,
    mood_at    TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS traveller_types (
    id           TEXT PRIMARY KEY,
    label        TEXT NOT NULL,
    top_tags     TEXT[] NOT NULL DEFAULT '{}',
    centroid     JSONB NOT NULL DEFAULT '{}'::jsonb,
    member_count INTEGER NOT NULL DEFAULT 0,
    computed_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS user_traveller_types (
    user_id     TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    type_id     TEXT NOT NULL REFERENCES traveller_types (id) ON DELETE CASCADE,
    similarity  REAL NOT NULL DEFAULT 0,
    assigned_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS user_traveller_types_type_idx ON user_traveller_types (type_id);

CREATE TABLE IF NOT EXISTS traveller_type_places (
    type_id  TEXT NOT NULL REFERENCES traveller_types (id) ON DELETE CASCADE,
    place_id TEXT NOT NULL,
    score    REAL NOT NULL,
    visitors INTEGER NOT NULL,
    PRIMARY KEY (type_id, place_id)
);

CREATE TABLE IF NOT EXISTS taste_state (
    id              SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    last_event_id   BIGINT NOT NULL DEFAULT 0,
    last_decay_at   TIMESTAMPTZ,
    last_grouped_at TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO taste_state (id) VALUES (1) ON CONFLICT DO NOTHING;
