package build

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/deploygate"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/restatetest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

func TestBuildObject_ExecutorErrorHandling(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b-err", Status: "running", ThreadID: "th-1"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b-err", ChunkIndex: 0, Title: "C1", Status: "running", Mode: "action"}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})
	eriErr := &mockEriClient{
		cancelFn: func(context.Context, string) error { return errors.New("cancel err") },
		promptFn: func(context.Context, string, string) error { return errors.New("prompt err") },
		widgetFn: func(context.Context, executor.StatusWidgetRequest) (string, error) {
			return "", errors.New("widget err")
		},
		messageFn: func(context.Context, string, string) error { return errors.New("msg err") },
	}
	mockBusErr := &pubsubtest.FaultBus{PublishErr: errors.New("pub err")}
	execErr := executor.NewExecutor(t.TempDir(), eriErr, mockBusErr, "token", "example-owner", nil)
	boErr := NewBuildObject("", nil).WithAuthority(st, execErr)

	// notifyBuildTerminal error branches
	synced, termErr := boErr.notifyBuildTerminal(context.Background(), &b1, []model.VanadisChunk{c1}, "failed", "chunk failed", "TITLE", "MSG", "")
	assert.False(t, synced)
	assert.Error(t, termErr)

	// notifyChunkFailure swallows cancel and widget errors; reconcile owns the wake
	ctx := makeObjectMockContext(t, "b-err")
	_, err := restate.Run(ctx, func(rc restate.RunContext) (bool, error) {
		assert.NoError(t, boErr.notifyChunkFailure(rc, b1, "c1", "reason"))
		return true, nil
	})
	require.NoError(t, err)

	// handlePREventType error branches
	_, err = restate.Run(ctx, func(rc restate.RunContext) (bool, error) {
		boErr.handlePREventType(rc, "b-err", "c1", "check_failed", prwire.PRLifecycleEvent{Event: "check_failed", CheckName: "unit-tests", HeadSHA: "head1", Repo: "aerial"})
		boErr.handlePREventType(rc, "b-err", "c1", "conflict", prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "head1"})
		boErr.handlePREventType(rc, "b-err", "c1", "merged", prwire.PRLifecycleEvent{Event: "merged"})
		return true, nil
	})
	require.NoError(t, err)

	storeErr := &store.Store{}
	boStoreErr := NewBuildObject("", nil).WithAuthority(storeErr, execErr)
	for _, act := range []string{"chunk_merged", "chunk_deploy_success", "action_completed", "chunk_failed", "cancelled"} {
		boStoreErr.applyMutation(context.Background(), "b-err", &BuildMutationRequest{Action: act, ChunkID: "c1", Reason: "test"})
	}
	_, attachErr1 := boStoreErr.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial"})
	require.Error(t, attachErr1)
	_, attachErr2 := boErr.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", Repo: "aerial"})
	require.Error(t, attachErr2)
	_, err = restate.Run(ctx, func(rc restate.RunContext) (bool, error) {
		assert.Error(t, boStoreErr.notifyChunkFailure(rc, b1, "c1", "reason"))
		return true, nil
	})
	require.NoError(t, err)
	assert.Error(t, boStoreErr.OnPREvent(ctx, prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, Event: "check_failed", RolloutState: &prwire.PRRolloutState{}}))
}

func newRemediationTestHarness(t *testing.T, spy *fakeStore, dispatchErr, notifyErr error) (*BuildObject, *mockEriClient) {
	t.Helper()
	eri := &mockEriClient{}
	var active bool
	var activeDispatch *eriwire.BrainDispatchRequest
	eri.dispatchFn = func(_ context.Context, req eriwire.BrainDispatchRequest) error {
		if dispatchErr != nil {
			return dispatchErr
		}
		if req.SkipIfActive && active {
			eri.LastDispatch = activeDispatch
			return eriwire.ErrDispatchActive
		}
		active = true
		activeDispatch = &req
		return nil
	}
	var bus pubsub.Bus
	if notifyErr != nil {
		eri.cancelFn = func(context.Context, string) error { return notifyErr }
		eri.messageFn = func(context.Context, string, string) error { return notifyErr }
		eri.widgetFn = func(context.Context, executor.StatusWidgetRequest) (string, error) { return "", notifyErr }
		bus = &pubsubtest.FaultBus{PublishErr: notifyErr}
	}
	exec := executor.NewExecutor(t.TempDir(), eri, bus, "token", "example-owner", nil)
	bo := NewBuildObject("", nil).WithAuthority(spy, exec)
	return bo, eri
}

func ciFailEv(checkName, headSHA string) prwire.PRLifecycleEvent {
	return prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: checkName, HeadSHA: headSHA, Repo: "aerial", PRNumber: 42, Details: "test failure"}
}

func TestBuildObject_OnPREvent_RemediationDeferralAndRetry(t *testing.T) {
	t.Parallel()
	transportErr := errors.New("eri unavailable")

	tests := []struct {
		name             string
		ev               prwire.PRLifecycleEvent
		remediatedSHA    string
		firstDispatchErr error
		wantErr          bool
	}{
		{
			name:             "ci_failed skipped_active ignores active worker without failing or incrementing budget",
			ev:               ciFailEv("unit-tests", "abcdef1234"),
			remediatedSHA:    "abcdef1234",
			firstDispatchErr: eriwire.ErrDispatchActive,
			wantErr:          false,
		},
		{
			name:             "conflict skipped_active ignores active worker without failing",
			ev:               prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42},
			firstDispatchErr: eriwire.ErrDispatchActive,
			wantErr:          false,
		},
		{
			name:             "ci_failed transport error fails OnPREvent without consuming budget",
			ev:               ciFailEv("unit-tests", "abcdef1234"),
			remediatedSHA:    "abcdef1234",
			firstDispatchErr: transportErr,
			wantErr:          true,
		},
		{
			name:             "conflict transport error fails OnPREvent",
			ev:               prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42},
			firstDispatchErr: transportErr,
			wantErr:          true,
		},
		{
			name:             "ci_failed github api retryable error defers OnPREvent without failing",
			ev:               ciFailEv("unit-tests", "abcdef1234"),
			remediatedSHA:    "abcdef1234",
			firstDispatchErr: errors.New("github api request failed: connection reset"),
			wantErr:          false,
		},
		{
			name:             "conflict github api 500 error defers OnPREvent without failing",
			ev:               prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42},
			firstDispatchErr: &githubapi.StatusError{StatusCode: 500, Message: "github api returned status 500"},
			wantErr:          false,
		},
		{
			name:             "conflict github api non-retryable 403 error fails OnPREvent without deferral",
			ev:               prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42},
			firstDispatchErr: &githubapi.StatusError{StatusCode: 403, Message: "github api forbidden (status 403)"},
			wantErr:          true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &fakeStore{
				builds: []model.VanadisBuild{{ID: "b1", Status: statusRunning, ThreadID: "th-1"}},
				chunks: []model.VanadisChunk{{
					ID:            "c1",
					BuildID:       "b1",
					Status:        statusRunning,
					PRNumber:      42,
					Effort:        effortMedium,
					RemediatedSHA: tc.remediatedSHA,
				}},
			}
			bo, eri := newRemediationTestHarness(t, spy, tc.firstDispatchErr, nil)

			ctx := makeObjectMockContext(t, "b1")
			err := bo.OnPREvent(ctx, tc.ev)
			assert.Equal(t, tc.wantErr, err != nil)
			calls := spy.snapshotCalls()
			assert.Empty(t, pickCalls(calls, "IncrementChunkCIFailCount", ":", 0, 1))
			assert.Empty(t, pickCalls(calls, "FailChunk", ":", 0, 1))
			assert.Empty(t, eri.LastCancel)
		})
	}
}

func TestActionFailureAcceptedAndCompletionMutation(t *testing.T) {
	t.Parallel()

	// actionFailureAccepted branches
	cFailed := model.VanadisChunk{ID: "c1", Status: statusFailed, Mode: chunkModeAction, StallNudges: 1}
	assert.True(t, actionFailureAccepted(cFailed, statusRunning, "vanadis-c1-turn-1"))
	assert.True(t, actionFailureAccepted(cFailed, statusFailed, "vanadis-c1-turn-1"))
	assert.False(t, actionFailureAccepted(cFailed, statusRunning, "vanadis-c1-turn-0"))

	cRunning := model.VanadisChunk{ID: "c1", Status: statusRunning, Mode: chunkModeAction, StallNudges: 1}
	assert.True(t, actionFailureAccepted(cRunning, statusRunning, "vanadis-c1-turn-1"))

	// actionFailureAllowed PR-attached branches (CI remediation identities)
	cPR := model.VanadisChunk{ID: "c1", Status: statusPROpened, Mode: chunkModeAction, PRNumber: 12, StallNudges: 1}
	assert.True(t, actionFailureAccepted(cPR, statusRunning, ""))
	assert.True(t, actionFailureAccepted(cPR, statusRunning, "vanadis-c1-cifail-abc"))
	assert.True(t, actionFailureAccepted(cPR, statusRunning, "vanadis-conflict-c1"))
	assert.False(t, actionFailureAccepted(cPR, statusRunning, "stale-dispatch"))

	// dispatchCompletionMutation branches
	mFail := dispatchCompletionMutation(pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", Status: "failed", Error: "boom", DispatchID: "d1"})
	assert.NotNil(t, mFail)
	assert.Equal(t, "chunk_failed", mFail.Action)
	assert.Equal(t, "boom", mFail.Reason)
	assert.Equal(t, "d1", mFail.DispatchID)

	mComp := dispatchCompletionMutation(pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", Status: "completed", DispatchID: "d1"})
	assert.NotNil(t, mComp)
	assert.Equal(t, mutationActionCompleted, mComp.Action)

	mUnknown := dispatchCompletionMutation(pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", Status: "unknown"})
	assert.Nil(t, mUnknown)
}

func TestBuildObject_TransitionErrorPropagation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		handler string
		wantErr string
	}{
		{"create transition error propagates", "Create", "transition failed"},
		{"append transition error propagates", "AppendChunks", "transition failed"},
		{"update chunk transition error propagates", "UpdateChunk", "transition failed"},
		{"remove chunk transition error propagates", "RemoveChunk", "transition failed"},
		{"attach pr transition error propagates", "AttachPR", "transition failed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b1 := model.VanadisBuild{ID: "b-trans", Title: "Build", Objective: "Obj", Status: "running", ThreadID: "th-1"}
			c1 := model.VanadisChunk{ID: "c1", BuildID: "b-trans", Title: "Chunk 1", Instructions: "Inst 1", Status: "pending", Mode: "pr", Repo: "aerial", TargetFiles: []string{"pkg/a.go"}}
			c2 := model.VanadisChunk{ID: "c2", BuildID: "b-trans", ChunkIndex: 1, Title: "Chunk 2", Instructions: "Inst 2", Status: "pending", Mode: "pr", Repo: "aerial", DependsOn: []string{"c1"}, TargetFiles: []string{"pkg/b.go"}}
			st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1, c2})

			bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor(t.TempDir(), &mockEriClient{}, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
			bo.runtimeFactory = func(restate.ObjectContext) objectRuntime {
				rt := newFakeObjectRuntime("b-trans")
				rt.runStepErr = errors.New("transition failed")
				return rt
			}

			ctx := makeObjectMockContext(t, "b-trans")
			var err error
			switch tc.handler {
			case "Create":
				_, err = bo.Create(makeObjectMockContext(t, "b-trans-create"), CreateBuildRequest{ID: "b-trans-create", ThreadID: "th-1", Title: "Build", Objective: "Obj", Tier: 2, Chunks: []store.CreateChunkInput{
					{ID: "c1-create", Title: "Chunk 1", Repo: "aerial", Instructions: "Inst 1", DependsOn: []string{}, TargetFiles: []string{"pkg/a.go"}},
					{ID: "c2-create", Title: "Chunk 2", Repo: "aerial", Instructions: "Inst 2", DependsOn: []string{"c1-create"}, TargetFiles: []string{"pkg/b.go"}},
				}})
			case "AppendChunks":
				_, err = bo.AppendChunks(ctx, AppendChunksRequest{Chunks: []store.CreateChunkInput{{Title: "C3", Repo: "aerial", Instructions: "inst", DependsOn: []string{"c2"}, TargetFiles: []string{"pkg/c.go"}}}})
			case "UpdateChunk":
				_, err = bo.UpdateChunk(ctx, store.UpdateChunkRequest{ChunkRef: "c1", Title: "New Title"})
			case "RemoveChunk":
				err = bo.RemoveChunk(ctx, RemoveChunkRequest{ChunkRef: "c1"})
			case "AttachPR":
				_, err = bo.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", PRNumber: 101, Repo: "aerial"})
			}
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestBuildObject_AuthoritativeFailureContinuation(t *testing.T) {
	t.Parallel()

	// 1. A legacy failed build (no FailureIsolation) wakes once per new chunk
	// failure and never relaunches.
	bFailed := model.VanadisBuild{ID: "b-failed", Status: statusFailed, ThreadID: "th-1", Objective: "Test failure"}
	cFailed := model.VanadisChunk{ID: "c1", BuildID: "b-failed", Mode: chunkModeAction, Status: statusFailed, StallNudges: 1}
	st := seededStoreOnly(t, []model.VanadisBuild{bFailed}, []model.VanadisChunk{cFailed})
	bus := &deploymentEventRecorder{}
	var queuedPrompts []string
	eri := &mockEriClient{promptFn: func(_ context.Context, _, prompt string) error {
		queuedPrompts = append(queuedPrompts, prompt)
		return nil
	}}
	bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor("", eri, bus, "token", "example-owner", nil))

	out, err := bo.executeAuthoritativeTransition(context.Background(), "b-failed", &BuildMutationRequest{Action: "chunk_failed", ChunkID: "c1", DispatchID: "vanadis-c1-turn-1", Reason: "execution error"}, nil, nil, false)
	assert.NoError(t, err)
	assert.Equal(t, statusFailed, out.BuildStatus)
	assert.False(t, out.State.FailureIsolation)
	assert.Equal(t, map[string]bool{failureNotifyKey(cFailed): true}, out.State.FailureNotified)
	assert.Len(t, queuedPrompts, 1)
	assert.Contains(t, queuedPrompts[0], "[VANADIS CHUNK FAILED]")
	assert.Len(t, bus.events, 1)

	// Second run with the recorded ledger does not duplicate the wake
	queuedPrompts, bus.events = nil, nil
	out2, err2 := bo.executeAuthoritativeTransition(context.Background(), "b-failed", &BuildMutationRequest{Action: "chunk_failed", ChunkID: "c1", DispatchID: "vanadis-c1-turn-1"}, out.State, nil, true)
	assert.NoError(t, err2)
	assert.Equal(t, statusFailed, out2.BuildStatus)
	assert.Empty(t, queuedPrompts)
	assert.Empty(t, bus.events)

	// 2. FailMutation retry logic: returns nil when !failed but chunk was already failed and accepted
	bldAlreadyFailed := model.VanadisBuild{ID: "b-fail", Status: statusFailed}
	chkAlreadyFailed := model.VanadisChunk{ID: "c1", BuildID: "b-fail", Mode: chunkModeAction, Status: statusFailed, StallNudges: 1}
	storeRetryOk := seededStoreOnly(t, []model.VanadisBuild{bldAlreadyFailed}, []model.VanadisChunk{chkAlreadyFailed})
	boFailRetry := NewBuildObject("", nil).WithAuthority(storeRetryOk, nil)
	err = boFailRetry.failMutation(context.Background(), "b-fail", &BuildMutationRequest{Action: "chunk_failed", ChunkID: "c1", DispatchID: "vanadis-c1-turn-1"})
	assert.NoError(t, err)

	// 3. FailChunk's notify step no longer wakes; the persisted failure is
	// woken by reconcile, so a failing wake client surfaces as a retryable
	// error only after the failure is durable. The sibling keeps the build
	// running, and ClearState is never called on a running build.
	eriFail := &mockEriClient{promptFn: func(context.Context, string, string) error { return errors.New("prompt unavailable") }}
	execFail := executor.NewExecutor(t.TempDir(), eriFail, pubsubtest.NewMemoryBus(), "token", "example-owner", nil)
	bRunning := model.VanadisBuild{ID: "b-running", Status: "running", ThreadID: "th-1"}
	cAction := model.VanadisChunk{ID: "c1", BuildID: "b-running", Status: "running", Mode: chunkModeAction}
	cSibling := model.VanadisChunk{ID: "c2", BuildID: "b-running", ChunkIndex: 1, Status: "running", Mode: chunkModeAction}
	storeFailChunk := seededStoreOnly(t, []model.VanadisBuild{bRunning}, []model.VanadisChunk{cAction, cSibling})
	fakeRT := newFakeObjectRuntime("b-running")
	boFailChunk := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return fakeRT }).WithAuthority(storeFailChunk, execFail)
	ctxMock := makeObjectMockContext(t, "b-running")
	_, fErr := boFailChunk.FailChunk(ctxMock, model.FailChunkRequest{ChunkID: "c1", Reason: "hard error"})
	assert.ErrorContains(t, fErr, "prompt unavailable")
	assert.False(t, restate.IsTerminalError(fErr), "a failed wake must stay retryable")
	assert.Equal(t, map[string]string{"c1": statusFailed, "c2": statusRunning}, chunkStatuses(t, storeFailChunk, "b-running"))
	stored, chunks := loadBuild(t, storeFailChunk, "b-running")
	require.Len(t, chunks, 2)
	assert.Equal(t, statusRunning, stored.Status)
	assert.False(t, fakeRT.cleared, "ClearState must not be called on a running build")

	// 4. FailChunk success on failed build leaves fakeRT.cleared false (non-terminal failed state)
	eriSuccess := &mockEriClient{}
	execSuccess := executor.NewExecutor(t.TempDir(), eriSuccess, pubsubtest.NewMemoryBus(), "token", "example-owner", nil)
	cRunningPR := model.VanadisChunk{ID: "c1", BuildID: "b-failed", Mode: "pr", Repo: "aerial", Status: "running"}
	cRunningPR.PRNumber = 101
	storeFailChunkOk := seededStoreOnly(t, []model.VanadisBuild{bFailed}, []model.VanadisChunk{cRunningPR})
	fakeRTOk := newFakeObjectRuntime("b-failed")
	boFailChunkOk := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return fakeRTOk }).WithAuthority(storeFailChunkOk, execSuccess)
	ctxMockOk := makeObjectMockContext(t, "b-failed")
	respOk, fErrOk := boFailChunkOk.FailChunk(ctxMockOk, model.FailChunkRequest{ChunkID: "c1", Reason: "hard error"})
	assert.NoError(t, fErrOk)
	assert.True(t, respOk.Failed)
	assert.Equal(t, statusFailed, respOk.BuildStatus)
	assert.False(t, fakeRTOk.cleared, "ClearState must not be called when FailChunk succeeds on failed build")
	assert.Equal(t, map[string]string{"c1": statusFailed}, chunkStatuses(t, storeFailChunkOk, "b-failed"))
}

func TestRecordDeploymentPREvent(t *testing.T) {
	t.Parallel()
	web := &prwire.PRRolloutState{ExpectedJobs: []string{"web"}}
	worker := &prwire.PRRolloutState{ExpectedJobs: []string{"web", "worker"}, StartedJobs: []string{"worker"}}
	merged := model.VanadisChunk{ID: "c1", PRNumber: 1, Repo: "owner/repo", MergeSHA: "sha", Status: statusMerged}
	expired := model.VanadisChunk{ID: "c1", PRNumber: 1, Repo: "owner/repo", MergeSHA: "sha", Status: statusDeployFailed, Banner: "expired"}
	tests := []struct {
		name                   string
		chunk                  model.VanadisChunk
		rollout                *prwire.PRRolloutState
		writeErr               error
		wantErr                string
		wantStatus, wantBanner string
		wantRollout            *prwire.PRRolloutState
	}{
		{name: "start without snapshot", chunk: merged, wantStatus: statusDeploying},
		{name: "start with snapshot", chunk: merged, rollout: web, wantStatus: statusDeploying, wantRollout: web},
		{name: "snapshot write unavailable", chunk: merged, rollout: web, writeErr: errors.New("write unavailable"), wantErr: "write unavailable", wantStatus: statusMerged},
		{name: "duplicate start without evidence preserves failure", chunk: expired, wantStatus: statusDeployFailed, wantBanner: "expired"},
		{name: "additional job evidence preserves failure", chunk: expired, rollout: worker, wantStatus: statusDeployFailed, wantBanner: "expired", wantRollout: worker},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			chunk := tc.chunk
			chunk.BuildID = "b1"
			st := &fakeStore{builds: []model.VanadisBuild{{ID: "b1", Status: statusRunning, ThreadID: "th-1"}}, chunks: []model.VanadisChunk{chunk}, errs: map[string]error{"RecordPRRolloutState": tc.writeErr}}
			ev := prwire.PRLifecycleEvent{Event: prEventDeployStarted, Repo: "owner/repo", PRNumber: 1, MergeSHA: "sha", RolloutState: tc.rollout}
			_, err := (&BuildObject{store: st}).recordDeploymentPREvent(restatetest.MockRunContext{Context: context.Background()}, "b1", ev)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			got := st.chunkSnapshot("c1")
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantBanner, got.Banner)
			assert.Equal(t, tc.wantRollout, got.RolloutState)
		})
	}
}

// TestDeploymentDeadlineRepeatedMerge pins the ordering of a deploy start,
// a redelivered merge and the deadline expiry through the BuildObject
// wrappers: the repeated merge must not disarm the deadline.
func TestDeploymentDeadlineRepeatedMerge(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rt := &fakeObjectRuntime{key: "b", now: now}
	st := &fakeStore{builds: []model.VanadisBuild{{ID: "b", Status: statusRunning, ThreadID: "th-1"}}, chunks: []model.VanadisChunk{{ID: "c1", BuildID: "b", PRNumber: 1, Repo: "owner/repo", MergeSHA: "sha", Status: statusMerged}}}
	b := &BuildObject{store: st}
	ev := prwire.PRLifecycleEvent{Event: prEventDeployStarted, Repo: "owner/repo", PRNumber: 1, MergeSHA: "sha", OccurredAt: now}
	rc := restatetest.MockRunContext{Context: context.Background()}
	_, err := b.recordDeploymentPREvent(rc, "b", ev)
	require.NoError(t, err)
	require.NoError(t, b.armDeploymentStart(rt, "b", ev))
	require.Equal(t, now.Add(15*time.Minute), rt.attempts["c1"].Deadline)
	require.NoError(t, b.handlePREventType(rc, "b", "c1", "merged", prwire.PRLifecycleEvent{MergeSHA: "sha"}))
	require.Equal(t, statusMerged, st.chunkSnapshot("c1").Status)
	eri := &mockEriClient{}
	b.executor = &executor.Executor{EriClient: eri}
	rt.now = now.Add(15 * time.Minute)
	require.NoError(t, b.expireDeploymentDeadline(rt, deploygate.DeploymentDeadlineRequest{ChunkID: "c1", Revision: "sha", Generation: 1}))
	require.Equal(t, statusDeployFailed, st.chunkSnapshot("c1").Status)
	require.NotNil(t, eri.LastDispatch)
	require.True(t, rt.attempts["c1"].Delivered)
}

func TestBuildObject_PRRecoveryWidget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, event, parent string
		wantWidget          bool
	}{
		{"failed synchronize", "synchronize", "failed", true},
		{"failed opened", "opened", "failed", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededStoreOnly(t, []model.VanadisBuild{{ID: "b1", Status: tc.parent, ThreadID: "th-1"}},
				[]model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: "pr", Repo: "owner/repo", Status: "pr_opened", PRNumber: 12, HeadSHA: "old"}, {ID: "c2", BuildID: "b1", ChunkIndex: 1, Mode: "pr", Status: "failed"}})
			eri := &mockEriClient{}
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"state":"open","merged":false,"head":{"sha":"new"}}`))
			}))
			t.Cleanup(api.Close)
			exec := executor.NewExecutor("", eri, nil, "", "example-owner", nil)
			exec.GitHubAPIURL = api.URL
			exec.HTTPClient = api.Client()
			bo := NewBuildObject("", nil).WithAuthority(st, exec)
			err := bo.OnPREvent(makeObjectMockContext(t, "b1"), prwire.PRLifecycleEvent{Repo: "owner/repo", PRNumber: 12, Event: tc.event, HeadSHA: "new"})
			require.NoError(t, err)
			require.NotNil(t, eri.LastUpsertCard)
			require.Equal(t, progresscard.ColorError, eri.LastUpsertCard.AccentColor, "card=%+v", eri.LastUpsertCard)
			require.Len(t, eri.LastUpsertCard.Steps, 2, "card=%+v", eri.LastUpsertCard)
			require.Equal(t, cardwire.CardStageInProgress, eri.LastUpsertCard.Steps[0].Stage, "card=%+v", eri.LastUpsertCard)
		})
	}
}

// TestBuildObject_OnPREvent_UnattachedPRResolution covers only the OnPREvent
// wiring into prflow resolution; the resolution rules themselves live in
// prflow TestFlow_ResolveOrAttachPRChunk and executor TestValidateChunkPRAttachment.
func TestBuildObject_OnPREvent_UnattachedPRResolution(t *testing.T) {
	t.Parallel()
	const prBody = `{"state":"open","merged":false,"author_association":%q,"user":{"login":%q},` +
		`"body":"<!-- aerial-pr: {\"target_id\":\"th-1\",\"vanadis_chunk_id\":\"chunk-1\"} -->",` +
		`"head":{"sha":"sha-1","ref":"feat/aerial-pr-vanadis-chunk-1-abcdef","repo":{"fork":false,"full_name":"external/aerial"}},` +
		`"base":{"repo":{"full_name":"external/aerial"}}}`
	ev := prwire.PRLifecycleEvent{Event: "opened", Repo: "external/aerial", PRNumber: 101, Branch: "feat/aerial-pr-vanadis-chunk-1-abcdef"}
	chunks := []model.VanadisChunk{{ID: "chunk-1", BuildID: "b1", Mode: "pr", Status: statusRunning, Repo: "external/aerial", StartedAt: time.Unix(1700000000, 0).UTC()}}
	tests := []struct {
		name           string
		association    string
		author         string
		widgetErr      error
		attachErr      error
		ghStatus       int
		wantErr        string
		wantAttached   string
		wantWidgetSync bool
	}{
		{name: "verified PR attaches and syncs widget", association: "OWNER", author: "external", wantAttached: "chunk-1", wantWidgetSync: true},
		{name: "untrusted author association rejected", association: "NONE", author: "stranger"},
		{name: "widget sync failure still attaches", association: "OWNER", author: "external", widgetErr: errors.New("widget down"), wantAttached: "chunk-1"},
		{name: "github verification unavailable is not fatal", association: "OWNER", author: "external", ghStatus: http.StatusServiceUnavailable},
		{name: "attach error propagates", association: "OWNER", author: "external", attachErr: errors.New("attach unavailable"), wantErr: "attach unavailable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &fakeStore{builds: []model.VanadisBuild{{ID: "b1", Status: statusRunning, ThreadID: "th-1"}}, chunks: slices.Clone(chunks), errs: map[string]error{"AttachChunkPR": tc.attachErr}}
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.ghStatus != 0 {
					w.WriteHeader(tc.ghStatus)
				}
				fmt.Fprintf(w, prBody, tc.association, tc.author)
			}))
			t.Cleanup(api.Close)
			eri := &mockEriClient{widgetFn: func(context.Context, executor.StatusWidgetRequest) (string, error) { return "msg-1", tc.widgetErr }}
			exec := executor.NewExecutor(t.TempDir(), eri, nil, "token", "example-owner", api.Client())
			exec.GitHubAPIURL = api.URL
			bo := NewBuildObject("", nil).WithAuthority(spy, exec)

			err := bo.OnPREvent(makeObjectMockContext(t, "b1"), ev)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			calls := spy.snapshotCalls()
			attached := callArgs(calls, "AttachChunkPR")
			assert.Equal(t, tc.wantAttached, strings.Join(pickCalls(calls, "AttachChunkPR", "", 0), ""))
			assert.Empty(t, pickCalls(calls, "FailChunk", ":", 0, 1))
			if tc.wantAttached != "" {
				require.Len(t, attached, 1)
				assert.Equal(t, "101", attached[0][1])
				assert.Equal(t, "external/aerial", attached[0][2])
			}
			if tc.wantWidgetSync {
				assert.NotNil(t, eri.LastUpsertCard)
			}
		})
	}
}

type recordingChunkBus struct {
	pubsub.Bus

	mu       sync.Mutex
	subjects []string
	events   []pubsub.ExternalEvent
}

func (b *recordingChunkBus) Publish(_ context.Context, subject, _ string, data any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subjects = append(b.subjects, subject)
	if ev, ok := data.(pubsub.ExternalEvent); ok {
		b.events = append(b.events, ev)
	}
	return nil
}

// TestBuildObject_OnDispatchOutcome_CIFixupTurnEnded covers the OnDispatchOutcome
// routing for verdictless CI fix-up turns; the pause rules themselves live in
// prflow TestFlow_HandleCIRemediationTurnEnded.
func TestBuildObject_OnDispatchOutcome_CIFixupTurnEnded(t *testing.T) {
	t.Parallel()
	const (
		head      = "abcdef1234567"
		openPR    = `{"state":"open","merged":false,"head":{"sha":"abcdef1234567"}}`
		movedPR   = `{"state":"open","merged":false,"head":{"sha":"fedcba7654321"}}`
		pauseMsg  = "🛑 [aerial#42] CI fix-up turn ended without pushing a fix, recording an override, or calling fail_chunk. Chunk paused for a decision."
		buildWake = "[VANADIS BUILD FAILED]\nBuild encountered failures.\nChunk 1 failed: ci_remediation_no_outcome [c1]"
	)
	initialID := executor.CIRemediationDispatchID("c1", head, 2)
	resumeID := executor.CIRemediationResumeDispatchID("c1", head, 2)
	ciFailed := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Status: "ci_failed", PRNumber: 42, CIFailCount: 2, Repo: "aerial", Title: "Chunk 1"}
	tests := []struct {
		name, dispatchID, status, prBody string
		prStatus                         int
		wantTerminal                     bool
		wantFailReason, wantMsg          string
		wantPrompts                      []string
		wantGitHubCalls                  int32
		wantResumeDispatch               bool
	}{
		{"initial verdictless fix-up dispatches automatic resume", initialID, "completed", openPR, 200, false, "", "", nil, 1, true},
		{"resume fix-up on unchanged head pauses and wakes", resumeID, "completed", openPR, 200, false, "ci_remediation_no_outcome", pauseMsg, []string{buildWake}, 1, false},
		{"initial fix-up that pushed is a no-op", initialID, "completed", movedPR, 200, false, "", "", nil, 1, false},
		{"resume fix-up that pushed is a no-op", resumeID, "completed", movedPR, 200, false, "", "", nil, 1, false},
		{"stale attempt is a no-op", executor.CIRemediationDispatchID("c1", head, 1), "completed", openPR, 200, false, "", "", nil, 0, false},
		{"stale resume attempt is a no-op", executor.CIRemediationResumeDispatchID("c1", head, 1), "completed", openPR, 200, false, "", "", nil, 0, false},
		{"non-cifail dispatch keeps no-pr path", "vanadis-c1-turn-0", "completed", openPR, 200, false, "", "", nil, 0, false},
		{"conflict dispatch keeps no-pr path", executor.ConflictRemediationDispatchID("c1", head), "completed", openPR, 200, false, "", "", nil, 0, false},
		{"github client error is terminal", initialID, "completed", `{"message":"Forbidden"}`, 403, true, "", "", nil, 1, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "/repos/example-owner/aerial/pulls/42", r.URL.Path)
				w.WriteHeader(tc.prStatus)
				_, _ = w.Write([]byte(tc.prBody))
			}))
			t.Cleanup(api.Close)
			build := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "thread", Objective: "Fix CI"}
			pgStore := seededStoreOnly(t, []model.VanadisBuild{build}, []model.VanadisChunk{ciFailed})
			st := &faultStore{VanadisStore: pgStore}
			var prompts []string
			var widgetBanners []string
			eri := &mockEriClient{
				promptFn: func(_ context.Context, _, prompt string) error {
					prompts = append(prompts, prompt)
					return nil
				},
				widgetFn: func(_ context.Context, req executor.StatusWidgetRequest) (string, error) {
					widgetBanners = append(widgetBanners, req.Banner)
					return "w1", nil
				},
			}
			exec := executor.NewExecutor("", eri, &deploymentEventRecorder{}, "token", "example-owner", api.Client())
			exec.GitHubAPIURL = api.URL
			bo := NewBuildObject("", nil).WithAuthority(st, exec)
			bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return newFakeObjectRuntime("b1") }
			err := bo.OnDispatchOutcome(makeObjectMockContext(t, "b1"), pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", DispatchID: tc.dispatchID, Status: tc.status})
			assert.Equal(t, tc.wantTerminal, restate.IsTerminalError(err), err)
			if !tc.wantTerminal {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantFailReason, strings.Join(pickCalls(st.snapshotCalls(), "FailChunk", "", 1), ""))
			assert.Equal(t, tc.wantMsg, eri.LastMsgCont)
			assert.Equal(t, tc.wantPrompts, prompts)
			assert.Equal(t, tc.wantGitHubCalls, calls.Load())
			if tc.wantResumeDispatch {
				require.NotNil(t, eri.LastDispatch)
				assert.Equal(t, resumeID, eri.LastDispatch.ID)
				assert.False(t, eri.LastDispatch.SkipIfActive)
				assert.NotEmpty(t, widgetBanners)
			} else {
				assert.Nil(t, eri.LastDispatch)
			}
			_, chunks := loadBuild(t, pgStore, "b1")
			require.Len(t, chunks, 1)
			assert.Equal(t, 2, chunks[0].CIFailCount)
		})
	}
}

func TestBuildObject_OnDispatchOutcome_ConflictTurnEnded(t *testing.T) {
	t.Parallel()
	const (
		head      = "abcdef1234567"
		openPR    = `{"state":"open","merged":false,"head":{"sha":"abcdef1234567"}}`
		movedPR   = `{"state":"open","merged":false,"head":{"sha":"fedcba7654321"}}`
		pauseMsg  = "🛑 [aerial#42] Conflict remediation turn ended without pushing a new commit or calling fail_chunk. Chunk paused for a decision."
		buildWake = "[VANADIS BUILD FAILED]\nBuild encountered failures.\nChunk 1 failed: conflict_remediation_no_outcome [c1]"
	)
	initialID := executor.ConflictRemediationDispatchID("c1", head)
	resumeID := executor.ConflictRemediationResumeDispatchID("c1", head)
	conflictChunk := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: "pr", Status: "conflict", PRNumber: 42, HeadSHA: head, Repo: "aerial", Title: "Chunk 1"}
	tests := []struct {
		name, dispatchID, status, prBody string
		prStatus                         int
		wantTerminal                     bool
		wantFailReason, wantMsg          string
		wantPrompts                      []string
		wantGitHubCalls                  int32
		wantResumeDispatch               bool
	}{
		{"initial verdictless conflict turn dispatches automatic resume", initialID, "completed", openPR, 200, false, "", "", nil, 1, true},
		{"resume conflict turn on unchanged head pauses and wakes", resumeID, "completed", openPR, 200, false, "conflict_remediation_no_outcome", pauseMsg, []string{buildWake}, 1, false},
		{"initial conflict turn that pushed is a no-op", initialID, "completed", movedPR, 200, false, "", "", nil, 1, false},
		{"resume conflict turn that pushed is a no-op", resumeID, "completed", movedPR, 200, false, "", "", nil, 1, false},
		{"github client error is terminal", initialID, "completed", `{"message":"Forbidden"}`, 403, true, "", "", nil, 1, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "/repos/example-owner/aerial/pulls/42", r.URL.Path)
				w.WriteHeader(tc.prStatus)
				_, _ = w.Write([]byte(tc.prBody))
			}))
			t.Cleanup(api.Close)
			build := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "thread", Objective: "Resolve conflict"}
			pgStore := seededStoreOnly(t, []model.VanadisBuild{build}, []model.VanadisChunk{conflictChunk})
			st := &faultStore{VanadisStore: pgStore}
			var prompts []string
			var widgetBanners []string
			eri := &mockEriClient{
				promptFn: func(_ context.Context, _, prompt string) error {
					prompts = append(prompts, prompt)
					return nil
				},
				widgetFn: func(_ context.Context, req executor.StatusWidgetRequest) (string, error) {
					widgetBanners = append(widgetBanners, req.Banner)
					return "w1", nil
				},
			}
			exec := executor.NewExecutor("", eri, &deploymentEventRecorder{}, "token", "example-owner", api.Client())
			exec.GitHubAPIURL = api.URL
			bo := NewBuildObject("", nil).WithAuthority(st, exec)
			bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return newFakeObjectRuntime("b1") }
			err := bo.OnDispatchOutcome(makeObjectMockContext(t, "b1"), pubsub.DispatchOutcomeEvent{VanadisChunkID: "c1", DispatchID: tc.dispatchID, Status: tc.status})
			assert.Equal(t, tc.wantTerminal, restate.IsTerminalError(err), err)
			if !tc.wantTerminal {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantFailReason, strings.Join(pickCalls(st.snapshotCalls(), "FailChunk", "", 1), ""))
			assert.Equal(t, tc.wantMsg, eri.LastMsgCont)
			assert.Equal(t, tc.wantPrompts, prompts)
			assert.Equal(t, tc.wantGitHubCalls, calls.Load())
			if tc.wantResumeDispatch {
				require.NotNil(t, eri.LastDispatch)
				assert.Equal(t, resumeID, eri.LastDispatch.ID)
				assert.False(t, eri.LastDispatch.SkipIfActive)
				assert.NotEmpty(t, widgetBanners)
			} else {
				assert.Nil(t, eri.LastDispatch)
			}
		})
	}
}

func TestBuildObject_PassingCheckDuringConflictPreservesTurnEndedRecovery(t *testing.T) {
	t.Parallel()
	const (
		head   = "abcdef1234567"
		openPR = `{"state":"open","merged":false,"head":{"sha":"abcdef1234567","ref":"feat/aerial-pr-c1"}}`
	)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/example-owner/aerial/pulls/42", r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(openPR))
	}))
	t.Cleanup(api.Close)

	bld := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "thread", Objective: "Resolve conflict"}
	chunk := model.VanadisChunk{
		ID:       "c1",
		BuildID:  "b1",
		Mode:     "pr",
		Status:   statusConflict,
		Banner:   "Merge conflict detected",
		PRNumber: 42,
		HeadSHA:  head,
		Repo:     "aerial",
		Title:    "Chunk 1",
	}
	pgStore := seededStoreOnly(t, []model.VanadisBuild{bld}, []model.VanadisChunk{chunk})
	eri := &mockEriClient{}
	exec := executor.NewExecutor("", eri, &deploymentEventRecorder{}, "token", "example-owner", api.Client())
	exec.GitHubAPIURL = api.URL
	bo := NewBuildObject("", nil).WithAuthority(pgStore, exec)
	bo.runtimeFactory = func(restate.ObjectContext) objectRuntime { return newFakeObjectRuntime("b1") }

	// An in-flight passing CI check on the same head SHA must record the check
	// without clearing conflict status or banner.
	err := bo.OnPREvent(makeObjectMockContext(t, "b1"), prwire.PRLifecycleEvent{
		Event:      "check_updated",
		Repo:       "aerial",
		PRNumber:   42,
		HeadSHA:    head,
		CheckName:  "CI Gate",
		CheckState: "passed",
	})
	require.NoError(t, err)
	_, chunks := loadBuild(t, pgStore, "b1")
	require.Len(t, chunks, 1)
	assert.Equal(t, statusConflict, chunks[0].Status)
	assert.Equal(t, "Merge conflict detected", chunks[0].Banner)
	assert.Equal(t, map[string]string{"CI Gate": "passed"}, chunks[0].CIChecks)

	// When the initial conflict worker exits without pushing, recovery must
	// still see conflict status and dispatch the automatic resume.
	initialID := executor.ConflictRemediationDispatchID("c1", head)
	resumeID := executor.ConflictRemediationResumeDispatchID("c1", head)
	err = bo.OnDispatchOutcome(makeObjectMockContext(t, "b1"), pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     initialID,
		Status:         "completed",
	})
	require.NoError(t, err)
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, resumeID, eri.LastDispatch.ID)
	assert.False(t, eri.LastDispatch.SkipIfActive)

	// Pause the chunk via a second verdictless conflict turn on the unchanged head.
	err = bo.OnDispatchOutcome(makeObjectMockContext(t, "b1"), pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     resumeID,
		Status:         "completed",
	})
	require.NoError(t, err)
	pausedBuild, pausedChunks := loadBuild(t, pgStore, "b1")
	require.Len(t, pausedChunks, 1)
	assert.Equal(t, statusFailed, pausedChunks[0].Status)
	assert.Equal(t, "Chunk 1 failed: conflict_remediation_no_outcome", pausedChunks[0].Banner)
	assert.Equal(t, statusFailed, pausedBuild.Status)
	pausedAt := pausedChunks[0].CompletedAt
	require.False(t, pausedAt.IsZero())

	// A passing check arriving after the conflict pause on the same head SHA
	// must record the check without clearing failed status, banner, timestamp,
	// or reopening the failed build.
	err = bo.OnPREvent(makeObjectMockContext(t, "b1"), prwire.PRLifecycleEvent{
		Event:      "check_updated",
		Repo:       "aerial",
		PRNumber:   42,
		HeadSHA:    head,
		CheckName:  "Lint",
		CheckState: "passed",
	})
	require.NoError(t, err)
	afterBuild, afterChunks := loadBuild(t, pgStore, "b1")
	require.Len(t, afterChunks, 1)
	assert.Equal(t, statusFailed, afterChunks[0].Status)
	assert.Equal(t, "Chunk 1 failed: conflict_remediation_no_outcome", afterChunks[0].Banner)
	assert.True(t, afterChunks[0].CompletedAt.Equal(pausedAt), "completed_at changed from %v to %v", pausedAt, afterChunks[0].CompletedAt)
	assert.Equal(t, map[string]string{"CI Gate": "passed", "Lint": "passed"}, afterChunks[0].CIChecks)
	assert.Equal(t, statusFailed, afterBuild.Status)
}

func TestBuildObject_ActionRepairDeploy_BumpsGenerationAndRetriesDispatch(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "th-1", Objective: "Repair and verify"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: statusPROpened, StallNudges: 0, Title: "Verify", Instructions: "Verify repair"}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})

	var dispatched []string
	var prompts []string
	var failNext atomic.Bool
	eri := &mockEriClient{
		dispatchFn: func(_ context.Context, req eriwire.BrainDispatchRequest) error {
			dispatched = append(dispatched, req.ID)
			prompts = append(prompts, req.Prompt)
			if failNext.Swap(false) {
				return errors.New("eri unavailable")
			}
			return nil
		},
	}
	rt := newFakeObjectRuntime("b1")
	rt.launched = map[string]bool{"c1": true}
	bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
	ctx := makeObjectMockContext(t, "b1")

	// Resume 1 opened repair PR #7 and finished while CI/deploy is active: defer auto-resume.
	require.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     "vanadis-c1-turn-0-resume-1",
		Status:         statusCompleted,
	}))
	assert.Empty(t, dispatched)

	// Deploy succeeds, but the first eri dispatch attempt fails transiently.
	failNext.Store(true)
	err := bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_success", Repo: "owner/repo", PRNumber: 7})
	require.ErrorContains(t, err, "eri unavailable")
	assert.Equal(t, []string{"vanadis-c1-turn-1"}, dispatched)
	assert.False(t, rt.launched["dispatch:vanadis-c1-turn-1"], "failed dispatch must not mark generation launched")

	_, chunks := loadBuild(t, st, "b1")
	require.Len(t, chunks, 1)
	assert.Equal(t, statusRunning, chunks[0].Status)
	assert.Equal(t, 1, chunks[0].StallNudges)
	assert.Equal(t, 7, chunks[0].PRNumber)

	// Retry via Reconcile dispatches generation 1 and marks it launched.
	res, err := bo.Reconcile(ctx, ReconcileBuildRequest{Reason: "retry"})
	require.NoError(t, err)
	assert.Equal(t, []string{"c1"}, res.LaunchedChunks)
	assert.Equal(t, []string{"vanadis-c1-turn-1", "vanadis-c1-turn-1"}, dispatched)
	assert.Contains(t, prompts[1], "[VANADIS REPAIR PR DEPLOYED]")
	assert.Contains(t, prompts[1], "owner/repo#7")
	assert.Contains(t, prompts[1], "/tmp/vanadis-c1/checkpoint.md")
	assert.True(t, rt.launched["dispatch:vanadis-c1-turn-1"])

	// Replayed deploy_success is a no-op and never bumps generation again.
	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_success", Repo: "owner/repo", PRNumber: 7}))
	assert.Len(t, dispatched, 2)
	_, chunks = loadBuild(t, st, "b1")
	assert.Equal(t, 1, chunks[0].StallNudges)

	// Attach a second repair PR #8: chunk returns to pr_opened without relaunching.
	_, err = bo.AttachPR(ctx, store.AttachChunkPRRequest{ChunkID: "c1", Repo: "owner/repo", PRNumber: 8})
	require.NoError(t, err)
	assert.Len(t, dispatched, 2)
	_, chunks = loadBuild(t, st, "b1")
	assert.Equal(t, statusPROpened, chunks[0].Status)
	assert.Equal(t, 8, chunks[0].PRNumber)
	assert.Equal(t, 1, chunks[0].StallNudges)

	// Second repair PR deploys: generation bumps 1 -> 2 and dispatches vanadis-c1-turn-2.
	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_success", Repo: "owner/repo", PRNumber: 8}))
	assert.Equal(t, []string{"vanadis-c1-turn-1", "vanadis-c1-turn-1", "vanadis-c1-turn-2"}, dispatched)
	assert.Contains(t, prompts[2], "owner/repo#8")
	assert.True(t, rt.launched["dispatch:vanadis-c1-turn-2"])

	// CompleteChunk verdict for generation 2 succeeds regardless of attached PRNumber.
	verdict, err := bo.CompleteChunk(ctx, CompleteChunkRequest{
		BuildID:    "b1",
		ChunkID:    "c1",
		DispatchID: "vanadis-c1-turn-2",
		Summary:    "second repair verified",
	})
	require.NoError(t, err)
	assert.True(t, verdict.Completed)
	assert.Equal(t, "completed", verdict.Status)
}

func TestBuildObject_SweptActionRepairDeploy_DispatchesNextGeneration(t *testing.T) {
	t.Parallel()
	mergeBase := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	b1 := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "th-1", Objective: "Sweep action repair"}
	earlier := model.VanadisChunk{
		ID:           "c1",
		BuildID:      "b1",
		ChunkIndex:   0,
		Mode:         chunkModeAction,
		Repo:         "owner/repo",
		PRNumber:     7,
		Status:       statusMerged,
		StallNudges:  0,
		Title:        "Verify earlier repair",
		Instructions: "Run live check",
		CompletedAt:  mergeBase,
	}
	later := model.VanadisChunk{
		ID:          "c2",
		BuildID:     "b1",
		ChunkIndex:  1,
		Mode:        "pr",
		Repo:        "owner/repo",
		PRNumber:    9,
		Status:      statusDeploying,
		Title:       "Later PR",
		CompletedAt: mergeBase.Add(time.Hour),
	}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{earlier, later})

	var dispatched []string
	eri := &mockEriClient{
		dispatchFn: func(_ context.Context, req eriwire.BrainDispatchRequest) error {
			dispatched = append(dispatched, req.ID)
			return nil
		},
	}
	rt := newFakeObjectRuntime("b1")
	rt.launched = map[string]bool{"c1": true, "c2": true}
	bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))

	err := bo.OnPREvent(makeObjectMockContext(t, "b1"), prwire.PRLifecycleEvent{
		Event:    "deploy_success",
		Repo:     "owner/repo",
		PRNumber: 9,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"vanadis-c1-turn-1"}, dispatched)
	assert.True(t, rt.launched["dispatch:vanadis-c1-turn-1"])

	_, chunks := loadBuild(t, st, "b1")
	require.Len(t, chunks, 2)
	assert.Equal(t, statusRunning, chunks[0].Status)
	assert.Equal(t, 1, chunks[0].StallNudges)
	assert.Equal(t, statusCompleted, chunks[1].Status)
}

func TestBuildObject_ActionRepairDeploy_InFlightTurnKeepsVerdict(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "th-1", Objective: "Wait through deploy"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: statusDeploying, StallNudges: 0, Title: "Verify", Instructions: "Verify repair"}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})

	var dispatched []string
	eri := &mockEriClient{
		dispatchFn: func(_ context.Context, req eriwire.BrainDispatchRequest) error {
			dispatched = append(dispatched, req.ID)
			return nil
		},
	}
	eri.SimulateActive = true
	eri.ActiveDispatchID = "vanadis-c1-turn-0-resume-1"
	rt := newFakeObjectRuntime("b1")
	rt.launched = map[string]bool{"c1": true}
	bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
	ctx := makeObjectMockContext(t, "b1")

	// Deploy completes while resume-1 is still active waiting through deploy.
	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_success", Repo: "owner/repo", PRNumber: 7}))
	assert.Empty(t, dispatched, "must not launch a duplicate turn while the repair turn is still active")

	_, chunks := loadBuild(t, st, "b1")
	require.Len(t, chunks, 1)
	assert.Equal(t, statusRunning, chunks[0].Status)
	assert.Equal(t, 0, chunks[0].StallNudges, "must preserve active turn generation so its verdict stays valid")

	// The waiting turn delivers its verdict and completes the chunk cleanly.
	verdict, err := bo.CompleteChunk(ctx, CompleteChunkRequest{
		BuildID:    "b1",
		ChunkID:    "c1",
		DispatchID: "vanadis-c1-turn-0-resume-1",
		Summary:    "verified after waiting for deploy",
	})
	require.NoError(t, err)
	assert.True(t, verdict.Completed)
	assert.Equal(t, "completed", verdict.Status)
}

func TestBuildObject_ActionDeployFailure_DispatchesCountedGeneration(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "th-1", Objective: "Recover deploy failure"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: statusDeploying, StallNudges: 0, Title: "Verify", Instructions: "Verify repair"}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})

	var dispatched []string
	eri := &mockEriClient{
		dispatchFn: func(_ context.Context, req eriwire.BrainDispatchRequest) error {
			dispatched = append(dispatched, req.ID)
			return nil
		},
	}
	rt := newFakeObjectRuntime("b1")
	rt.launched = map[string]bool{"c1": true}
	bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
	ctx := makeObjectMockContext(t, "b1")

	// Resume 1 ended during deploying (deferred); now deploy_failed arrives.
	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_failed", Repo: "owner/repo", PRNumber: 7, JobName: "synapse", Details: "crashloop"}))
	assert.Equal(t, []string{"vanadis-c1-turn-1"}, dispatched)

	_, chunks := loadBuild(t, st, "b1")
	require.Len(t, chunks, 1)
	assert.Equal(t, statusDeployFailed, chunks[0].Status)
	assert.Equal(t, 1, chunks[0].StallNudges)

	// Redelivery of deploy_failed does not double-bump generation.
	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{Event: "deploy_failed", Repo: "owner/repo", PRNumber: 7, JobName: "synapse", Details: "crashloop"}))
	assert.Equal(t, []string{"vanadis-c1-turn-1", "vanadis-c1-turn-1"}, dispatched)
	_, chunks = loadBuild(t, st, "b1")
	assert.Equal(t, 1, chunks[0].StallNudges)

	// Ending the deploy-failure turn without submitting another repair PR triggers counted resume 1.
	require.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     "vanadis-c1-turn-1",
		Status:         statusCompleted,
	}))
	assert.Equal(t, []string{"vanadis-c1-turn-1", "vanadis-c1-turn-1", "vanadis-c1-turn-1-resume-1"}, dispatched)

	// Exhausting resume 12 in deploy_failed fails the chunk as RESUMABLE instead of stranding.
	require.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     "vanadis-c1-turn-1-resume-12",
		Status:         statusCompleted,
	}))
	_, chunks = loadBuild(t, st, "b1")
	assert.Equal(t, statusFailed, chunks[0].Status)
}

func TestBuildObject_ActionDeployFailure_ActiveTurnReceivesEvidenceOnResume(t *testing.T) {
	t.Parallel()
	b1 := model.VanadisBuild{ID: "b1", Status: statusRunning, ThreadID: "th-1", Objective: "Recover deploy failure"}
	c1 := model.VanadisChunk{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: statusDeploying, StallNudges: 0, Title: "Verify", Instructions: "Verify repair"}
	st := seededStoreOnly(t, []model.VanadisBuild{b1}, []model.VanadisChunk{c1})

	var dispatched []eriwire.BrainDispatchRequest
	eri := &mockEriClient{
		dispatchFn: func(_ context.Context, req eriwire.BrainDispatchRequest) error {
			dispatched = append(dispatched, req)
			return nil
		},
	}
	eri.SimulateActive = true
	eri.ActiveDispatchID = "vanadis-c1-turn-0"

	rt := newFakeObjectRuntime("b1")
	rt.launched = map[string]bool{"c1": true}
	bo := NewBuildObject("", nil, func(restate.ObjectContext) objectRuntime { return rt }).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))
	ctx := makeObjectMockContext(t, "b1")

	require.NoError(t, bo.OnPREvent(ctx, prwire.PRLifecycleEvent{
		Event:        "deploy_failed",
		Repo:         "owner/repo",
		PRNumber:     7,
		JobName:      "synapse",
		Details:      "crashloop",
		RolloutState: &prwire.PRRolloutState{JobStates: map[string]string{"synapse": "failed"}},
	}))
	assert.Empty(t, dispatched, "must not bump or launch a duplicate turn while the action turn is active")

	_, chunks := loadBuild(t, st, "b1")
	require.Len(t, chunks, 1)
	assert.Equal(t, statusDeployFailed, chunks[0].Status)
	assert.Equal(t, 0, chunks[0].StallNudges)

	// When the active turn ends without a verdict, the next automatic resume carries the failure and rollout state.
	require.NoError(t, bo.OnDispatchOutcome(ctx, pubsub.DispatchOutcomeEvent{
		VanadisChunkID: "c1",
		DispatchID:     "vanadis-c1-turn-0",
		Status:         statusCompleted,
	}))
	require.Len(t, dispatched, 1)
	assert.Equal(t, "vanadis-c1-turn-0-resume-1", dispatched[0].ID)
	assert.Contains(t, dispatched[0].Prompt, "[VANADIS ACTION REPAIR DEPLOY FAILED]")
	assert.Contains(t, dispatched[0].Prompt, "Deployment failed for synapse: crashloop")
	assert.Contains(t, dispatched[0].Prompt, `Last recorded rollout state: {"job_states":{"synapse":"failed"}}`)
}

type agentRecordingEriClient struct {
	*mockEriClient

	statusAgents []string
}

func (a *agentRecordingEriClient) DispatchStatus(ctx context.Context, chunkID string) (executor.DispatchSessionStatus, error) {
	a.statusAgents = append(a.statusAgents, ericlient.AgentFromContext(ctx))
	return a.mockEriClient.DispatchStatus(ctx, chunkID)
}

func TestBuildObject_ActionRepairDeploy_ScopesDispatchStatusToBuildOwner(t *testing.T) {
	t.Parallel()
	mergeBase := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		targetID  string
		chunks    []model.VanadisChunk
		wantAgent string
	}{
		{
			name:     "direct action repair deploy wraps build owner",
			targetID: "c1",
			chunks: []model.VanadisChunk{{
				ID:          "c1",
				BuildID:     "b1",
				Mode:        chunkModeAction,
				Repo:        "owner/repo",
				PRNumber:    7,
				Status:      statusDeploying,
				StallNudges: 0,
				Title:       "Verify repair",
			}},
			wantAgent: "calibarn",
		},
		{
			name:     "swept action repair deploy wraps build owner",
			targetID: "c2",
			chunks: []model.VanadisChunk{
				{
					ID:          "c1",
					BuildID:     "b1",
					ChunkIndex:  0,
					Mode:        chunkModeAction,
					Repo:        "owner/repo",
					PRNumber:    7,
					Status:      statusMerged,
					StallNudges: 0,
					Title:       "Verify earlier repair",
					CompletedAt: mergeBase,
				},
				{
					ID:          "c2",
					BuildID:     "b1",
					ChunkIndex:  1,
					Mode:        "pr",
					Repo:        "owner/repo",
					PRNumber:    9,
					Status:      statusDeploying,
					Title:       "Later PR",
					CompletedAt: mergeBase.Add(time.Hour),
				},
			},
			wantAgent: "calibarn",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b1 := model.VanadisBuild{ID: "b1", Agent: "calibarn", Status: statusRunning, ThreadID: "th-1", Objective: "Owner scoping"}
			st := seededStoreOnly(t, []model.VanadisBuild{b1}, tc.chunks)
			inner := &mockEriClient{}
			inner.SimulateActive = true
			inner.ActiveDispatchID = "vanadis-c1-turn-0-resume-1"
			eri := &agentRecordingEriClient{mockEriClient: inner}
			bo := NewBuildObject("", nil).WithAuthority(st, executor.NewExecutor("", eri, pubsubtest.NewMemoryBus(), "token", "example-owner", nil))

			// Incoming context deliberately omits the build owner agent, matching cross-build reconcile mutations.
			err := bo.completePRDeploymentMutation(context.Background(), "b1", &BuildMutationRequest{
				Action:  "chunk_deploy_success",
				ChunkID: tc.targetID,
			})
			require.NoError(t, err)
			assert.Equal(t, []string{tc.wantAgent}, eri.statusAgents)

			_, gotChunks := loadBuild(t, st, "b1")
			require.NotEmpty(t, gotChunks)
			assert.Equal(t, statusRunning, gotChunks[0].Status)
			assert.Equal(t, 0, gotChunks[0].StallNudges, "owner-scoped active turn check must preserve generation")
		})
	}
}
