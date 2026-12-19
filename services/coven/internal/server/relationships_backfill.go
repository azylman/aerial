package server

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/services/coven/internal/config"
)

const (
	relBackfillStateKey = "rel_backfill_state"

	defaultRelBackfillMaxThreads  = 5
	minRelBackfillMaxThreads      = 1
	maxRelBackfillMaxThreads      = 25
	defaultRelBackfillMaxMessages = 150
	minRelBackfillMaxMessages     = 10
	maxRelBackfillMaxMessages     = 500
	defaultRelBackfillPaceSeconds = 30
	minRelBackfillPaceSeconds     = 5
	maxRelBackfillPaceSeconds     = 3600
)

// StartRelationshipBackfillRequest configures a paced historical relationship backfill run
// over the half-open message range (after_row_id, end_row_id].
type StartRelationshipBackfillRequest struct {
	AfterRowID          int64 `json:"after_row_id,omitempty"`
	EndRowID            int64 `json:"end_row_id,omitempty"`
	MaxThreadsPerBatch  int   `json:"max_threads_per_batch,omitempty"`
	MaxMessagesPerBatch int   `json:"max_messages_per_batch,omitempty"`
	PaceSeconds         int   `json:"pace_seconds,omitempty"`
}

// StepRelationshipBackfillRequest triggers the next paced batch of an active relationship backfill.
type StepRelationshipBackfillRequest struct {
	RunID string `json:"run_id"`
}

// StatusRelationshipBackfillRequest queries relationship backfill status (empty struct; avoids restate.Void).
type StatusRelationshipBackfillRequest struct{}

// CancelRelationshipBackfillRequest cancels an active relationship backfill (empty struct; avoids restate.Void).
type CancelRelationshipBackfillRequest struct{}

// RelationshipBackfillState is the durable Restate K/V state stored under rel_backfill_state.
type RelationshipBackfillState struct {
	RunID               string         `json:"run_id,omitempty"`
	Active              bool           `json:"active"`
	AfterRowID          int64          `json:"after_row_id,omitempty"`
	EndRowID            int64          `json:"end_row_id,omitempty"`
	CursorRowID         int64          `json:"cursor_row_id,omitempty"`
	MaxThreadsPerBatch  int            `json:"max_threads_per_batch,omitempty"`
	MaxMessagesPerBatch int            `json:"max_messages_per_batch,omitempty"`
	PaceSeconds         int            `json:"pace_seconds,omitempty"`
	RLAttempt           int            `json:"rl_attempt,omitempty"`
	ThreadFailures      map[string]int `json:"thread_failures,omitempty"`
	ThreadsProcessed    int            `json:"threads_processed,omitempty"`
	MessagesProcessed   int            `json:"messages_processed,omitempty"`
	BatchesCompleted    int            `json:"batches_completed,omitempty"`
	LastError           string         `json:"last_error,omitempty"`
}

type normalizedRelBackfillParams struct {
	afterRowID          int64
	endRowID            int64
	maxThreadsPerBatch  int
	maxMessagesPerBatch int
	paceSeconds         int
}

func normalizeStartRelationshipBackfillRequest(req StartRelationshipBackfillRequest) (normalizedRelBackfillParams, error) {
	if req.AfterRowID < 0 {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("after_row_id", req.AfterRowID).Errorf("after_row_id must be >= 0"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	if req.EndRowID < 0 {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("end_row_id", req.EndRowID).Errorf("end_row_id must be >= 0"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	if req.EndRowID > 0 && req.EndRowID <= req.AfterRowID {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("after_row_id", req.AfterRowID).With("end_row_id", req.EndRowID).Errorf("end_row_id (%d) must be greater than after_row_id (%d)", req.EndRowID, req.AfterRowID),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	maxThreads := req.MaxThreadsPerBatch
	if maxThreads == 0 {
		maxThreads = defaultRelBackfillMaxThreads
	}
	if maxThreads < minRelBackfillMaxThreads || maxThreads > maxRelBackfillMaxThreads {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("max_threads_per_batch", maxThreads).Errorf("max_threads_per_batch must be between %d and %d", minRelBackfillMaxThreads, maxRelBackfillMaxThreads),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	maxMessages := req.MaxMessagesPerBatch
	if maxMessages == 0 {
		maxMessages = defaultRelBackfillMaxMessages
	}
	if maxMessages < minRelBackfillMaxMessages || maxMessages > maxRelBackfillMaxMessages {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("max_messages_per_batch", maxMessages).Errorf("max_messages_per_batch must be between %d and %d", minRelBackfillMaxMessages, maxRelBackfillMaxMessages),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	paceSeconds := req.PaceSeconds
	if paceSeconds == 0 {
		paceSeconds = defaultRelBackfillPaceSeconds
	}
	if paceSeconds < minRelBackfillPaceSeconds || paceSeconds > maxRelBackfillPaceSeconds {
		return normalizedRelBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("pace_seconds", paceSeconds).Errorf("pace_seconds must be between %d and %d", minRelBackfillPaceSeconds, maxRelBackfillPaceSeconds),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	return normalizedRelBackfillParams{
		afterRowID:          req.AfterRowID,
		endRowID:            req.EndRowID,
		maxThreadsPerBatch:  maxThreads,
		maxMessagesPerBatch: maxMessages,
		paceSeconds:         paceSeconds,
	}, nil
}

func relationshipBackfillLLMKey(stack, runID, threadID string, maxRowID int64, rlAttempt, failCount int) string {
	key := fmt.Sprintf("coven:rel-backfill:%s:%s:%s:%d:a%d", stack, runID, threadID, maxRowID, rlAttempt)
	if failCount > 0 {
		key += fmt.Sprintf(":f%d", failCount)
	}
	return key
}

// CovenRelationshipsBackfill is a Restate Virtual Object executing a paced, resumable backfill
// of historical Discord conversation messages into the untrusted relationship entity graph.
// It is keyed by stack and never modifies extraction_watermarks.
type CovenRelationshipsBackfill struct {
	worker *Worker
}

// NewCovenRelationshipsBackfill creates a CovenRelationshipsBackfill Virtual Object handler.
func NewCovenRelationshipsBackfill(worker *Worker) *CovenRelationshipsBackfill {
	return &CovenRelationshipsBackfill{worker: worker}
}

func (b *CovenRelationshipsBackfill) rateLimitDelay() time.Duration {
	if b != nil && b.worker != nil && b.worker.rateLimitDelay > 0 {
		return b.worker.rateLimitDelay
	}
	return defaultExtractRateLimitDelay
}

func (b *CovenRelationshipsBackfill) extractTimeout() time.Duration {
	if b != nil && b.worker != nil {
		return b.worker.extractTimeout
	}
	return 0
}

func (b *CovenRelationshipsBackfill) resolveEndRowID(ctx context.Context, stack string, requested int64) (int64, error) {
	if requested > 0 {
		return requested, nil
	}
	if b == nil || b.worker == nil || b.worker.store == nil {
		return 0, restate.ToTerminalError(
			oops.In(errDomain).New("store is not configured"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	dbCtx, cancel := context.WithTimeout(ctx, relationshipsDBTimeout)
	defer cancel()
	wm, _, err := b.worker.store.GetConversationFactWatermark(dbCtx, RelationshipsWatermarkThreadID, stack)
	if err != nil {
		return 0, classifyExtractError(oops.In(errDomain).Wrapf(err, "failed to get relationships watermark"))
	}
	if wm > 0 {
		return wm, nil
	}
	seed, err := b.worker.store.GetConversationSeedRowID(dbCtx, stack, 0)
	if err != nil {
		return 0, classifyExtractError(oops.In(errDomain).Wrapf(err, "failed to get conversation seed row_id"))
	}
	return seed, nil
}

// Start validates parameters, resolves the upper bound row_id, persists initial backfill state,
// and schedules the first Step invocation.
func (b *CovenRelationshipsBackfill) Start(ctx restate.ObjectContext, req StartRelationshipBackfillRequest) (RelationshipBackfillState, error) {
	params, err := normalizeStartRelationshipBackfillRequest(req)
	if err != nil {
		return RelationshipBackfillState{}, err
	}

	existing, err := restate.Get[RelationshipBackfillState](ctx, relBackfillStateKey)
	if err != nil {
		return RelationshipBackfillState{}, err
	}
	if existing.Active {
		return RelationshipBackfillState{}, restate.ToTerminalError(
			oops.In(errDomain).With("run_id", existing.RunID).New("relationship backfill is already active"),
			restate.WithErrorCode(http.StatusPreconditionFailed),
		)
	}

	objKey := restate.Key(ctx)
	stack := objKey
	if stack == "" {
		stack = config.DefaultStack
	}

	endRowID, err := restate.Run(ctx, func(rc restate.RunContext) (int64, error) {
		return b.resolveEndRowID(rc, stack, params.endRowID)
	}, restate.WithName("rel-backfill-init"))
	if err != nil {
		return RelationshipBackfillState{}, err
	}
	if endRowID <= params.afterRowID {
		return RelationshipBackfillState{}, restate.ToTerminalError(
			oops.In(errDomain).With("after_row_id", params.afterRowID).With("end_row_id", endRowID).Errorf("end_row_id (%d) must be greater than after_row_id (%d)", endRowID, params.afterRowID),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	runID := restate.UUID(ctx).String()
	state := RelationshipBackfillState{
		RunID:               runID,
		Active:              true,
		AfterRowID:          params.afterRowID,
		EndRowID:            endRowID,
		CursorRowID:         params.afterRowID,
		MaxThreadsPerBatch:  params.maxThreadsPerBatch,
		MaxMessagesPerBatch: params.maxMessagesPerBatch,
		PaceSeconds:         params.paceSeconds,
	}

	restate.Set(ctx, relBackfillStateKey, state)
	restate.ObjectSend(ctx, "CovenRelationshipsBackfill", objKey, "Step").Send(StepRelationshipBackfillRequest{RunID: state.RunID})
	return state, nil
}

func countMessagesAdvanced(fetchRes relationshipFetchResult, prevCursor, nextCursor int64) int {
	count := 0
	for _, g := range fetchRes.Groups {
		for _, m := range g.Messages {
			if m.RowID > prevCursor && m.RowID <= nextCursor {
				count++
			}
		}
	}
	for _, rowID := range fetchRes.EmptyThreadRowIDs {
		if rowID > prevCursor && rowID <= nextCursor {
			count++
		}
	}
	return count
}

func completeRelBackfill(ctx restate.ObjectContext, state RelationshipBackfillState) error {
	state.Active = false
	state.CursorRowID = state.EndRowID
	state.ThreadFailures = nil
	restate.Set(ctx, relBackfillStateKey, state)
	return nil
}

func scheduleNextRelBackfillStep(ctx restate.ObjectContext, objKey string, runID string, delay time.Duration) {
	send := restate.ObjectSend(ctx, "CovenRelationshipsBackfill", objKey, "Step")
	req := StepRelationshipBackfillRequest{RunID: runID}
	if delay > 0 {
		send.Send(req, restate.WithDelay(delay))
		return
	}
	send.Send(req)
}

// Step processes one paced batch of historical conversation messages in (CursorRowID, EndRowID],
// advancing the cursor contiguously and scheduling the next Step until EndRowID is reached.
func (b *CovenRelationshipsBackfill) Step(ctx restate.ObjectContext, req StepRelationshipBackfillRequest) error {
	state, err := restate.Get[RelationshipBackfillState](ctx, relBackfillStateKey)
	if err != nil {
		return err
	}
	if !state.Active || state.RunID != req.RunID {
		return nil
	}

	if b == nil || b.worker == nil || b.worker.store == nil || b.worker.llmClient == nil {
		state.Active = false
		state.LastError = "relationship backfill store or llm client is not configured"
		state.ThreadFailures = nil
		restate.Set(ctx, relBackfillStateKey, state)
		return nil
	}

	objKey := restate.Key(ctx)
	stack := objKey
	if stack == "" {
		stack = config.DefaultStack
	}

	cfg, err := restatekit.RunInSpan(ctx, "coven.relationships_backfill.load_config", func(_ context.Context, _ restate.RunContext) (config.RelationshipExtractionConfig, error) {
		return normalizeRelationshipConfig(b.worker.reloadRelationshipConfig()), nil
	}, restate.WithName("rel-backfill-load-config"))
	if err != nil {
		return err
	}

	fetchRes, err := restatekit.RunInSpan(ctx, "coven.relationships_backfill.fetch_messages", func(stepCtx context.Context, _ restate.RunContext) (relationshipFetchResult, error) {
		dbCtx, cancel := context.WithTimeout(stepCtx, relationshipsDBTimeout)
		defer cancel()
		msgs, fetchErr := b.worker.store.GetConversationMessagesInRange(
			dbCtx,
			state.CursorRowID,
			state.EndRowID,
			state.MaxMessagesPerBatch,
			stack,
			cfg.IncludeBotMessages,
			cfg.ExcludedChannelIDs,
			cfg.ExcludedAuthorIDs,
		)
		if fetchErr != nil {
			return relationshipFetchResult{}, classifyExtractError(oops.In(errDomain).Wrapf(fetchErr, "failed to fetch relationship backfill messages"))
		}
		groups, emptyRowIDs, truncated := groupRelationshipMessages(msgs, state.MaxThreadsPerBatch)
		return relationshipFetchResult{
			Groups:              groups,
			LastWatermark:       state.CursorRowID,
			EmptyThreadRowIDs:   emptyRowIDs,
			Truncated:           truncated,
			TotalMessagesLoaded: len(msgs),
		}, nil
	}, restate.WithName("rel-backfill-fetch"))
	if err != nil {
		return err
	}

	if fetchRes.TotalMessagesLoaded == 0 {
		state.LastError = ""
		return completeRelBackfill(ctx, state)
	}

	prevCursor := state.CursorRowID
	if len(fetchRes.Groups) == 0 {
		nextCursor := computeContiguousWatermark(prevCursor, nil, fetchRes.EmptyThreadRowIDs, 0)
		state.CursorRowID = nextCursor
		state.MessagesProcessed += countMessagesAdvanced(fetchRes, prevCursor, nextCursor)
		state.BatchesCompleted++
		state.LastError = ""
		if state.CursorRowID >= state.EndRowID {
			return completeRelBackfill(ctx, state)
		}
		restate.Set(ctx, relBackfillStateKey, state)
		scheduleNextRelBackfillStep(ctx, objKey, state.RunID, time.Duration(state.PaceSeconds)*time.Second)
		return nil
	}

	outcome := b.processBatch(ctx, stack, state, fetchRes.Groups)
	if outcome.stepErr != nil {
		return outcome.stepErr
	}

	state.RLAttempt = outcome.rlAttempt
	state.ThreadFailures = outcome.threadFailures
	state.ThreadsProcessed += outcome.threadsProcessed
	nextCursor := computeContiguousWatermark(prevCursor, fetchRes.Groups, fetchRes.EmptyThreadRowIDs, outcome.firstBlockedRowID)
	state.CursorRowID = nextCursor
	state.MessagesProcessed += countMessagesAdvanced(fetchRes, prevCursor, nextCursor)

	if outcome.rateLimited {
		state.LastError = "rate limited (429); backing off"
		restate.Set(ctx, relBackfillStateKey, state)
		scheduleNextRelBackfillStep(ctx, objKey, state.RunID, b.rateLimitDelay())
		return nil
	}

	if outcome.firstBlockedRowID > 0 {
		state.LastError = outcome.lastError
		restate.Set(ctx, relBackfillStateKey, state)
		scheduleNextRelBackfillStep(ctx, objKey, state.RunID, time.Duration(state.PaceSeconds)*time.Second)
		return nil
	}

	state.BatchesCompleted++
	state.LastError = ""
	if state.CursorRowID >= state.EndRowID {
		return completeRelBackfill(ctx, state)
	}

	restate.Set(ctx, relBackfillStateKey, state)
	scheduleNextRelBackfillStep(ctx, objKey, state.RunID, time.Duration(state.PaceSeconds)*time.Second)
	return nil
}

type relBackfillBatchOutcome struct {
	firstBlockedRowID int64
	rlAttempt         int
	threadFailures    map[string]int
	threadsProcessed  int
	rateLimited       bool
	lastError         string
	stepErr           error
}

func (o *relBackfillBatchOutcome) recordFailure(stack, threadID, reason string, earliestRowID int64) (halted bool) {
	next := o.threadFailures[threadID] + 1
	if next >= maxRelThreadFailures {
		delete(o.threadFailures, threadID)
		if len(o.threadFailures) == 0 {
			o.threadFailures = nil
		}
		log.Printf("[coven-relationships-backfill] skipping thread %s for stack %s after %d consecutive failures (%s)", threadID, stack, next, reason)
		return false
	}
	if o.threadFailures == nil {
		o.threadFailures = make(map[string]int)
	}
	o.threadFailures[threadID] = next
	o.firstBlockedRowID = earliestRowID
	o.lastError = fmt.Sprintf("thread %s failed (%s, attempt %d/%d)", threadID, reason, next, maxRelThreadFailures)
	return true
}

func (o *relBackfillBatchOutcome) clearFailure(threadID string) {
	if _, ok := o.threadFailures[threadID]; !ok {
		return
	}
	delete(o.threadFailures, threadID)
	if len(o.threadFailures) == 0 {
		o.threadFailures = nil
	}
}

func (b *CovenRelationshipsBackfill) processBatch(
	ctx restate.ObjectContext,
	stack string,
	state RelationshipBackfillState,
	groups []relationshipThreadGroup,
) relBackfillBatchOutcome {
	out := relBackfillBatchOutcome{
		rlAttempt:      state.RLAttempt,
		threadFailures: maps.Clone(state.ThreadFailures),
	}

	for _, group := range groups {
		failCount := out.threadFailures[group.ThreadID]
		llmKey := relationshipBackfillLLMKey(stack, state.RunID, group.ThreadID, group.MaxRowID, out.rlAttempt, failCount)
		extractRes, extractErr := restatekit.RunInSpan(ctx, "coven.relationships_backfill.extract_thread", func(stepCtx context.Context, _ restate.RunContext) (relationshipExtractResult, error) {
			return extractThreadRelationships(stepCtx, b.worker.store, b.worker.llmClient, b.extractTimeout(), llmKey, group), nil
		}, restate.WithName("rel-backfill-extract-thread"))
		if extractErr != nil {
			out.firstBlockedRowID = group.EarliestRowID
			out.stepErr = extractErr
			return out
		}
		if extractRes.RateLimited {
			out.rlAttempt++
			out.rateLimited = true
			out.firstBlockedRowID = group.EarliestRowID
			return out
		}
		if extractRes.Failed {
			if out.recordFailure(stack, group.ThreadID, "extract_failed", group.EarliestRowID) {
				return out
			}
			continue
		}
		if extractRes.Skipped {
			out.clearFailure(group.ThreadID)
			continue
		}

		graphUpdate := buildUntrustedEntityGraphUpdate(group.ThreadID, stack, extractRes.EntityUpdates)
		if len(graphUpdate.Entities) == 0 {
			out.clearFailure(group.ThreadID)
			out.threadsProcessed++
			continue
		}

		upserted, upsertErr := restatekit.RunInSpan(ctx, "coven.relationships_backfill.upsert_entities", func(stepCtx context.Context, _ restate.RunContext) (bool, error) {
			embedEntityGraphFacts(stepCtx, b.worker.ollama, &graphUpdate)
			dbCtx, cancel := context.WithTimeout(stepCtx, relationshipsDBTimeout)
			defer cancel()
			if err := b.worker.store.UpsertEntityGraph(dbCtx, graphUpdate); err != nil {
				classified := classifyExtractError(oops.In(errDomain).With("thread_id", group.ThreadID).Wrapf(err, "failed to upsert untrusted entity graph"))
				if restate.IsTerminalError(classified) {
					slog.ErrorContext(stepCtx, "[coven-relationships-backfill] terminal error upserting entity graph; recording failure", "thread_id", group.ThreadID, "error", err)
					return false, nil
				}
				return false, classified
			}
			return true, nil
		}, restate.WithName("rel-backfill-upsert-entities"))
		if upsertErr != nil {
			out.firstBlockedRowID = group.EarliestRowID
			out.stepErr = upsertErr
			return out
		}
		if !upserted {
			if out.recordFailure(stack, group.ThreadID, "terminal_upsert", group.EarliestRowID) {
				return out
			}
			continue
		}
		out.clearFailure(group.ThreadID)
		out.threadsProcessed++
	}
	return out
}

// Cancel stops an active relationship backfill run and clears per-thread failure counters.
func (*CovenRelationshipsBackfill) Cancel(ctx restate.ObjectContext, _ CancelRelationshipBackfillRequest) (RelationshipBackfillState, error) {
	state, err := restate.Get[RelationshipBackfillState](ctx, relBackfillStateKey)
	if err != nil {
		return RelationshipBackfillState{}, err
	}
	state.Active = false
	state.ThreadFailures = nil
	restate.Set(ctx, relBackfillStateKey, state)
	return state, nil
}

// Status returns a read-only snapshot of relationship backfill state without blocking exclusive handlers.
func (*CovenRelationshipsBackfill) Status(ctx restate.ObjectSharedContext, _ StatusRelationshipBackfillRequest) (RelationshipBackfillState, error) {
	return restate.Get[RelationshipBackfillState](ctx, relBackfillStateKey)
}
