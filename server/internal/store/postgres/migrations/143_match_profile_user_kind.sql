-- Living in Sri Lanka or visiting (tourist trip layer, piece E). The first
-- onboarding question asks it; PUT /me/match-profile stores it.
--
-- user_kind: 'local' (lives here, day-to-day matching) or 'visitor' (on a
--   trip). Existing rows are locals. A visitor needs no home area: the API
--   still writes a fallback (from the device location, else Colombo 3) with
--   home_area_defaulted = true so home_area stays NOT NULL, and U1 does not
--   count towards a visitor's profile completion.
-- visit_until: a visitor's last day in Sri Lanka, if they gave one. Always
--   NULL for locals.
ALTER TABLE user_match_profiles
    ADD COLUMN IF NOT EXISTS user_kind TEXT NOT NULL DEFAULT 'local',
    ADD COLUMN IF NOT EXISTS visit_until DATE;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'user_match_profiles_user_kind_check') THEN
        ALTER TABLE user_match_profiles
            ADD CONSTRAINT user_match_profiles_user_kind_check CHECK (user_kind IN ('local', 'visitor'));
    END IF;
END $$;
