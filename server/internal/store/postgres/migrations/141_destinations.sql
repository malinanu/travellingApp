-- Trip destinations (tourist trip layer, piece B): the places a visitor
-- bases themselves on a trip (Kandy, Ella, Mirissa, ...). Until now they
-- lived only in the app (app/lib/data/catalog/sri_lanka_areas.dart). The
-- app reads the active ones from GET /api/v1/destinations, keeping its
-- bundled list as the offline fallback, and POST /api/v1/trip-ideas builds
-- suggested routes from them. Admins edit them at /admin/destinations.
--
-- id: the app's hyphen id. Trip stops store it, so it never changes and a
--   destination is deactivated (active = false) rather than deleted.
-- region: the app's SriLankaRegion wire name.
-- best_months: 1-12, the dry season there (west/south coast Nov-Apr, east
--   coast May-Sep, hill country Dec-Apr plus the drier Jul-Aug spell),
--   copied from the app's catalog.
-- tags: coarse trip themes (beach, surf, heritage, culture, hill_country,
--   tea, hiking, viewpoints, nature, wildlife, diving, wellness, food,
--   markets, nightlife, city) that trip ideas match visitor interests on.
-- area_ids: taxonomy.json area ids (the locals engine's areas) that fall
--   inside the destination.
CREATE TABLE IF NOT EXISTS destinations (
    id          TEXT             PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,47}$'),
    name        TEXT             NOT NULL CHECK (name <> ''),
    region      TEXT             NOT NULL,
    lat         DOUBLE PRECISION NOT NULL,
    lng         DOUBLE PRECISION NOT NULL,
    radius_km   DOUBLE PRECISION NOT NULL DEFAULT 12 CHECK (radius_km > 0),
    best_months INT[]            NOT NULL DEFAULT '{}',
    tags        TEXT[]           NOT NULL DEFAULT '{}',
    area_ids    TEXT[]           NOT NULL DEFAULT '{}',
    blurb       TEXT             NOT NULL DEFAULT '',
    image_url   TEXT             NOT NULL DEFAULT '',
    sort        INTEGER          NOT NULL DEFAULT 0,
    active      BOOLEAN          NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ      NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ      NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS destinations_active_sort_idx ON destinations (sort, id) WHERE active;

-- Seed: the app's 32 bundled destinations, same ids, names, coordinates,
-- radius and best months, in the app's order.
INSERT INTO destinations (id, name, region, lat, lng, radius_km, best_months, tags, area_ids, blurb, sort) VALUES
    ('colombo', 'Colombo', 'west_coast', 6.9271, 79.8612, 18.0, '{1,2,3,4,11,12}', '{city,food,nightlife,markets,heritage}', '{area_colombo_01,area_colombo_02,area_colombo_03,area_colombo_04,area_colombo_05,area_colombo_06,area_colombo_07,area_colombo_08,area_colombo_09,area_colombo_10,area_colombo_11,area_colombo_12,area_colombo_13,area_colombo_14,area_colombo_15,area_nugegoda,area_rajagiriya,area_battaramulla,area_kotte}',
     'The capital: street food, galleries, rooftop bars and colonial streets by the sea.', 10),
    ('negombo', 'Negombo', 'west_coast', 7.2008, 79.8737, 12.0, '{1,2,3,4,11,12}', '{beach,food}', '{area_negombo}',
     'Beach town minutes from the airport, known for its fish market and lagoon.', 20),
    ('mount-lavinia', 'Mount Lavinia', 'west_coast', 6.8344, 79.8654, 8.0, '{1,2,3,4,11,12}', '{beach,food,city}', '{area_dehiwala,area_mount_lavinia}',
     'Colombo''s beach suburb: seafood shacks and sunsets on the sand.', 30),
    ('kalutara', 'Kalutara', 'west_coast', 6.5854, 79.9607, 12.0, '{1,2,3,4,11,12}', '{beach,heritage,wellness}', '{}',
     'Quiet west-coast resorts, the riverside Kalutara Bodhiya and Ayurveda stays.', 40),
    ('bentota', 'Bentota', 'west_coast', 6.4252, 79.9984, 12.0, '{1,2,3,4,11,12}', '{beach,wellness}', '{}',
     'Wide beaches, river safaris and calm resorts on the west coast.', 50),
    ('kalpitiya', 'Kalpitiya', 'west_coast', 8.2333, 79.7667, 18.0, '{1,2,5,6,7,8,9,12}', '{beach,wildlife,nature}', '{}',
     'Lagoon peninsula for kitesurfing, dolphins and empty beaches.', 60),
    ('hikkaduwa', 'Hikkaduwa', 'south_coast', 6.1394, 80.1063, 10.0, '{1,2,3,4,11,12}', '{beach,surf,diving,nightlife}', '{}',
     'Reef snorkelling, beginner surf and a lively beach strip.', 70),
    ('galle', 'Galle', 'south_coast', 6.0535, 80.2210, 10.0, '{1,2,3,4,11,12}', '{heritage,food,beach}', '{area_galle}',
     'A walled Dutch fort town of cafes, boutiques and ramparts at sunset.', 80),
    ('unawatuna', 'Unawatuna', 'south_coast', 6.0174, 80.2483, 8.0, '{1,2,3,4,11,12}', '{beach,wellness,diving}', '{area_unawatuna}',
     'A sheltered bay for swimming, snorkelling and yoga.', 90),
    ('ahangama', 'Ahangama', 'south_coast', 5.9739, 80.3622, 8.0, '{1,2,3,4,11,12}', '{surf,beach,food}', '{}',
     'Laid-back surf breaks, cafes and coworking on the south coast.', 100),
    ('weligama', 'Weligama', 'south_coast', 5.9723, 80.4287, 10.0, '{1,2,3,4,11,12}', '{surf,beach}', '{area_weligama}',
     'A long sandy bay with easy waves for learning to surf.', 110),
    ('mirissa', 'Mirissa', 'south_coast', 5.9483, 80.4552, 8.0, '{1,2,3,4,11,12}', '{beach,wildlife,food}', '{area_mirissa}',
     'Whale watching, palm-lined beaches and seafood dinners.', 120),
    ('matara', 'Matara', 'south_coast', 5.9549, 80.5550, 12.0, '{1,2,3,4,11,12}', '{beach,surf,heritage}', '{}',
     'A busy southern town with a riverside fort and surf at Polhena.', 130),
    ('hiriketiya', 'Hiriketiya', 'south_coast', 5.9647, 80.7061, 7.0, '{1,2,3,4,11,12}', '{surf,beach,wellness}', '{}',
     'A small horseshoe bay with surf, yoga and good coffee.', 140),
    ('tangalle', 'Tangalle', 'south_coast', 6.0242, 80.7937, 14.0, '{1,2,3,4,11,12}', '{beach,nature}', '{}',
     'Long, quiet beaches and turtle nesting at Rekawa.', 150),
    ('kandy', 'Kandy', 'hill_country', 7.2906, 80.6337, 15.0, '{1,2,3,4,7,8,12}', '{heritage,culture,hill_country,markets,food}', '{area_kandy}',
     'The Temple of the Tooth, a lakeside old town and the botanic gardens.', 160),
    ('nuwara-eliya', 'Nuwara Eliya', 'hill_country', 6.9497, 80.7891, 15.0, '{1,2,3,4,7,8,12}', '{hill_country,tea,hiking,nature,viewpoints}', '{}',
     'Cool tea country with estates, waterfalls and Horton Plains.', 170),
    ('ella', 'Ella', 'hill_country', 6.8667, 81.0466, 12.0, '{1,2,3,4,7,8,12}', '{hill_country,hiking,viewpoints,tea,nature}', '{area_ella}',
     'Hikes to Little Adam''s Peak, the Nine Arch Bridge and the hill-country train.', 180),
    ('haputale', 'Haputale', 'hill_country', 6.7689, 80.9597, 12.0, '{1,2,3,4,7,8,12}', '{hill_country,tea,viewpoints,hiking}', '{}',
     'Misty ridges, Lipton''s Seat and tea-estate walks.', 190),
    ('badulla', 'Badulla', 'hill_country', 6.9934, 81.0550, 14.0, '{1,2,3,4,7,8,12}', '{hill_country,nature,hiking}', '{}',
     'End of the hill-country railway, with waterfalls and old temples.', 200),
    ('ratnapura', 'Ratnapura', 'hill_country', 6.6828, 80.3992, 18.0, '{1,2,3,4,12}', '{nature,hiking,heritage}', '{}',
     'Gem town and gateway to Sinharaja rainforest and Adam''s Peak.', 210),
    ('dambulla', 'Dambulla', 'cultural_triangle', 7.8742, 80.6511, 14.0, '{1,2,3,4,7,8,9}', '{heritage,culture}', '{}',
     'Cave temples full of ancient murals and Buddha statues.', 220),
    ('sigiriya', 'Sigiriya', 'cultural_triangle', 7.9570, 80.7603, 14.0, '{1,2,3,4,7,8,9}', '{heritage,hiking,viewpoints,wildlife}', '{}',
     'The Lion Rock fortress, Pidurangala sunrise and elephant safaris nearby.', 230),
    ('anuradhapura', 'Anuradhapura', 'cultural_triangle', 8.3114, 80.4037, 18.0, '{1,2,3,4,7,8,9}', '{heritage,culture}', '{}',
     'The first royal capital: giant stupas and sacred bodhi trees.', 240),
    ('polonnaruwa', 'Polonnaruwa', 'cultural_triangle', 7.9403, 81.0188, 16.0, '{1,2,3,4,7,8,9}', '{heritage,culture,wildlife}', '{}',
     'Medieval royal city ruins, best explored by bicycle.', 250),
    ('trincomalee', 'Trincomalee', 'east_coast', 8.5874, 81.2152, 15.0, '{5,6,7,8,9}', '{beach,diving,wildlife,heritage}', '{}',
     'Clear water at Nilaveli and Pigeon Island, whales and hilltop temples.', 260),
    ('pasikuda', 'Pasikuda', 'east_coast', 7.9272, 81.5645, 12.0, '{5,6,7,8,9}', '{beach,wellness}', '{}',
     'A shallow, calm bay on the east coast for families.', 270),
    ('batticaloa', 'Batticaloa', 'east_coast', 7.7310, 81.6747, 14.0, '{5,6,7,8,9}', '{beach,culture,nature}', '{}',
     'Lagoon town with a Dutch fort and quiet east-coast beaches.', 280),
    ('arugam-bay', 'Arugam Bay', 'east_coast', 6.8417, 81.8358, 12.0, '{5,6,7,8,9}', '{surf,beach,wildlife}', '{area_arugam_bay}',
     'Sri Lanka''s surf capital, with Kumana and lagoon safaris nearby.', 290),
    ('jaffna', 'Jaffna', 'north', 9.6615, 80.0255, 20.0, '{1,2,3,4,5,6,7,8,9}', '{culture,heritage,food}', '{}',
     'Tamil culture, Nallur temple, island ferries and northern cuisine.', 300),
    ('yala', 'Yala / Tissamaharama', 'wildlife_south_east', 6.2828, 81.2872, 25.0, '{2,3,4,5,6,7}', '{wildlife,nature,beach}', '{}',
     'Leopard and elephant safaris in Sri Lanka''s best-known national park.', 310),
    ('udawalawe', 'Udawalawe', 'wildlife_south_east', 6.4428, 80.8872, 20.0, '{1,2,3,4,11,12}', '{wildlife,nature}', '{}',
     'Elephant herds on open grassland and the elephant transit home.', 320)
ON CONFLICT (id) DO NOTHING;
