-- Competitive insights for vendors ("What people look for" on the vendor
-- Reports page): what travellers search for near a business and which time
-- slots are busy for its category.

-- One row per search from the app's search box. Deliberately no user id,
-- no exact location and no exact time: only the normalised query text, the
-- seeded region nearest to where it was made, the vendor category its
-- results pointed to (if any) and the hour. Rows older than 60 days are
-- deleted by the nightly vendor_insights task.
CREATE TABLE search_log (
    id            BIGSERIAL PRIMARY KEY,
    query_norm    TEXT NOT NULL,
    region_id     TEXT NOT NULL DEFAULT '',
    category_hint TEXT NOT NULL DEFAULT '',
    hour_bucket   TIMESTAMPTZ NOT NULL
);
CREATE INDEX search_log_hour_idx ON search_log (hour_bucket);

-- Top searches over the last 30 days, rebuilt nightly. region_id '' means
-- all of Sri Lanka; category '' means searches of every kind. Only terms
-- searched at least 5 times are ever written, so no one person's search
-- can show up here.
CREATE TABLE insight_search_terms (
    region_id   TEXT NOT NULL,
    category    TEXT NOT NULL,
    term        TEXT NOT NULL,
    searches    INT NOT NULL,
    rank        INT NOT NULL,
    computed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (region_id, category, term)
);

-- Map appearances, profile views and direction taps over the last 30 days
-- by time block (dim 'block', bucket tb_*) and by day of week (dim 'dow',
-- bucket mon..sun), Sri Lanka time, rebuilt nightly.
--   scope 'vendor':  scope_id = vendor id, category = ''
--   scope 'area':    scope_id = region id, all approved vendors of the category there
--   scope 'country': scope_id = '', all approved vendors of the category
-- 'area' and 'country' rows are only written when at least 5 approved
-- businesses are in the group, so a total never stands for one competitor.
CREATE TABLE insight_slot_rollup (
    scope         TEXT NOT NULL CHECK (scope IN ('vendor','area','country')),
    scope_id      TEXT NOT NULL,
    category      TEXT NOT NULL,
    dim           TEXT NOT NULL CHECK (dim IN ('block','dow')),
    bucket        TEXT NOT NULL,
    impressions   INT NOT NULL DEFAULT 0,
    profile_views INT NOT NULL DEFAULT 0,
    directions    INT NOT NULL DEFAULT 0,
    businesses    INT NOT NULL DEFAULT 0,
    computed_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (scope, scope_id, category, dim, bucket)
);
