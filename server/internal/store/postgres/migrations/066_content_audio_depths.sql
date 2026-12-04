-- Extend content_audio_variants with depth levels (quick, standard, in_depth),
-- audio duration in seconds, and read-later text for travellers who prefer reading.
ALTER TABLE content_audio_variants
    ADD COLUMN IF NOT EXISTS depth TEXT NOT NULL DEFAULT 'standard'
        CHECK (depth IN ('quick', 'standard', 'in_depth')),
    ADD COLUMN IF NOT EXISTS audio_seconds INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS read_later_text TEXT NOT NULL DEFAULT '';

ALTER TABLE content_audio_variants
    DROP CONSTRAINT IF EXISTS content_audio_variants_content_id_language_key;

ALTER TABLE content_audio_variants
    ADD CONSTRAINT content_audio_variants_content_lang_depth_key
        UNIQUE (content_id, language, depth);
