package queue

import (
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// Status updater phases.
const (
	phaseThinking   = "thinking"
	phaseTool       = "tool"
	phaseResponding = "responding"
)

// Runner step event vocabulary consumed by HandleStep.
const (
	eventStepUpdate  = "step_update"
	stepTypeThinking = "thinking"
	stepTypeTool     = "tool"
	stepTypeToolCall = "tool_call"
	toolCallMCPTool  = "call_mcp_tool"
)

// verbExecuting is the default status verb for an active tool.
const verbExecuting = "Executing"

// fallbackToolLabel names a tool whose name is empty after prefix stripping.
const fallbackToolLabel = "tool"

// thinkingStatusLine is shown on dual-line cards during thinking/responding gaps once any latched tool expires.
const thinkingStatusLine = "💭 Thinking..."

const (
	DefaultStatusTickerInterval     = 1500 * time.Millisecond
	DefaultStatusDebounceDelay      = 1500 * time.Millisecond
	DefaultStatusToolLatchDuration  = 2000 * time.Millisecond
	DefaultStatusMinEditInterval    = 1000 * time.Millisecond
	DefaultChunkStepTickerInterval  = 1000 * time.Millisecond
	DefaultChunkStepMinEditInterval = 1000 * time.Millisecond
	DefaultChunkStepFlushInterval   = 1000 * time.Millisecond
	MaxStatusTextLength             = 100
)

// resolveToolVerb returns the natural language action verb for a tool category.
func resolveToolVerb(toolName string) string {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	cleanLower := strings.TrimPrefix(strings.TrimPrefix(lower, "mcp_"), "call_mcp_tool_")
	switch {
	case cleanLower == "edit_file" || cleanLower == "replace_file_content":
		return "Editing"
	case cleanLower == "write_file":
		return "Writing"
	case cleanLower == "read_file" || cleanLower == "view_file":
		return "Reading"
	case cleanLower == "run_command" || cleanLower == "execute_command" || cleanLower == "bash" || cleanLower == "sh":
		return verbExecuting
	case strings.HasPrefix(lower, toolCallMCPTool) || cleanLower == toolCallMCPTool:
		return "Calling"
	case cleanLower == "grep_search" || cleanLower == "find_by_name" || cleanLower == "search_web" || cleanLower == "web_search":
		return "Searching"
	case cleanLower == "invoke_subagent" || cleanLower == "define_subagent":
		return "Spawning"
	default:
		return verbExecuting
	}
}

// isFileTool returns true if the tool operates on a file path.
func isFileTool(cleanLower string) bool {
	switch cleanLower {
	case "edit_file", "write_file", "read_file", "view_file", "replace_file_content":
		return true
	default:
		return false
	}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func truncateWordRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	limit := maxRunes - 1
	if runes[limit] == ' ' {
		if trimmed := strings.TrimRight(string(runes[:limit]), " "); trimmed != "" {
			return trimmed + "…"
		}
	}
	clipped := runes[:limit]
	for i, r := range slices.Backward(clipped) {
		if r == ' ' {
			if trimmed := strings.TrimRight(string(clipped[:i]), " "); trimmed != "" {
				return trimmed + "…"
			}
			break
		}
	}
	return string(clipped) + "…"
}

// FormatToolActivity dynamically formats a live tool activity label without an elapsed-seconds suffix.
func FormatToolActivity(toolName, commandName string) string {
	rawLower := strings.ToLower(strings.TrimSpace(toolName))
	verb := resolveToolVerb(toolName)
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(toolName), "mcp_"), "call_mcp_tool_")
	cleanLower := strings.ToLower(clean)
	if cleanLower == "" {
		cleanLower = fallbackToolLabel
		clean = fallbackToolLabel
	}

	cmd := strings.TrimSpace(commandName)
	if isFileTool(cleanLower) && cmd != "" {
		cmd = filepath.Base(cmd)
	}
	if strings.HasPrefix(rawLower, "call_mcp_tool_") && cmd == "" && cleanLower != toolCallMCPTool {
		cmd = clean
	}
	cmd = truncateRunes(cmd, 28)

	var text string
	switch {
	case verb == verbExecuting && (cleanLower == "run_command" || cleanLower == "execute_command" || cleanLower == "bash" || cleanLower == "sh"):
		if cmd == "" {
			cmd = "command"
		}
		text = fmt.Sprintf("⚡ Executing `%s`...", cmd)
	case cmd != "":
		text = fmt.Sprintf("⚡ %s `%s`...", verb, cmd)
	default:
		text = fmt.Sprintf("⚡ Running `%s`...", clean)
	}

	return truncateRunes(text, MaxStatusTextLength)
}

// FormatToolStatus dynamically formats an active tool status badge.
func FormatToolStatus(toolName, commandName string, elapsed time.Duration) string {
	sec := max(elapsed.Seconds(), 0.1)
	return truncateRunes(fmt.Sprintf("%s (%.1fs)", FormatToolActivity(toolName, commandName), sec), MaxStatusTextLength)
}

type inFlightTool struct {
	id      string
	name    string
	command string
	started time.Time
}

// StatusUpdater manages real-time intermediate progress updates in Discord thread mode.
type StatusUpdater struct {
	mu                   sync.Mutex
	s                    *discordgo.Session
	threadID             string
	statusMessageID      string
	statusLine           string
	activeTool           string
	activeCommand        string
	inFlightTools        []inFlightTool
	lastCompletedTool    string
	lastCompletedCommand string
	lastCompletedAt      time.Time
	lastCompletedElapsed time.Duration
	phase                string // "thinking", "tool", "responding"
	toolStart            time.Time
	turnStart            time.Time
	lastEditAt           time.Time
	inFlightREST         bool
	dirty                bool
	disabled             bool
	enabled              bool
	syncDelete           bool
	tickerInterval       time.Duration
	debounceDelay        time.Duration
	toolLatchDuration    time.Duration
	minEditInterval      time.Duration
	lastDelivered        string
	lastDeliveredProse   string
	lastDeliveredTool    string

	done        chan struct{}
	flushNotify chan struct{}
	startOnce   sync.Once
	stopOnce    sync.Once
	wg          sync.WaitGroup

	sendFunc      func(channelID, text string) (string, error)
	editFunc      func(channelID, messageID, text string) error
	deleteFunc    func(channelID, messageID string) error
	dualFlushFunc func(proseLine, toolLine string) error
}

// StatusUpdaterOption configures a StatusUpdater instance.
type StatusUpdaterOption func(*StatusUpdater)

// WithSyncDelete configures StatusUpdater to delete status messages synchronously.
func WithSyncDelete() StatusUpdaterOption {
	return func(u *StatusUpdater) {
		u.syncDelete = true
	}
}

// NewDualLineChunkStepStatusUpdater creates a StatusUpdater that flushes distinct prose and tool lines
// directly to eri's normalized card step endpoint.
func NewDualLineChunkStepStatusUpdater(chunkID string, flushFn func(proseLine, toolLine string) error, opts ...StatusUpdaterOption) *StatusUpdater {
	trimmedID := strings.TrimSpace(chunkID)
	enabled := trimmedID != "" && flushFn != nil
	allOpts := make([]StatusUpdaterOption, 0, len(opts)+2)
	allOpts = append(allOpts, WithSyncDelete(), func(u *StatusUpdater) {
		u.tickerInterval = DefaultChunkStepTickerInterval
		u.minEditInterval = DefaultChunkStepMinEditInterval
		u.dualFlushFunc = flushFn
		u.deleteFunc = func(channelID, messageID string) error {
			return flushFn("", "")
		}
	})
	allOpts = append(allOpts, opts...)
	return NewStatusUpdater(nil, trimmedID, enabled, allOpts...)
}

// NewStatusUpdater constructs a thread status updater.
func NewStatusUpdater(s *discordgo.Session, threadID string, enabled bool, opts ...StatusUpdaterOption) *StatusUpdater {
	u := &StatusUpdater{
		s: s, threadID: threadID, enabled: enabled && threadID != "",
		tickerInterval: DefaultStatusTickerInterval, debounceDelay: DefaultStatusDebounceDelay,
		toolLatchDuration: DefaultStatusToolLatchDuration, minEditInterval: DefaultStatusMinEditInterval,
		turnStart: time.Now(), done: make(chan struct{}), flushNotify: make(chan struct{}, 1),
		sendFunc: func(channelID, text string) (string, error) {
			return delivery.SendSingleMessage(s, channelID, text)
		},
		editFunc: func(channelID, messageID, text string) error {
			return delivery.EditMessage(s, channelID, messageID, text)
		},
		deleteFunc: func(channelID, messageID string) error { return delivery.DeleteMessage(s, channelID, messageID) },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(u)
		}
	}
	if u.enabled {
		u.Start()
	}
	return u
}

func (u *StatusUpdater) triggerFlush() {
	if !u.enabled {
		return
	}
	select {
	case u.flushNotify <- struct{}{}:
	default:
	}
}

// HandleStep processes incoming intermediate events from runner.activityTap.
func (u *StatusUpdater) HandleStep(ev *runner.StepUpdateEvent) {
	if u == nil || !u.enabled {
		return
	}
	u.mu.Lock()
	if u.disabled {
		u.mu.Unlock()
		return
	}

	typ := ev.ResolvedType()
	var shouldTriggerFlush bool
	switch typ {
	case stepTypeThinking:
		u.phase, u.activeCommand, u.dirty = phaseThinking, "", true
	case stepTypeToolCall, stepTypeTool:
		shouldTriggerFlush = u.handleToolStepLocked(ev)
	case "agent_response", "text_delta":
		u.activeCommand = ""
		if u.phase != phaseResponding {
			u.phase, u.dirty, shouldTriggerFlush = phaseResponding, true, true
		}
	}
	u.mu.Unlock()
	if shouldTriggerFlush {
		u.triggerFlush()
	}
}

func matchInFlightToolIndex(tools []inFlightTool, callID, toolName string) int {
	if callID != "" {
		for i, tool := range slices.Backward(tools) {
			if tool.id == callID {
				return i
			}
		}
	}
	if toolName != "" {
		for i, tool := range slices.Backward(tools) {
			if tool.name == toolName {
				return i
			}
		}
		for i, tool := range slices.Backward(tools) {
			if tool.command == toolName {
				return i
			}
		}
	}
	for i, tool := range slices.Backward(tools) {
		if toolName == "" || tool.name == toolCallMCPTool || toolName == toolCallMCPTool {
			return i
		}
	}
	return -1
}

func (u *StatusUpdater) handleToolStepLocked(ev *runner.StepUpdateEvent) bool {
	toolName := ev.ResolvedToolName()
	if ev.State != "DONE" && ev.State != "ERROR" {
		now := time.Now()
		detail := ev.ResolvedToolDetail()
		u.inFlightTools = append(u.inFlightTools, inFlightTool{id: ev.ToolCallID, name: toolName, command: detail, started: now})
		u.activeTool, u.activeCommand, u.toolStart, u.lastCompletedTool, u.lastCompletedCommand, u.phase, u.dirty = toolName, detail, now, "", "", phaseTool, true
		return true
	}
	if len(u.inFlightTools) > 0 {
		idx := matchInFlightToolIndex(u.inFlightTools, ev.ToolCallID, toolName)
		if idx < 0 {
			return false
		}
		completed := u.inFlightTools[idx]
		u.inFlightTools = append(u.inFlightTools[:idx], u.inFlightTools[idx+1:]...)
		if completed.name != "" {
			u.lastCompletedTool, u.lastCompletedCommand, u.lastCompletedAt, u.lastCompletedElapsed = completed.name, completed.command, time.Now(), time.Since(completed.started)
		}
		if len(u.inFlightTools) > 0 {
			latest := u.inFlightTools[len(u.inFlightTools)-1]
			u.activeTool, u.activeCommand, u.toolStart, u.phase, u.dirty = latest.name, latest.command, latest.started, phaseTool, true
			return u.dualFlushFunc != nil
		}
		u.activeTool, u.activeCommand, u.phase, u.dirty = "", "", phaseThinking, true
		return u.dualFlushFunc != nil
	}
	if u.activeTool != toolName && toolName != "" && u.activeCommand != toolName && u.activeTool != toolCallMCPTool && toolName != toolCallMCPTool {
		return false
	}
	if u.activeTool != "" {
		u.lastCompletedTool, u.lastCompletedCommand, u.lastCompletedAt, u.lastCompletedElapsed = u.activeTool, u.activeCommand, time.Now(), time.Since(u.toolStart)
	}
	u.activeTool, u.activeCommand, u.phase, u.dirty = "", "", phaseThinking, true
	return u.dualFlushFunc != nil
}

// SetStatusLine updates the mid-turn prose status line preferred over raw tool-activity labels.
func (u *StatusUpdater) SetStatusLine(text string) {
	if u == nil || !u.enabled {
		return
	}
	cleaned := truncateWordRunes(strings.Join(strings.Fields(delivery.RedactOutbound(text)), " "), MaxStatusTextLength)
	u.mu.Lock()
	if u.disabled || u.statusLine == cleaned {
		u.mu.Unlock()
		return
	}
	u.statusLine = cleaned
	u.dirty = true
	u.mu.Unlock()
	u.triggerFlush()
}

// MarkTurnStarted sets the turn start timestamp to when the runner actually begins execution.
func (u *StatusUpdater) MarkTurnStarted() {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.turnStart = time.Now()
	u.mu.Unlock()
}

// Start launches the background ticker goroutine with idempotency protection.
func (u *StatusUpdater) Start() {
	if !u.enabled {
		return
	}
	u.startOnce.Do(func() {
		u.wg.Go(func() {
			ticker := time.NewTicker(u.tickerInterval)
			defer ticker.Stop()
			for {
				select {
				case <-u.done:
					return
				case <-ticker.C:
					u.flush()
				case <-u.flushNotify:
					u.mu.Lock()
					canFlush := u.statusMessageID == "" || u.minEditInterval <= 0 || time.Since(u.lastEditAt) >= u.minEditInterval
					u.mu.Unlock()
					if canFlush {
						u.flush()
					}
				}
			}
		})
	})
}

func (u *StatusUpdater) currentActivityText() string {
	switch u.phase {
	case phaseTool:
		if u.activeTool != "" {
			return FormatToolStatus(u.activeTool, u.activeCommand, time.Since(u.toolStart))
		}
		fallthrough
	case phaseResponding:
		sec := max(time.Since(u.turnStart).Seconds(), 0.1)
		return fmt.Sprintf("✍️ Generating response... (%.1fs)", sec)
	case phaseThinking:
		if u.activeTool == "" && u.lastCompletedTool != "" && time.Since(u.lastCompletedAt) < u.toolLatchDuration {
			return FormatToolStatus(u.lastCompletedTool, u.lastCompletedCommand, u.lastCompletedElapsed)
		}
		sec := max(time.Since(u.turnStart).Seconds(), 0.1)
		return fmt.Sprintf("💭 Thinking... (%.1fs)", sec)
	default:
		if u.lastCompletedTool != "" && time.Since(u.lastCompletedAt) < u.toolLatchDuration {
			return FormatToolStatus(u.lastCompletedTool, u.lastCompletedCommand, u.lastCompletedElapsed)
		}
		sec := max(time.Since(u.turnStart).Seconds(), 0.1)
		return fmt.Sprintf("⚡ Aerial is cooking... (%.1fs)", sec)
	}
}

func (u *StatusUpdater) currentStatusText() string {
	activity := u.currentActivityText()
	if u.statusLine != "" {
		return u.statusLine + "\n-# ↳ " + activity
	}
	return activity
}

func (u *StatusUpdater) hasToolActivityLocked() bool {
	return u.activeTool != "" || (u.lastCompletedTool != "" && time.Since(u.lastCompletedAt) < u.toolLatchDuration)
}

func (u *StatusUpdater) prepareFlushPayloadLocked() (string, string, bool) {
	if u.disabled || u.inFlightREST {
		return "", "", false
	}
	hasToolActivity := u.hasToolActivityLocked()
	hasActiveProse := u.statusLine != "" && u.phase != phaseResponding
	hasActivePhase := hasToolActivity || hasActiveProse || u.phase == phaseThinking || u.phase == phaseResponding
	if !u.dirty && (u.statusMessageID == "" || !hasActivePhase) {
		return "", "", false
	}
	if u.statusMessageID == "" && !hasToolActivity && !hasActiveProse && time.Since(u.turnStart) < u.debounceDelay {
		return "", "", false
	}
	text := u.currentStatusText()
	if u.statusMessageID != "" && text == u.lastDelivered {
		u.dirty = false
		return "", "", false
	}
	msgID := u.statusMessageID
	u.inFlightREST, u.dirty = true, false
	return msgID, text, true
}

func (u *StatusUpdater) sendInitialStatusMessage(text string) {
	newID, err := u.sendFunc(u.threadID, text)
	u.mu.Lock()
	u.inFlightREST = false
	if err != nil {
		if delivery.IsThreadArchivedOrLockedError(err) || delivery.IsPermissionError(err) {
			u.disabled = true
		} else {
			u.dirty = true
		}
		u.mu.Unlock()
		return
	}
	if u.disabled {
		u.mu.Unlock()
		if err := u.deleteFunc(u.threadID, newID); err != nil && !delivery.IsMessageNotFoundError(err) {
			log.Printf("[StatusUpdater] Warning deleting cancelled status message: %v", err)
		}
		return
	}
	u.statusMessageID, u.lastDelivered, u.lastEditAt = newID, text, time.Now()
	u.mu.Unlock()
}

func (u *StatusUpdater) editExistingStatusMessage(msgID, text string) {
	err := u.editFunc(u.threadID, msgID, text)
	u.mu.Lock()
	u.inFlightREST = false
	if err != nil {
		switch {
		case delivery.IsMessageNotFoundError(err):
			u.statusMessageID, u.disabled = "", true
		case delivery.IsThreadArchivedOrLockedError(err) || delivery.IsPermissionError(err):
			u.disabled = true
		default:
			u.dirty = true
		}
	} else {
		u.lastDelivered, u.lastEditAt = text, time.Now()
	}
	u.mu.Unlock()
}

func (u *StatusUpdater) currentDualLinesLocked() (string, string) {
	var proseLine, toolLine string
	if u.statusLine != "" {
		proseLine = u.statusLine
	}
	switch {
	case u.activeTool != "":
		toolLine = FormatToolActivity(u.activeTool, u.activeCommand)
	case u.lastCompletedTool != "" && time.Since(u.lastCompletedAt) < u.toolLatchDuration:
		toolLine = FormatToolActivity(u.lastCompletedTool, u.lastCompletedCommand)
	case u.phase == phaseThinking || u.phase == phaseResponding || u.lastCompletedTool != "":
		toolLine = thinkingStatusLine
	}
	return proseLine, toolLine
}

func (u *StatusUpdater) flushDualLine() {
	u.mu.Lock()
	if u.disabled || u.inFlightREST {
		u.mu.Unlock()
		return
	}
	proseLine, toolLine := u.currentDualLinesLocked()
	if !u.dirty && u.statusMessageID == "" {
		u.mu.Unlock()
		return
	}
	if u.statusMessageID != "" && proseLine == u.lastDeliveredProse && toolLine == u.lastDeliveredTool {
		u.dirty = false
		u.mu.Unlock()
		return
	}
	if u.statusMessageID == "" && proseLine == "" && toolLine == "" {
		u.dirty = false
		u.mu.Unlock()
		return
	}
	u.inFlightREST, u.dirty = true, false
	flushFn := u.dualFlushFunc
	u.mu.Unlock()

	err := flushFn(proseLine, toolLine)
	u.mu.Lock()
	u.inFlightREST = false
	if err != nil {
		u.dirty = true
	} else {
		u.statusMessageID = u.threadID
		u.lastDeliveredProse, u.lastDeliveredTool, u.lastEditAt = proseLine, toolLine, time.Now()
	}
	u.mu.Unlock()
}

func (u *StatusUpdater) flush() {
	if u.dualFlushFunc != nil {
		u.flushDualLine()
		return
	}
	u.mu.Lock()
	msgID, text, ok := u.prepareFlushPayloadLocked()
	u.mu.Unlock()
	if !ok {
		return
	}

	if msgID == "" {
		u.sendInitialStatusMessage(text)
		return
	}
	u.editExistingStatusMessage(msgID, text)
}

// Stop terminates the ticker loop and blocks until any active in-flight edit returns.
func (u *StatusUpdater) Stop() {
	if u == nil {
		return
	}
	u.stopOnce.Do(func() { close(u.done) })
	u.wg.Wait()
}

func (u *StatusUpdater) performDeleteMessage(threadID, msgID, warnSuffix string) {
	if err := u.deleteFunc(threadID, msgID); err != nil && !delivery.IsMessageNotFoundError(err) {
		log.Printf("[StatusUpdater] Warning deleting status message%s: %v", warnSuffix, err)
	}
}

func (u *StatusUpdater) dispatchDeleteMessage(threadID, msgID, warnSuffix string) {
	if u.syncDelete {
		u.performDeleteMessage(threadID, msgID, warnSuffix)
		return
	}
	go u.performDeleteMessage(threadID, msgID, warnSuffix)
}

func (u *StatusUpdater) resetState(deleteRemote, disable bool, warnSuffix string) {
	if u == nil {
		return
	}
	u.mu.Lock()
	msgID := u.statusMessageID
	u.statusMessageID, u.activeTool, u.activeCommand, u.lastCompletedTool, u.lastCompletedCommand, u.statusLine = "", "", "", "", "", ""
	u.inFlightTools = nil
	if disable {
		u.disabled = true
	} else {
		u.phase, u.dirty, u.lastDelivered, u.turnStart = "", false, "", time.Now()
	}
	u.mu.Unlock()

	if deleteRemote && msgID != "" {
		u.dispatchDeleteMessage(u.threadID, msgID, warnSuffix)
	}
}

// DeleteStatusMessage cleans up the status message from Discord with zero tombstone.
func (u *StatusUpdater) DeleteStatusMessage() { u.resetState(true, true, " on shutdown") }
