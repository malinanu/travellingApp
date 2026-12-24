-- Vendor modes (Matching & Onboarding Spec, sections 2 and 6): the parts of
-- a vendor's day that get matched, e.g. a café 08:00–17:00 and a bar
-- 17:00–01:00. Each mode has its own days and hours, up to 3 ranked
-- occasions, up to 3 company types, three 1–5 vibe sliders, up to 3 vibe
-- tags, mode-level facts and a typical spend per person. A vendor has 1 to
-- 3 modes once set up; existing vendors start with none.
--
-- days holds weekday keys 'mon'..'sun' (the start day of each window).
-- end_time earlier than start_time means the mode runs past midnight into
-- the next day. All times are Sri Lanka time (Asia/Colombo).
-- budget_tier is derived from spend_per_person_lkr by the server
-- (taxonomy.BudgetTierForSpend); it is stored so matching can filter on it.
-- Unrelated to the business-type list stored as profile.modes.
CREATE TABLE IF NOT EXISTS vendor_modes (
    id                   TEXT PRIMARY KEY,
    vendor_id            TEXT NOT NULL REFERENCES vendors (id) ON DELETE CASCADE,
    name                 TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    days                 TEXT[] NOT NULL DEFAULT '{}',
    start_time           TIME NOT NULL,
    end_time             TIME NOT NULL,
    occasions            TEXT[] NOT NULL DEFAULT '{}',
    company              TEXT[] NOT NULL DEFAULT '{}',
    energy               SMALLINT NOT NULL DEFAULT 3 CHECK (energy BETWEEN 1 AND 5),
    style                SMALLINT NOT NULL DEFAULT 3 CHECK (style BETWEEN 1 AND 5),
    crowd                SMALLINT NOT NULL DEFAULT 3 CHECK (crowd BETWEEN 1 AND 5),
    vibe_tags            TEXT[] NOT NULL DEFAULT '{}',
    mode_facts           TEXT[] NOT NULL DEFAULT '{}',
    spend_per_person_lkr INTEGER NOT NULL DEFAULT 0 CHECK (spend_per_person_lkr >= 0),
    budget_tier          SMALLINT NOT NULL DEFAULT 0 CHECK (budget_tier BETWEEN 0 AND 4),
    position             SMALLINT NOT NULL DEFAULT 0,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (cardinality(occasions) <= 3),
    CHECK (cardinality(company) <= 3),
    CHECK (cardinality(vibe_tags) <= 3),
    CHECK (start_time <> end_time)
);
CREATE INDEX IF NOT EXISTS vendor_modes_vendor_idx ON vendor_modes (vendor_id, position);

-- When the vendor last pressed "Submit for review" on their Spotto card
-- (V10). The field team compares it with the modes' updated_at to see
-- whether anything changed since.
ALTER TABLE vendors ADD COLUMN IF NOT EXISTS modes_submitted_at TIMESTAMPTZ;
