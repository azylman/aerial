package store

// Status and action-completion persistence for vanadis-restate.
//
// execUpdateByID, UpdateBuildStatus,
// UpdateBuildStatusMessageID, ReserveChunkForLaunch, CompleteActionChunk and
// FailChunk plus actionCompletionAllowed and finishActionBuildIfAllCompleted
// moved here from the root package so they promote through the embedded
// *Store. SQL text, status transition rules and dispatch-ID semantics are
// byte-identical to the root copies they replace.
//
// Action dispatch identity delegates to the canonical internal/model helper.
// ActionCompletionAllowed and ActionFailureAllowed are the single
// authoritative copies consumed by the build package.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// Deployment lifecycle vocabulary needed only by the failure-identity
// helpers below; the remaining status vocabulary lives in build_create_get.go.
const (
	statusDeploying    = "deploying"
	statusDeployFailed = "deploy_failed"
)

func (s *Store) UpdateBuildStatus(ctx context.Context, buildID, status string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	cleanID, cleanStatus := strings.TrimSpace(buildID), strings.TrimSpace(status)
	if cleanID == "" || cleanStatus == "" {
		return oops.In(errDomain).New("build id and status cannot be empty")
	}
	cmdTag, err := s.db.Exec(ctx, `UPDATE vanadis_builds SET status = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2;`, cleanStatus, cleanID)
	switch {
	case err != nil:
		return oops.In(errDomain).Wrapf(err, "failed to update vanadis build status")
	case cmdTag.RowsAffected() == 0:
		return ErrBuildNotFound
	default:
		return nil
	}
}

// CompareAndSwapBuildStatusMessageID stores newID as the build's status message
// only while the stored ID still equals oldID (NULL counts as ""). It reports
// whether this caller won; a mismatch or unknown build is (false, nil), so
// concurrent widget syncs that each re-posted the card leave exactly one stored.
func (s *Store) CompareAndSwapBuildStatusMessageID(ctx context.Context, buildID, oldID, newID string) (bool, error) {
	if s == nil || s.db == nil {
		return false, oops.In(errDomain).New("database connection is nil")
	}
	cleanID, cleanNew := strings.TrimSpace(buildID), strings.TrimSpace(newID)
	if cleanID == "" || cleanNew == "" {
		return false, oops.In(errDomain).New("build id and new message_id cannot be empty")
	}
	tag, err := s.db.Exec(ctx, `UPDATE vanadis_builds SET status_message_id = $1, updated_at = CURRENT_TIMESTAMP WHERE id = $2 AND COALESCE(status_message_id, '') = $3;`, cleanNew, cleanID, strings.TrimSpace(oldID))
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "failed to compare-and-swap vanadis build status_message_id")
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) ReserveChunkForLaunch(ctx context.Context, chunkID string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return oops.In(errDomain).New("chunk id cannot be empty")
	}
	tag, err := s.db.Exec(ctx, `UPDATE vanadis_chunks SET status = CASE WHEN status IN ('pending', 'queued') THEN 'running' ELSE status END, started_at = CASE WHEN status IN ('pending', 'queued') THEN COALESCE(started_at, CURRENT_TIMESTAMP) ELSE started_at END, updated_at = CURRENT_TIMESTAMP WHERE id = $1;`, chunkID)
	if err != nil {
		return oops.In(errDomain).With("chunk_id", chunkID).Wrapf(err, "reserve chunk for launch %s", chunkID)
	}
	if tag.RowsAffected() == 0 {
		return ErrChunkNotFound
	}
	return nil
}

// CountGlobalActiveWorkers counts chunks actively consuming a worker turn
// across all running builds for agentName, excluding PRs already open or
// deploying on CI. COALESCE handles nullable pr_number on newly launched PR chunks.
func (s *Store) CountGlobalActiveWorkers(ctx context.Context, agentName string) (int, error) {
	if s == nil || s.db == nil {
		return 0, oops.In(errDomain).New("database connection is nil")
	}
	cleanAgent := NormalizeRunnerAgent(agentName)
	const q = `SELECT COUNT(*) FROM vanadis_chunks c JOIN vanadis_builds b ON b.id = c.build_id WHERE b.status = 'running' AND COALESCE(NULLIF(b.agent, ''), 'aerial') = COALESCE(NULLIF($1, ''), 'aerial') AND c.status IN ('running', 'coding') AND (c.mode = 'action' OR COALESCE(c.pr_number, 0) = 0);`
	var count int
	if err := s.db.QueryRow(ctx, q, cleanAgent).Scan(&count); err != nil {
		return 0, oops.In(errDomain).With("agent", cleanAgent).Wrapf(err, "failed to count global active workers")
	}
	return count, nil
}

// maxActionResumes caps the automatic resumes of an action chunk whose turns
// end without a complete_chunk verdict.
const maxActionResumes = 12

// MaxActionResumes exposes maxActionResumes to the lifecycle and prompt layers.
const MaxActionResumes = maxActionResumes

// ActionResumeDispatchID identifies automatic resume k of an action chunk's
// current generation.
func ActionResumeDispatchID(chunk model.VanadisChunk, k int) string {
	return model.ActionDispatchID(chunk) + "-resume-" + strconv.Itoa(k)
}

// ActionResumeIndex maps a current-generation action dispatch ID to its resume
// ordinal: 0 for the launch turn, k for resume 1..maxActionResumes. Any other
// ID, including other generations' IDs, reports false.
func ActionResumeIndex(chunk model.VanadisChunk, dispatchID string) (int, bool) {
	launch := model.ActionDispatchID(chunk)
	if dispatchID == launch {
		return 0, true
	}
	suffix, ok := strings.CutPrefix(dispatchID, launch+"-resume-")
	if !ok {
		return 0, false
	}
	k, err := strconv.Atoi(suffix)
	if err != nil || k < 1 || k > maxActionResumes || strconv.Itoa(k) != suffix {
		return 0, false
	}
	return k, true
}

func currentActionIdentity(chunk model.VanadisChunk, dispatchID string) bool {
	_, ok := ActionResumeIndex(chunk, dispatchID)
	return ok
}

// buildActive reports whether chunk verdicts still apply to a build. A failed
// build keeps accepting them: a failed chunk blocks only its dependents.
func buildActive(status string) bool {
	return status == statusRunning || status == statusFailed
}

// ActionCompletionAllowed reports whether an action chunk completion applies.
// A chunk with an attached repair PR qualifies once the repair deployed and
// moved it back to running.
func ActionCompletionAllowed(chunk model.VanadisChunk, buildStatus, dispatchID string) bool {
	identityMatches := currentActionIdentity(chunk, dispatchID) || (dispatchID == "" && chunk.StallNudges == 0)
	return chunk.Mode == chunkModeAction && chunk.Status == statusRunning && buildActive(buildStatus) && identityMatches
}

func (s *Store) CompleteActionChunk(ctx context.Context, chunkID, dispatchID string) (*VanadisAdvancementResult, error) {
	if s == nil || s.db == nil {
		return nil, oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return nil, oops.In(errDomain).New("chunk id cannot be empty")
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "begin complete action chunk tx")
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			log.Printf("[vanadis] complete action chunk tx rollback error: %v", rbErr)
		}
	}()

	var b model.VanadisBuild
	const selectBuildSQL = `SELECT id, thread_id, tier, COALESCE(NULLIF(title, ''), objective), objective, status, COALESCE(status_message_id, '') FROM vanadis_builds WHERE id = (SELECT build_id FROM vanadis_chunks WHERE id = $1) FOR UPDATE;`
	if err := tx.QueryRow(ctx, selectBuildSQL, chunkID).Scan(&b.ID, &b.ThreadID, &b.Tier, &b.Title, &b.Objective, &b.Status, &b.StatusMessageID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrChunkNotFound
		}
		return nil, oops.In(errDomain).Wrapf(err, "lock action build")
	}
	var cID, bID, cTitle, cStatus, cMode string
	var chunkIdx, prNumber, stallNudges int
	const selectChunkSQL = `SELECT id, build_id, chunk_index, mode, title, status, COALESCE(pr_number, 0), stall_nudges FROM vanadis_chunks WHERE id = $1 AND build_id = $2 FOR UPDATE;`
	if err := tx.QueryRow(ctx, selectChunkSQL, chunkID, b.ID).Scan(&cID, &bID, &chunkIdx, &cMode, &cTitle, &cStatus, &prNumber, &stallNudges); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrChunkNotFound
		}
		return nil, oops.In(errDomain).With("chunk_id", chunkID).Wrapf(err, "lock action chunk %s", chunkID)
	}

	res := &VanadisAdvancementResult{
		Matched:          true,
		Advanced:         false,
		BuildID:          bID,
		ThreadID:         b.ThreadID,
		Tier:             b.Tier,
		Title:            b.Title,
		Objective:        b.Objective,
		BuildStatus:      b.Status,
		StatusMessageID:  b.StatusMessageID,
		MergedChunkIndex: chunkIdx,
		MergedChunkTitle: cTitle,
		ChunkMode:        cMode,
		NextChunkIndex:   chunkIdx + 1,
		BuildCompleted:   false,
	}

	chunk := model.VanadisChunk{ID: cID, Mode: cMode, Status: cStatus, PRNumber: prNumber, StallNudges: stallNudges}

	res.CompletionAccepted = actionCompletionAccepted(chunk, b.Status, dispatchID)
	if !ActionCompletionAllowed(model.VanadisChunk{ID: cID, Mode: cMode, Status: cStatus, PRNumber: prNumber, StallNudges: stallNudges}, b.Status, dispatchID) {
		if err := tx.Commit(ctx); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "commit complete action chunk tx")
		}
		return res, nil
	}

	const completeChunkSQL = `UPDATE vanadis_chunks SET status = 'completed', completed_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE id = $1;`
	if _, err := tx.Exec(ctx, completeChunkSQL, chunkID); err != nil {
		return nil, oops.In(errDomain).With("chunk_id", chunkID).Wrapf(err, "complete action chunk %s", chunkID)
	}
	res.Advanced = true

	const countRemainingSQL = `SELECT COUNT(*) FROM vanadis_chunks WHERE build_id = $1 AND id != $2 AND status != 'completed';`
	var remainingCount int
	if err := tx.QueryRow(ctx, countRemainingSQL, bID, chunkID).Scan(&remainingCount); err != nil {
		return nil, oops.In(errDomain).With("build_id", bID).Wrapf(err, "count remaining chunks for build %s", bID)
	}

	if remainingCount == 0 {
		if err := finishActionBuildIfAllCompleted(ctx, tx, bID, res); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "commit complete action chunk tx")
	}
	return res, nil
}

func finishActionBuildIfAllCompleted(ctx context.Context, tx pgx.Tx, buildID string, res *VanadisAdvancementResult) error {
	const completeBuildSQL = `UPDATE vanadis_builds SET status = 'completed', updated_at = CURRENT_TIMESTAMP WHERE id = $1;`
	if _, err := tx.Exec(ctx, completeBuildSQL, buildID); err != nil {
		return oops.In(errDomain).With("build_id", buildID).Wrapf(err, "complete action build %s", buildID)
	}
	res.BuildCompleted = true
	res.BuildStatus = statusCompleted

	const selectAllChunksSQL = `SELECT id, chunk_index, mode, COALESCE(repo, ''), title, status, COALESCE(pr_number, 0), COALESCE(started_at, created_at), COALESCE(completed_at, updated_at), updated_at FROM vanadis_chunks WHERE build_id = $1 ORDER BY chunk_index ASC;`
	rows, err := tx.Query(ctx, selectAllChunksSQL, buildID)
	if err != nil {
		return oops.In(errDomain).With("build_id", buildID).Wrapf(err, "query chunks for completed action build %s", buildID)
	}
	defer rows.Close()

	for rows.Next() {
		var cs VanadisChunkSummary
		if err := rows.Scan(&cs.ID, &cs.ChunkIndex, &cs.Mode, &cs.Repo, &cs.Title, &cs.Status, &cs.PRNumber, &cs.StartedAt, &cs.CompletedAt, &cs.UpdatedAt); err != nil {
			return oops.In(errDomain).With("build_id", buildID).Wrapf(err, "scan chunk summary for build %s", buildID)
		}
		res.Chunks = append(res.Chunks, cs)
	}
	return rows.Err()
}

func (s *Store) FailChunk(ctx context.Context, chunkID, reason, dispatchID string) (*model.VanadisBuild, *model.VanadisChunk, bool, error) {
	if s == nil || s.db == nil {
		return nil, nil, false, oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return nil, nil, false, oops.In(errDomain).New("chunk id cannot be empty")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, nil, false, oops.In(errDomain).Wrapf(err, "begin fail chunk tx")
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			log.Printf("[vanadis] fail chunk tx rollback error: %v", rbErr)
		}
	}()

	parentID, lockErr := lockFailureParent(ctx, tx, chunkID)
	if lockErr != nil {
		return nil, nil, false, lockErr
	}

	const selectChunkQuery = `SELECT c.id, c.build_id, c.chunk_index, c.mode, c.repo, c.title, c.instructions, c.target_files, c.target_symbols, COALESCE(c.effort, 'medium'), c.acceptance_criteria, c.status, COALESCE(c.pr_number, 0), c.started_at, c.completed_at, c.created_at, c.updated_at, c.stall_nudges, b.id, b.thread_id, b.tier, COALESCE(NULLIF(b.title, ''), b.objective), b.objective, COALESCE(b.shared_context, ''), b.status, COALESCE(b.status_message_id, ''), b.created_at, b.updated_at FROM vanadis_chunks c JOIN vanadis_builds b ON c.build_id = b.id WHERE c.id = $1 AND c.build_id = $2 FOR UPDATE OF c;`

	var c model.VanadisChunk
	var b model.VanadisBuild
	var startedAt, completedAt sql.NullTime
	err = tx.QueryRow(ctx, selectChunkQuery, chunkID, parentID).Scan(
		&c.ID, &c.BuildID, &c.ChunkIndex, &c.Mode, &c.Repo, &c.Title, &c.Instructions, &c.TargetFiles, &c.TargetSymbols, &c.Effort, &c.AcceptanceCriteria, &c.Status, &c.PRNumber, &startedAt, &completedAt, &c.CreatedAt, &c.UpdatedAt, &c.StallNudges,
		&b.ID, &b.ThreadID, &b.Tier, &b.Title, &b.Objective, &b.SharedContext, &b.Status, &b.StatusMessageID, &b.CreatedAt, &b.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, ErrChunkNotFound
	}
	if err != nil {
		return nil, nil, false, oops.In(errDomain).With("chunk_id", chunkID).Wrapf(err, "select chunk %s for fail", chunkID)
	}
	if startedAt.Valid {
		c.StartedAt = startedAt.Time
	}
	if completedAt.Valid {
		c.CompletedAt = completedAt.Time
	}

	if failureSkipped(c, b.Status, dispatchID) {
		if err := tx.Commit(ctx); err != nil {
			return nil, nil, false, oops.In(errDomain).Wrapf(err, "commit fail chunk tx")
		}
		return &b, &c, false, nil
	}

	c.Status = statusFailed
	banner := fmt.Sprintf("Chunk %d failed: %s", c.ChunkIndex+1, reason)
	c.Banner = banner

	const failChunkSQL = `UPDATE vanadis_chunks SET status = 'failed', banner = $2, completed_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP WHERE id = $1 RETURNING completed_at, updated_at;`
	if err := tx.QueryRow(ctx, failChunkSQL, chunkID, banner).Scan(&c.CompletedAt, &c.UpdatedAt); err != nil {
		return nil, nil, false, oops.In(errDomain).With("chunk_id", chunkID).Wrapf(err, "fail chunk %s", chunkID)
	}

	// Build status is decided only by reconcile: a failed chunk blocks its
	// dependents while independent chunks keep running.

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, false, oops.In(errDomain).Wrapf(err, "commit fail chunk tx")
	}
	return &b, &c, true, nil
}

func actionCompletionAccepted(chunk model.VanadisChunk, buildStatus, dispatchID string) bool {
	if chunk.Status == statusCompleted && (buildActive(buildStatus) || buildStatus == statusCompleted) {
		chunk.Status = statusRunning
		buildStatus = statusRunning
	}
	return ActionCompletionAllowed(chunk, buildStatus, dispatchID)
}

// ActionFailureAllowed reports whether an action chunk failure applies.
func ActionFailureAllowed(c model.VanadisChunk, buildStatus, dispatchID string) bool {
	if c.PRNumber == 0 {
		return ActionCompletionAllowed(c, buildStatus, dispatchID)
	}
	// PR attachment retains action mode. PR closure and remediation retain their
	// identities, while old action-turn identities must still match the generation.
	// deploy_failed fences delayed action failures, except exhaustion of the final
	// automatic resume so a deferred action chunk never strands in deploy_failed.
	prIdentity := dispatchID == "" || strings.HasPrefix(dispatchID, "vanadis-"+c.ID+"-cifail-") ||
		dispatchID == "vanadis-conflict-"+c.ID || strings.HasPrefix(dispatchID, "vanadis-conflict-"+c.ID+"-")
	k, actionMatch := ActionResumeIndex(c, dispatchID)
	finalResume := actionMatch && k == maxActionResumes
	statusAllowed := c.Status != statusMerged && c.Status != statusDeploying && (c.Status != statusDeployFailed || finalResume)
	return buildActive(buildStatus) && statusAllowed && (prIdentity || actionMatch)
}

func failureSkipped(c model.VanadisChunk, buildStatus, dispatchID string) bool {
	return (c.Mode == chunkModeAction && !ActionFailureAllowed(c, buildStatus, dispatchID)) || c.Status == statusFailed || c.Status == statusCompleted || c.Status == statusCancelled
}

func lockFailureParent(ctx context.Context, tx pgx.Tx, chunkID string) (string, error) {
	var parentID string
	err := tx.QueryRow(ctx, `SELECT id FROM vanadis_builds WHERE id = (SELECT build_id FROM vanadis_chunks WHERE id = $1) FOR UPDATE;`, chunkID).Scan(&parentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrChunkNotFound
	}
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "lock failure build")
	}
	return parentID, nil
}
