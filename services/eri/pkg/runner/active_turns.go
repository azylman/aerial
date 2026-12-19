package runner

import (
	"context"
	"errors"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/trace"
)

// ErrActiveTurnNotFound reports that no active turn matched the lookup key.
var ErrActiveTurnNotFound = errors.New("active turn not found")

// ErrEscalationTargetMissing reports that the matched active turn has no pre-bound escalation target ID.
var ErrEscalationTargetMissing = errors.New("active turn has no pre-bound escalation target")

// ErrAlreadyEscalated reports that the active turn has already claimed its single escalation call.
var ErrAlreadyEscalated = errors.New("escalation already claimed for this turn")

// ActiveTurn identifies the daemon process executing a turn.
type ActiveTurn struct {
	// DaemonID is the daemon's ERI_DAEMON_ID; Claude Code echoes it in the X-Eri-Daemon MCP header.
	DaemonID string
	// Target is the runtime home (discord, voice, ephemeral) whose MCP config the daemon reads.
	Target string
	// TargetID is the pre-bound Discord channel/thread ID allowed for escalate_to_discord.
	TargetID string
	// ConversationID is the agy conversation / Claude session the daemon is serving, when known.
	ConversationID string
	// Agent is the agent name executing the turn (e.g. "eri").
	Agent string
	// TurnID is the unique identifier of the turn in flight.
	TurnID string
}

// ActiveTurnOwner is implemented by session leases backed by a single daemon process. The
// worker registers the owner's ActiveTurn while the lease executes so the loopback MCP proxy
// can parent MCP calls under the turn span.
type ActiveTurnOwner interface {
	ActiveTurn() ActiveTurn
}

// ChecklistInput mirrors the progress_checklist MCP tool arguments for runner handlers.
type ChecklistInput struct {
	Title string
	Steps []string
	Add   []string
	Start int
	Done  []int
}

// ChecklistHandler handles progress_checklist MCP tool calls for an active turn.
type ChecklistHandler interface {
	HandleChecklist(input ChecklistInput) (string, error)
}

// ChecklistHandoffer is an optional interface implemented by ChecklistHandler values that support
// detaching their live Discord progress card when handed off to an external build workflow.
type ChecklistHandoffer interface {
	DetachChecklist() bool
}

type activeTurnEntry struct {
	turn      ActiveTurn
	sc        trace.SpanContext
	tools     ToolSpanSource   // the executing attempt's tool spans; nil until attached
	checklist ChecklistHandler // optional progress checklist handler; nil until attached
	escalated bool             // true once escalate_to_discord has been claimed for this turn
}

// ActiveTurnRegistry maps daemons to the span context of the turn they are executing and to
// the tool spans of the attempt in flight. It is safe for concurrent use.
type ActiveTurnRegistry struct {
	mu      sync.RWMutex
	entries map[string]activeTurnEntry
}

// NewActiveTurnRegistry returns an empty registry.
func NewActiveTurnRegistry() *ActiveTurnRegistry {
	return &ActiveTurnRegistry{entries: make(map[string]activeTurnEntry)}
}

// Set records that turn's daemon is executing the turn whose root span is sc. It replaces any
// previous entry for the daemon, dropping its tool span source.
func (r *ActiveTurnRegistry) Set(turn ActiveTurn, sc trace.SpanContext) {
	if r == nil || turn.DaemonID == "" || (!sc.IsValid() && turn.TurnID == "" && turn.Agent == "") {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[turn.DaemonID] = activeTurnEntry{turn: turn, sc: sc}
}

// SetToolSpans attaches the tool spans of daemonID's executing attempt, replacing the previous
// attempt's. It is a no-op unless Set registered daemonID.
func (r *ActiveTurnRegistry) SetToolSpans(daemonID string, src ToolSpanSource) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[daemonID]; ok {
		e.tools = src
		r.entries[daemonID] = e
	}
}

// SetChecklistHandler attaches a progress checklist handler to daemonID's executing turn.
// It is a no-op unless Set registered daemonID.
func (r *ActiveTurnRegistry) SetChecklistHandler(daemonID string, h ChecklistHandler) {
	if r == nil || daemonID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[daemonID]; ok {
		e.checklist = h
		r.entries[daemonID] = e
	}
}

// ChecklistHandler returns the progress checklist handler attached to daemonID's active turn.
func (r *ActiveTurnRegistry) ChecklistHandler(daemonID string) ChecklistHandler {
	if r == nil || daemonID == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.entries[daemonID].checklist
}

// ChecklistHandlerByTurnID returns the progress checklist handler for the active turn with turnID.
func (r *ActiveTurnRegistry) ChecklistHandlerByTurnID(turnID string) ChecklistHandler {
	if r == nil || turnID == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, e := range r.entries {
		if e.turn.TurnID == turnID {
			return e.checklist
		}
	}
	return nil
}

// ClaimEscalation atomically claims the single allowed escalation for daemonID's active turn,
// returning its pre-bound TargetID and TurnID. Missing turns return ErrActiveTurnNotFound, turns
// without a pre-bound TargetID return ErrEscalationTargetMissing without consuming the claim, and
// subsequent claims on the same turn return ErrAlreadyEscalated.
func (r *ActiveTurnRegistry) ClaimEscalation(daemonID string) (targetID, turnID string, err error) {
	if r == nil || daemonID == "" {
		return "", "", ErrActiveTurnNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[daemonID]
	if !ok {
		return "", "", ErrActiveTurnNotFound
	}
	targetID = strings.TrimSpace(e.turn.TargetID)
	if targetID == "" {
		return "", e.turn.TurnID, ErrEscalationTargetMissing
	}
	if e.escalated {
		return "", e.turn.TurnID, ErrAlreadyEscalated
	}
	e.escalated = true
	r.entries[daemonID] = e
	return targetID, e.turn.TurnID, nil
}

// ClaimEscalationByTurnID atomically claims the single allowed escalation for the active turn
// matching turnID, returning its pre-bound TargetID. Missing turns return ErrActiveTurnNotFound,
// turns without a pre-bound TargetID return ErrEscalationTargetMissing without consuming the claim,
// and subsequent claims on the same turn return ErrAlreadyEscalated.
func (r *ActiveTurnRegistry) ClaimEscalationByTurnID(turnID string) (targetID string, err error) {
	if r == nil || turnID == "" {
		return "", ErrActiveTurnNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for daemonID, e := range r.entries {
		if e.turn.TurnID != turnID {
			continue
		}
		targetID = strings.TrimSpace(e.turn.TargetID)
		if targetID == "" {
			return "", ErrEscalationTargetMissing
		}
		if e.escalated {
			return "", ErrAlreadyEscalated
		}
		e.escalated = true
		r.entries[daemonID] = e
		return targetID, nil
	}
	return "", ErrActiveTurnNotFound
}

// ReleaseEscalation resets the escalation claim for daemonID's active turn after a failed enqueue
// so the caller can retry safely under the same deterministic idempotency key.
func (r *ActiveTurnRegistry) ReleaseEscalation(daemonID string) {
	if r == nil || daemonID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[daemonID]; ok {
		e.escalated = false
		r.entries[daemonID] = e
	}
}

// ReleaseEscalationByTurnID resets the escalation claim for the active turn matching turnID after
// a failed enqueue so the caller can retry safely under the same deterministic idempotency key.
func (r *ActiveTurnRegistry) ReleaseEscalationByTurnID(turnID string) {
	if r == nil || turnID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for daemonID, e := range r.entries {
		if e.turn.TurnID != turnID {
			continue
		}
		e.escalated = false
		r.entries[daemonID] = e
		return
	}
}

// ToolSpan claims the execute_tool span behind an MCP request from daemonID (see
// ToolSpanSource). With no source attached it returns false without waiting.
func (r *ActiveTurnRegistry) ToolSpan(ctx context.Context, daemonID, server, tool, callID string) (trace.SpanContext, bool) {
	if r == nil {
		return trace.SpanContext{}, false
	}
	r.mu.RLock()
	src := r.entries[daemonID].tools
	r.mu.RUnlock()
	if src == nil {
		return trace.SpanContext{}, false
	}
	return src.ClaimToolSpan(ctx, server, tool, callID)
}

// Clear removes daemonID's active turn and its tool span source.
func (r *ActiveTurnRegistry) Clear(daemonID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, daemonID)
}

// Turn returns the active turn and its root span context for daemonID.
func (r *ActiveTurnRegistry) Turn(daemonID string) (ActiveTurn, trace.SpanContext, bool) {
	if r == nil || daemonID == "" {
		return ActiveTurn{}, trace.SpanContext{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[daemonID]
	return e.turn, e.sc, ok
}

// Get returns the span context of daemonID's active turn.
func (r *ActiveTurnRegistry) Get(daemonID string) (trace.SpanContext, bool) {
	if r == nil || daemonID == "" {
		return trace.SpanContext{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[daemonID]
	return e.sc, ok && e.sc.IsValid()
}

// Target returns the runtime target of daemonID's active turn.
func (r *ActiveTurnRegistry) Target(daemonID string) (string, bool) {
	if r == nil || daemonID == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[daemonID]
	return e.turn.Target, ok
}

// DaemonByConversation returns the daemon (and its target) whose active turn serves conversationID.
func (r *ActiveTurnRegistry) DaemonByConversation(conversationID string) (daemonID, target string, ok bool) {
	if r == nil || conversationID == "" {
		return "", "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for id, e := range r.entries {
		if e.turn.ConversationID == conversationID {
			return id, e.turn.Target, true
		}
	}
	return "", "", false
}

// SoleDaemonInTarget returns the daemon executing target's active turn when exactly one daemon
// in target is executing one; with zero or several the owner is ambiguous and ok is false.
func (r *ActiveTurnRegistry) SoleDaemonInTarget(target string) (daemonID string, ok bool) {
	if r == nil || target == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	n := 0
	for id, e := range r.entries {
		if e.turn.Target == target {
			daemonID = id
			n++
		}
	}
	if n != 1 {
		return "", false
	}
	return daemonID, true
}
