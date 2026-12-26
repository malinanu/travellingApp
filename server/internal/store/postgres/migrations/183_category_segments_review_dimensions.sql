-- Categories as the single source (admin task "Categories as single
-- source"): segments become data, each category carries its review
-- sub-rating questions, a sort position and an active switch. The app,
-- vendor portal and admin read all of it from GET /categories and
-- GET /categories/meta instead of their own hard-coded copies.
-- server/internal/seed/data.go stays the seed for a fresh database only.

-- Segments group categories (Food & Drink, Things to do, ...). pin_tone is a
-- key of the app's pin palette. A segment is never deleted (categories point
-- at it by id); it is hidden with active = false. "future" is the
-- affiliate-only group: listed, but never offered at vendor sign-up.
CREATE TABLE IF NOT EXISTS vendor_segments (
    id          TEXT        PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_]{1,39}$'),
    label       TEXT        NOT NULL CHECK (label <> ''),
    pin_tone    TEXT        NOT NULL DEFAULT 'teal' CHECK (pin_tone IN ('coral', 'sun', 'plum', 'clay', 'teal')),
    sort_order  INTEGER     NOT NULL DEFAULT 0,
    onboardable BOOLEAN     NOT NULL DEFAULT TRUE,
    active      BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO vendor_segments (id, label, pin_tone, sort_order, onboardable) VALUES
    ('food_and_drink', 'Food & Drink',    'coral', 10, TRUE),
    ('things_to_do',   'Things to do',    'sun',   20, TRUE),
    ('shopping',       'Shopping',        'plum',  30, TRUE),
    ('services',       'Services',        'clay',  40, TRUE),
    ('brand',          'Brand Partner',   'teal',  50, TRUE),
    ('future',         'Future partners', 'teal',  90, FALSE)
ON CONFLICT (id) DO NOTHING;

-- The review sub-rating questions a category can ask (stars per question on
-- the review form). icon is a Lucide icon name.
CREATE TABLE IF NOT EXISTS review_dimensions (
    id         TEXT        PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_]{0,31}$'),
    label      TEXT        NOT NULL CHECK (label <> ''),
    icon       TEXT        NOT NULL DEFAULT 'Star',
    sort_order INTEGER     NOT NULL DEFAULT 0,
    active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO review_dimensions (id, label, icon, sort_order) VALUES
    ('wifi',       'Wi-Fi',        'Wifi',            10),
    ('food',       'Food & Drink', 'UtensilsCrossed', 20),
    ('atmosphere', 'Atmosphere',   'Sparkles',        30),
    ('service',    'Service',      'ConciergeBell',   40),
    ('value',      'Value',        'Tag',             50)
ON CONFLICT (id) DO NOTHING;

ALTER TABLE vendor_categories
    ADD COLUMN IF NOT EXISTS review_dimensions TEXT[]  NOT NULL DEFAULT '{atmosphere,service,value}',
    ADD COLUMN IF NOT EXISTS sort_order        INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS active            BOOLEAN NOT NULL DEFAULT TRUE;

-- Same questions the app asked before (app/lib/core/utils/review_subratings.dart),
-- so reviews look the same after this migration.
UPDATE vendor_categories SET review_dimensions = '{wifi,food,atmosphere,service,value}' WHERE id = 'coffee';
UPDATE vendor_categories SET review_dimensions = '{wifi,atmosphere,service,value}' WHERE id = 'coworking';
UPDATE vendor_categories SET review_dimensions = '{food,service,atmosphere,value}'
    WHERE id IN ('restaurants', 'takeout', 'street-food', 'desserts');
UPDATE vendor_categories SET review_dimensions = '{atmosphere,service,value,food}'
    WHERE id IN ('bars', 'nightlife', 'rooftop');
UPDATE vendor_categories SET review_dimensions = '{wifi,service,atmosphere,value}'
    WHERE id IN ('hotels', 'hostels', 'villas', 'stays');
