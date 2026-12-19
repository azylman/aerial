-- Modify "entity_facts" table
ALTER TABLE "entity_facts"
  ADD COLUMN "embedding" vector(384) NULL,
  ADD COLUMN "fts_tokens" tsvector GENERATED ALWAYS AS (to_tsvector('simple', fact_text)) STORED;
-- Create index "idx_entity_facts_embedding_hnsw" to table: "entity_facts"
CREATE INDEX "idx_entity_facts_embedding_hnsw" ON "entity_facts" USING hnsw ("embedding" vector_cosine_ops) WHERE ("embedding" IS NOT NULL);
-- Create index "idx_entity_facts_fts" to table: "entity_facts"
CREATE INDEX "idx_entity_facts_fts" ON "entity_facts" USING gin ("fts_tokens");
