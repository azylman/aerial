package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// paSkipChunkUpdatesSQL makes every UPDATE of vanadis_chunks silently affect
// no row (a BEFORE trigger returning NULL), so an UPDATE ... RETURNING comes
// back empty although the chunk still exists unchanged.
const paSkipChunkUpdatesSQL = `CREATE FUNCTION pa_skip() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER pa_skip BEFORE UPDATE ON vanadis_chunks FOR EACH ROW EXECUTE FUNCTION pa_skip();`

// paFixture is the store a table row runs against: a nil receiver, a Store
// without a database, a closed pool, or a private database seeded with builds
// and chunks and then sabotaged.
type paFixture struct {
	nilReceiver, nilDB, closed bool
	builds                     []model.VanadisBuild
	chunks                     []model.VanadisChunk
	sabotage                   string
}

func (f paFixture) open(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	switch {
	case f.nilReceiver:
		return nil, nil
	case f.nilDB:
		return &Store{}, nil
	case f.closed:
		return closedStore(t), nil
	}
	st, pool := openStore(t)
	seed(t, pool, f.builds, f.chunks)
	mustExec(t, pool, f.sabotage)
	return st, pool
}

func (f paFixture) store(t *testing.T) *Store {
	t.Helper()
	switch {
	case f.nilReceiver:
		return nil
	case f.nilDB:
		return &Store{}
	case f.closed:
		return closedStore(t)
	}
	st, pool := openStore(t)
	seed(t, pool, f.builds, f.chunks)
	mustExec(t, pool, f.sabotage)
	return st
}

// paDeleteOnUpdateSQL deletes a chunk the moment an UPDATE reaches it and
// skips the UPDATE: the chunk existed when the attachment started but is gone
// when the attachment write runs.
const paDeleteOnUpdateSQL = `CREATE FUNCTION pa_delete_on_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN DELETE FROM vanadis_chunks WHERE id = OLD.id; RETURN NULL; END $$;
CREATE TRIGGER pa_delete_on_update BEFORE UPDATE ON vanadis_chunks FOR EACH ROW EXECUTE FUNCTION pa_delete_on_update();`

func attachRequest(chunkID, repo string) AttachChunkPRRequest {
	return AttachChunkPRRequest{ChunkID: chunkID, PRNumber: 101, Repo: repo}
}

func paBuild(id, thread, status string) model.VanadisBuild {
	return model.VanadisBuild{ID: id, ThreadID: thread, Status: status}
}

func paChunk(id, build, mode, repo, status string, idx, pr int) model.VanadisChunk {
	return model.VanadisChunk{ID: id, BuildID: build, ChunkIndex: idx, Mode: mode, Repo: repo, Status: status, PRNumber: pr, Title: "T", Instructions: "I"}
}

func TestFirstAttachmentRecovery(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, parent, sibling string
		wantConflict          bool
	}{
		{"failed parent", "failed", "completed", false},
		{"running parent", "running", "pending", false},
		{"failed sibling", "failed", "failed", false},
		{"cancelled sibling", "failed", "cancelled", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := openStore(t)
			seed(t, pool, []model.VanadisBuild{paBuild("b1", "thread-1", tc.parent)},
				[]model.VanadisChunk{paChunk("c1", "b1", "pr", "aerial", "failed", 0, 0), paChunk("other", "b1", "pr", "aerial", tc.sibling, 1, 0)})
			_, _, _, err := st.AttachChunkPR(context.Background(), attachRequest("c1", "aerial"))
			if tc.wantConflict {
				assertStoreErr(t, err, ErrBuildConflict, false)
				rejected := loadChunk(t, pool, "c1")
				require.Equal(t, "failed", rejected.Status, "rejected attachment stored status")
				require.Equal(t, 0, rejected.PRNumber, "rejected attachment stored pr")
				return
			}
			require.NoError(t, err)
			stored := loadChunk(t, pool, "c1")
			require.Equal(t, "pr_opened", stored.Status, "stored status")
			require.Equal(t, 101, stored.PRNumber, "stored pr")
			require.Equal(t, "running", loadBuild(t, pool, "b1").Status, "parent status")
		})
	}
}

func initSelectionChunk(index, previous, ciCap int, status string) model.VanadisChunk {
	c := paChunk("selected", "b1", "pr", "aerial", status, index, previous)
	c.CIFailCount = ciCap
	if status == "deploy_failed" {
		c.Banner = "prior deploy failure"
		c.CompletedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		c.CIChecks = map[string]string{"build": "success"}
		c.RolloutState = &prwire.PRRolloutState{ExpectedJobs: []string{"web"}}
	}
	return c
}

func checkDeployFailedReset(t *testing.T, status, wantStatus string, previous int, got model.VanadisChunk) {
	t.Helper()
	if wantStatus != "pr_opened" || status != "deploy_failed" || previous == 101 {
		return
	}
	const msg = "deploy_failed re-attach did not clear prior state"
	require.Empty(t, got.Banner, msg)
	require.True(t, got.CompletedAt.IsZero(), "%s: completed_at=%v", msg, got.CompletedAt)
	require.Nil(t, got.RolloutState, msg)
	require.Empty(t, got.CIChecks, msg)
}

// Real rows drive selection, the recovery rule and the SQL status CASE;
// sabotage rows inject write and commit failures.
func TestAttachmentSelectionAndErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, parent, status, sibling, sabotage string
		previous, cap, index                    int
		wantErrIs                               error
		wantErr                                 bool
		wantStatus, wantParent                  string
	}{
		{name: "first", parent: "failed", status: "failed", wantStatus: "pr_opened", wantParent: "running"},
		{name: "middle", parent: "failed", status: "failed", index: 1, wantStatus: "pr_opened", wantParent: "running"},
		{name: "final", parent: "failed", status: "failed", index: 2, wantStatus: "pr_opened", wantParent: "running"},
		{name: "duplicate after failure", parent: "failed", status: "failed", previous: 101, wantStatus: "pr_opened", wantParent: "running"},
		{name: "cancelled chunk", parent: "running", status: "cancelled", wantErrIs: ErrBuildConflict},
		{name: "completed different PR", parent: "running", status: "completed", previous: 100, wantErrIs: ErrBuildConflict},
		{name: "completed matching PR", parent: "running", status: "completed", previous: 101, wantStatus: "completed", wantParent: "running"},
		{name: "merged matching PR", parent: "running", status: "merged", previous: 101, wantStatus: "merged", wantParent: "running"},
		{name: "merged different PR", parent: "running", status: "merged", previous: 100, wantErrIs: ErrBuildConflict},
		{name: "synced matching PR", parent: "running", status: "synced", previous: 101, wantStatus: "synced", wantParent: "running"},
		{name: "synced different PR", parent: "running", status: "synced", previous: 100, wantErrIs: ErrBuildConflict},
		{name: "deploying matching PR", parent: "running", status: "deploying", previous: 101, wantStatus: "deploying", wantParent: "running"},
		{name: "deploying different PR", parent: "running", status: "deploying", previous: 100, wantErrIs: ErrBuildConflict},
		{name: "deployed matching PR", parent: "running", status: "deployed", previous: 101, wantStatus: "deployed", wantParent: "running"},
		{name: "deployed different PR", parent: "running", status: "deployed", previous: 100, wantErrIs: ErrBuildConflict},
		{name: "deploy_failed matching PR", parent: "running", status: "deploy_failed", previous: 101, wantStatus: "deploy_failed", wantParent: "running"},
		{name: "deploy_failed different PR", parent: "running", status: "deploy_failed", previous: 100, wantStatus: "pr_opened", wantParent: "running"},
		{name: "duplicate at cap", parent: "failed", status: "failed", previous: 101, cap: 3, wantStatus: "failed", wantParent: "failed"},
		{name: "cancelled parent", parent: "cancelled", status: "failed", wantErrIs: ErrBuildConflict},
		{name: "completed parent", parent: "completed", status: "failed", wantErrIs: ErrBuildConflict},
		{name: "failed sibling", parent: "failed", status: "failed", sibling: "failed", wantStatus: "pr_opened", wantParent: "running"},
		{name: "cancelled sibling", parent: "failed", status: "failed", sibling: "cancelled", wantErrIs: ErrBuildConflict},
		{name: "chunk write failure", parent: "failed", status: "failed", sabotage: failStatement("vanadis_chunks", "UPDATE"), wantErr: true},
		{name: "parent write failure", parent: "failed", status: "failed", sabotage: failStatement("vanadis_builds", "UPDATE"), wantErr: true},
		{name: "commit failure", parent: "failed", status: "failed", sabotage: failCommit("vanadis_chunks", "UPDATE"), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunks := []model.VanadisChunk{
				paChunk("before", "b1", "pr", "other", "completed", 0, 0),
				paChunk("between", "b1", "pr", "other", "completed", 1, 0),
				paChunk("after", "b1", "pr", "other", "completed", 2, 0),
			}
			chunks[tc.index] = initSelectionChunk(tc.index, tc.previous, tc.cap, tc.status)
			if tc.sibling != "" {
				chunks[(tc.index+1)%3].Status = tc.sibling
			}
			st, pool := paFixture{builds: []model.VanadisBuild{paBuild("b1", "thread-1", tc.parent)}, chunks: chunks, sabotage: tc.sabotage}.open(t)
			b, c, th, err := st.AttachChunkPR(context.Background(), attachRequest("selected", "aerial"))
			if assertStoreErr(t, err, tc.wantErrIs, tc.wantErr) {
				failedChunk := loadChunk(t, pool, "selected")
				require.Equal(t, tc.status, failedChunk.Status, "failed attachment stored status")
				require.Equal(t, tc.previous, failedChunk.PRNumber, "failed attachment stored pr")
				require.Equal(t, tc.parent, loadBuild(t, pool, "b1").Status, "failed attachment parent")
				return
			}
			require.Equal(t, "b1", b, "attachment build")
			require.Equal(t, "selected", c, "attachment chunk")
			require.Equal(t, "thread-1", th, "attachment thread")
			gotChunk := loadChunk(t, pool, "selected")
			require.Equal(t, tc.wantStatus, gotChunk.Status, "stored status")
			require.Equal(t, 101, gotChunk.PRNumber, "stored pr")
			require.Equal(t, tc.wantParent, loadBuild(t, pool, "b1").Status, "parent status")
			checkDeployFailedReset(t, tc.status, tc.wantStatus, tc.previous, gotChunk)
		})
	}
}

func TestFirstWorkerFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, mode, status string
		previous, failures int
		reqPR              int
		want               bool
	}{
		{"eligible unattached", "pr", "failed", 0, 0, 0, true},
		{"already attached no req", "pr", "failed", 101, 0, 0, false},
		{"already attached matching req", "pr", "failed", 101, 0, 101, true},
		{"already attached mismatched req", "pr", "failed", 101, 0, 102, false},
		{"CI attempts", "pr", "failed", 0, 3, 0, false},
		{"action", "action", "failed", 0, 0, 0, false},
		{"running", "pr", "running", 0, 0, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := model.VanadisChunk{Mode: tc.mode, Status: tc.status, PRNumber: tc.previous, CIFailCount: tc.failures}
			var got bool
			if tc.reqPR > 0 {
				got = firstWorkerFailure(chunk, tc.reqPR)
			} else {
				got = firstWorkerFailure(chunk)
			}
			require.Equal(t, tc.want, got, "eligible")
		})
	}
}

type attachResult struct{ BuildID, ChunkID, ThreadID string }

func TestPostgresVanadisStore_AttachChunkPR(t *testing.T) {
	t.Parallel()
	running := func(id, thread string) []model.VanadisBuild {
		return []model.VanadisBuild{paBuild(id, thread, "running")}
	}
	prChunk := func(id, build, repo, status string, pr int) []model.VanadisChunk {
		return []model.VanadisChunk{paChunk(id, build, "pr", repo, status, 0, pr)}
	}
	actionChunk := func(id, build, repo, status string, pr int) []model.VanadisChunk {
		return []model.VanadisChunk{paChunk(id, build, "action", repo, status, 0, pr)}
	}
	existing := attachRequest("c1", "aerial")
	standalone := attachRequest("", "aerial")
	tests := []struct {
		name         string
		req          AttachChunkPRRequest
		db           paFixture
		wantErrIs    error
		wantErr      bool
		want         attachResult
		wantNewBuild bool
		// wantRepo, wantStatus describe the attached chunk stored afterwards.
		wantRepo, wantStatus string
	}{
		{name: "nil receiver", req: existing, db: paFixture{nilReceiver: true}, wantErr: true},
		{name: "nil db", req: existing, db: paFixture{nilDB: true}, wantErr: true},
		{name: "empty chunk id and zero pr number", req: AttachChunkPRRequest{Repo: "aerial"}, wantErrIs: ErrInvalidBuildInput},
		{name: "chunk not found", req: existing, wantErrIs: ErrChunkNotFound},
		{name: "mode query error", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "aerial", "running", 0), sabotage: `ALTER TABLE vanadis_chunks RENAME COLUMN mode TO mode_x;`}, wantErr: true},
		{name: "action chunk requires repo", req: attachRequest("c1", ""), db: paFixture{builds: running("b1", ""), chunks: actionChunk("c1", "b1", "", "running", 0)}, wantErrIs: ErrInvalidBuildInput},
		{name: "action blank repo", req: attachRequest("c1", " \t"), db: paFixture{builds: running("b1", ""), chunks: actionChunk("c1", "b1", "", "running", 0)}, wantErrIs: ErrInvalidBuildInput},
		{name: "negative pr number", req: AttachChunkPRRequest{ChunkID: "c1", PRNumber: -1}, wantErrIs: ErrInvalidBuildInput},
		{name: "mismatched repo", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "other", "running", 0)}, wantErrIs: ErrBuildConflict},
		{name: "cancelled chunk or build with repo conflicts", req: existing, db: paFixture{builds: []model.VanadisBuild{paBuild("b1", "", "cancelled")}, chunks: prChunk("c1", "b1", "aerial", "running", 0)}, wantErrIs: ErrBuildConflict},
		{name: "cancelled chunk or build without repo conflicts", req: attachRequest("c1", ""), db: paFixture{builds: []model.VanadisBuild{paBuild("b1", "", "cancelled")}, chunks: prChunk("c1", "b1", "aerial", "running", 0)}, wantErrIs: ErrBuildConflict},
		{
			name: "attaches pr chunk without repo", req: attachRequest("c-pr", ""), db: paFixture{builds: running("b-pr", "thread-pr"), chunks: prChunk("c-pr", "b-pr", "aerial", "running", 0)},
			want: attachResult{"b-pr", "c-pr", "thread-pr"}, wantRepo: "aerial", wantStatus: "pr_opened",
		},
		{
			name: "attaches pr chunk matching repo candidates", req: attachRequest("c-pr", "aerial"), db: paFixture{builds: running("b-pr", "thread-pr"), chunks: prChunk("c-pr", "b-pr", "example-org/aerial", "running", 0)},
			want: attachResult{"b-pr", "c-pr", "thread-pr"}, wantRepo: "example-org/aerial", wantStatus: "pr_opened",
		},
		{
			name: "attaches action chunk", req: attachRequest("c-act", "aerial"), db: paFixture{builds: running("b-action", "thread-action"), chunks: actionChunk("c-act", "b-action", "", "running", 0)},
			want: attachResult{"b-action", "c-act", "thread-action"}, wantRepo: "aerial", wantStatus: "pr_opened",
		},
		{
			name: "action chunk matches owner-qualified attached repo", req: attachRequest("c-act", "aerial"), db: paFixture{builds: running("b-action", "thread-action"), chunks: actionChunk("c-act", "b-action", "example-org/aerial", "ci_failed", 101)},
			want: attachResult{"b-action", "c-act", "thread-action"}, wantRepo: "aerial", wantStatus: "ci_failed",
		},
		{
			name: "reattaches new repair pr to deploy_failed pr chunk", req: attachRequest("c-df", "aerial"),
			db:   paFixture{builds: running("b-df", "thread-df"), chunks: prChunk("c-df", "b-df", "aerial", "deploy_failed", 50)},
			want: attachResult{"b-df", "c-df", "thread-df"}, wantRepo: "aerial", wantStatus: "pr_opened",
		},
		{
			name: "reattaches new repair pr to deploy_failed action chunk", req: attachRequest("c-act-df", "aerial"),
			db:   paFixture{builds: running("b-act-df", "thread-act-df"), chunks: actionChunk("c-act-df", "b-act-df", "aerial", "deploy_failed", 50)},
			want: attachResult{"b-act-df", "c-act-df", "thread-act-df"}, wantRepo: "aerial", wantStatus: "pr_opened",
		},
		{name: "action attachment terminal parent", req: existing, db: paFixture{builds: []model.VanadisBuild{paBuild("b1", "", "completed")}, chunks: actionChunk("c1", "b1", "", "running", 0)}, wantErrIs: ErrBuildConflict},
		{name: "action attachment mismatching repository", req: existing, db: paFixture{builds: running("b1", ""), chunks: actionChunk("c1", "b1", "other/repo", "pr_opened", 5)}, wantErrIs: ErrBuildConflict},
		{name: "action attachment unknown rejection", req: existing, db: paFixture{builds: running("b1", ""), chunks: actionChunk("c1", "b1", "", "running", 0), sabotage: paSkipChunkUpdatesSQL}, wantErr: true},
		{name: "pr transaction lookup failure", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "aerial", "running", 0), sabotage: `ALTER TABLE vanadis_chunks RENAME COLUMN build_id TO build_id_x;`}, wantErr: true},
		{name: "pr parent lock failure", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "aerial", "running", 0), sabotage: `ALTER TABLE vanadis_builds RENAME COLUMN quiet TO quiet_x;`}, wantErr: true},
		{name: "pr chunk removed after parent lock", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "aerial", "running", 0), sabotage: vanishChunkOnBuildReadSQL}, wantErrIs: ErrChunkNotFound},
		{name: "action chunk removed during attachment", req: existing, db: paFixture{builds: running("b1", ""), chunks: actionChunk("c1", "b1", "", "running", 0), sabotage: paDeleteOnUpdateSQL}, wantErrIs: ErrChunkNotFound},
		{name: "pr chunk lock failure", req: existing, db: paFixture{builds: running("b1", ""), chunks: prChunk("c1", "b1", "aerial", "running", 0), sabotage: `ALTER TABLE vanadis_chunks RENAME COLUMN banner TO banner_x;`}, wantErr: true},
		{name: "standalone requires repo", req: attachRequest("", ""), wantErrIs: ErrInvalidBuildInput},
		{name: "standalone begin error", req: standalone, db: paFixture{closed: true}, wantErr: true},
		{name: "standalone existing pr lookup error", req: standalone, db: paFixture{sabotage: `ALTER TABLE vanadis_builds RENAME COLUMN thread_id TO thread_x;`}, wantErr: true},
		{
			name: "standalone reuses existing pr chunk", req: standalone, db: paFixture{builds: running("b-existing", "thread-existing"), chunks: prChunk("c-existing", "b-existing", "example-org/aerial", "pr_opened", 101)},
			want: attachResult{"b-existing", "c-existing", "thread-existing"}, wantRepo: "example-org/aerial", wantStatus: "pr_opened",
		},
		{name: "standalone insert build error", req: standalone, db: paFixture{sabotage: failStatement("vanadis_builds", "INSERT")}, wantErr: true},
		{name: "standalone insert chunk error", req: standalone, db: paFixture{sabotage: failStatement("vanadis_chunks", "INSERT")}, wantErr: true},
		{name: "standalone commit error", req: standalone, db: paFixture{sabotage: failCommit("vanadis_builds", "INSERT")}, wantErr: true},
		{
			name: "standalone creates build in target thread", req: AttachChunkPRRequest{Repo: "aerial", PRNumber: 101, TargetID: "123456789012345678", Branch: "dependabot/npm_and_yarn/foo", Title: "Bump foo"},
			want: attachResult{ThreadID: "123456789012345678"}, wantNewBuild: true, wantRepo: "aerial", wantStatus: "pr_opened",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := tc.db.open(t)
			bID, cID, threadID, err := st.AttachChunkPR(context.Background(), tc.req)
			if assertStoreErr(t, err, tc.wantErrIs, tc.wantErr) {
				return
			}
			got := attachResult{bID, cID, threadID}
			if tc.wantNewBuild {
				assert.True(t, strings.HasPrefix(bID, "build-"), "AttachChunkPR minted build %q, want build-*", bID)
				assert.Equal(t, bID+"-chunk-1", cID, "AttachChunkPR minted chunk, want <build>-chunk-1")
				b := loadBuild(t, pool, bID)
				assert.Equal(t, tc.want.ThreadID, b.ThreadID, "stored standalone build ThreadID")
				assert.Equal(t, "Bump foo", b.Title, "stored standalone build Title")
				assert.Equal(t, "running", b.Status, "stored standalone build Status")
				got.BuildID, got.ChunkID = "", ""
			}
			assert.Equal(t, tc.want, got, "AttachChunkPR")
			c := loadChunk(t, pool, cID)
			assert.Equal(t, tc.wantRepo, c.Repo, "stored chunk repo")
			assert.Equal(t, tc.wantStatus, c.Status, "stored chunk status")
			assert.Equal(t, 101, c.PRNumber, "stored chunk pr")
		})
	}
}

// TestAttachPRTransaction drives the PR-mode transaction directly for the
// failures AttachChunkPR's mode probe would otherwise intercept.
func TestAttachPRTransaction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		db        paFixture
		wantErrIs error
		wantErr   bool
	}{
		{name: "begin error", db: paFixture{closed: true}, wantErr: true},
		{name: "chunk removed", wantErrIs: ErrChunkNotFound},
		{name: "parent missing", db: paFixture{sabotage: `ALTER TABLE vanadis_chunks DROP CONSTRAINT vanadis_chunks_build_id_fkey; INSERT INTO vanadis_chunks (id, build_id, chunk_index, title, instructions, repo) VALUES ('c1', 'gone', 0, 'T', 'I', 'aerial');`}, wantErrIs: ErrBuildNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := tc.db.store(t)
			_, _, _, err := st.attachPRTransaction(context.Background(), "c1", attachRequest("c1", "aerial"))
			assertStoreErr(t, err, tc.wantErrIs, tc.wantErr)
		})
	}
}

func TestAttachStandalonePR_RecordsOwner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		agent     string
		wantAgent string
	}{
		{name: "defaults to the default agent", wantAgent: "aerial"},
		{name: "caller owns the build", agent: "agent-alpha", wantAgent: "agent-alpha"},
		{name: "names are normalized", agent: " Agent-Beta ", wantAgent: "agent-beta"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := openStore(t)
			req := AttachChunkPRRequest{Repo: "aerial", PRNumber: 9, Agent: tc.agent}
			buildID, _, _, err := st.AttachChunkPR(context.Background(), req)
			require.NoError(t, err, "AttachChunkPR")
			assert.Equal(t, tc.wantAgent, loadBuild(t, pool, buildID).Agent, "stored agent")
		})
	}
}

type donorHydrationPRCase struct {
	name             string
	donorStatus      string
	donorBuildStatus string
	targetStatus     string
	targetPR         int
	targetParent     string
	donorBanner      string
	reqRepo          string
	targetRepo       string
	wantStatus       string
	wantBanner       string
	wantJobs         []string
	wantCompletedAt  bool
	wantParentStatus string
}

func initPRHydrationFixture(tc donorHydrationPRCase, stamp time.Time, donorCIChecks map[string]string, donorRollout *prwire.PRRolloutState) (paFixture, AttachChunkPRRequest) {
	dBuildStatus := strutil.FirstNonEmpty(tc.donorBuildStatus, "running")
	tParentStatus := strutil.FirstNonEmpty(tc.targetParent, "running")
	tRepo := tc.targetRepo
	if tRepo == "" {
		tRepo = "aerial"
	}
	donorBuild := paBuild("b-donor", "thread-donor", dBuildStatus)
	targetBuild := paBuild("b-target", "thread-target", tParentStatus)
	donorChunk := paChunk("c-donor", "b-donor", "pr", "aerial", tc.donorStatus, 0, 101)
	donorChunk.RolloutState = donorRollout
	donorChunk.CIChecks = donorCIChecks
	donorChunk.Banner = tc.donorBanner
	donorChunk.CompletedAt = stamp
	targetChunk := paChunk("c-target", "b-target", "pr", tRepo, tc.targetStatus, 0, tc.targetPR)
	if tc.targetPR != 0 && (tc.targetStatus == statusCompleted || tc.targetStatus == statusDeployed || tc.targetStatus == statusMerged || tc.targetStatus == "deploy_failed") {
		targetChunk.CompletedAt = stamp
	}
	reqRepo := "aerial"
	if tc.targetRepo != "" && tc.reqRepo == "" {
		reqRepo = ""
	} else if tc.reqRepo != "" {
		reqRepo = tc.reqRepo
	}
	fix := paFixture{
		builds: []model.VanadisBuild{donorBuild, targetBuild},
		chunks: []model.VanadisChunk{donorChunk, targetChunk},
	}
	req := AttachChunkPRRequest{ChunkID: "c-target", PRNumber: 101, Repo: reqRepo}
	return fix, req
}

func checkPRHydratedChunkFields(t *testing.T, got model.VanadisChunk, tc donorHydrationPRCase, donorCIChecks map[string]string) {
	t.Helper()
	assert.Equal(t, tc.wantStatus, got.Status, "status")
	assert.Equal(t, tc.wantBanner, got.Banner, "banner")
	assert.Equal(t, 101, got.PRNumber, "pr_number")
	if tc.wantJobs != nil {
		require.NotNil(t, got.RolloutState, "expected rollout_state")
		assert.Equal(t, tc.wantJobs, got.RolloutState.ExpectedJobs, "jobs")
		assert.Equal(t, donorCIChecks, got.CIChecks, "ci_checks")
	} else {
		assert.Empty(t, got.CIChecks, "expected empty ci_checks")
	}
	assert.Equal(t, tc.wantCompletedAt, !got.CompletedAt.IsZero(), "completed_at set, was %v", got.CompletedAt)
}

func checkHydratedBuild(t *testing.T, pool *pgxpool.Pool, wantStatus string) {
	t.Helper()
	if wantStatus == "" {
		return
	}
	gotBuild := loadBuild(t, pool, "b-target")
	assert.Equal(t, wantStatus, gotBuild.Status, "parent build status")
}

func donorHydrationPRCases() []donorHydrationPRCase {
	return []donorHydrationPRCase{
		{
			name:            "pr chunk adopts completed from completed donor",
			donorStatus:     "completed",
			targetStatus:    "running",
			wantStatus:      "completed",
			wantBanner:      "",
			wantJobs:        []string{"eri"},
			wantCompletedAt: true,
		},
		{
			name:            "pr chunk maps deployed donor to completed",
			donorStatus:     "deployed",
			targetStatus:    "running",
			wantStatus:      "completed",
			wantBanner:      "",
			wantJobs:        []string{"eri"},
			wantCompletedAt: true,
		},
		{
			name:            "pr chunk adopts merged from merged donor",
			donorStatus:     "merged",
			targetStatus:    "running",
			wantStatus:      "merged",
			wantBanner:      "",
			wantJobs:        []string{"eri"},
			wantCompletedAt: true,
		},
		{
			name:            "pr chunk adopts ci_failed and banner from donor",
			donorStatus:     "ci_failed",
			targetStatus:    "running",
			donorBanner:     "tests failed",
			wantStatus:      "ci_failed",
			wantBanner:      "tests failed",
			wantJobs:        []string{"eri"},
			wantCompletedAt: false,
		},
		{
			name:            "pr chunk adopts deploy_failed and banner from donor",
			donorStatus:     "deploy_failed",
			targetStatus:    "running",
			donorBanner:     "deploy failed",
			wantStatus:      "deploy_failed",
			wantBanner:      "deploy failed",
			wantJobs:        []string{"eri"},
			wantCompletedAt: true,
		},
		{
			name:            "pr chunk adopts conflict and banner from donor",
			donorStatus:     "conflict",
			targetStatus:    "running",
			donorBanner:     "merge conflict",
			wantStatus:      "conflict",
			wantBanner:      "merge conflict",
			wantJobs:        []string{"eri"},
			wantCompletedAt: false,
		},
		{
			name:            "pr_opened donor does not advance target chunk",
			donorStatus:     "pr_opened",
			targetStatus:    "running",
			wantStatus:      "pr_opened",
			wantBanner:      "",
			wantJobs:        nil,
			wantCompletedAt: false,
		},
		{
			name:             "cancelled donor build is ignored",
			donorStatus:      "completed",
			donorBuildStatus: "cancelled",
			targetStatus:     "running",
			wantStatus:       "pr_opened",
			wantBanner:       "",
			wantJobs:         nil,
			wantCompletedAt:  false,
		},
		{
			name:             "recovers failed worker and reopens parent build even with completed donor",
			donorStatus:      "completed",
			targetStatus:     "failed",
			targetParent:     "failed",
			wantStatus:       "completed",
			wantBanner:       "",
			wantJobs:         []string{"eri"},
			wantCompletedAt:  true,
			wantParentStatus: "running",
		},
		{
			name:            "empty req repo derives repo from pr chunk",
			donorStatus:     "completed",
			targetStatus:    "running",
			targetRepo:      "aerial",
			reqRepo:         "",
			wantStatus:      "completed",
			wantBanner:      "",
			wantJobs:        []string{"eri"},
			wantCompletedAt: true,
		},
		{
			name:            "completed target chunk does not regress when attached with merged donor",
			donorStatus:     "merged",
			targetStatus:    "completed",
			targetPR:        101,
			wantStatus:      "completed",
			wantBanner:      "",
			wantJobs:        nil,
			wantCompletedAt: true,
		},
	}
}

type donorHydrationActionCase struct {
	name               string
	donorStatus        string
	donorBanner        string
	emptyDonorEvidence bool
	targetStatus       string
	targetRepo         string
	targetPR           int
	wantStatus         string
	wantJobs           []string
	wantCIChecks       bool
	wantEmptyEvidence  bool
	wantCompletedAt    bool
}

func initActionHydrationFixture(tc donorHydrationActionCase, stamp time.Time, donorCIChecks map[string]string, donorRollout *prwire.PRRolloutState) (paFixture, AttachChunkPRRequest) {
	donorBuild := paBuild("b-donor", "thread-donor", "running")
	targetBuild := paBuild("b-target", "thread-target", "running")
	donorChunk := paChunk("c-donor", "b-donor", "pr", "aerial", tc.donorStatus, 0, 101)
	if !tc.emptyDonorEvidence {
		donorChunk.RolloutState = donorRollout
		donorChunk.CIChecks = donorCIChecks
	}
	donorChunk.Banner = tc.donorBanner
	donorChunk.CompletedAt = stamp
	targetChunk := paChunk("c-target", "b-target", "action", tc.targetRepo, tc.targetStatus, 0, tc.targetPR)
	if tc.targetPR != 0 && (tc.targetStatus == statusCompleted || tc.targetStatus == statusDeployed || tc.targetStatus == statusMerged || tc.targetStatus == "deploy_failed") {
		targetChunk.CompletedAt = stamp
		if tc.targetStatus == "deploy_failed" {
			targetChunk.Banner = "old deploy failure"
			targetChunk.RolloutState = &prwire.PRRolloutState{ExpectedJobs: []string{"old-job"}}
			targetChunk.CIChecks = map[string]string{"old-check": "failure"}
		}
	}
	fix := paFixture{
		builds: []model.VanadisBuild{donorBuild, targetBuild},
		chunks: []model.VanadisChunk{donorChunk, targetChunk},
	}
	req := AttachChunkPRRequest{ChunkID: "c-target", PRNumber: 101, Repo: "aerial"}
	return fix, req
}

func checkActionHydratedChunkFields(t *testing.T, got model.VanadisChunk, tc donorHydrationActionCase, donorCIChecks map[string]string) {
	t.Helper()
	assert.Equal(t, tc.wantStatus, got.Status, "status")
	assert.Empty(t, got.Banner, "banner")
	assert.Equal(t, 101, got.PRNumber, "pr_number")
	if tc.wantJobs != nil {
		require.NotNil(t, got.RolloutState, "expected rollout_state")
		assert.Equal(t, tc.wantJobs, got.RolloutState.ExpectedJobs, "jobs")
	}
	if tc.wantEmptyEvidence {
		assert.Nil(t, got.RolloutState, "expected nil rollout_state")
		assert.Empty(t, got.CIChecks, "expected empty ci_checks")
	}
	if tc.wantCIChecks {
		assert.Equal(t, donorCIChecks, got.CIChecks, "ci_checks")
	}
	assert.Equal(t, tc.wantCompletedAt, !got.CompletedAt.IsZero(), "completed_at set, was %v", got.CompletedAt)
}

func donorHydrationActionCases() []donorHydrationActionCase {
	return []donorHydrationActionCase{
		{
			name:            "action chunk with deployed donor stays in running and clears banner",
			donorStatus:     "deployed",
			targetStatus:    "running",
			donorBanner:     "ignore me",
			wantStatus:      "running",
			wantJobs:        []string{"eri"},
			wantCIChecks:    true,
			wantCompletedAt: false,
		},
		{
			name:            "action chunk in failed status with completed donor stays failed",
			donorStatus:     "completed",
			targetStatus:    "failed",
			wantStatus:      "failed",
			wantJobs:        []string{"eri"},
			wantCIChecks:    true,
			wantCompletedAt: false,
		},
		{
			name:            "action chunk already completed for same PR preserves completed with deployed donor",
			donorStatus:     "deployed",
			targetStatus:    "completed",
			targetRepo:      "aerial",
			targetPR:        101,
			wantStatus:      "completed",
			wantJobs:        nil,
			wantCIChecks:    false,
			wantCompletedAt: true,
		},
		{
			name:            "action chunk in deploy_failed with completed donor adopts pr_opened and clears completed_at",
			donorStatus:     "completed",
			targetStatus:    "deploy_failed",
			targetRepo:      "aerial",
			targetPR:        50,
			wantStatus:      "pr_opened",
			wantJobs:        []string{"eri"},
			wantCIChecks:    true,
			wantCompletedAt: false,
		},
		{
			name:               "action chunk in deploy_failed with empty-evidence completed donor clears stale evidence and completed_at",
			donorStatus:        "completed",
			emptyDonorEvidence: true,
			targetStatus:       "deploy_failed",
			targetRepo:         "aerial",
			targetPR:           50,
			wantStatus:         "pr_opened",
			wantJobs:           nil,
			wantCIChecks:       false,
			wantEmptyEvidence:  true,
			wantCompletedAt:    false,
		},
	}
}

func TestAttachPRToChunk_DonorHydrationPR(t *testing.T) {
	t.Parallel()
	stamp := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	donorCIChecks := map[string]string{"ci": "passed"}
	donorRollout := &prwire.PRRolloutState{ExpectedJobs: []string{"eri"}}
	for _, tc := range donorHydrationPRCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fix, req := initPRHydrationFixture(tc, stamp, donorCIChecks, donorRollout)
			st, pool := fix.open(t)
			bID, cID, thID, err := st.AttachChunkPR(context.Background(), req)
			require.NoError(t, err, "AttachChunkPR failed")
			require.Equal(t, "b-target", bID, "AttachChunkPR build")
			require.Equal(t, "c-target", cID, "AttachChunkPR chunk")
			require.Equal(t, "thread-target", thID, "AttachChunkPR thread")

			got := loadChunk(t, pool, "c-target")
			checkPRHydratedChunkFields(t, got, tc, donorCIChecks)
			checkHydratedBuild(t, pool, tc.wantParentStatus)
		})
	}
}

func TestAttachPRToChunk_DonorHydrationAction(t *testing.T) {
	t.Parallel()
	stamp := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	donorCIChecks := map[string]string{"ci": "passed"}
	donorRollout := &prwire.PRRolloutState{ExpectedJobs: []string{"eri"}}
	for _, tc := range donorHydrationActionCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fix, req := initActionHydrationFixture(tc, stamp, donorCIChecks, donorRollout)
			st, pool := fix.open(t)
			bID, cID, thID, err := st.AttachChunkPR(context.Background(), req)
			require.NoError(t, err, "AttachChunkPR failed")
			require.Equal(t, "b-target", bID, "AttachChunkPR build")
			require.Equal(t, "c-target", cID, "AttachChunkPR chunk")
			require.Equal(t, "thread-target", thID, "AttachChunkPR thread")

			got := loadChunk(t, pool, "c-target")
			checkActionHydratedChunkFields(t, got, tc, donorCIChecks)
		})
	}
}

func TestAttachStandalonePR_HandoffFields(t *testing.T) {
	t.Parallel()
	past := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	future := time.Now().UTC().Add(24 * time.Hour)

	tests := []struct {
		name           string
		req            AttachChunkPRRequest
		wantMsgID      string
		wantPrepSteps  []progresscard.Step
		wantExactStart time.Time
	}{
		{
			name: "persists valid snowflake StatusMessageID, sanitized PrepSteps, and past StartedAt",
			req: AttachChunkPRRequest{
				PRNumber:        201,
				Repo:            "aerial",
				TargetID:        "discord:1576669280727077000",
				StatusMessageID: "  1576669280727077027  ",
				PrepSteps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "  Inspect code "},
					{Label: ""},
					{Stage: progresscard.StageDone, Label: "  Run tests\n"},
				},
				StartedAt: past,
			},
			wantMsgID: "1576669280727077027",
			wantPrepSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Inspect code"},
				{Stage: progresscard.StageDone, Label: "Run tests"},
			},
			wantExactStart: past,
		},
		{
			name: "drops non-snowflake StatusMessageID and clamps future StartedAt",
			req: AttachChunkPRRequest{
				PRNumber:        202,
				Repo:            "aerial",
				TargetID:        "discord:1576669280727077000",
				StatusMessageID: "../channels/123",
				PrepSteps:       []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
				StartedAt:       future,
			},
			wantMsgID:     "",
			wantPrepSteps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := openStore(t)
			before := time.Now().UTC().Truncate(time.Microsecond)
			buildID, chunkID, threadID, err := st.AttachChunkPR(context.Background(), tc.req)
			after := time.Now().UTC()
			require.NoError(t, err, "AttachChunkPR failed")
			require.NotEmpty(t, buildID, "build id")
			require.NotEmpty(t, chunkID, "chunk id")
			require.Equal(t, "1576669280727077000", threadID, "thread id")
			bld, _, err := st.GetBuild(context.Background(), buildID)
			require.NoError(t, err, "GetBuild failed")
			require.Equal(t, tc.wantMsgID, bld.StatusMessageID, "StatusMessageID")
			require.Equal(t, tc.wantPrepSteps, bld.PrepSteps, "PrepSteps")
			if !tc.wantExactStart.IsZero() {
				require.True(t, bld.CreatedAt.Equal(tc.wantExactStart), "CreatedAt = %v, want %v", bld.CreatedAt, tc.wantExactStart)
			} else {
				require.WithinRange(t, bld.CreatedAt, before, after, "CreatedAt clamped")
			}
			_ = pool
		})
	}
}

func TestHasStandalonePR(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		fix      paFixture
		repo     string
		prNumber int
		want     bool
		wantErr  bool
	}{
		{name: "nil receiver errors", fix: paFixture{nilReceiver: true}, repo: "aerial", prNumber: 1, wantErr: true},
		{name: "nil db errors", fix: paFixture{nilDB: true}, repo: "aerial", prNumber: 1, wantErr: true},
		{name: "closed db errors", fix: paFixture{closed: true}, repo: "aerial", prNumber: 1, wantErr: true},
		{name: "blank repo returns false", fix: paFixture{}, repo: " ", prNumber: 1, want: false},
		{name: "non-positive pr returns false", fix: paFixture{}, repo: "aerial", prNumber: 0, want: false},
		{
			name:     "cancelled build with non-cancelled chunk returns true",
			fix:      paFixture{builds: []model.VanadisBuild{paBuild("b1", "th-1", "cancelled")}, chunks: []model.VanadisChunk{paChunk("c1", "b1", "pr", "aerial", "pr_opened", 0, 107)}},
			repo:     "aerial",
			prNumber: 107,
			want:     true,
		},
		{
			name:     "cancelled chunk in live build returns false",
			fix:      paFixture{builds: []model.VanadisBuild{paBuild("b1", "th-1", "running")}, chunks: []model.VanadisChunk{paChunk("c1", "b1", "pr", "aerial", "cancelled", 0, 108)}},
			repo:     "aerial",
			prNumber: 108,
			want:     false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := tc.fix.store(t)
			got, err := st.HasStandalonePR(context.Background(), tc.repo, tc.prNumber)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err, "unexpected error")
			require.Equal(t, tc.want, got, "HasStandalonePR")
		})
	}
}

func TestAttachChunkPR_DeployRemediationCounter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		chunks    []model.VanadisChunk
		req       AttachChunkPRRequest
		wantCount int
	}{
		{
			name: "pr chunk swap from deploy_failed initializes counter to 1",
			chunks: []model.VanadisChunk{
				{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", Status: "deploy_failed", PRNumber: 50, Title: "T", Instructions: "I", HeadSHA: "old-h", CIChecks: map[string]string{"ci": "passed"}},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 1,
		},
		{
			name: "pr chunk swap from deploy_failed increments existing counter",
			chunks: []model.VanadisChunk{
				{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", Status: "deploy_failed", PRNumber: 50, Title: "T", Instructions: "I", DeployRemediationCount: 2},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 3,
		},
		{
			name: "same pr reattach on deploy_failed does not increment counter",
			chunks: []model.VanadisChunk{
				{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", Status: "deploy_failed", PRNumber: 101, Title: "T", Instructions: "I", DeployRemediationCount: 2},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 2,
		},
		{
			name: "action chunk standard swap from deploy_failed increments counter",
			chunks: []model.VanadisChunk{
				{ID: "c1", BuildID: "b1", Mode: "action", Repo: "aerial", Status: "deploy_failed", PRNumber: 50, Title: "T", Instructions: "I", DeployRemediationCount: 1},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 2,
		},
		{
			name: "action chunk donor swap from deploy_failed preserves and increments counter",
			chunks: []model.VanadisChunk{
				{ID: "c-donor", BuildID: "b-donor", Mode: "pr", Repo: "aerial", Status: "completed", PRNumber: 101, Title: "D", Instructions: "I", CIChecks: map[string]string{"ci": "passed"}},
				{ID: "c1", BuildID: "b1", Mode: "action", Repo: "aerial", Status: "deploy_failed", PRNumber: 50, Title: "T", Instructions: "I", DeployRemediationCount: 2},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 3,
		},
		{
			name: "pr chunk donor hydration preserves existing counter when donor lacks one",
			chunks: []model.VanadisChunk{
				{ID: "c-donor", BuildID: "b-donor", Mode: "pr", Repo: "aerial", Status: "completed", PRNumber: 101, Title: "D", Instructions: "I", CIChecks: map[string]string{"ci": "passed"}},
				{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "aerial", Status: "pr_opened", PRNumber: 50, Title: "T", Instructions: "I", DeployRemediationCount: 2},
			},
			req:       AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial", PRNumber: 101},
			wantCount: 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := openStore(t)
			builds := []model.VanadisBuild{paBuild("b1", "thread-1", "running"), paBuild("b-donor", "thread-d", "running")}
			seed(t, pool, builds, tc.chunks)
			_, _, _, err := st.AttachChunkPR(context.Background(), tc.req)
			require.NoError(t, err, "AttachChunkPR")
			assert.Equal(t, tc.wantCount, loadChunk(t, pool, "c1").DeployRemediationCount, "DeployRemediationCount")
		})
	}
}

func TestAttachStandalonePR_SuppressCompletionWake(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		req      AttachChunkPRRequest
		wantFlag bool
	}{
		{
			name:     "renovate branch sets suppress_completion_wake",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 201, Branch: "renovate/go-mod", TargetID: "channel-dev"},
			wantFlag: true,
		},
		{
			name:     "renovate refs heads branch sets suppress_completion_wake",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 202, Branch: "refs/heads/renovate/go-mod", TargetID: "channel-dev"},
			wantFlag: true,
		},
		{
			name:     "dependabot branch sets suppress_completion_wake",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 203, Branch: "dependabot/go-mod", TargetID: "channel-dev"},
			wantFlag: true,
		},
		{
			name:     "dependabot refs heads branch sets suppress_completion_wake",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 204, Branch: "refs/heads/dependabot/npm_and_yarn/foo", TargetID: "channel-dev"},
			wantFlag: true,
		},
		{
			name:     "explicit request flag sets suppress_completion_wake on normal branch",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 205, Branch: "feat/normal", TargetID: "channel-dev", SuppressCompletionWake: true},
			wantFlag: true,
		},
		{
			name:     "normal branch defaults suppress_completion_wake to false",
			req:      AttachChunkPRRequest{Repo: "aerial", PRNumber: 206, Branch: "feat/normal", TargetID: "channel-dev"},
			wantFlag: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, pool := openStore(t)
			buildID, _, _, err := st.AttachChunkPR(context.Background(), tc.req)
			require.NoError(t, err, "AttachChunkPR")
			got := loadBuild(t, pool, buildID)
			assert.Equal(t, tc.wantFlag, got.SuppressCompletionWake, "SuppressCompletionWake")
			assert.Equal(t, tc.req.Quiet, got.Quiet, "Quiet")
		})
	}
}
