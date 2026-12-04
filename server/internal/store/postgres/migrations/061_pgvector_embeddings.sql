-- Migrate semantic-search place embeddings from JSONB to pgvector vector(768)
-- with an HNSW cosine-distance index for fast nearest-neighbour candidate search.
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
