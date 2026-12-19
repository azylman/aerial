package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
	"github.com/samber/oops"
)

// Shared write-time semantic reconciliation similarity thresholds for facts and entity_facts.
const (
	FactSemanticReinforceThreshold = 0.88
	FactTier3MinSimilarity         = 0.60

	defaultNearestEntityFactsLimit = 5
)

// ScoredEntityFactWithEmbedding holds a candidate entity fact, its optional vector embedding, and hybrid retrieval score.
type ScoredEntityFactWithEmbedding struct {
	Fact      EntityFact
	Embedding []float32
	Score     float64
}

func nullableVector(embedding []float32) sql.Null[pgvector.Vector] {
	if len(embedding) != ExpectedEmbeddingDim {
		return sql.Null[pgvector.Vector]{}
	}
	return sql.Null[pgvector.Vector]{
		V:     pgvector.NewVector(embedding),
		Valid: true,
	}
}

func (s *SQLStore) queryEntityFacts(ctx context.Context, op, query string, args ...any) ([]EntityFact, error) {
	results := make([]EntityFact, 0)
	err := s.queryEachRow(ctx, op, query, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		if scanErr := rows.Scan(&ef.ID, &ef.EntityID, &ef.EntityName, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt); scanErr != nil {
			return scanErr
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		results = append(results, ef)
		return nil
	}, args...)
	if err != nil {
		return nil, err
	}
	return results, nil
}

// ListUnembeddedEntityFacts returns up to limit entity_facts rows whose embedding is NULL,
// ordered newest-first so active entities are backfilled ahead of older rows.
func (s *SQLStore) ListUnembeddedEntityFacts(ctx context.Context, limit int) ([]EntityFact, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultUnembeddedBatchLimit
	}
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	const query = `SELECT ef.id, ef.entity_id, e.canonical_name, ef.fact_id, ef.fact_text, ef.source_thread_id, ef.created_at, ef.updated_at
		FROM entity_facts ef
		JOIN entities e ON e.id = ef.entity_id
		WHERE ef.embedding IS NULL
		ORDER BY ef.updated_at DESC, ef.id DESC
		LIMIT $1`

	return s.queryEntityFacts(queryCtx, "unembedded entity facts", query, limit)
}

// UpdateEntityFactEmbedding writes a 384-dim embedding for an entity_facts row without
// disturbing updated_at so backfill does not distort recency ordering.
func (s *SQLStore) UpdateEntityFactEmbedding(ctx context.Context, id int64, embedding []float32) error {
	if id <= 0 {
		return oops.In(errDomain).Errorf("entity fact id must be positive")
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return oops.In(errDomain).Errorf("invalid embedding dimension: expected %d, got %d", ExpectedEmbeddingDim, len(embedding))
	}
	return s.execExpectRow(ctx, "update entity fact embedding", `UPDATE entity_facts SET embedding = $1 WHERE id = $2`, ErrFactNotFound, pgvector.NewVector(embedding), id)
}

// FindNearestScoredEntityFacts resolves entityName read-only by case-insensitive canonical name
// or alias and returns up to limit embedded entity_facts rows for that entity whose cosine
// similarity to embedding is >= minSim, ordered by distance ASC, updated_at DESC, id DESC.
func (s *SQLStore) FindNearestScoredEntityFacts(ctx context.Context, entityName string, embedding []float32, limit int, minSim float64) ([]ScoredFact, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	trimmedName := strings.TrimSpace(entityName)
	if trimmedName == "" {
		return nil, oops.In(errDomain).New("entity name cannot be empty")
	}
	if len(embedding) != ExpectedEmbeddingDim {
		return nil, oops.In(errDomain).Errorf("invalid embedding dimension: expected %d, got %d", ExpectedEmbeddingDim, len(embedding))
	}
	if limit <= 0 {
		limit = defaultNearestEntityFactsLimit
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const resolveEntitySQL = `SELECT id FROM (
		SELECT id, 0 AS prio FROM entities WHERE LOWER(canonical_name) = LOWER($1)
		UNION ALL
		SELECT entity_id AS id, 1 AS prio FROM entity_aliases WHERE LOWER(alias) = LOWER($1)
	) matches
	ORDER BY prio ASC
	LIMIT 1`

	var entityID int64
	err := s.db.QueryRowContext(queryCtx, resolveEntitySQL, trimmedName).Scan(&entityID)
	if errors.Is(err, sql.ErrNoRows) {
		return []ScoredFact{}, nil
	}
	if err != nil {
		return nil, oops.In(errDomain).With("entity_name", trimmedName).Wrapf(err, "failed to resolve entity id")
	}

	const query = `SELECT id, fact_text, source_thread_id, created_at, updated_at,
		       (1.0 - (embedding <=> $2))::float8 AS similarity
		FROM entity_facts
		WHERE entity_id = $1
		  AND embedding IS NOT NULL
		  AND (1.0 - (embedding <=> $2)) >= $3
		ORDER BY embedding <=> $2 ASC, updated_at DESC, id DESC
		LIMIT $4`

	results := make([]ScoredFact, 0)
	if err := s.queryEachRow(queryCtx, "nearest scored entity facts", query, func(rows *sql.Rows) error {
		var f Fact
		var createdAt, updatedAt FactTime
		var sim float64
		if scanErr := rows.Scan(&f.ID, &f.FactText, &f.SourceThreadID, &createdAt, &updatedAt, &sim); scanErr != nil {
			return scanErr
		}
		f.CreatedAt = createdAt.Time
		f.LastReinforcedAt = updatedAt.Time
		results = append(results, ScoredFact{
			Fact:  f,
			Score: sim,
		})
		return nil
	}, entityID, pgvector.NewVector(embedding), minSim, limit); err != nil {
		return nil, err
	}
	return results, nil
}

// UpdateEntityFact replaces an entity fact's text and optional embedding and refreshes updated_at.
func (s *SQLStore) UpdateEntityFact(ctx context.Context, id int64, factText string, embedding []float32) error {
	if id <= 0 {
		return oops.In(errDomain).New("entity fact id must be positive")
	}
	trimmedText := strings.TrimSpace(factText)
	if trimmedText == "" {
		return oops.In(errDomain).New("entity fact text cannot be empty")
	}
	const query = `UPDATE entity_facts SET fact_text = $1, embedding = $2::vector(384), updated_at = NOW() WHERE id = $3`
	return s.execExpectRow(ctx, "update entity fact", query, ErrFactNotFound, trimmedText, nullableVector(embedding), id)
}

// ReinforceEntityFact refreshes updated_at for an existing entity fact.
func (s *SQLStore) ReinforceEntityFact(ctx context.Context, id int64) error {
	if id <= 0 {
		return oops.In(errDomain).New("entity fact id must be positive")
	}
	return s.execExpectRow(ctx, "reinforce entity fact", `UPDATE entity_facts SET updated_at = NOW() WHERE id = $1`, ErrFactNotFound, id)
}

// DeleteEntityFact removes an entity fact by ID.
func (s *SQLStore) DeleteEntityFact(ctx context.Context, id int64) error {
	if id <= 0 {
		return oops.In(errDomain).New("entity fact id must be positive")
	}
	return s.execExpectRow(ctx, "delete entity fact", `DELETE FROM entity_facts WHERE id = $1`, ErrFactNotFound, id)
}

// ListEntityFactsWithEmbeddings returns all entity_facts rows that possess a non-NULL embedding.
func (s *SQLStore) ListEntityFactsWithEmbeddings(ctx context.Context) ([]ScoredEntityFactWithEmbedding, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	const query = `SELECT ef.id, ef.entity_id, e.canonical_name, ef.fact_id, ef.fact_text, ef.source_thread_id, ef.created_at, ef.updated_at, ef.embedding
		FROM entity_facts ef
		JOIN entities e ON e.id = ef.entity_id
		WHERE ef.embedding IS NOT NULL
		ORDER BY ef.entity_id ASC, ef.id ASC`

	results := make([]ScoredEntityFactWithEmbedding, 0)
	if err := s.queryEachRow(queryCtx, "entity facts with embeddings", query, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		var vec sql.Null[pgvector.Vector]
		if err := rows.Scan(&ef.ID, &ef.EntityID, &ef.EntityName, &fid, &ef.FactText, &ef.SourceThreadID, &createdAt, &updatedAt, &vec); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		if vec.Valid {
			ef.Embedding = vec.V.Slice()
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		results = append(results, ScoredEntityFactWithEmbedding{
			Fact:      ef,
			Embedding: ef.Embedding,
		})
		return nil
	}); err != nil {
		return nil, err
	}
	return results, nil
}

func dedupDropIDs(dropIDs []int64, keepID int64) []int64 {
	seen := make(map[int64]struct{}, len(dropIDs))
	filtered := make([]int64, 0, len(dropIDs))
	for _, id := range dropIDs {
		if id <= 0 || id == keepID {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		filtered = append(filtered, id)
	}
	return filtered
}

// MergeDuplicateEntityFacts atomically updates keepID with merged text and optional
// embedding, preserves a non-null fact_id from same-entity dropped rows when keepID's
// fact_id is NULL, and deletes dropIDs scoped strictly to keepID's entity_id.
func (s *SQLStore) MergeDuplicateEntityFacts(ctx context.Context, keepID int64, dropIDs []int64, mergedText string, mergedEmbedding []float32) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	if keepID <= 0 {
		return oops.In(errDomain).Errorf("keep_id must be positive")
	}
	trimmedText := strings.TrimSpace(mergedText)
	if trimmedText == "" {
		return oops.In(errDomain).Errorf("merged fact text cannot be empty")
	}

	filtered := dedupDropIDs(dropIDs, keepID)
	if len(filtered) == 0 {
		return nil
	}

	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	var tx *sql.Tx
	execDB := s.db
	if db, ok := s.db.(*sql.DB); ok {
		var err error
		tx, err = db.BeginTx(queryCtx, nil)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to begin entity fact merge transaction")
		}
		defer func() {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				_ = rbErr
			}
		}()
		execDB = tx
	}

	const updateQuery = `UPDATE entity_facts
		SET fact_text = $1,
		    embedding = $2::vector(384),
		    fact_id = COALESCE(
		        fact_id,
		        (SELECT d.fact_id
		         FROM entity_facts d
		         WHERE d.id = ANY($3)
		           AND d.id <> $4
		           AND d.entity_id = (SELECT k.entity_id FROM entity_facts k WHERE k.id = $4)
		           AND d.fact_id IS NOT NULL
		         ORDER BY d.updated_at DESC, d.id DESC
		         LIMIT 1)
		    ),
		    updated_at = NOW()
		WHERE id = $4`
	res, err := execDB.ExecContext(queryCtx, updateQuery, trimmedText, nullableVector(mergedEmbedding), filtered, keepID)
	if err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to update kept entity fact")
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to check updated entity fact rows")
	}
	if rows == 0 {
		return ErrFactNotFound
	}

	const deleteQuery = `DELETE FROM entity_facts
		WHERE id = ANY($1)
		  AND id <> $2
		  AND entity_id = (SELECT entity_id FROM entity_facts WHERE id = $2)`
	if _, err := execDB.ExecContext(queryCtx, deleteQuery, filtered, keepID); err != nil {
		return oops.In(errDomain).With("keep_id", keepID).Wrapf(err, "failed to delete duplicate entity facts")
	}

	if tx != nil {
		if err := tx.Commit(); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to commit entity fact merge transaction")
		}
	}
	return nil
}

const searchEntityFactsHybridSQL = `WITH corpus_stats AS (
	SELECT GREATEST(COUNT(*)::float8, 1.0) AS total_docs,
	       GREATEST(COALESCE(AVG(GREATEST(1, length(fts_tokens))::float8), 1.0), 1.0) AS avg_len
	FROM entity_facts
), query_terms AS (
	SELECT DISTINCT to_tsquery('simple', lexeme) AS tsq
	FROM unnest($3::text[]) AS u(lexeme)
), term_idf AS (
	SELECT q.tsq,
	       LN((cs.total_docs + 1.0) / (COUNT(ef.id)::float8 + 1.0)) AS idf
	FROM query_terms q
	CROSS JOIN corpus_stats cs
	LEFT JOIN entity_facts ef ON ef.fts_tokens @@ q.tsq
	GROUP BY q.tsq, cs.total_docs
), sparse_hits AS (
	SELECT ef.id,
	       SUM(t.idf) / (0.25 + 0.75 * GREATEST(1, length(ef.fts_tokens))::float8 / cs.avg_len) AS bm25
	FROM entity_facts ef
	JOIN term_idf t ON ef.fts_tokens @@ t.tsq
	CROSS JOIN corpus_stats cs
	GROUP BY ef.id, ef.fts_tokens, cs.avg_len
	ORDER BY bm25 DESC
	LIMIT $2
), dense_hits AS (
	SELECT id
	FROM entity_facts
	WHERE embedding IS NOT NULL
	ORDER BY embedding <=> $1
	LIMIT $2
), candidate_ids AS (
	SELECT id FROM dense_hits
	UNION
	SELECT id FROM sparse_hits
), scored AS (
	SELECT ef.id, ef.entity_id, e.canonical_name AS entity_name,
	       ef.fact_id, ef.fact_text, ef.source_thread_id,
	       ef.created_at, ef.updated_at, ef.embedding,
	       COALESCE(b.bm25, 0.0) AS bm25,
	       (COALESCE(GREATEST(0.0, (1.0 - (ef.embedding <=> $1))::float8), 0.0)
	        + $4::float8 * (COALESCE(b.bm25, 0.0) / (COALESCE(b.bm25, 0.0) + $5::float8)))
	       * (0.90 + 0.10 * POWER(1.0 + GREATEST(0.0, EXTRACT(EPOCH FROM (NOW() - ef.updated_at)) / 86400.0) / 30.0, -0.35)) AS score
	FROM candidate_ids c
	JOIN entity_facts ef ON ef.id = c.id
	JOIN entities e ON e.id = ef.entity_id
	LEFT JOIN sparse_hits b ON b.id = ef.id
)
SELECT id, entity_id, entity_name, fact_id, fact_text, source_thread_id, created_at, updated_at, embedding, score
FROM scored
WHERE score >= $6 OR (embedding IS NULL AND bm25 > 0)
ORDER BY (CASE WHEN embedding IS NOT NULL THEN 0 ELSE 1 END) ASC, score DESC NULLS LAST, updated_at DESC, id DESC
LIMIT $2;`

const searchEntityFactsSparseSQL = `WITH corpus_stats AS (
	SELECT GREATEST(COUNT(*)::float8, 1.0) AS total_docs,
	       GREATEST(COALESCE(AVG(GREATEST(1, length(fts_tokens))::float8), 1.0), 1.0) AS avg_len
	FROM entity_facts
), query_terms AS (
	SELECT DISTINCT to_tsquery('simple', lexeme) AS tsq
	FROM unnest($2::text[]) AS u(lexeme)
), term_idf AS (
	SELECT q.tsq,
	       LN((cs.total_docs + 1.0) / (COUNT(ef.id)::float8 + 1.0)) AS idf
	FROM query_terms q
	CROSS JOIN corpus_stats cs
	LEFT JOIN entity_facts ef ON ef.fts_tokens @@ q.tsq
	GROUP BY q.tsq, cs.total_docs
), sparse_hits AS (
	SELECT ef.id,
	       SUM(t.idf) / (0.25 + 0.75 * GREATEST(1, length(ef.fts_tokens))::float8 / cs.avg_len) AS bm25
	FROM entity_facts ef
	JOIN term_idf t ON ef.fts_tokens @@ t.tsq
	CROSS JOIN corpus_stats cs
	GROUP BY ef.id, ef.fts_tokens, cs.avg_len
	ORDER BY bm25 DESC
	LIMIT $1
), scored AS (
	SELECT ef.id, ef.entity_id, e.canonical_name AS entity_name,
	       ef.fact_id, ef.fact_text, ef.source_thread_id,
	       ef.created_at, ef.updated_at, ef.embedding,
	       b.bm25,
	       ($3::float8 * (b.bm25 / (b.bm25 + $4::float8)))
	       * (0.90 + 0.10 * POWER(1.0 + GREATEST(0.0, EXTRACT(EPOCH FROM (NOW() - ef.updated_at)) / 86400.0) / 30.0, -0.35)) AS score
	FROM sparse_hits b
	JOIN entity_facts ef ON ef.id = b.id
	JOIN entities e ON e.id = ef.entity_id
)
SELECT id, entity_id, entity_name, fact_id, fact_text, source_thread_id, created_at, updated_at, embedding, score
FROM scored
WHERE score >= $5 OR bm25 > 0
ORDER BY (CASE WHEN embedding IS NOT NULL THEN 0 ELSE 1 END) ASC, score DESC NULLS LAST, updated_at DESC, id DESC
LIMIT $1;`

// SearchCandidateEntityFacts performs hybrid retrieval over entity_facts (joining entities
// for EntityName) using cosine similarity, saturating IDF-BM25 sparse boost, and recency
// decay. When embedding is empty or wrong-dim, it falls back to sparse-only FTS retrieval.
// Unembedded rows matching the sparse query are preserved even below minScore and ordered last.
func (s *SQLStore) SearchCandidateEntityFacts(ctx context.Context, embedding []float32, queryText string, candidateLimit int, minScore float64) ([]ScoredEntityFactWithEmbedding, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	queryText = strings.TrimSpace(queryText)
	if queryText == "" {
		return nil, nil
	}
	if candidateLimit <= 0 {
		candidateLimit = DefaultCandidateLimit
	}
	if minScore <= 0 {
		minScore = DefaultMinScore
	}

	lexemes := ExtractQueryLexemes(queryText)
	hasDense := len(embedding) == ExpectedEmbeddingDim
	if !hasDense && len(lexemes) == 0 {
		return nil, nil
	}

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	var query string
	var args []any
	if hasDense {
		query = searchEntityFactsHybridSQL
		args = []any{pgvector.NewVector(embedding), candidateLimit, lexemes, DefaultSparseBoost, DefaultBM25SaturationK, minScore}
	} else {
		query = searchEntityFactsSparseSQL
		args = []any{candidateLimit, lexemes, DefaultSparseBoost, DefaultBM25SaturationK, minScore}
	}

	results := make([]ScoredEntityFactWithEmbedding, 0)
	if err := s.queryEachRow(queryCtx, "candidate entity facts", query, func(rows *sql.Rows) error {
		var ef EntityFact
		var fid sql.NullInt64
		var createdAt, updatedAt FactTime
		var vec sql.Null[pgvector.Vector]
		var score float64
		if err := rows.Scan(
			&ef.ID, &ef.EntityID, &ef.EntityName,
			&fid, &ef.FactText, &ef.SourceThreadID,
			&createdAt, &updatedAt, &vec, &score,
		); err != nil {
			return err
		}
		if fid.Valid {
			v := fid.Int64
			ef.FactID = &v
		}
		if vec.Valid {
			ef.Embedding = vec.V.Slice()
		}
		ef.CreatedAt = createdAt.Time
		ef.UpdatedAt = updatedAt.Time
		results = append(results, ScoredEntityFactWithEmbedding{
			Fact:      ef,
			Embedding: ef.Embedding,
			Score:     score,
		})
		return nil
	}, args...); err != nil {
		return nil, err
	}
	return results, nil
}
