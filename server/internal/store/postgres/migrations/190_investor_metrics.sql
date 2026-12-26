-- Investor metrics (admin Metrics page, internal/http/investor_metrics.go).
--
-- user_activity_days is the source of every active-user number: one row per
-- user per Sri Lanka day on which they used the signed-in app at least once
-- (the API records the first signed-in app request of each day). Days from
-- before this table existed are rebuilt below from what people did (place
-- interactions, check-ins, vibe ratings, saves, reviews, claims, bookings)
-- and when they signed in or refreshed a session, so older days can count a
-- little low: someone who only browsed without doing anything isn't there.
--
-- The metrics_* tables are rollups written by the worker's investor_metrics
-- task. They hold only real travellers: admins, vendors, demo accounts and
-- test e-mail addresses (METRICS_EXCLUDE_EMAILS) are left out when the task
-- runs, so changing that list rebuilds them.

CREATE TABLE IF NOT EXISTS user_activity_days (
    user_id  TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day      DATE NOT NULL,                       -- Asia/Colombo
    platform TEXT NOT NULL DEFAULT 'unknown',     -- ios | android | unknown
    PRIMARY KEY (user_id, day)
);
CREATE INDEX IF NOT EXISTS user_activity_days_day_idx ON user_activity_days (day);

-- One-time backfill from recorded actions. Platform is unknown for these.
INSERT INTO user_activity_days (user_id, day)
SELECT DISTINCT a.user_id, a.day
FROM (
    SELECT user_id, (created_at AT TIME ZONE 'Asia/Colombo')::date AS day FROM place_events WHERE user_id IS NOT NULL
    UNION ALL SELECT traveller_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM checkins
    UNION ALL SELECT traveller_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM vibe_checkins
    UNION ALL SELECT user_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM saved_places
    UNION ALL SELECT traveller_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM reviews
    UNION ALL SELECT traveller_id, (claimed_at AT TIME ZONE 'Asia/Colombo')::date FROM claims WHERE traveller_id <> ''
    UNION ALL SELECT traveller_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM bookings WHERE traveller_id <> ''
    UNION ALL SELECT user_id, (created_at AT TIME ZONE 'Asia/Colombo')::date FROM user_sessions WHERE client = 'app'
    UNION ALL SELECT user_id, (last_used_at AT TIME ZONE 'Asia/Colombo')::date FROM user_sessions WHERE client = 'app'
) a
JOIN users u ON u.id = a.user_id
ON CONFLICT (user_id, day) DO NOTHING;

-- Active users per day. platform / segment / area are 'all' on the rows
-- that don't split by them. dau: active that day; wau / mau: active on at
-- least one of the 7 / 30 days ending that day; new_users: signed up that
-- day (platform = the platform of their first active day).
CREATE TABLE IF NOT EXISTS metrics_daily (
    day       DATE NOT NULL,
    platform  TEXT NOT NULL,
    segment   TEXT NOT NULL,   -- local | visitor | unknown | all
    area      TEXT NOT NULL,   -- home area from onboarding | unknown | all
    dau       INT NOT NULL DEFAULT 0,
    wau       INT NOT NULL DEFAULT 0,
    mau       INT NOT NULL DEFAULT 0,
    new_users INT NOT NULL DEFAULT 0,
    PRIMARY KEY (day, platform, segment, area)
);

-- Weekly retention: of the travellers who signed up in cohort_week
-- (Monday, Sri Lanka), how many were active in week week_offset after it.
-- Only weeks that have ended are written.
CREATE TABLE IF NOT EXISTS metrics_cohorts (
    cohort_week DATE NOT NULL,
    platform    TEXT NOT NULL,
    segment     TEXT NOT NULL,
    area        TEXT NOT NULL,
    week_offset INT NOT NULL,
    cohort_size INT NOT NULL,
    retained    INT NOT NULL,
    PRIMARY KEY (cohort_week, platform, segment, area, week_offset)
);

-- One row per counted traveller: when they reached each activation step.
CREATE TABLE IF NOT EXISTS metrics_user_milestones (
    user_id          TEXT PRIMARY KEY,
    signup_at        TIMESTAMPTZ NOT NULL,
    platform         TEXT NOT NULL,
    segment          TEXT NOT NULL,
    area             TEXT NOT NULL,
    onboarded_at     TIMESTAMPTZ,
    first_save_at    TIMESTAMPTZ,
    first_rating_at  TIMESTAMPTZ,
    first_convert_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS metrics_user_milestones_signup_idx ON metrics_user_milestones (signup_at);

-- When the rollups were last written, and with which exclusion list.
CREATE TABLE IF NOT EXISTS metrics_rollup_state (
    id           INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    config_hash  TEXT NOT NULL,
    history_from DATE NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
