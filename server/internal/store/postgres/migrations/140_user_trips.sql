-- Trips on the server (tourist trip layer, piece A).
--
-- `trips` (001_init) holds one trip per user keyed by owner_id, and the API
-- dropped the app's segments and inspirations. user_trips holds any number
-- of trips per user; one of them is the "current" trip that GET/PUT
-- /me/trip read and write. doc keeps the app's whole trip document
-- (Trip.toJson()) so nothing the app sends is lost. trip_stops are the
-- places the trip stays (Kandy 10-12 Jan, Ella 13-15 Jan), trip_items the
-- things planned on a day, and trip_feedback the picks, skips and swaps
-- the planner learns from.
--
-- `trips` stays: PUT /me/trip keeps writing it too, for the admin traveller
-- map (UpcomingTripStops) and the Local Guide stats that read it.

CREATE TABLE IF NOT EXISTS user_trips (
    id          TEXT PRIMARY KEY,
    owner_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name        TEXT NOT NULL DEFAULT '',
    start_date  DATE,
    end_date    DATE,
    party       TEXT NOT NULL DEFAULT '' CHECK (party IN ('', 'solo', 'couple', 'family', 'friends')),
    interests   TEXT[] NOT NULL DEFAULT '{}',
    budget_tier INT CHECK (budget_tier IS NULL OR budget_tier BETWEEN 1 AND 4),
    pace        TEXT NOT NULL DEFAULT '' CHECK (pace IN ('', 'relaxed', 'balanced', 'packed')),
    is_current  BOOLEAN NOT NULL DEFAULT false,
    doc         JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (end_date IS NULL OR start_date IS NULL OR end_date >= start_date)
);
CREATE INDEX IF NOT EXISTS user_trips_owner_idx ON user_trips (owner_id, updated_at DESC);
-- At most one current trip per user.
CREATE UNIQUE INDEX IF NOT EXISTS user_trips_owner_current_key ON user_trips (owner_id) WHERE is_current;

CREATE TABLE IF NOT EXISTS trip_stops (
    id             TEXT PRIMARY KEY,
    trip_id        TEXT NOT NULL REFERENCES user_trips(id) ON DELETE CASCADE,
    position       INT NOT NULL,
    destination_id TEXT NOT NULL DEFAULT '',
    lat            DOUBLE PRECISION,
    lng            DOUBLE PRECISION,
    start_date     DATE,
    end_date       DATE,
    base_label     TEXT NOT NULL DEFAULT '',
    CHECK (end_date IS NULL OR start_date IS NULL OR end_date >= start_date)
);
CREATE INDEX IF NOT EXISTS trip_stops_trip_idx ON trip_stops (trip_id, position);

CREATE TABLE IF NOT EXISTS trip_items (
    id         TEXT PRIMARY KEY,
    trip_id    TEXT NOT NULL REFERENCES user_trips(id) ON DELETE CASCADE,
    date       DATE NOT NULL,
    slot       TEXT NOT NULL DEFAULT '',
    time_min   INT CHECK (time_min IS NULL OR time_min BETWEEN 0 AND 1439),
    place_id   TEXT,
    content_id TEXT,
    custom     TEXT,
    by_user    TEXT NOT NULL DEFAULT '',
    skipped    BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- An item is exactly one of: a place, a content item (audio guide
    -- story), or a typed-in line.
    CHECK (num_nonnulls(place_id, content_id, custom) = 1)
);
CREATE INDEX IF NOT EXISTS trip_items_trip_idx ON trip_items (trip_id, date, time_min);

CREATE TABLE IF NOT EXISTS trip_feedback (
    id         BIGSERIAL PRIMARY KEY,
    trip_id    TEXT NOT NULL REFERENCES user_trips(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    place_id   TEXT NOT NULL,
    action     TEXT NOT NULL CHECK (action IN ('pick', 'skip', 'swap')),
    slot       TEXT NOT NULL DEFAULT '',
    date       DATE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS trip_feedback_trip_idx ON trip_feedback (trip_id, created_at DESC);
CREATE INDEX IF NOT EXISTS trip_feedback_user_idx ON trip_feedback (user_id, created_at DESC);

-- Copy every saved trip into user_trips as that user's current trip. The
-- old row's start_date is free text; a value that isn't a real date
-- (2026-02-30, '') leaves start_date empty but stays in doc.
CREATE FUNCTION pg_temp.trip_date_or_null(v TEXT) RETURNS DATE
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    IF v !~ '^\d{4}-\d{2}-\d{2}$' THEN
        RETURN NULL;
    END IF;
    RETURN v::date;
EXCEPTION WHEN others THEN
    RETURN NULL;
END $$;

INSERT INTO user_trips (id, owner_id, name, start_date, end_date, is_current, doc, created_at, updated_at)
SELECT 'trp_' || substr(md5(t.owner_id), 1, 12),
       t.owner_id,
       t.name,
       pg_temp.trip_date_or_null(t.start_date),
       CASE WHEN jsonb_typeof(t.days) = 'array' AND jsonb_array_length(t.days) > 0
            THEN pg_temp.trip_date_or_null(t.start_date) + (jsonb_array_length(t.days) - 1) END,
       true,
       jsonb_build_object('name', t.name, 'code', t.code, 'startDate', t.start_date,
                          'collaborators', t.collab, 'days', t.days),
       t.updated_at,
       t.updated_at
FROM trips t
ON CONFLICT DO NOTHING;

-- Stops for the copied trips, from the days' locations (old rows never kept
-- segments): back-to-back days in the same place make one stop. Same rule
-- as deriveTripStops in internal/store/postgres/trips.go; the region list
-- mirrors kRegionCoordinates in app/lib/data/catalog/trip_catalog.dart.
WITH region (ord, id, lat, lng) AS (VALUES
    (1, 'colombo', 6.9271, 79.8612), (2, 'negombo', 7.2008, 79.8737), (3, 'galle', 6.0535, 80.2210),
    (4, 'unawatuna', 6.0174, 80.2489), (5, 'ahangama', 5.9736, 80.3653), (6, 'weligama', 5.9750, 80.4297),
    (7, 'mirissa', 5.9483, 80.4716), (8, 'hiriketiya', 5.9638, 80.7069), (9, 'tangalle', 6.0240, 80.7911),
    (10, 'bentota', 6.4216, 79.9956), (11, 'hikkaduwa', 6.1395, 80.1063), (12, 'ella', 6.8667, 81.0466),
    (13, 'kandy', 7.2906, 80.6337), (14, 'nuwara-eliya', 6.9497, 80.7891), (15, 'sigiriya', 7.9570, 80.7603),
    (16, 'dambulla', 7.8742, 80.6511), (17, 'anuradhapura', 8.3114, 80.4037), (18, 'polonnaruwa', 7.9403, 81.0188),
    (19, 'trincomalee', 8.5874, 81.2152), (20, 'arugam-bay', 6.8406, 81.8364), (21, 'pasikudah', 7.9261, 81.5614),
    (22, 'yala', 6.3728, 81.5169), (23, 'udawalawe', 6.4389, 80.8886), (24, 'jaffna', 9.6615, 80.0255)
),
day AS (
    SELECT ut.id AS trip_id, ut.start_date, (x.n - 1)::int AS idx,
           NULLIF(lower(trim(x.d ->> 'regionId')), '') AS rid,
           NULLIF(trim(x.d ->> 'location'), '') AS loc
    FROM user_trips ut
    JOIN trips t ON t.owner_id = ut.owner_id
    CROSS JOIN LATERAL jsonb_array_elements(t.days) WITH ORDINALITY AS x(d, n)
    WHERE jsonb_typeof(t.days) = 'array' AND jsonb_typeof(x.d) = 'object'
),
placed AS (
    SELECT day.*,
           COALESCE(day.rid, (
               SELECT g.id FROM region g
               WHERE lower(day.loc) = g.id OR position(replace(g.id, '-', ' ') IN lower(day.loc)) > 0
               ORDER BY g.ord LIMIT 1)) AS dest
    FROM day
    WHERE day.rid IS NOT NULL OR day.loc IS NOT NULL
),
runs AS (
    SELECT placed.*, COALESCE(dest, lower(loc)) AS gkey,
           idx - row_number() OVER (PARTITION BY trip_id, COALESCE(dest, lower(loc)) ORDER BY idx) AS grp
    FROM placed
),
stops AS (
    SELECT trip_id, min(start_date) AS start_date, min(idx) AS first_idx, max(idx) AS last_idx,
           COALESCE(min(dest), '') AS dest,
           COALESCE((array_agg(loc ORDER BY idx) FILTER (WHERE loc IS NOT NULL))[1], '') AS label
    FROM runs
    GROUP BY trip_id, gkey, grp
),
numbered AS (
    SELECT stops.*, (row_number() OVER (PARTITION BY trip_id ORDER BY first_idx) - 1)::int AS pos
    FROM stops
)
INSERT INTO trip_stops (id, trip_id, position, destination_id, lat, lng, start_date, end_date, base_label)
SELECT n.trip_id || '-s' || n.pos, n.trip_id, n.pos, n.dest, g.lat, g.lng,
       n.start_date + n.first_idx, n.start_date + n.last_idx, n.label
FROM numbered n
LEFT JOIN region g ON g.id = n.dest
ON CONFLICT DO NOTHING;

DROP FUNCTION pg_temp.trip_date_or_null(TEXT);
