package runner

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func testTurnSpan(n byte) trace.SpanContext {
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1, n}, SpanID: trace.SpanID{2, n}, TraceFlags: trace.FlagsSampled})
}

// fixedToolSpans is a ToolSpanSource whose every claim resolves to span 9.
type fixedToolSpans struct{}

func (fixedToolSpans) ClaimToolSpan(context.Context, string, string, string) (trace.SpanContext, bool) {
	return testTurnSpan(9), true
}

type activeTurnRegistryCase struct {
	name         string
	set          []ActiveTurn // span n = index+1
	toolSpans    []string     // daemons given a fixedToolSpans source after set
	reset        []ActiveTurn // set again after toolSpans; span n = len(set)+index+1
	clear        []string
	get          string
	wantSpan     byte // 0 = not found
	wantToolSpan byte // span ToolSpan(get) claims; 0 = none
	target       string
	wantSole     string
	conversation string
	wantConvID   string
	wantTarget   string
}

func TestActiveTurnRegistry(t *testing.T) {
	t.Parallel()
	d1 := ActiveTurn{DaemonID: "p1/discord-1", Target: "discord", ConversationID: "conv-1"}
	d2 := ActiveTurn{DaemonID: "p1/discord-2", Target: "discord", ConversationID: "conv-2"}
	e1 := ActiveTurn{DaemonID: "p2/ephemeral:worker-0", Target: "ephemeral"}
	tests := []activeTurnRegistryCase{
		{name: "set then get", set: []ActiveTurn{d1}, get: d1.DaemonID, wantSpan: 1, target: "discord", wantSole: d1.DaemonID, conversation: "conv-1", wantConvID: d1.DaemonID, wantTarget: "discord"},
		{name: "cleared turn is gone", set: []ActiveTurn{d1}, clear: []string{d1.DaemonID}, get: d1.DaemonID, target: "discord", conversation: "conv-1"},
		{name: "two turns in a target are ambiguous", set: []ActiveTurn{d1, d2}, get: d2.DaemonID, wantSpan: 2, target: "discord", conversation: "conv-2", wantConvID: d2.DaemonID, wantTarget: "discord"},
		{name: "other targets do not count", set: []ActiveTurn{d1, e1}, get: e1.DaemonID, wantSpan: 2, target: "discord", wantSole: d1.DaemonID},
		{name: "re-set replaces the turn span", set: []ActiveTurn{d1, d1}, get: d1.DaemonID, wantSpan: 2, target: "discord", wantSole: d1.DaemonID},
		{name: "clearing one leaves the other sole", set: []ActiveTurn{d1, d2}, clear: []string{d1.DaemonID}, get: d1.DaemonID, target: "discord", wantSole: d2.DaemonID},
		{name: "turn without daemon id is ignored", set: []ActiveTurn{{Target: "discord"}}, get: "", target: "discord"},
		{name: "unknown daemon", get: "p9/x", target: "voice"},
		{name: "tool span claims through the attached source", set: []ActiveTurn{d1}, toolSpans: []string{d1.DaemonID}, get: d1.DaemonID, wantSpan: 1, wantToolSpan: 9, target: "discord", wantSole: d1.DaemonID},
		{name: "tool spans need a registered turn", toolSpans: []string{d1.DaemonID}, get: d1.DaemonID, target: "discord"},
		{name: "clear drops the tool spans", set: []ActiveTurn{d1}, toolSpans: []string{d1.DaemonID}, clear: []string{d1.DaemonID}, get: d1.DaemonID, target: "discord"},
		{name: "re-set drops the previous attempt's tool spans", set: []ActiveTurn{d1}, toolSpans: []string{d1.DaemonID}, reset: []ActiveTurn{d1}, get: d1.DaemonID, wantSpan: 2, target: "discord", wantSole: d1.DaemonID},
		{name: "setting another daemon keeps the source", set: []ActiveTurn{d1}, toolSpans: []string{d1.DaemonID}, reset: []ActiveTurn{e1}, get: d1.DaemonID, wantSpan: 1, wantToolSpan: 9, target: "discord", wantSole: d1.DaemonID},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := NewActiveTurnRegistry()
			for i, turn := range tc.set {
				r.Set(turn, testTurnSpan(byte(i+1)))
			}
			for _, id := range tc.toolSpans {
				r.SetToolSpans(id, fixedToolSpans{})
			}
			for i, turn := range tc.reset {
				r.Set(turn, testTurnSpan(byte(len(tc.set)+i+1)))
			}
			for _, id := range tc.clear {
				r.Clear(id)
			}
			assertActiveTurnRegistry(t, r, tc)
		})
	}
}

func assertActiveTurnRegistry(t *testing.T, r *ActiveTurnRegistry, tc activeTurnRegistryCase) {
	t.Helper()
	sc, ok := r.Get(tc.get)
	if assert.Equal(t, tc.wantSpan != 0, ok, "Get(%q) ok", tc.get) && ok {
		assert.True(t, sc.Equal(testTurnSpan(tc.wantSpan)), "Get(%q) = %v; want span %d", tc.get, sc.SpanID(), tc.wantSpan)
	}
	turn, turnSC, turnOK := r.Turn(tc.get)
	if assert.Equal(t, tc.wantSpan != 0, turnOK, "Turn(%q) ok", tc.get) && turnOK {
		assert.True(t, turnSC.Equal(testTurnSpan(tc.wantSpan)), "Turn(%q) span = %v; want span %d", tc.get, turnSC.SpanID(), tc.wantSpan)
	}
	if turnOK {
		assert.Equal(t, tc.get, turn.DaemonID, "Turn(%q) daemon", tc.get)
	}
	tool, ok := r.ToolSpan(context.Background(), tc.get, "github", "get_me", "toolu_1")
	if assert.Equal(t, tc.wantToolSpan != 0, ok, "ToolSpan(%q) ok", tc.get) && ok {
		assert.True(t, tool.Equal(testTurnSpan(tc.wantToolSpan)), "ToolSpan(%q) = %v; want span %d", tc.get, tool.SpanID(), tc.wantToolSpan)
	}
	sole, ok := r.SoleDaemonInTarget(tc.target)
	assert.Equal(t, tc.wantSole, sole, "SoleDaemonInTarget(%q)", tc.target)
	assert.Equal(t, tc.wantSole != "", ok, "SoleDaemonInTarget(%q) ok", tc.target)
	id, target, ok := r.DaemonByConversation(tc.conversation)
	assert.Equal(t, tc.wantConvID, id, "DaemonByConversation(%q) id", tc.conversation)
	assert.Equal(t, tc.wantTarget, target, "DaemonByConversation(%q) target", tc.conversation)
	assert.Equal(t, tc.wantConvID != "", ok, "DaemonByConversation(%q) ok", tc.conversation)
	if tc.wantConvID != "" {
		got, ok := r.Target(tc.wantConvID)
		assert.True(t, ok, "Target(%q) ok", tc.wantConvID)
		assert.Equal(t, tc.wantTarget, got, "Target(%q)", tc.wantConvID)
	}
}

func TestActiveTurnRegistry_NoOpTracer(t *testing.T) {
	t.Parallel()
	r := NewActiveTurnRegistry()

	// Empty turn without TurnID/Agent/Span is ignored.
	r.Set(ActiveTurn{DaemonID: "d-empty", Target: "discord"}, trace.SpanContext{})
	_, _, ok := r.Turn("d-empty")
	assert.False(t, ok, "expected d-empty to be ignored")

	// Turn with Agent or TurnID is stored even with invalid SpanContext.
	t1 := ActiveTurn{
		DaemonID:       "d-noop",
		Target:         "discord",
		ConversationID: "conv-noop",
		Agent:          "eri",
		TurnID:         "turn-123",
	}
	r.Set(t1, trace.SpanContext{})

	// Get returns false because SpanContext is not valid.
	sc, ok := r.Get("d-noop")
	assert.False(t, ok, "Get(d-noop) ok")
	assert.False(t, sc.IsValid(), "Get(d-noop) sc.IsValid()")

	// Turn returns the turn info and ok=true even though sc is invalid.
	gotTurn, gotSC, ok := r.Turn("d-noop")
	require.True(t, ok, "Turn(d-noop) ok")
	assert.Equal(t, "eri", gotTurn.Agent, "Turn(d-noop) Agent")
	assert.Equal(t, "turn-123", gotTurn.TurnID, "Turn(d-noop) TurnID")
	assert.Equal(t, "conv-noop", gotTurn.ConversationID, "Turn(d-noop) ConversationID")
	assert.False(t, gotSC.IsValid(), "Turn(d-noop) sc.IsValid()")

	// Target, SoleDaemonInTarget, DaemonByConversation all resolve.
	target, ok := r.Target("d-noop")
	assert.True(t, ok, "Target(d-noop) ok")
	assert.Equal(t, "discord", target, "Target(d-noop)")
	sole, ok := r.SoleDaemonInTarget("discord")
	assert.True(t, ok, "SoleDaemonInTarget(discord) ok")
	assert.Equal(t, "d-noop", sole, "SoleDaemonInTarget(discord)")
	daemonID, convTarget, ok := r.DaemonByConversation("conv-noop")
	assert.True(t, ok, "DaemonByConversation(conv-noop) ok")
	assert.Equal(t, "d-noop", daemonID, "DaemonByConversation(conv-noop) daemon")
	assert.Equal(t, "discord", convTarget, "DaemonByConversation(conv-noop) target")
}

type fixedChecklistHandler struct {
	id string
}

func (f fixedChecklistHandler) HandleChecklist(ChecklistInput) (string, error) {
	return f.id, nil
}

func TestActiveTurnRegistry_ChecklistHandler(t *testing.T) {
	t.Parallel()
	t1 := ActiveTurn{DaemonID: "p1/discord-1", Target: "discord", TurnID: "turn-1"}
	t2 := ActiveTurn{DaemonID: "p1/discord-2", Target: "discord", TurnID: "turn-2"}
	tEmpty := ActiveTurn{DaemonID: "p1/discord-empty", Target: "discord", Agent: "eri"}
	tests := []struct {
		name         string
		nilRegistry  bool
		set          []ActiveTurn
		attachDaemon string
		attachID     string
		reset        []ActiveTurn
		clear        []string
		queryDaemon  string
		queryTurnID  string
		wantID       string
	}{
		{name: "nil registry returns nil", nilRegistry: true, attachDaemon: t1.DaemonID, attachID: "h1", queryDaemon: t1.DaemonID, queryTurnID: t1.TurnID},
		{name: "attach and lookup by daemon and turn ID", set: []ActiveTurn{t1, t2}, attachDaemon: t1.DaemonID, attachID: "h1", queryDaemon: t1.DaemonID, queryTurnID: t1.TurnID, wantID: "h1"},
		{name: "unregistered daemon ignores attach", set: []ActiveTurn{t2}, attachDaemon: t1.DaemonID, attachID: "h1", queryDaemon: t1.DaemonID, queryTurnID: t1.TurnID},
		{name: "empty daemon or turn ID returns nil", set: []ActiveTurn{tEmpty}, attachDaemon: tEmpty.DaemonID, attachID: "h1", queryDaemon: "", queryTurnID: ""},
		{name: "clear removes checklist handler", set: []ActiveTurn{t1}, attachDaemon: t1.DaemonID, attachID: "h1", clear: []string{t1.DaemonID}, queryDaemon: t1.DaemonID, queryTurnID: t1.TurnID},
		{name: "re-set drops previous checklist handler", set: []ActiveTurn{t1}, attachDaemon: t1.DaemonID, attachID: "h1", reset: []ActiveTurn{t1}, queryDaemon: t1.DaemonID, queryTurnID: t1.TurnID},
		{name: "unknown turn ID returns nil", set: []ActiveTurn{t1}, attachDaemon: t1.DaemonID, attachID: "h1", queryDaemon: t2.DaemonID, queryTurnID: "turn-missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var r *ActiveTurnRegistry
			if !tc.nilRegistry {
				r = NewActiveTurnRegistry()
			}
			for i, turn := range tc.set {
				r.Set(turn, testTurnSpan(byte(i+1)))
			}
			if tc.attachID != "" {
				r.SetChecklistHandler(tc.attachDaemon, fixedChecklistHandler{id: tc.attachID})
			}
			for i, turn := range tc.reset {
				r.Set(turn, testTurnSpan(byte(len(tc.set)+i+1)))
			}
			for _, id := range tc.clear {
				r.Clear(id)
			}
			assertChecklistHandlerCase(t, r, tc.queryDaemon, tc.queryTurnID, tc.wantID)
		})
	}
}

func assertChecklistHandlerCase(t *testing.T, r *ActiveTurnRegistry, queryDaemon, queryTurnID, wantID string) {
	t.Helper()
	gotDaemon := r.ChecklistHandler(queryDaemon)
	gotTurn := r.ChecklistHandlerByTurnID(queryTurnID)
	if wantID == "" {
		assert.Nil(t, gotDaemon, "ChecklistHandler(%q)", queryDaemon)
		assert.Nil(t, gotTurn, "ChecklistHandlerByTurnID(%q)", queryTurnID)
		return
	}
	require.NotNil(t, gotDaemon, "ChecklistHandler(%q)", queryDaemon)
	require.NotNil(t, gotTurn, "ChecklistHandlerByTurnID(%q)", queryTurnID)
	res, err := gotDaemon.HandleChecklist(ChecklistInput{})
	assert.NoError(t, err, "ChecklistHandler.HandleChecklist()")
	assert.Equal(t, wantID, res, "ChecklistHandler.HandleChecklist()")
	res, err = gotTurn.HandleChecklist(ChecklistInput{})
	assert.NoError(t, err, "ChecklistHandlerByTurnID.HandleChecklist()")
	assert.Equal(t, wantID, res, "ChecklistHandlerByTurnID.HandleChecklist()")
}

func TestActiveTurnRegistry_NilAndEmptyGuards(t *testing.T) {
	t.Parallel()
	var nilReg *ActiveTurnRegistry
	nilReg.Clear("d-1")
	_, ok := nilReg.Target("d-1")
	assert.False(t, ok, "nil Target()")
	_, ok = nilReg.ToolSpan(t.Context(), "d-1", "s", "t", "c")
	assert.False(t, ok, "nil ToolSpan()")
	_, ok = nilReg.SoleDaemonInTarget("discord")
	assert.False(t, ok, "nil SoleDaemonInTarget()")

	r := NewActiveTurnRegistry()
	r.Set(ActiveTurn{DaemonID: "d-empty-target", TurnID: "turn-1"}, trace.SpanContext{})
	_, ok = r.SoleDaemonInTarget("")
	assert.False(t, ok, "empty SoleDaemonInTarget()")
}

func TestLLMCallerKey(t *testing.T) {
	t.Parallel()
	assert.Empty(t, LLMCallerKey(t.Context()), "default LLMCallerKey()")
	ctx := WithLLMCallerKey(t.Context(), "classify:chan:msg")
	assert.Equal(t, "classify:chan:msg", LLMCallerKey(ctx), "LLMCallerKey()")
}

func TestActiveTurnRegistry_ClaimEscalation(t *testing.T) {
	t.Parallel()
	var nilReg *ActiveTurnRegistry
	_, _, err := nilReg.ClaimEscalation("d-1")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)
	_, err = nilReg.ClaimEscalationByTurnID("turn-1")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)

	r := NewActiveTurnRegistry()
	r.Set(ActiveTurn{DaemonID: "d-1", Target: "discord", TargetID: "  chan-123  ", TurnID: "turn-1"}, trace.SpanContext{})
	r.Set(ActiveTurn{DaemonID: "d-no-target", Target: "discord", TurnID: "turn-no-target"}, trace.SpanContext{})

	// Empty lookup keys return not found.
	_, _, err = r.ClaimEscalation("")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)
	_, err = r.ClaimEscalationByTurnID("")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)
	_, _, err = r.ClaimEscalation("d-missing")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)
	_, err = r.ClaimEscalationByTurnID("turn-missing")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)

	// Missing TargetID returns ErrEscalationTargetMissing without consuming the claim.
	_, turnID, err := r.ClaimEscalation("d-no-target")
	assert.Equal(t, "turn-no-target", turnID)
	assert.ErrorIs(t, err, ErrEscalationTargetMissing)
	_, err = r.ClaimEscalationByTurnID("turn-no-target")
	assert.ErrorIs(t, err, ErrEscalationTargetMissing)

	// First claim by turn ID succeeds and trims TargetID.
	target, err := r.ClaimEscalationByTurnID("turn-1")
	require.NoError(t, err)
	assert.Equal(t, "chan-123", target)

	// Second claim (by either daemon ID or turn ID) returns ErrAlreadyEscalated.
	_, turnID, err = r.ClaimEscalation("d-1")
	assert.Equal(t, "turn-1", turnID)
	assert.ErrorIs(t, err, ErrAlreadyEscalated)
	_, err = r.ClaimEscalationByTurnID("turn-1")
	assert.ErrorIs(t, err, ErrAlreadyEscalated)

	// ReleaseEscalation* guards on nil, empty, and unknown keys are safe no-ops.
	nilReg.ReleaseEscalation("d-1")
	nilReg.ReleaseEscalationByTurnID("turn-1")
	r.ReleaseEscalation("")
	r.ReleaseEscalationByTurnID("")
	r.ReleaseEscalation("d-missing")
	r.ReleaseEscalationByTurnID("turn-missing")

	// Releasing by turn ID or daemon ID allows retrying the claim.
	r.ReleaseEscalationByTurnID("turn-1")
	target, err = r.ClaimEscalationByTurnID("turn-1")
	require.NoError(t, err)
	assert.Equal(t, "chan-123", target)
	r.ReleaseEscalation("d-1")
	target, turnID, err = r.ClaimEscalation("d-1")
	require.NoError(t, err)
	assert.Equal(t, "chan-123", target)
	assert.Equal(t, "turn-1", turnID)

	// Clearing and re-registering starts fresh.
	r.Clear("d-1")
	_, err = r.ClaimEscalationByTurnID("turn-1")
	assert.ErrorIs(t, err, ErrActiveTurnNotFound)
	r.Set(ActiveTurn{DaemonID: "d-1", Target: "discord", TargetID: "chan-456", TurnID: "turn-2"}, trace.SpanContext{})
	target, turnID, err = r.ClaimEscalation("d-1")
	require.NoError(t, err)
	assert.Equal(t, "chan-456", target)
	assert.Equal(t, "turn-2", turnID)
}

func TestActiveTurnRegistry_ClaimEscalationConcurrent(t *testing.T) {
	t.Parallel()
	r := NewActiveTurnRegistry()
	r.Set(ActiveTurn{DaemonID: "d-race", Target: "discord", TargetID: "chan-race", TurnID: "turn-race"}, trace.SpanContext{})

	const workers = 16
	var wg sync.WaitGroup
	var wins atomic.Int32
	var already atomic.Int32
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var err error
			if idx%2 == 0 {
				_, err = r.ClaimEscalationByTurnID("turn-race")
			} else {
				_, _, err = r.ClaimEscalation("d-race")
			}
			if err == nil {
				wins.Add(1)
			} else if assert.ErrorIs(t, err, ErrAlreadyEscalated) {
				already.Add(1)
			}
		}(i)
	}
	wg.Wait()
	assert.Equal(t, int32(1), wins.Load())
	assert.Equal(t, int32(workers-1), already.Load())
}
