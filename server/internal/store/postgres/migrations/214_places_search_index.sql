-- Search (GET /search) matches each word against a spot's name, region,
-- address and type. Checking those four one by one read every spot (about
-- 2 s at 500,000 spots); one trigram index over the four joined by spaces
-- answers it from the index. Search words never hold a space, so a word
-- can't match across two fields. SearchPlaceIDs must use this exact
-- expression for Postgres to pick the index.
CREATE INDEX IF NOT EXISTS places_search_text_trgm_idx ON places USING gin ((
    lower(coalesce(name, '') || ' ' || coalesce(data->>'region', '') || ' ' ||
          coalesce(data->>'address', '') || ' ' || coalesce(data->>'type', ''))
) gin_trgm_ops);
