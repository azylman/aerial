package store

// PR lookup persistence for vanadis-restate.
//
// GetChunkByPR, LookupPRChunk, LookupChunkBuildID,
// findChunkPRMatch, RecordPRRolloutState
// and UpdateChunkBannerAndStatus plus the chunkPRMatch helper moved here from
// the root package so they promote through the embedded *Store. SQL text,
// repo normalization, rollout JSON encoding and error behavior are
// byte-identical to the root copies they replace.
//
// Thread normalization delegates to the canonical internal/model helper.
// ErrPRTransitionSkipped is defined here as the single sentinel for skipped
// lifecycle transitions; the root package aliases it so errors.Is identity
// holds wherever the lookup executes.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/prwire"
)

// ErrPRTransitionSkipped means the persisted row rejected a stale lifecycle transition.
var ErrPRTransitionSkipped = errors.New("pr lifecycle transition not applied")

type chunkPRMatch struct {
	chunkID      string
	buildID      string
	chunkIdx     int
	effort       string
	hasRemaining bool
}

func (s *Store) GetChunkByPR(ctx context.Context, repo string, prNumber int) (*VanadisChunkPRLookup, error) {
	if s == nil || s.db == nil {
		return nil, oops.In(errDomain).New("database connection is nil")
	}
	candidates := RepoMatchCandidates(s.gitHubOwner, repo)
	if len(candidates) == 0 || prNumber <= 0 {
		return &VanadisChunkPRLookup{Matched: false}, nil
	}
	match, found, err := s.findChunkPRMatch(ctx, candidates, prNumber)
	if err != nil || !found {
		return &VanadisChunkPRLookup{Matched: false}, err
	}
	effort, err := buildplan.NormalizeChunkEffort(match.effort)
	if err != nil {
		effort = effortMedium
	}
	return &VanadisChunkPRLookup{
		Matched: true,
		ChunkID: match.chunkID,
		BuildID: match.buildID,
		Effort:  effort,
	}, nil
}

// LookupPRChunk resolves the build route and chunk that own a repo PR.
func (s *Store) LookupPRChunk(ctx context.Context, repo string, prNumber int) (BuildRoute, string, error) {
	if s == nil || s.db == nil {
		return BuildRoute{}, "", oops.In(errDomain).New("database connection is nil")
	}
	candidates := RepoMatchCandidates(s.gitHubOwner, repo)
	if len(candidates) == 0 || prNumber <= 0 {
		return BuildRoute{}, "", ErrChunkNotFound
	}
	match, found, err := s.findChunkPRMatch(ctx, candidates, prNumber)
	if err != nil {
		return BuildRoute{}, "", err
	}
	if !found {
		return BuildRoute{}, "", ErrChunkNotFound
	}
	return BuildRoute{BuildID: match.buildID}, match.chunkID, nil
}

// LookupPRBuildRoutes returns all distinct active build routes owning a PR,
// or falls back to the most recent non-cancelled build route.
func (s *Store) LookupPRBuildRoutes(ctx context.Context, repo string, prNumber int) ([]BuildRoute, error) {
	if s == nil || s.db == nil {
		return nil, oops.In(errDomain).New("database connection is nil")
	}
	candidates := RepoMatchCandidates(s.gitHubOwner, repo)
	if len(candidates) == 0 || prNumber <= 0 {
		return nil, ErrChunkNotFound
	}
	const activeQ = `SELECT DISTINCT c.build_id
		FROM vanadis_chunks c
		JOIN vanadis_builds b ON c.build_id = b.id
		WHERE c.repo = ANY($1) AND c.pr_number = $2
		  AND b.status NOT IN ('cancelled', 'completed')
		  AND c.status NOT IN ('cancelled', 'completed')
		ORDER BY c.build_id ASC;`
	rows, err := s.db.Query(ctx, activeQ, candidates, prNumber)
	if err != nil {
		return nil, oops.In(errDomain).With("pr_number", prNumber).Wrapf(err, "lookup active pr build routes for candidates %v #%d", candidates, prNumber)
	}
	defer rows.Close()

	var routes []BuildRoute
	for rows.Next() {
		var r BuildRoute
		if scanErr := rows.Scan(&r.BuildID); scanErr != nil {
			return nil, oops.In(errDomain).Wrapf(scanErr, "scan active pr build route")
		}
		routes = append(routes, r)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, oops.In(errDomain).Wrapf(rowsErr, "iterate active pr build routes")
	}
	if len(routes) > 0 {
		return routes, nil
	}

	const fallbackQ = `SELECT c.build_id
		FROM vanadis_chunks c
		JOIN vanadis_builds b ON c.build_id = b.id
		WHERE c.repo = ANY($1) AND c.pr_number = $2
		  AND b.status != 'cancelled' AND c.status != 'cancelled'
		ORDER BY c.updated_at DESC, c.id ASC
		LIMIT 1;`
	var fallback BuildRoute
	err = s.db.QueryRow(ctx, fallbackQ, candidates, prNumber).Scan(&fallback.BuildID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrChunkNotFound
	}
	if err != nil {
		return nil, oops.In(errDomain).With("pr_number", prNumber).Wrapf(err, "lookup fallback pr build route for candidates %v #%d", candidates, prNumber)
	}
	return []BuildRoute{fallback}, nil
}

// LookupChunkBuildID resolves the build route that owns a chunk.
func (s *Store) LookupChunkBuildID(ctx context.Context, chunkID string) (BuildRoute, error) {
	if s == nil || s.db == nil {
		return BuildRoute{}, oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return BuildRoute{}, oops.In(errDomain).New("chunk id cannot be empty")
	}
	var route BuildRoute
	err := s.db.QueryRow(ctx, `SELECT c.build_id FROM vanadis_chunks c WHERE c.id = $1;`, chunkID).Scan(&route.BuildID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return BuildRoute{}, ErrChunkNotFound
		}
		return BuildRoute{}, oops.In(errDomain).Wrapf(err, "lookup chunk build id")
	}
	return route, nil
}

func (s *Store) findChunkPRMatch(ctx context.Context, candidates []string, prNumber int) (chunkPRMatch, bool, error) {
	const query = `SELECT c.id, c.build_id, c.chunk_index, COALESCE(NULLIF(c.effort, ''), 'medium'), EXISTS (SELECT 1 FROM vanadis_chunks c2 WHERE c2.build_id = c.build_id AND c2.chunk_index > c.chunk_index) FROM vanadis_chunks c JOIN vanadis_builds b ON c.build_id = b.id WHERE c.repo = ANY($1) AND c.pr_number = $2 AND b.status != 'cancelled' ORDER BY (c.status NOT IN ('completed', 'cancelled') AND b.status NOT IN ('completed', 'cancelled')) DESC, c.updated_at DESC, c.id ASC LIMIT 1;`
	var m chunkPRMatch
	err := s.db.QueryRow(ctx, query, candidates, prNumber).Scan(&m.chunkID, &m.buildID, &m.chunkIdx, &m.effort, &m.hasRemaining)
	if errors.Is(err, pgx.ErrNoRows) {
		return chunkPRMatch{}, false, nil
	}
	if err != nil {
		return chunkPRMatch{}, false, oops.In(errDomain).With("pr_number", prNumber).Wrapf(err, "query chunk by pr candidates %v #%d", candidates, prNumber)
	}
	return m, true, nil
}

const recordPRRolloutStateQ = `WITH reopened_build AS (
    UPDATE vanadis_builds AS rb
    SET status = 'running', updated_at = CURRENT_TIMESTAMP
    FROM vanadis_chunks AS target
    WHERE target.id = $3
      AND rb.id = target.build_id
      AND rb.status = 'failed'
      AND target.mode = 'pr'
      AND COALESCE(target.pr_number, 0) > 0
      AND target.status = 'failed'
      AND $2 != ''
      AND NOT EXISTS (
          SELECT 1 FROM vanadis_chunks AS s
          WHERE s.build_id = target.build_id
            AND s.id != target.id
            AND s.status IN ('failed', 'cancelled')
      )
)
UPDATE vanadis_chunks
SET rollout_state = CASE
        WHEN status IN ('completed', 'cancelled') OR (status = 'failed' AND (mode != 'pr' OR COALESCE(pr_number, 0) <= 0))
            THEN rollout_state
        ELSE $1::jsonb
    END,
    status = CASE
        WHEN status IN ('completed', 'cancelled') OR (status = 'failed' AND (mode != 'pr' OR COALESCE(pr_number, 0) <= 0))
            THEN status
        WHEN $2 != ''
            THEN $2
        ELSE status
    END,
    banner = CASE
        WHEN status = 'failed' AND mode = 'pr' AND COALESCE(pr_number, 0) > 0 AND $2 != ''
            THEN ''
        ELSE banner
    END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $3;`

func (s *Store) RecordPRRolloutState(ctx context.Context, chunkID, status string, rolloutState *prwire.PRRolloutState) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	var rolloutBytes []byte
	var err error
	if rolloutState != nil {
		rolloutBytes, err = json.Marshal(rolloutState)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "marshal rollout state")
		}
	} else {
		rolloutBytes = []byte("{}")
	}

	tag, err := s.db.Exec(ctx, recordPRRolloutStateQ, rolloutBytes, strings.TrimSpace(status), chunkID)
	switch {
	case err != nil:
		return oops.In(errDomain).Wrapf(err, "record pr rollout state")
	case tag.RowsAffected() == 0:
		return ErrChunkNotFound
	default:
		return nil
	}
}

const updateChunkBannerAndStatusQ = `WITH reopened_build AS (
    UPDATE vanadis_builds AS rb
    SET status = 'running', updated_at = CURRENT_TIMESTAMP
    FROM vanadis_chunks AS target
    WHERE target.id = $3
      AND rb.id = target.build_id
      AND rb.status = 'failed'
      AND target.mode = 'pr'
      AND COALESCE(target.pr_number, 0) > 0
      AND target.status = 'failed'
      AND $1 IN ('conflict', 'deploy_failed')
      AND NOT EXISTS (
          SELECT 1 FROM vanadis_chunks AS s
          WHERE s.build_id = target.build_id
            AND s.id != target.id
            AND s.status IN ('failed', 'cancelled')
      )
)
UPDATE vanadis_chunks AS c
SET status = CASE WHEN $1 != '' THEN $1 ELSE c.status END,
    banner = $2,
    completed_at = CASE WHEN c.status = 'failed' THEN NULL ELSE c.completed_at END,
    updated_at = CURRENT_TIMESTAMP
FROM vanadis_builds AS b
WHERE c.id = $3
  AND b.id = c.build_id
  AND c.status NOT IN ('completed', 'cancelled')
  AND (c.status != 'failed' OR (c.mode = 'pr' AND COALESCE(c.pr_number, 0) > 0 AND $1 IN ('conflict', 'deploy_failed')))
  AND b.status != 'cancelled'
  AND ($1 NOT IN ('conflict', 'ci_failed') OR c.status NOT IN ('merged', 'synced', 'deploying', 'deployed', 'deploy_failed'));`

func (s *Store) UpdateChunkBannerAndStatus(ctx context.Context, chunkID, status, banner string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	id := strings.TrimSpace(chunkID)
	if id == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	tag, err := s.db.Exec(ctx, updateChunkBannerAndStatusQ, strings.TrimSpace(status), strings.TrimSpace(banner), id)
	switch {
	case err != nil:
		return oops.In(errDomain).Wrapf(err, "update chunk banner and status")
	case tag.RowsAffected() == 0:
		return ErrPRTransitionSkipped
	default:
		return nil
	}
}
