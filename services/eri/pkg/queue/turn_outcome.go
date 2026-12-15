package queue

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/notifier"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// Turn and runner outcome labels recorded in metrics, traces and dispatch events.
const (
	outcomeSuccess = "success"
	outcomeFailed  = "failed"
	outcomeError   = "error"
)

type oneShotScheduleRequest struct {
	ID       string    `json:"id"`
	ThreadID string    `json:"thread_id"`
	Prompt   string    `json:"prompt"`
	Effort   string    `json:"effort,omitempty"`
	RunAt    time.Time `json:"run_at"`
}

func (te *turnExecution) createOneShotSchedule(s oneShotScheduleRequest) error {
	if te == nil || te.pool == nil || te.pool.eventBus == nil {
		return oops.In(errDomain).New("event bus is nil")
	}

	schedID := strings.TrimSpace(s.ID)
	if schedID == "" {
		schedID = uuid.New().String()
	}

	args := pubsub.HaroOneShotJobArgs{
		ID:       schedID,
		ThreadID: s.ThreadID,
		Prompt:   s.Prompt,
		Effort:   s.Effort,
		RunAt:    s.RunAt,
	}
	msgID := fmt.Sprintf("haro:oneshot:%s:%d", schedID, s.RunAt.Unix())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return te.pool.eventBus.Publish(ctx, pubsub.SubjectHaroOneShotJob, msgID, args)
}

var rateLimitKeywords = []string{
	"503", "high demand", "rate limit", "rate_limit", "resource_exhausted", "429", "quota",
	"too many requests", "overloaded", "service unavailable", "resource has been exhausted",
	"individual quota reached", "please upgrade your subscription",
	"usage limit", "you've hit your", "you’ve hit your",
}

func isRateLimitError(errDetail string, extraStrs ...string) bool {
	var sb strings.Builder
	sb.WriteString(strings.ToLower(errDetail))
	for _, s := range extraStrs {
		sb.WriteByte(' ')
		sb.WriteString(strings.ToLower(s))
	}
	combined := sb.String()
	if strings.Contains(combined, "disk quota") {
		return false
	}
	for _, kw := range rateLimitKeywords {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func shouldReplaceWithTranscriptError(currentErr, currentStderr, transcriptErr string) bool {
	if transcriptErr == "" {
		return false
	}
	if !runner.IsQuotaPause(currentErr, currentStderr) {
		return true
	}
	if !runner.IsQuotaPause(transcriptErr, "") {
		return false
	}
	_, transcriptExact := runner.ExtractQuotaResetDuration(transcriptErr, "")
	_, currentExact := runner.ExtractQuotaResetDuration(currentErr, currentStderr)
	return transcriptExact || !currentExact
}

func (te *turnExecution) resolveTurnOutcome(runCtx context.Context, turnRes *runner.TurnResult, execErr error) (runner.TurnOutcome, string) {
	targetSess := ""
	if te.lease != nil {
		targetSess = te.lease.SessionID()
	}
	if targetSess == "" {
		targetSess = te.currentSessionID
	}
	outcome := runner.NewTurnResolver().Resolve(runCtx, turnRes, execErr, targetSess)
	var stderr string
	if turnRes != nil {
		stderr = turnRes.Stderr
	}
	if !outcome.IsSuccess && targetSess != "" && te.pool != nil && te.pool.sessionMgr != nil {
		if transcriptErr, tErr := te.pool.sessionMgr.ExtractLastTurnError(context.WithoutCancel(runCtx), targetSess, te.execStart); tErr == nil && transcriptErr != "" {
			if shouldReplaceWithTranscriptError(outcome.ErrorDetail, stderr, transcriptErr) {
				outcome.ErrorDetail = transcriptErr
				stderr = transcriptErr
			}
		}
	}
	return outcome, stderr
}

// brainSessionDir returns the agy brain directory for sessionID under dataDir
// (<data_dir>/brain/<session>), against which relative markdown image refs in
// the final response resolve. It returns "" when dataDir is not absolute, which
// makes delivery reject relative refs rather than guess a directory.
func brainSessionDir(dataDir, sessionID string) string {
	if !filepath.IsAbs(dataDir) {
		return ""
	}
	return filepath.Join(dataDir, "brain", sessionID)
}

func compareSnowflakeIDs(a, b string) int {
	if !discordutil.IsSnowflake(a) || !discordutil.IsSnowflake(b) {
		return 0
	}
	if len(a) != len(b) {
		if len(a) > len(b) {
			return 1
		}
		return -1
	}
	return strings.Compare(a, b)
}

func hasNewerSnowflakeInSlice(msgs []db.Message, triggerID string, burstIDs map[string]bool) bool {
	for _, m := range msgs {
		if isDiscordMessage(m) && !burstIDs[m.ID] && compareSnowflakeIDs(m.ID, triggerID) > 0 {
			return true
		}
	}
	return false
}

func isRetryableDeliveryError(err error) bool {
	if err == nil {
		return false
	}
	errStr := strings.ToLower(err.Error())
	if strings.Contains(errStr, "discord session is nil") {
		return false
	}
	if delivery.IsPermissionError(err) || delivery.IsThreadArchivedOrLockedError(err) || delivery.IsMessageNotFoundError(err) {
		return false
	}
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Response != nil {
		status := restErr.Response.StatusCode
		if status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
			return true
		}
		if status >= http.StatusBadRequest && status < http.StatusInternalServerError {
			return false
		}
	}
	return true
}

func (te *turnExecution) resolveTokenChannel() string {
	tokenChannel := te.effectiveName
	if tokenChannel == "" && len(te.burst) > 0 {
		tokenChannel = te.burst[0].ChannelName
	}
	if tokenChannel == "" {
		if te.triggerType == "http" || strings.HasPrefix(te.triggerType, "dispatch:") {
			tokenChannel = te.triggerType
		} else if !discordutil.IsSnowflake(te.threadID) && te.threadID != "" {
			tokenChannel = te.threadID
		}
	}
	return tokenChannel
}

func (te *turnExecution) deliverQuotaNotice(pauseMsg string, logPrefix string) {
	if te.isDispatch() || te.pool == nil || te.pool.cfg.DeliveryFunc == nil {
		return
	}
	deliveryTarget := te.threadID
	if err := te.pool.cfg.DeliveryFunc(te.pool.getDiscordSession(), deliveryTarget, pauseMsg); err != nil {
		te.logf("[WorkerPool] Failed to deliver %s for thread %s: %v", logPrefix, te.threadID, err)
	}
}

func (te *turnExecution) isQuotaRetry() bool {
	if len(te.burst) > 0 {
		return strings.HasPrefix(te.burst[0].Content, "[QUOTA_RETRY]") || strings.Contains(te.turnPrompt, "[QUOTA_RETRY]")
	}
	if te.isDispatch() {
		return strings.Contains(te.turnPrompt, "[QUOTA_RETRY]") || strings.Contains(te.dispatch.Prompt, "[QUOTA_RETRY]")
	}
	return strings.Contains(te.turnPrompt, "[QUOTA_RETRY]")
}

// handleCapacityBlip fails a turn whose final attempt hit a capacity blip; earlier blips are
// retried by the TurnRunner with capacityRetryDelay.
func (te *turnExecution) handleCapacityBlip(errDetail string, resetDur time.Duration, currentModel string) bool {
	te.logf("[WorkerPool] Capacity blip retry budget exhausted for thread %s (reset=%v): %s", te.threadID, resetDur, errDetail)
	te.stopIndicators()
	reason := fmt.Sprintf("[CAPACITY_EXHAUSTED reset_in=%v] %s", resetDur, errDetail)
	metrics.RecordRunnerError("capacity_exhausted", currentModel)
	metrics.RecordTurnCompleted("capacity_exhausted", te.triggerType, currentModel, time.Since(te.execStart))
	pauseMsg := notifier.FormatQuotaPauseMessage(resetDur, time.Now().UTC().Add(resetDur), false, false)
	te.deliverQuotaNotice(pauseMsg, "capacity pause notice")
	te.failBurstWithStatus(outcomeFailed, reason, currentModel)
	return false
}

// quotaRetryPrompt builds the one-shot retry prompt carrying the original user
// text outside the <USER_REQUEST> envelope so CleanTaskSummary still surfaces
// it: tag stripping deletes the whole envelope span, leaving only the retry
// marker otherwise.
func quotaRetryPrompt(burst []db.Message, turnPrompt string) string {
	if len(burst) == 0 {
		return "[QUOTA_RETRY] " + turnPrompt
	}
	if body := strings.TrimSpace(burst[0].BodyText()); body != "" {
		return "[QUOTA_RETRY] " + body + "\n" + turnPrompt
	}
	return "[QUOTA_RETRY] " + turnPrompt
}

func (te *turnExecution) handleQuotaPause(errDetail, stderr, currentModel, burstEffort string, attempt, maxAttempts int) bool {
	resetDur, _ := runner.ExtractQuotaResetDuration(errDetail, stderr)
	if runner.IsShortCapacityBlip(errDetail, stderr) {
		return te.handleCapacityBlip(errDetail, resetDur, currentModel)
	}
	te.isQuotaPaused = true
	if te.stopTyping != nil {
		te.stopTyping()
	}
	te.logf("[WorkerPool] Quota pause detected for thread %s on attempt %d/%d: %s", te.threadID, attempt, maxAttempts, errDetail)
	isAlreadyRetry := te.isQuotaRetry()
	jitterSec := 5 + rand.Intn(16) //nolint:gosec // G404: retry jitter only needs spread, not unpredictability
	runAt := time.Now().UTC().Add(resetDur).Add(30 * time.Second).Add(time.Duration(jitterSec) * time.Second)
	if te.pool != nil {
		te.pool.quotaLockedUntil.Store(runAt.Unix())
	}
	var scheduled bool
	if !isAlreadyRetry && !te.isDispatch() {
		oneShotID := uuid.New().String()
		if len(te.burst) > 0 && te.burst[0].ID != "" {
			oneShotID = "retry-" + te.burst[0].ID
		}
		oneShot := oneShotScheduleRequest{
			ID:       oneShotID,
			ThreadID: te.threadID,
			Prompt:   quotaRetryPrompt(te.burst, te.turnPrompt),
			Effort:   burstEffort,
			RunAt:    runAt,
		}
		if err := te.createOneShotSchedule(oneShot); err == nil {
			scheduled = true
			te.logf("[WorkerPool] Scheduled one-shot retry %s for thread %s", oneShotID, te.threadID)
		}
	}
	metrics.RecordTurnCompleted("quota_paused", te.triggerType, currentModel, time.Since(te.execStart))
	te.stopIndicators()
	pauseMsg := notifier.FormatQuotaPauseMessage(resetDur, runAt, scheduled, isAlreadyRetry)
	te.deliverQuotaNotice(pauseMsg, "quota pause notice")
	reason := fmt.Sprintf("[QUOTA_PAUSED reset_in=%v scheduled=%t] %s", resetDur, scheduled, errDetail)
	te.failBurstWithStatus(outcomeFailed, reason, currentModel)
	return false
}

func isChecklistTool(toolName string) bool {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	return lower == "progress_checklist" || strings.HasSuffix(lower, "_progress_checklist")
}

func isChecklistToolCall(toolName, commandName string) bool {
	if isChecklistTool(toolName) {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(toolName), toolCallMCPTool) && isChecklistTool(commandName)
}

type activeChecklistTool struct {
	id      string
	name    string
	command string
	label   string
}

type checklistToolTracker struct {
	mu    sync.Mutex
	tools []activeChecklistTool
}

func (t *checklistToolTracker) onStart(cu *ChecklistUpdater, call runner.ToolCall) {
	if cu == nil || !cu.IsActive() || isChecklistToolCall(call.Name, call.Command) || (call.Name == "" && call.Command == "") {
		return
	}
	label := FormatToolActivity(call.Name, call.Command)
	t.mu.Lock()
	t.tools = append(t.tools, activeChecklistTool{id: call.ID, name: call.Name, command: call.Command, label: label})
	t.mu.Unlock()
	cu.SetFallbackStatusLine(label)
}

func (t *checklistToolTracker) hasActive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.tools) > 0
}

func (t *checklistToolTracker) onComplete(cu *ChecklistUpdater, call runner.ToolCall) {
	if cu == nil || !cu.IsActive() || isChecklistToolCall(call.Name, call.Command) {
		return
	}
	t.mu.Lock()
	updated, matched := removeActiveChecklistTool(t.tools, call)
	if !matched {
		t.mu.Unlock()
		return
	}
	t.tools = updated
	if len(t.tools) == 0 {
		t.mu.Unlock()
		cu.FinishToolActivity()
		return
	}
	nextLabel := t.tools[len(t.tools)-1].label
	t.mu.Unlock()
	cu.SetFallbackStatusLine(nextLabel)
}

func removeActiveChecklistTool(tools []activeChecklistTool, call runner.ToolCall) ([]activeChecklistTool, bool) {
	if len(tools) == 0 {
		return tools, false
	}
	if call.ID != "" {
		for i, tool := range slices.Backward(tools) {
			if tool.id == call.ID {
				return append(tools[:i], tools[i+1:]...), true
			}
		}
	}
	if call.Name != "" {
		for i, tool := range slices.Backward(tools) {
			if tool.name == call.Name {
				return append(tools[:i], tools[i+1:]...), true
			}
		}
		for i, tool := range slices.Backward(tools) {
			if strings.EqualFold(tool.name, toolCallMCPTool) && tool.command == call.Name {
				return append(tools[:i], tools[i+1:]...), true
			}
		}
	}
	return tools, false
}

func newDiscordTurnSink(statusUpdater *StatusUpdater, checklistUpdater *ChecklistUpdater) *runner.BufferingTurnSink {
	var respondingNotified atomic.Bool
	var toolTracker checklistToolTracker
	return runner.NewBufferingTurnSink(runner.BufferingTurnSinkConfig{
		OnThinking: func() {
			respondingNotified.Store(false)
			if statusUpdater != nil {
				statusUpdater.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, StepType: stepTypeThinking})
			}
			if checklistUpdater != nil && !toolTracker.hasActive() {
				checklistUpdater.SetThinkingIfIdle()
			}
		},
		OnToolCallEvent: func(call runner.ToolCall) {
			respondingNotified.Store(false)
			if statusUpdater != nil && (call.Name != "" || call.Command != "") {
				statusUpdater.HandleStep(&runner.StepUpdateEvent{
					Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolCallID: call.ID, ToolName: call.Name,
					ToolDetail: call.Command,
					ToolInfo: &runner.StepToolInfo{
						Detail:     call.Command,
						Parameters: runner.StepToolParameters{CommandLine: call.Command},
					},
				})
			}
			toolTracker.onStart(checklistUpdater, call)
		},
		OnToolCompletedEvent: func(call runner.ToolCall, mcpServer string, duration time.Duration, status string) {
			metrics.RecordToolExecution(call.Name, mcpServer, status, duration)
			if statusUpdater != nil && (call.Name != "" || call.ID != "") {
				state := "DONE"
				if status != "ok" {
					state = "ERROR"
				}
				statusUpdater.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: state, Type: stepTypeToolCall, ToolCallID: call.ID, ToolName: call.Name})
			}
			toolTracker.onComplete(checklistUpdater, call)
		},
		OnSkillActivated: func(skillName, source string) { metrics.RecordSkillActivation(skillName, source) },
		OnStepText: func(text string) {
			if checklistUpdater != nil {
				checklistUpdater.SetStatusLine(text)
			}
			if statusUpdater != nil {
				statusUpdater.SetStatusLine(text)
			}
		},
		OnTextDelta: func(delta string) {
			if statusUpdater != nil && !respondingNotified.Load() && strings.TrimSpace(delta) != "" {
				if respondingNotified.CompareAndSwap(false, true) {
					statusUpdater.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, StepType: "agent_response"})
				}
			}
		},
	})
}

// retryBackoff is the wait before retrying a transient failure of attempt: attempt * base.
func retryBackoff(attempt int, base time.Duration) time.Duration {
	return time.Duration(attempt) * base
}

// capacityRetryDelay is the wait before retrying a capacity blip of attempt; a positive
// override (tests) replaces the progressive backoff.
func capacityRetryDelay(attempt int, resetDur, override time.Duration) time.Duration {
	if override > 0 {
		return override
	}
	return calculateCapacityBackoff(attempt, resetDur)
}

// calculateCapacityBackoff computes progressive capacity backoff:
// attempt * 30s floor (or resetDur if larger) + up to 3000ms jitter.
func calculateCapacityBackoff(attempt int, resetDur time.Duration) time.Duration {
	minFloor := time.Duration(attempt) * 30 * time.Second
	delay := max(resetDur, minFloor)
	delay += time.Duration(rand.Intn(3000)) * time.Millisecond //nolint:gosec // G404: retry jitter only needs spread, not unpredictability
	return delay
}

func (te *turnExecution) failBurst(err error) {
	te.stopIndicators()
	metrics.RecordTurnCompleted(outcomeFailed, te.triggerType, "system", time.Since(te.execStart))
	te.failBurstWithStatus(outcomeFailed, err.Error(), "")
}

func (te *turnExecution) pauseChecklist() *ChecklistSnapshot {
	if te == nil {
		return nil
	}
	if te.checklistUpdater == nil {
		snap := te.checklistSnapshot
		te.checklistSnapshot = nil
		return snap
	}
	cu := te.checklistUpdater
	te.checklistUpdater = nil
	te.checklistSnapshot = nil
	return cu.StopWithoutFinalize()
}

//nolint:unparam // keeps outcome explicit for checklist finalization.
func (te *turnExecution) flushChecklist(outcome ChecklistOutcome) {
	if te == nil {
		return
	}
	cu := te.checklistUpdater
	te.checklistUpdater = nil
	snap := te.checklistSnapshot
	te.checklistSnapshot = nil
	if cu == nil {
		if snap == nil || len(snap.Items) == 0 {
			return
		}
		cardKey := snap.CardKey
		if cardKey == "" && strings.TrimSpace(te.turnID) != "" {
			cardKey = "turn:" + strings.TrimSpace(te.turnID)
		}
		var agentName string
		var client CardClient
		if te.pool != nil {
			agentName = te.pool.cfg.AgentName
			client = te.pool.cardClient()
		}
		cu = NewChecklistUpdater(te.threadID, nil,
			WithChecklistCardKey(cardKey),
			WithChecklistAgent(agentName),
			WithChecklistCardClient(client),
			WithChecklistSnapshot(snap),
			te.checklistSyncOption(),
		)
	}
	cu.FlushAndStop(outcome)
}

func (te *turnExecution) stopIndicators() {
	if te.stopTyping != nil {
		te.stopTyping()
	}
	if te.statusUpdater != nil {
		te.statusUpdater.Stop()
		te.statusUpdater.DeleteStatusMessage()
	}
	te.flushChecklist(ChecklistOutcomeError)
}

func (te *turnExecution) failBurstWithStatus(turnStatus, errText, model string) {
	te.turnStatus = turnStatus
	te.turnError = errText
	te.turnDurationMs = time.Since(te.execStart).Milliseconds()
	te.finalized.Store(true)
	te.finalizeBurstMessages(te.burst, db.StatusFailed, errText, outcomeFailed, errText, model, true, false)
}

func (te *turnExecution) completeAmbientMessage(m db.Message, info WakeInfo) {
	metrics.DiscordMessagesProcessedTotal.WithLabelValues("true", "ambient").Inc()
	reason := fmt.Sprintf("[AMBIENT score=%.2f/%.2f reason=%q]", info.Score, info.Threshold, info.Reason)
	te.updateMessageStatus(m.ID, db.StatusCompleted, reason)
	if te.pool != nil && te.pool.cfg.OnMessageCompleted != nil {
		te.pool.cfg.OnMessageCompleted(m, db.StatusCompleted)
	}
}

// markTurnCancelled records a cancelled outcome for the turn span and post_turn hook without
// touching persisted message or dispatch state.
func (te *turnExecution) markTurnCancelled(reason string) {
	te.turnStatus = "cancelled"
	te.turnError = reason
	te.turnDurationMs = time.Since(te.execStart).Milliseconds()
}

func buildFailureNotice(cfg WorkerPoolConfig, agyBin, apiKey, errDetail, stderr, descPrefix string) string {
	if isRateLimitError(errDetail, stderr) {
		return notifier.ModelUnavailableMessage()
	}
	snippet := errDetail
	if len([]rune(snippet)) > 300 {
		snippet = string([]rune(snippet)[:300])
	}
	desc := descPrefix
	switch {
	case desc == "":
		desc = snippet
	case strings.HasSuffix(desc, ": ") || strings.HasSuffix(desc, " "):
		desc += snippet
	default:
		desc += ": " + snippet
	}
	return cfg.NotifierFunc(agyBin, apiKey, desc)
}

func (te *turnExecution) deliverFailureNotice(agyBin, apiKey, errDetail, stderr, descPrefix, logLabel string) {
	if te.isDispatch() || te.pool == nil || te.pool.cfg.DeliveryFunc == nil {
		return
	}
	notif := buildFailureNotice(te.pool.cfg, agyBin, apiKey, errDetail, stderr, descPrefix)
	deliveryTarget := te.threadID
	if err := te.pool.cfg.DeliveryFunc(te.pool.getDiscordSession(), deliveryTarget, notif); err != nil {
		te.logf("[WorkerPool] Failed to deliver %s for thread %s: %v", logLabel, te.threadID, err)
	}
}

func (te *turnExecution) turnTelemetry() []db.TurnTelemetry {
	if te == nil {
		return nil
	}
	if !te.turnAttempted && te.turnDurationMs == 0 && te.turnTokenUsage == (runner.TokenUsage{}) && te.turnID == "" {
		return nil
	}
	return []db.TurnTelemetry{{
		TurnID:          te.turnID,
		DurationMs:      te.turnDurationMs,
		InputTokens:     te.turnTokenUsage.InputTokens,
		OutputTokens:    te.turnTokenUsage.OutputTokens,
		ThinkingTokens:  te.turnTokenUsage.ThinkingTokens,
		CacheReadTokens: te.turnTokenUsage.CacheReadTokens,
		TotalTokens:     te.turnTokenUsage.TotalTokens,
	}}
}

func (te *turnExecution) updateMessageStatus(id, status, errorMsg string, telemetry ...db.TurnTelemetry) {
	if s := te.store(); s != nil {
		if err := s.UpdateMessageStatus(context.Background(), id, status, errorMsg, telemetry...); err != nil {
			te.logf("[Worker] Warning updating message %s status to %s: %v", id, status, err)
		}
	}
}

func (te *turnExecution) updateMessageCompleted(id, responseText string, telemetry ...db.TurnTelemetry) {
	if s := te.store(); s != nil {
		if err := s.UpdateMessageCompleted(context.Background(), id, responseText, te.currentSessionID, telemetry...); err != nil {
			te.logf("[Worker] Warning updating message %s completed: %v", id, err)
		}
	}
}

func (te *turnExecution) updateDispatchCompleted(id, responseText string, telemetry ...db.TurnTelemetry) {
	if s := te.store(); s != nil {
		if err := s.UpdateDispatchCompleted(context.Background(), id, responseText, te.currentSessionID, telemetry...); err != nil {
			te.logf("[Worker] Warning updating dispatch %s completed: %v", id, err)
		}
	}
}

func (te *turnExecution) updateDispatchStatus(id, status, errorMsg string, telemetry ...db.TurnTelemetry) {
	if s := te.store(); s != nil {
		if err := s.UpdateDispatchStatus(context.Background(), id, status, errorMsg, telemetry...); err != nil {
			te.logf("[Worker] Warning updating dispatch %s status to %s: %v", id, status, err)
		}
	}
}
