-- Areas manager (admin: areas, regions and weather locations). The
-- destinations table (141) becomes the one list of areas: the app's trip
-- destinations, its Core Engine areas and its weather picker, and the
-- ads-targeting / geo-analytics regions, so a new beach town or a fixed
-- coordinate needs no app release.
--
-- aliases: other names the app resolves to the area (lowercase).
-- signature_tags: the Core Engine's fine-grained taxonomy tags (tags stays
--   the coarse trip-idea themes).
-- show_in_weather: listed in the app's weather location picker.
-- region_id: the regions.id the area is for ads targeting, geo analytics
--   and content (vendors, campaigns and content already store region ids,
--   so the legacy ids stay: nuwara, arugam, trinco, passikudah, dickwella).
--   Saving an area in the admin upserts that regions row's name and
--   coordinates. One area per region.
ALTER TABLE destinations ADD COLUMN IF NOT EXISTS aliases         TEXT[]  NOT NULL DEFAULT '{}';
ALTER TABLE destinations ADD COLUMN IF NOT EXISTS signature_tags  TEXT[]  NOT NULL DEFAULT '{}';
ALTER TABLE destinations ADD COLUMN IF NOT EXISTS show_in_weather BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE destinations ADD COLUMN IF NOT EXISTS region_id       TEXT    NOT NULL DEFAULT '';

-- Aliases and signature tags copied from app/lib/data/catalog/sri_lanka_areas.dart.
UPDATE destinations d
   SET aliases = v.aliases::text[], signature_tags = v.tags::text[]
  FROM (VALUES
    ('colombo', '{"cmb","colombo fort","cinnamon gardens","galle face"}', '{"specialty-coffee","coworking","fine-dining","nightlife","tuk-tuk"}'),
    ('negombo', '{"bia","katunayake","airport"}', '{"seafood","beach-lounging","boutique-hotel","tuk-tuk"}'),
    ('mount-lavinia', '{"mt lavinia","dehiwala"}', '{"beach-shack","seafood","sunset-spot","tuk-tuk"}'),
    ('kalutara', '{}', '{"luxury-resort","chill","heritage-temple","private-driver"}'),
    ('bentota', '{"beruwala","aluthgama"}', '{"kayaking-sup","luxury-resort","beach-lounging","private-villa"}'),
    ('kalpitiya', '{"palk bay"}', '{"kayaking-sup","eco-lodge","hidden-gem","whale-watching"}'),
    ('hikkaduwa', '{"hikka","dodanduwa"}', '{"diving-snorkeling","surf","nightlife","beach-shack"}'),
    ('galle', '{"galle fort","fort"}', '{"heritage-fort-stay","boutique-hotel","specialty-coffee","walkable"}'),
    ('unawatuna', '{"una","thalpe","dalawella"}', '{"beach-lounging","yoga-wellness","boutique-hotel","scooter-rental"}'),
    ('ahangama', '{"kabalana","midigama"}', '{"surf","specialty-coffee","coworking","coliving","scooter-rental"}'),
    ('weligama', '{"weligama bay"}', '{"surf","surf-hostel","coworking","specialty-coffee","scooter-rental"}'),
    ('mirissa', '{"coconut tree hill"}', '{"whale-watching","sunset-spot","seafood","beach-shack"}'),
    ('matara', '{"polhena","sk town"}', '{"surf","sri-lankan-local","rice-and-curry","highway-bus"}'),
    ('hiriketiya', '{"hiri","dikwella"}', '{"surf","chill","specialty-coffee","boutique-hotel","yoga-wellness"}'),
    ('tangalle', '{"rekawa","goyambokka"}', '{"quiet","private-villa","beach-lounging","hidden-gem"}'),
    ('kandy', '{"peradeniya","temple of the tooth"}', '{"heritage-temple","scenic-train","rice-and-curry","boutique-hotel"}'),
    ('nuwara-eliya', '{"little england","nanu oya","horton plains"}', '{"tea-trail","ceylon-tea","tea-bungalow","hiking"}'),
    ('ella', '{"nine arch bridge","little adams peak"}', '{"hiking","train-journey","scenic-train","eco-lodge","chill"}'),
    ('haputale', '{"lipton seat"}', '{"tea-trail","hidden-gem","quiet","tea-bungalow"}'),
    ('badulla', '{}', '{"scenic-train","hiking","sri-lankan-local"}'),
    ('ratnapura', '{"sinharaja","adams peak"}', '{"hiking","eco-friendly","eco-lodge"}'),
    ('dambulla', '{"kandalama"}', '{"heritage-temple","eco-lodge","private-driver"}'),
    ('sigiriya', '{"pidurangala","habarana"}', '{"heritage-temple","hiking","safari","cycling","eco-lodge"}'),
    ('anuradhapura', '{"mihintale"}', '{"heritage-temple","cycling","bicycle","quiet"}'),
    ('polonnaruwa', '{}', '{"heritage-temple","cycling","bicycle","rice-and-curry"}'),
    ('trincomalee', '{"trinco","nilaveli","uppuveli","pigeon island"}', '{"diving-snorkeling","whale-watching","beach-lounging","seafood"}'),
    ('pasikuda', '{"pasikudah","kalkudah"}', '{"luxury-resort","beach-lounging","family-friendly","quiet"}'),
    ('batticaloa', '{"batti"}', '{"kayaking-sup","hidden-gem","sri-lankan-local"}'),
    ('arugam-bay', '{"ab","arugambay","pottuvil","peanut farm"}', '{"surf","surf-hostel","social","scooter-rental","beach-shack"}'),
    ('jaffna', '{"nallur","delft island"}', '{"sri-lankan-local","seafood","heritage-temple","bicycle"}'),
    ('yala', '{"tissamaharama","tissa","kirinda"}', '{"safari","glamping","eco-lodge","private-driver"}'),
    ('udawalawe', '{}', '{"safari","eco-lodge","family-friendly","private-driver"}')
  ) AS v(id, aliases, tags)
 WHERE d.id = v.id AND d.aliases = '{}' AND d.signature_tags = '{}';

-- The app's weather picker (sri_lanka_locations.dart) lists every bundled
-- area except these three.
UPDATE destinations SET show_in_weather = FALSE WHERE id IN ('ahangama', 'kalpitiya', 'haputale');

-- Link each area to its regions row: the legacy id where the place already
-- has one under another name, else the area's own id.
UPDATE destinations d SET region_id = v.region_id
  FROM (VALUES
    ('nuwara-eliya', 'nuwara'),
    ('arugam-bay',   'arugam'),
    ('trincomalee',  'trinco'),
    ('pasikuda',     'passikudah'),
    ('hiriketiya',   'dickwella')
  ) AS v(id, region_id)
 WHERE d.id = v.id AND d.region_id = '';
UPDATE destinations SET region_id = id WHERE region_id = '';

CREATE UNIQUE INDEX IF NOT EXISTS destinations_region_id_uniq ON destinations (region_id) WHERE region_id <> '';

-- Areas with no regions row yet (Mount Lavinia, Bentota, Haputale,
-- Udawalawe, or all of them on a database the demo seed never ran on) get
-- one, so ads targeting and geo analytics list every area. Existing rows
-- keep their coordinates until an admin saves the area.
INSERT INTO regions (id, name, lat, lng)
SELECT region_id, name, lat, lng FROM destinations WHERE region_id <> ''
ON CONFLICT (id) DO NOTHING;
