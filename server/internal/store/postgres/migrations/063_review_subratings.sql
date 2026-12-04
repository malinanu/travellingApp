-- Optional per-dimension sub-ratings on reviews (e.g. wifi, food, value,
-- atmosphere, service) for vendor dashboard breakdown vs category median.
ALTER TABLE reviews ADD COLUMN IF NOT EXISTS sub_ratings JSONB NOT NULL DEFAULT '{}'::jsonb;
