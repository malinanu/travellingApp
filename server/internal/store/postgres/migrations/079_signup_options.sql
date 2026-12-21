-- Sign-up (onboarding) options managed from the admin panel: the travel
-- styles of step U1 ("How do you travel?") and the interests of step U2
-- ("What are you into?"). Until now both lists were compiled into the app
-- (app/lib/data/catalog/app_options.dart and tag_taxonomy.dart).
--
-- (kind, slug) is the stable identity. users.travel_style and
-- users.interests hold slugs, so a slug never changes once created and an
-- option is archived (active = false) rather than deleted, keeping every
-- existing user's choices valid.
CREATE TABLE IF NOT EXISTS signup_options (
    kind         TEXT        NOT NULL CHECK (kind IN ('travel_style', 'interest')),
    slug         TEXT        NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,47}$'),
    label        TEXT        NOT NULL CHECK (label <> ''),
    blurb        TEXT        NOT NULL DEFAULT '',
    icon         TEXT        NOT NULL DEFAULT '',
    category     TEXT        NOT NULL DEFAULT '',
    sort_order   INTEGER     NOT NULL DEFAULT 0,
    active       BOOLEAN     NOT NULL DEFAULT TRUE,
    -- {"si": {"label": "...", "blurb": "..."}, ...}; English is label/blurb.
    translations JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, slug)
);

CREATE INDEX IF NOT EXISTS signup_options_kind_order_idx
    ON signup_options (kind, sort_order, slug);

-- Seed today's values so nothing changes for the app or existing users.
-- Travel styles: app_options.dart travelStyles (icons are Lucide names the
-- app maps in spotto_icons.dart). Interests: tag_taxonomy.dart
-- canonicalTags in onboarding order; an empty icon means the app shows its
-- category icon, as onboarding does today.
INSERT INTO signup_options (kind, slug, label, blurb, icon, category, sort_order) VALUES
    ('travel_style', 'nomad', 'Digital Nomad', 'Fast Wi-Fi, good coffee, places to focus.', 'Laptop', '', 10),
    ('travel_style', 'surf', 'Surf Traveler', 'Breaks, board rentals, dawn patrol.', 'Waves', '', 20),
    ('travel_style', 'luxury', 'Luxury', 'Refined stays, fine dining, sunset views.', 'Gem', '', 30),
    ('travel_style', 'backpacker', 'Backpacker', 'Cheap eats, hostels, good company.', 'Backpack', '', 40),
    ('interest', 'surf', 'Surfing', '', '', 'activity', 10),
    ('interest', 'diving-snorkeling', 'Diving & Snorkeling', '', '', 'activity', 20),
    ('interest', 'whale-watching', 'Whale Watching', '', '', 'activity', 30),
    ('interest', 'safari', 'Wildlife Safari', '', '', 'activity', 40),
    ('interest', 'hiking', 'Hiking & Trekking', '', '', 'activity', 50),
    ('interest', 'tea-trail', 'Tea Estate & Factory', '', '', 'activity', 60),
    ('interest', 'heritage-temple', 'Heritage & Temples', '', '', 'activity', 70),
    ('interest', 'coworking', 'Coworking & Remote Work', '', '', 'activity', 80),
    ('interest', 'yoga-wellness', 'Yoga & Ayurveda', '', '', 'activity', 90),
    ('interest', 'kayaking-sup', 'Kayaking & Lagoon SUP', '', '', 'activity', 100),
    ('interest', 'cooking-class', 'Cooking Class', '', '', 'activity', 110),
    ('interest', 'cycling', 'Cycling', '', '', 'activity', 120),
    ('interest', 'train-journey', 'Scenic Train Ride', '', '', 'activity', 130),
    ('interest', 'beach-lounging', 'Beach & Sunsets', '', '', 'activity', 140),
    ('interest', 'nightlife', 'Nightlife & Live Music', '', '', 'activity', 150),
    ('interest', 'productive', 'Productive', '', '', 'vibe', 160),
    ('interest', 'quiet', 'Quiet & Peaceful', '', '', 'vibe', 170),
    ('interest', 'chill', 'Chill & Laid-back', '', '', 'vibe', 180),
    ('interest', 'social', 'Social & Community', '', '', 'vibe', 190),
    ('interest', 'loud', 'Lively & Loud', '', '', 'vibe', 200),
    ('interest', 'crowded', 'Popular & Busy', '', '', 'vibe', 210),
    ('interest', 'romantic', 'Romantic', '', '', 'vibe', 220),
    ('interest', 'luxury', 'Luxury', '', '', 'vibe', 230),
    ('interest', 'backpacker', 'Backpacker Friendly', '', '', 'vibe', 240),
    ('interest', 'hidden-gem', 'Hidden Gem', '', '', 'vibe', 250),
    ('interest', 'sunset-spot', 'Sunset Spot', '', '', 'vibe', 260),
    ('interest', 'eco-friendly', 'Eco-Friendly', '', '', 'vibe', 270),
    ('interest', 'family-friendly', 'Family Friendly', '', '', 'vibe', 280),
    ('interest', 'sri-lankan-local', 'Sri Lankan Local', '', '', 'food', 290),
    ('interest', 'rice-and-curry', 'Rice & Curry', '', '', 'food', 300),
    ('interest', 'hoppers-kottu', 'Hoppers & Kottu', '', '', 'food', 310),
    ('interest', 'seafood', 'Fresh Seafood', '', '', 'food', 320),
    ('interest', 'specialty-coffee', 'Specialty Coffee', '', '', 'food', 330),
    ('interest', 'ceylon-tea', 'Ceylon Tea', '', '', 'food', 340),
    ('interest', 'street-food', 'Street Food', '', '', 'food', 350),
    ('interest', 'vegan', 'Vegan & Plant-Based', '', '', 'food', 360),
    ('interest', 'vegetarian', 'Vegetarian', '', '', 'food', 370),
    ('interest', 'halal', 'Halal', '', '', 'food', 380),
    ('interest', 'gluten-free', 'Gluten-Free', '', '', 'food', 390),
    ('interest', 'fine-dining', 'Fine Dining', '', '', 'food', 400),
    ('interest', 'beach-shack', 'Beach Shack & Grill', '', '', 'food', 410),
    ('interest', 'bakery-pastry', 'Bakery & Pastry', '', '', 'food', 420),
    ('interest', 'craft-cocktails', 'Craft Cocktails & Arrack', '', '', 'food', 430),
    ('interest', 'boutique-hotel', 'Boutique Hotel', '', '', 'stay', 440),
    ('interest', 'surf-hostel', 'Surf Hostel', '', '', 'stay', 450),
    ('interest', 'eco-lodge', 'Eco Lodge', '', '', 'stay', 460),
    ('interest', 'tea-bungalow', 'Planter''s Tea Bungalow', '', '', 'stay', 470),
    ('interest', 'private-villa', 'Private Villa', '', '', 'stay', 480),
    ('interest', 'guesthouse', 'Homestay & Guesthouse', '', '', 'stay', 490),
    ('interest', 'heritage-fort-stay', 'Heritage Fort Stay', '', '', 'stay', 500),
    ('interest', 'luxury-resort', 'Luxury Resort', '', '', 'stay', 510),
    ('interest', 'glamping', 'Safari Glamping', '', '', 'stay', 520),
    ('interest', 'coliving', 'Coliving', '', '', 'stay', 530),
    ('interest', 'tuk-tuk', 'Tuk-Tuk', '', '', 'transport', 540),
    ('interest', 'scooter-rental', 'Scooter Rental', '', '', 'transport', 550),
    ('interest', 'scenic-train', 'Scenic Train', '', '', 'transport', 560),
    ('interest', 'private-driver', 'Private Car & Driver', '', '', 'transport', 570),
    ('interest', 'highway-bus', 'Expressway & Local Bus', '', '', 'transport', 580),
    ('interest', 'domestic-flight', 'Domestic Flight / Seaplane', '', '', 'transport', 590),
    ('interest', 'bicycle', 'Bicycle', '', '', 'transport', 600),
    ('interest', 'car-rental', 'Self-Drive Car Rental', '', '', 'transport', 610),
    ('interest', 'walkable', 'Walkable', '', '', 'transport', 620),
    ('interest', 'ferry-boat', 'Boat & Ferry', '', '', 'transport', 630)
ON CONFLICT (kind, slug) DO NOTHING;
