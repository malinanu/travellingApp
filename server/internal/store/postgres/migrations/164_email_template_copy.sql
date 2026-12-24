-- Email template manager (email plan E8): the editable copy blocks of the
-- emails in internal/http/email_templates.go.
--
-- Every save, reset or restore adds a version; the newest version of a key
-- is the copy in use. blocks holds only the slots that differ from the
-- code's default copy, so '{}' means "default copy" and a slot nobody
-- edited follows the code when its default changes.
CREATE TABLE IF NOT EXISTS email_template_versions (
    email_key        TEXT NOT NULL,
    version          INT NOT NULL CHECK (version > 0),
    blocks           JSONB NOT NULL DEFAULT '{}'::jsonb,
    action           TEXT NOT NULL CHECK (action IN ('edit', 'reset', 'restore')),
    restored_from    INT,
    note             TEXT NOT NULL DEFAULT '',
    created_by       TEXT,
    created_by_email TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (email_key, version)
);
