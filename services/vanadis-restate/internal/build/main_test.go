package build

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/deploygate"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/restatetest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
	"github.com/azylman/aerial/services/vanadis-restate/internal/widget"
)

// fakeObjectRuntime is the one in-memory objectRuntime and deploygate.Runtime
// for build tests. Zero-valued configuration fields run every step inline.
// Wrap it as struct{ objectRuntime }{rt} to hide the deployment surface.
type fakeObjectRuntime struct {
	key                string
	launched           map[string]bool
	state              *model.BuildObjectState
	getStateErr        error
	getLaunchedErr     error
	runStepErr         error
	stepsRun           []string
	cleared            bool
	reconcileScheduled bool
	reconcilesDelayed  []sentReconcile
	reconcilesSent     []sentCrossBuildDeploySuccess
	prCheckRerunsSent  []sentPRCheckRerun

	// stepErrs fails the named steps on every call without running them.
	stepErrs map[string]error
	// failOnce fails the named step once before it runs.
	failOnce map[string]error
	// lostAcks runs the named step, then reports this error once instead of
	// journaling its result.
	lostAcks map[string]error
	// retryFailedSteps reruns a failed step once inside the same call.
	retryFailedSteps bool
	// journal, when non-nil, memoizes successful step outputs by name and
	// replays them instead of rerunning the step.
	journal map[string]reconcileStepOutput
	// terminalJournal memoizes terminal step errors while journal is enabled.
	terminalJournal map[string]error

	now         time.Time
	attempts    map[string]deploygate.Attempt
	attemptsErr error
	scheduled   []deploygate.DeploymentDeadlineRequest
}

// sentReconcile records one delayed Reconcile self-send.
type sentReconcile struct {
	Delay  time.Duration
	Reason string
}

// sentCrossBuildDeploySuccess records one cross-build Mutate(chunk_deploy_success) send.
type sentCrossBuildDeploySuccess struct {
	Service string
	BuildID string
	ChunkID string
}

// sentPRCheckRerun records one PRObject.HandleCheckRerunRequested send.
type sentPRCheckRerun struct {
	Repo     string
	PRNumber int
}

func newFakeObjectRuntime(key string) *fakeObjectRuntime {
	return &fakeObjectRuntime{
		key: key,
	}
}

func (f *fakeObjectRuntime) Key() string {
	return f.key
}

func (f *fakeObjectRuntime) GetLaunched() (map[string]bool, error) {
	if f.getLaunchedErr != nil {
		return nil, f.getLaunchedErr
	}
	if f.launched == nil {
		return nil, nil
	}
	cp := make(map[string]bool, len(f.launched))
	maps.Copy(cp, f.launched)
	return cp, nil
}

func (f *fakeObjectRuntime) SetLaunched(launched map[string]bool) {
	f.launched = make(map[string]bool, len(launched))
	maps.Copy(f.launched, launched)
}

func (f *fakeObjectRuntime) GetState() (*model.BuildObjectState, error) {
	if f.getStateErr != nil {
		return nil, f.getStateErr
	}
	if f.state == nil {
		return nil, nil
	}
	cp := *f.state
	if f.state.Launched != nil {
		cp.Launched = make(map[string]bool, len(f.state.Launched))
		maps.Copy(cp.Launched, f.state.Launched)
	}
	if f.state.Chunks != nil {
		cp.Chunks = make([]model.VanadisChunk, len(f.state.Chunks))
		copy(cp.Chunks, f.state.Chunks)
	}
	return &cp, nil
}

func (f *fakeObjectRuntime) SetState(state model.BuildObjectState) {
	cp := state
	if state.Launched != nil {
		cp.Launched = make(map[string]bool, len(state.Launched))
		maps.Copy(cp.Launched, state.Launched)
	}
	if state.Chunks != nil {
		cp.Chunks = make([]model.VanadisChunk, len(state.Chunks))
		copy(cp.Chunks, state.Chunks)
	}
	f.state = &cp
}

func (f *fakeObjectRuntime) ClearState() {
	f.cleared = true
	f.launched = make(map[string]bool)
	f.state = nil
}

func (f *fakeObjectRuntime) RunReconcileStep(name string, fn func(ctx context.Context) (reconcileStepOutput, error)) (reconcileStepOutput, error) {
	f.stepsRun = append(f.stepsRun, name)
	if err := f.terminalJournal[name]; err != nil {
		return reconcileStepOutput{}, err
	}
	if out, ok := f.journal[name]; ok {
		return out, nil
	}
	if f.runStepErr != nil {
		return reconcileStepOutput{}, f.runStepErr
	}
	if err := f.stepErrs[name]; err != nil {
		return reconcileStepOutput{}, err
	}
	if err := f.failOnce[name]; err != nil {
		delete(f.failOnce, name)
		return reconcileStepOutput{}, err
	}
	out, err := fn(context.Background())
	if err != nil && f.retryFailedSteps {
		out, err = fn(context.Background())
	}
	if err != nil {
		if f.journal != nil && restate.IsTerminalError(err) {
			if f.terminalJournal == nil {
				f.terminalJournal = map[string]error{}
			}
			f.terminalJournal[name] = err
		}
		return out, err
	}
	if err := f.lostAcks[name]; err != nil {
		delete(f.lostAcks, name)
		return reconcileStepOutput{}, err
	}
	if f.journal != nil {
		f.journal[name] = out
	}
	return out, nil
}

func (f *fakeObjectRuntime) GetAttempts() (map[string]deploygate.Attempt, error) {
	if f.attemptsErr != nil {
		return nil, f.attemptsErr
	}
	return f.attempts, nil
}

func (f *fakeObjectRuntime) SetAttempts(a map[string]deploygate.Attempt) { f.attempts = a }

func (f *fakeObjectRuntime) Now() (time.Time, error) { return f.now, nil }

func (f *fakeObjectRuntime) ScheduleDeadline(req deploygate.DeploymentDeadlineRequest, _ time.Duration) {
	f.scheduled = append(f.scheduled, req)
}

func (f *fakeObjectRuntime) RunStep(name string, fn func(ctx context.Context) (deploygate.StepOutput, error)) (deploygate.StepOutput, error) {
	return f.RunReconcileStep(name, fn)
}

func TestBuildObject_ReflectionAndInterface(t *testing.T) {
	t.Parallel()
	bo := NewBuildObject("http://vanadis:4025", nil)

	require.NotPanics(t, func() {
		def := restate.Reflect(bo)
		require.NotNil(t, def)
	})
}

func makeObjectMockContext(t *testing.T, key string) restate.ObjectContext {
	t.Helper()
	mc := mocks.NewMockContext(t)
	mc.EXPECT().Value(mock.Anything).Return(nil).Maybe() // slog handlers look up the span context.
	mc.EXPECT().Key().Return(key).Maybe()
	mc.EXPECT().Request().Return(&restate.Request{ID: "inv-test"}).Maybe()
	mc.EXPECT().Get("state", mock.Anything).Return(false, nil).Maybe()
	mc.EXPECT().Get("launched", mock.Anything).Return(false, nil).Maybe()
	mc.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(restatetest.RunMockRunContext).Maybe()
	mc.EXPECT().Set("state", mock.Anything, mock.Anything).Return().Maybe()
	mc.EXPECT().Set("launched", mock.Anything, mock.Anything).Return().Maybe()
	mc.EXPECT().ClearAll().Return().Maybe()
	mClient := mocks.NewMockClient(t)
	mInv := mocks.NewMockInvocation(t)
	mc.EXPECT().Object(mock.Anything, mock.Anything, mock.Anything).Return(mClient).Maybe()
	mClient.EXPECT().Send(mock.Anything).Return(mInv).Maybe()
	mClient.EXPECT().Send(mock.Anything, mock.Anything).Return(mInv).Maybe()
	return restate.WithMockContext(mc)
}

func TestBuildObject_AuthoritativeHandlers(t *testing.T) {
	t.Parallel()
	eri := &mockEriClient{}
	bus := pubsubtest.NewMemoryBus()
	exec := executor.NewExecutor("", eri, bus, "test-token", "example-owner", nil)
	st := openStoreOnly(t)

	bo := NewBuildObject("", nil).WithAuthority(st, exec)

	// 1. Create validation failure
	ctx := makeObjectMockContext(t, "b1")
	_, err := bo.Create(ctx, CreateBuildRequest{})
	assert.Error(t, err)

	// 2. Create success
	createReq := CreateBuildRequest{
		ID:        "b1",
		ThreadID:  "th-1",
		Objective: "Test build",
		Chunks: []store.CreateChunkInput{
			{ID: "c1", Title: "Chunk 1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
			{ID: "c2", Title: "Chunk 2", Repo: "aerial", Instructions: "Do 2", DependsOn: []string{"c1"}, TargetFiles: []string{"pkg/b.go"}},
		},
	}
	bld, err := bo.Create(ctx, createReq)
	assert.NoError(t, err)
	assert.Equal(t, "b1", bld.ID)

	// 3. UpdateBuild
	upReq := store.UpdateBuildRequest{Title: "New Title", Objective: "New Obj"}
	bldUp, err := bo.UpdateBuild(ctx, upReq)
	assert.NoError(t, err)
	assert.Equal(t, "b1", bldUp.ID)

	// 4. UpdateChunk: Create launched c1, so edit the still-pending dependent.
	cUp, err := bo.UpdateChunk(ctx, store.UpdateChunkRequest{ChunkRef: "c2", Title: "Updated Title"})
	assert.NoError(t, err)
	assert.Equal(t, "b1-c2", cUp.ID)

	// 5. AppendChunks
	appReq := AppendChunksRequest{Chunks: []store.CreateChunkInput{{Title: "Chunk 3", Repo: "aerial", Instructions: "Do 3", DependsOn: []string{"c2"}, TargetFiles: []string{"pkg/c.go"}}}}
	appended, err := bo.AppendChunks(ctx, appReq)
	require.NoError(t, err)
	require.Len(t, appended, 1)
	assert.Equal(t, "b1-chunk-3", appended[0].ID)
	assert.Equal(t, []string{"b1-c1", "b1-c2", "b1-chunk-3"}, slices.Sorted(maps.Keys(chunkStatuses(t, st, "b1"))))

	// 6. AttachPR
	attReq := store.AttachChunkPRRequest{ChunkID: "b1-c1", PRNumber: 101, Repo: "aerial"}
	attResp, err := bo.AttachPR(ctx, attReq)
	assert.NoError(t, err)
	assert.Equal(t, "attached", attResp.Status)

	// 7. FailChunk
	failReq := model.FailChunkRequest{ChunkID: "b1-c1", Reason: "unrecoverable error"}
	failResp, err := bo.FailChunk(ctx, failReq)
	assert.NoError(t, err)
	assert.Equal(t, "b1-c1", failResp.ChunkID)

	// 8. RemoveChunk: only pending chunks are removable, so drop the appended one.
	remErr := bo.RemoveChunk(ctx, RemoveChunkRequest{ChunkRef: appended[0].ID})
	assert.NoError(t, remErr)
	assert.Equal(t, map[string]string{"b1-c1": "failed", "b1-c2": "pending"}, chunkStatuses(t, st, "b1"))
	stored, chunks := loadBuild(t, st, "b1")
	assert.Equal(t, "New Title", stored.Title)
	assert.Equal(t, "New Obj", stored.Objective)
	assert.Equal(t, "Updated Title", chunks[1].Title)
	assert.Equal(t, 101, chunks[0].PRNumber)

	// 9. OnPREvent
	assert.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "check_failed", CheckName: "lint", CheckURL: "https://github.com/...", Details: "failure", RolloutState: &prwire.PRRolloutState{ExpectedJobs: []string{"eri"}}}))
	assert.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "conflict"}))
	assert.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "merged"}))
	assert.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "closed", Status: "closed"}))

	// 10. OnDispatchOutcome
	assert.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{VanadisChunkID: "b1-c1", Status: "completed"}))
	assert.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{VanadisChunkID: "b1-c1", Status: "failed", Error: "crashed"}))
	assert.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{}))

	boNil := NewBuildObject("", nil)
	assert.NoError(t, boNil.OnPREvent(ctx, prwire.PRLifecycleEvent{}))
	assert.NoError(t, boNil.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{}))

	// 11. Cancel
	canBld, err := bo.Cancel(ctx, CancelBuildRequest{Reason: "user cancelled"})
	assert.NoError(t, err)
	assert.Equal(t, "b1", canBld.ID)
	stored, chunks = loadBuild(t, st, "b1")
	require.Len(t, chunks, 2)
	assert.Equal(t, statusCancelled, stored.Status)
}

func TestBuildObject_HandlerErrors(t *testing.T) {
	t.Parallel()
	ctx := makeObjectMockContext(t, "b1")
	bo := NewBuildObject("", nil).WithAuthority(closedStore(t), nil)

	// UpdateBuild empty
	_, err := bo.UpdateBuild(ctx, store.UpdateBuildRequest{})
	assert.Error(t, err)

	// UpdateChunk empty ref
	_, err = bo.UpdateChunk(ctx, store.UpdateChunkRequest{})
	assert.Error(t, err)

	// AppendChunks empty
	_, err = bo.AppendChunks(ctx, AppendChunksRequest{})
	assert.Error(t, err)

	// RemoveChunk empty ref
	err = bo.RemoveChunk(ctx, RemoveChunkRequest{})
	assert.Error(t, err)

	// FailChunk empty
	_, err = bo.FailChunk(ctx, model.FailChunkRequest{})
	assert.Error(t, err)

	// Create with empty inputs
	_, err = bo.Create(ctx, CreateBuildRequest{})
	assert.Error(t, err)
}

func TestRestateObjectRuntime_SetLaunchedNil(t *testing.T) {
	t.Parallel()
	mc := mocks.NewMockContext(t)
	mc.EXPECT().Set("launched", map[string]bool{}, mock.Anything).Return().Once()
	mc.EXPECT().Key().Return("b1").Twice()
	mClient := mocks.NewMockClient(t)
	mInv := mocks.NewMockInvocation(t)
	mc.EXPECT().Object("Build", "b1", "Reconcile").Return(mClient).Twice()
	mClient.EXPECT().Send(ReconcileBuildRequest{Reason: "active dispatch recovery"}, restate.WithDelay(time.Second)).Return(mInv).Once()
	mClient.EXPECT().Send(ReconcileBuildRequest{Reason: "global active worker cap"}, restate.WithDelay(time.Duration(0))).Return(mInv).Once()
	ctx := restate.WithMockContext(mc)
	rt := restateObjectRuntime{ctx: ctx}
	rt.SetLaunched(nil)
	rt.ScheduleReconcile()
	rt.ScheduleReconcileAfter(-time.Second, "global active worker cap")
}

func TestBuildObject_CreateAndCancelErrors(t *testing.T) {
	t.Parallel()
	ctx := makeObjectMockContext(t, "b1")

	// Create with empty key and empty ID
	ctxEmptyKey := makeObjectMockContext(t, "")
	bo := NewBuildObject("", nil)
	_, err := bo.Create(ctxEmptyKey, CreateBuildRequest{ID: ""})
	assert.Error(t, err)

	// Create with chunk with empty ID (generates auto ID)
	ctxAuto := makeObjectMockContext(t, "b-auto")
	storeCreate := openStoreOnly(t)
	boCreate := NewBuildObject("", nil).WithAuthority(storeCreate, nil)
	validNoChunkIDReq := CreateBuildRequest{
		ID:        "b-auto",
		ThreadID:  "th1",
		Objective: "Test Auto Chunk ID",
		Chunks: []store.CreateChunkInput{
			{Title: "C1", Instructions: "I", Repo: "aerial", DependsOn: []string{}},
		},
	}
	bAuto, err := boCreate.Create(ctxAuto, validNoChunkIDReq)
	assert.NoError(t, err)
	assert.Equal(t, "b-auto", bAuto.ID)
	assert.Equal(t, map[string]string{"b-auto-chunk-1": "pending"}, chunkStatuses(t, storeCreate, "b-auto"))

	// Create with empty objective
	_, err = bo.Create(ctx, CreateBuildRequest{ID: "b1", ThreadID: "th1", Objective: ""})
	assert.Error(t, err)

	// Create with cycle in DAG
	cycleReq := CreateBuildRequest{
		ID:        "b1",
		ThreadID:  "th1",
		Objective: "Test Cycle",
		Chunks: []store.CreateChunkInput{
			{ID: "c1", Title: "C1", Instructions: "I", Repo: "aerial", DependsOn: []string{"c2"}},
			{ID: "c2", Title: "C2", Instructions: "I", Repo: "aerial", DependsOn: []string{"c1"}},
		},
	}
	_, err = bo.Create(ctx, cycleReq)
	assert.Error(t, err)
}

func TestBuildObject_CancelTerminalBuilds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		status      string
		wantErr     string
		wantCleared bool
		wantStored  string
	}{
		{name: "completed", status: "completed", wantErr: "vanadis build state conflict", wantStored: "completed"},
		{name: "failed", status: "failed", wantCleared: true, wantStored: "cancelled"},
		{name: "cancelled", status: "cancelled", wantErr: store.ErrBuildConflict.Error(), wantStored: "cancelled"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededStoreOnly(t, []model.VanadisBuild{{ID: "b1", ThreadID: "th-1", Status: tc.status}}, nil)
			rt := newFakeObjectRuntime("b1")
			bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, nil)
			got, err := bo.Cancel(makeObjectMockContext(t, "b1"), CancelBuildRequest{})
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, statusCancelled, got.Status)
			}
			assert.Equal(t, tc.wantCleared, rt.cleared)
			stored, chunks := loadBuild(t, st, "b1")
			assert.Empty(t, chunks)
			assert.Equal(t, tc.wantStored, stored.Status)
		})
	}
}

func TestBuildObject_HandlersWithAuthorityAndMockContext(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b-auth", Status: "running", ThreadID: "th-1"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b-auth", ChunkIndex: 0, Title: "C1", Status: "pending", Mode: "action", Repo: "aerial", PRNumber: 101}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})
	eri := &mockEriClient{}
	exec := executor.NewExecutor(t.TempDir(), eri, nil, "token", "example-owner", nil)
	bo := NewBuildObject("", nil).WithAuthority(st, exec)

	ctx := makeObjectMockContext(t, "b-auth")

	// AppendChunks: the transition also launches the ready c1.
	appReq := AppendChunksRequest{Chunks: []store.CreateChunkInput{{Mode: "action", Title: "C2", Instructions: "Inst", DependsOn: []string{"c1"}}}}
	_, err := bo.AppendChunks(ctx, appReq)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"c1": "running", "b-auth-chunk-2": "pending"}, chunkStatuses(t, st, "b-auth"))

	// UpdateChunk on the still-pending appended chunk.
	updChunkReq := store.UpdateChunkRequest{ChunkRef: "b-auth-chunk-2", Title: "Updated Action"}
	_, err = bo.UpdateChunk(ctx, updChunkReq)
	require.NoError(t, err)

	// UpdateBuild
	rt := newFakeObjectRuntime("b-auth")
	rt.SetState(model.BuildObjectState{Build: b1, Chunks: []model.VanadisChunk{c1}})
	bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return rt }
	updBldReq := store.UpdateBuildRequest{Title: "Updated Build"}
	_, err = bo.UpdateBuild(ctx, updBldReq)
	require.NoError(t, err)

	// PR lifecycle on the action chunk's attached PR, then its dispatch outcome.
	events := []prwire.PRLifecycleEvent{
		{Repo: "aerial", PRNumber: 101, Event: "check_failed", CheckName: "lint"},
		{Repo: "aerial", PRNumber: 101, Event: "conflict"},
		{Repo: "aerial", PRNumber: 101, Event: "merged"},
		{Repo: "aerial", PRNumber: 101, Event: "closed", Status: "merged"},
	}
	for _, ev := range events {
		require.NoError(t, bo.OnPREvent(ctx, ev), ev.Event)
	}
	require.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", Status: "completed"}))

	stored, chunks := loadBuild(t, st, "b-auth")
	assert.Equal(t, "running", stored.Status)
	assert.Equal(t, "Updated Build", stored.Title)
	require.Len(t, chunks, 2)
	assert.Equal(t, []string{"c1", "merged", "101", ""}, []string{chunks[0].ID, chunks[0].Status, strconv.Itoa(chunks[0].PRNumber), chunks[0].Banner})
	assert.Equal(t, []string{"b-auth-chunk-2", "pending", "Updated Action"}, []string{chunks[1].ID, chunks[1].Status, chunks[1].Title})
}

func (f *fakeObjectRuntime) ScheduleReconcile() { f.reconcileScheduled = true }

func (f *fakeObjectRuntime) ScheduleReconcileAfter(delay time.Duration, reason string) {
	f.reconcilesDelayed = append(f.reconcilesDelayed, sentReconcile{Delay: delay, Reason: reason})
}

func (f *fakeObjectRuntime) SendCrossBuildDeploySuccess(service, buildID, chunkID string) {
	f.reconcilesSent = append(f.reconcilesSent, sentCrossBuildDeploySuccess{Service: service, BuildID: buildID, ChunkID: chunkID})
}

func (f *fakeObjectRuntime) SendPRCheckRerun(repo string, prNumber int) {
	f.prCheckRerunsSent = append(f.prCheckRerunsSent, sentPRCheckRerun{Repo: repo, PRNumber: prNumber})
}

func TestBuildObject_NilStoreFaults(t *testing.T) {
	t.Parallel()
	ctx := makeObjectMockContext(t, "b1")
	var typedNilStore *store.Store
	bo := NewBuildObject("", nil).WithAuthority(typedNilStore, nil)

	// UpdateBuild nil store
	b, err := bo.UpdateBuild(ctx, store.UpdateBuildRequest{Title: "Title"})
	assert.NoError(t, err)
	assert.Equal(t, "Title", b.Title)

	// Cancel nil store
	b, err = bo.Cancel(ctx, CancelBuildRequest{Reason: "test"})
	assert.NoError(t, err)
	assert.Equal(t, "cancelled", b.Status)

	// AppendChunks nil store
	chunks, err := bo.AppendChunks(ctx, AppendChunksRequest{Chunks: []store.CreateChunkInput{{Title: "T", Instructions: "I", Repo: "aerial"}}})
	assert.NoError(t, err)
	assert.Nil(t, chunks)

	// UpdateChunk nil store
	chk, err := bo.UpdateChunk(ctx, store.UpdateChunkRequest{ChunkRef: "c1", Title: "T"})
	assert.NoError(t, err)
	assert.Empty(t, chk.ID)

	// RemoveChunk nil store
	err = bo.RemoveChunk(ctx, RemoveChunkRequest{ChunkRef: "c1"})
	assert.NoError(t, err)

	// FailChunk nil store
	fResp, err := bo.FailChunk(ctx, model.FailChunkRequest{ChunkID: "c1", Reason: "err"})
	assert.NoError(t, err)
	assert.True(t, fResp.Failed)

	// AttachPR nil store
	aResp, err := bo.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", PRNumber: 101, Repo: "aerial"})
	assert.NoError(t, err)
	assert.Equal(t, "attached", aResp.Status)

	// OnPREvent nil store
	err = bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101})
	assert.NoError(t, err)

	// OnDispatchOutcome nil store
	err = bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1"})
	assert.NoError(t, err)

	// Reconcile and Mutate with nil store and empty URL
	_, err = bo.Reconcile(ctx, ReconcileBuildRequest{})
	assert.Error(t, err)
	_, err = bo.Mutate(ctx, BuildMutationRequest{Action: "ping"})
	assert.Error(t, err)
}

func TestBuildObject_Create_ResolveBuildThread(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		buildID      string
		quiet        bool
		nilStoreDB   bool
		resolvedID   string
		resolveErr   error
		wantThreadID string
		wantCalls    []string
		wantErr      string
	}{
		{
			name:         "non-quiet build resolves and persists redirected thread ID",
			buildID:      "b-resolve-1",
			quiet:        false,
			resolvedID:   "th-resolved-99",
			wantThreadID: "th-resolved-99",
			wantCalls:    []string{"aerial|th-lounge|Resolve Thread Build"},
		},
		{
			name:         "quiet build skips thread resolution",
			buildID:      "b-quiet-1",
			quiet:        true,
			resolvedID:   "th-resolved-99",
			wantThreadID: "th-lounge",
		},
		{
			name:       "thread resolution error fails Create",
			buildID:    "b-err-1",
			resolveErr: errors.New("resolve failed"),
			wantCalls:  []string{"aerial|th-lounge|Resolve Thread Build"},
			wantErr:    "resolve failed",
		},
		{
			name:       "existing build lookup error fails Create",
			buildID:    "b-lookup-err-1",
			nilStoreDB: true,
			wantErr:    "database connection is nil",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &mockEriClient{resolvedThreadID: tc.resolvedID, resolveThreadErr: tc.resolveErr}
			bus := pubsubtest.NewMemoryBus()
			exec := executor.NewExecutor("", eri, bus, "test-token", "example-owner", nil)
			var st *store.Store
			if tc.nilStoreDB {
				st = store.New(nil, "")
			} else {
				st = openStoreOnly(t)
			}
			bo := NewBuildObject("", nil).WithAuthority(st, exec)

			ctx := makeObjectMockContext(t, tc.buildID)
			bld, err := bo.Create(ctx, CreateBuildRequest{
				ID:        tc.buildID,
				ThreadID:  "th-lounge",
				Title:     "Resolve Thread Build",
				Objective: "Test thread resolution",
				Quiet:     tc.quiet,
				Chunks: []store.CreateChunkInput{
					{ID: "c1", Title: "Chunk 1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
				},
			})
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Equal(t, tc.wantCalls, eri.resolveThreadCalls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantThreadID, bld.ThreadID)
			assert.Equal(t, tc.wantCalls, eri.resolveThreadCalls)

			stored, chunks := loadBuild(t, st, tc.buildID)
			assert.Equal(t, tc.wantThreadID, stored.ThreadID)
			require.Len(t, chunks, 1)
		})
	}
}

func TestBuildObject_Create_IdempotentReplayPreservesThread(t *testing.T) {
	t.Parallel()
	eri := &mockEriClient{resolvedThreadID: "th-resolved-1"}
	bus := pubsubtest.NewMemoryBus()
	exec := executor.NewExecutor("", eri, bus, "test-token", "example-owner", nil)
	st := openStoreOnly(t)
	rt := newFakeObjectRuntime("b-replay-1")
	bo := NewBuildObject("", nil).WithAuthority(st, exec)
	bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return rt }

	req := CreateBuildRequest{
		ID:        "b-replay-1",
		ThreadID:  "th-lounge",
		Title:     "Replay Build",
		Objective: "Test idempotent replay",
		Chunks: []store.CreateChunkInput{
			{ID: "c1", Title: "Chunk 1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
		},
	}

	first, err := bo.Create(makeObjectMockContext(t, "b-replay-1"), req)
	require.NoError(t, err)
	assert.Equal(t, "th-resolved-1", first.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)

	eri.resolvedThreadID = "th-resolved-2"
	second, err := bo.Create(makeObjectMockContext(t, "b-replay-1"), req)
	require.NoError(t, err)
	assert.Equal(t, "th-resolved-1", second.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)

	diffThreadReq := req
	diffThreadReq.ThreadID = "th-other"
	_, err = bo.Create(makeObjectMockContext(t, "b-replay-1"), diffThreadReq)
	require.ErrorContains(t, err, store.ErrBuildConflict.Error())
	assert.Len(t, eri.resolveThreadCalls, 1)

	conflictReq := req
	conflictReq.Objective = "Different objective"
	_, err = bo.Create(makeObjectMockContext(t, "b-replay-1"), conflictReq)
	require.ErrorContains(t, err, store.ErrBuildConflict.Error())
	assert.Len(t, eri.resolveThreadCalls, 1)

	rt.getStateErr = errors.New("state read failed")
	_, err = bo.Create(makeObjectMockContext(t, "b-replay-1"), req)
	require.ErrorContains(t, err, "state read failed")

	// Terminal marker-only state (TerminalNotified: true, empty Build) must still
	// allow identical replays without recreating threads or resetting the marker.
	rt.getStateErr = nil
	require.NoError(t, st.UpdateBuildStatus(context.Background(), "b-replay-1", statusCompleted))
	rt.SetState(model.BuildObjectState{TerminalNotified: true})
	termReplay, err := bo.Create(makeObjectMockContext(t, "b-replay-1"), req)
	require.NoError(t, err)
	assert.Equal(t, statusCompleted, termReplay.Status)
	assert.Equal(t, "th-resolved-1", termReplay.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)
	termState, err := rt.GetState()
	require.NoError(t, err)
	require.NotNil(t, termState)
	assert.True(t, termState.TerminalNotified)
	assert.Empty(t, termState.Build.ID)

	// Fault check on verify-existing-build read against the state produced by Create.
	rt.SetState(model.BuildObjectState{Build: first})
	bo.store = store.New(nil, "")
	_, err = bo.Create(makeObjectMockContext(t, "b-replay-1"), req)
	require.ErrorContains(t, err, "database connection is nil")
}

func TestBuildObject_Create_ReplayAfterCancelEnforcesOriginalThread(t *testing.T) {
	t.Parallel()
	eri := &mockEriClient{resolvedThreadID: "th-resolved-1"}
	bus := pubsubtest.NewMemoryBus()
	exec := executor.NewExecutor("", eri, bus, "test-token", "example-owner", nil)
	st := openStoreOnly(t)
	rt := newFakeObjectRuntime("b-cancel-replay")
	bo := NewBuildObject("", nil).WithAuthority(st, exec)
	bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return rt }

	req := CreateBuildRequest{
		ID:        "b-cancel-replay",
		ThreadID:  "th-lounge",
		Title:     "Cancel Replay Build",
		Objective: "Test replay after cancel",
		Chunks: []store.CreateChunkInput{
			{ID: "c1", Title: "Chunk 1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
		},
	}

	first, err := bo.Create(makeObjectMockContext(t, "b-cancel-replay"), req)
	require.NoError(t, err)
	assert.Equal(t, "th-resolved-1", first.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)

	_, err = bo.Cancel(makeObjectMockContext(t, "b-cancel-replay"), CancelBuildRequest{Reason: "stop"})
	require.NoError(t, err)
	clearedState, err := rt.GetState()
	require.NoError(t, err)
	assert.Nil(t, clearedState)

	// A different ThreadID after Cancel must conflict and leave object state cleared.
	diffThreadReq := req
	diffThreadReq.ThreadID = "th-other"
	_, err = bo.Create(makeObjectMockContext(t, "b-cancel-replay"), diffThreadReq)
	require.ErrorContains(t, err, store.ErrBuildConflict.Error())
	assert.Len(t, eri.resolveThreadCalls, 1)
	afterConflictState, err := rt.GetState()
	require.NoError(t, err)
	assert.Nil(t, afterConflictState)

	// Identical replay with either the original or resolved thread ID succeeds without resetting the build.
	origReplay, err := bo.Create(makeObjectMockContext(t, "b-cancel-replay"), req)
	require.NoError(t, err)
	assert.Equal(t, statusCancelled, origReplay.Status)
	assert.Equal(t, "th-resolved-1", origReplay.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)

	resolvedReq := req
	resolvedReq.ThreadID = "th-resolved-1"
	resolvedReplay, err := bo.Create(makeObjectMockContext(t, "b-cancel-replay"), resolvedReq)
	require.NoError(t, err)
	assert.Equal(t, statusCancelled, resolvedReplay.Status)
	assert.Equal(t, "th-resolved-1", resolvedReplay.ThreadID)
	assert.Len(t, eri.resolveThreadCalls, 1)

	afterReplayState, err := rt.GetState()
	require.NoError(t, err)
	assert.Nil(t, afterReplayState)
}

func TestBuildObject_Create_HandoffFields(t *testing.T) {
	t.Parallel()
	past := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	future := time.Now().UTC().Add(24 * time.Hour)
	tests := []struct {
		name           string
		buildID        string
		resolvedThread string
		req            CreateBuildRequest
		wantMsgID      string
		wantPrepSteps  []progresscard.Step
		wantExactStart time.Time
	}{
		{
			name:           "same thread preserves valid snowflake StatusMessageID, sanitizes PrepSteps, and uses past StartedAt",
			buildID:        "b-handoff-same",
			resolvedThread: "th-lounge",
			req: CreateBuildRequest{
				ID: "b-handoff-same", ThreadID: "th-lounge", Title: "Handoff", Objective: "Ship",
				StatusMessageID: "  1576669280727077027  ",
				StartedAt:       past,
				PrepSteps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "  Inspect schema "},
					{Label: ""},
					{Stage: progresscard.StageDone, Label: "  Author plan\n"},
				},
				Chunks: []store.CreateChunkInput{{ID: "c1", Title: "C1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}}},
			},
			wantMsgID: "1576669280727077027",
			wantPrepSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Inspect schema"},
				{Stage: progresscard.StageDone, Label: "Author plan"},
			},
			wantExactStart: past,
		},
		{
			name:           "same thread drops non-snowflake StatusMessageID",
			buildID:        "b-handoff-bad-msg",
			resolvedThread: "th-lounge",
			req: CreateBuildRequest{
				ID: "b-handoff-bad-msg", ThreadID: "th-lounge", Title: "Handoff Bad Msg", Objective: "Ship",
				StatusMessageID: "../channels/123",
				StartedAt:       past,
				PrepSteps:       []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
				Chunks:          []store.CreateChunkInput{{ID: "c1", Title: "C1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}}},
			},
			wantMsgID:      "",
			wantPrepSteps:  []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
			wantExactStart: past,
		},
		{
			name:           "new thread spawned by ResolveBuildThread clears StatusMessageID and ignores future StartedAt",
			buildID:        "b-handoff-new",
			resolvedThread: "th-spawned-2",
			req: CreateBuildRequest{
				ID: "b-handoff-new", ThreadID: "th-lounge", Title: "Handoff New", Objective: "Ship",
				StatusMessageID: "1576669280727077027",
				StartedAt:       future,
				PrepSteps:       []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
				Chunks:          []store.CreateChunkInput{{ID: "c1", Title: "C1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}}},
			},
			wantMsgID:     "",
			wantPrepSteps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &mockEriClient{resolvedThreadID: tc.resolvedThread}
			bus := pubsubtest.NewMemoryBus()
			exec := executor.NewExecutor("", eri, bus, "test-token", "example-owner", nil)
			st := openStoreOnly(t)
			bo := NewBuildObject("", nil).WithAuthority(st, exec)

			bld, err := bo.Create(makeObjectMockContext(t, tc.buildID), tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantMsgID, bld.StatusMessageID)
			assert.Equal(t, tc.wantPrepSteps, bld.PrepSteps)
			if !tc.wantExactStart.IsZero() {
				assert.True(t, bld.CreatedAt.Equal(tc.wantExactStart))
			} else {
				assert.True(t, bld.CreatedAt.Before(future))
			}

			stored, storedChunks := loadBuild(t, st, tc.buildID)
			require.Len(t, storedChunks, 1)
			assert.Equal(t, tc.wantPrepSteps, stored.PrepSteps)
		})
	}
}

// completedBuildCardSteps returns the card steps a completed bld renders through eri cards.
func completedBuildCardSteps(bld model.VanadisBuild, past time.Time) []cardwire.UpsertCardStep {
	bld.Status = statusCompleted
	completedChunks := []model.VanadisChunk{{
		ID: "c1", Title: "C1", Mode: "pr", Repo: "aerial", Status: statusCompleted,
		StartedAt: past.Add(1 * time.Minute), CompletedAt: past.Add(2 * time.Minute),
	}}
	return widget.BuildUpsertCardRequest("example-owner", bld, completedChunks, "", past.Add(2*time.Minute)).Steps
}

func TestBuildObject_Create_ClaimChecklistHandoff(t *testing.T) {
	t.Parallel()
	past := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name, buildID, agent, threadID, resolvedThread, reqMsgID string
		quiet                                                    bool
		claimResp                                                cardwire.ClaimChecklistHandoffResponse
		claimErr                                                 error
		wantClaimCalls                                           int
		wantClaimAgent, wantMsgID                                string
		wantPrepSteps                                            []progresscard.Step
		wantExactStart                                           time.Time
	}{
		{
			name: "claims handoff on same thread and populates build fields", buildID: "b-claim-ok", agent: "calibarn", threadID: "th-1", resolvedThread: "th-1",
			claimResp:      cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077027", Items: []string{"Read code", "Write tests"}, StartedAt: past},
			wantClaimCalls: 1, wantClaimAgent: "calibarn", wantMsgID: "1576669280727077027", wantPrepSteps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Read code"}, {Stage: progresscard.StageDone, Label: "Write tests"}}, wantExactStart: past,
		},
		{
			name: "claims handoff with structured Steps on same thread", buildID: "b-claim-steps", agent: "aerial", threadID: "th-1", resolvedThread: "th-1",
			claimResp:      cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077030", Steps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Structured step"}}, StartedAt: past},
			wantClaimCalls: 1, wantClaimAgent: "aerial", wantMsgID: "1576669280727077030", wantPrepSteps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Structured step"}}, wantExactStart: past,
		},
		{
			name: "claims live checklist with in-progress and pending items and normalizes them to done", buildID: "b-claim-live-stages", agent: "aerial", threadID: "th-1", resolvedThread: "th-1",
			claimResp: cardwire.ClaimChecklistHandoffResponse{
				Claimed:   true,
				ChannelID: "th-1",
				MessageID: "1576669280727077032",
				Steps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "Inspect", StartedAt: past, CompletedAt: past.Add(30 * time.Second)},
					{Stage: progresscard.StageInProgress, Label: "Author plan", StartedAt: past.Add(30 * time.Second)},
					{Stage: progresscard.StagePending, Label: "Enqueue"},
				},
				StartedAt: past,
			},
			wantClaimCalls: 1,
			wantClaimAgent: "aerial",
			wantMsgID:      "1576669280727077032",
			wantPrepSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Inspect", StartedAt: past, CompletedAt: past.Add(30 * time.Second)},
				{Stage: progresscard.StageDone, Label: "Author plan", StartedAt: past.Add(30 * time.Second)},
				{Stage: progresscard.StageDone, Label: "Enqueue"},
			},
			wantExactStart: past,
		},
		{
			name: "claims handoff with empty Items and Steps leaves PrepSteps nil", buildID: "b-claim-empty-items", agent: "aerial", threadID: "th-1", resolvedThread: "th-1",
			claimResp:      cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077031", StartedAt: past},
			wantClaimCalls: 1, wantClaimAgent: "aerial", wantMsgID: "1576669280727077031", wantExactStart: past,
		},
		{
			name: "claims handoff when response ChannelID is empty", buildID: "b-claim-empty-ch", threadID: "th-1", resolvedThread: "th-1",
			claimResp:      cardwire.ClaimChecklistHandoffResponse{Claimed: true, MessageID: "1576669280727077028", Items: []string{"Step A"}, StartedAt: past},
			wantClaimCalls: 1, wantClaimAgent: "aerial", wantMsgID: "1576669280727077028", wantPrepSteps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step A"}}, wantExactStart: past,
		},
		{
			name: "ignores claimed handoff for different ChannelID", buildID: "b-claim-other-ch", threadID: "th-1", resolvedThread: "th-1",
			claimResp:      cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-other", MessageID: "1576669280727077029", Items: []string{"Wrong"}, StartedAt: past},
			wantClaimCalls: 1, wantClaimAgent: "aerial",
		},
		{
			name: "unclaimed handoff falls back cleanly", buildID: "b-claim-unclaimed", threadID: "th-1", resolvedThread: "th-1",
			claimResp: cardwire.ClaimChecklistHandoffResponse{Claimed: false}, wantClaimCalls: 1, wantClaimAgent: "aerial",
		},
		{
			name: "claim error logs warning and falls back cleanly", buildID: "b-claim-err", threadID: "th-1", resolvedThread: "th-1",
			claimErr: errors.New("restate unavailable"), wantClaimCalls: 1, wantClaimAgent: "aerial",
		},
		{name: "quiet build skips handoff claim", buildID: "b-claim-quiet", threadID: "th-1", resolvedThread: "th-1", quiet: true},
		{name: "new spawned thread skips handoff claim", buildID: "b-claim-new-thread", threadID: "th-1", resolvedThread: "th-spawned"},
		{name: "explicit StatusMessageID skips handoff claim", buildID: "b-claim-explicit", threadID: "th-1", resolvedThread: "th-1", reqMsgID: "1576669280727077099", wantMsgID: "1576669280727077099"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &mockEriClient{
				resolvedThreadID: tc.resolvedThread,
			}
			eri.ClaimChecklistResp = tc.claimResp
			eri.ClaimChecklistErr = tc.claimErr
			exec := executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "test-token", "example-owner", nil)
			st := openStoreOnly(t)
			bo := NewBuildObject("", nil).WithAuthority(st, exec)

			req := CreateBuildRequest{
				ID:              tc.buildID,
				Agent:           tc.agent,
				ThreadID:        tc.threadID,
				Title:           "Claim Handoff",
				Objective:       "Ship",
				Quiet:           tc.quiet,
				StatusMessageID: tc.reqMsgID,
				Chunks: []store.CreateChunkInput{
					{ID: "c1", Title: "C1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
				},
			}
			bld, err := bo.Create(makeObjectMockContext(t, tc.buildID), req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantClaimCalls, eri.ClaimChecklistCalls)
			if tc.wantClaimCalls > 0 {
				assert.Equal(t, tc.threadID, eri.LastClaimThreadID)
				assert.Equal(t, tc.buildID, eri.LastClaimBuildID)
				assert.Equal(t, tc.wantClaimAgent, eri.LastClaimAgent)
			}
			assert.Equal(t, tc.wantMsgID, bld.StatusMessageID)
			assert.Equal(t, tc.wantPrepSteps, bld.PrepSteps)
			if !tc.wantExactStart.IsZero() {
				assert.True(t, bld.CreatedAt.Equal(tc.wantExactStart))
			}
			if tc.buildID == "b-claim-live-stages" {
				steps := completedBuildCardSteps(bld, past)
				labels := make([]string, 0, len(steps))
				for _, st := range steps {
					assert.Equal(t, cardwire.CardStageDone, st.Stage, st.Label)
					labels = append(labels, st.Label)
				}
				assert.Equal(t, []string{"Inspect", "Author plan", "Enqueue", "C1"}, labels)
				require.NotNil(t, steps[0].StartedAt)
				require.NotNil(t, steps[0].CompletedAt)
				assert.Equal(t, 30*time.Second, steps[0].CompletedAt.Sub(*steps[0].StartedAt))
			}
		})
	}
}

func TestBuildObject_Create_DeferChecklistHandoffUntilAfterCreateBuild(t *testing.T) {
	t.Parallel()
	past := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name             string
		buildID          string
		createErr        error
		applyErr         error
		claimResp        cardwire.ClaimChecklistHandoffResponse
		wantErrIs        error
		wantClaimCalls   int
		wantApplyCalls   int
		wantWidgetSynced bool
		wantMsgID        string
		wantCardKey      string
		wantPrepSteps    []progresscard.Step
		wantExactStart   time.Time
	}{
		{
			name:             "CreateBuild conflict skips ClaimChecklistHandoff and SyncBuildWidget",
			buildID:          "b-defer-conflict",
			createErr:        store.ErrBuildConflict,
			claimResp:        cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077027", CardKey: "turn:1", Items: []string{"Step 1"}, StartedAt: past},
			wantErrIs:        store.ErrBuildConflict,
			wantClaimCalls:   0,
			wantApplyCalls:   0,
			wantWidgetSynced: false,
		},
		{
			name:             "CreateBuild success with claimed checklist persists handoff, syncs widget, and updates state",
			buildID:          "b-defer-claimed",
			claimResp:        cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077027", CardKey: "turn:42", Items: []string{"Inspect", "Plan"}, StartedAt: past},
			wantClaimCalls:   1,
			wantApplyCalls:   1,
			wantWidgetSynced: true,
			wantMsgID:        "1576669280727077027",
			wantCardKey:      "turn:42",
			wantPrepSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Inspect"},
				{Stage: progresscard.StageDone, Label: "Plan"},
			},
			wantExactStart: past,
		},
		{
			name:             "CreateBuild success with terminal ApplyChecklistHandoff error logs warning and continues initialization",
			buildID:          "b-defer-apply-err",
			applyErr:         store.ErrBuildNotFound,
			claimResp:        cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077027", CardKey: "turn:99", Items: []string{"Inspect"}, StartedAt: past},
			wantClaimCalls:   1,
			wantApplyCalls:   0,
			wantWidgetSynced: true,
			wantMsgID:        "1576669280727077027",
			wantCardKey:      "turn:99",
			wantPrepSteps: []progresscard.Step{
				{Stage: progresscard.StageDone, Label: "Inspect"},
			},
			wantExactStart: past,
		},
		{
			name:             "CreateBuild success with unclaimed checklist skips ApplyChecklistHandoff and still syncs widget",
			buildID:          "b-defer-unclaimed",
			claimResp:        cardwire.ClaimChecklistHandoffResponse{Claimed: false},
			wantClaimCalls:   1,
			wantApplyCalls:   0,
			wantWidgetSynced: true,
			wantCardKey:      "build:b-defer-unclaimed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &mockEriClient{resolvedThreadID: "th-1"}
			eri.ClaimChecklistResp = tc.claimResp
			exec := executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "test-token", "example-owner", nil)
			st := &fakeStore{errs: map[string]error{}}
			if tc.createErr != nil {
				st.errs["CreateBuild"] = tc.createErr
			}
			if tc.applyErr != nil {
				st.errs["ApplyChecklistHandoff"] = tc.applyErr
			}
			rt := newFakeObjectRuntime(tc.buildID)
			bo := NewBuildObject("", nil).WithAuthority(st, exec)
			bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return rt }

			req := CreateBuildRequest{
				ID:        tc.buildID,
				ThreadID:  "th-1",
				Title:     "Defer Handoff",
				Objective: "Ship safely",
				Chunks: []store.CreateChunkInput{
					{ID: "c1", Title: "C1", Repo: "aerial", Instructions: "Do 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
				},
			}

			bld, err := bo.Create(makeObjectMockContext(t, tc.buildID), req)
			if tc.wantErrIs != nil {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErrIs.Error())
				assert.Equal(t, tc.wantClaimCalls, eri.ClaimChecklistCalls)
				assert.Empty(t, callArgs(st.snapshotCalls(), "ApplyChecklistHandoff"))
				assert.Nil(t, eri.LastUpsertCard)
				assert.Nil(t, eri.LastWidget)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantClaimCalls, eri.ClaimChecklistCalls)
			assert.Len(t, callArgs(st.snapshotCalls(), "ApplyChecklistHandoff"), tc.wantApplyCalls)
			if tc.applyErr != nil {
				assert.Len(t, callArgs(st.snapshotCalls(), "!ApplyChecklistHandoff"), 1)
			}
			if tc.wantWidgetSynced {
				require.NotNil(t, eri.LastUpsertCard)
				if tc.applyErr == nil {
					assert.Equal(t, tc.wantCardKey, eri.LastCardKey)
					assert.Equal(t, tc.wantMsgID, eri.LastUpsertCard.LegacyMessageID)
				}
			} else {
				assert.Nil(t, eri.LastUpsertCard)
			}

			assert.Equal(t, tc.wantMsgID, bld.StatusMessageID)
			assert.Equal(t, tc.wantCardKey, bld.CardKey)
			assert.Equal(t, tc.wantPrepSteps, bld.PrepSteps)
			if !tc.wantExactStart.IsZero() {
				assert.True(t, bld.CreatedAt.Equal(tc.wantExactStart))
			}

			state, sErr := rt.GetState()
			require.NoError(t, sErr)
			require.NotNil(t, state)
			if tc.applyErr == nil {
				stored := st.buildSnapshot(tc.buildID)
				assert.Equal(t, tc.wantMsgID, stored.StatusMessageID)
				assert.Equal(t, tc.wantCardKey, stored.CardKey)
				assert.Equal(t, tc.wantPrepSteps, stored.PrepSteps)
				assert.Equal(t, tc.wantMsgID, state.Build.StatusMessageID)
				assert.Equal(t, tc.wantCardKey, state.Build.CardKey)
				assert.Equal(t, tc.wantPrepSteps, state.Build.PrepSteps)
			}
		})
	}
}
