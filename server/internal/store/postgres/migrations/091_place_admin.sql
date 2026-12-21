-- Admin spot management: hide a place from travellers without deleting it,
-- and merge a duplicate into the place that stays. A merged place keeps its
-- row (so old links, saved trips and reports still resolve) and points at
-- the survivor through merged_into.
ALTER TABLE places ADD COLUMN IF NOT EXISTS hidden_at TIMESTAMPTZ;
ALTER TABLE places ADD COLUMN IF NOT EXISTS hidden_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE places ADD COLUMN IF NOT EXISTS merged_into TEXT;
ALTER TABLE places ADD COLUMN IF NOT EXISTS merged_at TIMESTAMPTZ;
ALTER TABLE places ADD COLUMN IF NOT EXISTS admin_updated_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS places_merged_into_idx ON places (merged_into) WHERE merged_into IS NOT NULL;
CREATE INDEX IF NOT EXISTS places_name_lower_idx ON places (lower(name));
