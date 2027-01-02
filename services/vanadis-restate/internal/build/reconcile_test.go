package build

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/eritest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/restatetest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

func TestBuildObject_ValidationFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		nilObject   bool
		nilStore    bool
		legacyURL   bool
		emptyKey    bool
		stateErr    bool
		launchedErr bool
		stepErr     bool
	}{
		{name: "nil object rejects reconcile and mutate", nilObject: true},
		{name: "missing store rejects reconcile and mutate", nilStore: true},
		{name: "legacy vanadis url without store rejects reconcile and mutate", nilStore: true, legacyURL: true},
		{name: "empty build id rejects reconcile and mutate", emptyKey: true},
		{name: "state read failure rejects reconcile and mutate", stateErr: true},
		{name: "launched read failure rejects reconcile and mutate", launchedErr: true},
		{name: "step execution failure rejects reconcile and mutate", stepErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilObject {
				var nilBO *BuildObject
				_, err := nilBO.Reconcile(nil, ReconcileBuildRequest{})
				assert.Error(t, err)
				_, err = nilBO.Mutate(nil, BuildMutationRequest{})
				assert.Error(t, err)
				return
			}
			url := ""
			if tc.legacyURL {
				url = "http://localhost:4025"
			}
			key := "b-validate"
			if tc.emptyKey {
				key = ""
			}
			rt := newFakeObjectRuntime(key)
			if tc.stateErr {
				rt.getStateErr = errors.New("cannot read state")
			}
			if tc.launchedErr {
				rt.getLaunchedErr = errors.New("cannot read launched")
			}
			if tc.stepErr {
				rt.runStepErr = errors.New("step execution error")
			}
			bo := NewBuildObject(url, nil)
			if !tc.nilStore {
				bo = bo.WithAuthority(seededStoreOnly(t, []model.VanadisBuild{{ID: "b-validate", Status: "running", ThreadID: "th-1"}}, nil), nil)
			}
			bo.runtimeFactory = func(_ restate.ObjectContext) objectRuntime { return rt }
			_, err := bo.Reconcile(nil, ReconcileBuildRequest{})
			assert.Error(t, err)
			if tc.emptyKey {
				var term restate.TerminalError
				require.ErrorAs(t, err, &term)
				assert.Equal(t, http.StatusBadRequest, int(term.Code()))
			}
			_, err = bo.Mutate(nil, BuildMutationRequest{})
			assert.Error(t, err)
			if tc.emptyKey {
				var term restate.TerminalError
				require.ErrorAs(t, err, &term)
				assert.Equal(t, http.StatusBadRequest, int(term.Code()))
			}
		})
	}
}

// ck is one chunk of build b1; deps become DependsOn. Pr chunks target
// aerial; action chunks without a PR carry no repo, as the schema requires.
func ck(id, status, mode string, pr int, deps ...string) model.VanadisChunk {
	repo := "aerial"
	if mode == "action" && pr == 0 {
		repo = ""
	}
	return model.VanadisChunk{ID: id, BuildID: "b1", Status: status, Repo: repo, Mode: mode, PRNumber: pr, DependsOn: deps}
}

// bld is tier-2 build b1 at status with a posted status widget.
func bld(status string) model.VanadisBuild {
	return model.VanadisBuild{ID: "b1", Title: "Build", Tier: 2, Status: status, ThreadID: "th-1", StatusMessageID: "msg-123"}
}

// objState is the object state holding build and chunks.
func objState(build model.VanadisBuild, chunks ...model.VanadisChunk) *model.BuildObjectState {
	return &model.BuildObjectState{Build: build, Chunks: chunks}
}

// launchedState is a running-build object state that already launched ids.
func launchedState(chunks []model.VanadisChunk, ids ...string) *model.BuildObjectState {
	state := objState(bld(statusRunning), chunks...)
	state.Launched = make(map[string]bool, len(ids))
	for _, id := range ids {
		state.Launched[id] = true
	}
	return state
}

// ciChunk is a pr chunk c1 with one lint check and the given rollout.
func ciChunk(status, lint string, pr int, rollout *prwire.PRRolloutState) model.VanadisChunk {
	c := ck("c1", status, "pr", pr)
	c.CIChecks, c.RolloutState = map[string]string{"lint": lint}, rollout
	return c
}

// widgetStatus maps the last card upsert's AccentColor back to build status, "" when none ran.
func widgetStatus(c *eritest.Client) string {
	if c.LastUpsertCard == nil {
		return ""
	}
	switch c.LastUpsertCard.AccentColor {
	case progresscard.ColorDone:
		return statusCompleted
	case progresscard.ColorError:
		return statusFailed
	case progresscard.ColorCancelled:
		return statusCancelled
	default:
		return statusRunning
	}
}

func cks(cs ...model.VanadisChunk) []model.VanadisChunk { return cs }

func TestExecuteObjectTransition_GuardsAndErrors(t *testing.T) {
	t.Parallel()

	pending := ck("c1", "pending", "pr", 0)

	tests := []struct {
		name        string
		build       model.VanadisBuild
		chunks      []model.VanadisChunk
		missing     bool
		closed      bool
		nilStore    bool
		mutation    *BuildMutationRequest
		dispatchErr error
		wantStatus  string
		wantErr     string
	}{
		{name: "dispatch error fails transition", build: bld("running"), chunks: cks(pending), dispatchErr: errors.New("dispatch failed"), wantErr: "dispatch failed"},
		{name: "build not found", missing: true, wantStatus: statusNotFound},
		{name: "store read failure", closed: true, wantErr: "closed pool"},
		{name: "reconcile without store", nilStore: true, wantErr: "store not configured"},
		{name: "mutate without store", nilStore: true, mutation: &BuildMutationRequest{Action: "chunk_merged", ChunkID: "c1"}, wantErr: "store not configured"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := reconcileStore(t, tc.build, tc.chunks, tc.missing, tc.closed)
			st := &faultStore{VanadisStore: raw}
			eri := &eritest.Client{DispatchErr: tc.dispatchErr}
			bo := NewBuildObject("", nil)
			if !tc.nilStore {
				bo = bo.WithAuthority(st, executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			}
			rt := newFakeObjectRuntime("b1")
			res, err := bo.executeObjectTransition(rt, "reconcile", tc.mutation)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "b1", res.BuildID)
			assert.Equal(t, tc.wantStatus, res.Status)
			assert.True(t, rt.cleared)
		})
	}
}

func TestExecuteObjectTransition(t *testing.T) {
	t.Parallel()

	rollout := &prwire.PRRolloutState{ExpectedJobs: []string{"eri"}}
	running, pending := ck("c1", "running", "pr", 0), ck("c1", "pending", "pr", 0)
	action := ck("c1", "running", "action", 0)
	syncedPrior := func(s string) *model.BuildObjectState {
		st := launchedState(cks(ciChunk(s, "passed", 0, rollout)), "c1")
		st.WidgetSynced = true
		return st
	}

	tests := []struct {
		name         string
		build        model.VanadisBuild
		chunks       []model.VanadisChunk
		mutation     *BuildMutationRequest
		prior        *model.BuildObjectState
		wantStatus   string
		wantChunks   []string
		wantCleared  bool
		wantLaunched map[string]bool
		wantReserved []string
		wantFailed   []string
		wantWidget   string
		wantStored   map[string]string
		wantBuildRow string
	}{
		{name: "pending chunk launches", build: bld("running"), chunks: cks(pending), prior: launchedState(nil, "c0"), wantStatus: "running", wantChunks: []string{"c1"}, wantReserved: []string{"c1"}, wantWidget: "running"},
		{name: "merged and completed clears state", build: bld("running"), chunks: cks(ck("c1", "completed", "pr", 0)), mutation: &BuildMutationRequest{Action: "chunk_merged", ChunkID: "c1"}, prior: launchedState(nil, "c0"), wantStatus: statusCompleted, wantCleared: true, wantWidget: statusCompleted},
		{name: "failed build keeps state and launched", build: bld(statusFailed), chunks: cks(ck("c1", statusFailed, "pr", 0)), prior: launchedState(nil, "c0"), wantStatus: statusFailed, wantLaunched: map[string]bool{"c0": true}},
		{name: "cancelled build clears state", build: bld(statusCancelled), chunks: cks(ck("c1", statusCancelled, "pr", 0)), wantStatus: statusCancelled, wantCleared: true},
		{name: "cancel mutation clears state", build: bld(statusCancelled), chunks: cks(running), mutation: &BuildMutationRequest{Action: "cancelled", Reason: "user requested"}, prior: objState(bld(statusCancelled), running), wantStatus: statusCancelled, wantCleared: true},
		{name: "completed build reports completed", build: bld(statusCompleted), chunks: cks(ck("c1", statusCompleted, "pr", 0)), wantStatus: statusCompleted, wantCleared: true},
		{name: "unchanged widget state skips sync", build: bld("running"), chunks: cks(ciChunk("running", "passed", 0, rollout)), prior: syncedPrior("running"), wantStatus: "running", wantStored: map[string]string{"c1": "running"}},
		{name: "unsynced prior with message id retries widget sync", build: bld("running"), chunks: cks(ciChunk("running", "passed", 0, rollout)), prior: launchedState(cks(ciChunk("running", "passed", 0, rollout)), "c1"), wantStatus: "running", wantWidget: "running", wantStored: map[string]string{"c1": "running"}},
		{name: "ci check change syncs widget", build: bld("running"), chunks: cks(ciChunk("pr_opened", "pending", 0, nil)), prior: syncedPrior("pr_opened"), wantStatus: "running", wantWidget: "running"},
		{name: "chunk status change syncs widget", build: bld("running"), chunks: cks(running), prior: syncedPrior("pending"), wantStatus: "running", wantWidget: "running"},
		{name: "pr number change syncs widget", build: bld("running"), chunks: cks(ck("c1", "pr_opened", "pr", 101)), prior: syncedPrior("pr_opened"), wantStatus: "running", wantWidget: "running"},
		{name: "running chunk in prior state", build: bld("running"), chunks: cks(running), prior: objState(bld("running"), running), wantStatus: "running", wantChunks: []string{"c1"}, wantReserved: []string{"c1"}, wantWidget: "running"},
		{name: "complete_chunk on action chunk", build: bld("running"), chunks: cks(action), mutation: &BuildMutationRequest{Action: "complete_chunk", ChunkID: "c1"}, prior: objState(bld("running"), action), wantStatus: "running", wantChunks: []string{"c1"}, wantReserved: []string{"c1"}, wantWidget: "running"},
		{name: "chunk_deploy_success", build: bld("running"), chunks: cks(running), mutation: &BuildMutationRequest{Action: "chunk_deploy_success", ChunkID: "c1"}, wantStatus: statusCompleted, wantCleared: true, wantWidget: statusCompleted, wantStored: map[string]string{"c1": statusCompleted}, wantBuildRow: statusCompleted},
		{name: "action_completed", build: bld("running"), chunks: cks(running), mutation: &BuildMutationRequest{Action: "action_completed", ChunkID: "c1"}, wantStatus: "running"},
		{name: "chunk_failed", build: bld("running"), chunks: cks(running), mutation: &BuildMutationRequest{Action: "chunk_failed", ChunkID: "c1", Reason: "boom"}, wantStatus: statusFailed, wantFailed: []string{"c1  boom"}, wantWidget: statusFailed},
		{name: "cancelled mutation on running build", build: bld("running"), chunks: cks(running), mutation: &BuildMutationRequest{Action: "cancelled", ChunkID: "c1", Reason: "stopped"}, wantStatus: statusCancelled, wantCleared: true, wantStored: map[string]string{"c1": "running"}, wantBuildRow: statusCancelled},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := reconcileStore(t, tc.build, tc.chunks, false, false)
			st := &faultStore{VanadisStore: raw}
			eri := &eritest.Client{}
			bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			rt := newFakeObjectRuntime("b1")
			rt.state = tc.prior
			res, err := bo.executeObjectTransition(rt, "reconcile", tc.mutation)
			require.NoError(t, err)
			assert.Equal(t, "b1", res.BuildID)
			assert.Equal(t, tc.wantStatus, res.Status)
			assert.Equal(t, tc.wantChunks, res.LaunchedChunks)
			assert.Equal(t, tc.wantCleared, rt.cleared)
			if tc.wantLaunched != nil {
				assert.Equal(t, tc.wantLaunched, rt.launched)
			}
			calls := st.snapshotCalls()
			assert.Equal(t, tc.wantReserved, pickCalls(calls, "ReserveChunkForLaunch", "", 0))
			assert.Equal(t, tc.wantFailed, pickCalls(calls, "FailChunk", " ", 0, 2, 1))
			assert.Equal(t, tc.wantWidget, widgetStatus(eri))
			if tc.wantStored != nil {
				assert.Equal(t, tc.wantStored, chunkStatuses(t, raw, "b1"))
			}
			if tc.wantBuildRow != "" {
				assert.Equal(t, tc.wantBuildRow, loadBuildBuild(t, raw, "b1").Status)
			}
		})
	}
}

func TestExecuteAuthoritativeTransition(t *testing.T) {
	t.Parallel()

	merged := &BuildMutationRequest{Action: "chunk_merged", ChunkID: "c1"}
	c1, c2 := ck("c1", "pending", "pr", 0), ck("c2", "pending", "pr", 0, "c1")
	c1Merged, c1Done, c2Done := ck("c1", "merged", "pr", 0), ck("c1", "completed", "pr", 0), ck("c2", "completed", "pr", 0, "c1")

	tests := []struct {
		name         string
		build        model.VanadisBuild
		chunks       []model.VanadisChunk
		missing      bool
		closed       bool
		nilStore     bool
		mutation     *BuildMutationRequest
		prior        map[string]bool
		wantStatus   string
		wantChunks   []string
		wantLaunched map[string]bool
		wantErr      string
		wantWidget   string
		wantStored   map[string]string
	}{
		{name: "pending chunk launches", build: bld("running"), chunks: cks(c1), prior: map[string]bool{"prior": true}, wantStatus: "running", wantChunks: []string{"c1"}, wantLaunched: map[string]bool{"prior": true, "c1": true}, wantWidget: "running", wantStored: map[string]string{"c1": "running"}},
		{name: "dependent waits for its dependency", build: bld("running"), chunks: cks(c1, c2), wantStatus: "running", wantChunks: []string{"c1"}, wantLaunched: map[string]bool{"c1": true}, wantWidget: "running", wantStored: map[string]string{"c1": "running", "c2": "pending"}},
		{name: "merge launches the dependent", build: bld("running"), chunks: cks(c1Merged, c2), mutation: merged, wantStatus: "running", wantChunks: []string{"c2"}, wantLaunched: map[string]bool{"c2": true}, wantWidget: "running", wantStored: map[string]string{"c1": "merged", "c2": "running"}},
		{name: "merged plus completed stays running", build: bld("running"), chunks: cks(c1Merged, c2Done), wantStatus: "running", wantLaunched: map[string]bool{}, wantWidget: "running"},
		{name: "all completed completes build", build: bld("running"), chunks: cks(c1Done, c2Done), wantStatus: statusCompleted, wantLaunched: map[string]bool{}, wantWidget: statusCompleted},
		{name: "failed chunk fails build", build: bld("running"), chunks: cks(ck("c1", "failed", "pr", 0)), wantStatus: statusFailed, wantLaunched: map[string]bool{}, wantWidget: statusFailed},
		{name: "running chunk without pr or launch is dispatched", build: bld("running"), chunks: cks(ck("c-run", "running", "pr", 0), ck("c-already", "running", "pr", 0), ck("c-pr", "running", "pr", 42)), prior: map[string]bool{"c-already": true}, wantStatus: "running", wantChunks: []string{"c-run"}, wantLaunched: map[string]bool{"c-already": true, "c-run": true}, wantWidget: "running"},
		{name: "terminal completed build is left alone", build: bld(statusCompleted), chunks: cks(ck("c1", statusCompleted, "pr", 0)), wantStatus: statusCompleted, wantLaunched: map[string]bool{}},
		{name: "terminal failed build is left alone", build: bld(statusFailed), chunks: cks(ck("c1", statusFailed, "pr", 0)), wantStatus: statusFailed, wantLaunched: map[string]bool{}},
		{name: "terminal cancelled build is left alone", build: bld(statusCancelled), chunks: cks(ck("c1", statusCancelled, "pr", 0)), wantStatus: statusCancelled, wantLaunched: map[string]bool{}},
		{name: "build not found", missing: true, wantStatus: statusNotFound},
		{name: "store read failure", closed: true, wantErr: "closed pool"},
		{name: "store not configured", nilStore: true, wantErr: "store not configured"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := reconcileStore(t, tc.build, tc.chunks, tc.missing, tc.closed)
			eri := &eritest.Client{}
			bo := NewBuildObject("", nil)
			if !tc.nilStore {
				bo = bo.WithAuthority(st, executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			}
			out, err := bo.executeAuthoritativeTransition(context.Background(), "b1", tc.mutation, nil, tc.prior, false)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantStatus, out.BuildStatus)
			assert.Equal(t, tc.wantChunks, out.LaunchedChunks)
			assert.Equal(t, tc.wantLaunched, out.LaunchedMap)
			assert.Equal(t, tc.wantWidget, widgetStatus(eri))
			if tc.wantStored != nil {
				assert.Equal(t, tc.wantStored, chunkStatuses(t, st, "b1"))
			}
		})
	}
}

// reconcileStore is a real store holding build and chunks, each chunk
// persisted at its slice position; missing leaves the database empty and
// closed returns a store whose pool is already closed.
func reconcileStore(t *testing.T, build model.VanadisBuild, chunks []model.VanadisChunk, missing, closed bool) *store.Store {
	t.Helper()
	if closed {
		return closedStore(t)
	}
	if missing {
		return openStoreOnly(t)
	}
	indexed := make([]model.VanadisChunk, len(chunks))
	for i, c := range chunks {
		c.ChunkIndex = i
		indexed[i] = c
	}
	return seededStoreOnly(t, []model.VanadisBuild{build}, indexed)
}

func TestCompactStateForStorage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state model.BuildObjectState
	}{
		{
			name: "clears shared context and prompt bulk fields",
			state: model.BuildObjectState{
				Build: model.VanadisBuild{
					ID:            "b1",
					Status:        "running",
					SharedContext: "large prompt context",
				},
				Chunks: []model.VanadisChunk{
					{
						ID:                 "c1",
						Status:             "pending",
						Instructions:       "do something",
						TargetFiles:        []string{"a.go", "b.go"},
						TargetSymbols:      []string{"Foo", "Bar"},
						AcceptanceCriteria: []string{"passes tests"},
						Title:              "Chunk 1",
						Mode:               "pr",
						Repo:               "aerial",
					},
				},
			},
		},
		{
			name: "handles empty chunks slice",
			state: model.BuildObjectState{
				Build: model.VanadisBuild{
					ID:            "b2",
					Status:        "completed",
					SharedContext: "something",
				},
				Chunks: nil,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			compacted := compactStateForStorage(tc.state)
			assert.Empty(t, compacted.Build.SharedContext)
			assert.Equal(t, tc.state.Build.ID, compacted.Build.ID)
			assert.Equal(t, tc.state.Build.Status, compacted.Build.Status)
			if tc.state.Chunks != nil {
				require.Len(t, compacted.Chunks, len(tc.state.Chunks))
				for i := range compacted.Chunks {
					assert.Empty(t, compacted.Chunks[i].Instructions)
					assert.Nil(t, compacted.Chunks[i].TargetFiles)
					assert.Nil(t, compacted.Chunks[i].TargetSymbols)
					assert.Nil(t, compacted.Chunks[i].AcceptanceCriteria)
					assert.Equal(t, tc.state.Chunks[i].ID, compacted.Chunks[i].ID)
					assert.Equal(t, tc.state.Chunks[i].Title, compacted.Chunks[i].Title)
					assert.Equal(t, tc.state.Chunks[i].Mode, compacted.Chunks[i].Mode)
					assert.Equal(t, tc.state.Chunks[i].Repo, compacted.Chunks[i].Repo)
				}
			} else {
				assert.Nil(t, compacted.Chunks)
			}
		})
	}
}

func openAuthorityHandlerObject(t *testing.T) *BuildObject {
	t.Helper()
	b1 := model.VanadisBuild{ID: "b-cov", Status: "running", ThreadID: "th-1"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b-cov", ChunkIndex: 0, Title: "C1", Status: "running", Mode: "action"}
	return authorityObject(t, seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1}))
}

func openAuthorityHandlerHarness(t *testing.T) (*BuildObject, *fakeObjectRuntime) {
	t.Helper()
	b1 := model.VanadisBuild{ID: "b-cov", Status: "running", ThreadID: "th-1"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b-cov", ChunkIndex: 0, Title: "C1", Status: "running", Mode: "action"}
	bo := authorityObject(t, seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1}))
	rt := newFakeObjectRuntime("b-cov")
	rt.SetState(model.BuildObjectState{Build: b1, Chunks: []model.VanadisChunk{c1}})
	return bo, rt
}

// authorityObject is a BuildObject over st with a stub eri and bus.
func authorityObject(t *testing.T, st store.VanadisStore) *BuildObject {
	t.Helper()
	exec := executor.NewExecutor(t.TempDir(), &mockEriClient{}, &mockBusExecutor{}, "token", "example-owner", nil)
	return NewBuildObject("", nil).WithAuthority(st, exec)
}

func TestBuildObject_AuthorityHandlerOperations(t *testing.T) {
	t.Parallel()
	bo := openAuthorityHandlerObject(t)
	ctx := makeObjectMockContext(t, "b-cov")

	// Smoke-cover each authority handler once; routes are reusable stubs.
	failResp, err := bo.FailChunk(ctx, model.FailChunkRequest{ChunkID: "c1", Reason: "chunk fail"})
	assert.NoError(t, err)
	assert.True(t, failResp.Failed)
	assert.Error(t, bo.RemoveChunk(ctx, RemoveChunkRequest{ChunkRef: "c1"}))
	attResp, err := bo.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", PRNumber: 101, Repo: "aerial"})
	assert.NoError(t, err)
	assert.Equal(t, "attached", attResp.Status)
	_, _ = bo.Cancel(ctx, CancelBuildRequest{Reason: "user cancel"})
	assert.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", Status: "failed", Error: "boom"}))
	assert.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "closed", Status: "closed"}))

	mutations := []struct {
		name    string
		action  string
		chunkID string
		reason  string
	}{
		{name: "chunk merged", action: "chunk_merged", chunkID: "c1", reason: "test"},
		{name: "chunk deploy success", action: "chunk_deploy_success", chunkID: "c1", reason: "test"},
		{name: "action completed", action: "action_completed", chunkID: "c1", reason: "test"},
		{name: "chunk failed", action: "chunk_failed", chunkID: "c1", reason: "test"},
		{name: "cancelled", action: "cancelled", chunkID: "c1", reason: "test"},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			boMut, rtMut := openAuthorityHandlerHarness(t)
			out, err := boMut.executeObjectTransition(rtMut, "mut-"+tc.action, &BuildMutationRequest{Action: tc.action, ChunkID: tc.chunkID, Reason: tc.reason})
			assert.NoError(t, err)
			assert.NotEmpty(t, out.Status)
		})
	}

	terminals := []struct {
		name        string
		buildID     string
		chunkStatus string
		wantStatus  string
	}{
		{name: "all completed completes build", buildID: "b-done", chunkStatus: "completed", wantStatus: statusCompleted},
		{name: "chunk failed fails build", buildID: "b-fail", chunkStatus: "failed", wantStatus: statusFailed},
	}
	for _, tc := range terminals {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bTerm := model.VanadisBuild{ID: tc.buildID, Status: "running", ThreadID: "th-1"}
			cTerm := model.VanadisChunk{ID: "c1", BuildID: tc.buildID, Status: tc.chunkStatus}
			st := seededStoreOnly(t, []model.VanadisBuild{bTerm}, []model.VanadisChunk{cTerm})
			termStatus, err := authorityObject(t, st).evaluateBuildTerminalStatus(context.Background(), &bTerm, []model.VanadisChunk{cTerm}, map[string]bool{}, false)
			assert.NoError(t, err)
			assert.Equal(t, tc.wantStatus, termStatus)
			stored, chunks := loadBuild(t, st, tc.buildID)
			require.Len(t, chunks, 1)
			assert.Equal(t, tc.wantStatus, stored.Status)
		})
	}
}

func TestBuildObject_ReconcileErrorHandling(t *testing.T) {
	t.Parallel()

	replays := []struct {
		name         string
		buildStatus  string
		action       string
		chunkID      string
		chunkMode    string
		chunkPR      int
		reason       string
		failNotify   bool
		wantErr      bool
		wantNotified bool
	}{
		{name: "completed action completion notifies", buildStatus: statusCompleted, action: "action_completed", chunkID: "c1", chunkMode: "action", reason: "test", wantNotified: true},
		{name: "completed action completion notify failure", buildStatus: statusCompleted, action: "action_completed", chunkID: "c1", chunkMode: "action", reason: "test", failNotify: true, wantErr: true},
		{name: "failed chunk failure leaves the wake to reconcile", buildStatus: statusFailed, action: "chunk_failed", chunkID: "c1", chunkMode: "pr", reason: "boom"},
		{name: "failed chunk failure ignores wake failures", buildStatus: statusFailed, action: "chunk_failed", chunkID: "c1", chunkMode: "pr", reason: "boom", failNotify: true},
	}
	for _, tc := range replays {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bo := openAuthorityHandlerObject(t)
			eri := &mockEriClient{}
			if tc.failNotify {
				eri.promptFn = func(context.Context, string, string) error { return errors.New("prompt fail") }
				eri.widgetFn = func(context.Context, executor.StatusWidgetRequest) (string, error) {
					return "", errors.New("widget fail")
				}
			}
			bo.executor = executor.NewExecutor(t.TempDir(), eri, &mockBusExecutor{}, "token", "example-owner", nil)
			build := &model.VanadisBuild{ID: "b-replay", Status: tc.buildStatus, ThreadID: "th-1"}
			chunks := []model.VanadisChunk{{ID: tc.chunkID, BuildID: "b-replay", Mode: tc.chunkMode, PRNumber: tc.chunkPR}}
			mutation := &BuildMutationRequest{Action: tc.action, ChunkID: tc.chunkID, Reason: tc.reason}
			notified, err := bo.replayTerminalMutationEffects(context.Background(), build, chunks, mutation, false)
			if tc.wantErr {
				assert.Error(t, err)
				assert.False(t, notified)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.wantNotified, notified)
		})
	}

	bMerge := model.VanadisBuild{ID: "b-merge", Status: "running", ThreadID: "th-1"}
	cMerge := model.VanadisChunk{ID: "c1", BuildID: "b-merge", Status: "open", Mode: "pr", Repo: "aerial"}
	stMerge := seededStoreOnly(t, []model.VanadisBuild{bMerge}, []model.VanadisChunk{cMerge})
	busErr := &pubsubtest.FaultBus{PublishErr: errors.New("pub fail")}
	boMerge := NewBuildObject("", nil).WithAuthority(stMerge, executor.NewExecutor(t.TempDir(), &mockEriClient{}, busErr, "token", "example-owner", nil))
	assert.NoError(t, boMerge.applyMutation(context.Background(), "b-merge", &BuildMutationRequest{Action: "chunk_merged", ChunkID: "c1"}))

	bBegin := model.VanadisBuild{ID: "b-begin", Status: "running", ThreadID: "th-1"}
	cBegin := model.VanadisChunk{ID: "c1", BuildID: "b-begin", Status: "running", Mode: "action"}
	stBegin, poolBegin := seededStore(t, []model.VanadisBuild{bBegin}, []model.VanadisChunk{cBegin})
	mustExec(t, poolBegin, failStatement("vanadis_chunks", "UPDATE"))
	boBegin := NewBuildObject("", nil).WithAuthority(stBegin, nil)
	assert.ErrorContains(t, boBegin.applyMutation(context.Background(), "b-begin", &BuildMutationRequest{Action: "action_completed", ChunkID: "c1"}), "sabotaged UPDATE on vanadis_chunks")
	assert.Equal(t, map[string]string{"c1": "running"}, chunkStatuses(t, stBegin, "b-begin"))

	bTerm := model.VanadisBuild{ID: "b-term", Status: "completed", ThreadID: "th-1"}
	stTerm := seededStoreOnly(t, []model.VanadisBuild{bTerm}, nil)
	boTerm := NewBuildObject("", nil).WithAuthority(stTerm, nil)
	outTerm, err := boTerm.executeAuthoritativeTransition(context.Background(), "b-term", nil, nil, nil, false)
	assert.NoError(t, err)
	assert.Equal(t, statusCompleted, outTerm.BuildStatus)

	skipStore := &fakeStore{
		builds:     []model.VanadisBuild{{ID: "b-skip", Status: "running", ThreadID: "th-1"}},
		chunks:     []model.VanadisChunk{{ID: "c1", BuildID: "b-skip"}},
		errs:       map[string]error{"GetBuild": errors.New("get build fail")},
		failFrom:   map[string]int{"GetBuild": 2},
		completion: &store.VanadisAdvancementResult{},
	}
	boSkip := NewBuildObject("", nil).WithAuthority(skipStore, nil)
	_, err = boSkip.executeAuthoritativeTransition(context.Background(), "b-skip", &BuildMutationRequest{Action: "action_completed", ChunkID: "c1"}, nil, nil, false)
	assert.Error(t, err)

	eriReplayFail := &mockEriClient{}
	eriReplayFail.promptFn = func(context.Context, string, string) error { return errors.New("prompt fail") }
	eriReplayFail.widgetFn = func(context.Context, executor.StatusWidgetRequest) (string, error) {
		return "", errors.New("widget fail")
	}
	replayStore := &fakeStore{
		builds:     []model.VanadisBuild{{ID: "b-replay-fail", Status: statusCompleted, ThreadID: "th-1"}},
		chunks:     []model.VanadisChunk{{ID: "c1", BuildID: "b-replay-fail", Mode: "action"}},
		completion: &store.VanadisAdvancementResult{CompletionAccepted: true},
	}
	boReplayFail := NewBuildObject("", nil).WithAuthority(replayStore,
		executor.NewExecutor(t.TempDir(), eriReplayFail, &mockBusExecutor{}, "token", "example-owner", nil))
	rtReplayFail := newFakeObjectRuntime("b-replay-fail")
	_, err = boReplayFail.executeObjectTransition(rtReplayFail, labelMutateBuild,
		&BuildMutationRequest{Action: "action_completed", ChunkID: "c1"})
	assert.Error(t, err)

	bDeadline := model.VanadisBuild{ID: "b-deadline", Status: "running", ThreadID: "th-1"}
	cDeadline := model.VanadisChunk{ID: "c1", BuildID: "b-deadline", Status: statusDeploying, Mode: "pr", Repo: "aerial", PRNumber: 1, MergeSHA: "sha"}
	stDeadline := seededStoreOnly(t, []model.VanadisBuild{bDeadline}, []model.VanadisChunk{cDeadline})
	eriDeadlineWidgetFail := &mockEriClient{}
	eriDeadlineWidgetFail.widgetFn = func(context.Context, executor.StatusWidgetRequest) (string, error) {
		return "", errors.New("widget fail")
	}
	boDeadline := NewBuildObject("", nil).WithAuthority(stDeadline,
		executor.NewExecutor(t.TempDir(), eriDeadlineWidgetFail, &mockBusExecutor{}, "token", "example-owner", nil))
	rtDeadline := &fakeObjectRuntime{key: "b-deadline", now: time.Now().UTC(), attemptsErr: errors.New("attempts read fail")}
	rtDeadline.SetState(model.BuildObjectState{Build: bDeadline, Chunks: []model.VanadisChunk{cDeadline}})
	_, err = boDeadline.executeObjectTransition(rtDeadline, "reconcile", nil)
	assert.Error(t, err)
}

func TestRunTransitionStep_NotifyOnceAcrossReplay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		failFirst      int
		wantCalls      int
		wantDeliveries int
	}{
		{name: "delivered once across retries", failFirst: 0, wantCalls: 1, wantDeliveries: 1},
		{name: "failed delivery retried then delivered once", failFirst: 1, wantCalls: 2, wantDeliveries: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := model.VanadisBuild{ID: "b1", ThreadID: "th-1", Title: "Build", Objective: "Obj", Status: "running"}
			st := seededStoreOnly(t, []model.VanadisBuild{b}, nil)
			widgetCalls, deliveries := 0, 0
			eri := &mockEriClient{}
			eri.widgetFn = func(context.Context, executor.StatusWidgetRequest) (string, error) {
				widgetCalls++
				if widgetCalls <= tc.failFirst {
					return "", errors.New("widget down")
				}
				deliveries++
				return "msg-1", nil
			}
			exec := executor.NewExecutor(t.TempDir(), eri, nil, "token", "example-owner", nil)
			bo := NewBuildObject("", nil).WithAuthority(st, exec)
			rt := &fakeObjectRuntime{key: "b1", journal: map[string]reconcileStepOutput{}, stepErrs: map[string]error{"reconcile": errors.New("boom")}}
			prior := &model.BuildObjectState{Build: b}
			for range 2 {
				_, err := bo.runTransitionStep(rt, "reconcile", "b1", nil, prior, nil)
				require.Error(t, err)
			}
			assert.Equal(t, tc.wantCalls, widgetCalls)
			assert.Equal(t, tc.wantDeliveries, deliveries)
			assert.Contains(t, rt.stepsRun, "notify-transition-error")
		})
	}
}

// wb is build b1 with the widget-relevant build fields.
func wb(msgID, status, title string, tier int, thread string) model.VanadisBuild {
	return model.VanadisBuild{ID: "b1", StatusMessageID: msgID, Status: status, Title: title, Tier: tier, ThreadID: thread}
}

// wc is the widget base chunk c1 with index, repo and title overridden.
func wc(index int, repo, title string) model.VanadisChunk {
	c := ck("c1", "running", "pr", 10)
	c.ChunkIndex, c.Repo, c.Title = index, repo, title
	return c
}

// withRollout is c carrying rollout.
func withRollout(c model.VanadisChunk, rollout *prwire.PRRolloutState) model.VanadisChunk {
	c.RolloutState = rollout
	return c
}

func withDeployRemediations(c model.VanadisChunk, count int) model.VanadisChunk {
	c.DeployRemediationCount = count
	return c
}

func withActiveStep(c model.VanadisChunk, step string) model.VanadisChunk {
	c.ActiveStep = step
	return c
}

func TestWidgetStateEqual(t *testing.T) {
	t.Parallel()

	rollout := func(job string) *prwire.PRRolloutState {
		return &prwire.PRRolloutState{ExpectedJobs: []string{job}, StartedJobs: []string{job}, DeployedJobs: []string{job}, JobStates: map[string]string{job: "deployed"}}
	}
	rolloutA := rollout("job-a")
	b, c := wb("msg-123", "running", "T", 2, "th-1"), wc(0, "aerial", "")
	syncedState := func(bld model.VanadisBuild, chunks ...model.VanadisChunk) *model.BuildObjectState {
		st := objState(bld, chunks...)
		st.WidgetSynced = true
		return st
	}
	base := syncedState(b, c)

	tests := []struct {
		name  string
		prior *model.BuildObjectState
		cur   *model.BuildObjectState
		want  bool
	}{
		{"nil prior", nil, base, false},
		{"unsynced prior with status message id", objState(b, c), base, false},
		{"status message id mismatch", base, syncedState(wb("other-msg", "running", "T", 2, "th-1"), c), false},
		{"status mismatch", base, syncedState(wb("msg-123", "failed", "T", 2, "th-1"), c), false},
		{"title mismatch", base, syncedState(wb("msg-123", "running", "Other", 2, "th-1"), c), false},
		{"tier mismatch", base, syncedState(wb("msg-123", "running", "T", 1, "th-1"), c), false},
		{"thread id mismatch", base, syncedState(wb("msg-123", "running", "T", 2, "th-2"), c), false},
		{"identical state", base, syncedState(b, c), true},
		{"chunk count mismatch", base, syncedState(b, c, c), false},
		{"chunk id mismatch", syncedState(b, ck("c-old", "running", "pr", 10)), base, false},
		{"chunk index mismatch", syncedState(b, wc(1, "aerial", "")), base, false},
		{"chunk mode mismatch", syncedState(b, ck("c1", "running", "action", 10)), base, false},
		{"chunk repo mismatch", syncedState(b, wc(0, "other", "")), base, false},
		{"chunk title mismatch", syncedState(b, wc(0, "aerial", "Other")), base, false},
		{"chunk status mismatch", syncedState(b, ck("c1", "pending", "pr", 10)), base, false},
		{"chunk pr number mismatch", syncedState(b, ck("c1", "running", "pr", 20)), base, false},
		{"chunk deploy remediation count mismatch", base, syncedState(b, withDeployRemediations(c, 1)), false},
		{"chunk active step mismatch", syncedState(b, ciChunk("pr_opened", "passed", 10, nil)), syncedState(b, ciChunk("pr_opened", "pending", 10, nil)), false},
		{"pending chunk enters worker slot wait", syncedState(b, ck("c1", "pending", "pr", 0)), syncedState(b, withActiveStep(ck("c1", "pending", "pr", 0), "Waiting for worker slot (6/6 busy)")), false},
		{"pending chunk exits worker slot wait", syncedState(b, withActiveStep(ck("c1", "pending", "pr", 0), "Waiting for worker slot (6/6 busy)")), syncedState(b, ck("c1", "pending", "pr", 0)), false},
		{"pending chunk steady worker slot wait", syncedState(b, withActiveStep(ck("c1", "pending", "pr", 0), "Waiting for worker slot (6/6 busy)")), syncedState(b, withActiveStep(ck("c1", "pending", "pr", 0), "Waiting for worker slot (6/6 busy)")), true},
		{"chunk rollout mismatch", syncedState(b, withRollout(c, rolloutA)), syncedState(b, withRollout(c, rollout("job-b"))), false},
		{"chunk rollout dropped", syncedState(b, withRollout(c, rolloutA)), base, false},
		{"same rollout pointer", syncedState(b, withRollout(c, rolloutA)), syncedState(b, withRollout(c, rolloutA)), true},
		{"equal rollout values", syncedState(b, withRollout(c, rolloutA)), syncedState(b, withRollout(c, rollout("job-a"))), true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, widgetStateEqual(tc.prior, tc.cur.Build, tc.cur.Chunks))
		})
	}
}

func TestLaunchEligibleChunks_WorkerSlotWait(t *testing.T) {
	t.Parallel()

	otherBuild := model.VanadisBuild{ID: "b-other", Status: "running", Agent: "aerial"}
	busyChunks := make([]model.VanadisChunk, 0, maxGlobalActiveWorkers)
	for i := range maxGlobalActiveWorkers {
		busyChunks = append(busyChunks, model.VanadisChunk{
			ID:         fmt.Sprintf("busy-%d", i),
			BuildID:    "b-other",
			ChunkIndex: i,
			Status:     "running",
			Mode:       "action",
		})
	}

	tests := []struct {
		name      string
		chunks    []model.VanadisChunk
		wantSteps map[string]string
	}{
		{
			name: "zero moving chunks marks only ready throttled chunk",
			chunks: []model.VanadisChunk{
				{ID: "c-ready", BuildID: "b-wait", ChunkIndex: 0, Status: "pending", Mode: "pr"},
				{ID: "c-blocked", BuildID: "b-wait", ChunkIndex: 1, Status: "pending", Mode: "pr", DependsOn: []string{"c-ready"}},
			},
			wantSteps: map[string]string{
				"c-ready":   "Waiting for worker slot (6/6 busy)",
				"c-blocked": "",
			},
		},
		{
			name: "running chunk suppresses worker slot wait and clears stale note",
			chunks: []model.VanadisChunk{
				{ID: "c-run", BuildID: "b-wait", ChunkIndex: 0, Status: "running", Mode: "pr", PRNumber: 12},
				{ID: "c-ready", BuildID: "b-wait", ChunkIndex: 1, Status: "pending", Mode: "pr", ActiveStep: "Waiting for worker slot (6/6 busy)"},
			},
			wantSteps: map[string]string{
				"c-run":   "",
				"c-ready": "",
			},
		},
		{
			name: "pr_opened chunk suppresses worker slot wait",
			chunks: []model.VanadisChunk{
				{ID: "c-open", BuildID: "b-wait", ChunkIndex: 0, Status: "pr_opened", Mode: "pr", PRNumber: 34},
				{ID: "c-ready", BuildID: "b-wait", ChunkIndex: 1, Status: "pending", Mode: "pr", ActiveStep: "Waiting for worker slot (6/6 busy)"},
			},
			wantSteps: map[string]string{
				"c-open":  "",
				"c-ready": "",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			waitBuild := model.VanadisBuild{ID: "b-wait", Status: "running", Agent: "aerial"}
			allChunks := append(slices.Clone(busyChunks), tc.chunks...)
			st := seededStoreOnly(t, []model.VanadisBuild{otherBuild, waitBuild}, allChunks)
			eri := &eritest.Client{}
			bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			chunks := slices.Clone(tc.chunks)
			launched, throttled, err := bo.launchEligibleChunks(context.Background(), waitBuild, chunks, map[string]bool{})
			require.NoError(t, err)
			assert.Empty(t, launched)
			assert.True(t, throttled)
			for _, c := range chunks {
				assert.Equal(t, tc.wantSteps[c.ID], c.ActiveStep, "chunk %s", c.ID)
			}
		})
	}
}

func TestBuildObject_EvaluateBuildTerminalStatus_SkipWidgetSync(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		skipSync  bool
		wantCalls int
	}{
		{name: "skip sync true skips widget call", skipSync: true, wantCalls: 0},
		{name: "skip sync false executes widget call", skipSync: false, wantCalls: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var widgetCalls atomic.Int32
			eri := &mockEriClient{
				widgetFn: func(ctx context.Context, req executor.StatusWidgetRequest) (string, error) {
					widgetCalls.Add(1)
					return "msg-123", nil
				},
			}
			exec := executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil)
			bo := NewBuildObject("", nil).WithAuthority(&fakeStore{}, exec)
			bld := model.VanadisBuild{ID: "b-test", Status: "running", StatusMessageID: "msg-123", ThreadID: "th-1"}
			chunks := []model.VanadisChunk{{ID: "c1", Status: "running"}}

			status, err := bo.evaluateBuildTerminalStatus(context.Background(), &bld, chunks, map[string]bool{}, tc.skipSync)
			require.NoError(t, err)
			assert.Equal(t, "running", status)
			assert.Equal(t, tc.wantCalls, int(widgetCalls.Load()))
		})
	}
}

func TestBuildObject_SinkWidget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilStore  bool
		nilExec   bool
		buildID   string
		agent     string
		widgetErr error
		wantMsgID string
		wantSunk  bool
		wantCode  restate.Code
		wantErr   string
	}{
		{
			name:     "nil store returns terminal 404",
			nilStore: true,
			buildID:  "b-missing",
			wantCode: http.StatusNotFound,
			wantErr:  "not found",
		},
		{
			name:     "missing build returns terminal 404",
			buildID:  "b-missing",
			wantCode: http.StatusNotFound,
			wantErr:  "not found",
		},
		{
			name:      "nil executor returns existing message id with sunk false",
			nilExec:   true,
			buildID:   "b-sink",
			wantMsgID: "msg-old",
			wantSunk:  false,
		},
		{
			name:      "success sinks card preserves objective banner and propagates agent",
			buildID:   "b-sink",
			agent:     "alpha",
			wantMsgID: "msg-sunk",
			wantSunk:  true,
		},
		{
			name:      "widget error returns non-409 terminal error",
			buildID:   "b-sink",
			widgetErr: errors.New("eri down"),
			wantCode:  http.StatusBadGateway,
			wantErr:   "eri down",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			mc.EXPECT().Key().Return(tc.buildID)

			var st store.VanadisStore
			if !tc.nilStore {
				b := model.VanadisBuild{
					ID:              "b-sink",
					Agent:           tc.agent,
					Title:           "Sink Build",
					Objective:       "Keep objective banner",
					Status:          statusRunning,
					ThreadID:        "th-1",
					StatusMessageID: "msg-old",
				}
				c := model.VanadisChunk{ID: "c1", BuildID: "b-sink", Mode: "pr", Repo: "aerial", Status: statusRunning}
				st = seededStoreOnly(t, []model.VanadisBuild{b}, []model.VanadisChunk{c})
			}

			eri := &eritest.Client{WidgetID: "msg-sunk", WidgetErr: tc.widgetErr}
			var exec *executor.Executor
			if !tc.nilExec {
				exec = executor.NewExecutor(t.TempDir(), eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil)
			}
			bo := NewBuildObject("", nil).WithAuthority(st, exec)

			if !tc.nilStore {
				var journalErr error
				switch {
				case tc.buildID == "b-missing":
					journalErr = store.ErrBuildNotFound
				case tc.widgetErr != nil:
					journalErr = fmt.Errorf("sink card to eri: %w", tc.widgetErr)
				}
				restatetest.ObserveJournalCallback(t, mc, journalErr, tc.wantCode)
			}

			got, err := bo.SinkWidget(restate.WithMockContext(mc), struct{}{})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				if tc.wantCode != 0 {
					var term restate.TerminalError
					require.ErrorAs(t, err, &term)
					assert.Equal(t, tc.wantCode, term.Code())
					assert.NotEqual(t, http.StatusConflict, int(term.Code()))
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, SinkWidgetResponse{BuildID: tc.buildID, MessageID: tc.wantMsgID, Sunk: tc.wantSunk}, got)
			if !tc.nilExec {
				assert.Equal(t, "build:b-sink", eri.LastSinkCardKey)
				assert.Nil(t, eri.LastUpsertCard)
				assert.Equal(t, tc.agent, ericlient.AgentFromContext(eri.LastWidgetCtx))
			}
		})
	}
}

func foreignActiveWorkers(id, agent string, n int) ([]model.VanadisBuild, []model.VanadisChunk) {
	builds := []model.VanadisBuild{{ID: id, Agent: agent, ThreadID: "th-other", Status: statusRunning}}
	chunks := make([]model.VanadisChunk, 0, n)
	for i := range n {
		chunks = append(chunks, model.VanadisChunk{
			ID: fmt.Sprintf("%s-c%d", id, i), BuildID: id, ChunkIndex: i,
			Mode: "pr", Repo: "aerial", Status: statusRunning,
		})
	}
	return builds, chunks
}

func TestExecuteObjectTransition_GlobalActiveWorkerCap(t *testing.T) {
	t.Parallel()
	capReconcile := []sentReconcile{{Delay: 30 * time.Second, Reason: "global active worker cap"}}
	twoPending := []model.VanadisChunk{
		{ID: "c1", BuildID: "b1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Status: statusPending},
		{ID: "c2", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Status: statusPending},
	}
	oneResuming := model.VanadisChunk{ID: "c-res", BuildID: "b1", ChunkIndex: 0, Mode: "action", Status: statusRunning, StallNudges: 1}

	tests := []struct {
		name           string
		buildAgent     string
		foreignAgent   string
		foreignWorkers int
		localCap       int
		globalCap      int
		ownChunks      []model.VanadisChunk
		countErr       error
		wantLaunched   []string
		wantDelayed    []sentReconcile
	}{
		{name: "global cap throttles remaining ready chunks and schedules delayed reconcile", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 5, ownChunks: twoPending, wantLaunched: []string{"c1"}, wantDelayed: capReconcile},
		{name: "global cap already full launches nothing and schedules delayed reconcile", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 6, ownChunks: twoPending[:1], wantDelayed: capReconcile},
		{name: "per-agent isolation ignores sibling agent workers", buildAgent: "alpha", foreignAgent: "aerial", foreignWorkers: 6, ownChunks: twoPending, wantLaunched: []string{"c1", "c2"}},
		{name: "resuming chunk bypasses full global cap without throttling itself", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 6, ownChunks: []model.VanadisChunk{oneResuming}, wantLaunched: []string{"c-res"}},
		{
			name: "resuming chunk launches while pending sibling is throttled by global cap", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 6,
			ownChunks:    []model.VanadisChunk{oneResuming, {ID: "c-pend", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Status: statusPending}},
			wantLaunched: []string{"c-res"}, wantDelayed: capReconcile,
		},
		{
			name: "local cap skips pending chunk without setting global throttle reconcile", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 6, localCap: 1,
			ownChunks: []model.VanadisChunk{
				{ID: "c-run", BuildID: "b1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Status: statusRunning, PRNumber: 12},
				{ID: "c-pend", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Status: statusPending},
			},
		},
		{name: "store count error falls back to local active worker count", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 6, countErr: errors.New("db hiccup"), ownChunks: twoPending, wantLaunched: []string{"c1", "c2"}},
		{
			name: "store count error excludes open and deploying pr chunks from worker fallback", buildAgent: "aerial", countErr: errors.New("db hiccup"), globalCap: 3,
			ownChunks: []model.VanadisChunk{
				{ID: "c-open", BuildID: "b1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Status: "open", PRNumber: 11},
				{ID: "c-opened", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Status: statusPROpened, PRNumber: 12},
				{ID: "c-deploy", BuildID: "b1", ChunkIndex: 2, Mode: "pr", Repo: "aerial", Status: statusDeploying, PRNumber: 13},
				{ID: "c-run-pr", BuildID: "b1", ChunkIndex: 3, Mode: "pr", Repo: "aerial", Status: statusRunning, PRNumber: 14},
				{ID: "c-pend", BuildID: "b1", ChunkIndex: 4, Mode: "pr", Repo: "aerial", Status: statusPending},
			},
			wantLaunched: []string{"c-pend"},
		},
		{
			name: "store count error throttles when local active workers meet global cap", buildAgent: "aerial", countErr: errors.New("db hiccup"), globalCap: 2,
			ownChunks: []model.VanadisChunk{
				{ID: "c-pr-worker", BuildID: "b1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Status: "coding"},
				{ID: "c-act-worker", BuildID: "b1", ChunkIndex: 1, Mode: "action", Status: statusRunning, PRNumber: 15},
				{ID: "c-pend", BuildID: "b1", ChunkIndex: 2, Mode: "pr", Repo: "aerial", Status: statusPending},
			},
			wantDelayed: capReconcile,
		},
		{name: "custom global cap fn enforces valid limit", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 1, globalCap: 2, ownChunks: twoPending, wantLaunched: []string{"c1"}, wantDelayed: capReconcile},
		{name: "invalid global cap fn falls back to default 6", buildAgent: "aerial", foreignAgent: "aerial", foreignWorkers: 5, globalCap: 99, ownChunks: twoPending, wantLaunched: []string{"c1"}, wantDelayed: capReconcile},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			builds := []model.VanadisBuild{{ID: "b1", Agent: tc.buildAgent, Title: "Build", Tier: 2, Status: statusRunning, ThreadID: "th-1"}}
			chunks := append([]model.VanadisChunk(nil), tc.ownChunks...)
			if tc.foreignWorkers > 0 {
				fb, fc := foreignActiveWorkers("b-foreign", tc.foreignAgent, tc.foreignWorkers)
				builds = append(builds, fb...)
				chunks = append(chunks, fc...)
			}
			st := &fakeStore{builds: builds, chunks: chunks}
			if tc.countErr != nil {
				st.errs = map[string]error{"CountGlobalActiveWorkers": tc.countErr}
			}
			bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor(t.TempDir(), &eritest.Client{}, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			if tc.localCap != 0 {
				capVal := tc.localCap
				bo.MaxActiveChunksFn = func() int { return capVal }
			}
			if tc.globalCap != 0 {
				capVal := tc.globalCap
				bo.MaxGlobalActiveWorkersFn = func() int { return capVal }
			}
			rt := newFakeObjectRuntime("b1")
			res, err := bo.executeObjectTransition(rt, "reconcile", nil)
			require.NoError(t, err)
			assert.Equal(t, statusRunning, res.Status)
			assert.Equal(t, tc.wantLaunched, res.LaunchedChunks)
			assert.Equal(t, tc.wantDelayed, rt.reconcilesDelayed)
		})
	}
}
