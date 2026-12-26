-- Core Engine tags: the activity, vibe, food, stay and transport tags the
-- app's Core Engine (matching, moment predictor, free-text and voice
-- parsing) normalises places, moments and queries to. Until now they were
-- compiled into the app (app/lib/data/catalog/tag_taxonomy.dart); admins
-- now edit them here (Settings > Core Engine tags) and the API serves them
-- at GET /api/v1/taxonomy/tags, which the app fetches at start with the
-- compiled list as its offline fallback.
--
-- slug is the stable identity: places, users.interests and saved
-- preferences store it, so a slug never changes. A tag is deactivated or
-- merged into another (merged_into), never deleted. synonyms are the other
-- words that mean this tag ("roof top" for "rooftop"); matching compares
-- them after lower-casing and turning spaces and underscores into hyphens.
-- translations: {"si": "...", "ta": "..."}; English is label.
CREATE TABLE IF NOT EXISTS core_tags (
    slug         TEXT        PRIMARY KEY CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND length(slug) <= 48),
    category     TEXT        NOT NULL CHECK (category IN ('activity', 'vibe', 'food', 'stay', 'transport')),
    label        TEXT        NOT NULL CHECK (label <> ''),
    synonyms     TEXT[]      NOT NULL DEFAULT '{}',
    related      TEXT[]      NOT NULL DEFAULT '{}',
    parent       TEXT        NOT NULL DEFAULT '',
    description  TEXT        NOT NULL DEFAULT '',
    translations JSONB       NOT NULL DEFAULT '{}'::jsonb,
    sort_order   INTEGER     NOT NULL DEFAULT 0,
    active       BOOLEAN     NOT NULL DEFAULT TRUE,
    merged_into  TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Seed today's compiled list (tag_taxonomy.dart canonicalTags, in order)
-- so nothing changes for the app until an admin edits a tag.
INSERT INTO core_tags (slug, category, label, synonyms, related, sort_order) VALUES
    ('surf', 'activity', 'Surfing', ARRAY['surfing', 'wave-riding', 'dawn-patrol', 'surf-break']::text[], ARRAY['beach-lounging', 'surf-hostel', 'scooter-rental']::text[], 10),
    ('diving-snorkeling', 'activity', 'Diving & Snorkeling', ARRAY['diving', 'snorkeling', 'scuba', 'reef']::text[], ARRAY['beach-lounging', 'eco-friendly']::text[], 20),
    ('whale-watching', 'activity', 'Whale Watching', ARRAY['whales', 'dolphin-watching', 'marine-safari']::text[], ARRAY['ferry-boat', 'seafood']::text[], 30),
    ('safari', 'activity', 'Wildlife Safari', ARRAY['wildlife', 'national-park', 'leopard-safari', 'elephant-safari']::text[], ARRAY['eco-lodge', 'glamping', 'private-driver']::text[], 40),
    ('hiking', 'activity', 'Hiking & Trekking', ARRAY['hike', 'trekking', 'nature-walk', 'ridge-walk']::text[], ARRAY['tea-trail', 'eco-friendly']::text[], 50),
    ('tea-trail', 'activity', 'Tea Estate & Factory', ARRAY['tea-plantation', 'tea-tasting', 'ceylon-tea-tour']::text[], ARRAY['ceylon-tea', 'tea-bungalow', 'scenic-train']::text[], 60),
    ('heritage-temple', 'activity', 'Heritage & Temples', ARRAY['temple', 'cultural-site', 'ancient-ruins', 'fort', 'museum']::text[], ARRAY['quiet', 'bicycle', 'tuk-tuk']::text[], 70),
    ('coworking', 'activity', 'Coworking & Remote Work', ARRAY['remote-work', 'wifi', 'laptop-friendly', 'workspace']::text[], ARRAY['productive', 'specialty-coffee', 'coliving']::text[], 80),
    ('yoga-wellness', 'activity', 'Yoga & Ayurveda', ARRAY['yoga', 'ayurveda', 'meditation', 'spa', 'wellness']::text[], ARRAY['quiet', 'vegan', 'eco-lodge']::text[], 90),
    ('kayaking-sup', 'activity', 'Kayaking & Lagoon SUP', ARRAY['kayaking', 'sup', 'paddleboarding', 'lagoon']::text[], ARRAY['chill', 'eco-friendly']::text[], 100),
    ('cooking-class', 'activity', 'Cooking Class', ARRAY['culinary-class', 'spice-tour']::text[], ARRAY['rice-and-curry', 'sri-lankan-local']::text[], 110),
    ('cycling', 'activity', 'Cycling', ARRAY['bike-tour', 'village-cycling']::text[], ARRAY['bicycle', 'heritage-temple']::text[], 120),
    ('train-journey', 'activity', 'Scenic Train Ride', ARRAY['hill-country-train', 'kandy-ella-train']::text[], ARRAY['scenic-train', 'tea-trail']::text[], 130),
    ('beach-lounging', 'activity', 'Beach & Sunsets', ARRAY['beach', 'beaches', 'sunbathing', 'swim']::text[], ARRAY['sunset-spot', 'beach-shack', 'chill']::text[], 140),
    ('nightlife', 'activity', 'Nightlife & Live Music', ARRAY['party', 'live-music', 'music', 'beach-party', 'club']::text[], ARRAY['loud', 'social', 'craft-cocktails']::text[], 150),
    ('productive', 'vibe', 'Productive', ARRAY['focus', 'work-friendly', 'fast-wifi', 'outlets']::text[], ARRAY['coworking', 'specialty-coffee']::text[], 160),
    ('quiet', 'vibe', 'Quiet & Peaceful', ARRAY['quiet-zone', 'calm', 'serene', 'peaceful']::text[], ARRAY['yoga-wellness', 'tea-bungalow']::text[], 170),
    ('chill', 'vibe', 'Chill & Laid-back', ARRAY['relaxed', 'laid-back', 'slow-travel']::text[], ARRAY['beach-lounging', 'beach-shack']::text[], 180),
    ('social', 'vibe', 'Social & Community', ARRAY['community', 'meet-people', 'communal']::text[], ARRAY['surf-hostel', 'coliving', 'nightlife']::text[], 190),
    ('loud', 'vibe', 'Lively & Loud', ARRAY['energetic', 'buzzing', 'upbeat']::text[], ARRAY['nightlife', 'craft-cocktails']::text[], 200),
    ('crowded', 'vibe', 'Popular & Busy', ARRAY['busy', 'bustling', 'hotspot']::text[], '{}'::text[], 210),
    ('romantic', 'vibe', 'Romantic', ARRAY['honeymoon', 'couples', 'intimate']::text[], ARRAY['sunset-spot', 'fine-dining', 'boutique-hotel']::text[], 220),
    ('luxury', 'vibe', 'Luxury', ARRAY['upscale', 'boutique-luxury', 'refined']::text[], ARRAY['luxury-resort', 'fine-dining', 'private-driver']::text[], 230),
    ('backpacker', 'vibe', 'Backpacker Friendly', ARRAY['budget', 'shoestring', 'cheap-eats']::text[], ARRAY['surf-hostel', 'street-food', 'highway-bus']::text[], 240),
    ('hidden-gem', 'vibe', 'Hidden Gem', ARRAY['offbeat', 'off-the-beaten-path', 'local-secret']::text[], '{}'::text[], 250),
    ('sunset-spot', 'vibe', 'Sunset Spot', ARRAY['sunset', 'golden-hour', 'viewpoint']::text[], ARRAY['beach-lounging', 'craft-cocktails']::text[], 260),
    ('eco-friendly', 'vibe', 'Eco-Friendly', ARRAY['sustainable', 'eco', 'nature-first']::text[], ARRAY['eco-lodge', 'vegan']::text[], 270),
    ('family-friendly', 'vibe', 'Family Friendly', ARRAY['kids', 'family']::text[], ARRAY['private-villa', 'private-driver']::text[], 280),
    ('sri-lankan-local', 'food', 'Sri Lankan Local', ARRAY['food', 'local-food', 'authentic-sri-lankan']::text[], ARRAY['rice-and-curry', 'hoppers-kottu']::text[], 290),
    ('rice-and-curry', 'food', 'Rice & Curry', ARRAY['rice-curry', 'clay-pot-curry']::text[], ARRAY['sri-lankan-local', 'cooking-class']::text[], 300),
    ('hoppers-kottu', 'food', 'Hoppers & Kottu', ARRAY['hoppers', 'appa', 'kottu', 'kottu-roti', 'egg-hopper']::text[], ARRAY['street-food', 'sri-lankan-local']::text[], 310),
    ('seafood', 'food', 'Fresh Seafood', ARRAY['fish-curry', 'crab', 'prawns', 'beach-bbq']::text[], ARRAY['beach-shack', 'beach-lounging']::text[], 320),
    ('specialty-coffee', 'food', 'Specialty Coffee', ARRAY['coffee', 'cafe', 'espresso', 'brunch']::text[], ARRAY['productive', 'coworking']::text[], 330),
    ('ceylon-tea', 'food', 'Ceylon Tea', ARRAY['tea', 'tea-house', 'high-tea']::text[], ARRAY['tea-trail', 'tea-bungalow']::text[], 340),
    ('street-food', 'food', 'Street Food', ARRAY['short-eats', 'isso-vade', 'roti']::text[], ARRAY['backpacker', 'hoppers-kottu']::text[], 350),
    ('vegan', 'food', 'Vegan & Plant-Based', ARRAY['plant-based', 'dairy-free']::text[], ARRAY['yoga-wellness', 'eco-friendly']::text[], 360),
    ('vegetarian', 'food', 'Vegetarian', ARRAY['veg', 'veggie']::text[], '{}'::text[], 370),
    ('halal', 'food', 'Halal', ARRAY['halal-food']::text[], '{}'::text[], 380),
    ('gluten-free', 'food', 'Gluten-Free', ARRAY['gf', 'celiac-friendly']::text[], '{}'::text[], 390),
    ('fine-dining', 'food', 'Fine Dining', ARRAY['tasting-menu', 'gourmet']::text[], ARRAY['luxury', 'romantic']::text[], 400),
    ('beach-shack', 'food', 'Beach Shack & Grill', ARRAY['beach-bar', 'beach-cafe']::text[], ARRAY['chill', 'seafood', 'sunset-spot']::text[], 410),
    ('bakery-pastry', 'food', 'Bakery & Pastry', ARRAY['bakery', 'croissant', 'dessert']::text[], ARRAY['specialty-coffee']::text[], 420),
    ('craft-cocktails', 'food', 'Craft Cocktails & Arrack', ARRAY['cocktails', 'bar', 'arrack', 'sundowner']::text[], ARRAY['sunset-spot', 'nightlife']::text[], 430),
    ('boutique-hotel', 'stay', 'Boutique Hotel', ARRAY['boutique', 'design-hotel']::text[], ARRAY['romantic', 'luxury']::text[], 440),
    ('surf-hostel', 'stay', 'Surf Hostel', ARRAY['hostel', 'dorm', 'surf-camp']::text[], ARRAY['surf', 'social', 'backpacker']::text[], 450),
    ('eco-lodge', 'stay', 'Eco Lodge', ARRAY['treehouse', 'nature-lodge', 'jungle-cabin']::text[], ARRAY['eco-friendly', 'safari', 'quiet']::text[], 460),
    ('tea-bungalow', 'stay', 'Planter''s Tea Bungalow', ARRAY['estate-bungalow', 'colonial-bungalow']::text[], ARRAY['tea-trail', 'ceylon-tea', 'quiet']::text[], 470),
    ('private-villa', 'stay', 'Private Villa', ARRAY['villa', 'pool-villa']::text[], ARRAY['family-friendly', 'luxury']::text[], 480),
    ('guesthouse', 'stay', 'Homestay & Guesthouse', ARRAY['homestay', 'guest-house', 'bnb']::text[], ARRAY['sri-lankan-local', 'backpacker']::text[], 490),
    ('heritage-fort-stay', 'stay', 'Heritage Fort Stay', ARRAY['fort-hotel', 'colonial-stay']::text[], ARRAY['heritage-temple', 'boutique-hotel']::text[], 500),
    ('luxury-resort', 'stay', 'Luxury Resort', ARRAY['resort', '5-star']::text[], ARRAY['luxury', 'fine-dining']::text[], 510),
    ('glamping', 'stay', 'Safari Glamping', ARRAY['tented-camp', 'luxury-camp']::text[], ARRAY['safari', 'eco-friendly']::text[], 520),
    ('coliving', 'stay', 'Coliving', ARRAY['nomad-house', 'co-living']::text[], ARRAY['coworking', 'productive', 'social']::text[], 530),
    ('tuk-tuk', 'transport', 'Tuk-Tuk', ARRAY['tuktuk', 'three-wheeler', 'pickme']::text[], '{}'::text[], 540),
    ('scooter-rental', 'transport', 'Scooter Rental', ARRAY['scooter', 'motorbike', 'moped']::text[], ARRAY['surf']::text[], 550),
    ('scenic-train', 'transport', 'Scenic Train', ARRAY['train', 'railway', 'ella-odyssey']::text[], ARRAY['train-journey']::text[], 560),
    ('private-driver', 'transport', 'Private Car & Driver', ARRAY['driver', 'chauffeur', 'private-transfer']::text[], ARRAY['luxury', 'family-friendly']::text[], 570),
    ('highway-bus', 'transport', 'Expressway & Local Bus', ARRAY['bus', 'express-bus', 'intercity-bus']::text[], ARRAY['backpacker']::text[], 580),
    ('domestic-flight', 'transport', 'Domestic Flight / Seaplane', ARRAY['seaplane', 'cinnamon-air']::text[], ARRAY['luxury']::text[], 590),
    ('bicycle', 'transport', 'Bicycle', ARRAY['bike', 'push-bike']::text[], ARRAY['cycling', 'heritage-temple']::text[], 600),
    ('car-rental', 'transport', 'Self-Drive Car Rental', ARRAY['self-drive', 'rental-car']::text[], '{}'::text[], 610),
    ('walkable', 'transport', 'Walkable', ARRAY['on-foot', 'walking']::text[], '{}'::text[], 620),
    ('ferry-boat', 'transport', 'Boat & Ferry', ARRAY['boat', 'ferry', 'catamaran']::text[], ARRAY['whale-watching']::text[], 630)
ON CONFLICT (slug) DO NOTHING;
