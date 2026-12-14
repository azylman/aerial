package prstate

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/server"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// stateCapture records whether the dark service persisted Restate K/V state
// and what it saved. State assertions use hand-derived literals, never the
// values the service computed.
type stateCapture[T any] struct {
	setCalled bool
	saved     T
	sends     *sendCapture
}

// sentCall is one Restate one-way send: target, handler, payload, and
// whether it carried a delay option.
type sentCall struct {
	service string
	key     string
	method  string
	input   any
	delayed bool
}

// sendCapture records every restate.ObjectSend in call order. ObjectSend
// resolves the client (Object) and sends on it immediately, so each Send
// completes the most recent Object call.
type sendCapture struct {
	mu    sync.Mutex
	calls []sentCall
}

func (c *sendCapture) record(args mock.Arguments) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, sentCall{service: args.String(0), key: args.String(1), method: args.String(2)})
}

func (c *sendCapture) complete(input any, delayed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last := &c.calls[len(c.calls)-1]
	last.input = input
	last.delayed = delayed
}

func (c *sendCapture) snapshot() []sentCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sentCall(nil), c.calls...)
}

// captureSends stubs restate.ObjectSend on mc. Every expectation is Maybe so
// handlers that send nothing pass too; rows assert the exact send list.
func captureSends(t *testing.T, mc *mocks.MockContext) *sendCapture {
	t.Helper()
	rec := &sendCapture{}
	client := mocks.NewMockClient(t)
	invocation := mocks.NewMockInvocation(t)
	mc.On("Object", mock.Anything, mock.Anything, mock.Anything).Run(rec.record).Return(client).Maybe()
	client.On("Send", mock.Anything).Run(func(args mock.Arguments) { rec.complete(args.Get(0), false) }).Return(invocation).Maybe()
	client.On("Send", mock.Anything, mock.Anything).Run(func(args mock.Arguments) { rec.complete(args.Get(0), true) }).Return(invocation).Maybe()
	return rec
}

// newStateMock stubs the Restate K/V surface for one dark handler call: Get
// returns existing (nil for first touch), Set records the save. Get is Maybe
// because malformed events return before loading; Set is Maybe because
// drop/absorb/idempotent dispositions must not persist.
func newStateMock[T any](t *testing.T, existing T) (*mocks.MockContext, *stateCapture[T]) {
	t.Helper()
	mc := mocks.NewMockContext(t)
	rec := &stateCapture[T]{sends: captureSends(t, mc)}
	mc.On("Key").Return("azylman/aerial").Maybe()
	mc.On("Get", "state", mock.Anything).Run(func(args mock.Arguments) {
		if pp, ok := args.Get(1).(*T); ok && pp != nil {
			*pp = existing
		}
	}).Return(true, nil).Maybe()
	mc.On("Set", "state", mock.Anything).Run(func(args mock.Arguments) {
		rec.setCalled = true
		if saved, ok := args.Get(1).(T); ok {
			rec.saved = saved
		}
	}).Maybe()
	return mc, rec
}

// newStateMockContext stubs the Restate K/V surface returning only the MockContext
// for handlers where stateCapture is not needed.
func newStateMockContext[T any](t *testing.T, existing T) *mocks.MockContext {
	t.Helper()
	mc := mocks.NewMockContext(t)
	captureSends(t, mc)
	mc.On("Key").Return("azylman/aerial").Maybe()
	mc.On("Get", "state", mock.Anything).Run(func(args mock.Arguments) {
		if pp, ok := args.Get(1).(*T); ok && pp != nil {
			*pp = existing
		}
	}).Return(true, nil).Maybe()
	mc.On("Set", "state", mock.Anything).Maybe()
	return mc
}

// stubRunContext is the hermetic restate.RunContext for executing Run
// closures in mocks.
type stubRunContext struct {
	context.Context
}

func (stubRunContext) Log() *slog.Logger         { return slog.Default() }
func (stubRunContext) Request() *restate.Request { return nil }

// runCapture records whether a journaled restate.Run executed.
type runCapture struct {
	ran bool
}

// stubRun executes every restate.Run closure once, whatever run options the
// step passes (the mock flattens them into arguments, arity 2-6). A closure
// error stands in for exhausted retries and returns terminal; keepTerminal
// keeps a terminal closure error's code, matching Restate, which never
// retries a terminal error.
func stubRun(mc *mocks.MockContext, keepTerminal bool) *runCapture {
	rec := &runCapture{}
	run := func(fn func(restate.RunContext) (any, error), output any, _ ...restate.RunOption) restate.TerminalError {
		rec.ran = true
		res, err := fn(stubRunContext{Context: context.Background()})
		switch {
		case err != nil && keepTerminal && restate.IsTerminalError(err):
			return restate.AsTerminalError(err)
		case err != nil && keepTerminal:
			return restate.TerminalErrorf("retries exhausted: %v", err)
		case err != nil:
			return restate.TerminalErrorf("%v", err)
		}
		if out := reflect.ValueOf(output); res != nil && out.Kind() == reflect.Pointer && !out.IsNil() {
			out.Elem().Set(reflect.ValueOf(res))
		}
		return nil
	}
	for arity := 2; arity <= 6; arity++ {
		mc.On("Run", slices.Repeat([]any{mock.Anything}, arity)...).Return(run).Maybe()
	}
	return rec
}

// TestAfterCommitSkipsInvalidState pins that an unkeyed state never sends.
func TestAfterCommitSkipsInvalidState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		state *PRState
	}{
		{name: "nil state", state: nil},
		{name: "zero pr number", state: &PRState{Repo: "azylman/aerial"}},
		{name: "empty repo", state: &PRState{PRNumber: 101}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			sends := captureSends(t, mc)
			NewPRObjectService().afterCommit(restate.WithMockContext(mc), tc.state)
			require.Empty(t, sends.snapshot())
		})
	}
}

// errKVUnavailable is the hermetic Restate K/V failure for error-path rows.
var errKVUnavailable = errors.New("kv unavailable")

// newStateErrorMock stubs a failing Restate K/V Get: every handler must
// surface the error and persist nothing.
func newStateErrorMock(t *testing.T) *mocks.MockContext {
	t.Helper()
	mc := mocks.NewMockContext(t)
	mc.On("Get", "state", mock.Anything).Return(false, restate.ToTerminalError(errKVUnavailable))
	return mc
}

// stateKV builds one row's K/V mock: noKV rows get a bare context (the
// handler must reject the input before touching K/V), kvFail rows a failing
// Get, the rest load existing (nil for first touch). The capture and its
// send recorder are never nil, so rows assert them unconditionally.
func stateKV[T any](t *testing.T, existing T, kvFail, noKV bool) (*mocks.MockContext, *stateCapture[T]) {
	t.Helper()
	switch {
	case noKV:
		return mocks.NewMockContext(t), &stateCapture[T]{sends: &sendCapture{}}
	case kvFail:
		return newStateErrorMock(t), &stateCapture[T]{sends: &sendCapture{}}
	}
	return newStateMock(t, existing)
}

// prKV is stateKV for PRObject rows.
func prKV(t *testing.T, existing *PRState, kvFail, noKV bool) (*mocks.MockContext, *stateCapture[*PRState]) {
	t.Helper()
	return stateKV(t, existing, kvFail, noKV)
}

// repoKV is stateKV for RepoObject rows.
func repoKV(t *testing.T, existing *RepoState, kvFail bool) (*mocks.MockContext, *stateCapture[*RepoState]) {
	t.Helper()
	return stateKV(t, existing, kvFail, false)
}

// sortedHandlerNames joins reflected handler names for exact surface pins.
func sortedHandlerNames(def restate.ServiceDefinition) string {
	names := make([]string, 0, len(def.Handlers()))
	for name := range def.Handlers() {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// TestRegisterPRStateServices pins registration with nil services: the
// frozen service names the synapse ingress invoker defaults to and the exact
// PRObject and RepoObject handler surfaces.
func TestRegisterPRStateServices(t *testing.T) {
	t.Parallel()
	gotPR, gotRepo := RegisterPRStateServices(server.NewRestate(), nil, nil)
	require.NotNil(t, gotPR)
	require.NotNil(t, gotRepo)
	assert.Equal(t, "PRObject", gotPR.ServiceName())
	assert.Equal(t, "RepoObject", gotRepo.ServiceName())
	assert.Equal(t, "GetDeployView,HandleApprovalPassed,HandleAutoMergeDisarmed,HandleAutoMergeStallCheck,HandleBranchConflict,HandleBuildMetadataRefresh,HandleCIRecovered,HandleCheckFailed,HandleCheckPassed,HandleCheckRerunRequested,HandleCheckRollout,HandleCheckStatus,HandleClosed,HandleCollaboratorAlert,HandleConflict,HandleDeployAlert,HandleDeployAttemptFailed,HandleDeployFailed,HandleDeployFailureDeadline,HandleDeploySuccess,HandleHeadRefMissing,HandleKustomizationRequested,HandleMainAdvanced,HandleMainWorkflowRun,HandleMerged,HandleOpened,HandleReadyForReview,HandleReopened,HandleSelfRegistered,HandleSynchronized,Register,RetryEriEffect,RetryFactEffect,RetryFluxReconcile,RetryReadiness", sortedHandlerNames(restate.Reflect(gotPR)))
	assert.Equal(t, "HandleAutoUpdate,HandleCheckRunBySHA,HandleDeployAlertBySHA,HandleGitPush,HandleHeldExpiry,HandleHeldReplay,HandleImagePromotion,HandleMainPush,HandleMainWorkflowRunBySHA,HandlePRIndex,HandlePushBySHA,HandleUntrackedReconcile,HandleWorkflowRerun,HandleWorkflowRunBySHA,ResolvePRBySHA", sortedHandlerNames(restate.Reflect(gotRepo)))
}

// TestPRObjectService_DarkHandlers proves the forwarding and first-touch
// persistence wiring through representative handlers: applied events persist
// state exactly once with no external effects.
func TestPRObjectService_DarkHandlers(t *testing.T) {
	t.Parallel()
	ev := PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Event: "check_failed"}
	prMc03, prRec03 := newStateMock[*PRState](t, nil)
	prMc04, prRec04 := newStateMock[*PRState](t, nil)
	prMc06, prRec06 := newStateMock[*PRState](t, nil)
	prMc07, prRec07 := newStateMock[*PRState](t, nil)
	prMc08, prRec08 := newStateMock[*PRState](t, nil)
	// Rollout events drop for an untracked PR, so their rows seed a PR
	// opened on the event head (TestPRObjectService_UntrackedRollout pins
	// the drop).
	prMc11, prRec11 := newStateMock(t, svcRow("abc123", "", RegistryStatusOpen, TerminalNone))
	tests := []struct {
		name         string
		got          error
		rec          *stateCapture[*PRState]
		wantSet      bool
		wantTerminal TerminalState
		wantGen      uint64
	}{
		{name: "check rerun requested applies", got: NewPRObjectService().HandleCheckRerunRequested(restate.WithMockContext(prMc03), ev), rec: prRec03, wantSet: true},
		{name: "collaborator alert applies", got: NewPRObjectService().HandleCollaboratorAlert(restate.WithMockContext(prMc04), ev), rec: prRec04, wantSet: true},
		{name: "merged applies", got: NewPRObjectService().HandleMerged(restate.WithMockContext(prMc06), ev), rec: prRec06, wantSet: true, wantTerminal: TerminalMerged},
		{name: "closed applies", got: NewPRObjectService().HandleClosed(restate.WithMockContext(prMc07), ev), rec: prRec07, wantSet: true, wantTerminal: TerminalClosed},
		{name: "reopened applies", got: NewPRObjectService().HandleReopened(restate.WithMockContext(prMc08), ev), rec: prRec08, wantSet: true},
		{name: "kustomization requested applies", got: NewPRObjectService().HandleKustomizationRequested(restate.WithMockContext(prMc11), ev), rec: prRec11, wantSet: true, wantGen: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.got, "handler returned error")
			require.Equal(t, tc.wantSet, tc.rec.setCalled, "setCalled")
			if tc.wantSet {
				require.NotNil(t, tc.rec.saved)
				require.Equal(t, "azylman/aerial", tc.rec.saved.Repo, "saved identity repo")
				require.Equal(t, 101, tc.rec.saved.PRNumber, "saved identity PR")
				if tc.wantTerminal != TerminalNone {
					require.Equal(t, tc.wantTerminal, tc.rec.saved.Terminal, "saved terminal")
				}
				if tc.wantGen != 0 {
					require.Equal(t, tc.wantGen, tc.rec.saved.GateGeneration, "saved gate generation")
				}
			}
		})
	}
}

// TestPRObjectService_HandleCheckFailed pins the check-failed handler end to
// end: granular check recording, the shared stale-drop and terminal-absorbing
// guards, malformed input dropping before K/V, K/V failures surfacing, and
// the stored owner surviving lifecycle agent hints (an event agent only
// fills an empty slot).
func TestPRObjectService_HandleCheckFailed(t *testing.T) {
	t.Parallel()
	staleState := &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "aaa111"}
	terminalState := &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "aaa111", Terminal: TerminalMerged}
	reopenedState := &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "aaa111", Terminal: TerminalMerged}
	ownedState := func() *PRState { return &PRState{Repo: "azylman/aerial", PRNumber: 101, Agent: "agent-alpha"} }
	tests := []struct {
		name         string
		existing     *PRState
		ev           PREvent
		kvFail       bool
		noKV         bool
		wantErr      bool
		wantSet      bool
		wantFailedCI string
		wantActive   bool
		wantRobo     bool
		wantAgent    string
	}{
		{name: "non-roborev check failure", ev: checkFailedEv(101, "abc123", "ci/lint", ""), wantSet: true, wantFailedCI: "abc123", wantActive: true},
		{name: "roborev check failure", ev: checkFailedEv(101, "abc123", "roborev", ""), wantSet: true, wantFailedCI: "abc123", wantActive: false, wantRobo: true},
		{name: "empty check name records failed ci sha only", ev: checkFailedEv(101, "abc123", "", ""), wantSet: true, wantFailedCI: "abc123"},
		{name: "stale sha drops", existing: staleState, ev: checkFailedEv(101, "bbb222", "", "")},
		{name: "terminal absorbs same epoch", existing: terminalState, ev: checkFailedEv(101, "aaa111", "", "")},
		{name: "reopen epoch applies", existing: reopenedState, ev: PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "aaa111", ReopenEpoch: 1}, wantSet: true, wantFailedCI: "aaa111"},
		{name: "zero sha event applies on empty state", ev: checkFailedEv(101, "0000000", "", ""), wantSet: true},
		{name: "state load error surfaces", kvFail: true, ev: checkFailedEv(101, "abc123", "", ""), wantErr: true},
		{name: "empty repo drops before kv", noKV: true, ev: PREvent{PRNumber: 101, HeadSHA: "abc123"}},
		{name: "zero pr number drops before kv", noKV: true, ev: checkFailedEv(0, "abc123", "", "")},
		{name: "negative pr number drops before kv", noKV: true, ev: checkFailedEv(-1, "abc123", "", "")},
		{name: "stored owner survives a different event agent", existing: ownedState(), ev: checkFailedEv(101, "abc123", "", "aerial"), wantSet: true, wantFailedCI: "abc123", wantAgent: "agent-alpha"},
		{name: "stored owner survives an empty event agent", existing: ownedState(), ev: checkFailedEv(101, "abc123", "", ""), wantSet: true, wantFailedCI: "abc123", wantAgent: "agent-alpha"},
		{name: "hint fills an empty stored owner", existing: &PRState{Repo: "azylman/aerial", PRNumber: 101}, ev: checkFailedEv(101, "abc123", "", " agent-beta "), wantSet: true, wantFailedCI: "abc123", wantAgent: "agent-beta"},
		{name: "first touch adopts the hint", ev: checkFailedEv(101, "abc123", "", "agent-beta"), wantSet: true, wantFailedCI: "abc123", wantAgent: "agent-beta"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := prKV(t, tc.existing, tc.kvFail, tc.noKV)
			err := NewPRObjectService().HandleCheckFailed(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if !tc.wantSet {
				return
			}
			require.NotNil(t, rec.saved)
			assert.Equal(t, tc.wantFailedCI, rec.saved.FailedCISHA, "FailedCISHA")
			assert.Equal(t, tc.wantActive, rec.saved.Checks.ActiveFailed[prwire.CanonicalFailedCheckKey(tc.ev.CheckName)], "ActiveFailed")
			assert.Equal(t, tc.wantRobo, rec.saved.Checks.RoboRevActiveFailed, "RoboRevActiveFailed")
			assert.Equal(t, tc.wantAgent, rec.saved.Agent, "Agent")
		})
	}
}

// checkFailedEv builds one check_failed event for azylman/aerial.
func checkFailedEv(pr int, head, check, agent string) PREvent {
	return PREvent{Event: "check_failed", Repo: "azylman/aerial", PRNumber: pr, HeadSHA: head, CheckName: check, Agent: agent}
}

// TestPRObjectService_HandleCheckPassed tests granular check pass transitions.
func TestPRObjectService_HandleCheckPassed(t *testing.T) {
	t.Parallel()
	priorState := NewPRState("azylman/aerial", 101)
	priorState.RecordFailedCheckRunDetailed("abc123", "ci/lint")
	priorState.RecordFailedCISHA("abc123")

	priorMultiState := NewPRState("azylman/aerial", 101)
	priorMultiState.RecordFailedCheckRunDetailed("abc123", "ci/lint")
	priorMultiState.RecordFailedCheckRunDetailed("abc123", "ci/unit")
	priorMultiState.RecordFailedCISHA("abc123")

	tests := []struct {
		name         string
		existing     *PRState
		ev           PREvent
		wantSet      bool
		wantFailedCI string
	}{
		{
			name:     "clears last active failure and clears failed ci sha",
			existing: priorState,
			ev:       PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", CheckName: "ci/lint"},
			wantSet:  true,
		},
		{
			name:         "clears one failure but retains ci sha while other failure active",
			existing:     priorMultiState,
			ev:           PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", CheckName: "ci/lint"},
			wantSet:      true,
			wantFailedCI: "abc123",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.existing)
			err := NewPRObjectService().HandleCheckPassed(restate.WithMockContext(mc), tc.ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantSet, rec.setCalled, "setCalled")
			if tc.wantSet {
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantFailedCI, rec.saved.FailedCISHA, "FailedCISHA")
			}
		})
	}
}

func prIndexSend(idx PRIndexEvent) sentCall {
	return sentCall{service: "RepoObject", key: "azylman/aerial", method: "HandlePRIndex", input: idx}
}

func prObjectSend(pr int, method string, ev PREvent) sentCall {
	return sentCall{service: "PRObject", key: prwire.PRObjectKey("azylman/aerial", pr), method: method, input: ev}
}

func assertSends(t *testing.T, got, want []sentCall) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	assert.Equal(t, want, got)
}

// TestPRObjectService_IndexSends pins the one-way HandlePRIndex updates
// PRObject sends RepoObject after commits that change a routed field, and
// that unchanged, stale, and deduped transitions send nothing.
func TestPRObjectService_IndexSends(t *testing.T) {
	t.Parallel()
	known := func() *PRState { return &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123"} }
	closed := known()
	closed.Terminal = TerminalClosed
	deduped := known()
	deduped.MarkEffectDispatched(deduped.EffectKeyFor(prwire.EffectDeployDispatch, "abc123", "eri", ""))
	firstMc, firstRec := newStateMock[*PRState](t, nil)
	sameMc, sameRec := newStateMock(t, known())
	staleMc, staleRec := newStateMock(t, known())
	mergedMc, mergedRec := newStateMock(t, known())
	closedMc, closedRec := newStateMock(t, known())
	reopenMc, reopenRec := newStateMock(t, closed)
	kustMc, kustRec := newStateMock(t, known())
	deployMc, deployRec := newStateMock(t, known())
	dedupMc, dedupRec := newStateMock(t, deduped)
	merged := func() *PRState {
		st := known()
		st.Terminal = TerminalMerged
		st.MergeSHA = "m1"
		st.Branch = "feat-a"
		return st
	}
	mergedKustMc, mergedKustRec := newStateMock(t, merged())
	mergedDeployMc, mergedDeployRec := newStateMock(t, merged())
	closedAgain := known()
	closedAgain.Terminal = TerminalClosed
	closedKustMc, closedKustRec := newStateMock(t, closedAgain)
	svc := NewPRObjectService()
	_, mergedDeployErr := svc.HandleDeploySuccess(restate.WithMockContext(mergedDeployMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, JobName: "eri", MergeSHA: "m1"})
	_, deployErr := svc.HandleDeploySuccess(restate.WithMockContext(deployMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", JobName: "eri", MergeSHA: "m1"})
	_, dedupErr := svc.HandleDeploySuccess(restate.WithMockContext(dedupMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", JobName: "eri"})
	tests := []struct {
		name      string
		got       error
		sends     *sendCapture
		wantSends []sentCall
	}{
		{name: "first head touch indexes active", got: svc.HandleCheckFailed(restate.WithMockContext(firstMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Branch: " feat-a ", CheckName: "ci"}), sends: firstRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", Lifecycle: IndexActive})}},
		{name: "same head sends nothing", got: svc.HandleCheckPassed(restate.WithMockContext(sameMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123"}), sends: sameRec.sends},
		{name: "stale head sends nothing", got: svc.HandleCheckFailed(restate.WithMockContext(staleMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "def456"}), sends: staleRec.sends},
		{name: "merge indexes merge sha", got: svc.HandleMerged(restate.WithMockContext(mergedMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", MergeSHA: "m1"}), sends: mergedRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", MergeSHA: "m1", Lifecycle: IndexMerged})}},
		{name: "close indexes closed without merge sha", got: svc.HandleClosed(restate.WithMockContext(closedMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", MergeSHA: "m1"}), sends: closedRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Lifecycle: IndexClosed})}},
		{name: "reopen indexes the new epoch", got: svc.HandleReopened(restate.WithMockContext(reopenMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", ReopenEpoch: 1}), sends: reopenRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", ReopenEpoch: 1, Lifecycle: IndexActive})}},
		{name: "kustomization request indexes deploying", got: svc.HandleKustomizationRequested(restate.WithMockContext(kustMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "abc123"}), sends: kustRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", MergeSHA: "abc123", Generation: 1, Lifecycle: IndexDeploying})}},
		{name: "recorded deploy success indexes deployed", got: deployErr, sends: deployRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", MergeSHA: "m1", Lifecycle: IndexDeployed, JobName: "eri"})}},
		{name: "deduped deploy success sends nothing", got: dedupErr, sends: dedupRec.sends},
		{name: "merged kustomization request indexes deploying with stored merge sha", got: svc.HandleKustomizationRequested(restate.WithMockContext(mergedKustMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Jobs: []string{"eri"}}), sends: mergedKustRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", MergeSHA: "m1", Generation: 1, Lifecycle: IndexDeploying})}},
		{name: "merged recorded deploy success indexes deployed", got: mergedDeployErr, sends: mergedDeployRec.sends, wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", MergeSHA: "m1", Lifecycle: IndexDeployed, JobName: "eri"})}},
		{name: "closed kustomization request sends nothing", got: svc.HandleKustomizationRequested(restate.WithMockContext(closedKustMc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123"}), sends: closedKustRec.sends},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.got)
			assertSends(t, tc.sends.snapshot(), tc.wantSends)
		})
	}
}

func TestDeployViewOfAndGetDeployView(t *testing.T) {
	t.Parallel()
	deploying := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
	deploying.Branch = "feat/x"
	deploying.TargetID = snowA
	deploying.Agent = "aerial"
	deploying.Jobs = []string{"eri"}
	deploying.DeployedJobs = []string{"eri"}
	deploying.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}
	deploying.DeployedKustomizations = []string{"core"}
	deploying.DeploySuccessPending = true

	tests := []struct {
		name      string
		existing  *PRState
		failGet   bool
		want      DeployView
		wantErr   bool
		wantInRol bool
	}{
		{name: "nil state returns zero view"},
		{name: "untracked state returns zero view", existing: NewPRState("azylman/aerial", 101)},
		{
			name: "deploying pr renders full view", existing: deploying, wantInRol: true,
			want: DeployView{
				Found: true, Repo: "azylman/aerial", PRNumber: 101, Status: RegistryStatusDeploying, Branch: "feat/x",
				HeadSHA: "h1", MergeSHA: "m1", TargetID: snowA, Agent: "aerial",
				Jobs: []string{"eri"}, DeployedJobs: []string{"eri"},
				KustomizationRequests:  map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}},
				DeployedKustomizations: []string{"core"}, DeploySuccessPending: true, HasExpectedDeployJobs: true,
			},
		},
		{name: "kv error surfaces", failGet: true, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantInRol, tc.existing.InRollout())
			mc, rec := prKV(t, tc.existing, tc.failGet, false)
			got, err := NewPRObjectService().GetDeployView(restate.WithMockContext(mc), DeployViewRequest{})
			require.False(t, rec.setCalled)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestSplitDeployStartedFacts(t *testing.T) {
	t.Parallel()
	startedFact := prwire.PRLifecycleEvent{Event: eventDeployStarted, Repo: "azylman/aerial", PRNumber: 101}
	otherFact := prwire.PRLifecycleEvent{Event: "rollout_updated", Repo: "azylman/aerial", PRNumber: 101}
	started, rest := SplitDeployStartedFacts([]prwire.PRLifecycleEvent{startedFact, otherFact})
	assert.Equal(t, []prwire.PRLifecycleEvent{startedFact}, started)
	assert.Equal(t, []prwire.PRLifecycleEvent{otherFact}, rest)
	assert.Equal(t, []prwire.PRLifecycleEvent{otherFact}, gatedStartedFacts(started, rest, false))
	assert.Equal(t, []prwire.PRLifecycleEvent{startedFact, otherFact}, gatedStartedFacts(started, rest, true))
}

// TestPRObjectService_HandleMainAdvanced proves the RepoObject main-push
// fan-out target applies to open PRs and is absorbed by terminal PRs.
func TestPRObjectService_HandleMainAdvanced(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		existing *PRState
		wantSet  bool
	}{
		{name: "open pr applies", existing: &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123"}, wantSet: true},
		{name: "merged pr absorbs the event", existing: &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Terminal: TerminalMerged}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.existing)
			require.NoError(t, NewPRObjectService().HandleMainAdvanced(restate.WithMockContext(mc), PREvent{Event: "main_advanced", Repo: "azylman/aerial", PRNumber: 101}))
			require.Equal(t, tc.wantSet, rec.setCalled)
			assertSends(t, rec.sends.snapshot(), nil)
		})
	}
}

// bareRepoMock stubs a RepoObject invocation that must reject its input
// before touching Restate K/V or sending anything.
func bareRepoMock(t *testing.T) (*mocks.MockContext, *stateCapture[*RepoState]) {
	t.Helper()
	mc := mocks.NewMockContext(t)
	mc.On("Key").Return("azylman/aerial").Maybe()
	return mc, &stateCapture[*RepoState]{}
}

// seededRepo loads seed into a RepoState (nil for an empty seed).
func seededRepo(t *testing.T, seed repoSeed) *RepoState {
	t.Helper()
	if seed.empty() {
		return nil
	}
	return loadRepoForTest(t, seedRepoStore(seed, false))
}

// repoMock stubs one RepoObject invocation over a seeded RepoState.
func repoMock(t *testing.T, seed repoSeed) (*mocks.MockContext, *stateCapture[*RepoState]) {
	t.Helper()
	return newStateMock(t, seededRepo(t, seed))
}

// TestRepoObjectService_Handlers proves the Restate binding of every
// exclusive RepoObject handler: Restate K/V round-trips, one-way sends to
// PRObject, delayed self-sends, and terminal errors for malformed input.
func TestRepoObjectService_Handlers(t *testing.T) {
	t.Parallel()
	openPR := []PRIndexEvent{idxActive(101, "abc123", "feat-a", 0)}
	deploying := []PRIndexEvent{idxActive(101, "h1", "feat-a", 0), idxMerged(101, "h1", "m1"), idxDeploying(101, "m1", 2)}
	held := repoSeed{held: []SHAEvent{heldCheck("m9")}}
	svc := NewRepoObjectService()
	pushMc, pushRec := repoMock(t, repoSeed{mains: []string{"main1"}, index: openPR})
	dupMc, dupRec := repoMock(t, repoSeed{mains: []string{"main1"}, fannedOut: "main1"})
	badPushMc, badPushRec := bareRepoMock(t)
	errPushMc := newStateErrorMock(t)
	idxMc, idxRec := repoMock(t, held)
	badIdxMc, badIdxRec := bareRepoMock(t)
	hitMc, hitRec := repoMock(t, repoSeed{index: openPR})
	missMc, missRec := repoMock(t, repoSeed{})
	pushHitMc, pushHitRec := repoMock(t, repoSeed{index: deploying})
	fullMc, fullRec := repoMock(t, repoSeed{held: heldFill(64)})
	badRouteMc, badRouteRec := bareRepoMock(t)
	errRouteMc := newStateErrorMock(t)
	replayMc, replayRec := repoMock(t, repoSeed{held: []SHAEvent{heldCheck("abc123")}, index: openPR})
	badReplayMc, badReplayRec := bareRepoMock(t)
	expireMc, expireRec := repoMock(t, held)
	staleExpireMc, staleExpireRec := repoMock(t, held)
	errExpireMc := newStateErrorMock(t)
	errExpireMc.On("Key").Return("azylman/aerial")
	forwardedCheck := PREvent{Event: "check_failed", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", CheckName: "ci"}
	tests := []struct {
		name         string
		got          error
		rec          *stateCapture[*RepoState]
		wantErr      bool
		wantTerminal bool
		wantSet      bool
		wantSends    []sentCall
	}{
		{name: "main push fans out to open prs", got: svc.HandleMainPush(restate.WithMockContext(pushMc), RepoEvent{Repo: "azylman/aerial", MainSHA: "main2"}), rec: pushRec, wantSet: true, wantSends: []sentCall{prObjectSend(101, "HandleMainAdvanced", PREvent{Event: "main_advanced", Repo: "azylman/aerial", PRNumber: 101})}},
		{name: "duplicate main push persists nothing", got: svc.HandleMainPush(restate.WithMockContext(dupMc), RepoEvent{Repo: "azylman/aerial", MainSHA: "main1"}), rec: dupRec},
		{name: "zero sha main push fails terminally", got: svc.HandleMainPush(restate.WithMockContext(badPushMc), RepoEvent{Repo: "azylman/aerial", MainSHA: "0000000"}), rec: badPushRec, wantErr: true, wantTerminal: true},
		{name: "main push load error surfaces", got: svc.HandleMainPush(restate.WithMockContext(errPushMc), RepoEvent{Repo: "azylman/aerial", MainSHA: "main1"}), rec: &stateCapture[*RepoState]{}, wantErr: true, wantTerminal: true},
		{name: "pr index of a held sha schedules delayed replay", got: svc.HandlePRIndex(restate.WithMockContext(idxMc), idxMerged(101, "h1", "m9")), rec: idxRec, wantSet: true, wantSends: []sentCall{{service: "RepoObject", key: "azylman/aerial", method: "HandleHeldReplay", input: HeldReplayRequest{SHA: "m9"}, delayed: true}}},
		{name: "pr index without pr number fails terminally", got: svc.HandlePRIndex(restate.WithMockContext(badIdxMc), idxActive(0, "h1", "", 0)), rec: badIdxRec, wantErr: true, wantTerminal: true},
		{name: "check run hit forwards to probject", got: svc.HandleCheckRunBySHA(restate.WithMockContext(hitMc), heldCheck("abc123")), rec: hitRec, wantSet: true, wantSends: []sentCall{prObjectSend(101, "HandleCheckFailed", forwardedCheck)}},
		{name: "workflow run miss holds with delayed expiry", got: svc.HandleWorkflowRunBySHA(restate.WithMockContext(missMc), heldCheck("abc123")), rec: missRec, wantSet: true, wantSends: []sentCall{{service: "RepoObject", key: "azylman/aerial", method: "HandleHeldExpiry", input: HeldExpiryRequest{ID: 1}, delayed: true}}},
		{name: "push hit forwards merged", got: svc.HandlePushBySHA(restate.WithMockContext(pushHitMc), SHAEvent{Repo: "azylman/aerial", SHA: "m1", Handler: prwire.PRHandlerMerged, Event: PREvent{Event: "merged"}}), rec: pushHitRec, wantSends: []sentCall{prObjectSend(101, "HandleMerged", PREvent{Event: "merged", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", MergeSHA: "m1"})}},
		{name: "push miss at capacity evicts and holds", got: svc.HandlePushBySHA(restate.WithMockContext(fullMc), SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: prwire.PRHandlerMerged}), rec: fullRec, wantSet: true, wantSends: []sentCall{{service: "RepoObject", key: "azylman/aerial", method: "HandleHeldExpiry", input: HeldExpiryRequest{ID: 65}, delayed: true}}},
		{name: "unroutable handler fails terminally", got: svc.HandlePushBySHA(restate.WithMockContext(badRouteMc), SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: "HandleUnknown"}), rec: badRouteRec, wantErr: true, wantTerminal: true},
		{name: "route load error surfaces", got: svc.HandleCheckRunBySHA(restate.WithMockContext(errRouteMc), heldCheck("abc123")), rec: &stateCapture[*RepoState]{}, wantErr: true, wantTerminal: true},
		{name: "held replay forwards resolved events", got: svc.HandleHeldReplay(restate.WithMockContext(replayMc), HeldReplayRequest{SHA: "abc123"}), rec: replayRec, wantSet: true, wantSends: []sentCall{prObjectSend(101, "HandleCheckFailed", forwardedCheck)}},
		{name: "held replay without sha fails terminally", got: svc.HandleHeldReplay(restate.WithMockContext(badReplayMc), HeldReplayRequest{}), rec: badReplayRec, wantErr: true, wantTerminal: true},
		{name: "held expiry drops a waiting event", got: svc.HandleHeldExpiry(restate.WithMockContext(expireMc), HeldExpiryRequest{ID: 1}), rec: expireRec, wantSet: true},
		{name: "held expiry of a replayed id persists nothing", got: svc.HandleHeldExpiry(restate.WithMockContext(staleExpireMc), HeldExpiryRequest{ID: 9}), rec: staleExpireRec},
		{name: "held expiry load error surfaces", got: svc.HandleHeldExpiry(restate.WithMockContext(errExpireMc), HeldExpiryRequest{ID: 1}), rec: &stateCapture[*RepoState]{}, wantErr: true, wantTerminal: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.wantErr {
				require.Error(t, tc.got, "handler err")
			} else {
				require.NoError(t, tc.got, "handler err")
			}
			require.Equal(t, tc.wantTerminal, restate.IsTerminalError(tc.got), "terminal")
			require.Equal(t, tc.wantSet, tc.rec.setCalled, "setCalled")
			if tc.rec.sends != nil {
				assertSends(t, tc.rec.sends.snapshot(), tc.wantSends)
			}
		})
	}
}

// TestRepoObjectService_ResolvePRBySHA proves the shared read-only lookup
// answers from the durable index and never writes.
func TestRepoObjectService_ResolvePRBySHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		seed    repoSeed
		kvErr   bool
		sha     string
		want    ResolveSHAResponse
		wantErr bool
	}{
		{name: "hit resolves pr and branch", seed: repoSeed{index: []PRIndexEvent{idxActive(101, "abc123", "feat-a", 0)}}, sha: "ABC123", want: ResolveSHAResponse{PRNumber: 101, Branch: "feat-a", Found: true}},
		{name: "miss reports not found", seed: repoSeed{index: []PRIndexEvent{idxActive(101, "abc123", "feat-a", 0)}}, sha: "zzz999"},
		{name: "missing state reports not found", sha: "abc123"},
		{name: "kv error surfaces", kvErr: true, sha: "abc123", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := repoKV(t, seededRepo(t, tc.seed), tc.kvErr)
			got, err := NewRepoObjectService().ResolvePRBySHA(restate.WithMockContext(mc), ResolveSHARequest{Repo: "azylman/aerial", SHA: tc.sha})
			if tc.wantErr {
				require.Error(t, err, "ResolvePRBySHA err")
			} else {
				require.NoError(t, err, "ResolvePRBySHA err")
			}
			assert.Equal(t, tc.want, got)
			require.False(t, rec.setCalled, "shared resolve persisted state")
		})
	}
}

// TestPRObjectService_HandleOpened pins that opened claims the PR-body
// owner (an authoritative ownership source) instead of acting as a hint.
func TestPRObjectService_HandleOpened(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		existing  *PRState
		agent     string
		wantAgent string
	}{
		{name: "opened claims the body owner", agent: "bot-b", wantAgent: "bot-b"},
		{name: "body owner overrides a hinted owner", existing: &PRState{Repo: "azylman/aerial", PRNumber: 101, Agent: "bot-a"}, agent: "bot-b", wantAgent: "bot-b"},
		{name: "no body owner keeps the stored owner", existing: &PRState{Repo: "azylman/aerial", PRNumber: 101, Agent: "bot-a"}, wantAgent: "bot-a"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.existing)
			err := NewPRObjectService().HandleOpened(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "abc123", Agent: tc.agent})
			require.NoError(t, err)
			require.NotNil(t, rec.saved)
			require.Equal(t, tc.wantAgent, rec.saved.Agent)
			require.False(t, rec.saved.Untracked(), "an opened PR stays tracked")
		})
	}
}

// TestPRObjectService_HandleSelfRegistered pins the self-registration
// handler: it fills target/title/head without the lifecycle agent hint,
// indexes a newly filled head, and commits nothing when nothing changed.
func TestPRObjectService_HandleSelfRegistered(t *testing.T) {
	t.Parallel()
	tracked := &PRState{Repo: "azylman/aerial", PRNumber: 2329, HeadSHA: "h1", TargetID: "100000000000000009", Title: "T"}
	tests := []struct {
		name       string
		existing   *PRState
		kvErr      bool
		ev         PREvent
		wantErr    bool
		wantSet    bool
		wantTarget string
		wantAgent  string
		wantSends  []sentCall
	}{
		{name: "missing repo is ignored", ev: PREvent{PRNumber: 2329, TargetID: "100000000000000009"}},
		{name: "missing pr is ignored", ev: PREvent{Repo: "azylman/aerial", TargetID: "100000000000000009"}},
		{name: "kv failure surfaces", kvErr: true, ev: PREvent{Repo: "azylman/aerial", PRNumber: 2329, TargetID: "100000000000000009"}, wantErr: true},
		{
			name: "unregistered dependabot is registered and indexed", ev: PREvent{Repo: "azylman/aerial", PRNumber: 2329, HeadSHA: "h1", Branch: "dependabot/x", Title: "T", TargetID: "100000000000000009"},
			wantSet: true, wantTarget: "100000000000000009",
			wantSends: []sentCall{prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 2329, Branch: "dependabot/x", HeadSHA: "h1", Lifecycle: IndexActive})},
		},
		{
			name: "agent seeds the owner, never as a lifecycle hint", existing: &PRState{Repo: "azylman/aerial", PRNumber: 2329, HeadSHA: "h1"}, ev: PREvent{Repo: "azylman/aerial", PRNumber: 2329, TargetID: "100000000000000002", Agent: "agent-beta"},
			wantSet: true, wantTarget: "100000000000000002", wantAgent: "agent-beta",
		},
		{name: "already registered PR commits nothing", existing: tracked, ev: PREvent{Repo: "azylman/aerial", PRNumber: 2329, HeadSHA: "h1", Title: "T", TargetID: "100000000000000009", Agent: "aerial"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			existing := tc.existing
			if existing != nil {
				clone := *existing
				existing = &clone
			}
			mc, rec := prKV(t, existing, tc.kvErr, false)
			err := NewPRObjectService().HandleSelfRegistered(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if tc.wantSet {
				require.Equal(t, tc.wantTarget, rec.saved.TargetID)
				require.Equal(t, tc.wantAgent, rec.saved.Agent)
			}
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
		})
	}
}

func TestPRObjectService_HandleDeploySuccess_Sweep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		startStatus  string
		startBanner  string
		wantDeployed []string
	}{
		{
			name:         "multi-kustomization deploying pr swept to deployed",
			startStatus:  RegistryStatusDeploying,
			wantDeployed: []string{"apps", "core"},
		},
		{
			name:         "deploy_failed pr swept to deployed and clears banner",
			startStatus:  RegistryStatusDeployFailed,
			startBanner:  "flux timed out",
			wantDeployed: []string{"apps", "core"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := NewPRState("azylman/aerial", 101)
			st.HeadSHA = "h1"
			st.MergeSHA = "m1"
			st.Branch = "feat-1"
			st.Status = tc.startStatus
			st.Banner = tc.startBanner
			st.Terminal = TerminalMerged
			st.DeploySuccessPending = true
			st.KustomizationRequests = map[string]KustomizationRequest{
				"core": {Namespace: "flux-system", RequestedAt: "t1"},
				"apps": {Namespace: "flux-system", RequestedAt: "t1"},
			}
			mc, rec := newStateMock(t, st)
			got, err := NewPRObjectService().HandleDeploySuccess(restate.WithMockContext(mc), PREvent{
				Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Branch: "feat-1", JobName: "core", Sweep: true,
			})
			require.NoError(t, err)
			require.Equal(t, DispositionApply, got.Disposition)
			require.True(t, got.ShouldPublish)
			require.True(t, rec.setCalled)
			require.Equal(t, RegistryStatusDeployed, rec.saved.Status)
			require.Empty(t, rec.saved.Banner)
			require.False(t, rec.saved.DeploySuccessPending)
			require.Equal(t, tc.wantDeployed, rec.saved.DeployedKustomizations)
			assertSends(t, rec.sends.snapshot(), []sentCall{prIndexSend(PRIndexEvent{
				Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-1", HeadSHA: "h1", MergeSHA: "m1",
				Lifecycle: IndexDeployed, JobName: "core", FromSweep: true,
			})})
		})
	}
}

func autoMergeTestPR(mod func(*GitHubPR)) GitHubPR {
	p := GitHubPR{
		NodeID:            "PR_kwDO12345",
		Number:            101,
		State:             "open",
		AuthorAssociation: "OWNER",
		User:              GitHubUser{Login: "azylman"},
		Head:              GitHubPRRef{Ref: "feat-1", SHA: "h1", Repo: &GitHubPRRepo{FullName: "azylman/aerial"}},
		Base:              GitHubPRRef{Ref: "main", Repo: &GitHubPRRepo{FullName: "azylman/aerial"}},
	}
	if mod != nil {
		mod(&p)
	}
	return p
}

func forkedRepoSameRepoPR(t *testing.T) GitHubPR {
	t.Helper()
	var pr GitHubPR
	err := json.Unmarshal([]byte(`{
		"node_id": "PR_kwDO12345",
		"number": 101,
		"state": "open",
		"author_association": "OWNER",
		"user": {"login": "azylman"},
		"head": {"ref": "feat-1", "sha": "h1", "repo": {"fork": true, "full_name": "azylman/aerial"}},
		"base": {"ref": "main", "repo": {"fork": true, "full_name": "azylman/aerial"}}
	}`), &pr)
	require.NoError(t, err)
	return pr
}

func TestPRObjectService_HandleOpenedAndReopenedAutoMerge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		reopen     bool
		seed       *PRState
		pr         GitHubPR
		fetchErr   *GitHubError
		enableErr  *GitHubError
		wantSet    bool
		wantHead   string
		wantStatus string
		wantCalls  []string
	}{
		{name: "opened trusted pr enables auto-merge", pr: autoMergeTestPR(nil), wantSet: true, wantCalls: []string{"fetch 101", "automerge PR_kwDO12345"}},
		{name: "reopened closed pr with zero epoch reopens and enables auto-merge", reopen: true, seed: &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Terminal: TerminalClosed, Status: RegistryStatusClosed, Banner: "old", AutoMergeArmed: true}, pr: autoMergeTestPR(nil), wantSet: true, wantHead: "h1", wantStatus: RegistryStatusOpen, wantCalls: []string{"fetch 101", "automerge PR_kwDO12345"}},
		{name: "reopened closed pr with prior head drops stale", reopen: true, seed: &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h2", PriorHeads: []string{"h1"}, Terminal: TerminalClosed}, pr: autoMergeTestPR(nil), wantSet: false, wantCalls: nil},
		{name: "reopened merged pr stays absorbed", reopen: true, seed: &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Terminal: TerminalMerged}, pr: autoMergeTestPR(nil), wantSet: false, wantCalls: nil},
		{name: "unconfigured bot author is rejected", pr: autoMergeTestPR(func(p *GitHubPR) { p.User.Login = "aerial-synapse[bot]"; p.AuthorAssociation = "NONE" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "collaborator association is trusted", pr: autoMergeTestPR(func(p *GitHubPR) { p.User.Login = "teammate"; p.AuthorAssociation = "COLLABORATOR" }), wantSet: true, wantCalls: []string{"fetch 101", "automerge PR_kwDO12345"}},
		{name: "draft pr skips auto-merge", pr: autoMergeTestPR(func(p *GitHubPR) { p.Draft = true }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "closed or merged pr skips auto-merge", pr: autoMergeTestPR(func(p *GitHubPR) { p.State = "closed" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "empty node id skips", pr: autoMergeTestPR(func(p *GitHubPR) { p.NodeID = "" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "same-repo pr on forked repo enables auto-merge", pr: forkedRepoSameRepoPR(t), wantSet: true, wantCalls: []string{"fetch 101", "automerge PR_kwDO12345"}},
		{name: "fork pr skips", pr: autoMergeTestPR(func(p *GitHubPR) { p.Head.Repo.FullName = "contributor/aerial" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "cross-repo pr skips", pr: autoMergeTestPR(func(p *GitHubPR) { p.Head.Repo.FullName = "other/aerial" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "untrusted author skips", pr: autoMergeTestPR(func(p *GitHubPR) { p.User.Login = "stranger"; p.AuthorAssociation = "NONE" }), wantSet: true, wantCalls: []string{"fetch 101"}},
		{name: "fetch error does not fail handler", fetchErr: errGHServer, wantSet: true, wantCalls: []string{"fetch 101"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &fakeGitHub{
				fetches:      map[int]fetchResult{101: {pr: tc.pr, err: tc.fetchErr}},
				autoMergeErr: tc.enableErr,
			}
			svc := NewPRObjectService().WithGitHub(gh)
			var seed *PRState
			if tc.seed != nil {
				clone := *tc.seed
				seed = &clone
			}
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			ev := PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Branch: "feat-1"}
			var err error
			if tc.reopen {
				err = svc.HandleReopened(restate.WithMockContext(mc), ev)
			} else {
				err = svc.HandleOpened(restate.WithMockContext(mc), ev)
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantCalls, gh.Calls())
			if tc.wantHead != "" {
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantHead, rec.saved.HeadSHA)
				require.Equal(t, tc.wantStatus, rec.saved.Status)
				require.Empty(t, rec.saved.Banner)
			}
		})
	}
}

func TestPRObjectService_ReopenedClosedPRAllowsSubsequentCheckFailure(t *testing.T) {
	t.Parallel()
	svc := NewPRObjectService()
	seed := &PRState{
		Repo:          "azylman/aerial",
		PRNumber:      101,
		HeadSHA:       "h0",
		Terminal:      TerminalClosed,
		Status:        RegistryStatusClosed,
		Banner:        "old banner",
		BuildMetadata: &BuildMetadata{Kind: "final"},
	}
	mc, rec := newStateMock(t, seed)
	stubRun(mc, true)
	ev := PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Branch: "feat-1"}
	require.NoError(t, svc.HandleReopened(restate.WithMockContext(mc), ev))
	require.NotNil(t, rec.saved)
	require.Equal(t, TerminalNone, rec.saved.Terminal)
	require.Equal(t, RegistryStatusOpen, rec.saved.Status)
	require.Equal(t, "h1", rec.saved.HeadSHA)
	require.Empty(t, rec.saved.Banner)
	require.Nil(t, rec.saved.BuildMetadata)

	mc2, rec2 := newStateMock(t, rec.saved)
	stubRun(mc2, true)
	require.NoError(t, svc.HandleCheckFailed(restate.WithMockContext(mc2), PREvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", CheckName: "CI Gate",
	}))
	require.NotNil(t, rec2.saved)
	require.Equal(t, RegistryStatusCIFailed, rec2.saved.Status)
}

func TestPRObjectService_ReadyForReviewAndSynchronizeAutoMerge(t *testing.T) {
	t.Parallel()
	t.Run("ready_for_review enables auto-merge and arms state", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svc := NewPRObjectService().WithGitHub(gh)
		mc, rec := newStateMock(t, &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"})
		stubRun(mc, true)
		require.NoError(t, svc.HandleReadyForReview(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"}))
		require.True(t, rec.setCalled)
		require.True(t, rec.saved.AutoMergeArmed)
		require.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
	})
	t.Run("ready_for_review skips when auto-merge was already armed", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svc := NewPRObjectService().WithGitHub(gh)
		mc, rec := newStateMock(t, &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", AutoMergeArmed: true})
		stubRun(mc, true)
		require.NoError(t, svc.HandleReadyForReview(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"}))
		require.False(t, rec.setCalled)
		require.Empty(t, gh.Calls())
	})
	t.Run("ready_for_review records already-enabled auto-merge without re-enabling", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(func(p *GitHubPR) { p.AutoMerge = &GitHubAutoMerge{MergeMethod: "squash"} })}}}
		svc := NewPRObjectService().WithGitHub(gh)
		mc, rec := newStateMock(t, &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"})
		stubRun(mc, true)
		require.NoError(t, svc.HandleReadyForReview(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"}))
		require.True(t, rec.setCalled)
		require.True(t, rec.saved.AutoMergeArmed)
		require.Equal(t, []string{"fetch 101"}, gh.Calls())
	})
	t.Run("ready_for_review enable error leaves auto-merge unarmed", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}, autoMergeErr: errGHInvalid}
		svc := NewPRObjectService().WithGitHub(gh)
		seed := &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		require.NoError(t, svc.HandleReadyForReview(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"}))
		require.True(t, rec.setCalled)
		require.NotNil(t, rec.saved)
		require.False(t, rec.saved.AutoMergeArmed)
		require.Equal(t, uint64(1), rec.saved.AutoMergeStallCheckSeq)
		require.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
	})
	t.Run("synchronize enables auto-merge when not yet armed", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svc := NewPRObjectService().WithGitHub(gh)
		mc, rec := newStateMock(t, &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"})
		stubRun(mc, true)
		require.NoError(t, svc.HandleSynchronized(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, BeforeSHA: "h0", HeadSHA: "h1", Branch: "feat-1"}))
		require.True(t, rec.setCalled)
		require.True(t, rec.saved.AutoMergeArmed)
		require.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
	})
	t.Run("synchronize skips re-arming when auto-merge was already armed", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svc := NewPRObjectService().WithGitHub(gh)
		mc, rec := newStateMock(t, &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0", AutoMergeArmed: true})
		stubRun(mc, true)
		require.NoError(t, svc.HandleSynchronized(restate.WithMockContext(mc), PREvent{Repo: "azylman/aerial", PRNumber: 101, BeforeSHA: "h0", HeadSHA: "h1", Branch: "feat-1"}))
		require.True(t, rec.setCalled)
		require.Empty(t, gh.Calls())
	})
}

func TestPRObjectService_HandleAutoMergeDisarmed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		existing  *PRState
		ev        PREvent
		kvFail    bool
		noKV      bool
		wantErr   bool
		wantSet   bool
		wantArmed bool
	}{
		{
			name:    "malformed event drops before K/V",
			ev:      PREvent{Repo: "", PRNumber: 101, HeadSHA: "h0"},
			noKV:    true,
			wantSet: false,
		},
		{
			name:    "K/V get error surfaces",
			ev:      PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"},
			kvFail:  true,
			wantErr: true,
		},
		{
			name:    "nil state is a no-op",
			ev:      PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"},
			wantSet: false,
		},
		{
			name:      "terminal absorbing state is a no-op",
			existing:  &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0", Terminal: TerminalMerged, AutoMergeArmed: true},
			ev:        PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"},
			wantSet:   false,
			wantArmed: true,
		},
		{
			name:      "stale head drops without clearing AutoMergeArmed",
			existing:  &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", PriorHeads: []string{"h0"}, AutoMergeArmed: true},
			ev:        PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"},
			wantSet:   false,
			wantArmed: true,
		},
		{
			name:      "active PR clears AutoMergeArmed and persists state",
			existing:  &PRState{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0", AutoMergeArmed: true},
			ev:        PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0"},
			wantSet:   true,
			wantArmed: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := stateKV(t, tc.existing, tc.kvFail, tc.noKV)
			err := NewPRObjectService().WithGitHub(&fakeGitHub{}).HandleAutoMergeDisarmed(restate.WithMockContext(mc), tc.ev)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if tc.wantSet {
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantArmed, rec.saved.AutoMergeArmed)
				require.Equal(t, uint64(1), rec.saved.AutoMergeStallCheckSeq)
				require.Equal(t, []sentCall{{
					service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
					input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h0", Seq: 1, Rearm: true},
					delayed: true,
				}}, rec.sends.snapshot())
			} else {
				require.Empty(t, rec.sends.snapshot())
			}
		})
	}
}

func TestPRObjectService_AutoMergeResetAndRearmOnSynchronize(t *testing.T) {
	t.Parallel()
	t.Run("HandleConflict clears AutoMergeArmed and HandleSynchronized re-arms auto-merge", func(t *testing.T) {
		t.Parallel()
		svc := NewPRObjectService()
		seed := &PRState{
			Repo:           "azylman/aerial",
			PRNumber:       101,
			HeadSHA:        "h0",
			Status:         RegistryStatusOpen,
			AutoMergeArmed: true,
		}
		mc1, rec1 := newStateMock(t, seed)
		stubRun(mc1, true)
		dec, err := svc.HandleConflict(restate.WithMockContext(mc1), PREvent{
			Repo:     "azylman/aerial",
			PRNumber: 101,
			HeadSHA:  "h0",
		})
		require.NoError(t, err)
		require.True(t, dec.ShouldPublish)
		require.True(t, rec1.setCalled)
		require.False(t, rec1.saved.AutoMergeArmed)
		require.Equal(t, RegistryStatusConflict, rec1.saved.Status)

		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svcGH := NewPRObjectService().WithGitHub(gh)
		mc2, rec2 := newStateMock(t, rec1.saved)
		stubRun(mc2, true)
		require.NoError(t, svcGH.HandleSynchronized(restate.WithMockContext(mc2), PREvent{
			Repo:      "azylman/aerial",
			PRNumber:  101,
			BeforeSHA: "h0",
			HeadSHA:   "h1",
			Branch:    "feat-1",
		}))
		require.True(t, rec2.setCalled)
		require.True(t, rec2.saved.AutoMergeArmed)
		require.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
	})

	t.Run("HandleAutoMergeDisarmed clears AutoMergeArmed and HandleSynchronized re-arms auto-merge", func(t *testing.T) {
		t.Parallel()
		svc := NewPRObjectService()
		seed := &PRState{
			Repo:           "azylman/aerial",
			PRNumber:       101,
			HeadSHA:        "h0",
			Status:         RegistryStatusOpen,
			AutoMergeArmed: true,
		}
		mc1, rec1 := newStateMock(t, seed)
		require.NoError(t, svc.HandleAutoMergeDisarmed(restate.WithMockContext(mc1), PREvent{
			Repo:     "azylman/aerial",
			PRNumber: 101,
			HeadSHA:  "h0",
		}))
		require.True(t, rec1.setCalled)
		require.False(t, rec1.saved.AutoMergeArmed)

		gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: autoMergeTestPR(nil)}}}
		svcGH := NewPRObjectService().WithGitHub(gh)
		mc2, rec2 := newStateMock(t, rec1.saved)
		stubRun(mc2, true)
		require.NoError(t, svcGH.HandleSynchronized(restate.WithMockContext(mc2), PREvent{
			Repo:      "azylman/aerial",
			PRNumber:  101,
			BeforeSHA: "h0",
			HeadSHA:   "h1",
			Branch:    "feat-1",
		}))
		require.True(t, rec2.setCalled)
		require.True(t, rec2.saved.AutoMergeArmed)
		require.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
	})
}

func TestPRObjectService_EnsurePRAutoMerge_TrustedBotLogin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		authorLogin       string
		authorAssociation string
		staticLogins      []string
		resolvedLogin     string
		wantResolverCalls int
		wantAutoMerge     bool
	}{
		{
			name:              "static trusted login skips resolver",
			authorLogin:       "custom-static[bot]",
			authorAssociation: "NONE",
			staticLogins:      []string{"custom-static[bot]"},
			resolvedLogin:     "other-app[bot]",
			wantResolverCalls: 0,
			wantAutoMerge:     true,
		},
		{
			name:              "lazy resolver trusts configured app bot",
			authorLogin:       "cluster-app[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 1,
			wantAutoMerge:     true,
		},
		{
			name:              "unconfigured aerial-synapse[bot] with non-matching resolver skips auto-merge",
			authorLogin:       "aerial-synapse[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 1,
			wantAutoMerge:     false,
		},
		{
			name:              "untrusted author with non-matching resolver skips auto-merge",
			authorLogin:       "stranger[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 1,
			wantAutoMerge:     false,
		},
		{
			name:              "owner login skips resolver",
			authorLogin:       "azylman",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 0,
			wantAutoMerge:     true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr := autoMergeTestPR(nil)
			pr.User.Login = tc.authorLogin
			pr.AuthorAssociation = tc.authorAssociation
			gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: pr}}}
			resolverCalls := 0
			svc := NewPRObjectService().
				WithGitHub(gh).
				WithTrustedBotLogins(tc.staticLogins...).
				WithTrustedBotLoginResolver(func(context.Context) string {
					resolverCalls++
					return tc.resolvedLogin
				})
			mc, rec := newStateMock(t, (*PRState)(nil))
			stubRun(mc, true)
			err := svc.HandleOpened(restate.WithMockContext(mc), PREvent{
				Repo:     "azylman/aerial",
				PRNumber: 101,
				HeadSHA:  "h1",
				Branch:   "feat-1",
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantResolverCalls, resolverCalls)
			require.NotNil(t, rec.saved)
			assert.Equal(t, tc.wantAutoMerge, rec.saved.AutoMergeArmed)
			if tc.wantAutoMerge {
				assert.Equal(t, []string{"fetch 101", "automerge PR_kwDO12345"}, gh.Calls())
			} else {
				assert.Equal(t, []string{"fetch 101"}, gh.Calls())
			}
		})
	}
}
