// Package store holds the Vanadis PostgreSQL persistence contract, the pgx
// implementation, and the row-scan helpers shared by the service packages.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/vanadis/internal/model"
)

const jsonNull = "null"

// VanadisStore defines the persistence contract for Vanadis builds and chunks.
type VanadisStore interface {
	GetBuild(ctx context.Context, buildID string) (*model.VanadisBuild, []model.VanadisChunk, error)
	ListBuilds(ctx context.Context, limit int) ([]model.VanadisBuildEntry, error)
	GetChunk(ctx context.Context, chunkID string) (*model.VanadisChunk, *model.VanadisBuild, error)
	PreRecordChunkPR(ctx context.Context, chunkID, repo string, prNumber int) error
	UpdateChunkActiveStep(ctx context.Context, chunkID, activeStep string) error
}

// QueryExecer abstracts the pgx query surface consumed by PostgresVanadisStore.
type QueryExecer interface {
	Exec(ctx context.Context, query string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, query string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// PostgresVanadisStore implements VanadisStore backed by PostgreSQL (pgxpool.Pool).
type PostgresVanadisStore struct {
	db QueryExecer
}

// NewPostgresVanadisStore constructs a new PostgresVanadisStore.
func NewPostgresVanadisStore(db QueryExecer) *PostgresVanadisStore {
	return &PostgresVanadisStore{db: db}
}

// RowScanner abstracts a single scannable row.
type RowScanner interface {
	Scan(dest ...any) error
}

// BuildColumns is the vanadis_builds SELECT list ScanBuild consumes, in its destination order.
// Every query whose rows go through ScanBuild must select exactly these columns.
const BuildColumns = `id, COALESCE(NULLIF(agent, ''), 'aerial'), thread_id, tier, COALESCE(NULLIF(title, ''), objective), objective, COALESCE(shared_context, ''), status, status_message_id, card_key, sink_requested_seq, prep_steps, quiet, created_at, updated_at`

// ScanBuild scans one row selected with BuildColumns.
func ScanBuild(s RowScanner) (model.VanadisBuild, error) {
	var b model.VanadisBuild
	var rawPrepSteps []byte
	err := s.Scan(&b.ID, &b.Agent, &b.ThreadID, &b.Tier, &b.Title, &b.Objective, &b.SharedContext, &b.Status, &b.StatusMessageID, &b.CardKey, &b.SinkRequestedSeq, &rawPrepSteps, &b.Quiet, &b.CreatedAt, &b.UpdatedAt)
	if err == nil {
		if strings.TrimSpace(b.Agent) == "" {
			b.Agent = "aerial"
		}
		b.PrepSteps = buildplan.UnmarshalPrepSteps(rawPrepSteps)
	}
	return b, err
}

// ScanChunks scans ordered vanadis_chunks rows into VanadisChunk values.
func ScanChunks(rows pgx.Rows) ([]model.VanadisChunk, error) {
	chunks := make([]model.VanadisChunk, 0)
	for rows.Next() {
		var c model.VanadisChunk
		var startedAt, completedAt sql.NullTime
		var rawCIChecks, rawRolloutState []byte
		if err := rows.Scan(
			&c.ID, &c.BuildID, &c.ChunkIndex, &c.Mode, &c.Repo, &c.Title, &c.Instructions,
			&c.TargetFiles, &c.TargetSymbols, &c.Effort, &c.AcceptanceCriteria, &c.Status, &c.ActiveStep,
			&c.PRNumber, &c.StallNudges, &c.DependsOn, &c.CIFailCount, &rawCIChecks,
			&rawRolloutState, &c.Banner,
			&startedAt, &completedAt, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan vanadis chunk: %w", err)
		}
		if startedAt.Valid {
			c.StartedAt = startedAt.Time
		}
		if completedAt.Valid {
			c.CompletedAt = completedAt.Time
		}
		c.TargetFiles, c.TargetSymbols, c.AcceptanceCriteria = buildplan.NonNilSlice(c.TargetFiles), buildplan.NonNilSlice(c.TargetSymbols), buildplan.NonNilSlice(c.AcceptanceCriteria)
		c.DependsOn = buildplan.NonNilSlice(c.DependsOn)
		c.Effort = model.CapChunkEffort(c.Effort)
		buildplan.ApplyRawChunkCIChecks(&c, rawCIChecks)
		applyChunkRolloutState(&c, rawRolloutState)
		chunks = append(chunks, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating vanadis chunks: %w", err)
	}
	return chunks, nil
}

func applyChunkRolloutState(c *model.VanadisChunk, raw []byte) {
	if len(raw) == 0 || string(raw) == jsonNull || string(raw) == "{}" {
		return
	}
	var rs pubsub.PRRolloutState
	if err := json.Unmarshal(raw, &rs); err == nil {
		c.RolloutState = &rs
	}
}

// GetBuild retrieves a VanadisBuild and its ordered VanadisChunks by buildID.
func (s *PostgresVanadisStore) GetBuild(ctx context.Context, buildID string) (*model.VanadisBuild, []model.VanadisChunk, error) {
	if s == nil || s.db == nil {
		return nil, nil, errors.New("database connection is nil")
	}
	buildID = strings.TrimSpace(buildID)
	if buildID == "" {
		return nil, nil, errors.New("build id cannot be empty")
	}
	const buildQuery = `SELECT ` + BuildColumns + ` FROM vanadis_builds WHERE id = $1;`
	b, err := ScanBuild(s.db.QueryRow(ctx, buildQuery, buildID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, model.ErrBuildNotFound
		}
		return nil, nil, fmt.Errorf("query build %s: %w", buildID, err)
	}
	const chunksQuery = `SELECT id, build_id, chunk_index, mode, repo, title, instructions, target_files, target_symbols, COALESCE(effort, 'medium'), acceptance_criteria, status, active_step, COALESCE(pr_number, 0), COALESCE(stall_nudges, 0), depends_on, ci_fail_count, ci_checks, rollout_state, banner, started_at, completed_at, created_at, updated_at FROM vanadis_chunks WHERE build_id = $1 ORDER BY chunk_index ASC;`
	rows, err := s.db.Query(ctx, chunksQuery, buildID)
	if err != nil {
		return nil, nil, fmt.Errorf("query chunks for build %s: %w", buildID, err)
	}
	defer rows.Close()
	chunks, err := ScanChunks(rows)
	if err != nil {
		return nil, nil, err
	}
	return &b, chunks, nil
}

// ListBuilds queries recent Vanadis builds with their ordered chunks, summarized as VanadisBuildEntry items.
func (s *PostgresVanadisStore) ListBuilds(ctx context.Context, limit int) ([]model.VanadisBuildEntry, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("database connection is nil")
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	const buildQuery = `SELECT ` + BuildColumns + ` FROM vanadis_builds ORDER BY created_at DESC, id DESC LIMIT $1;`
	rows, err := s.db.Query(ctx, buildQuery, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query vanadis builds: %w", err)
	}
	defer rows.Close()
	var builds []model.VanadisBuild
	var buildIDs []string
	for rows.Next() {
		b, scanBuildErr := ScanBuild(rows)
		if scanBuildErr != nil {
			return nil, fmt.Errorf("failed to scan vanadis build: %w", scanBuildErr)
		}
		builds = append(builds, b)
		buildIDs = append(buildIDs, b.ID)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating vanadis builds: %w", err)
	}
	if len(builds) == 0 {
		return []model.VanadisBuildEntry{}, nil
	}
	const chunksQuery = `SELECT id, build_id, chunk_index, mode, repo, title, instructions, target_files, target_symbols, COALESCE(effort, 'medium'), acceptance_criteria, status, active_step, COALESCE(pr_number, 0), COALESCE(stall_nudges, 0), depends_on, ci_fail_count, ci_checks, rollout_state, banner, started_at, completed_at, created_at, updated_at FROM vanadis_chunks WHERE build_id = ANY($1) ORDER BY build_id, chunk_index ASC;`
	cRows, err := s.db.Query(ctx, chunksQuery, buildIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to query vanadis chunks: %w", err)
	}
	defer cRows.Close()
	allChunks, err := ScanChunks(cRows)
	if err != nil {
		return nil, err
	}
	chunksByBuild := make(map[string][]model.VanadisChunk, len(builds))
	for _, c := range allChunks {
		chunksByBuild[c.BuildID] = append(chunksByBuild[c.BuildID], c)
	}
	entries := make([]model.VanadisBuildEntry, len(builds))
	for i, b := range builds {
		entries[i] = model.SummarizeBuildEntry(b, buildplan.NonNilSlice(chunksByBuild[b.ID]))
	}
	return entries, nil
}

// GetChunk retrieves a VanadisChunk and its parent VanadisBuild by chunkID.
func (s *PostgresVanadisStore) GetChunk(ctx context.Context, chunkID string) (*model.VanadisChunk, *model.VanadisBuild, error) {
	if s == nil || s.db == nil {
		return nil, nil, errors.New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return nil, nil, errors.New("chunk id cannot be empty")
	}
	const chunkQuery = `SELECT id, build_id, chunk_index, mode, repo, title, instructions, target_files, target_symbols, COALESCE(effort, 'medium'), acceptance_criteria, status, active_step, COALESCE(pr_number, 0), COALESCE(stall_nudges, 0), depends_on, ci_fail_count, ci_checks, rollout_state, banner, started_at, completed_at, created_at, updated_at FROM vanadis_chunks WHERE id = $1;`
	rows, err := s.db.Query(ctx, chunkQuery, chunkID)
	if err != nil {
		return nil, nil, fmt.Errorf("query chunk %s: %w", chunkID, err)
	}
	defer rows.Close()
	chunks, err := ScanChunks(rows)
	if err != nil {
		return nil, nil, err
	}
	if len(chunks) == 0 {
		return nil, nil, model.ErrChunkNotFound
	}
	c := chunks[0]
	const buildQuery = `SELECT ` + BuildColumns + ` FROM vanadis_builds WHERE id = $1;`
	b, err := ScanBuild(s.db.QueryRow(ctx, buildQuery, c.BuildID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, model.ErrBuildNotFound
		}
		return nil, nil, fmt.Errorf("query build %s for chunk %s: %w", c.BuildID, chunkID, err)
	}
	return &c, &b, nil
}

// PreRecordChunkPR records a PR number and sets status to pr_opened for an active chunk
// before waiting on the Restate build lock.
func (s *PostgresVanadisStore) PreRecordChunkPR(ctx context.Context, chunkID, repo string, prNumber int) error {
	if s == nil || s.db == nil {
		return errors.New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	repo = strings.TrimSpace(repo)
	if chunkID == "" || prNumber <= 0 {
		return nil
	}
	const updateQuery = `UPDATE vanadis_chunks AS c SET pr_number = $1, status = 'pr_opened', updated_at = CURRENT_TIMESTAMP FROM vanadis_builds AS b WHERE c.id = $2 AND b.id = c.build_id AND c.mode = 'pr' AND COALESCE(c.pr_number, 0) = 0 AND c.status IN ('running', 'coding') AND b.status IN ('running', 'failed') AND ($3 = '' OR c.repo = $3 OR c.repo LIKE '%/' || $3 OR $3 LIKE '%/' || c.repo);`
	if _, err := s.db.Exec(ctx, updateQuery, prNumber, chunkID, repo); err != nil {
		return fmt.Errorf("prerecord chunk pr %s (#%d): %w", chunkID, prNumber, err)
	}
	return nil
}

// UpdateChunkActiveStep persists the current active_step text for a chunk.
func (s *PostgresVanadisStore) UpdateChunkActiveStep(ctx context.Context, chunkID, activeStep string) error {
	if s == nil || s.db == nil {
		return errors.New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return errors.New("chunk id cannot be empty")
	}
	const q = `UPDATE vanadis_chunks SET active_step = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2;`
	tag, err := s.db.Exec(ctx, q, strings.TrimSpace(activeStep), chunkID)
	if err != nil {
		return fmt.Errorf("update chunk active step %s: %w", chunkID, err)
	}
	if tag.RowsAffected() == 0 {
		return model.ErrChunkNotFound
	}
	return nil
}
