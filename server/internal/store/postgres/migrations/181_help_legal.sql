-- Help centre and legal documents, edited in the admin panel (Help centre &
-- legal page). Launch list task z8v9xnp425.

-- FAQ entries shown in the traveller app's Help page and the vendor portal.
-- Only active rows are public. translations maps a language code (si, de,
-- ...) to {"question": ..., "answer": ...}; a language with no entry shows
-- the English text.
CREATE TABLE IF NOT EXISTS help_articles (
    id           TEXT PRIMARY KEY,
    audience     TEXT NOT NULL CHECK (audience IN ('traveller', 'vendor')),
    category     TEXT NOT NULL DEFAULT '',
    question     TEXT NOT NULL,
    -- Markdown (paragraphs, lists, **bold**, links).
    answer       TEXT NOT NULL,
    sort_order   INT NOT NULL DEFAULT 0,
    active       BOOLEAN NOT NULL DEFAULT FALSE,
    translations JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_help_articles_audience ON help_articles (audience, active, sort_order);

-- Versioned legal documents. A version is a draft until published_at is
-- set; published versions are never edited again (the admin page shows them
-- read-only), so what a user accepted can always be shown later. At most
-- one draft per document type.
CREATE TABLE IF NOT EXISTS legal_documents (
    id           TEXT PRIMARY KEY,
    doc_type     TEXT NOT NULL CHECK (doc_type IN ('terms', 'privacy', 'vendor_terms')),
    version      INT NOT NULL CHECK (version > 0),
    title        TEXT NOT NULL,
    -- Markdown.
    body         TEXT NOT NULL,
    -- Short "what changed" line shown with the accept prompt.
    change_note  TEXT NOT NULL DEFAULT '',
    published_at TIMESTAMPTZ,
    published_by TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by   TEXT NOT NULL DEFAULT '',
    UNIQUE (doc_type, version)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_legal_documents_one_draft ON legal_documents (doc_type)
    WHERE published_at IS NULL;

-- The Terms version a traveller last accepted (terms) and the vendor terms
-- version a vendor account last accepted (vendor_terms). NULL: never
-- accepted a published version (signed up before the first one, or with
-- Google/Apple, which has no agree box); the app asks them on next launch.
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_terms_version INT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_terms_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_vendor_terms_version INT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS accepted_vendor_terms_at TIMESTAMPTZ;

-- Every acceptance, for due diligence: who accepted which version, when and
-- where (signup = the agree box at registration, prompt = the "we've updated
-- our terms" prompt).
CREATE TABLE IF NOT EXISTS legal_acceptances (
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    doc_type    TEXT NOT NULL,
    version     INT NOT NULL,
    source      TEXT NOT NULL DEFAULT '',
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, doc_type, version)
);

-- The app's FAQ until now (hardcoded in profile_subpages.dart), so the Help
-- page shows the same entries on day one. Admins edit them from here on.
INSERT INTO help_articles (id, audience, category, question, answer, sort_order, active, updated_by) VALUES
    ('faq_seed_deals', 'traveller', 'Deals', 'How do deal codes work?',
     'Claim a deal in the app, then show the SPOTTO code at the counter. The vendor validates it on their side — no printouts needed.', 10, TRUE, 'seed'),
    ('faq_seed_quest', 'traveller', 'Daily Quest', 'What is the Daily Quest?',
     'Check in at the day''s number of spots to unlock its reward, then show the quest screen at the sponsor to claim it.', 20, TRUE, 'seed'),
    ('faq_seed_trips', 'traveller', 'Trips', 'Can friends edit my trip?',
     'Yes — invite them from the trip planner. Collaborators can add and reorder stops; only you can confirm deletions.', 30, TRUE, 'seed'),
    ('faq_seed_offline', 'traveller', 'Using the app', 'Does Spotto work offline?',
     'The map and your claimed codes are cached on your phone. Live features like group location need a connection.', 40, TRUE, 'seed')
ON CONFLICT (id) DO NOTHING;
