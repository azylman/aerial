package queue

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	tcKey = "th-1"
	tcInv = "inv-1"
)

var (
	tcThreadSvc = ThreadSessionServiceName("aerial")
	tcRunnerSvc = TurnRunnerServiceName("aerial")
	tcTurn      = turnIDFor(tcKey, tcInv)
	// tcDerivedMsgID is uuid.NewSHA1(URL, "aerial:thread:msg:th-1:inv-1").
	tcDerivedMsgID = uuid.NewSHA1(uuid.NameSpaceURL, []byte("aerial:thread:msg:"+tcKey+":"+tcInv)).String()
)

// fakeThreadResolver redirects to redirect (when set) and resolves to final (when set).
type fakeThreadResolver struct {
	redirect string
	final    string
}

func (f fakeThreadResolver) RedirectBuildPrompt(channelID, _ string) string {
	if f.redirect != "" {
		return f.redirect
	}
	return channelID
}

func (f fakeThreadResolver) ResolveTargetThread(channelID, _, _ string, _ time.Time) string {
	if f.final != "" {
		return f.final
	}
	return channelID
}

type fakeIngressWakeResolver struct {
	fakeThreadResolver

	shouldEnqueue   bool
	completedReason string
}

func (f fakeIngressWakeResolver) EvaluateIngressWake(_ context.Context, _ string, _ db.Message) (bool, string) {
	return f.shouldEnqueue, f.completedReason
}

func st(pending []string, active *ActiveTurn) coordinatorState {
	return coordinatorState{pending: pending, active: active}
}

func runBurst(ids ...string) sentCall {
	return sentCall{Service: tcRunnerSvc, Method: HandlerRunBurst, Input: BurstTurnRequest{ThreadID: tcKey, TurnID: tcTurn, MessageIDs: ids}}
}

func startedTurn(ids ...string) *ActiveTurn {
	return &ActiveTurn{TurnID: tcTurn, ItemIDs: ids, RunnerInvocationID: harnessRunnerInvocation}
}

func threadSend(key, method string, input any, delay time.Duration) sentCall {
	return sentCall{Service: tcThreadSvc, Key: key, Method: method, Input: input, Delay: delay}
}

func TestThreadCoordinator_Enqueue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		key             string
		state           coordinatorState
		rows            []db.Message
		resolver        threadResolver
		req             ThreadEnqueueRequest
		cancelStep      string
		sabotageSQL     string
		wantResp        ThreadEnqueueResponse
		wantSends       []sentCall
		wantRows        map[string]rowWant
		wantNoRow       string
		wantTraceparent string
		wantCode        int
	}{
		{
			name:      "PromptAccepted",
			key:       tcKey,
			req:       ThreadEnqueueRequest{Prompt: "hello", MessageID: "m1"},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m1"},
			wantSends: []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m1"}}, 0)},
			wantRows:  map[string]rowWant{"m1": {status: db.StatusPending}},
		},
		{
			name:            "PromptWithTraceparent",
			key:             tcKey,
			req:             ThreadEnqueueRequest{Prompt: "traced prompt", MessageID: "m-tp", Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"},
			wantResp:        ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-tp"},
			wantSends:       []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m-tp"}}, 0)},
			wantRows:        map[string]rowWant{"m-tp": {status: db.StatusPending}},
			wantTraceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		},
		{
			name:      "DiscordMessageAccepted",
			key:       tcKey,
			req:       ThreadEnqueueRequest{Message: &db.Message{ID: "m2", ThreadID: tcKey, Content: "hi"}},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m2"},
			wantSends: []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m2"}}, 0)},
			wantRows:  map[string]rowWant{"m2": {status: db.StatusPending}},
		},
		{
			name:            "DiscordMessageInheritsEnvelopeTraceparent",
			key:             tcKey,
			req:             ThreadEnqueueRequest{Message: &db.Message{ID: "m-env-tp", ThreadID: tcKey, Content: "hi"}, Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-02"},
			wantResp:        ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-env-tp"},
			wantSends:       []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m-env-tp"}}, 0)},
			wantRows:        map[string]rowWant{"m-env-tp": {status: db.StatusPending}},
			wantTraceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-02",
		},
		{
			name:            "DiscordMessagePreservesExistingTraceparent",
			key:             tcKey,
			req:             ThreadEnqueueRequest{Message: &db.Message{ID: "m-keep-tp", ThreadID: tcKey, Content: "hi", Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-03"}, Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-04"},
			wantResp:        ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-keep-tp"},
			wantSends:       []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m-keep-tp"}}, 0)},
			wantRows:        map[string]rowWant{"m-keep-tp": {status: db.StatusPending}},
			wantTraceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-03",
		},
		{
			name:      "MessageWithoutIDsDerivesIDOnKey",
			key:       tcKey,
			req:       ThreadEnqueueRequest{Message: &db.Message{Content: "bare"}},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: tcDerivedMsgID},
			wantSends: []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{tcDerivedMsgID}}, 0)},
			wantRows:  map[string]rowWant{tcDerivedMsgID: {status: db.StatusPending}},
		},
		{
			name:      "RedirectAppendsToFinalThread",
			key:       tcKey,
			resolver:  fakeThreadResolver{final: "th-final"},
			req:       ThreadEnqueueRequest{Prompt: "build done", MessageID: "m3"},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: "th-final", MessageID: "m3"},
			wantSends: []sentCall{threadSend("th-final", HandlerAppend, AppendRequest{IDs: []string{"m3"}}, 0)},
			wantRows:  map[string]rowWant{"m3": {status: db.StatusPending}},
		},
		{
			name:      "SkipIfActiveBusySameKey",
			key:       tcKey,
			state:     st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"x"}}),
			req:       ThreadEnqueueRequest{Prompt: "ping", MessageID: "m4", SkipIfActive: true},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusSkippedActive, ThreadID: tcKey},
			wantNoRow: "m4",
		},
		{
			name:      "SkipIfActiveIdleAccepted",
			key:       tcKey,
			req:       ThreadEnqueueRequest{Prompt: "ping", MessageID: "m5", SkipIfActive: true},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m5"},
			wantSends: []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m5"}, SkipIfActive: true}, 0)},
			wantRows:  map[string]rowWant{"m5": {status: db.StatusPending}},
		},
		{
			name:      "SkipIfActiveRedirectedDefersToAppend",
			key:       tcKey,
			state:     st([]string{"x"}, nil),
			resolver:  fakeThreadResolver{redirect: "th-sys"},
			req:       ThreadEnqueueRequest{Prompt: "deploy done", MessageID: "m6", SkipIfActive: true},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: "th-sys", MessageID: "m6"},
			wantSends: []sentCall{threadSend("th-sys", HandlerAppend, AppendRequest{IDs: []string{"m6"}, SkipIfActive: true}, 0)},
			wantRows:  map[string]rowWant{"m6": {status: db.StatusPending}},
		},
		{
			name: "PromptAlreadyRecordedReturnsExistingThread", key: "ch-1", resolver: fakeThreadResolver{final: "th-new"},
			rows: []db.Message{msgRow("m-dup", "th-old", db.StatusCompleted)}, req: ThreadEnqueueRequest{Prompt: "hello", MessageID: "m-dup"},
			wantResp: ThreadEnqueueResponse{Status: eriwire.StatusAlreadyExists, ThreadID: "th-old", MessageID: "m-dup"},
		},
		{name: "MissingThreadRejected", key: "", req: ThreadEnqueueRequest{Prompt: "orphan"}, wantCode: 400},
		{
			name:       "RecordStepCancelSurfacesAsConflict",
			key:        tcKey,
			req:        ThreadEnqueueRequest{Prompt: "hello", MessageID: "m7"},
			cancelStep: StepRecordQueued,
			wantCode:   CodeQueueConflict,
		},
		{
			name:        "RecordStepStoreFailureIsTerminal",
			key:         tcKey,
			req:         ThreadEnqueueRequest{Prompt: "hello", MessageID: "m8"},
			sabotageSQL: failTriggerSQL("messages", "INSERT", "23505"),
			wantCode:    500,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedStore(t, tc.rows, nil, tc.sabotageSQL)
			h := newCoordHarness(t, tc.key, tcInv, tc.state)
			h.cancelStep = tc.cancelStep
			resp, err := NewThreadCoordinator(store, tc.resolver, "aerial").Enqueue(h.sharedCtx(), tc.req)
			if assertCoordinatorErr(t, err, tc.wantCode) {
				return
			}
			assert.Equal(t, tc.wantResp, resp)
			assert.Equal(t, tc.wantSends, h.sends)
			assertMessageRows(t, store, tc.wantRows)
			if tc.wantNoRow != "" {
				m, getErr := store.GetMessage(context.Background(), tc.wantNoRow)
				require.NoError(t, getErr)
				assert.Nil(t, m)
			}
			if tc.wantResp.Status != eriwire.StatusSkippedActive {
				m, getErr := store.GetMessage(context.Background(), tc.wantResp.MessageID)
				require.NoError(t, getErr)
				require.NotNil(t, m)
				assert.Equal(t, tc.wantTraceparent, m.Traceparent)
			}
		})
	}
}

func TestThreadCoordinator_Enqueue_ProactiveContext(t *testing.T) {
	t.Parallel()
	const raw = "  <PROACTIVE_PREFERENCES>\n- [global] Quiet hours\n</PROACTIVE_PREFERENCES>  "
	const want = "<PROACTIVE_PREFERENCES>\n- [global] Quiet hours\n</PROACTIVE_PREFERENCES>"
	store := seedStore(t, nil, nil, "")
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{})
	resp, err := NewThreadCoordinator(store, nil, "aerial").Enqueue(h.sharedCtx(), ThreadEnqueueRequest{
		Prompt:           "check backups",
		ProactiveContext: raw,
		MessageID:        "m-proactive",
	})
	require.NoError(t, err)
	assert.Equal(t, ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-proactive"}, resp)
	assert.Equal(t, []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m-proactive"}}, 0)}, h.sends)
	assertMessageRows(t, store, map[string]rowWant{"m-proactive": {status: db.StatusPending}})
	m, getErr := store.GetMessage(context.Background(), "m-proactive")
	require.NoError(t, getErr)
	require.NotNil(t, m)
	assert.Equal(t, want, m.ProactiveContext)
}

func TestThreadCoordinator_Enqueue_IngressWakeGating(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		resolver  fakeIngressWakeResolver
		req       ThreadEnqueueRequest
		wantResp  ThreadEnqueueResponse
		wantSends []sentCall
		wantRows  map[string]rowWant
	}{
		{
			name:      "GatedIgnoredChannelCompletesWithoutAppend",
			resolver:  fakeIngressWakeResolver{shouldEnqueue: false, completedReason: "[IGNORED]"},
			req:       ThreadEnqueueRequest{Message: &db.Message{ID: "m-ign", ThreadID: tcKey, Content: "ignore me"}},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-ign"},
			wantSends: nil,
			wantRows:  map[string]rowWant{"m-ign": {status: db.StatusCompleted, errText: "[IGNORED]"}},
		},
		{
			name:      "GatedAmbientChannelCompletesWithoutAppend",
			resolver:  fakeIngressWakeResolver{shouldEnqueue: false, completedReason: "[AMBIENT score=0.10/0.75 reason=\"no wake\"]"},
			req:       ThreadEnqueueRequest{Message: &db.Message{ID: "m-amb", ThreadID: tcKey, Content: "ambient chatter"}},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-amb"},
			wantSends: nil,
			wantRows:  map[string]rowWant{"m-amb": {status: db.StatusCompleted, errText: "[AMBIENT score=0.10/0.75 reason=\"no wake\"]"}},
		},
		{
			name:      "GatedWakeMessageEnqueuesAndAppends",
			resolver:  fakeIngressWakeResolver{shouldEnqueue: true},
			req:       ThreadEnqueueRequest{Message: &db.Message{ID: "m-wake", ThreadID: tcKey, Content: "hey aerial"}},
			wantResp:  ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: tcKey, MessageID: "m-wake"},
			wantSends: []sentCall{threadSend(tcKey, HandlerAppend, AppendRequest{IDs: []string{"m-wake"}}, 0)},
			wantRows:  map[string]rowWant{"m-wake": {status: db.StatusPending}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedStore(t, nil, nil, "")
			h := newCoordHarness(t, tcKey, tcInv, coordinatorState{})
			resp, err := NewThreadCoordinator(store, tc.resolver, "aerial").Enqueue(h.sharedCtx(), tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantResp, resp)
			assert.Equal(t, tc.wantSends, h.sends)
			assertMessageRows(t, store, tc.wantRows)
		})
	}
}

func TestThreadCoordinator_Append(t *testing.T) {
	t.Parallel()
	waiting := &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-0", Waiting: true}
	tests := []struct {
		name        string
		state       coordinatorState
		rows        []db.Message
		req         AppendRequest
		wantState   coordinatorState
		wantSends   []sentCall
		wantRows    map[string]rowWant
		wantCleared bool
		cancelStep  string
		sabotageSQL string
		wantCode    int
	}{
		{
			name:       "SkipStepCancelSurfacesAsConflict",
			state:      st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			rows:       []db.Message{msgRow("s3", tcKey, db.StatusPending)},
			req:        AppendRequest{IDs: []string{"s3"}, SkipIfActive: true},
			cancelStep: StepRecordSkipped,
			wantCode:   CodeQueueConflict,
		},
		{
			name:        "SkipStepStoreFailureIsTerminal",
			state:       st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			rows:        []db.Message{msgRow("s4", tcKey, db.StatusPending)},
			req:         AppendRequest{IDs: []string{"s4"}, SkipIfActive: true},
			sabotageSQL: failTriggerSQL("messages", "UPDATE", "23505"),
			wantCode:    500,
		},
		{
			name:      "IdleStartsBurst",
			req:       AppendRequest{IDs: []string{"a", "b"}},
			wantState: st(nil, startedTurn("a", "b")),
			wantSends: []sentCall{runBurst("a", "b")},
		},
		{
			name:      "BurstCapFive",
			req:       AppendRequest{IDs: []string{"a", "b", "c", "d", "e", "f", "g"}},
			wantState: st([]string{"f", "g"}, startedTurn("a", "b", "c", "d", "e")),
			wantSends: []sentCall{runBurst("a", "b", "c", "d", "e")},
		},
		{
			name:      "ActiveOnlyAppends",
			state:     st([]string{"b"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			req:       AppendRequest{IDs: []string{"c"}},
			wantState: st([]string{"b", "c"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
		},
		{
			name:      "WaitingOnlyAppends",
			state:     st([]string{"a"}, waiting),
			req:       AppendRequest{IDs: []string{"c"}},
			wantState: st([]string{"a", "c"}, waiting),
		},
		{
			name:      "DedupsPendingAndActive",
			state:     st([]string{"b"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			req:       AppendRequest{IDs: []string{"a", "b", "b"}},
			wantState: st([]string{"b"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
		},
		{
			name:      "SkipIfActiveBusyRecordsSkipped",
			state:     st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			rows:      []db.Message{msgRow("s1", tcKey, db.StatusPending)},
			req:       AppendRequest{IDs: []string{"s1"}, SkipIfActive: true},
			wantState: st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			wantRows:  map[string]rowWant{"s1": {status: db.StatusCompleted, errText: skippedActiveTurnReason}},
		},
		{
			name:      "SkipIfActiveNeverSkipsHeldID",
			state:     st([]string{"s1"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			rows:      []db.Message{msgRow("s1", tcKey, db.StatusPending)},
			req:       AppendRequest{IDs: []string{"s1"}, SkipIfActive: true},
			wantState: st([]string{"s1"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}),
			wantRows:  map[string]rowWant{"s1": {status: db.StatusPending}},
		},
		{
			name:      "SkipIfActiveIdleStarts",
			rows:      []db.Message{msgRow("s2", tcKey, db.StatusPending)},
			req:       AppendRequest{IDs: []string{"s2"}, SkipIfActive: true},
			wantState: st(nil, startedTurn("s2")),
			wantSends: []sentCall{runBurst("s2")},
			wantRows:  map[string]rowWant{"s2": {status: db.StatusPending}},
		},
		{
			name:        "NothingNewWhenIdleClearsAll",
			req:         AppendRequest{IDs: []string{" "}},
			wantCleared: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var store coordinatorStore
			var sqlStore *db.SQLStore
			if len(tc.rows) > 0 || len(tc.wantRows) > 0 {
				sqlStore = seedStore(t, tc.rows, nil, tc.sabotageSQL)
				store = sqlStore
			}
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			h.cancelStep = tc.cancelStep
			if assertCoordinatorErr(t, NewThreadCoordinator(store, nil, "aerial").Append(h.objectCtx(), tc.req), tc.wantCode) {
				return
			}
			assert.Equal(t, tc.wantState, h.snapshot(t))
			assert.Equal(t, tc.wantSends, h.sends)
			_, hasPending := h.state[StateKeyPending]
			_, hasActive := h.state[StateKeyActive]
			assert.Equal(t, tc.wantCleared, !hasPending && !hasActive)
			assertMessageRows(t, sqlStore, tc.wantRows)
		})
	}
}

func TestThreadCoordinator_OnTurnDone(t *testing.T) {
	t.Parallel()
	running := &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a", "b"}, RunnerInvocationID: "inv-0"}
	tests := []struct {
		name        string
		state       coordinatorState
		req         TurnDoneRequest
		wantState   coordinatorState
		wantSends   []sentCall
		wantCleared bool
	}{
		{
			name:      "StaleTurnFenced",
			state:     st([]string{"c"}, running),
			req:       TurnDoneRequest{TurnID: "t-old", Outcome: OutcomeCompleted},
			wantState: st([]string{"c"}, running),
		},
		{
			name:      "NoActiveFenced",
			state:     st([]string{"c"}, nil),
			req:       TurnDoneRequest{TurnID: "t0", Outcome: OutcomeCompleted},
			wantState: st([]string{"c"}, nil),
		},
		{
			name:      "CompletedStartsNext",
			state:     st([]string{"c"}, running),
			req:       TurnDoneRequest{TurnID: "t0", Outcome: OutcomeCompleted},
			wantState: st(nil, startedTurn("c")),
			wantSends: []sentCall{runBurst("c")},
		},
		{
			name:      "TimeoutClearsActiveAndStartsNext",
			state:     st([]string{"c", "d"}, running),
			req:       TurnDoneRequest{TurnID: "t0", Outcome: OutcomeTimeout},
			wantState: st(nil, startedTurn("c", "d")),
			wantSends: []sentCall{runBurst("c", "d")},
		},
		{
			name:        "FailedWithNothingPendingClearsAll",
			state:       st(nil, running),
			req:         TurnDoneRequest{TurnID: "t0", Outcome: OutcomeFailed},
			wantCleared: true,
		},
		{
			name:  "RescheduleWaitsAndKicksLater",
			state: st([]string{"c"}, running),
			req:   TurnDoneRequest{TurnID: "t0", Outcome: OutcomeReschedule, RescheduleDelayMs: 1500},
			wantState: st([]string{"a", "b", "c"},
				&ActiveTurn{TurnID: "t0", ItemIDs: []string{"a", "b"}, RunnerInvocationID: "inv-0", Waiting: true}),
			wantSends: []sentCall{threadSend(tcKey, HandlerKick, KickRequest{TurnID: "t0"}, 1500*time.Millisecond)},
		},
		{
			name:      "UnhandledDrainedIDsRequeuedAtFront",
			state:     st([]string{"c"}, running),
			req:       TurnDoneRequest{TurnID: "t0", Outcome: OutcomeCompleted, HandledIDs: []string{"a"}},
			wantState: st(nil, startedTurn("b", "c")),
			wantSends: []sentCall{runBurst("b", "c")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			require.NoError(t, NewThreadCoordinator(nil, nil, "aerial").OnTurnDone(h.objectCtx(), tc.req))
			assert.Equal(t, tc.wantState, h.snapshot(t))
			assert.Equal(t, tc.wantSends, h.sends)
			_, hasPending := h.state[StateKeyPending]
			_, hasActive := h.state[StateKeyActive]
			assert.Equal(t, tc.wantCleared, !hasPending && !hasActive)
		})
	}
}

func TestThreadCoordinator_Kick(t *testing.T) {
	t.Parallel()
	waiting := &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-0", Waiting: true}
	running := &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-0"}
	tests := []struct {
		name      string
		state     coordinatorState
		req       KickRequest
		wantState coordinatorState
		wantSends []sentCall
	}{
		{name: "MismatchNoop", state: st([]string{"a"}, waiting), req: KickRequest{TurnID: "t-other"}, wantState: st([]string{"a"}, waiting)},
		{name: "NotWaitingNoop", state: st([]string{"b"}, running), req: KickRequest{TurnID: "t0"}, wantState: st([]string{"b"}, running)},
		{name: "WaitingRestarts", state: st([]string{"a", "b"}, waiting), req: KickRequest{TurnID: "t0"}, wantState: st(nil, startedTurn("a", "b")), wantSends: []sentCall{runBurst("a", "b")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			require.NoError(t, NewThreadCoordinator(nil, nil, "aerial").Kick(h.objectCtx(), tc.req))
			assert.Equal(t, tc.wantState, h.snapshot(t))
			assert.Equal(t, tc.wantSends, h.sends)
		})
	}
}

func TestThreadCoordinator_CancelTurn(t *testing.T) {
	t.Parallel()
	t1 := &ActiveTurn{TurnID: "t1", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-r1"}
	tests := []struct {
		name        string
		state       coordinatorState
		rows        []db.Message
		req         CancelTurnRequest
		cancelStep  string
		sabotageSQL string
		wantResp    CancelTurnResponse
		wantSends   []sentCall
		wantRows    map[string]rowWant
		wantCode    int
	}{
		{
			name:      "UnstartedRunnerFailsPendingActiveIDs",
			state:     st([]string{"b"}, t1),
			rows:      []db.Message{msgRow("a", tcKey, db.StatusPending), msgRow("b", tcKey, db.StatusPending)},
			wantResp:  CancelTurnResponse{Status: "ok", CancelledCount: 2, CancelledActiveTurn: true},
			wantSends: []sentCall{threadSend(tcKey, HandlerClearPending, ClearPendingRequest{IDs: []string{"b"}, CancelActive: true, TurnID: "t1", ActiveItemIDs: []string{"a"}, Reason: cancelledByOperatorReason}, 0)},
			wantRows:  map[string]rowWant{"a": {status: db.StatusFailed, errText: cancelledByOperatorReason}, "b": {status: db.StatusFailed, errText: cancelledByOperatorReason}},
		},
		{
			name:      "SnapshotRaceLeavesClaimedRows",
			state:     st([]string{"b"}, t1),
			rows:      []db.Message{msgRow("a", tcKey, db.StatusCompleted), msgRow("b", tcKey, db.StatusProcessing)},
			req:       CancelTurnRequest{Reason: "stop"},
			wantResp:  CancelTurnResponse{Status: "ok", CancelledCount: 0, CancelledActiveTurn: true},
			wantSends: []sentCall{threadSend(tcKey, HandlerClearPending, ClearPendingRequest{IDs: []string{"b"}, CancelActive: true, TurnID: "t1", ActiveItemIDs: []string{"a"}, Reason: "stop"}, 0)},
			wantRows:  map[string]rowWant{"a": {status: db.StatusCompleted}, "b": {status: db.StatusProcessing}},
		},
		{
			name:     "IdleNoop",
			wantResp: CancelTurnResponse{Status: "ok"},
		},
		{
			name:       "StepCancelSurfacesAsConflict",
			state:      st([]string{"b"}, nil),
			rows:       []db.Message{msgRow("b", tcKey, db.StatusPending)},
			cancelStep: StepRecordCancelled,
			wantCode:   CodeQueueConflict,
		},
		{
			name:        "StepStoreFailureIsTerminal",
			state:       st([]string{"b"}, nil),
			rows:        []db.Message{msgRow("b", tcKey, db.StatusPending)},
			sabotageSQL: failTriggerSQL("messages", "UPDATE", "23505"),
			wantCode:    500,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var store coordinatorStore
			var sqlStore *db.SQLStore
			if len(tc.rows) > 0 || len(tc.wantRows) > 0 {
				sqlStore = seedStore(t, tc.rows, nil, tc.sabotageSQL)
				store = sqlStore
			}
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			h.cancelStep = tc.cancelStep
			resp, err := NewThreadCoordinator(store, nil, "aerial").CancelTurn(h.sharedCtx(), tc.req)
			if assertCoordinatorErr(t, err, tc.wantCode) {
				return
			}
			assert.Equal(t, tc.wantResp, resp)
			assert.Equal(t, tc.wantSends, h.sends)
			assert.Empty(t, h.cancels, "the shared handler never cancels invocations")
			assertMessageRows(t, sqlStore, tc.wantRows)
		})
	}
}

func TestThreadCoordinator_ClearPending(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		state       coordinatorState
		req         ClearPendingRequest
		wantState   coordinatorState
		wantSends   []sentCall
		wantCancels []string
		wantCleared bool
	}{
		{
			name:        "CancelsRunnerThatNeverReported",
			state:       st(nil, &ActiveTurn{TurnID: "t1", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-r1"}),
			req:         ClearPendingRequest{CancelActive: true, TurnID: "t1"},
			wantCancels: []string{"inv-r1"},
			wantCleared: true,
		},
		{
			name:        "SnapshotRaceCancelsT2FromBacklog",
			state:       st([]string{"c"}, &ActiveTurn{TurnID: "t2", ItemIDs: []string{"b"}, RunnerInvocationID: "inv-r2"}),
			req:         ClearPendingRequest{IDs: []string{"b"}, CancelActive: true, TurnID: "t1"},
			wantState:   st(nil, startedTurn("c")),
			wantSends:   []sentCall{runBurst("c")},
			wantCancels: []string{"inv-r2"},
		},
		{
			name:      "T2WithPostSnapshotIDKeepsRunning",
			state:     st([]string{"b"}, &ActiveTurn{TurnID: "t2", ItemIDs: []string{"b", "new"}, RunnerInvocationID: "inv-r2"}),
			req:       ClearPendingRequest{IDs: []string{"b"}, CancelActive: true, TurnID: "t1"},
			wantState: st(nil, &ActiveTurn{TurnID: "t2", ItemIDs: []string{"b", "new"}, RunnerInvocationID: "inv-r2"}),
		},
		{
			name:        "WaitingTurnClearedWithoutCancel",
			state:       st([]string{"a", "z"}, &ActiveTurn{TurnID: "t1", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-r1", Waiting: true}),
			req:         ClearPendingRequest{IDs: []string{"a"}, CancelActive: true, TurnID: "t1"},
			wantState:   st(nil, startedTurn("z")),
			wantSends:   []sentCall{runBurst("z")},
			wantCancels: nil,
		},
		{
			name:      "EmptyBodyStartsIdleBacklog",
			state:     st([]string{"a"}, nil),
			req:       ClearPendingRequest{},
			wantState: st(nil, startedTurn("a")),
			wantSends: []sentCall{runBurst("a")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			require.NoError(t, NewThreadCoordinator(nil, nil, "aerial").ClearPending(h.objectCtx(), tc.req))
			assert.Equal(t, tc.wantState, h.snapshot(t))
			assert.Equal(t, tc.wantSends, h.sends)
			assert.Equal(t, tc.wantCancels, h.cancels)
			_, hasPending := h.state[StateKeyPending]
			_, hasActive := h.state[StateKeyActive]
			assert.Equal(t, tc.wantCleared, !hasPending && !hasActive)
		})
	}
}

func TestThreadCoordinator_Status(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		state coordinatorState
		want  CoordinatorStatus
	}{
		{name: "Idle", want: CoordinatorStatus{}},
		{name: "Busy", state: st([]string{"b"}, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}), want: CoordinatorStatus{Pending: []string{"b"}, Active: &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, tc.state)
			got, err := NewThreadCoordinator(nil, nil, "aerial").Status(h.sharedCtx())
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

type fakeChecklistDetacherResolver struct {
	fakeThreadResolver

	handlers map[string]runner.ChecklistHandler
}

func (f fakeChecklistDetacherResolver) ChecklistHandlerByTurnID(turnID string) runner.ChecklistHandler {
	return f.handlers[turnID]
}

func TestThreadCoordinator_OnTurnDonePreservesChecklistAndStartNextClearsIt(t *testing.T) {
	t.Parallel()
	seed := mustJSON(t, threadChecklistHandoff{
		TurnID:    "t0",
		ChannelID: tcKey,
		MessageID: "msg-keep",
		Items:     []string{"Step 1", "Step 2"},
	})

	hDone := newCoordHarness(t, tcKey, tcInv, st(nil, &ActiveTurn{TurnID: "t0", ItemIDs: []string{"a"}, RunnerInvocationID: "inv-0"}))
	hDone.state[StateKeyChecklistHandoff] = seed
	require.NoError(t, NewThreadCoordinator(nil, nil, "aerial").OnTurnDone(hDone.objectCtx(), TurnDoneRequest{TurnID: "t0", Outcome: OutcomeCompleted}))
	assert.Zero(t, hDone.clearAlls)
	assert.Contains(t, hDone.state, StateKeyChecklistHandoff)
	assert.NotContains(t, hDone.state, StateKeyPending)
	assert.NotContains(t, hDone.state, StateKeyActive)

	hNext := newCoordHarness(t, tcKey, tcInv, st(nil, nil))
	hNext.state[StateKeyChecklistHandoff] = seed
	require.NoError(t, NewThreadCoordinator(nil, nil, "aerial").Append(hNext.objectCtx(), AppendRequest{IDs: []string{"m-next"}}))
	assert.NotContains(t, hNext.state, StateKeyChecklistHandoff)
}

func TestThreadCoordinator_RecordChecklist(t *testing.T) {
	t.Parallel()
	startedAt := time.Unix(1700000100, 0).UTC()
	tests := []struct {
		name                string
		active              *ActiveTurn
		existing            *threadChecklistHandoff
		req                 cardwire.ChecklistHandoffRecordRequest
		wantCode            int
		wantTurnID          string
		wantTitle           string
		wantMsgID           string
		wantChan            string
		wantItems           []string
		wantStartedAt       time.Time
		wantExactFinishedAt time.Time
		wantClaim           string
		wantFin             bool
	}{
		{
			name:     "EmptyTurnIDReturns400",
			req:      cardwire.ChecklistHandoffRecordRequest{MessageID: "msg-1"},
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "EmptyMessageIDReturns400",
			req:      cardwire.ChecklistHandoffRecordRequest{TurnID: "t1"},
			wantCode: http.StatusBadRequest,
		},
		{
			name:          "RecordsActiveChecklistWithDefaultChannel",
			req:           cardwire.ChecklistHandoffRecordRequest{TurnID: "t1", Title: "  Deploy Plan  ", MessageID: "msg-1", Items: []string{" One ", "", "Two"}, StartedAt: startedAt},
			wantTurnID:    "t1",
			wantTitle:     "Deploy Plan",
			wantMsgID:     "msg-1",
			wantChan:      tcKey,
			wantItems:     []string{"One", "Two"},
			wantStartedAt: startedAt,
		},
		{
			name:       "RecordsFinishedChecklistSetsFinishedAt",
			req:        cardwire.ChecklistHandoffRecordRequest{TurnID: "t1", ChannelID: "chan-custom", MessageID: "msg-1", Items: []string{"One"}, Finished: true},
			wantTurnID: "t1",
			wantMsgID:  "msg-1",
			wantChan:   "chan-custom",
			wantItems:  []string{"One"},
			wantFin:    true,
		},
		{
			name:                "PreservesExistingFinishedAtForSameTurn",
			existing:            &threadChecklistHandoff{TurnID: "t1", ChannelID: tcKey, MessageID: "msg-1", FinishedAt: startedAt},
			req:                 cardwire.ChecklistHandoffRecordRequest{TurnID: "t1", MessageID: "msg-1", Items: []string{"One"}, Finished: true},
			wantTurnID:          "t1",
			wantMsgID:           "msg-1",
			wantChan:            tcKey,
			wantItems:           []string{"One"},
			wantExactFinishedAt: startedAt,
			wantFin:             true,
		},
		{
			name:       "NewTurnIDReplacesPriorChecklist",
			existing:   &threadChecklistHandoff{TurnID: "t-old", MessageID: "msg-old", ClaimedByBuildID: "build-old"},
			req:        cardwire.ChecklistHandoffRecordRequest{TurnID: "t-new", MessageID: "msg-new"},
			wantTurnID: "t-new",
			wantMsgID:  "msg-new",
			wantChan:   tcKey,
		},
		{
			name:       "AlreadyClaimedTurnIsNotOverwritten",
			existing:   &threadChecklistHandoff{TurnID: "t1", ChannelID: tcKey, MessageID: "msg-claimed", Items: []string{"Keep"}, ClaimedByBuildID: "build-1"},
			req:        cardwire.ChecklistHandoffRecordRequest{TurnID: "t1", MessageID: "msg-updated", Finished: true},
			wantTurnID: "t1",
			wantMsgID:  "msg-claimed",
			wantChan:   tcKey,
			wantItems:  []string{"Keep"},
			wantClaim:  "build-1",
		},
		{
			name:       "StaleTurnIgnoredWhileNewerTurnActive",
			active:     &ActiveTurn{TurnID: "t2", ItemIDs: []string{"m2"}},
			existing:   &threadChecklistHandoff{TurnID: "t2", ChannelID: tcKey, MessageID: "msg-t2", Items: []string{"Active"}},
			req:        cardwire.ChecklistHandoffRecordRequest{TurnID: "t1", MessageID: "msg-stale", Finished: true},
			wantTurnID: "t2",
			wantMsgID:  "msg-t2",
			wantChan:   tcKey,
			wantItems:  []string{"Active"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, coordinatorState{active: tc.active})
			if tc.existing != nil {
				h.state[StateKeyChecklistHandoff] = mustJSON(t, tc.existing)
			}
			err := NewThreadCoordinator(nil, nil, "aerial").RecordChecklist(h.objectCtx(), tc.req)
			if assertCoordinatorErr(t, err, tc.wantCode) {
				return
			}
			var got threadChecklistHandoff
			require.NoError(t, json.Unmarshal(h.state[StateKeyChecklistHandoff], &got))
			assert.Equal(t, tc.wantTurnID, got.TurnID)
			assert.Equal(t, tc.wantTitle, got.Title)
			assert.Equal(t, tc.wantMsgID, got.MessageID)
			assert.Equal(t, tc.wantChan, got.ChannelID)
			assert.Equal(t, tc.wantItems, got.Items)
			assert.True(t, got.StartedAt.Equal(tc.wantStartedAt), "StartedAt = %v, want %v", got.StartedAt, tc.wantStartedAt)
			assert.Equal(t, tc.wantClaim, got.ClaimedByBuildID)
			assert.Equal(t, tc.wantFin, !got.FinishedAt.IsZero())
			if !tc.wantExactFinishedAt.IsZero() {
				assert.True(t, got.FinishedAt.Equal(tc.wantExactFinishedAt), "FinishedAt = %v, want %v", got.FinishedAt, tc.wantExactFinishedAt)
			}
		})
	}
}

func TestThreadCoordinator_ClaimChecklistHandoff(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []progresscard.Step{{Stage: progresscard.StageInProgress, Tag: "aerial", Label: "Check"}}, normalizeHandoffSteps([]progresscard.Step{
		{Stage: progresscard.StageInProgress, Tag: " aerial ", Label: "  Check  "},
		{Label: "  "},
	}, nil))
	startedAt := time.Unix(1700000100, 0).UTC()
	now := time.Now().UTC()
	tests := []struct {
		name         string
		existing     *threadChecklistHandoff
		req          cardwire.ClaimChecklistHandoffRequest
		attachLive   bool
		wantCode     int
		wantResp     cardwire.ClaimChecklistHandoffResponse
		wantDetached bool
		wantCleared  bool
	}{
		{
			name:     "EmptyBuildIDReturns400",
			req:      cardwire.ClaimChecklistHandoffRequest{BuildID: "   "},
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "NoChecklistReturnsUnclaimed",
			req:      cardwire.ClaimChecklistHandoffRequest{BuildID: "build-1"},
			wantResp: cardwire.ClaimChecklistHandoffResponse{Claimed: false},
		},
		{
			name:         "CardKeyWithoutMessageIDReturnsUnclaimedWithoutDetaching",
			existing:     &threadChecklistHandoff{TurnID: "t-pending-delivery", CardKey: "turn:t-pending-delivery", ChannelID: tcKey, Items: []string{"Inspect", "Build"}, StartedAt: startedAt},
			req:          cardwire.ClaimChecklistHandoffRequest{BuildID: "build-pending"},
			attachLive:   true,
			wantResp:     cardwire.ClaimChecklistHandoffResponse{Claimed: false},
			wantDetached: false,
		},
		{
			name:         "ActiveTurnClaimsAndDetachesLiveUpdater",
			existing:     &threadChecklistHandoff{TurnID: "t-live", ChannelID: tcKey, MessageID: "msg-live", Items: []string{"Inspect", "Build"}, StartedAt: startedAt},
			req:          cardwire.ClaimChecklistHandoffRequest{BuildID: "build-1"},
			attachLive:   true,
			wantResp:     cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: tcKey, MessageID: "msg-live", Items: []string{"Inspect", "Build"}, Steps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Inspect"}, {Stage: progresscard.StageDone, Label: "Build"}}, StartedAt: startedAt},
			wantDetached: true,
		},
		{
			name:     "PostTurnWithinWindowClaimsSuccessfully",
			existing: &threadChecklistHandoff{TurnID: "t-done", ChannelID: tcKey, MessageID: "msg-done", Items: []string{"Step 1"}, StartedAt: startedAt, FinishedAt: now.Add(-30 * time.Second)},
			req:      cardwire.ClaimChecklistHandoffRequest{BuildID: "build-2"},
			wantResp: cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: tcKey, MessageID: "msg-done", Items: []string{"Step 1"}, Steps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "Step 1"}}, StartedAt: startedAt},
		},
		{
			name:        "PostTurnExpiredReturnsUnclaimedAndClears",
			existing:    &threadChecklistHandoff{TurnID: "t-exp", ChannelID: tcKey, MessageID: "msg-exp", FinishedAt: now.Add(-3 * time.Minute)},
			req:         cardwire.ClaimChecklistHandoffRequest{BuildID: "build-3"},
			wantResp:    cardwire.ClaimChecklistHandoffResponse{Claimed: false},
			wantCleared: true,
		},
		{
			name:     "IdempotentReplaySameBuildReturnsClaimed",
			existing: &threadChecklistHandoff{TurnID: "t-rep", ChannelID: tcKey, MessageID: "msg-rep", Items: []string{"One"}, StartedAt: startedAt, ClaimedByBuildID: "build-4"},
			req:      cardwire.ClaimChecklistHandoffRequest{BuildID: "build-4"},
			wantResp: cardwire.ClaimChecklistHandoffResponse{Claimed: true, ChannelID: tcKey, MessageID: "msg-rep", Items: []string{"One"}, Steps: []progresscard.Step{{Stage: progresscard.StageDone, Label: "One"}}, StartedAt: startedAt},
		},
		{
			name:     "SecondBuildRejected",
			existing: &threadChecklistHandoff{TurnID: "t-busy", ChannelID: tcKey, MessageID: "msg-busy", ClaimedByBuildID: "build-owner"},
			req:      cardwire.ClaimChecklistHandoffRequest{BuildID: "build-other"},
			wantResp: cardwire.ClaimChecklistHandoffResponse{Claimed: false},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, coordinatorState{})
			if tc.existing != nil {
				h.state[StateKeyChecklistHandoff] = mustJSON(t, tc.existing)
			}
			var resolver threadResolver
			var liveUpdater *ChecklistUpdater
			if tc.attachLive {
				client := newFakeCardClient()
				liveUpdater = NewChecklistUpdater(tcKey, nil,
					WithChecklistCardClient(client),
					WithChecklistCardKey("turn:"+tc.existing.TurnID),
					WithChecklistSnapshot(&ChecklistSnapshot{
						ChannelID: tcKey,
						Title:     "Live",
						Items:     []ChecklistItem{{Subject: "Inspect", Status: ChecklistStatusInProgress}, {Subject: "Build", Status: ChecklistStatusPending}},
						MessageID: "msg-live",
						StartedAt: startedAt,
					}),
				)
				defer liveUpdater.FlushAndStop(ChecklistOutcomeCompleted)
				resolver = fakeChecklistDetacherResolver{
					handlers: map[string]runner.ChecklistHandler{
						tc.existing.TurnID: checklistHandlerAdapter{updater: liveUpdater},
					},
				}
			}

			resp, err := NewThreadCoordinator(nil, resolver, "aerial").ClaimChecklistHandoff(h.objectCtx(), tc.req)
			if assertCoordinatorErr(t, err, tc.wantCode) {
				return
			}
			assert.Equal(t, tc.wantResp, resp)
			if tc.wantCleared {
				assert.NotContains(t, h.state, StateKeyChecklistHandoff)
			}
			if tc.attachLive {
				liveUpdater.mu.Lock()
				handedOff := liveUpdater.handedOff
				liveUpdater.mu.Unlock()
				assert.Equal(t, tc.wantDetached, handedOff)
			}
		})
	}
}

func TestThreadCoordinator_RescheduleContinuationIsolatesNewPending(t *testing.T) {
	t.Parallel()
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		active: &ActiveTurn{TurnID: "turn-1", ItemIDs: []string{"m1"}, RunnerInvocationID: "run-1"},
	})
	tc := NewThreadCoordinator(nil, nil, "aerial")
	cont := &TurnContinuation{Ordinal: 1, Resume: true, AutoResumes: 1, LeaseDrained: true}

	require.NoError(t, tc.OnTurnDone(h.objectCtx(), TurnDoneRequest{
		TurnID: "turn-1", Outcome: OutcomeReschedule, RescheduleDelayMs: 1000, Continuation: cont,
	}))
	require.NoError(t, tc.Append(h.objectCtx(), AppendRequest{IDs: []string{"m2"}}))

	require.NoError(t, tc.Kick(h.objectCtx(), KickRequest{TurnID: "turn-1"}))

	status, err := tc.Status(h.objectCtx())
	require.NoError(t, err)
	require.NotNil(t, status.Active)
	assert.Equal(t, []string{"m1"}, status.Active.ItemIDs)
	assert.Equal(t, []string{"m2"}, status.Pending)
}

type fakeChecklistFinalizerResolver struct {
	finalized []struct {
		threadID string
		turnID   string
		snap     *ChecklistSnapshot
	}
}

func (*fakeChecklistFinalizerResolver) RedirectBuildPrompt(channelID, _ string) string {
	return channelID
}

func (*fakeChecklistFinalizerResolver) ResolveTargetThread(channelID, _, _ string, _ time.Time) string {
	return channelID
}

func (r *fakeChecklistFinalizerResolver) FinalizeChecklistError(threadID, turnID string, snap *ChecklistSnapshot) {
	r.finalized = append(r.finalized, struct {
		threadID string
		turnID   string
		snap     *ChecklistSnapshot
	}{threadID: threadID, turnID: turnID, snap: snap})
}

func TestThreadCoordinator_CancelWaitingDrainHandoffFailsRowsAndFinalizesChecklist(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-waiting-card",
		Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
	}
	sqlStore := seedStore(t, []db.Message{
		msgRow("m1", tcKey, db.StatusProcessing),
		msgRow("m0", tcKey, db.StatusPending),
		msgRow("m2", tcKey, db.StatusPending),
	}, nil, "")
	resolver := &fakeChecklistFinalizerResolver{}
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		pending: []string{"m0"},
		active:  &ActiveTurn{TurnID: "turn-1", ItemIDs: []string{"m1"}, RunnerInvocationID: "run-1"},
	})
	tc := NewThreadCoordinator(sqlStore, resolver, "aerial")
	cont := &TurnContinuation{Ordinal: 1, Resume: true, Checklist: snap, LeaseDrained: true}

	require.NoError(t, tc.OnTurnDone(h.objectCtx(), TurnDoneRequest{
		TurnID: "turn-1", Outcome: OutcomeReschedule, RescheduleDelayMs: 1000, Continuation: cont,
	}))

	cancelResp, err := tc.CancelTurn(h.objectCtx(), CancelTurnRequest{Reason: "user stop"})
	require.NoError(t, err)
	assert.Equal(t, 2, cancelResp.CancelledCount)
	assert.False(t, cancelResp.CancelledActiveTurn)

	// Append m2 after the cancel snapshot; ClearPending must leave it untouched.
	require.NoError(t, tc.Append(h.objectCtx(), AppendRequest{IDs: []string{"m2"}}))

	var clearReq ClearPendingRequest
	foundClear := false
	for _, s := range h.sends {
		if s.Method == HandlerClearPending {
			var ok bool
			clearReq, ok = s.Input.(ClearPendingRequest)
			require.True(t, ok)
			foundClear = true
		}
	}
	require.True(t, foundClear)
	require.NoError(t, tc.ClearPending(h.objectCtx(), clearReq))

	assertMessageRows(t, sqlStore, map[string]rowWant{
		"m0": {status: db.StatusFailed, errText: "user stop"},
		"m1": {status: db.StatusFailed, errText: "user stop"},
		"m2": {status: db.StatusPending},
	})
	require.Len(t, resolver.finalized, 1)
	assert.Equal(t, tcKey, resolver.finalized[0].threadID)
	assert.Equal(t, "turn-1", resolver.finalized[0].turnID)
	assert.Equal(t, snap, resolver.finalized[0].snap)
}

func TestThreadCoordinator_KickDropsStaleContinuationAndFinalizesChecklist(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-dropped-card",
		Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
	}
	resolver := &fakeChecklistFinalizerResolver{}
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		pending: []string{"m2"},
		active: &ActiveTurn{
			TurnID:  "turn-1",
			ItemIDs: []string{"m1"},
			Waiting: true,
			Continuation: &TurnContinuation{
				ItemIDs:      []string{"m1"},
				Ordinal:      1,
				Checklist:    snap,
				LeaseDrained: true,
			},
		},
	})
	tc := NewThreadCoordinator(nil, resolver, "aerial")
	require.NoError(t, tc.Kick(h.objectCtx(), KickRequest{TurnID: "turn-1"}))
	require.Len(t, resolver.finalized, 1)
	assert.Equal(t, snap, resolver.finalized[0].snap)
}

func TestThreadCoordinator_CancelRaceWithRescheduleBeforeClearPending(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-race-card",
		Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
	}
	sqlStore := seedStore(t, []db.Message{
		msgRow("m1", tcKey, db.StatusProcessing),
		msgRow("m2", tcKey, db.StatusPending),
	}, nil, "")
	resolver := &fakeChecklistFinalizerResolver{}
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		active: &ActiveTurn{TurnID: "turn-1", ItemIDs: []string{"m1"}, RunnerInvocationID: "run-1"},
	})
	tc := NewThreadCoordinator(sqlStore, resolver, "aerial")

	// Cancel snapshot taken while turn-1 is still running (Waiting=false).
	cancelResp, err := tc.CancelTurn(h.sharedCtx(), CancelTurnRequest{Reason: "user stop"})
	require.NoError(t, err)
	assert.True(t, cancelResp.CancelledActiveTurn)

	var clearReq ClearPendingRequest
	foundClear := false
	for _, s := range h.sends {
		if s.Method == HandlerClearPending {
			var ok bool
			clearReq, ok = s.Input.(ClearPendingRequest)
			require.True(t, ok)
			foundClear = true
		}
	}
	require.True(t, foundClear)

	// Drain handoff OnTurnDone lands before ClearPending, moving turn-1 to Waiting.
	require.NoError(t, tc.OnTurnDone(h.objectCtx(), TurnDoneRequest{
		TurnID: "turn-1", Outcome: OutcomeReschedule, RescheduleDelayMs: 1000,
		Continuation: &TurnContinuation{Ordinal: 1, Resume: true, Checklist: snap, LeaseDrained: true},
	}))
	// Post-snapshot append must remain untouched.
	require.NoError(t, tc.Append(h.objectCtx(), AppendRequest{IDs: []string{"m2"}}))

	require.NoError(t, tc.ClearPending(h.objectCtx(), clearReq))

	assertMessageRows(t, sqlStore, map[string]rowWant{
		"m1": {status: db.StatusFailed, errText: "user stop"},
		"m2": {status: db.StatusPending},
	})
	require.Len(t, resolver.finalized, 1)
	assert.Equal(t, snap, resolver.finalized[0].snap)
	status, err := tc.Status(h.sharedCtx())
	require.NoError(t, err)
	require.NotNil(t, status.Active)
	assert.Equal(t, []string{"m2"}, status.Active.ItemIDs)
}

func TestThreadCoordinator_GetChecklistHandoff(t *testing.T) {
	t.Parallel()
	startedAt := time.Unix(1700000100, 0).UTC()
	stepStart := time.Unix(1700000110, 0).UTC()
	stepDone := time.Unix(1700000120, 0).UTC()
	activeSteps := []progresscard.Step{
		{Stage: progresscard.StageDone, Label: "Inspect", StartedAt: stepStart, CompletedAt: stepDone},
		{Stage: progresscard.StageInProgress, Label: "Patch", StartedAt: stepDone},
		{Stage: progresscard.StagePending, Label: "Verify"},
	}
	tests := []struct {
		name     string
		existing *threadChecklistHandoff
		req      cardwire.GetChecklistHandoffRequest
		wantResp cardwire.GetChecklistHandoffResponse
	}{
		{
			name:     "MissingReturnsNotFound",
			req:      cardwire.GetChecklistHandoffRequest{TurnID: "t1"},
			wantResp: cardwire.GetChecklistHandoffResponse{Found: false},
		},
		{
			name: "ActiveMatchingTurnReturnsFound",
			existing: &threadChecklistHandoff{
				TurnID:    "t1",
				CardKey:   "turn:t1",
				ChannelID: tcKey,
				Title:     "Fix Crash",
				MessageID: "msg-1",
				Items:     []string{"Inspect", "Patch", "Verify"},
				Steps:     activeSteps,
				StartedAt: startedAt,
			},
			req: cardwire.GetChecklistHandoffRequest{TurnID: "t1"},
			wantResp: cardwire.GetChecklistHandoffResponse{
				Found:     true,
				TurnID:    "t1",
				CardKey:   "turn:t1",
				ChannelID: tcKey,
				Title:     "Fix Crash",
				MessageID: "msg-1",
				Items:     []string{"Inspect", "Patch", "Verify"},
				Steps:     activeSteps,
				StartedAt: startedAt,
			},
		},
		{
			name: "EmptyTurnIDReturnsActiveHandoff",
			existing: &threadChecklistHandoff{
				TurnID:    "t1",
				CardKey:   "turn:t1",
				ChannelID: tcKey,
				Title:     "Fix Crash",
				MessageID: "msg-1",
				Items:     []string{"Inspect"},
				StartedAt: startedAt,
			},
			req: cardwire.GetChecklistHandoffRequest{},
			wantResp: cardwire.GetChecklistHandoffResponse{
				Found:     true,
				TurnID:    "t1",
				CardKey:   "turn:t1",
				ChannelID: tcKey,
				Title:     "Fix Crash",
				MessageID: "msg-1",
				Items:     []string{"Inspect"},
				Steps:     []progresscard.Step{{Stage: progresscard.StageDone, Label: "Inspect"}},
				StartedAt: startedAt,
			},
		},
		{
			name: "TurnMismatchReturnsNotFound",
			existing: &threadChecklistHandoff{
				TurnID:    "t1",
				CardKey:   "turn:t1",
				ChannelID: tcKey,
				MessageID: "msg-1",
				Items:     []string{"Inspect"},
			},
			req:      cardwire.GetChecklistHandoffRequest{TurnID: "t2"},
			wantResp: cardwire.GetChecklistHandoffResponse{Found: false},
		},
		{
			name: "ClaimedByBuildReturnsNotFound",
			existing: &threadChecklistHandoff{
				TurnID:           "t1",
				CardKey:          "turn:t1",
				ChannelID:        tcKey,
				MessageID:        "msg-1",
				Items:            []string{"Inspect"},
				ClaimedByBuildID: "build-1",
			},
			req:      cardwire.GetChecklistHandoffRequest{TurnID: "t1"},
			wantResp: cardwire.GetChecklistHandoffResponse{Found: false},
		},
		{
			name: "FinishedReturnsNotFound",
			existing: &threadChecklistHandoff{
				TurnID:     "t1",
				CardKey:    "turn:t1",
				ChannelID:  tcKey,
				MessageID:  "msg-1",
				Items:      []string{"Inspect"},
				FinishedAt: startedAt.Add(time.Minute),
			},
			req:      cardwire.GetChecklistHandoffRequest{TurnID: "t1"},
			wantResp: cardwire.GetChecklistHandoffResponse{Found: false},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newCoordHarness(t, tcKey, tcInv, coordinatorState{})
			if tc.existing != nil {
				h.state[StateKeyChecklistHandoff] = mustJSON(t, tc.existing)
			}
			resp, err := NewThreadCoordinator(nil, nil, "aerial").GetChecklistHandoff(h.sharedCtx(), tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantResp, resp)
		})
	}
}

func TestThreadCoordinator_StartNextFinalizesStaleHandoff(t *testing.T) {
	t.Parallel()
	startedAt := time.Unix(1700000100, 0).UTC()
	stepStart := time.Unix(1700000110, 0).UTC()
	stepDone := time.Unix(1700000120, 0).UTC()
	tests := []struct {
		name          string
		existing      *threadChecklistHandoff
		wantFinalized bool
		wantTurnID    string
		wantSnap      *ChecklistSnapshot
	}{
		{
			name: "UnfinishedUnclaimedHandoffIsFinalized",
			existing: &threadChecklistHandoff{
				TurnID:    "t-orphan",
				CardKey:   "turn:t-orphan",
				ChannelID: tcKey,
				Title:     "Orphaned Plan",
				MessageID: "msg-orphan",
				Items:     []string{"Inspect", "Patch", "Verify"},
				Steps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "Inspect", StartedAt: stepStart, CompletedAt: stepDone},
					{Stage: progresscard.StageInProgress, Label: "Patch", StartedAt: stepDone},
					{Stage: progresscard.StagePending, Label: "Verify"},
				},
				StartedAt: startedAt,
			},
			wantFinalized: true,
			wantTurnID:    "t-orphan",
			wantSnap: &ChecklistSnapshot{
				CardKey:   "turn:t-orphan",
				ChannelID: tcKey,
				Title:     "Orphaned Plan",
				MessageID: "msg-orphan",
				StartedAt: startedAt,
				Items: []ChecklistItem{
					{Subject: "Inspect", Status: ChecklistStatusCompleted, StartedAt: stepStart, CompletedAt: stepDone},
					{Subject: "Patch", Status: ChecklistStatusInProgress, StartedAt: stepDone},
					{Subject: "Verify", Status: ChecklistStatusPending},
				},
			},
		},
		{
			name: "FinishedHandoffIsNotFinalized",
			existing: &threadChecklistHandoff{
				TurnID:     "t-done",
				CardKey:    "turn:t-done",
				ChannelID:  tcKey,
				MessageID:  "msg-done",
				Items:      []string{"Inspect"},
				FinishedAt: startedAt.Add(time.Minute),
			},
			wantFinalized: false,
		},
		{
			name: "BuildClaimedHandoffIsNotFinalized",
			existing: &threadChecklistHandoff{
				TurnID:           "t-claimed",
				CardKey:          "turn:t-claimed",
				ChannelID:        tcKey,
				MessageID:        "msg-claimed",
				Items:            []string{"Inspect"},
				ClaimedByBuildID: "build-99",
			},
			wantFinalized: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resolver := &fakeChecklistFinalizerResolver{}
			h := newCoordHarness(t, tcKey, tcInv, coordinatorState{})
			h.state[StateKeyChecklistHandoff] = mustJSON(t, tc.existing)

			require.NoError(t, NewThreadCoordinator(nil, resolver, "aerial").Append(h.objectCtx(), AppendRequest{IDs: []string{"m-new"}}))
			assert.NotContains(t, h.state, StateKeyChecklistHandoff)
			if !tc.wantFinalized {
				assert.Empty(t, resolver.finalized)
				return
			}
			require.Len(t, resolver.finalized, 1)
			assert.Equal(t, tcKey, resolver.finalized[0].threadID)
			assert.Equal(t, tc.wantTurnID, resolver.finalized[0].turnID)
			assert.Equal(t, tc.wantSnap, resolver.finalized[0].snap)
		})
	}
}

func TestThreadCoordinator_CancelWaitingWithRecordedHandoffFinalizesOnce(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		CardKey:   "turn:turn-1",
		ChannelID: tcKey,
		Title:     "Waiting Plan",
		MessageID: "msg-waiting-card",
		Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
	}
	sqlStore := seedStore(t, []db.Message{
		msgRow("m1", tcKey, db.StatusProcessing),
		msgRow("m2", tcKey, db.StatusPending),
	}, nil, "")
	resolver := &fakeChecklistFinalizerResolver{}
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		pending: []string{"m2"},
		active: &ActiveTurn{
			TurnID:  "turn-1",
			ItemIDs: []string{"m1"},
			Waiting: true,
			Continuation: &TurnContinuation{
				ItemIDs:      []string{"m1"},
				Ordinal:      1,
				Checklist:    snap,
				LeaseDrained: true,
			},
		},
	})
	h.state[StateKeyChecklistHandoff] = mustJSON(t, &threadChecklistHandoff{
		TurnID:    "turn-1",
		CardKey:   "turn:turn-1",
		ChannelID: tcKey,
		Title:     "Waiting Plan",
		MessageID: "msg-waiting-card",
		Items:     []string{"Step 1"},
	})

	tc := NewThreadCoordinator(sqlStore, resolver, "aerial")
	require.NoError(t, tc.ClearPending(h.objectCtx(), ClearPendingRequest{
		TurnID:        "turn-1",
		ActiveItemIDs: []string{"m1"},
		CancelActive:  true,
		Reason:        "user stop",
	}))
	require.Len(t, resolver.finalized, 1)
	assert.Equal(t, "turn-1", resolver.finalized[0].turnID)
	assert.Equal(t, snap, resolver.finalized[0].snap)
	assert.NotContains(t, h.state, StateKeyChecklistHandoff)
}

func TestThreadCoordinator_CancelWaitingPreservesClaimedHandoff(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		CardKey:   "turn:turn-1",
		ChannelID: tcKey,
		Title:     "Claimed Plan",
		MessageID: "msg-claimed-card",
		Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
	}
	sqlStore := seedStore(t, []db.Message{
		msgRow("m1", tcKey, db.StatusProcessing),
	}, nil, "")
	resolver := &fakeChecklistFinalizerResolver{}
	h := newCoordHarness(t, tcKey, tcInv, coordinatorState{
		active: &ActiveTurn{
			TurnID:  "turn-1",
			ItemIDs: []string{"m1"},
			Waiting: true,
			Continuation: &TurnContinuation{
				ItemIDs:      []string{"m1"},
				Ordinal:      1,
				Checklist:    snap,
				LeaseDrained: true,
			},
		},
	})
	h.state[StateKeyChecklistHandoff] = mustJSON(t, &threadChecklistHandoff{
		TurnID:           "turn-1",
		CardKey:          "turn:turn-1",
		ChannelID:        tcKey,
		Title:            "Claimed Plan",
		MessageID:        "msg-claimed-card",
		Items:            []string{"Step 1"},
		ClaimedByBuildID: "build-owner",
	})

	tc := NewThreadCoordinator(sqlStore, resolver, "aerial")
	require.NoError(t, tc.ClearPending(h.objectCtx(), ClearPendingRequest{
		TurnID:        "turn-1",
		ActiveItemIDs: []string{"m1"},
		CancelActive:  true,
		Reason:        "user stop",
	}))
	var got threadChecklistHandoff
	require.Contains(t, h.state, StateKeyChecklistHandoff)
	require.NoError(t, json.Unmarshal(h.state[StateKeyChecklistHandoff], &got))
	assert.Equal(t, "build-owner", got.ClaimedByBuildID)

	resp, err := tc.ClaimChecklistHandoff(h.objectCtx(), cardwire.ClaimChecklistHandoffRequest{BuildID: "build-other"})
	require.NoError(t, err)
	assert.False(t, resp.Claimed)
}
