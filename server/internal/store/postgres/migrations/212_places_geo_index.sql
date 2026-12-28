-- Spot list paging and map tiles (GET /places, GET /places/tile) read only
-- the spots they return, nearest first, from a GiST index on a point kept
-- in step with data.lat/data.lng. Uses Postgres's own point type, so no
-- extension is needed. A spot at 0,0 or without numeric lat/lng has no
-- point and sorts after the rest, as the old in-memory sort did.
ALTER TABLE places ADD COLUMN IF NOT EXISTS geo point GENERATED ALWAYS AS (
    CASE
        WHEN jsonb_typeof(data->'lat') = 'number' AND jsonb_typeof(data->'lng') = 'number'
             AND NOT ((data->>'lat')::float8 = 0 AND (data->>'lng')::float8 = 0)
        THEN point((data->>'lng')::float8, (data->>'lat')::float8)
    END
) STORED;

-- Paid spots, so the sponsored slot can be worked out without reading
-- every spot.
ALTER TABLE places ADD COLUMN IF NOT EXISTS sponsored boolean GENERATED ALWAYS AS (
    data->'isSponsored' = 'true'::jsonb OR data->'sponsored' = 'true'::jsonb
) STORED;

CREATE INDEX IF NOT EXISTS places_geo_visible_idx ON places USING gist (geo)
    WHERE hidden_at IS NULL AND merged_into IS NULL;
CREATE INDEX IF NOT EXISTS places_sponsored_visible_idx ON places (id)
    WHERE sponsored AND hidden_at IS NULL AND merged_into IS NULL;
