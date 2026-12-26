-- Admin event editing (z8v9xnp428): ticket link, tags and a featured flag on
-- events, and event_saves, the travellers who saved an event, so they can be
-- told when its time or venue changes.
ALTER TABLE events ADD COLUMN IF NOT EXISTS ticket_url TEXT NOT NULL DEFAULT '';
ALTER TABLE events ADD COLUMN IF NOT EXISTS tags TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE events ADD COLUMN IF NOT EXISTS featured BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS event_saves (
    event_id   TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, user_id)
);
CREATE INDEX IF NOT EXISTS event_saves_user_idx ON event_saves (user_id, created_at DESC);
