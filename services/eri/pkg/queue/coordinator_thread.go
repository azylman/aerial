package queue

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// threadResolver resolves where a prompt lands: build-notice redirects and optional Discord
// thread creation. *WorkerPool implements it.
type threadResolver interface {
	RedirectBuildPrompt(channelID, prompt string) string
	ResolveTargetThread(channelID, title, prompt string, now time.Time) string
}

type ingressWakeEvaluator interface {
	EvaluateIngressWake(ctx context.Context, threadID string, msg db.Message) (shouldEnqueue bool, completedReason string)
}

// checklistDetacher resolves an in-process ChecklistHandler by turn ID so ClaimChecklistHandoff
// can detach a still-running turn's Discord checklist updater. *WorkerPool implements it.
type checklistDetacher interface {
	ChecklistHandlerByTurnID(turnID string) runner.ChecklistHandler
}

// ThreadCoordinator is the ThreadSession Virtual Object keyed by thread ID. It
// owns the thread's turn order and its active turn; TurnRunner RunBurst executes each turn.
type ThreadCoordinator struct {
	store     coordinatorStore
	resolver  threadResolver
	detacher  checklistDetacher
	agentName string
	core      coordinatorCore
}

// NewThreadCoordinator constructs a ThreadCoordinator for agentName.
func NewThreadCoordinator(store coordinatorStore, resolver threadResolver, agentName string) *ThreadCoordinator {
	agentName = strings.TrimSpace(agentName)
	var detacher checklistDetacher
	if d, ok := resolver.(checklistDetacher); ok {
		detacher = d
	}
	var finalizer checklistFinalizer
	if f, ok := resolver.(checklistFinalizer); ok {
		finalizer = f
	}
	return &ThreadCoordinator{
		store:     store,
		resolver:  resolver,
		detacher:  detacher,
		agentName: agentName,
		core: coordinatorCore{
			selfService:           ThreadSessionServiceName(agentName),
			runnerService:         TurnRunnerServiceName(agentName),
			records:               threadRecords{store: store},
			checklistFinalizer:    finalizer,
			clearChecklistOnStart: true,
		},
	}
}

// ServiceName returns the per-agent ThreadSession service name.
func (t *ThreadCoordinator) ServiceName() string {
	return ThreadSessionServiceName(t.agentName)
}

// threadRecords maps coordinator record operations onto the messages table.
type threadRecords struct {
	store coordinatorStore
}

func (threadRecords) runnerHandler() string { return HandlerRunBurst }

func (threadRecords) runnerRequest(key, turnID string, ids []string, continuation *TurnContinuation) any {
	return BurstTurnRequest{ThreadID: key, TurnID: turnID, MessageIDs: ids, Continuation: continuation}
}

func (threadRecords) turnCap() int { return maxCoalescedBurstMessages }

func (r threadRecords) failIfPending(ctx context.Context, ids []string, reason string) ([]string, error) {
	return r.store.FailMessagesIfPending(ctx, ids, reason)
}

func (r threadRecords) failIfActive(ctx context.Context, ids []string, reason string) ([]string, error) {
	return r.store.FailMessagesIfActive(ctx, ids, reason)
}

func (r threadRecords) markSkipped(ctx context.Context, id string) error {
	_, err := r.store.SkipMessagesIfActive(ctx, []string{id}, skippedActiveTurnReason)
	return err
}

// threadEnqueueTarget picks the thread a request addresses before any redirect.
func threadEnqueueTarget(key string, req ThreadEnqueueRequest) string {
	threadID := key
	if threadID == "" {
		threadID = strings.TrimSpace(req.ChannelID)
	}
	if req.Message != nil && strings.TrimSpace(req.Message.ThreadID) != "" {
		threadID = strings.TrimSpace(req.Message.ThreadID)
	}
	return strings.TrimSpace(threadID)
}

// buildEnqueuedMessage builds the PENDING row for a request landing on finalThreadID.
func buildEnqueuedMessage(req ThreadEnqueueRequest, finalThreadID, fallbackID string, now time.Time) db.Message {
	var msg db.Message
	if req.Message != nil {
		msg = *req.Message
	} else {
		msg = db.Message{
			ID:               strings.TrimSpace(req.MessageID),
			ThreadID:         finalThreadID,
			AuthorID:         httpClientAuthorID,
			AuthorName:       "HTTP Client",
			IsAdmin:          true,
			Content:          req.Prompt,
			ProactiveContext: strings.TrimSpace(req.ProactiveContext),
			Summary:          db.CleanTaskSummary(req.Prompt),
			Effort:           ResolvePromptEffort(strings.TrimSpace(req.Model), strings.TrimSpace(req.Effort)),
			ChannelID:        finalThreadID,
			Model:            strings.TrimSpace(req.Model),
			Traceparent:      strings.TrimSpace(req.Traceparent),
			CreatedAt:        now,
			UpdatedAt:        now,
		}
	}
	if strings.TrimSpace(msg.ProactiveContext) == "" {
		msg.ProactiveContext = strings.TrimSpace(req.ProactiveContext)
	}
	if strings.TrimSpace(msg.Traceparent) == "" {
		msg.Traceparent = strings.TrimSpace(req.Traceparent)
	}
	if strings.TrimSpace(msg.ID) == "" {
		msg.ID = fallbackID
	}
	if strings.TrimSpace(msg.ThreadID) == "" {
		msg.ThreadID = finalThreadID
	}
	msg.Status = db.StatusPending
	return msg
}

// Enqueue records a message or prompt as a PENDING row and appends it to the final thread's
// coordinator. Thread resolution (redirect plus optional thread creation) is journaled once,
// so a retry never creates a second Discord thread.
func (t *ThreadCoordinator) Enqueue(ctx restate.ObjectSharedContext, req ThreadEnqueueRequest) (ThreadEnqueueResponse, error) {
	key := restate.Key(ctx)
	target := threadEnqueueTarget(key, req)
	if target == "" {
		return ThreadEnqueueResponse{}, restate.ToTerminalError(oops.In(errDomain).New("thread_id or channel_id is required"), restate.WithErrorCode(400))
	}

	if req.Message == nil {
		if existing, found, err := t.lookupExistingPrompt(ctx, req.MessageID); err != nil || found {
			return existing, coordinatorError(err)
		}
	}

	final := target
	if req.Message == nil && t.resolver != nil {
		resolved, err := restate.Run(ctx, func(rc restate.RunContext) (string, error) {
			channelID := t.resolver.RedirectBuildPrompt(target, req.Prompt)
			return t.resolver.ResolveTargetThread(channelID, strings.TrimSpace(req.Title), req.Prompt, time.Now().UTC()), nil
		}, restate.WithName(StepResolveTargetThread))
		if err != nil {
			return ThreadEnqueueResponse{}, coordinatorError(err)
		}
		if resolved = strings.TrimSpace(resolved); resolved != "" {
			final = resolved
		}
	}

	if req.SkipIfActive && final == key {
		st, err := loadCoordinatorState(ctx)
		if err != nil {
			return ThreadEnqueueResponse{}, coordinatorError(err)
		}
		if st.busy() {
			return ThreadEnqueueResponse{Status: eriwire.StatusSkippedActive, ThreadID: final}, nil
		}
	}

	fallbackID := deriveDeterministicMessageID(ctx, final)
	recRes, err := t.recordQueuedMessage(ctx, req, final, fallbackID)
	if err != nil {
		return ThreadEnqueueResponse{}, coordinatorError(err)
	}

	if recRes.ShouldEnqueue {
		restate.ObjectSend(ctx, t.ServiceName(), final, HandlerAppend).Send(AppendRequest{IDs: []string{recRes.MessageID}, SkipIfActive: req.SkipIfActive})
	}
	return ThreadEnqueueResponse{Status: eriwire.StatusAccepted, ThreadID: final, MessageID: recRes.MessageID}, nil
}

type recordQueuedResult struct {
	MessageID     string `json:"message_id"`
	ShouldEnqueue bool   `json:"should_enqueue"`
}

func (t *ThreadCoordinator) recordQueuedMessage(ctx restate.ObjectSharedContext, req ThreadEnqueueRequest, final, fallbackID string) (recordQueuedResult, error) {
	return restate.Run(ctx, func(rc restate.RunContext) (recordQueuedResult, error) {
		msg := buildEnqueuedMessage(req, final, fallbackID, time.Now().UTC())
		if strings.TrimSpace(msg.Traceparent) == "" {
			msg.Traceparent = restatekit.RequestTraceparent(ctx)
		}
		shouldEnqueue := true
		if req.Message != nil {
			if eval, ok := t.resolver.(ingressWakeEvaluator); ok && eval != nil {
				var completedReason string
				shouldEnqueue, completedReason = eval.EvaluateIngressWake(rc, final, msg)
				if !shouldEnqueue {
					msg.Status = db.StatusCompleted
					msg.ErrorMessage = completedReason
				}
			}
		}
		if _, sErr := storeCall(rc, func(sc context.Context) (struct{}, error) {
			return struct{}{}, t.store.InsertMessage(sc, msg)
		}); sErr != nil {
			log.Printf("[ThreadSession] Error recording message %s: %v", msg.ID, sErr)
			return recordQueuedResult{}, sErr
		}
		return recordQueuedResult{MessageID: msg.ID, ShouldEnqueue: shouldEnqueue}, nil
	}, restate.WithName(StepRecordQueued))
}

// existingPrompt is the journaled result of looking up a prompt's message row.
type existingPrompt struct {
	Found    bool   `json:"found"`
	ThreadID string `json:"thread_id,omitempty"`
}

// lookupExistingPrompt reports (with an AlreadyExists response) whether a row for the caller's
// message ID is already recorded, so a request replayed after its idempotency window never
// creates a second Discord thread or re-runs a finished prompt.
func (t *ThreadCoordinator) lookupExistingPrompt(ctx restate.ObjectSharedContext, rawID string) (ThreadEnqueueResponse, bool, error) {
	msgID := strings.TrimSpace(rawID)
	if msgID == "" {
		return ThreadEnqueueResponse{}, false, nil
	}
	found, err := restate.Run(ctx, func(rc restate.RunContext) (existingPrompt, error) {
		return storeCall(rc, func(sc context.Context) (existingPrompt, error) {
			m, gErr := t.store.GetMessage(sc, msgID)
			if gErr != nil && !errors.Is(gErr, sql.ErrNoRows) {
				return existingPrompt{}, gErr
			}
			if m == nil {
				return existingPrompt{}, nil
			}
			return existingPrompt{Found: true, ThreadID: m.ThreadID}, nil
		})
	}, restate.WithName(StepLookupExisting))
	if err != nil || !found.Found {
		return ThreadEnqueueResponse{}, false, err
	}
	return ThreadEnqueueResponse{Status: eriwire.StatusAlreadyExists, ThreadID: found.ThreadID, MessageID: msgID}, true, nil
}

// Append adds IDs to the thread's pending list (deduplicated) and starts a turn when idle; with
// SkipIfActive on a busy thread the new rows are recorded COMPLETED as skipped instead.
func (t *ThreadCoordinator) Append(ctx restate.ObjectContext, req AppendRequest) error {
	return t.core.append(ctx, req)
}

// OnTurnDone ends the active turn reported by its TurnRunner (fenced on TurnID).
func (t *ThreadCoordinator) OnTurnDone(ctx restate.ObjectContext, req TurnDoneRequest) error {
	return t.core.onTurnDone(ctx, req, t.reschedule)
}

// reschedule puts the turn's IDs back at the front, keeps the turn active as Waiting and
// self-sends a delayed Kick.
func (t *ThreadCoordinator) reschedule(ctx restate.ObjectContext, st coordinatorState, req TurnDoneRequest) {
	st.pending = prependIDs(st.active.ItemIDs, st.pending)
	waiting := *st.active
	waiting.Waiting = true
	if req.Continuation != nil {
		cont := *req.Continuation
		if len(cont.ItemIDs) == 0 {
			cont.ItemIDs = slices.Clone(st.active.ItemIDs)
		}
		waiting.Continuation = &cont
	} else {
		waiting.Continuation = nil
	}
	st.active = &waiting
	st.save(ctx)
	restate.ObjectSend(ctx, t.ServiceName(), restate.Key(ctx), HandlerKick).Send(KickRequest{TurnID: req.TurnID}, restate.WithDelay(time.Duration(max(req.RescheduleDelayMs, 0))*time.Millisecond))
}

// Kick ends a Waiting (rescheduled) turn and starts the next one; any other Kick is a no-op.
func (t *ThreadCoordinator) Kick(ctx restate.ObjectContext, req KickRequest) error {
	st, err := loadCoordinatorState(ctx)
	if err != nil {
		return coordinatorError(err)
	}
	if st.active == nil || !st.active.Waiting || st.active.TurnID != req.TurnID {
		return nil
	}
	cont := st.active.Continuation
	st.active = nil
	t.core.startNext(ctx, st, cont)
	return nil
}

// CancelTurn fails the thread's still-PENDING rows from a state snapshot and asks ClearPending
// to drop them and cancel the active turn.
func (t *ThreadCoordinator) CancelTurn(ctx restate.ObjectSharedContext, req CancelTurnRequest) (CancelTurnResponse, error) {
	st, failed, err := t.core.cancel(ctx, req.Reason)
	if err != nil {
		return CancelTurnResponse{}, err
	}
	return CancelTurnResponse{
		Status:              "ok",
		CancelledCount:      len(failed),
		CancelledActiveTurn: st.active != nil && !st.active.Waiting,
	}, nil
}

// DrainPending claims all pending message IDs into the active turn if turnID matches.
func (t *ThreadCoordinator) DrainPending(ctx restate.ObjectContext, req DrainPendingRequest) (DrainPendingResponse, error) {
	return t.core.drainPending(ctx, req)
}

// ClearPending removes IDs from pending and, when asked, cancels the active turn it covers.
func (t *ThreadCoordinator) ClearPending(ctx restate.ObjectContext, req ClearPendingRequest) error {
	return t.core.clearPending(ctx, req)
}

// Status returns the coordinator state.
func (t *ThreadCoordinator) Status(ctx restate.ObjectSharedContext) (CoordinatorStatus, error) {
	return t.core.status(ctx)
}

const checklistHandoffExpiry = 2 * time.Minute

type threadChecklistHandoff struct {
	TurnID           string              `json:"turn_id"`
	CardKey          string              `json:"card_key,omitempty"`
	ChannelID        string              `json:"channel_id,omitempty"`
	Title            string              `json:"title,omitempty"`
	MessageID        string              `json:"message_id,omitempty"`
	Items            []string            `json:"items,omitempty"`
	Steps            []progresscard.Step `json:"steps,omitempty"`
	StartedAt        time.Time           `json:"started_at,omitempty"`
	FinishedAt       time.Time           `json:"finished_at,omitempty"`
	ClaimedByBuildID string              `json:"claimed_by_build_id,omitempty"`
}

// RecordChecklist persists the thread's latest active or finalized Discord checklist snapshot
// under StateKeyChecklistHandoff so a subsequent build or standalone PR webhook can claim it.
func (*ThreadCoordinator) RecordChecklist(ctx restate.ObjectContext, req cardwire.ChecklistHandoffRecordRequest) error {
	turnID := strings.TrimSpace(req.TurnID)
	cardKey := strings.TrimSpace(req.CardKey)
	msgID := strings.TrimSpace(req.MessageID)
	if turnID == "" || (cardKey == "" && msgID == "") {
		return restate.ToTerminalError(oops.In(errDomain).New("turn_id and card_key or message_id are required"), restate.WithErrorCode(400))
	}

	active, err := restate.Get[*ActiveTurn](ctx, StateKeyActive)
	if err != nil {
		return coordinatorError(err)
	}
	if active != nil && active.TurnID != turnID {
		return nil
	}

	existing, err := restate.Get[*threadChecklistHandoff](ctx, StateKeyChecklistHandoff)
	if err != nil {
		return coordinatorError(err)
	}
	if existing != nil && existing.TurnID == turnID && existing.ClaimedByBuildID != "" {
		return nil
	}

	var finishedAt time.Time
	if req.Finished {
		if existing != nil && existing.TurnID == turnID && !existing.FinishedAt.IsZero() {
			finishedAt = existing.FinishedAt
		} else {
			now, tErr := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
				return time.Now().UTC(), nil
			}, restate.WithName("record-checklist-time"))
			if tErr != nil {
				return coordinatorError(tErr)
			}
			finishedAt = now
		}
	}

	channelID := strings.TrimSpace(req.ChannelID)
	if channelID == "" {
		channelID = restate.Key(ctx)
	}
	items := trimNonEmptyStrings(req.Items)
	steps := normalizeHandoffSteps(req.Steps, items)
	restate.Set(ctx, StateKeyChecklistHandoff, threadChecklistHandoff{
		TurnID:     turnID,
		CardKey:    cardKey,
		ChannelID:  channelID,
		Title:      strings.TrimSpace(req.Title),
		MessageID:  msgID,
		Items:      items,
		Steps:      steps,
		StartedAt:  req.StartedAt,
		FinishedAt: finishedAt,
	})
	return nil
}

func normalizeHandoffSteps(steps []progresscard.Step, fallbackItems []string) []progresscard.Step {
	if len(steps) > 0 {
		out := make([]progresscard.Step, 0, len(steps))
		for _, s := range steps {
			label := strings.TrimSpace(s.Label)
			if label == "" {
				continue
			}
			out = append(out, progresscard.Step{
				Stage:       s.Stage,
				Badge:       strings.TrimSpace(s.Badge),
				Tag:         strings.TrimSpace(s.Tag),
				Label:       label,
				StartedAt:   s.StartedAt,
				CompletedAt: s.CompletedAt,
			})
		}
		if len(out) > 0 {
			return out
		}
	}
	if len(fallbackItems) == 0 {
		return nil
	}
	out := make([]progresscard.Step, 0, len(fallbackItems))
	for _, item := range fallbackItems {
		out = append(out, progresscard.Step{
			Stage: progresscard.StageDone,
			Label: item,
		})
	}
	return out
}

// ClaimChecklistHandoff atomically claims the thread's recorded checklist card for req.BuildID,
// enforcing single-claim exclusivity, 2-minute post-finish expiry, and best-effort live detach.
func (t *ThreadCoordinator) ClaimChecklistHandoff(ctx restate.ObjectContext, req cardwire.ClaimChecklistHandoffRequest) (cardwire.ClaimChecklistHandoffResponse, error) {
	buildID := strings.TrimSpace(req.BuildID)
	if buildID == "" {
		return cardwire.ClaimChecklistHandoffResponse{}, restate.ToTerminalError(oops.In(errDomain).New("build_id is required"), restate.WithErrorCode(400))
	}

	handoff, err := restate.Get[*threadChecklistHandoff](ctx, StateKeyChecklistHandoff)
	if err != nil {
		return cardwire.ClaimChecklistHandoffResponse{}, coordinatorError(err)
	}
	if handoff == nil || handoff.MessageID == "" {
		return cardwire.ClaimChecklistHandoffResponse{Claimed: false}, nil
	}
	if handoff.ClaimedByBuildID == buildID {
		return handoffClaimResponse(handoff), nil
	}
	if handoff.ClaimedByBuildID != "" {
		return cardwire.ClaimChecklistHandoffResponse{Claimed: false}, nil
	}

	if !handoff.FinishedAt.IsZero() {
		now, tErr := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
			return time.Now().UTC(), nil
		}, restate.WithName("claim-checklist-time"))
		if tErr != nil {
			return cardwire.ClaimChecklistHandoffResponse{}, coordinatorError(tErr)
		}
		if now.Sub(handoff.FinishedAt) > checklistHandoffExpiry {
			restate.Clear(ctx, StateKeyChecklistHandoff)
			return cardwire.ClaimChecklistHandoffResponse{Claimed: false}, nil
		}
	}

	claimed := *handoff
	claimed.ClaimedByBuildID = buildID
	restate.Set(ctx, StateKeyChecklistHandoff, claimed)

	if t.detacher != nil && claimed.TurnID != "" {
		if _, dErr := restate.Run(ctx, func(_ restate.RunContext) (bool, error) {
			if h := t.detacher.ChecklistHandlerByTurnID(claimed.TurnID); h != nil {
				if handoffer, ok := h.(runner.ChecklistHandoffer); ok {
					return handoffer.DetachChecklist(), nil
				}
			}
			return false, nil
		}, restate.WithName("detach-checklist")); dErr != nil {
			log.Printf("[ThreadSession] Best-effort checklist detach for turn %s failed: %v", claimed.TurnID, dErr)
		}
	}

	return handoffClaimResponse(&claimed), nil
}

func handoffClaimResponse(handoff *threadChecklistHandoff) cardwire.ClaimChecklistHandoffResponse {
	items := slices.Clone(handoff.Items)
	steps := normalizeHandoffSteps(handoff.Steps, items)
	return cardwire.ClaimChecklistHandoffResponse{
		Claimed:   true,
		CardKey:   handoff.CardKey,
		ChannelID: handoff.ChannelID,
		MessageID: handoff.MessageID,
		Items:     items,
		Steps:     steps,
		StartedAt: handoff.StartedAt,
	}
}

// GetChecklistHandoff returns the thread's active, unclaimed Discord checklist handoff
// for crash-recovery rehydration without mutating coordinator state.
func (*ThreadCoordinator) GetChecklistHandoff(ctx restate.ObjectSharedContext, req cardwire.GetChecklistHandoffRequest) (cardwire.GetChecklistHandoffResponse, error) {
	handoff, err := restate.Get[*threadChecklistHandoff](ctx, StateKeyChecklistHandoff)
	if err != nil {
		return cardwire.GetChecklistHandoffResponse{}, coordinatorError(err)
	}
	if handoff == nil || handoff.ClaimedByBuildID != "" || !handoff.FinishedAt.IsZero() {
		return cardwire.GetChecklistHandoffResponse{Found: false}, nil
	}
	if turnID := strings.TrimSpace(req.TurnID); turnID != "" && handoff.TurnID != turnID {
		return cardwire.GetChecklistHandoffResponse{Found: false}, nil
	}
	items := slices.Clone(handoff.Items)
	steps := normalizeHandoffSteps(handoff.Steps, items)
	return cardwire.GetChecklistHandoffResponse{
		Found:     true,
		TurnID:    handoff.TurnID,
		CardKey:   handoff.CardKey,
		ChannelID: handoff.ChannelID,
		Title:     handoff.Title,
		MessageID: handoff.MessageID,
		Items:     items,
		Steps:     steps,
		StartedAt: handoff.StartedAt,
	}, nil
}

func handoffToChecklistSnapshot(cardKey, channelID, title, messageID string, startedAt time.Time, steps []progresscard.Step, fallbackItems []string) *ChecklistSnapshot {
	normalized := normalizeHandoffSteps(steps, fallbackItems)
	if len(normalized) == 0 {
		return nil
	}
	items := make([]ChecklistItem, 0, len(normalized))
	for _, s := range normalized {
		var status ChecklistStatus
		switch s.Stage {
		case progresscard.StageDone:
			status = ChecklistStatusCompleted
		case progresscard.StageInProgress:
			status = ChecklistStatusInProgress
		case progresscard.StagePending, progresscard.StageFailed:
			status = ChecklistStatusPending
		default:
			status = ChecklistStatusPending
		}
		items = append(items, ChecklistItem{
			Subject:     s.Label,
			Status:      status,
			StartedAt:   s.StartedAt,
			CompletedAt: s.CompletedAt,
		})
	}
	return &ChecklistSnapshot{
		CardKey:   strings.TrimSpace(cardKey),
		ChannelID: strings.TrimSpace(channelID),
		Title:     strings.TrimSpace(title),
		Items:     items,
		MessageID: strings.TrimSpace(messageID),
		StartedAt: startedAt,
	}
}
