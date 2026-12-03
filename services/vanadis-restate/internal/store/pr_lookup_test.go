package store

// PR lookup tests moved with the production methods they cover. Every row
// runs the production SQL against the test's private Postgres database.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// bmPRChunk is a pr chunk of build b1 in repo with PR number pr.
func bmPRChunk(id string, idx int, repo string, pr int, status string) model.VanadisChunk {
	return model.VanadisChunk{ID: id, BuildID: "b1", ChunkIndex: idx, Mode: "pr", Repo: repo, PRNumber: pr, Status: status, Effort: "high"}
}

func TestPostgresVanadisStore_LookupPRChunk(t *testing.T) {
	t.Parallel()
	running := bmBuilds("running")
	tests := []struct {
		name      string
		repo      string
		pr        int
		db        bmFixture
		wantErrIs error
		wantErr   bool
		wantRoute BuildRoute
		wantChunk string
	}{
		{name: "nil db", repo: "aerial", pr: 123, db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty repo", repo: " ", pr: 123, wantErrIs: ErrChunkNotFound},
		{name: "zero pr", repo: "aerial", wantErrIs: ErrChunkNotFound},
		{name: "query error", repo: "aerial", pr: 123, db: bmFixture{closed: true}, wantErr: true},
		{name: "not found", repo: "aerial", pr: 123, db: bmFixture{builds: running}, wantErrIs: ErrChunkNotFound},
		{name: "cancelled build ignored", repo: "aerial", pr: 123, db: bmFixture{builds: bmBuilds("cancelled"), chunks: mutateChunks(bmPRChunk("c1", 0, "aerial", 123, "pr_opened"))}, wantErrIs: ErrChunkNotFound},
		{name: "success", repo: "aerial", pr: 123, db: bmFixture{builds: running, chunks: mutateChunks(bmPRChunk("c1", 0, "aerial", 123, "pr_opened"))}, wantRoute: BuildRoute{BuildID: "b1"}, wantChunk: "c1"},
		{
			name: "active chunk preferred over recently updated completed chunk", repo: "aerial", pr: 123,
			db: bmFixture{
				builds: []model.VanadisBuild{
					{ID: "b-completed", ThreadID: "t1", Status: "completed"},
					{ID: "b-active", ThreadID: "t2", Status: "running"},
				},
				chunks: mutateChunks(
					func() model.VanadisChunk {
						c := bmPRChunk("c-completed", 0, "aerial", 123, "completed")
						c.BuildID = "b-completed"
						c.UpdatedAt = time.Now().UTC()
						return c
					}(),
					func() model.VanadisChunk {
						c := bmPRChunk("c-active", 0, "aerial", 123, "pr_opened")
						c.BuildID = "b-active"
						c.UpdatedAt = time.Now().UTC().Add(-10 * time.Minute)
						return c
					}(),
				),
			},
			wantRoute: BuildRoute{BuildID: "b-active"}, wantChunk: "c-active",
		},
		{
			name: "qualified spelling matches bare repo", repo: "example-org/aerial", pr: 123,
			db:        bmFixture{builds: running, chunks: mutateChunks(bmPRChunk("c0", 0, "aerial", 7, "merged"), bmPRChunk("c1", 1, "aerial", 123, "pr_opened"))},
			wantRoute: BuildRoute{BuildID: "b1"}, wantChunk: "c1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := bmOpenStore(t, tc.db)
			route, chunkID, err := st.LookupPRChunk(context.Background(), tc.repo, tc.pr)
			if !assertStoreErr(t, err, tc.wantErrIs, tc.wantErr) {
				assert.Equal(t, tc.wantRoute, route, "LookupPRChunk route")
				assert.Equal(t, tc.wantChunk, chunkID, "LookupPRChunk chunk")
			}
		})
	}
}

func TestPostgresVanadisStore_LookupPRBuildRoutes(t *testing.T) {
	t.Parallel()
	running := bmBuilds("running")
	now := time.Now().UTC()
	tests := []struct {
		name       string
		repo       string
		pr         int
		db         bmFixture
		wantErrIs  error
		wantErr    bool
		wantRoutes []BuildRoute
	}{
		{name: "nil db", repo: "aerial", pr: 123, db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty repo", repo: " ", pr: 123, wantErrIs: ErrChunkNotFound},
		{name: "zero pr", repo: "aerial", wantErrIs: ErrChunkNotFound},
		{name: "query error", repo: "aerial", pr: 123, db: bmFixture{closed: true}, wantErr: true},
		{name: "not found", repo: "aerial", pr: 123, db: bmFixture{builds: running}, wantErrIs: ErrChunkNotFound},
		{
			name: "single active build route", repo: "aerial", pr: 123,
			db:         bmFixture{builds: running, chunks: mutateChunks(bmPRChunk("c1", 0, "aerial", 123, "pr_opened"))},
			wantRoutes: []BuildRoute{{BuildID: "b1"}},
		},
		{
			name: "multiple active build routes ordered by build_id", repo: "aerial", pr: 123,
			db: bmFixture{
				builds: []model.VanadisBuild{
					{ID: "b-z", ThreadID: "t1", Status: "running"},
					{ID: "b-a", ThreadID: "t2", Status: "running"},
				},
				chunks: mutateChunks(
					func() model.VanadisChunk {
						c := bmPRChunk("c-z", 0, "aerial", 123, "pr_opened")
						c.BuildID = "b-z"
						return c
					}(),
					func() model.VanadisChunk {
						c := bmPRChunk("c-a", 0, "aerial", 123, "pr_opened")
						c.BuildID = "b-a"
						return c
					}(),
				),
			},
			wantRoutes: []BuildRoute{{BuildID: "b-a"}, {BuildID: "b-z"}},
		},
		{
			name: "all matches completed falls back to most recent non-cancelled", repo: "aerial", pr: 123,
			db: bmFixture{
				builds: []model.VanadisBuild{
					{ID: "b-old", ThreadID: "t1", Status: "completed"},
					{ID: "b-new", ThreadID: "t2", Status: "completed"},
				},
				chunks: mutateChunks(
					func() model.VanadisChunk {
						c := bmPRChunk("c-old", 0, "aerial", 123, "completed")
						c.BuildID = "b-old"
						c.UpdatedAt = now.Add(-1 * time.Hour)
						return c
					}(),
					func() model.VanadisChunk {
						c := bmPRChunk("c-new", 0, "aerial", 123, "completed")
						c.BuildID = "b-new"
						c.UpdatedAt = now
						return c
					}(),
				),
			},
			wantRoutes: []BuildRoute{{BuildID: "b-new"}},
		},
		{
			name: "cancelled builds and chunks ignored", repo: "aerial", pr: 123,
			db: bmFixture{
				builds: []model.VanadisBuild{
					{ID: "b-canc", ThreadID: "t1", Status: "cancelled"},
				},
				chunks: mutateChunks(
					func() model.VanadisChunk {
						c := bmPRChunk("c-canc", 0, "aerial", 123, "cancelled")
						c.BuildID = "b-canc"
						return c
					}(),
				),
			},
			wantErrIs: ErrChunkNotFound,
		},
		{
			name: "qualified spelling matches bare repo", repo: "example-org/aerial", pr: 123,
			db:         bmFixture{builds: running, chunks: mutateChunks(bmPRChunk("c1", 0, "aerial", 123, "pr_opened"))},
			wantRoutes: []BuildRoute{{BuildID: "b1"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := bmOpenStore(t, tc.db)
			routes, err := st.LookupPRBuildRoutes(context.Background(), tc.repo, tc.pr)
			if !assertStoreErr(t, err, tc.wantErrIs, tc.wantErr) {
				require.Len(t, routes, len(tc.wantRoutes), "LookupPRBuildRoutes = %+v, want %+v", routes, tc.wantRoutes)
				for i := range routes {
					assert.Equal(t, tc.wantRoutes[i], routes[i], "routes[%d]", i)
				}
			}
		})
	}
}

func TestPostgresVanadisStore_LookupChunkBuildID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		chunkID   string
		db        bmFixture
		wantErrIs error
		wantErr   bool
		wantRoute BuildRoute
	}{
		{name: "nil db", chunkID: "c1", db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty chunk id", chunkID: " ", wantErr: true},
		{name: "query error", chunkID: "c1", db: bmFixture{closed: true}, wantErr: true},
		{name: "not found", chunkID: "c1", db: bmFixture{builds: bmBuilds("running")}, wantErrIs: ErrChunkNotFound},
		{name: "success", chunkID: " c1 ", db: bmFixture{builds: bmBuilds("running"), chunks: mutateChunks(ch("c1", "pr", "pending"))}, wantRoute: BuildRoute{BuildID: "b1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := bmOpenStore(t, tc.db)
			route, err := st.LookupChunkBuildID(context.Background(), tc.chunkID)
			if !assertStoreErr(t, err, tc.wantErrIs, tc.wantErr) {
				assert.Equal(t, tc.wantRoute, route, "LookupChunkBuildID")
			}
		})
	}
}

func TestPostgresVanadisStore_GetChunkByPR(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		repo    string
		pr      int
		db      bmFixture
		wantErr bool
		want    VanadisChunkPRLookup
	}{
		{name: "nil db", repo: "aerial", pr: 101, db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty repo unmatched", repo: "", pr: 101},
		{name: "zero pr unmatched", repo: "aerial"},
		{name: "find error", repo: "aerial", pr: 101, db: bmFixture{closed: true}, wantErr: true},
		{name: "no chunk unmatched", repo: "aerial", pr: 101, db: bmFixture{builds: bmBuilds("running")}},
		{
			name: "matched with capped effort", repo: "aerial", pr: 101,
			db:   bmFixture{builds: bmBuilds("running"), chunks: mutateChunks(bmPRChunk("c1", 0, "example-org/aerial", 101, "pr_opened"))},
			want: VanadisChunkPRLookup{Matched: true, ChunkID: "c1", BuildID: "b1", Effort: "medium"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := bmOpenStore(t, tc.db)
			got, err := st.GetChunkByPR(context.Background(), tc.repo, tc.pr)
			if assertStoreErr(t, err, nil, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.want, *got, "GetChunkByPR")
		})
	}
}

func TestPostgresVanadisStore_UpdateChunkBannerAndStatus(t *testing.T) {
	t.Parallel()
	running := bmBuilds("running")
	failedBuilds := bmBuilds("failed")
	stamp := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	failedPR := bmPRChunk("c1", 0, "aerial", 123, "failed")
	failedPR.CompletedAt = stamp
	failedPR.Banner = "old banner"
	tests := []struct {
		name, chunkID, status string
		db                    bmFixture
		wantErrIs             error
		wantErr               bool
		// wantStatus/wantBanner are c1's stored values after the call ("" skips).
		wantStatus, wantBanner string
		wantBuildStatus        string
		wantCompletedAtNil     bool
	}{
		{name: "nil db", chunkID: "c1", status: "status", db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty chunk id", chunkID: "", status: "status", db: bmFixture{builds: running}, wantErr: true},
		{name: "exec failure", chunkID: "c1", status: "status", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "running")), sabotage: failStatement("vanadis_chunks", "UPDATE")}, wantErr: true},
		{name: "missing chunk skipped", chunkID: "c1", status: "status", db: bmFixture{builds: running}, wantErrIs: ErrPRTransitionSkipped},
		{name: "updates status and banner", chunkID: " c1 ", status: " ci_failed ", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "pr_opened"))}, wantStatus: "ci_failed", wantBanner: "banner"},
		{name: "empty status keeps stored status", chunkID: "c1", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "pr_opened"))}, wantStatus: "pr_opened", wantBanner: "banner"},
		{name: "terminal chunk skipped", chunkID: "c1", status: "status", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "completed"))}, wantErrIs: ErrPRTransitionSkipped, wantStatus: "completed"},
		{name: "cancelled build skipped", chunkID: "c1", status: "status", db: bmFixture{builds: bmBuilds("cancelled"), chunks: mutateChunks(ch("c1", "pr", "running"))}, wantErrIs: ErrPRTransitionSkipped, wantStatus: "running"},
		{name: "ci failure after merge skipped", chunkID: "c1", status: "ci_failed", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "merged"))}, wantErrIs: ErrPRTransitionSkipped, wantStatus: "merged"},
		{
			name:    "failed pr chunk transitions to conflict, clears completed_at, and reopens build",
			chunkID: "c1", status: "conflict",
			db:                 bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR)},
			wantStatus:         "conflict",
			wantBanner:         "banner",
			wantBuildStatus:    "running",
			wantCompletedAtNil: true,
		},
		{
			name:    "failed pr chunk transitions to deploy_failed and reopens build",
			chunkID: "c1", status: "deploy_failed",
			db:                 bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR)},
			wantStatus:         "deploy_failed",
			wantBanner:         "banner",
			wantBuildStatus:    "running",
			wantCompletedAtNil: true,
		},
		{
			name:    "failed pr chunk transition to ci_failed is skipped",
			chunkID: "c1", status: "ci_failed",
			db:         bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR)},
			wantErrIs:  ErrPRTransitionSkipped,
			wantStatus: "failed",
			wantBanner: "old banner",
		},
		{
			name:    "failed action chunk transition to conflict is skipped",
			chunkID: "c1", status: "conflict",
			db:         bmFixture{builds: failedBuilds, chunks: mutateChunks(ch("c1", "action", "failed"))},
			wantErrIs:  ErrPRTransitionSkipped,
			wantStatus: "failed",
		},
		{
			name:    "failed pr chunk with failed sibling does not reopen build",
			chunkID: "c1", status: "conflict",
			db:                 bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR, bmPRChunk("c2", 1, "aerial", 124, "failed"))},
			wantStatus:         "conflict",
			wantBanner:         "banner",
			wantBuildStatus:    "failed",
			wantCompletedAtNil: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := bmOpen(t, tc.db)
			err := st.UpdateChunkBannerAndStatus(context.Background(), tc.chunkID, tc.status, " banner ")
			assertStoreErr(t, err, tc.wantErrIs, tc.wantErr)
			if tc.wantStatus == "" {
				return
			}
			c := loadChunk(t, pool, "c1")
			assert.Equal(t, tc.wantStatus, c.Status, "stored status")
			assert.Equal(t, tc.wantBanner, c.Banner, "stored banner")
			if tc.wantCompletedAtNil {
				assert.True(t, c.CompletedAt.IsZero(), "stored completed_at = %v, want zero", c.CompletedAt)
			}
			if tc.wantBuildStatus != "" {
				assert.Equal(t, tc.wantBuildStatus, loadBuild(t, pool, "b1").Status, "stored build status")
			}
		})
	}
}

// TestPostgresVanadisStore_FailChunkCancelledBuild pins that failing a
// running action chunk of a cancelled build is a committed no-op.
func TestPostgresVanadisStore_FailChunkCancelledBuild(t *testing.T) {
	t.Parallel()
	st, pool := bmOpen(t, bmFixture{builds: bmBuilds("cancelled"), chunks: mutateChunks(ch("c1", "action", "running"))})
	_, _, failed, err := st.FailChunk(context.Background(), "c1", "reason", "")
	assert.NoError(t, err, "FailChunk on cancelled build")
	assert.False(t, failed, "FailChunk on cancelled build: failed")
	assert.Equal(t, "running", loadChunk(t, pool, "c1").Status, "stored status")
}

func TestPostgresVanadisStore_RecordPRRolloutState(t *testing.T) {
	t.Parallel()
	running := bmBuilds("running")
	failedBuilds := bmBuilds("failed")
	failedPR := bmPRChunk("c1", 0, "aerial", 123, "failed")
	failedPR.Banner = "deploy failed"
	eri := &prwire.PRRolloutState{ExpectedJobs: []string{"eri"}}
	tests := []struct {
		name, chunkID, status string
		state                 *prwire.PRRolloutState
		db                    bmFixture
		wantErrIs             error
		wantErr               bool
		// wantStatus is c1's stored status after the call ("" skips).
		wantStatus      string
		wantJobs        []string
		wantBanner      string
		checkBanner     bool
		wantBuildStatus string
	}{
		{name: "nil db", chunkID: "c1", status: "open", db: bmFixture{nilDB: true}, wantErr: true},
		{name: "empty chunk id", chunkID: "", status: "open", db: bmFixture{builds: running}, wantErr: true},
		{name: "missing chunk", chunkID: "c1", status: "open", state: &prwire.PRRolloutState{}, db: bmFixture{builds: running}, wantErrIs: ErrChunkNotFound},
		{name: "exec failure", chunkID: "c1", status: "open", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "running")), sabotage: failStatement("vanadis_chunks", "UPDATE")}, wantErr: true},
		{name: "records state and status", chunkID: " c1 ", status: " deploying ", state: eri, db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "merged"))}, wantStatus: "deploying", wantJobs: []string{"eri"}},
		{name: "nil state clears rollout and keeps status", chunkID: "c1", db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "merged"))}, wantStatus: "merged"},
		{name: "terminal chunk keeps status and state", chunkID: "c1", status: "deploying", state: eri, db: bmFixture{builds: running, chunks: mutateChunks(ch("c1", "pr", "completed"))}, wantStatus: "completed"},
		{
			name:    "failed pr chunk updates state and status, clears banner, and reopens failed build",
			chunkID: " c1 ", status: " deploying ", state: eri,
			db:              bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR)},
			wantStatus:      "deploying",
			wantJobs:        []string{"eri"},
			wantBanner:      "",
			checkBanner:     true,
			wantBuildStatus: "running",
		},
		{
			name:    "failed pr chunk without status keeps failed status and banner",
			chunkID: "c1", status: "", state: eri,
			db:              bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR)},
			wantStatus:      "failed",
			wantJobs:        []string{"eri"},
			wantBanner:      "deploy failed",
			checkBanner:     true,
			wantBuildStatus: "failed",
		},
		{
			name:    "failed action chunk keeps status and state",
			chunkID: "c1", status: "deploying", state: eri,
			db:         bmFixture{builds: failedBuilds, chunks: mutateChunks(ch("c1", "action", "failed"))},
			wantStatus: "failed",
		},
		{
			name:    "failed pr chunk with failed sibling chunk updates status but keeps build failed",
			chunkID: "c1", status: "deploying", state: eri,
			db:              bmFixture{builds: failedBuilds, chunks: mutateChunks(failedPR, bmPRChunk("c2", 1, "aerial", 124, "failed"))},
			wantStatus:      "deploying",
			wantJobs:        []string{"eri"},
			wantBuildStatus: "failed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := bmOpen(t, tc.db)
			err := st.RecordPRRolloutState(context.Background(), tc.chunkID, tc.status, tc.state)
			assertStoreErr(t, err, tc.wantErrIs, tc.wantErr)
			if tc.wantStatus == "" {
				return
			}
			c := loadChunk(t, pool, "c1")
			var jobs []string
			if c.RolloutState != nil {
				jobs = c.RolloutState.ExpectedJobs
			}
			assert.Equal(t, tc.wantStatus, c.Status, "stored status")
			if assert.Len(t, jobs, len(tc.wantJobs), "stored jobs = %v, want %v", jobs, tc.wantJobs) && len(jobs) > 0 {
				assert.Equal(t, tc.wantJobs[0], jobs[0], "stored jobs[0]")
			}
			if tc.checkBanner {
				assert.Equal(t, tc.wantBanner, c.Banner, "stored banner")
			}
			if tc.wantBuildStatus != "" {
				assert.Equal(t, tc.wantBuildStatus, loadBuild(t, pool, "b1").Status, "stored build status")
			}
		})
	}
}
