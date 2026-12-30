package store

// PR lifecycle persistence for vanadis-restate.
//
// CompletePRDeployment, UpdatePRLifecycleStatus, RecordPRCheckStatus,
// ResetPRCheckState and IncrementChunkCIFailCount moved here from the root
// package so they promote through the embedded *Store. SQL text, check-state
// JSON, status transition rules and error behavior are byte-identical to the
// root copies they replace.
//
// Recovery helpers (recoverFailedPR, failedPRHeadAccepted) now live in
// store_pr_recovery.go; the shared lock helper below stays here alongside
// its retry-module consumer. ResetPRCheckState depends on the recovery
// fallback, which is its only caller, and the lock helper it needs.

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// PR lifecycle status vocabulary mirrored from the root package.
// String-compared only, so these local copies preserve behavior exactly;
// the facade-removal chunk unifies them.
const (
	statusPROpened = "pr_opened"
	statusCIFailed = "ci_failed"
	statusConflict = "conflict"
	// conflictNoOutcomeBannerSuffix matches the banner suffix FailChunk writes
	// when pausing a chunk via prflow.ConflictRemediationNoOutcomeReason
	// ("Chunk <N> failed: <reason>").
	conflictNoOutcomeBannerSuffix = ": conflict_remediation_no_outcome"
)

// CompletePRDeployment completes a PR chunk on deploy_success. Action chunks
// never complete here: a repair PR's deploy goes through
// MarkActionRepairDeployed and the chunk completes only on its verdict.
func (s *Store) CompletePRDeployment(ctx context.Context, chunkID string, rolloutState *prwire.PRRolloutState) error {
	return s.execDeployTransition(ctx, chunkID, rolloutState, "complete pr deployment", `WITH reopened_build AS (UPDATE vanadis_builds AS rb SET status = 'running', updated_at = CURRENT_TIMESTAMP FROM vanadis_chunks AS target WHERE target.id = $2 AND rb.id = target.build_id AND rb.status = 'failed' AND target.mode = 'pr' AND COALESCE(target.pr_number, 0) > 0 AND target.status = 'failed' AND NOT EXISTS (SELECT 1 FROM vanadis_chunks AS s WHERE s.build_id = target.build_id AND s.id != target.id AND s.status IN ('failed', 'cancelled'))) UPDATE vanadis_chunks AS c SET status = 'completed', banner = '', rollout_state = COALESCE($1::jsonb, c.rollout_state), completed_at = COALESCE(c.completed_at, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP FROM vanadis_builds AS b WHERE c.id = $2 AND b.id = c.build_id AND c.mode = 'pr' AND c.status != 'cancelled' AND (c.status != 'failed' OR COALESCE(c.pr_number, 0) > 0) AND b.status != 'cancelled';`)
}

// execDeployTransition runs one deploy_success chunk write. The query takes
// the rollout evidence as $1, then args, then the chunk ID last; a write that
// matches no row reports ErrPRTransitionSkipped.
func (s *Store) execDeployTransition(ctx context.Context, chunkID string, rolloutState *prwire.PRRolloutState, opLabel, query string, args ...any) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	chunkID = strings.TrimSpace(chunkID)
	if chunkID == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	var evidence any
	if rolloutState != nil {
		data, err := json.Marshal(rolloutState)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "marshal rollout state")
		}
		evidence = data
	}
	params := append(append([]any{evidence}, args...), chunkID)
	tag, err := s.db.Exec(ctx, query, params...)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "%s", opLabel)
	}
	if tag.RowsAffected() == 0 {
		return ErrPRTransitionSkipped
	}
	return nil
}

// actionRepairStageStatuses are the PR stages an action chunk passes through
// while a repair PR it submitted moves toward deployment.
var actionRepairStageStatuses = []string{statusPROpened, statusCIFailed, statusConflict, statusMerged, statusSynced, statusDeploying, statusDeployed, statusDeployFailed}

// ActionRepairInFlight reports whether an action chunk has an attached repair
// PR that has not deployed yet.
func ActionRepairInFlight(c model.VanadisChunk) bool {
	return c.Mode == chunkModeAction && c.PRNumber > 0 && slices.Contains(actionRepairStageStatuses, strings.ToLower(strings.TrimSpace(c.Status)))
}

// MarkActionRepairDeployed moves an action chunk whose repair PR deployed
// back to running. When bumpGeneration is true (no active action turn is in
// flight on eri), it also increments stall_nudges so the next turn launches
// with a fresh generation dispatch ID. When bumpGeneration is false, it keeps
// stall_nudges unchanged so a still-running repair turn can deliver its
// verdict without a duplicate relaunch. The repair is a step inside the chunk,
// so the chunk keeps its repo and pr_number, stores the rollout evidence,
// clears its banner and waits for its complete_chunk verdict. Chunks outside a
// repair stage (or at the int32 generation limit when bumping) report
// ErrPRTransitionSkipped, so replayed deploy_success events bump stall_nudges
// at most once.
func (s *Store) MarkActionRepairDeployed(ctx context.Context, chunkID string, rolloutState *prwire.PRRolloutState, bumpGeneration bool) error {
	return s.execDeployTransition(ctx, chunkID, rolloutState, "mark action repair deployed", `UPDATE vanadis_chunks AS c SET status = 'running', stall_nudges = CASE WHEN $3::boolean THEN COALESCE(c.stall_nudges, 0) + 1 ELSE COALESCE(c.stall_nudges, 0) END, banner = '', rollout_state = COALESCE($1::jsonb, c.rollout_state), completed_at = NULL, updated_at = CURRENT_TIMESTAMP FROM vanadis_builds AS b WHERE c.id = $4 AND b.id = c.build_id AND c.mode = 'action' AND COALESCE(c.pr_number, 0) > 0 AND c.status = ANY($2) AND (NOT $3::boolean OR COALESCE(c.stall_nudges, 0) < 2147483647) AND b.status NOT IN ('cancelled', 'completed');`, actionRepairStageStatuses, bumpGeneration)
}

// MarkActionDeployFailed moves a PR-attached action chunk to deploy_failed and
// updates its banner. When bumpGeneration is true and the chunk was not
// already in deploy_failed, it atomically increments stall_nudges (guarded
// against int32 overflow) so the deploy-failure wake runs under a fresh,
// counted action generation rather than an unrecognized silent-wake ID.
// Terminal and failed chunks are left unchanged and report ErrPRTransitionSkipped.
func (s *Store) MarkActionDeployFailed(ctx context.Context, chunkID, banner string, bumpGeneration bool) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	id := strings.TrimSpace(chunkID)
	if id == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	tag, err := s.db.Exec(ctx, `UPDATE vanadis_chunks AS c SET status = 'deploy_failed', banner = $1, stall_nudges = CASE WHEN $2::boolean AND c.status != 'deploy_failed' AND COALESCE(c.stall_nudges, 0) < 2147483647 THEN COALESCE(c.stall_nudges, 0) + 1 ELSE COALESCE(c.stall_nudges, 0) END, updated_at = CURRENT_TIMESTAMP FROM vanadis_builds AS b WHERE c.id = $3 AND b.id = c.build_id AND c.mode = 'action' AND COALESCE(c.pr_number, 0) > 0 AND c.status NOT IN ('completed', 'failed', 'cancelled') AND b.status NOT IN ('cancelled', 'completed');`, strings.TrimSpace(banner), bumpGeneration, id)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "mark action deploy failed")
	}
	if tag.RowsAffected() == 0 {
		return ErrPRTransitionSkipped
	}
	return nil
}

// SweptChunk identifies one cross-build swept chunk and the foreign build
// that owns it.
type SweptChunk struct {
	ChunkID string `json:"chunk_id"`
	BuildID string `json:"build_id"`
}

// buildPushJobRegex mirrors the widget Build-and-Push check-name parser so
// the store can derive a deploy job from CI checks without importing the
// widget package (which imports the store).
var buildPushJobRegex = regexp.MustCompile(`(?i)Build\s*(?:&|and)\s*(?:Push|Publish)(?:\s+(?:Sidecar\s+)?(?:Container\s+)?Images?(?:\s+to\s+GHCR)?)?\s*\(([^)]+)\)`)

// parseBuildPushServices extracts Build-and-Push job services from CI check
// names, lowercased for case-insensitive intersection.
func parseBuildPushServices(checks map[string]string) map[string]struct{} {
	services := make(map[string]struct{})
	for name := range checks {
		m := buildPushJobRegex.FindStringSubmatch(name)
		if len(m) < 2 {
			continue
		}
		for part := range strings.SplitSeq(m[1], ",") {
			if svc := strings.ToLower(strings.TrimSpace(part)); svc != "" && !strings.Contains(svc, "${{") {
				services[svc] = struct{}{}
			}
		}
	}
	return services
}

// isRepoKustomizationGateJob reports whether job is a Flux Kustomization or
// GitOps repo-wide sync gate name.
func isRepoKustomizationGateJob(job string) bool {
	switch strings.ToLower(strings.TrimSpace(job)) {
	case "aerial-core", "aerial-apps", "core", "apps", "git-sync", "git-merge":
		return true
	default:
		return false
	}
}

// deployJobSet returns the provable deploy jobs for a chunk as the lowercase trimmed
// union of rollout ExpectedJobs, StartedJobs, DeployedJobs, and CI Build-and-Push services.
// An empty set means no shared job can be proven.
func deployJobSet(c model.VanadisChunk) map[string]struct{} {
	jobs := make(map[string]struct{})
	for svc := range parseBuildPushServices(c.CIChecks) {
		if clean := strings.ToLower(strings.TrimSpace(svc)); clean != "" {
			jobs[clean] = struct{}{}
		}
	}
	if c.RolloutState != nil {
		for _, job := range c.RolloutState.ExpectedJobs {
			if clean := strings.ToLower(strings.TrimSpace(job)); clean != "" {
				jobs[clean] = struct{}{}
			}
		}
		for _, job := range c.RolloutState.StartedJobs {
			if clean := strings.ToLower(strings.TrimSpace(job)); clean != "" {
				jobs[clean] = struct{}{}
			}
		}
		for _, job := range c.RolloutState.DeployedJobs {
			if clean := strings.ToLower(strings.TrimSpace(job)); clean != "" {
				jobs[clean] = struct{}{}
			}
		}
	}
	return jobs
}

// sharedDeployJob reports whether both chunks deploy at least one common job,
// or if at least one chunk is a repo-wide Kustomization gate rollout.
func sharedDeployJob(a, b model.VanadisChunk) bool {
	aJobs, bJobs := deployJobSet(a), deployJobSet(b)
	if len(aJobs) == 0 || len(bJobs) == 0 {
		return false
	}
	var aServices, bServices []string
	for job := range aJobs {
		if !isRepoKustomizationGateJob(job) {
			aServices = append(aServices, job)
		}
	}
	for job := range bJobs {
		if !isRepoKustomizationGateJob(job) {
			bServices = append(bServices, job)
		}
	}
	if len(aServices) > 0 && len(bServices) > 0 {
		for _, svc := range aServices {
			if _, ok := bJobs[svc]; ok {
				return true
			}
		}
		return false
	}
	return true
}

// sweepPreDeployStatus reports whether a chunk is still pre-deploy (merged,
// synced, deploying, or deploy_failed). Terminal and never-merged chunks are
// never swept.
func sweepPreDeployStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case statusMerged, "synced", "deploying", statusDeployFailed:
		return true
	default:
		return false
	}
}

// sweepStampProvesInclusion reports whether the candidate's merge stamp
// proves it landed no later than the deploying chunk's landed commit, with
// stamp ties broken by lower chunk_index. Either stamp unknown means
// inclusion is unprovable.
func sweepStampProvesInclusion(candidate, deploying model.VanadisChunk) bool {
	if candidate.CompletedAt.IsZero() || deploying.CompletedAt.IsZero() {
		return false
	}
	if candidate.CompletedAt.After(deploying.CompletedAt) {
		return false
	}
	if candidate.CompletedAt.Equal(deploying.CompletedAt) && candidate.ChunkIndex >= deploying.ChunkIndex {
		return false
	}
	return true
}

// sweepStampStrictlyBefore reports whether the candidate's merge stamp
// proves it landed strictly before the deploying chunk's landed commit.
// ChunkIndex is scoped within its own build and cannot order merges across
// independent builds, so cross-build inclusion never uses the same-build
// stamp tie-break: a same-tick foreign merge may have landed after the
// deploying commit and must not complete.
func sweepStampStrictlyBefore(candidate, deploying model.VanadisChunk) bool {
	if candidate.CompletedAt.IsZero() || deploying.CompletedAt.IsZero() {
		return false
	}
	return candidate.CompletedAt.Before(deploying.CompletedAt)
}

// crossBuildSweepEligible checks the gates shared by sweep and recovery:
// another build, PR mode with a number, same repo, proven merge inclusion,
// and a shared deploy job. Status gating stays with the callers.
func crossBuildSweepEligible(owner string, candidate, deploying model.VanadisChunk) bool {
	if candidate.BuildID == "" || candidate.BuildID == deploying.BuildID {
		return false
	}
	if candidate.Mode != "pr" || candidate.PRNumber <= 0 {
		return false
	}
	return sameDeployRepo(owner, candidate.Repo, deploying.Repo) && sweepStampStrictlyBefore(candidate, deploying) && sharedDeployJob(candidate, deploying)
}

// supersededAcrossBuilds reports whether candidate in another build merged
// early enough and on a shared job to be contained in the deploying chunk's
// landed commit.
func supersededAcrossBuilds(owner string, candidate, deploying model.VanadisChunk) bool {
	return crossBuildSweepEligible(owner, candidate, deploying) && sweepPreDeployStatus(candidate.Status)
}

// CrossBuildDeploymentSweepIDs returns the earlier chunks in OTHER builds a
// deploy_success also completes: same-repo PR chunks still pre-deploy whose
// merge stamp is at or before the deploying chunk's merge stamp and that
// share at least one deploy job with the deploying chunk. Terminal and
// never-merged chunks, same-build chunks, and job-disjoint chunks are never
// swept.
func CrossBuildDeploymentSweepIDs(owner string, deploying model.VanadisChunk, candidates []model.VanadisChunk) []SweptChunk {
	if strings.TrimSpace(deploying.BuildID) == "" {
		return nil
	}
	var swept []SweptChunk
	for _, candidate := range candidates {
		if supersededAcrossBuilds(owner, candidate, deploying) {
			swept = append(swept, SweptChunk{ChunkID: candidate.ID, BuildID: candidate.BuildID})
		}
	}
	return swept
}

// SweepEarlierDeploymentsAcrossBuilds returns eligible earlier chunks in
// other builds superseded by the deploying chunk's landed commit.
func (s *Store) SweepEarlierDeploymentsAcrossBuilds(ctx context.Context, deploying model.VanadisChunk) ([]SweptChunk, error) {
	if s == nil || s.db == nil {
		return nil, oops.In(errDomain).New("database connection is nil")
	}
	if strings.TrimSpace(deploying.BuildID) == "" || strings.TrimSpace(deploying.ID) == "" {
		return nil, nil
	}
	repos := RepoMatchCandidates(s.gitHubOwner, deploying.Repo)
	if len(repos) == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `SELECT c.id, c.build_id, c.chunk_index, c.mode, c.repo, c.title, c.instructions, c.target_files, c.target_symbols, COALESCE(c.effort, 'medium'), c.acceptance_criteria, c.status, COALESCE(c.pr_number, 0), COALESCE(c.stall_nudges, 0), c.depends_on, c.ci_fail_count, c.ci_checks, c.rollout_state, c.banner, c.started_at, c.completed_at, c.created_at, c.updated_at FROM vanadis_chunks AS c JOIN vanadis_builds AS b ON b.id = c.build_id WHERE c.build_id != $1 AND c.mode = 'pr' AND COALESCE(c.pr_number, 0) > 0 AND c.status IN ('merged', 'synced', 'deploying', 'deploy_failed') AND c.repo = ANY($2) AND b.status NOT IN ('cancelled', 'completed') ORDER BY c.build_id ASC, c.chunk_index ASC;`, deploying.BuildID, repos)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "query cross-build sweep candidates")
	}
	defer rows.Close()
	var candidates []model.VanadisChunk
	for rows.Next() {
		c, err := scanChunkRow(rows)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "scan cross-build sweep candidates")
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "iterate cross-build sweep candidates")
	}
	return CrossBuildDeploymentSweepIDs(s.gitHubOwner, deploying, candidates), nil
}

// EarlierDeploymentSweepIDs returns the IDs of chunks a deploy_success also
// completes: every earlier chunk in the same build and repo that is still
// pre-deploy (merged, synced, or deploying) and whose merge stamp is at or
// before the deploying chunk's merge stamp, breaking stamp ties by lower
// chunk_index. Either stamp unknown means inclusion is unprovable, so the
// candidate is skipped. Terminal (failed, cancelled, completed) and
// never-merged chunks are never swept, so in-flight builds keep working and
// completed work is unaffected.
func EarlierDeploymentSweepIDs(owner string, chunks []model.VanadisChunk, chunkID string) []string {
	var deploying *model.VanadisChunk
	for i := range chunks {
		if chunks[i].ID == chunkID {
			deploying = &chunks[i]
			break
		}
	}
	if deploying == nil {
		return nil
	}
	var swept []string
	for i := range chunks {
		if supersededByDeployment(owner, chunks[i], *deploying) {
			swept = append(swept, chunks[i].ID)
		}
	}
	return swept
}

// supersededByDeployment reports whether candidate merged early enough to be
// contained in the deploying chunk's landed commit.
func supersededByDeployment(owner string, candidate, deploying model.VanadisChunk) bool {
	if candidate.ID == deploying.ID || candidate.BuildID != deploying.BuildID {
		return false
	}
	return sameDeployRepo(owner, candidate.Repo, deploying.Repo) && deployCompletableMode(candidate) && sweepPreDeployStatus(candidate.Status) && sweepStampProvesInclusion(candidate, deploying)
}

// deployCompletableMode reports which chunks a deploy sweep touches: plain PR
// chunks, which complete, and PR-attached action chunks, whose repair is
// marked deployed and which stay running until their verdict.
func deployCompletableMode(c model.VanadisChunk) bool {
	if c.Mode == "pr" {
		return true
	}
	return c.Mode == "action" && c.PRNumber > 0
}

// sameDeployRepo matches repo spellings the chunk lookup already treats as
// the same repository, including the owner-qualified variant.
func sameDeployRepo(owner string, a, b string) bool {
	a, b = buildplan.TrimRepo(a), buildplan.TrimRepo(b)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return slices.Contains(RepoMatchCandidates(owner, a), b) || slices.Contains(RepoMatchCandidates(owner, b), a)
}

// UpdatePRLifecycleStatus prevents delayed pre-deployment events from reopening
// a terminal chunk. Notifications follow only an applied write. The deploying,
// synced, and deploy_failed transitions preserve the merge stamp without ever
// creating one: the landed commit contains every earlier merge, so deploy_success
// needs the deploying chunk's real merge time to prove which earlier chunks it
// includes, and a deploying chunk with no recorded merge keeps an unknown stamp so
// the sweep skips it instead of completing unprovable chunks.
func (s *Store) UpdatePRLifecycleStatus(ctx context.Context, chunkID, status string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	if strings.TrimSpace(chunkID) == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	tag, err := s.db.Exec(ctx, `WITH reopened_build AS (UPDATE vanadis_builds AS rb SET status = 'running', updated_at = CURRENT_TIMESTAMP FROM vanadis_chunks AS target WHERE target.id = $2 AND rb.id = target.build_id AND rb.status = 'failed' AND target.mode = 'pr' AND COALESCE(target.pr_number, 0) > 0 AND target.status = 'failed' AND $1 IN ('merged', 'deploying') AND NOT EXISTS (SELECT 1 FROM vanadis_chunks AS s WHERE s.build_id = target.build_id AND s.id != target.id AND s.status IN ('failed', 'cancelled'))) UPDATE vanadis_chunks SET status = $1, banner = CASE WHEN status IN ('failed', 'conflict', 'ci_failed') OR $1 IN ('merged', 'synced', 'deploying', 'deployed', 'pr_opened') THEN '' ELSE banner END, completed_at = CASE WHEN $1 = 'merged' THEN COALESCE(completed_at, CURRENT_TIMESTAMP) WHEN $1 IN ('deploying', 'synced', 'deploy_failed') THEN completed_at ELSE NULL END, updated_at = CURRENT_TIMESTAMP WHERE id = $2 AND ((mode = 'action' AND status = ANY($3)) OR (mode != 'action' AND status NOT IN ('completed', 'failed', 'cancelled')) OR ($1 IN ('merged', 'deploying') AND mode = 'pr' AND COALESCE(pr_number, 0) > 0 AND status = 'failed'));`, status, strings.TrimSpace(chunkID), actionRepairStageStatuses)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "update pr lifecycle status")
	}
	if tag.RowsAffected() == 0 {
		return ErrPRTransitionSkipped
	}
	return nil
}

func (s *Store) RecordPRCheckStatus(ctx context.Context, chunkID, headSHA, checkName, checkState string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	id := strings.TrimSpace(chunkID)
	name := strings.TrimSpace(checkName)
	sha := strings.TrimSpace(headSHA)
	if id == "" || name == "" {
		return oops.In(errDomain).New("chunk_id and check_name cannot be empty")
	}
	const q = `WITH reopened_build AS (
    UPDATE vanadis_builds AS rb
    SET status = 'running', updated_at = CURRENT_TIMESTAMP
    FROM vanadis_chunks AS target
    WHERE target.id = $3
      AND rb.id = target.build_id
      AND rb.status = 'failed'
      AND target.mode = 'pr'
      AND COALESCE(target.pr_number, 0) > 0
      AND target.status = 'failed'
      AND RIGHT(COALESCE(target.banner, ''), LENGTH($5)) != $5
      AND COALESCE(target.ci_checks->>'_merge_sha', '') = ''
      AND $2 = 'passed'
      AND (
          $4 = ''
          OR COALESCE(target.ci_checks->>'_head_sha', '') = ''
          OR target.ci_checks->>'_head_sha' = $4
      )
      AND NOT EXISTS (
          SELECT 1 FROM jsonb_each_text(jsonb_set(COALESCE(target.ci_checks, '{}'::jsonb), ARRAY[$1], to_jsonb($2::text), true))
          WHERE key NOT LIKE '\_%' AND value = 'failed'
      )
      AND NOT EXISTS (
          SELECT 1 FROM vanadis_chunks AS s
          WHERE s.build_id = target.build_id
            AND s.id != target.id
            AND s.status IN ('failed', 'cancelled')
      )
)
UPDATE vanadis_chunks AS c
SET ci_checks = jsonb_set(
        CASE
            WHEN c.status NOT IN ('merged', 'synced', 'deploy_failed') AND COALESCE(c.ci_checks->>'_merge_sha', '') = '' AND $4 != '' AND COALESCE(c.ci_checks->>'_head_sha', '') = ''
                THEN jsonb_set(COALESCE(c.ci_checks, '{}'::jsonb), '{_head_sha}', to_jsonb($4::text), true)
            ELSE COALESCE(c.ci_checks, '{}'::jsonb)
        END,
        ARRAY[$1],
        to_jsonb($2::text),
        true
    ),
    status = CASE
        WHEN c.status IN ('ci_failed', 'failed') AND (c.status != 'failed' OR RIGHT(COALESCE(c.banner, ''), LENGTH($5)) != $5) AND COALESCE(c.ci_checks->>'_merge_sha', '') = '' AND $2 = 'passed' AND NOT EXISTS (
            SELECT 1 FROM jsonb_each_text(jsonb_set(COALESCE(c.ci_checks, '{}'::jsonb), ARRAY[$1], to_jsonb($2::text), true))
            WHERE key NOT LIKE '\_%' AND value = 'failed'
        ) THEN 'pr_opened'
        ELSE c.status
    END,
    banner = CASE
        WHEN c.status IN ('ci_failed', 'failed') AND (c.status != 'failed' OR RIGHT(COALESCE(c.banner, ''), LENGTH($5)) != $5) AND COALESCE(c.ci_checks->>'_merge_sha', '') = '' AND $2 = 'passed' AND NOT EXISTS (
            SELECT 1 FROM jsonb_each_text(jsonb_set(COALESCE(c.ci_checks, '{}'::jsonb), ARRAY[$1], to_jsonb($2::text), true))
            WHERE key NOT LIKE '\_%' AND value = 'failed'
        ) THEN ''
        ELSE c.banner
    END,
    ci_fail_count = CASE
        WHEN c.status = 'failed' AND RIGHT(COALESCE(c.banner, ''), LENGTH($5)) != $5 AND COALESCE(c.ci_checks->>'_merge_sha', '') = '' AND $2 = 'passed' AND NOT EXISTS (
            SELECT 1 FROM jsonb_each_text(jsonb_set(COALESCE(c.ci_checks, '{}'::jsonb), ARRAY[$1], to_jsonb($2::text), true))
            WHERE key NOT LIKE '\_%' AND value = 'failed'
        ) THEN 0
        ELSE c.ci_fail_count
    END,
    completed_at = CASE
        WHEN c.status = 'failed' AND RIGHT(COALESCE(c.banner, ''), LENGTH($5)) != $5 AND COALESCE(c.ci_checks->>'_merge_sha', '') = '' AND $2 = 'passed' AND NOT EXISTS (
            SELECT 1 FROM jsonb_each_text(jsonb_set(COALESCE(c.ci_checks, '{}'::jsonb), ARRAY[$1], to_jsonb($2::text), true))
            WHERE key NOT LIKE '\_%' AND value = 'failed'
        ) THEN NULL
        ELSE c.completed_at
    END,
    updated_at = CURRENT_TIMESTAMP
FROM vanadis_builds AS b
WHERE c.id = $3
  AND b.id = c.build_id
  AND c.status NOT IN ('deploying', 'deployed', 'completed', 'cancelled')
  AND (c.status != 'failed' OR (c.mode = 'pr' AND COALESCE(c.pr_number, 0) > 0))
  AND b.status != 'cancelled'
  AND (
      (
          (c.status IN ('merged', 'synced', 'deploy_failed') OR COALESCE(c.ci_checks->>'_merge_sha', '') != '')
          AND $2 != 'failed'
          AND COALESCE(c.ci_checks->>'_merge_sha', '') != ''
          AND c.ci_checks->>'_merge_sha' = $4
      )
      OR (
          c.status NOT IN ('merged', 'synced', 'deploy_failed')
          AND COALESCE(c.ci_checks->>'_merge_sha', '') = ''
          AND (
              $4 = ''
              OR COALESCE(c.ci_checks->>'_head_sha', '') = ''
              OR c.ci_checks->>'_head_sha' = $4
          )
      )
  );`
	tag, err := s.db.Exec(ctx, q, name, strings.TrimSpace(checkState), id, sha, conflictNoOutcomeBannerSuffix)
	switch {
	case err != nil:
		return oops.In(errDomain).Wrapf(err, "record pr check status")
	case tag.RowsAffected() == 0:
		return ErrPRTransitionSkipped
	default:
		return nil
	}
}

func (s *Store) ResetPRCheckState(ctx context.Context, chunkID, headSHA, mergeSHA string) error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).New("database connection is nil")
	}
	id := strings.TrimSpace(chunkID)
	if id == "" {
		return oops.In(errDomain).New("chunk_id cannot be empty")
	}
	cleanHead := strings.TrimSpace(headSHA)
	cleanMerge := strings.TrimSpace(mergeSHA)
	if cleanMerge != "" {
		const mergeQ = `UPDATE vanadis_chunks
SET ci_checks = CASE
        WHEN COALESCE(ci_checks->>'_merge_sha', '') = $3
            THEN jsonb_strip_nulls((COALESCE(ci_checks, '{}'::jsonb) - '_merge_queue') || jsonb_build_object('_head_sha', COALESCE(NULLIF($2::text, ''), NULLIF(ci_checks->>'_head_sha', '')), '_merge_sha', NULLIF($3::text, '')))
        ELSE jsonb_strip_nulls(jsonb_build_object('_head_sha', COALESCE(NULLIF($2::text, ''), NULLIF(ci_checks->>'_head_sha', '')), '_merge_sha', NULLIF($3::text, ''), '_deploy_remediations', NULLIF(ci_checks->>'_deploy_remediations', '')))
    END,
    banner = '',
    updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND status NOT IN ('completed', 'cancelled') AND (status != 'failed' OR (mode = 'pr' AND COALESCE(pr_number, 0) > 0));`
		tag, err := s.db.Exec(ctx, mergeQ, id, cleanHead, cleanMerge)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "reset merge check state")
		}
		if tag.RowsAffected() == 0 {
			return ErrPRTransitionSkipped
		}
		return nil
	}
	const syncQ = `UPDATE vanadis_chunks AS c
SET ci_checks = CASE
        WHEN $2 != '' AND LOWER(COALESCE(c.ci_checks->>'_head_sha', '')) = LOWER($2) THEN c.ci_checks - '_merge_sha'
        WHEN $2 != '' THEN jsonb_strip_nulls(jsonb_build_object('_head_sha', $2::text, '_merge_queue', NULLIF(c.ci_checks->>'_merge_queue', ''), '_deploy_remediations', NULLIF(c.ci_checks->>'_deploy_remediations', '')))
        ELSE jsonb_strip_nulls(jsonb_build_object('_deploy_remediations', NULLIF(c.ci_checks->>'_deploy_remediations', '')))
    END,
    banner = '',
    status = CASE WHEN c.status IN ('ci_failed', 'conflict') THEN 'pr_opened' ELSE c.status END,
    updated_at = CURRENT_TIMESTAMP
FROM vanadis_builds AS b
WHERE c.id = $1
  AND b.id = c.build_id
  AND c.status NOT IN ('merged', 'synced', 'deploying', 'deployed', 'deploy_failed', 'completed', 'failed', 'cancelled')
  AND COALESCE(c.ci_checks->>'_merge_sha', '') = ''
  AND b.status != 'cancelled'
  AND ($3::boolean OR $2 = '' OR COALESCE(c.ci_checks->>'_head_sha', '') = '' OR LOWER(c.ci_checks->>'_head_sha') = LOWER($2));`
	tag, err := s.db.Exec(ctx, syncQ, id, cleanHead, PrHeadVerifiedFromContext(ctx))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "reset pr check state")
	}
	if tag.RowsAffected() == 0 {
		return s.recoverFailedPR(ctx, id, cleanHead)
	}
	return nil
}

func (s *Store) IncrementChunkCIFailCount(ctx context.Context, chunkID, banner string, headSHA ...string) (int, error) {
	if s == nil || s.db == nil {
		return 0, oops.In(errDomain).New("database connection is nil")
	}
	id := strings.TrimSpace(chunkID)
	if id == "" {
		return 0, oops.In(errDomain).New("chunk_id cannot be empty")
	}
	var cleanSHA string
	if len(headSHA) > 0 {
		cleanSHA = strings.TrimSpace(headSHA[0])
	}
	const q = `UPDATE vanadis_chunks
SET ci_fail_count = ci_fail_count + 1,
    status = 'ci_failed',
    banner = $1,
    ci_checks = CASE WHEN $3 != '' THEN jsonb_set(COALESCE(ci_checks, '{}'::jsonb), '{_remediated_sha}', to_jsonb($3::text), true) ELSE ci_checks END,
    updated_at = CURRENT_TIMESTAMP
WHERE id = $2
  AND status NOT IN ('merged', 'synced', 'deploying', 'deployed', 'deploy_failed', 'completed', 'failed', 'cancelled')
RETURNING ci_fail_count;`
	var failCount int
	err := s.db.QueryRow(ctx, q, strings.TrimSpace(banner), id, cleanSHA).Scan(&failCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrPRTransitionSkipped
	}
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "increment chunk ci fail count")
	}
	return failCount, nil
}

// PrHeadVerifiedContextKey carries the router-set verified-head marker across
// the package boundary. It is defined here so the moved ResetPRCheckState and
// recoverFailedPR read the same key the root producer writes; the root
// package aliases it to keep existing references compiling unchanged.
type PrHeadVerifiedContextKey struct{}

// PrHeadVerifiedFromContext reports whether ctx carries the verified-head marker.
func PrHeadVerifiedFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	verified, ok := ctx.Value(PrHeadVerifiedContextKey{}).(bool)
	return ok && verified
}

// lockRetryBuildAndChunks follows the parent-first ordering used by existing mutations.
func lockRetryBuildAndChunks(ctx context.Context, tx pgx.Tx, buildID string) (model.VanadisBuild, []model.VanadisChunk, error) {
	b, err := ScanBuild(tx.QueryRow(ctx, `SELECT `+BuildColumns+` FROM vanadis_builds WHERE id = $1 FOR UPDATE;`, buildID))
	if errors.Is(err, pgx.ErrNoRows) {
		return b, nil, ErrBuildNotFound
	}
	if err != nil {
		return b, nil, err
	}
	rows, err := tx.Query(ctx, SelectChunksForUpdateSQL, buildID)
	if err != nil {
		return b, nil, err
	}
	defer rows.Close()
	chunks, err := ScanChunks(rows)
	return b, chunks, err
}
