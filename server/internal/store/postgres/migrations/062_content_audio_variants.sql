-- Optional AI-generated TTS audio variants for missing languages on audio guides.
-- Flagged with is_ai_voice=true and gated by status='pending_review' until an
-- admin approves them before publishing.
CREATE TABLE IF NOT EXISTS content_audio_variants (
    id          TEXT PRIMARY KEY,
    content_id  TEXT NOT NULL REFERENCES content_items(id) ON DELETE CASCADE,
    language    TEXT NOT NULL,
    audio_path  TEXT NOT NULL DEFAULT '',
    is_ai_voice BOOLEAN NOT NULL DEFAULT true,
    status      TEXT NOT NULL DEFAULT 'pending_review'
                CHECK (status IN ('pending_review', 'approved', 'rejected')),
    reviewed_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (content_id, language)
);

CREATE INDEX IF NOT EXISTS content_audio_variants_content_idx
    ON content_audio_variants (content_id, status);
