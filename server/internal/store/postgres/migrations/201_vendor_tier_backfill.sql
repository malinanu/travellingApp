-- Give every vendor exactly one valid tier. Vendors already on a package
-- keep it, since the three default packages are the three tiers (starter =
-- small cafe, growth = mid-range, pro = upper range), so a vendor that paid
-- for Growth stays on mid-range. Anything else (blank, the pre-billing
-- 'Free'/'Premium' labels, or a package an admin has since removed) moves
-- to the small cafe tier, and the move is recorded as a backfill.
WITH saved AS (
    SELECT p->>'slug' AS slug
    FROM platform_settings s, jsonb_array_elements(s.value->'packages') p
    WHERE s.key = 'vendor_packages' AND jsonb_typeof(s.value->'packages') = 'array'
      AND (s.value->'packages'->0->>'currency') = 'LKR'
), valid AS (
    -- The saved catalogue, or the default packages when none is saved
    -- (or it predates LKR pricing, which the server ignores too).
    SELECT slug FROM saved WHERE slug IS NOT NULL AND slug <> ''
    UNION
    SELECT unnest(ARRAY['starter','growth','pro']) WHERE NOT EXISTS (SELECT 1 FROM saved)
), old AS (
    SELECT id, COALESCE(tier, '') AS tier FROM vendors
    WHERE tier IS NULL OR tier NOT IN (SELECT slug FROM valid)
), moved AS (
    UPDATE vendors v SET tier = 'starter' FROM old WHERE v.id = old.id
    RETURNING v.id, old.tier AS from_tier
)
INSERT INTO vendor_tier_changes (vendor_id, from_tier, to_tier, source, reason)
SELECT id, from_tier, 'starter', 'backfill', 'Tier was not a current package'
FROM moved;

ALTER TABLE vendors ALTER COLUMN tier SET DEFAULT 'starter';
ALTER TABLE vendors ALTER COLUMN tier SET NOT NULL;
