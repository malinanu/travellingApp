-- Events table for vendor-hosted and admin-created community events.
CREATE TABLE IF NOT EXISTS events (
    id              TEXT PRIMARY KEY,
    vendor_id       TEXT REFERENCES vendors(id) ON DELETE CASCADE,
    place_id        TEXT REFERENCES places(id) ON DELETE SET NULL,
    title           TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT 'general',
    starts_at       TIMESTAMPTZ NOT NULL,
    ends_at         TIMESTAMPTZ,
    recurrence_rule TEXT NOT NULL DEFAULT '',
    price_minor     BIGINT NOT NULL DEFAULT 0,
    currency        TEXT NOT NULL DEFAULT 'LKR',
    cover_url       TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'cancelled')),
    is_community    BOOLEAN NOT NULL DEFAULT false,
    lat             DOUBLE PRECISION NOT NULL DEFAULT 0,
    lng             DOUBLE PRECISION NOT NULL DEFAULT 0,
    region_id       TEXT NOT NULL DEFAULT '',
    venue_name      TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS events_status_starts_idx ON events (status, starts_at);
CREATE INDEX IF NOT EXISTS events_place_starts_idx ON events (place_id, starts_at) WHERE place_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS events_vendor_idx ON events (vendor_id, starts_at DESC) WHERE vendor_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS events_region_idx ON events (region_id, starts_at) WHERE region_id <> '';
