package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/docket-mcp/internal/config"
)

const errDomain = "docket-mcp.store"

// DBTX specifies the database interface required by SQLTaskStore.
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// TaskStore defines persistence operations for task embeddings and resolutions.
type TaskStore interface {
	UpdateTaskEmbedding(ctx context.Context, taskID int64, embedding []float32) error
	UpdateTaskEmbeddingAndResolution(ctx context.Context, taskID int64, embedding []float32, resolution string) error
	UpdateTaskResolutionBatch(ctx context.Context, taskIDs []int64, resolution string) error
	FetchTaskResolutions(ctx context.Context, taskIDs []int64) (map[int64]string, error)
	FetchTaskMeta(ctx context.Context, taskIDs []int64) (map[int64]config.TaskMeta, error)
	ClaimTask(ctx context.Context, taskID int64, agent, turnID string, claimedAt time.Time) (bool, error)
	UnclaimTask(ctx context.Context, taskID int64) error
	SearchTasksRRF(ctx context.Context, embedding []float32, queryText string, statusFilter string, limit int) ([]config.ScoredTaskSummary, error)
}

// SQLTaskStore implements TaskStore on top of PostgreSQL 18 tasks table.
type SQLTaskStore struct {
	db DBTX
}

// NewSQLTaskStore creates a new SQLTaskStore.
func NewSQLTaskStore(db DBTX) *SQLTaskStore {
	return &SQLTaskStore{db: db}
}

// UpdateTaskEmbedding updates only the vector embedding for a task without modifying resolution.
func (s *SQLTaskStore) UpdateTaskEmbedding(ctx context.Context, taskID int64, embedding []float32) error {
	if len(embedding) == 0 {
		return nil
	}
	vec := pgvector.NewVector(embedding)
	query := `UPDATE tasks SET embedding = $1 WHERE id = $2;`
	_, err := s.db.ExecContext(ctx, query, vec, taskID)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to update task embedding")
	}
	return nil
}

// UpdateTaskEmbeddingAndResolution persists vector embedding and resolution string for a task.
func (s *SQLTaskStore) UpdateTaskEmbeddingAndResolution(ctx context.Context, taskID int64, embedding []float32, resolution string) error {
	trimmedRes := strings.TrimSpace(resolution)
	if len(embedding) > 0 {
		vec := pgvector.NewVector(embedding)
		query := `UPDATE tasks SET embedding = $1, resolution = $2 WHERE id = $3;`
		_, err := s.db.ExecContext(ctx, query, vec, trimmedRes, taskID)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to update task embedding")
		}
		return nil
	}
	query := `UPDATE tasks SET resolution = $1 WHERE id = $2;`
	_, err := s.db.ExecContext(ctx, query, trimmedRes, taskID)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to update task resolution")
	}
	return nil
}

// UpdateTaskResolutionBatch updates the resolution for multiple task IDs in a single query and clears any claims.
func (s *SQLTaskStore) UpdateTaskResolutionBatch(ctx context.Context, taskIDs []int64, resolution string) error {
	if len(taskIDs) == 0 {
		return nil
	}
	trimmedRes := strings.TrimSpace(resolution)
	query := `UPDATE tasks SET resolution = $1, claimed_by_agent = '', claimed_by_turn_id = '', claimed_at = NULL WHERE id = ANY($2);`
	_, err := s.db.ExecContext(ctx, query, trimmedRes, taskIDs)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to batch update task resolutions")
	}
	return nil
}

// FetchTaskResolutions retrieves resolution strings for the given task IDs.
func (s *SQLTaskStore) FetchTaskResolutions(ctx context.Context, taskIDs []int64) (map[int64]string, error) {
	meta, err := s.FetchTaskMeta(ctx, taskIDs)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to fetch task resolutions")
	}
	result := make(map[int64]string, len(meta))
	for id, m := range meta {
		result[id] = m.Resolution
	}
	return result, nil
}

// FetchTaskMeta retrieves metadata (resolution and claims) for the given task IDs.
func (s *SQLTaskStore) FetchTaskMeta(ctx context.Context, taskIDs []int64) (map[int64]config.TaskMeta, error) {
	result := make(map[int64]config.TaskMeta, len(taskIDs))
	if len(taskIDs) == 0 {
		return result, nil
	}
	query := `SELECT id, COALESCE(resolution, ''), COALESCE(claimed_by_agent, ''), COALESCE(claimed_by_turn_id, ''), claimed_at FROM tasks WHERE id = ANY($1);`
	rows, err := s.db.QueryContext(ctx, query, taskIDs)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to fetch task meta")
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var res, agent, turnID string
		var claimedAt *time.Time
		if err := rows.Scan(&id, &res, &agent, &turnID, &claimedAt); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to scan task meta")
		}
		result[id] = config.TaskMeta{
			Resolution:      res,
			ClaimedByAgent:  agent,
			ClaimedByTurnID: turnID,
			ClaimedAt:       claimedAt,
		}
	}
	return result, rows.Err()
}

// ClaimTask atomically claims an open, unclaimed task for an agent and turn ID.
func (s *SQLTaskStore) ClaimTask(ctx context.Context, taskID int64, agent, turnID string, claimedAt time.Time) (bool, error) {
	query := `UPDATE tasks SET claimed_by_agent = $2, claimed_by_turn_id = $3, claimed_at = $4 WHERE id = $1 AND done = false AND COALESCE(claimed_by_agent, '') = '' AND COALESCE(claimed_by_turn_id, '') = '';`
	res, err := s.db.ExecContext(ctx, query, taskID, agent, turnID, claimedAt)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "failed to claim task")
	}
	tag, err := res.RowsAffected()
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "failed to get rows affected")
	}
	return tag > 0, nil
}

// UnclaimTask releases a task's claim.
func (s *SQLTaskStore) UnclaimTask(ctx context.Context, taskID int64) error {
	query := `UPDATE tasks SET claimed_by_agent = '', claimed_by_turn_id = '', claimed_at = NULL WHERE id = $1;`
	_, err := s.db.ExecContext(ctx, query, taskID)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to unclaim task")
	}
	return nil
}

// SearchTasksRRF executes a 70/30 Hybrid Weighted RRF search over Vikunja's tasks table.
func (s *SQLTaskStore) SearchTasksRRF(ctx context.Context, embedding []float32, queryText string, statusFilter string, limit int) ([]config.ScoredTaskSummary, error) {
	if limit <= 0 {
		limit = 10
	}
	filter := strings.TrimSpace(statusFilter)
	if filter == "" {
		filter = config.TaskStatusOpen
	}

	hasVector := len(embedding) == 384
	var vecArg any
	if hasVector {
		vecArg = pgvector.NewVector(embedding)
	} else {
		vecArg = pgvector.NewVector(make([]float32, 384))
	}

	query := `WITH filtered_tasks AS (
	SELECT id, title, done, resolution, embedding, fts_tokens,
	       claimed_by_agent, claimed_by_turn_id, claimed_at
	FROM tasks
	WHERE (
		CASE
			WHEN $4 = 'open' THEN (done = false)
			WHEN $4 = 'completed' THEN (done = true AND COALESCE(resolution, '') != 'wont_do')
			WHEN $4 = 'wont_do' THEN (done = true AND resolution = 'wont_do')
			ELSE true
		END
	)
), vector_hits AS (
	SELECT id, ROW_NUMBER() OVER (ORDER BY embedding <=> $1) AS rank
	FROM filtered_tasks
	WHERE $5 AND embedding IS NOT NULL
	ORDER BY embedding <=> $1
	LIMIT $2
), text_hits AS (
	SELECT id, ROW_NUMBER() OVER (ORDER BY ts_rank_cd(fts_tokens, websearch_to_tsquery('simple', $3)) DESC) AS rank
	FROM filtered_tasks
	WHERE fts_tokens @@ websearch_to_tsquery('simple', $3)
	LIMIT $2
), rrf AS (
	SELECT COALESCE(v.id, t.id) AS id,
	       ((COALESCE(0.70 / (60.0 + v.rank), 0.0) + COALESCE(0.30 / (60.0 + t.rank), 0.0)) * 60.0) AS score
	FROM vector_hits v
	FULL OUTER JOIN text_hits t ON v.id = t.id
)
SELECT f.id, f.title, f.done, COALESCE(f.resolution, ''), r.score,
       COALESCE(f.claimed_by_agent, ''), COALESCE(f.claimed_by_turn_id, ''), f.claimed_at
FROM rrf r
JOIN filtered_tasks f ON f.id = r.id
ORDER BY r.score DESC
LIMIT $2;`

	rows, err := s.db.QueryContext(ctx, query, vecArg, limit, strings.TrimSpace(queryText), filter, hasVector)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "hybrid rrf search failed")
	}
	defer rows.Close()

	var results []config.ScoredTaskSummary
	for rows.Next() {
		var id int64
		var title string
		var done bool
		var res string
		var score float64
		var claimedByAgent string
		var claimedByTurnID string
		var claimedAt *time.Time
		if err := rows.Scan(&id, &title, &done, &res, &score, &claimedByAgent, &claimedByTurnID, &claimedAt); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to scan scored task row")
		}
		status := config.ResolveTaskStatus(done, res)
		results = append(results, config.ScoredTaskSummary{
			ID:              id,
			Title:           title,
			Status:          status,
			Score:           score,
			ClaimedByAgent:  claimedByAgent,
			ClaimedByTurnID: claimedByTurnID,
			ClaimedAt:       claimedAt,
		})
	}
	return results, rows.Err()
}
