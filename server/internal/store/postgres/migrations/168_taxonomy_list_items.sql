-- Admin edits to two taxonomy lists: the vibe tags (vendor step V5) and the
-- U7 interest chips. server/internal/taxonomy/taxonomy.json stays the
-- built-in default; a row here replaces the built-in item with the same ID
-- or adds a new one (see internal/taxonomy/overlay.go). No rows means the
-- built-in lists, so this migration changes nothing on its own.
--
-- (list, item_id) is the stable identity: users, match profiles and vendor
-- modes store these IDs, so an ID never changes and an item is hidden,
-- never deleted.
CREATE TABLE IF NOT EXISTS taxonomy_list_items (
    list         TEXT        NOT NULL CHECK (list IN ('vibe_tags', 'interest_chips')),
    item_id      TEXT        NOT NULL CHECK (item_id ~ '^(vibe|int)_[a-z0-9_]{1,43}$'),
    label        TEXT        NOT NULL CHECK (label <> ''),
    vendor_label TEXT        NOT NULL DEFAULT '',
    tags         TEXT[]      NOT NULL DEFAULT '{}',
    sort_order   INTEGER     NOT NULL DEFAULT 0,
    hidden       BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (list, item_id)
);
