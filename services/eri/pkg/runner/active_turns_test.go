package runner

import (
	"context"
	"testing"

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
	if ok != (tc.wantSpan != 0) || (ok && !sc.Equal(testTurnSpan(tc.wantSpan))) {
		t.Errorf("Get(%q) = %v, %v; want span %d", tc.get, sc.SpanID(), ok, tc.wantSpan)
	}
	turn, turnSC, turnOK := r.Turn(tc.get)
	if turnOK != (tc.wantSpan != 0) || (turnOK && !turnSC.Equal(testTurnSpan(tc.wantSpan))) {
		t.Errorf("Turn(%q) span = %v, %v; want span %d", tc.get, turnSC.SpanID(), turnOK, tc.wantSpan)
	}
	if turnOK && turn.DaemonID != tc.get {
		t.Errorf("Turn(%q) daemon = %q; want %q", tc.get, turn.DaemonID, tc.get)
	}
	tool, ok := r.ToolSpan(context.Background(), tc.get, "github", "get_me", "toolu_1")
	if ok != (tc.wantToolSpan != 0) || (ok && !tool.Equal(testTurnSpan(tc.wantToolSpan))) {
		t.Errorf("ToolSpan(%q) = %v, %v; want span %d", tc.get, tool.SpanID(), ok, tc.wantToolSpan)
	}
	sole, ok := r.SoleDaemonInTarget(tc.target)
	if sole != tc.wantSole || ok != (tc.wantSole != "") {
		t.Errorf("SoleDaemonInTarget(%q) = %q, %v; want %q", tc.target, sole, ok, tc.wantSole)
	}
	id, target, ok := r.DaemonByConversation(tc.conversation)
	if id != tc.wantConvID || target != tc.wantTarget || ok != (tc.wantConvID != "") {
		t.Errorf("DaemonByConversation(%q) = %q, %q, %v; want %q, %q", tc.conversation, id, target, ok, tc.wantConvID, tc.wantTarget)
	}
	if tc.wantConvID != "" {
		if got, ok := r.Target(tc.wantConvID); !ok || got != tc.wantTarget {
			t.Errorf("Target(%q) = %q, %v; want %q", tc.wantConvID, got, ok, tc.wantTarget)
		}
	}
}

func TestActiveTurnRegistry_NoOpTracer(t *testing.T) {
	t.Parallel()
	r := NewActiveTurnRegistry()

	// Empty turn without TurnID/Agent/Span is ignored.
	r.Set(ActiveTurn{DaemonID: "d-empty", Target: "discord"}, trace.SpanContext{})
	if _, _, ok := r.Turn("d-empty"); ok {
		t.Errorf("expected d-empty to be ignored")
	}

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
	if sc, ok := r.Get("d-noop"); ok || sc.IsValid() {
		t.Errorf("Get(d-noop) = %v, %v; want false", sc, ok)
	}

	// Turn returns the turn info and ok=true even though sc is invalid.
	gotTurn, gotSC, ok := r.Turn("d-noop")
	if !ok {
		t.Fatalf("Turn(d-noop) ok = false, want true")
	}
	if gotTurn.Agent != "eri" || gotTurn.TurnID != "turn-123" || gotTurn.ConversationID != "conv-noop" {
		t.Errorf("Turn(d-noop) = %+v, want %+v", gotTurn, t1)
	}
	if gotSC.IsValid() {
		t.Errorf("Turn(d-noop) sc.IsValid() = true, want false")
	}

	// Target, SoleDaemonInTarget, DaemonByConversation all resolve.
	if target, ok := r.Target("d-noop"); !ok || target != "discord" {
		t.Errorf("Target(d-noop) = %q, %v; want discord, true", target, ok)
	}
	if sole, ok := r.SoleDaemonInTarget("discord"); !ok || sole != "d-noop" {
		t.Errorf("SoleDaemonInTarget(discord) = %q, %v; want d-noop, true", sole, ok)
	}
	if daemonID, target, ok := r.DaemonByConversation("conv-noop"); !ok || daemonID != "d-noop" || target != "discord" {
		t.Errorf("DaemonByConversation(conv-noop) = %q, %q, %v; want d-noop, discord, true", daemonID, target, ok)
	}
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
		if gotDaemon != nil {
			t.Errorf("ChecklistHandler(%q) = %v, want nil", queryDaemon, gotDaemon)
		}
		if gotTurn != nil {
			t.Errorf("ChecklistHandlerByTurnID(%q) = %v, want nil", queryTurnID, gotTurn)
		}
		return
	}
	if gotDaemon == nil || gotTurn == nil {
		t.Fatalf("expected non-nil handlers: daemon=%v, turn=%v", gotDaemon, gotTurn)
	}
	if res, err := gotDaemon.HandleChecklist(ChecklistInput{}); err != nil || res != wantID {
		t.Errorf("ChecklistHandler.HandleChecklist() = (%q, %v), want (%q, nil)", res, err, wantID)
	}
	if res, err := gotTurn.HandleChecklist(ChecklistInput{}); err != nil || res != wantID {
		t.Errorf("ChecklistHandlerByTurnID.HandleChecklist() = (%q, %v), want (%q, nil)", res, err, wantID)
	}
}
