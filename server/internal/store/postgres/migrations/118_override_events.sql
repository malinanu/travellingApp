-- Just-now overrides and the offer to make them permanent (Matching &
-- Onboarding Spec, section 9). Written by POST /me/override-events, read by
-- GET /me/override-suggestion (internal/overridememory).
--
-- override_events: one row per (session, override) the app reports. A
--   session is an app open after at least 30 minutes idle; the app makes
--   the id. override_key '' is the session-start marker, so sessions with
--   no override still count towards "the last 5". Keys: budget_tier,
--   company, dietary, energy. The unique index makes reports idempotent.
-- override_suggestion_snoozes: "No thanks" on the banner; that field is not
--   suggested again until snoozed_until (30 days).
CREATE TABLE IF NOT EXISTS override_events (
    id             BIGSERIAL PRIMARY KEY,
    user_id        TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_id     TEXT NOT NULL,
    override_key   TEXT NOT NULL DEFAULT '',
    override_value TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS override_events_once
    ON override_events (user_id, session_id, override_key, override_value);
CREATE INDEX IF NOT EXISTS override_events_user_time
    ON override_events (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS override_suggestion_snoozes (
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    override_key  TEXT NOT NULL,
    snoozed_until TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, override_key)
);
