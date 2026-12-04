-- Migrate semantic-search place embeddings from JSONB to pgvector vector(768)
-- with an HNSW cosine-distance index when the pgvector extension is available.
-- On Postgres instances without pgvector (e.g. vanilla CI postgres:16), this
-- migration is a safe no-op and the store falls back to JSONB + Go ranking.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        CREATE EXTENSION IF NOT EXISTS vector;

        ALTER TABLE places ADD COLUMN IF NOT EXISTS embedding_vec vector(768);

        UPDATE places
        SET embedding_vec = embedding::text::vector(768)
        WHERE embedding IS NOT NULL
          AND embedding_vec IS NULL
          AND jsonb_typeof(embedding) = 'array'
          AND jsonb_array_length(embedding) = 768;

        CREATE INDEX IF NOT EXISTS places_embedding_vec_hnsw
            ON places USING hnsw (embedding_vec vector_cosine_ops);
    END IF;
END
$$;
