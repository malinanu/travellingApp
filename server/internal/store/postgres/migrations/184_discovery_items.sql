-- Discovery merchandising: admin edits to the app's "What's the plan
-- today?" options, search-screen quick searches and Local Guide prompt
-- chips (plain and rainy-day). The built-in items live in
-- internal/discovery/discovery.go (mirroring the app's bundled lists); a
-- row here replaces the built-in item with the same (slot, item_key) or
-- adds a new one. No rows means the built-in lists, so this migration
-- changes nothing on its own.
--
-- starts_on / ends_on are inclusive calendar days in the discovery time
-- zone (DISCOVERY_TIMEZONE, default Asia/Colombo); NULL is open-ended.
-- area_ids are taxonomy area IDs (area_*); empty shows everywhere.
-- translations: {"si": {"label": "...", "subtitle": "..."}, ...}.
CREATE TABLE IF NOT EXISTS discovery_items (
    slot         TEXT        NOT NULL CHECK (slot IN ('todays_plan', 'search_suggestion', 'guide_prompt', 'guide_prompt_rainy')),
    item_key     TEXT        NOT NULL CHECK (item_key ~ '^[a-z0-9]+(_[a-z0-9]+)*$' AND length(item_key) <= 48),
    label        TEXT        NOT NULL CHECK (label <> ''),
    subtitle     TEXT        NOT NULL DEFAULT '',
    icon         TEXT        NOT NULL DEFAULT '',
    query        TEXT        NOT NULL DEFAULT '',
    moment       TEXT        NOT NULL DEFAULT '',
    tags         TEXT[]      NOT NULL DEFAULT '{}',
    sort_order   INTEGER     NOT NULL DEFAULT 0,
    starts_on    DATE,
    ends_on      DATE,
    area_ids     TEXT[]      NOT NULL DEFAULT '{}',
    translations JSONB       NOT NULL DEFAULT '{}'::jsonb,
    hidden       BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (slot, item_key),
    CHECK (ends_on IS NULL OR starts_on IS NULL OR ends_on >= starts_on)
);
