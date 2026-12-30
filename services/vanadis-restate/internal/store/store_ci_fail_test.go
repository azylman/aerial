package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// cfChunk is the PR-attached chunk c1 of running build b1 in a given status.
func cfChunk(status string) model.VanadisChunk {
	return model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: status}
}

// cfOpenWithBuild seeds build b1 with given status plus chunks into a private database and then
// applies sabotage. nilDB returns a Store without a database instead.
func cfOpenWithBuild(t *testing.T, nilDB bool, buildStatus string, chunks []model.VanadisChunk, sabotage string) (*Store, *pgxpool.Pool) {
	t.Helper()
	if nilDB {
		return &Store{}, nil
	}
	if buildStatus == "" {
		buildStatus = "running"
	}
	st, pool := openStore(t)
	seed(t, pool, []model.VanadisBuild{{ID: "b1", ThreadID: "thread-1", Status: buildStatus}}, chunks)
	mustExec(t, pool, sabotage)
	return st, pool
}

// cfOpen seeds running build b1 plus chunk into a private database and then
// applies sabotage. nilDB returns a Store without a database instead.
func cfOpen(t *testing.T, nilDB bool, chunk model.VanadisChunk, sabotage string) (*Store, *pgxpool.Pool) {
	t.Helper()
	return cfOpenWithBuild(t, nilDB, "running", []model.VanadisChunk{chunk}, sabotage)
}

// cfFailChunkWrite makes every vanadis_chunks UPDATE fail.
var cfFailChunkWrite = failStatement("vanadis_chunks", "UPDATE")

func TestUpdatePRLifecycleStatus(t *testing.T) {
	t.Parallel()
	mergeBase := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name, id, status, chunkStatus, sabotage string
		initialBanner, wantBanner               string
		nilDB                                   bool
		initial, wantStamp                      time.Time
		wantStampNow                            bool
		wantErr, wantSkipped                    bool
	}{
		{name: "nil database", id: "c1", status: "merged", nilDB: true, wantErr: true},
		{name: "empty id", id: "", status: "merged", chunkStatus: "pr_opened", wantErr: true},
		{name: "eligible merge stamps write time", id: "c1", status: "merged", chunkStatus: "pr_opened", wantStampNow: true},
		{name: "merge keeps existing stamp", id: "c1", status: "merged", chunkStatus: "pr_opened", initial: mergeBase, wantStamp: mergeBase},
		{name: "deploying keeps merge stamp", id: "c1", status: "deploying", chunkStatus: "merged", initial: mergeBase, wantStamp: mergeBase},
		{name: "deploying never fabricates stamp", id: "c1", status: "deploying", chunkStatus: "merged"},
		{name: "synced keeps merge stamp", id: "c1", status: "synced", chunkStatus: "merged", initial: mergeBase, wantStamp: mergeBase},
		{name: "synced never fabricates stamp", id: "c1", status: "synced", chunkStatus: "merged"},
		{name: "deploy_failed keeps merge stamp", id: "c1", status: "deploy_failed", chunkStatus: "merged", initial: mergeBase, wantStamp: mergeBase},
		{name: "deploy_failed from synced keeps merge stamp", id: "c1", status: "deploy_failed", chunkStatus: "synced", initial: mergeBase, wantStamp: mergeBase},
		{name: "deploy_failed never fabricates stamp", id: "c1", status: "deploy_failed", chunkStatus: "merged"},
		{name: "other status clears stamp", id: "c1", status: "conflict", chunkStatus: "merged", initial: mergeBase},
		{name: "conflict with banner clears on merge", id: "c1", status: "merged", chunkStatus: "conflict", initialBanner: "Merge conflict detected", wantStampNow: true},
		{name: "terminal chunk", id: "c1", status: "merged", chunkStatus: "completed", wantErr: true, wantSkipped: true},
		{name: "persistence failure", id: "c1", status: "merged", chunkStatus: "pr_opened", sabotage: cfFailChunkWrite, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := cfChunk(tc.chunkStatus)
			chunk.CompletedAt = tc.initial
			chunk.Banner = tc.initialBanner
			st, pool := cfOpen(t, tc.nilDB, chunk, tc.sabotage)
			before := cfDBNow(t, pool)
			err := st.UpdatePRLifecycleStatus(context.Background(), tc.id, tc.status)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			assert.Equal(t, tc.status, got.Status)
			assert.Equal(t, tc.wantBanner, got.Banner)
			if tc.wantStampNow {
				// The stamp is the write transaction's database clock, so it
				// falls between database now() read before and after the call.
				after := cfDBNow(t, pool)
				assert.False(t, got.CompletedAt.Before(before) || got.CompletedAt.After(after), "completed_at = %v, want within [%v, %v]", got.CompletedAt, before, after)
				return
			}
			assert.True(t, got.CompletedAt.Equal(tc.wantStamp), "completed_at = %v, want %v", got.CompletedAt, tc.wantStamp)
		})
	}
}

func TestIncrementChunkCIFailCount(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, chunkID, chunkStatus, sabotage string
		headSHA                              []string
		nilDB                                bool
		initialCount, wantCount              int
		wantErr                              bool
		wantErrIs                            error
		wantRemediatedSHA                    string
	}{
		{name: "nil database", chunkID: "c1", nilDB: true, wantErr: true},
		{name: "empty id", chunkID: "", chunkStatus: "pr_opened", wantErr: true},
		{name: "successful increment without sha", chunkID: "c1", chunkStatus: "pr_opened", initialCount: 1, wantCount: 2},
		{name: "successful increment with sha", chunkID: "c1", chunkStatus: "ci_failed", headSHA: []string{"sha1234"}, initialCount: 2, wantCount: 3, wantRemediatedSHA: "sha1234"},
		{name: "skipped terminal transition", chunkID: "c1", chunkStatus: "merged", headSHA: []string{"sha1234"}, wantErr: true, wantErrIs: ErrPRTransitionSkipped},
		{name: "query error", chunkID: "c1", chunkStatus: "pr_opened", sabotage: cfFailChunkWrite, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := cfChunk(tc.chunkStatus)
			chunk.CIFailCount = tc.initialCount
			st, pool := cfOpen(t, tc.nilDB, chunk, tc.sabotage)
			count, err := st.IncrementChunkCIFailCount(context.Background(), tc.chunkID, "check failed", tc.headSHA...)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			if tc.wantErrIs != nil {
				assert.ErrorIs(t, err, tc.wantErrIs)
			}
			if tc.wantErr {
				return
			}
			assert.Equal(t, tc.wantCount, count)
			got := loadChunk(t, pool, "c1")
			assert.Equal(t, tc.wantCount, got.CIFailCount)
			assert.Equal(t, "ci_failed", got.Status)
			assert.Equal(t, "check failed", got.Banner)
			assert.Equal(t, tc.wantRemediatedSHA, got.RemediatedSHA)
		})
	}
}

// cfDeployCase is one row of the deploy-completion tables: the stored chunk
// status, the evidence supplied and the rollout jobs stored afterwards.
type cfDeployCase struct {
	name, chunkID, chunkStatus, sabotage string
	nilDB, evidence                      bool
	wantErr, wantSkipped                 bool
	wantJobs                             []string
	// wantStatus is the chunk status stored afterwards ("" skips the check).
	wantStatus string
}

func TestCompletePRDeployment(t *testing.T) {
	t.Parallel()
	tests := []cfDeployCase{
		{name: "nil database", chunkID: "c1", nilDB: true, wantErr: true},
		{name: "empty id", chunkID: "", chunkStatus: "deploying", wantErr: true, wantStatus: "deploying"},
		{name: "rejected update", chunkID: "c1", chunkStatus: "cancelled", wantErr: true, wantSkipped: true, wantStatus: "cancelled"},
		{name: "nil evidence", chunkID: "c1", chunkStatus: "deploying", wantJobs: []string{"seeded"}, wantStatus: "completed"},
		{name: "supplied evidence", chunkID: "c1", chunkStatus: "deploying", evidence: true, wantJobs: []string{"service"}, wantStatus: "completed"},
		{name: "persistence failure", chunkID: "c1", chunkStatus: "deploying", evidence: true, sabotage: cfFailChunkWrite, wantErr: true, wantStatus: "deploying"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := cfChunk(tc.chunkStatus)
			chunk.Banner = "deploying"
			chunk.RolloutState = &prwire.PRRolloutState{ExpectedJobs: []string{"seeded"}}
			st, pool := cfOpen(t, tc.nilDB, chunk, tc.sabotage)
			var evidence *prwire.PRRolloutState
			if tc.evidence {
				evidence = &prwire.PRRolloutState{ExpectedJobs: []string{"service"}}
			}
			err := st.CompletePRDeployment(context.Background(), tc.chunkID, evidence)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantStatus != "" {
				assert.Equal(t, tc.wantStatus, loadChunk(t, pool, "c1").Status)
			}
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			assert.Empty(t, got.Banner)
			assert.False(t, got.CompletedAt.IsZero(), "completed_at not stamped")
			require.NotNil(t, got.RolloutState)
			assert.Equal(t, tc.wantJobs, got.RolloutState.ExpectedJobs)
		})
	}
}

func TestMarkActionRepairDeployed(t *testing.T) {
	t.Parallel()
	tests := []cfDeployCase{
		{name: "nil database", chunkID: "c1", nilDB: true, wantErr: true},
		{name: "empty id", chunkID: " ", chunkStatus: "deploying", wantErr: true},
		{name: "chunk outside repair stage skipped", chunkID: "c1", chunkStatus: "running", wantErr: true, wantSkipped: true},
		{name: "nil evidence", chunkID: "c1", chunkStatus: "deploying", wantJobs: []string{"seeded"}},
		{name: "supplied evidence", chunkID: " c1 ", chunkStatus: "pr_opened", evidence: true, wantJobs: []string{"service"}},
		{name: "persistence failure", chunkID: "c1", chunkStatus: "deploying", evidence: true, sabotage: cfFailChunkWrite, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "action", Repo: "aerial", PRNumber: 7, Status: tc.chunkStatus, Banner: "repairing", RolloutState: &prwire.PRRolloutState{ExpectedJobs: []string{"seeded"}}}
			st, pool := cfOpen(t, tc.nilDB, chunk, tc.sabotage)
			var evidence *prwire.PRRolloutState
			if tc.evidence {
				evidence = &prwire.PRRolloutState{ExpectedJobs: []string{"service"}}
			}
			err := st.MarkActionRepairDeployed(context.Background(), tc.chunkID, evidence, false)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			assert.Equal(t, "running", got.Status)
			assert.Equal(t, 7, got.PRNumber)
			assert.Equal(t, "aerial", got.Repo)
			assert.Empty(t, got.Banner)
			require.NotNil(t, got.RolloutState)
			assert.Equal(t, tc.wantJobs, got.RolloutState.ExpectedJobs)
		})
	}
}

func TestActionRepairInFlight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		chunk model.VanadisChunk
		want  bool
	}{
		{"opened repair", model.VanadisChunk{Mode: "action", Status: "pr_opened", PRNumber: 7}, true},
		{"deploying repair", model.VanadisChunk{Mode: "action", Status: "deploying", PRNumber: 7}, true},
		{"failed ci repair", model.VanadisChunk{Mode: "action", Status: "ci_failed", PRNumber: 7}, true},
		{"deployed repair back to running", model.VanadisChunk{Mode: "action", Status: "running", PRNumber: 7}, false},
		{"plain running action", model.VanadisChunk{Mode: "action", Status: "running"}, false},
		{"pr chunk deploying", model.VanadisChunk{Mode: "pr", Status: "deploying", PRNumber: 7}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ActionRepairInFlight(tc.chunk))
		})
	}
}

func TestPostgresVanadisStore_RecordPRCheckStatus_ValidationAndWrites(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		chunkID     string
		headSHA     string
		checkName   string
		checkState  string
		chunkStatus string
		sabotage    string
		nilDB       bool
		wantErr     bool
		wantSkipped bool
	}{
		{name: "nil database", chunkID: "c1", headSHA: "sha-1", checkName: "test", checkState: "passed", nilDB: true, wantErr: true},
		{name: "empty chunk id", chunkID: "", headSHA: "sha-1", checkName: "test", checkState: "passed", chunkStatus: "pr_opened", wantErr: true},
		{name: "empty check name", chunkID: "c1", headSHA: "sha-1", checkName: "", checkState: "passed", chunkStatus: "pr_opened", wantErr: true},
		{name: "record passed status", chunkID: "c1", headSHA: "sha-1", checkName: "test", checkState: "passed", chunkStatus: "pr_opened"},
		{name: "skipped transition rejected", chunkID: "c1", headSHA: "sha-1", checkName: "test", checkState: "passed", chunkStatus: "deploying", wantErr: true, wantSkipped: true},
		{name: "persistence failure", chunkID: "c1", headSHA: "sha-1", checkName: "test", checkState: "passed", chunkStatus: "pr_opened", sabotage: cfFailChunkWrite, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := cfChunk(tc.chunkStatus)
			chunk.HeadSHA = tc.headSHA
			chunks := []model.VanadisChunk{chunk}
			st, pool := cfOpenWithBuild(t, tc.nilDB, "running", chunks, tc.sabotage)
			err := st.RecordPRCheckStatus(context.Background(), tc.chunkID, tc.headSHA, tc.checkName, tc.checkState)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			assert.Equal(t, map[string]string{tc.checkName: tc.checkState}, got.CIChecks)
			assert.Equal(t, tc.headSHA, got.HeadSHA)
		})
	}
}

func TestPostgresVanadisStore_RecordPRCheckStatus_RecoveryAndSiblings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		checkState       string
		chunkStatus      string
		buildStatus      string
		isActionChunk    bool
		siblingChunk     model.VanadisChunk
		initialChecks    map[string]string
		initialBanner    string
		initialFailCount int
		wantErr          bool
		wantSkipped      bool
		wantStatus       string
		wantBuildStatus  string
		wantChecks       map[string]string
	}{
		{
			name:       "failed pr chunk recovered to pr_opened and reopens build",
			checkState: "passed", chunkStatus: "failed", buildStatus: "failed",
			initialBanner: "ci failed", initialFailCount: 3,
			wantStatus: "pr_opened", wantBuildStatus: "running",
			wantChecks: map[string]string{"test": "passed"},
		},
		{
			name:       "failed pr check failure recorded while staying failed",
			checkState: "failed", chunkStatus: "failed", buildStatus: "failed",
			initialBanner: "ci failed", initialFailCount: 3,
			wantStatus: "failed", wantBuildStatus: "failed",
			wantChecks: map[string]string{"test": "failed"},
		},
		{
			name:       "failed pr chunk stays failed when another check remains failed",
			checkState: "passed", chunkStatus: "failed", buildStatus: "failed",
			initialChecks: map[string]string{"lint": "failed"}, initialBanner: "ci failed", initialFailCount: 3,
			wantStatus: "failed", wantBuildStatus: "failed",
			wantChecks: map[string]string{"lint": "failed", "test": "passed"},
		},
		{
			name:       "failed pr chunk with failed sibling does not reopen build",
			checkState: "passed", chunkStatus: "failed", buildStatus: "failed",
			initialBanner: "ci failed", initialFailCount: 2,
			siblingChunk: model.VanadisChunk{ID: "c2", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Status: "failed"},
			wantStatus:   "pr_opened", wantBuildStatus: "failed",
			wantChecks: map[string]string{"test": "passed"},
		},
		{
			name:          "conflict pr chunk stays conflict on passed check",
			checkState:    "passed",
			chunkStatus:   "conflict",
			initialBanner: "Merge conflict detected",
			wantStatus:    "conflict",
			wantChecks:    map[string]string{"test": "passed"},
		},
		{
			name:       "conflict-paused pr chunk stays failed and keeps build failed on passed check",
			checkState: "passed", chunkStatus: "failed", buildStatus: "failed",
			initialBanner: "Chunk 1 failed: conflict_remediation_no_outcome", initialFailCount: 1,
			wantStatus: "failed", wantBuildStatus: "failed",
			wantChecks: map[string]string{"test": "passed"},
		},
		{
			name:          "failed action chunk rejected",
			checkState:    "passed",
			chunkStatus:   "failed",
			isActionChunk: true,
			wantErr:       true,
			wantSkipped:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := cfChunk(tc.chunkStatus)
			if tc.isActionChunk {
				chunk.Mode = "action"
				chunk.Repo = ""
				chunk.PRNumber = 0
			}
			chunk.HeadSHA = "sha-1"
			chunk.Banner = tc.initialBanner
			chunk.CIFailCount = tc.initialFailCount
			chunk.CIChecks = tc.initialChecks
			chunks := []model.VanadisChunk{chunk}
			if tc.siblingChunk.ID != "" {
				chunks = append(chunks, tc.siblingChunk)
			}
			st, pool := cfOpenWithBuild(t, false, tc.buildStatus, chunks, "")
			err := st.RecordPRCheckStatus(context.Background(), "c1", "sha-1", "test", tc.checkState)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			if tc.wantChecks != nil {
				assert.Equal(t, tc.wantChecks, got.CIChecks)
			} else {
				assert.Equal(t, map[string]string{"test": tc.checkState}, got.CIChecks)
			}
			assert.Equal(t, "sha-1", got.HeadSHA)
			if tc.wantStatus != "" {
				assert.Equal(t, tc.wantStatus, got.Status)
			}
			if tc.wantStatus == "pr_opened" {
				assert.Empty(t, got.Banner)
				assert.True(t, got.CompletedAt.IsZero())
				assert.Zero(t, got.CIFailCount)
			} else if tc.initialBanner != "" {
				assert.Equal(t, tc.initialBanner, got.Banner)
				assert.Equal(t, tc.initialFailCount, got.CIFailCount)
			}
			if tc.wantBuildStatus != "" {
				b := loadBuild(t, pool, "b1")
				assert.Equal(t, tc.wantBuildStatus, b.Status)
			}
		})
	}
}

func TestPostgresVanadisStore_ResetPRCheckState(t *testing.T) {
	t.Parallel()
	failedCI := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: "ci_failed", Banner: "CI failed", CIChecks: map[string]string{"lint": "failed"}}
	syncWithMQ := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: "ci_failed", Banner: "CI failed", CIChecks: map[string]string{"lint": "failed", "_merge_queue": "2/3"}, DeployRemediationCount: 2}
	merged := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: "merged", Banner: "merged", HeadSHA: "sha-1", MergeSHA: "merge-sha-1", CIChecks: map[string]string{"build": "passed"}}
	mergedWithMQ := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: "merged", Banner: "merged", HeadSHA: "sha-1", MergeSHA: "merge-sha-1", CIChecks: map[string]string{"build": "passed", "_merge_queue": "1/2"}, DeployRemediationCount: 2}
	tests := []struct {
		name                   string
		chunkID, headSHA       string
		mergeSHA, sabotage     string
		chunk                  model.VanadisChunk
		nilDB                  bool
		wantErr, wantSkipped   bool
		wantStatus             string
		wantHead, wantMerge    string
		wantChecks             map[string]string
		wantDeployRemediations int
	}{
		{name: "nil database", chunkID: "c1", headSHA: "sha-1", nilDB: true, wantErr: true},
		{name: "empty chunk id", chunkID: "", headSHA: "sha-1", chunk: failedCI, wantErr: true},
		{name: "reset sync check state", chunkID: "c1", headSHA: "sha-2", chunk: failedCI, wantStatus: "pr_opened", wantHead: "sha-2"},
		{name: "reset sync check state preserves merge queue and deploy remediations", chunkID: "c1", headSHA: "sha-2", chunk: syncWithMQ, wantStatus: "pr_opened", wantHead: "sha-2", wantChecks: map[string]string{"_merge_queue": "2/3"}, wantDeployRemediations: 2},
		{name: "reset sync check state with empty head preserves deploy remediations", chunkID: "c1", headSHA: "", chunk: syncWithMQ, wantStatus: "pr_opened", wantDeployRemediations: 2},
		{name: "reset merge check state", chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1", chunk: merged, wantStatus: "merged", wantHead: "sha-2", wantMerge: "merge-sha-1", wantChecks: map[string]string{"build": "passed"}},
		{name: "reset merge check state strips merge queue and preserves deploy remediations", chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1", chunk: mergedWithMQ, wantStatus: "merged", wantHead: "sha-2", wantMerge: "merge-sha-1", wantChecks: map[string]string{"build": "passed"}, wantDeployRemediations: 2},
		{name: "reset merge check state on new merge sha preserves deploy remediations", chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-2", chunk: mergedWithMQ, wantStatus: "merged", wantHead: "sha-2", wantMerge: "merge-sha-2", wantDeployRemediations: 2},
		{name: "rejected sync check state", chunkID: "c1", headSHA: "sha-2", chunk: cfChunk("deploying"), wantErr: true, wantSkipped: true},
		{name: "rejected merge check state", chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1", chunk: cfChunk("completed"), wantErr: true, wantSkipped: true},
		{name: "sync check state failure", chunkID: "c1", headSHA: "sha-2", chunk: failedCI, sabotage: cfFailChunkWrite, wantErr: true},
		{name: "merge check state failure", chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1", chunk: merged, sabotage: cfFailChunkWrite, wantErr: true},
		{
			name:    "reset merge check state on failed pr chunk",
			chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1",
			chunk:      model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", PRNumber: 12, Status: "failed", Banner: "deploy failed", HeadSHA: "sha-1", MergeSHA: "merge-sha-1", CIChecks: map[string]string{"build": "passed"}},
			wantStatus: "failed", wantHead: "sha-2", wantMerge: "merge-sha-1", wantChecks: map[string]string{"build": "passed"},
		},
		{
			name:    "rejected merge check state on failed action chunk",
			chunkID: "c1", headSHA: "sha-2", mergeSHA: "merge-sha-1",
			chunk:   model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "action", Repo: "", PRNumber: 0, Status: "failed", Banner: "failed", HeadSHA: "sha-1", MergeSHA: "merge-sha-1"},
			wantErr: true, wantSkipped: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := cfOpen(t, tc.nilDB, tc.chunk, tc.sabotage)
			err := st.ResetPRCheckState(context.Background(), tc.chunkID, tc.headSHA, tc.mergeSHA)
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, tc.wantSkipped, errors.Is(err, ErrPRTransitionSkipped))
			if tc.wantErr {
				return
			}
			got := loadChunk(t, pool, "c1")
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantHead, got.HeadSHA)
			assert.Equal(t, tc.wantMerge, got.MergeSHA)
			assert.Equal(t, tc.wantChecks, got.CIChecks)
			assert.Equal(t, tc.wantDeployRemediations, got.DeployRemediationCount)
			assert.Empty(t, got.Banner)
		})
	}
}

// cfDBNow reads the database clock (nil pool rows never get here).
func cfDBNow(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	if pool == nil {
		return time.Time{}
	}
	var now time.Time
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT now()`).Scan(&now), "read database clock")
	return now
}
