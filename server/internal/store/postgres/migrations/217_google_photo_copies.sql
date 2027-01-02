-- The demo spots were seeded with photos copied from Google Maps
-- (cmd/local_r2_uploader -> cmd/importsrilanka, uploaded_by
-- 'system-import'). Google's terms don't allow keeping those copies, so
-- they stop being shown: their media rows move to status 'google_copy',
-- which every listing, count and sync skips (they all read status
-- 'ready'), and their addresses come out of the spots' traveller data so
-- the app shows a live, credited Google photo instead (google_photos.go).
--
-- Nothing is deleted: the rows and the R2 objects stay until the worker's
-- seed_photo_purge task removes them, which only happens once
-- PURGE_SEED_GOOGLE_PHOTOS=delete is set. A vendor or team photo
-- uploaded later still shows first.

-- 090 allows only 'ready' and 'hidden'; add the new status.
ALTER TABLE media DROP CONSTRAINT IF EXISTS media_status_check;
ALTER TABLE media ADD CONSTRAINT media_status_check
    CHECK (status IN ('ready', 'hidden', 'google_copy')) NOT VALID;

WITH copied AS (
    UPDATE media SET status = 'google_copy'
    WHERE owner_type = 'vendor' AND uploaded_by = 'system-import' AND status = 'ready'
    RETURNING owner_id
), vendors_hit AS (
    SELECT DISTINCT owner_id FROM copied
), own AS (
    -- Photos the vendor or team uploaded themselves, if any, rebuilt the
    -- same way syncVendorPlace does (thumbnails come back on the next sync).
    SELECT vh.owner_id,
           max(m.url) FILTER (WHERE m.role = 'cover') AS cover,
           max(m.micro_thumb) FILTER (WHERE m.role = 'cover') AS cover_micro,
           jsonb_agg(m.url ORDER BY m.sort, m.created_at DESC) FILTER (WHERE m.role = 'gallery') AS gallery,
           jsonb_agg(to_jsonb(''::text)) FILTER (WHERE m.role = 'gallery') AS gallery_thumbs
    FROM vendors_hit vh
    LEFT JOIN media m ON m.owner_type = 'vendor' AND m.owner_id = vh.owner_id
        AND m.status = 'ready' AND m.kind = 'image' AND m.role IN ('cover', 'gallery')
    GROUP BY vh.owner_id
)
UPDATE places p SET data = (p.data - 'cover' - 'coverThumb' - 'coverMicro' - 'gallery' - 'galleryThumbs')
    || jsonb_build_object(
        'cover', COALESCE(own.cover, own.gallery->>0, ''),
        'coverThumb', '',
        'coverMicro', COALESCE(CASE WHEN own.cover IS NOT NULL THEN own.cover_micro END, ''),
        'gallery', COALESCE(own.gallery, '[]'::jsonb),
        'galleryThumbs', COALESCE(own.gallery_thumbs, '[]'::jsonb))
FROM own
WHERE p.vendor_id = own.owner_id;

-- Vendor photo counts in the admin list read status 'ready' already;
-- the stored count the seed wrote is reset to match.
UPDATE vendors v SET photos = (
    SELECT count(*)::int FROM media m WHERE m.owner_type = 'vendor' AND m.owner_id = v.id
        AND m.kind = 'image' AND m.role IN ('cover', 'gallery') AND m.status = 'ready')
WHERE v.id IN (SELECT owner_id FROM media WHERE status = 'google_copy');

CREATE INDEX IF NOT EXISTS media_google_copy_idx ON media (created_at) WHERE status = 'google_copy';
