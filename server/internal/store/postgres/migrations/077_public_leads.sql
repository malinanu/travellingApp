-- Public marketing website contact & newsletter submissions.
CREATE TABLE IF NOT EXISTS public_leads (
    id         TEXT PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('contact', 'newsletter')),
    name       TEXT NOT NULL DEFAULT '',
    email      TEXT NOT NULL,
    who        TEXT NOT NULL DEFAULT '',
    message    TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS public_leads_kind_created_idx ON public_leads (kind, created_at DESC);
