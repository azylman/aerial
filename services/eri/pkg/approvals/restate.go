package approvals

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const (
	stateKey = "state"
)

// ApprovalObjectName returns the agent-scoped Restate Virtual Object name for ApprovalObject.
func ApprovalObjectName(agentName string) string {
	return agent.ScopedServiceName("ApprovalObject", agentName)
}

// ApprovalExecutorName returns the agent-scoped Restate Service name for ApprovalExecutor.
func ApprovalExecutorName(agentName string) string {
	return agent.ScopedServiceName("ApprovalExecutor", agentName)
}

// CardPostedRequest is sent by ApprovalExecutor.SyncCard after the initial Discord card POST succeeds.
type CardPostedRequest struct {
	MessageID  string `json:"message_id"`
	Generation int    `json:"generation"`
}

// ExpireRequest is sent by a delayed ObjectSend when an approval's TTL elapses.
type ExpireRequest struct {
	Generation int `json:"generation"`
}

// FireScheduledRequest is sent by a delayed ObjectSend when a scheduled approval option is due.
type FireScheduledRequest struct {
	Generation int `json:"generation"`
}

// ExecutionOutcomeRequest is sent by ApprovalExecutor.Execute upon terminal completion or failure.
type ExecutionOutcomeRequest struct {
	Generation   int            `json:"generation"`
	Status       string         `json:"status"`
	Results      []ActionResult `json:"results,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
}

// ExecuteRequest is sent by ApprovalObject.Choose to ApprovalExecutor.Execute.
type ExecuteRequest struct {
	ApprovalID     string           `json:"approval_id"`
	Agent          string           `json:"agent"`
	ChannelID      string           `json:"channel_id,omitempty"`
	MessageID      string           `json:"message_id,omitempty"`
	Title          string           `json:"title,omitempty"`
	ChosenLabel    string           `json:"chosen_label,omitempty"`
	DecidedBy      string           `json:"decided_by,omitempty"`
	WakePrompt     string           `json:"wake_prompt,omitempty"`
	OutputMode     string           `json:"output_mode,omitempty"`
	Generation     int              `json:"generation"`
	Actions        []ApprovalAction `json:"actions"`
	StartIndex     int              `json:"start_index,omitempty"`
	PriorResults   []ActionResult   `json:"prior_results,omitempty"`
	AttemptOrdinal int              `json:"attempt_ordinal,omitempty"`
}

// threadWakeEnqueueRequest matches queue.ThreadEnqueueRequest's JSON wire contract
// for one-way ObjectSend calls to ThreadSession/<channel_id>/Enqueue.
type threadWakeEnqueueRequest struct {
	Prompt        string `json:"prompt,omitempty"`
	PromptContext string `json:"prompt_context,omitempty"`
	ChannelID     string `json:"channel_id,omitempty"`
	Title         string `json:"title,omitempty"`
	MessageID     string `json:"message_id,omitempty"`
}

func approvalWakeMessageID(approvalID string) string {
	return "approval-wake-" + strings.TrimSpace(approvalID)
}

func buildApprovalWakePrompt(title, chosenLabel, decidedBy, wakePrompt string, results []ActionResult) (prompt, promptContext string) {
	var pb strings.Builder
	if t := strings.TrimSpace(delivery.RedactOutbound(title)); t != "" {
		fmt.Fprintf(&pb, "Approval: %s\n", t)
	}
	if wp := strings.TrimSpace(delivery.RedactOutbound(wakePrompt)); wp != "" {
		if pb.Len() > 0 {
			pb.WriteByte('\n')
		}
		pb.WriteString(wp)
	}

	cleanCtx := func(s string) string {
		return sanitizer.SanitizePromptTags(strings.TrimSpace(delivery.RedactOutbound(s)))
	}

	var cb strings.Builder
	cb.WriteString("[APPROVAL SELECTED]\n")
	if l := cleanCtx(chosenLabel); l != "" {
		fmt.Fprintf(&cb, "Choice: %s\n", l)
	}
	if d := cleanCtx(decidedBy); d != "" {
		fmt.Fprintf(&cb, "Decided by: %s\n", d)
	}
	if len(results) > 0 {
		cb.WriteString("Action results:\n")
		for _, r := range results {
			status := "ok"
			if !r.OK {
				status = "error"
			}
			line := fmt.Sprintf("- %s.%s (%s)", sanitizer.SanitizePromptTags(r.Server), sanitizer.SanitizePromptTags(r.Tool), status)
			if out := cleanCtx(r.Output); out != "" {
				line += ": " + strutil.TruncateRunes(out, 500)
			} else if errMsg := cleanCtx(r.Error); errMsg != "" {
				line += ": " + strutil.TruncateRunes(errMsg, 500)
			}
			cb.WriteString(line)
			cb.WriteByte('\n')
		}
	}
	return strings.TrimSpace(pb.String()), strings.TrimSpace(cb.String())
}

// SyncCardRequest is sent by ApprovalObject to ApprovalExecutor.SyncCard to post or edit a Discord card.
type SyncCardRequest struct {
	Approval       Approval `json:"approval"`
	Generation     int      `json:"generation"`
	AttemptOrdinal int      `json:"attempt_ordinal,omitempty"`
}

// approvalState is the Restate K/V source of truth for an ApprovalObject instance.
// On terminal states, Options is cleared to scrub raw action payloads while keeping
// a lightweight tombstone for 412 conflict responses.
type approvalState struct {
	Approval

	Initialized bool `json:"initialized"`
}

func (s approvalState) toApproval() Approval {
	return s.Approval
}

// ApprovalObject is the Restate Virtual Object owning the lifecycle of a single approval.
type ApprovalObject struct {
	store       Store
	agentName   string
	serviceName string
	execName    string
}

// NewApprovalObject constructs an ApprovalObject Virtual Object for agentName.
func NewApprovalObject(store Store, agentName string) *ApprovalObject {
	norm := NormalizeAgent(agentName)
	return &ApprovalObject{
		store:       store,
		agentName:   norm,
		serviceName: ApprovalObjectName(norm),
		execName:    ApprovalExecutorName(norm),
	}
}

// ServiceName returns the Restate service name for reflection.
func (o *ApprovalObject) ServiceName() string {
	return o.serviceName
}

func terminalErr(err error, code int) error {
	return restate.ToTerminalError(err, restate.WithErrorCode(restate.Code(code)))
}

// Stage initializes a pending approval, persists the read-model row, offloads the initial
// Discord card post, and schedules a TTL expiration (defaulting to DefaultTTLSeconds when omitted/0).
// Idempotent if already staged.
func (o *ApprovalObject) Stage(ctx restate.ObjectContext, req StageRequest) (Approval, error) {
	req.TTLSeconds = NormalizeTTLSeconds(req.TTLSeconds)
	if err := req.Validate(); err != nil {
		return Approval{}, terminalErr(err, http.StatusBadRequest)
	}

	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return Approval{}, err
	}
	if st.Initialized {
		return st.toApproval(), nil
	}

	approvalID := restate.Key(ctx)
	if err := ValidateApprovalID(approvalID); err != nil {
		return Approval{}, terminalErr(err, http.StatusBadRequest)
	}

	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName("clock-stage"))
	if err != nil {
		return Approval{}, err
	}

	initial := Approval{
		ID:         approvalID,
		Agent:      NormalizeAgent(strutil.FirstNonEmpty(req.Agent, o.agentName)),
		ChannelID:  req.ChannelID,
		Title:      req.Title,
		Summary:    req.Summary,
		Options:    req.Options,
		OutputMode: NormalizeOutputMode(req.OutputMode),
		Status:     StatusPending,
		Generation: 1,
		TTLSeconds: req.TTLSeconds,
		TurnID:     req.TurnID,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	st = approvalState{Approval: initial, Initialized: true}
	exp := now.Add(time.Duration(req.TTLSeconds) * time.Second)
	st.ExpiresAt = &exp

	if o.store != nil {
		snapshot := st.toApproval()
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.UpsertStaged(runCtx, snapshot)
			return restate.Void{}, classifyStoreError(dbErr)
		}, restate.WithName("pg-upsert-staged")); err != nil {
			return Approval{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
		Approval:   st.toApproval(),
		Generation: st.Generation,
	})

	restate.ObjectSend(ctx, o.serviceName, approvalID, "Expire").Send(
		ExpireRequest{Generation: st.Generation},
		restate.WithDelay(time.Duration(req.TTLSeconds)*time.Second),
	)

	return st.toApproval(), nil
}

// OnCardPosted records the Discord message ID returned by the initial card POST.
// If the approval already left pending before the message ID arrived, it triggers a single catch-up SyncCard.
func (o *ApprovalObject) OnCardPosted(ctx restate.ObjectContext, req CardPostedRequest) (restate.Void, error) {
	if strings.TrimSpace(req.MessageID) == "" {
		return restate.Void{}, nil
	}

	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return restate.Void{}, err
	}
	if !st.Initialized || st.MessageID != "" {
		return restate.Void{}, nil
	}

	st.MessageID = req.MessageID
	if o.store != nil {
		id, msgID, gen := st.ID, st.MessageID, st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.RecordMessageID(runCtx, id, msgID, gen)
			return restate.Void{}, classifyStoreError(dbErr)
		}, restate.WithName("pg-record-message-id")); err != nil {
			return restate.Void{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	if st.Status != StatusPending {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}

	return restate.Void{}, nil
}

// Choose records an admin's option selection. Empty-action options transition directly to completed;
// non-empty action options transition to executing and dispatch ApprovalExecutor.Execute.
func (o *ApprovalObject) Choose(ctx restate.ObjectContext, req ChooseRequest) (Approval, error) {
	if err := ValidateOptionID(req.OptionID); err != nil {
		return Approval{}, terminalErr(err, http.StatusBadRequest)
	}
	if strings.TrimSpace(req.DecidedBy) == "" {
		return Approval{}, terminalErr(oops.In(errDomain).New("decided_by is required"), http.StatusBadRequest)
	}

	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return Approval{}, err
	}
	if !st.Initialized {
		return Approval{}, terminalErr(ErrNotFound, http.StatusNotFound)
	}
	if st.Status != StatusPending {
		return Approval{}, terminalErr(
			oops.In(errDomain).Errorf("approval already %s", st.Status),
			http.StatusPreconditionFailed,
		)
	}

	var chosen *ApprovalOption
	for i := range st.Options {
		if st.Options[i].ID == req.OptionID {
			chosen = &st.Options[i]
			break
		}
	}
	if chosen == nil {
		return Approval{}, terminalErr(
			oops.In(errDomain).Errorf("unknown option_id %q", req.OptionID),
			http.StatusBadRequest,
		)
	}

	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName("clock-choose"))
	if err != nil {
		return Approval{}, err
	}

	st.Generation++
	st.ChosenOptionID = chosen.ID
	st.ChosenLabel = chosen.Label
	st.DecidedBy = req.DecidedBy
	st.DecidedAt = &now
	st.UpdatedAt = now

	wakePrompt := strings.TrimSpace(chosen.WakePrompt)

	if chosen.DelaySeconds > 0 {
		return o.scheduleExecution(ctx, st, now, chosen, req.SkipInitialCardSync)
	}

	if len(chosen.Actions) == 0 {
		return o.completeWithoutActions(ctx, st, now, wakePrompt, req.SkipInitialCardSync)
	}

	return o.dispatchExecution(ctx, st, now, chosen, wakePrompt, req.SkipInitialCardSync)
}

func (o *ApprovalObject) scheduleExecution(ctx restate.ObjectContext, st approvalState, now time.Time, chosen *ApprovalOption, skipInitialCardSync bool) (Approval, error) {
	scheduledFor := now.Add(time.Duration(chosen.DelaySeconds) * time.Second)
	st.Status = StatusScheduled
	st.ScheduledFor = &scheduledFor

	if o.store != nil {
		id, optID, optLabel, decidedBy, gen := st.ID, st.ChosenOptionID, st.ChosenLabel, st.DecidedBy, st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.MarkScheduled(runCtx, id, optID, optLabel, decidedBy, now, scheduledFor, gen)
			return restate.Void{}, classifyStoreError(dbErr)
		}, restate.WithName("pg-mark-scheduled")); err != nil {
			return Approval{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	restate.ObjectSend(ctx, o.serviceName, st.ID, "FireScheduled").Send(
		FireScheduledRequest{Generation: st.Generation},
		restate.WithDelay(time.Duration(chosen.DelaySeconds)*time.Second),
	)

	if st.MessageID != "" && !skipInitialCardSync {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}

	return st.toApproval(), nil
}

func (o *ApprovalObject) dispatchExecution(ctx restate.ObjectContext, st approvalState, now time.Time, chosen *ApprovalOption, wakePrompt string, skipInitialCardSync bool) (Approval, error) {
	st.Status = StatusExecuting
	actions := append([]ApprovalAction(nil), chosen.Actions...)

	decidedAt := now
	if st.DecidedAt != nil && !st.DecidedAt.IsZero() {
		decidedAt = *st.DecidedAt
	}

	if o.store != nil {
		id, optID, optLabel, decidedBy, gen := st.ID, st.ChosenOptionID, st.ChosenLabel, st.DecidedBy, st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.MarkExecuting(runCtx, id, optID, optLabel, decidedBy, decidedAt, gen)
			return restate.Void{}, classifyStoreError(dbErr)
		}, restate.WithName("pg-mark-executing")); err != nil {
			return Approval{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	restate.ServiceSend(ctx, o.execName, "Execute").Send(ExecuteRequest{
		ApprovalID:  st.ID,
		Agent:       st.Agent,
		ChannelID:   st.ChannelID,
		MessageID:   st.MessageID,
		Title:       st.Title,
		ChosenLabel: st.ChosenLabel,
		DecidedBy:   st.DecidedBy,
		WakePrompt:  wakePrompt,
		OutputMode:  st.OutputMode,
		Generation:  st.Generation,
		Actions:     actions,
	})

	if st.MessageID != "" && !skipInitialCardSync {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}

	return st.toApproval(), nil
}

// FireScheduled executes a previously scheduled approval option if it is still scheduled
// and matches the fencing generation. Cancelled or stale timers no-op cleanly.
func (o *ApprovalObject) FireScheduled(ctx restate.ObjectContext, req FireScheduledRequest) (restate.Void, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return restate.Void{}, err
	}
	if !st.Initialized || st.Status != StatusScheduled || (req.Generation > 0 && st.Generation != req.Generation) {
		return restate.Void{}, nil
	}

	var chosen *ApprovalOption
	for i := range st.Options {
		if st.Options[i].ID == st.ChosenOptionID {
			chosen = &st.Options[i]
			break
		}
	}
	if chosen == nil {
		return restate.Void{}, terminalErr(
			oops.In(errDomain).Errorf("unknown option_id %q", st.ChosenOptionID),
			http.StatusPreconditionFailed,
		)
	}

	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName("clock-fire-scheduled"))
	if err != nil {
		return restate.Void{}, err
	}

	st.Generation++
	st.UpdatedAt = now
	wakePrompt := strings.TrimSpace(chosen.WakePrompt)

	if len(chosen.Actions) == 0 {
		if _, err := o.completeWithoutActions(ctx, st, now, wakePrompt, false); err != nil {
			return restate.Void{}, err
		}
		return restate.Void{}, nil
	}

	if _, err := o.dispatchExecution(ctx, st, now, chosen, wakePrompt, false); err != nil {
		return restate.Void{}, err
	}
	return restate.Void{}, nil
}

// RefreshCard dispatches an ApprovalExecutor.SyncCard using the latest durable object state
// so post-ack card syncs always render the newest status and custom emojis.
func (o *ApprovalObject) RefreshCard(ctx restate.ObjectSharedContext, _ restate.Void) (restate.Void, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return restate.Void{}, err
	}
	if !st.Initialized || st.MessageID == "" {
		return restate.Void{}, nil
	}
	restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
		Approval:   st.toApproval(),
		Generation: st.Generation,
	})
	return restate.Void{}, nil
}

func (o *ApprovalObject) completeWithoutActions(ctx restate.ObjectContext, st approvalState, now time.Time, wakePrompt string, skipInitialCardSync bool) (Approval, error) {
	st.Status = StatusCompleted
	st.Options = nil // scrub raw options/actions on terminal state

	if o.store != nil {
		id, optID, optLabel, decidedBy, gen := st.ID, st.ChosenOptionID, st.ChosenLabel, st.DecidedBy, st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.RecordOutcome(runCtx, id, StatusCompleted, optID, optLabel, decidedBy, now, nil, "", gen)
			return restate.Void{}, classifyStoreError(dbErr)
		}, restate.WithName("pg-record-outcome")); err != nil {
			return Approval{}, err
		}
	}

	restate.Set(ctx, stateKey, st)
	if st.MessageID != "" && !skipInitialCardSync {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}
	if wakePrompt != "" && strings.TrimSpace(st.ChannelID) != "" {
		prompt, promptCtx := buildApprovalWakePrompt(st.Title, st.ChosenLabel, st.DecidedBy, wakePrompt, nil)
		restate.ObjectSend(ctx, eriwire.ThreadSessionServiceName(st.Agent), st.ChannelID, "Enqueue").Send(threadWakeEnqueueRequest{
			Prompt:        prompt,
			PromptContext: promptCtx,
			ChannelID:     st.ChannelID,
			Title:         st.Title,
			MessageID:     approvalWakeMessageID(st.ID),
		})
	}
	return st.toApproval(), nil
}

func (o *ApprovalObject) finalizePending(ctx restate.ObjectContext, st approvalState, status, clockStep, pgStep, decidedBy, reason string, pgFn func(runCtx restate.RunContext, now time.Time, gen int) error) (Approval, error) {
	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName(clockStep))
	if err != nil {
		return Approval{}, err
	}

	st.Generation++
	st.Status = status
	if decidedBy != "" {
		st.DecidedBy = decidedBy
	}
	if reason != "" {
		st.ErrorMessage = delivery.RedactOutbound(reason)
	}
	st.DecidedAt = &now
	st.UpdatedAt = now
	st.Options = nil // scrub raw options/actions on terminal state

	if o.store != nil && pgFn != nil {
		gen := st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			return restate.Void{}, classifyStoreError(pgFn(runCtx, now, gen))
		}, restate.WithName(pgStep)); err != nil {
			return Approval{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	if st.MessageID != "" {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}

	return st.toApproval(), nil
}

// Cancel transitions a pending or scheduled approval to cancelled and scrubs raw options/actions.
func (o *ApprovalObject) Cancel(ctx restate.ObjectContext, req CancelRequest) (Approval, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return Approval{}, err
	}
	if !st.Initialized {
		return Approval{}, terminalErr(ErrNotFound, http.StatusNotFound)
	}
	if st.Status != StatusPending && st.Status != StatusScheduled {
		return Approval{}, terminalErr(
			oops.In(errDomain).Errorf("approval already %s", st.Status),
			http.StatusPreconditionFailed,
		)
	}
	reason := delivery.RedactOutbound(req.Reason)
	return o.finalizePending(ctx, st, StatusCancelled, "clock-cancel", "pg-mark-cancelled", req.DecidedBy, reason, func(runCtx restate.RunContext, now time.Time, gen int) error {
		_, dbErr := o.store.MarkCancelled(runCtx, st.ID, req.DecidedBy, reason, now, gen)
		return dbErr
	})
}

// Expire transitions a pending approval to expired if its status is still pending and generation matches.
func (o *ApprovalObject) Expire(ctx restate.ObjectContext, req ExpireRequest) (Approval, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return Approval{}, err
	}
	if !st.Initialized {
		return Approval{}, nil
	}
	if st.Status != StatusPending || (req.Generation > 0 && st.Generation != req.Generation) {
		return st.toApproval(), nil
	}
	return o.finalizePending(ctx, st, StatusExpired, "clock-expire", "pg-mark-expired", "", "", func(runCtx restate.RunContext, now time.Time, gen int) error {
		_, dbErr := o.store.MarkExpired(runCtx, st.ID, now, gen)
		return dbErr
	})
}

// OnExecutionOutcome records the terminal outcome of ApprovalExecutor.Execute, fenced on
// status == executing && generation == req.Generation.
func (o *ApprovalObject) OnExecutionOutcome(ctx restate.ObjectContext, req ExecutionOutcomeRequest) (restate.Void, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return restate.Void{}, err
	}
	if !st.Initialized || st.Status != StatusExecuting || st.Generation != req.Generation {
		return restate.Void{}, nil
	}

	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName("clock-outcome"))
	if err != nil {
		return restate.Void{}, err
	}

	status := req.Status
	if status != StatusCompleted && status != StatusFailed {
		status = StatusFailed
	}

	st.Generation++
	st.Status = status
	st.Results = sanitizeResults(redactResults(req.Results))
	st.ErrorMessage = sanitizePGText(delivery.RedactOutbound(req.ErrorMessage))
	st.UpdatedAt = now
	st.Options = nil // scrub raw options/actions on terminal state

	if o.store != nil {
		id, optID, optLabel, decidedBy, results, errMsg, gen := st.ID, st.ChosenOptionID, st.ChosenLabel, st.DecidedBy, st.Results, st.ErrorMessage, st.Generation
		if _, err := restate.Run(ctx, func(runCtx restate.RunContext) (restate.Void, error) {
			_, dbErr := o.store.RecordOutcome(runCtx, id, status, optID, optLabel, decidedBy, now, results, errMsg, gen)
			classified := classifyStoreError(dbErr)
			if restate.IsTerminalError(classified) {
				// Do not strand the Virtual Object in executing on a terminal Postgres audit write error.
				slog.Error("approvals: terminal postgres audit write failure in OnExecutionOutcome",
					"approval_id", id,
					"status", status,
					"error", dbErr,
				)
				return restate.Void{}, nil
			}
			return restate.Void{}, classified
		}, restate.WithName("pg-record-outcome")); err != nil {
			return restate.Void{}, err
		}
	}

	restate.Set(ctx, stateKey, st)

	if st.MessageID != "" {
		restate.ServiceSend(ctx, o.execName, "SyncCard").Send(SyncCardRequest{
			Approval:   st.toApproval(),
			Generation: st.Generation,
		})
	}

	return restate.Void{}, nil
}

// Get is a shared (concurrent) read handler returning the current approval state or tombstone.
func (*ApprovalObject) Get(ctx restate.ObjectSharedContext, _ restate.Void) (Approval, error) {
	st, err := restate.Get[approvalState](ctx, stateKey)
	if err != nil {
		return Approval{}, err
	}
	if !st.Initialized {
		return Approval{}, terminalErr(ErrNotFound, http.StatusNotFound)
	}
	return st.toApproval(), nil
}

func sanitizePGText(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

func sanitizeResults(in []ActionResult) []ActionResult {
	if len(in) == 0 {
		return in
	}
	out := make([]ActionResult, len(in))
	for i, r := range in {
		r.Output = sanitizePGText(r.Output)
		r.Error = sanitizePGText(r.Error)
		out[i] = r
	}
	return out
}

// classifyStoreError tags deterministic Postgres errors terminal (code 500) and
// leaves everything else retryable, including undefined_column (42703) and
// undefined_table (42P01) which can surface transiently during schema rollouts.
func classifyStoreError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && len(pgErr.Code) >= 2 {
		code := strings.ToUpper(pgErr.Code)
		if code == "42703" || code == "42P01" {
			return err
		}
		switch code[:2] {
		case "22", "23", "42", "0A", "2B", "2D", "25":
			return restate.ToTerminalError(err, restate.WithErrorCode(http.StatusInternalServerError))
		}
	}
	return err
}
