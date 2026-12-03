package queue

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// WithStatusInterval sets a custom ticker flush interval.
func WithStatusInterval(interval time.Duration) StatusUpdaterOption {
	return func(u *StatusUpdater) {
		if interval > 0 {
			u.tickerInterval = interval
		}
	}
}

// WithStatusDebounce sets a custom initial debounce holdoff duration.
func WithStatusDebounce(debounce time.Duration) StatusUpdaterOption {
	return func(u *StatusUpdater) { u.debounceDelay = debounce }
}

func TestFormatToolStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		toolName, commandName string
		elapsed               time.Duration
		expected              string
	}{
		{"view_file", "", 1200 * time.Millisecond, "Running `view_file`... (1.2s)"},
		{"mcp_docker_list_containers", "", 2500 * time.Millisecond, "Running `docker_list_containers`... (2.5s)"},
		{"call_mcp_tool_github_create_pr", "", 3100 * time.Millisecond, "Calling `github_create_pr`... (3.1s)"},
		{"call_mcp_tool_get_me", "get_me", 500 * time.Millisecond, "Calling `get_me`... (0.5s)"},
		{"", "", 500 * time.Millisecond, "Running `tool`... (0.5s)"},
		{"run_command", "git", 1200 * time.Millisecond, "Executing `git`... (1.2s)"},
		{"run_command", "docker-compose", 2500 * time.Millisecond, "Executing `docker-compose`... (2.5s)"},
		{"run_command", "verify.sh", 800 * time.Millisecond, "Executing `verify.sh`... (0.8s)"},
		{"run_command", "", 500 * time.Millisecond, "Executing `command`... (0.5s)"},
		{"mcp_run_command", "go", 1500 * time.Millisecond, "Executing `go`... (1.5s)"},
		{"edit_file", "main.go", 1200 * time.Millisecond, "Editing `main.go`... (1.2s)"},
		{"edit_file", "/path/to/server.go", 1200 * time.Millisecond, "Editing `server.go`... (1.2s)"},
		{"replace_file_content", "config.yaml", 900 * time.Millisecond, "Editing `config.yaml`... (0.9s)"},
		{"write_file", "main.go", 1200 * time.Millisecond, "Writing `main.go`... (1.2s)"},
		{"read_file", "README.md", 700 * time.Millisecond, "Reading `README.md`... (0.7s)"},
		{"view_file", "schema.sql", 1200 * time.Millisecond, "Reading `schema.sql`... (1.2s)"},
		{"call_mcp_tool", "discord_search_messages", 2000 * time.Millisecond, "Calling `discord_search_messages`... (2.0s)"},
		{"grep_search", "status_message_id", 1500 * time.Millisecond, "Searching `status_message_id`... (1.5s)"},
		{"invoke_subagent", "Codebase Researcher", 2200 * time.Millisecond, "Spawning `Codebase Researcher`... (2.2s)"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.expected, FormatToolStatus(tt.toolName, tt.commandName, tt.elapsed), "FormatToolStatus(%q, %q, %v)", tt.toolName, tt.commandName, tt.elapsed)
	}
}

func TestFormatToolActivity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                  string
		toolName, commandName string
		expected              string
	}{
		{name: "long command truncated to 28 runes", toolName: "run_command", commandName: "123456789012345678901234567890", expected: "Executing `1234567890123456789012345678`..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, FormatToolActivity(tt.toolName, tt.commandName), "FormatToolActivity(%q, %q)", tt.toolName, tt.commandName)
		})
	}
}

type statusUpdaterHarness struct {
	sends, edits, deletes atomic.Int32
	lastText              atomic.Pointer[string]
	sendDone, deleteDone  chan string
	sendFn                func(channelID, text string) (string, error)
	editFn                func(channelID, messageID, text string) error
	deleteFn              func(channelID, messageID string) error
}

func newStatusUpdaterHarness() *statusUpdaterHarness {
	h := &statusUpdaterHarness{sendDone: make(chan string, 8), deleteDone: make(chan string, 8)}
	h.sendFn = func(channelID, text string) (string, error) {
		h.sends.Add(1)
		h.lastText.Store(&text)
		select {
		case h.sendDone <- text:
		default:
		}
		return "msg-harness", nil
	}
	h.editFn = func(channelID, messageID, text string) error {
		h.edits.Add(1)
		h.lastText.Store(&text)
		return nil
	}
	h.deleteFn = func(channelID, messageID string) error {
		h.deletes.Add(1)
		select {
		case h.deleteDone <- messageID:
		default:
		}
		return nil
	}
	return h
}

func (h *statusUpdaterHarness) options(extra ...StatusUpdaterOption) []StatusUpdaterOption {
	return append([]StatusUpdaterOption{func(u *StatusUpdater) {
		u.sendFunc = func(c, t string) (string, error) { return h.sendFn(c, t) }
		u.editFunc = func(c, m, t string) error { return h.editFn(c, m, t) }
		u.deleteFunc = func(c, m string) error { return h.deleteFn(c, m) }
	}}, extra...)
}

func testStatusUpdaterBasicFlow(t *testing.T) {
	t.Helper()
	h := newStatusUpdaterHarness()
	u := NewStatusUpdater(nil, "thread-ticker", true, h.options(WithStatusDebounce(0), WithStatusInterval(2*time.Millisecond))...)
	u.HandleStep(&runner.StepUpdateEvent{StepType: "thinking"})

	select {
	case <-h.sendDone:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for ticker send")
	}
	u.Stop()
	u.DeleteStatusMessage()

	select {
	case <-h.deleteDone:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for delete")
	}
	assert.NotZero(t, h.sends.Load(), "expected sends > 0")
	assert.Equal(t, int32(1), h.deletes.Load(), "expected 1 delete")
}

func testStatusUpdaterDebounceAndSync(t *testing.T) {
	t.Helper()
	hDebounce := newStatusUpdaterHarness()
	uDebounce := NewStatusUpdater(nil, "thread-debounce", true, hDebounce.options(WithStatusInterval(time.Hour), WithStatusDebounce(time.Hour))...)
	uDebounce.HandleStep(&runner.StepUpdateEvent{StepType: "thinking"})
	uDebounce.flush()
	uDebounce.Stop()
	uDebounce.DeleteStatusMessage()
	assert.Zero(t, hDebounce.sends.Load(), "expected 0 sends")
	assert.Zero(t, hDebounce.deletes.Load(), "expected 0 deletes")

	hSync := newStatusUpdaterHarness()
	uSync := NewStatusUpdater(nil, "thread-sync", true, hSync.options(WithSyncDelete(), WithStatusDebounce(0), WithStatusInterval(2*time.Millisecond))...)
	uSync.HandleStep(&runner.StepUpdateEvent{StepType: "thinking"})
	select {
	case <-hSync.sendDone:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for sync ticker send")
	}
	uSync.Stop()
	uSync.DeleteStatusMessage()
	require.Equal(t, int32(1), hSync.deletes.Load(), "expected synchronous delete count 1")
}

func TestStatusUpdater_DebounceAndFastTurn(t *testing.T) {
	t.Parallel()
	testStatusUpdaterBasicFlow(t)
	testStatusUpdaterDebounceAndSync(t)
}

type statusUpdaterLifecycleCase struct {
	name                       string
	interval, debounce, latch  time.Duration
	steps                      []*runner.StepUpdateEvent
	wantSendSub                string
	checkPostDone              bool
	wantLatched, wantUnlatched string
	simulateLatch              bool
}

func runStatusUpdaterLifecycleCase(t *testing.T, tt statusUpdaterLifecycleCase) {
	t.Helper()
	h := newStatusUpdaterHarness()
	var opts []StatusUpdaterOption
	if tt.interval > 0 {
		opts = append(opts, WithStatusInterval(tt.interval))
	}
	opts = append(opts, WithStatusDebounce(tt.debounce))
	if tt.latch > 0 {
		opts = append(opts, func(u *StatusUpdater) { u.toolLatchDuration = tt.latch })
	}

	updater := NewStatusUpdater(nil, "thread-"+tt.name, true, h.options(opts...)...)
	for _, step := range tt.steps {
		updater.HandleStep(step)
		updater.flush()
	}

	require.Equal(t, int32(1), h.sends.Load(), "expected 1 send")
	last := h.lastText.Load()
	if assert.NotNil(t, last, "expected sent text") {
		assert.Contains(t, *last, tt.wantSendSub, "expected text to mention")
	}
	if tt.checkPostDone {
		updater.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "view_file", State: "DONE"})
		updater.HandleStep(&runner.StepUpdateEvent{StepType: "agent_response"})
		updater.flush()
		assert.NotZero(t, h.edits.Load(), "expected at least 1 edit")
	}
	if tt.wantLatched != "" {
		updater.mu.Lock()
		latched := updater.currentStatusText()
		updater.mu.Unlock()
		assert.Contains(t, latched, tt.wantLatched, "expected latched")
	}
	if tt.simulateLatch {
		updater.mu.Lock()
		updater.lastCompletedAt = time.Now().Add(-600 * time.Millisecond)
		expired := updater.currentStatusText()
		updater.mu.Unlock()
		assert.Contains(t, expired, tt.wantUnlatched, "expected expired")
	}
	updater.Stop()
	updater.DeleteStatusMessage()
	select {
	case <-h.deleteDone:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for delete")
	}
	assert.Equal(t, int32(1), h.deletes.Load(), "expected 1 delete")
}

func TestStatusUpdater_ToolLifecycleAndFlushes(t *testing.T) {
	t.Parallel()
	tests := []statusUpdaterLifecycleCase{
		{
			name: "ActiveToolBypassesDebounceAndFlushes", interval: time.Hour, debounce: 100 * time.Millisecond,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "view_file", State: "ACTIVE"}},
			wantSendSub: "view_file", checkPostDone: true,
		},
		{
			name: "RunCommandDisplaysCommandName", interval: time.Hour,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "run_command", State: "ACTIVE", ToolInfo: &runner.StepToolInfo{Name: "run_command", Parameters: runner.StepToolParameters{CommandLine: "git status"}}}},
			wantSendSub: "Executing `git`",
		},
		{
			name: "FastToolLatchAndRecovery", interval: time.Hour, latch: 500 * time.Millisecond,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "view_file", State: "ACTIVE"}, {StepType: "tool", ToolName: "view_file", State: "DONE"}},
			wantSendSub: "view_file", wantLatched: "view_file", simulateLatch: true, wantUnlatched: "Thinking",
		},
		{
			name: "MultiWordToolDetailPreserved", interval: time.Hour,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool_call", ToolName: "invoke_subagent", State: "ACTIVE", ToolDetail: "Codebase Researcher"}},
			wantSendSub: "Spawning `Codebase Researcher`",
		},
		{
			name: "MCPToolCompletionWithUnwrappedName", interval: time.Hour, latch: 500 * time.Millisecond,
			steps: []*runner.StepUpdateEvent{
				{StepType: "tool_call", ToolName: "call_mcp_tool", State: "ACTIVE", ToolDetail: "get_me"},
				{StepType: "tool_call", ToolName: "get_me", State: "DONE"},
			},
			wantSendSub: "Calling `get_me`", wantLatched: "Calling `get_me`", simulateLatch: true, wantUnlatched: "Thinking",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runStatusUpdaterLifecycleCase(t, tt)
		})
	}
}

func TestStatusUpdater_CircuitBreakers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		isSend    bool
		errText   string
		wantCalls int32
	}{
		{"Edit404", false, "HTTP 404 Not Found, 10008 Unknown Message", 1},
		{"Edit403", false, "HTTP 403 Forbidden, 50013 Missing Permissions", 1},
		{"Send403", true, "HTTP 403 Forbidden, 50013 Missing Permissions", 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newStatusUpdaterHarness()
			if tc.isSend {
				h.sendFn = func(_, _ string) (string, error) {
					h.sends.Add(1)
					return "", errors.New(tc.errText)
				}
			} else {
				h.editFn = func(_, _, _ string) error {
					h.edits.Add(1)
					return errors.New(tc.errText)
				}
			}
			u := NewStatusUpdater(nil, "thread-"+tc.name, true, h.options(WithStatusInterval(time.Hour), WithStatusDebounce(0))...)
			if !tc.isSend {
				u.statusMessageID, u.phase, u.dirty = "msg-exist", "thinking", true
				u.flush()
			}
			for range 3 {
				u.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "test_tool", State: "ACTIVE"})
				u.flush()
			}
			u.Stop()
			gotCalls := h.edits.Load()
			if tc.isSend {
				gotCalls = h.sends.Load()
			}
			assert.Equal(t, tc.wantCalls, gotCalls, "calls")
			assert.True(t, u.disabled, "disabled")
		})
	}
}

func TestStatusUpdater_TransientSendErrorSelfHeals(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	h := newStatusUpdaterHarness()
	h.sendFn = func(_, _ string) (string, error) {
		if attempts.Add(1) == 1 {
			return "", errors.New("connection reset")
		}
		return "msg-healed", nil
	}
	u := NewStatusUpdater(nil, "thread-heals", true, h.options(WithStatusInterval(time.Hour), WithStatusDebounce(0))...)
	// Stop the background loop first: HandleStep's flush notification would otherwise
	// race the manual flushes below and consume the healing attempt early.
	u.Stop()
	u.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "heal_tool", State: "ACTIVE"})
	u.flush()

	u.mu.Lock()
	dirty, mid := u.dirty, u.statusMessageID
	u.mu.Unlock()
	assert.True(t, dirty, "expected dirty=true")
	assert.Empty(t, mid, "expected empty msgID")

	u.flush()
	u.mu.Lock()
	healedID := u.statusMessageID
	u.mu.Unlock()
	assert.Equal(t, "msg-healed", healedID, "expected msg-healed")

	u.DeleteStatusMessage()
	select {
	case <-h.deleteDone:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for delete")
	}
}

func TestStatusUpdater_LifecycleAndConcurrency(t *testing.T) {
	t.Parallel()
	// 2. Immediate flush on tool start
	hImm := newStatusUpdaterHarness()
	uImm := NewStatusUpdater(nil, "thread-imm", true, hImm.options(WithStatusInterval(time.Hour), WithStatusDebounce(time.Hour))...)
	uImm.HandleStep(&runner.StepUpdateEvent{StepType: "tool_call", ToolName: "grep_search", State: "RUNNING"})
	select {
	case text := <-hImm.sendDone:
		assert.Contains(t, text, "grep_search", "expected grep_search")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for immediate flush")
	}
	uImm.Stop()
	uImm.DeleteStatusMessage()

	// 3. Zombie leak prevention
	hZombie, start, rel := newStatusUpdaterHarness(), make(chan struct{}), make(chan struct{})
	hZombie.sendFn = func(ch, txt string) (string, error) {
		hZombie.sends.Add(1)
		close(start)
		<-rel
		return "msg-slow", nil
	}
	uZombie := NewStatusUpdater(nil, "thread-zombie", true, hZombie.options(WithStatusInterval(time.Hour), WithStatusDebounce(0))...)
	uZombie.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "slow", State: "ACTIVE"})
	go uZombie.flush()
	<-start
	uZombie.DeleteStatusMessage()
	close(rel)
	select {
	case msgID := <-hZombie.deleteDone:
		assert.Equal(t, "msg-slow", msgID, "expected delete of msg-slow")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for zombie delete")
	}
	uZombie.Stop()
}

func TestStatusUpdater_DeleteWarningAndEmptyTool(t *testing.T) {
	t.Parallel()

	u := &StatusUpdater{
		threadID: "th-del-warn",
		deleteFunc: func(channelID, messageID string) error {
			return errors.New("simulated discord delete 500 error")
		},
	}
	u.performDeleteMessage("th-del-warn", "msg-1", " on test")

	uTool := &StatusUpdater{
		phase:     phaseTool,
		turnStart: time.Now().Add(-2 * time.Second),
	}
	assert.Contains(t, uTool.currentStatusText(), "Generating response", "expected generating response")
}

func assertDualStatusLines(t *testing.T, text, wantLine1, wantLine2Sub string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	require.Len(t, lines, 2, "status text = %q, want 2 lines", text)
	assert.Equal(t, wantLine1, lines[0], "line 1")
	assert.LessOrEqual(t, len([]rune(lines[0])), MaxStatusTextLength, "line 1 rune length")
	assert.True(t, strings.HasPrefix(lines[1], "-# ↳ "), "line 2 = %q, want prefix %q", lines[1], "-# ↳ ")
	assert.Contains(t, lines[1], wantLine2Sub, "line 2")
}

func TestStatusUpdater_SetStatusLine(t *testing.T) {
	t.Parallel()
	longProse := strings.Repeat("a", MaxStatusTextLength+25)
	tests := []struct {
		name        string
		prose       string
		steps       []*runner.StepUpdateEvent
		wantFlushed string
	}{
		{
			name:        "ProseTakesPrecedenceOverToolAndThinking",
			prose:       "Checking cluster pod logs",
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "run_command", State: "ACTIVE", ToolDetail: "kubectl"}, {StepType: "thinking"}},
			wantFlushed: "Checking cluster pod logs",
		},
		{
			name:        "WhitespaceCollapsedAndWordTruncatedWithEllipsis",
			prose:       "  line1\n\t  line2   " + longProse,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "read_file", State: "ACTIVE", ToolDetail: "main.go"}},
			wantFlushed: "line1 line2…",
		},
		{
			name:        "SingleOverlongTokenFallsBackToRuneClipWithEllipsis",
			prose:       longProse,
			steps:       []*runner.StepUpdateEvent{{StepType: "tool", ToolName: "read_file", State: "ACTIVE", ToolDetail: "main.go"}},
			wantFlushed: strings.Repeat("a", MaxStatusTextLength-1) + "…",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newStatusUpdaterHarness()
			u := NewStatusUpdater(nil, "thread-prose-"+tc.name, true, h.options(WithStatusDebounce(time.Hour), WithStatusInterval(time.Hour))...)
			u.Stop()
			for _, step := range tc.steps {
				u.HandleStep(step)
			}
			u.SetStatusLine(tc.prose)
			// Subsequent tool transitions preserve prose statusLine.
			u.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "grep_search", State: "ACTIVE", ToolDetail: "statusLine"})
			u.flush()
			require.Equal(t, int32(1), h.sends.Load(), "expected 1 send")
			last := h.lastText.Load()
			require.NotNil(t, last, "expected flushed text, got nil")
			assertDualStatusLines(t, *last, tc.wantFlushed, "Searching `statusLine`...")
			// Responding phase retains prose on line 1 and shows Generating response on line 2.
			u.HandleStep(&runner.StepUpdateEvent{StepType: "agent_response"})
			u.mu.Lock()
			respText := u.currentStatusText()
			u.mu.Unlock()
			assertDualStatusLines(t, respText, tc.wantFlushed, "Generating response")
			u.DeleteStatusMessage()
		})
	}
}

func TestStatusUpdater_SetStatusLine_RespondingDebounceAndClear(t *testing.T) {
	t.Parallel()
	// Quick no-tool replies in phaseResponding must not bypass debounceDelay.
	hResp := newStatusUpdaterHarness()
	uResp := NewStatusUpdater(nil, "thread-prose-resp", true, hResp.options(WithStatusDebounce(time.Hour), WithStatusInterval(time.Hour))...)
	uResp.Stop()
	uResp.HandleStep(&runner.StepUpdateEvent{StepType: "agent_response"})
	uResp.SetStatusLine("Quick reply answer")
	uResp.flush()
	require.Equal(t, int32(0), hResp.sends.Load(), "expected 0 sends during responding debounce")
	uResp.HandleStep(&runner.StepUpdateEvent{StepType: "tool", ToolName: "read_file", State: "ACTIVE", ToolDetail: "main.go"})
	uResp.flush()
	require.Equal(t, int32(1), hResp.sends.Load(), "expected 1 send after tool step")
	last := hResp.lastText.Load()
	require.NotNil(t, last, "expected flushed text after tool step, got nil")
	assertDualStatusLines(t, *last, "Quick reply answer", "Reading `main.go`...")

	// Clearing statusLine falls back to single-line default status text.
	hClear := newStatusUpdaterHarness()
	uClear := NewStatusUpdater(nil, "thread-prose-clear", true, hClear.options(WithStatusDebounce(0), WithStatusInterval(time.Hour))...)
	uClear.Stop()
	uClear.SetStatusLine("x")
	uClear.flush()
	uClear.SetStatusLine("")
	uClear.flush()
	require.Equal(t, int32(1), hClear.edits.Load(), "expected 1 edit after clearing statusLine")
	cleared := hClear.lastText.Load()
	if assert.NotNil(t, cleared, "edit after clear") {
		assert.NotContains(t, *cleared, "\n", "edit after clear should be single-line")
		assert.Contains(t, *cleared, "Aerial is cooking", "edit after clear")
	}
}

func TestDualLineChunkStepStatusUpdater(t *testing.T) {
	t.Parallel()

	type dualTick struct{ prose, tool string }
	ch := make(chan dualTick, 8)
	u := NewDualLineChunkStepStatusUpdater("chunk-dual", func(proseLine, toolLine string) error {
		ch <- dualTick{prose: proseLine, tool: toolLine}
		return nil
	}, WithStatusInterval(20*time.Millisecond), func(u *StatusUpdater) {
		u.minEditInterval = 0
		u.toolLatchDuration = 40 * time.Millisecond
	})
	defer u.Stop()

	u.SetStatusLine("Running verification")
	select {
	case got := <-ch:
		require.Equal(t, "Running verification", got.prose, "after prose prose")
		require.Empty(t, got.tool, "after prose tool")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for prose tick")
	}

	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolName: "run_command", ToolDetail: "go test"})
	select {
	case got := <-ch:
		require.Equal(t, "Running verification", got.prose, "after tool start prose")
		require.Equal(t, "Executing `go test`...", got.tool, "after tool start tool")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for tool tick")
	}

	// Tool completion latches the completed tool label, then transitions to thinkingStatusLine after latch expiry.
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "DONE", Type: stepTypeToolCall, ToolName: "run_command"})
	u.mu.Lock()
	latchedProse, latchedTool := u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Running verification", latchedProse, "immediately after tool done: prose")
	require.Equal(t, "Executing `go test`...", latchedTool, "immediately after tool done: tool")
	select {
	case got := <-ch:
		require.Equal(t, "Running verification", got.prose, "after latch expiry prose")
		require.Equal(t, thinkingStatusLine, got.tool, "after latch expiry tool")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for thinking tick after latch expiry")
	}

	// Duplicate flush is deduplicated; DeleteStatusMessage clears both lines.
	u.flushDualLine()
	u.DeleteStatusMessage()
	select {
	case got := <-ch:
		require.Empty(t, got.prose, "after delete prose")
		require.Empty(t, got.tool, "after delete tool")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for delete tick")
	}

	// Flush error marks dirty for retry.
	errU := NewDualLineChunkStepStatusUpdater("chunk-err", func(_, _ string) error {
		return errors.New("503")
	}, WithStatusInterval(time.Hour))
	errU.Stop()
	errU.SetStatusLine("retry me")
	errU.flushDualLine()
	require.True(t, errU.dirty, "expected dirty=true after dual flush error")
}

func TestDualLineChunkStepStatusUpdater_ParallelAndResponding(t *testing.T) {
	t.Parallel()

	u := NewDualLineChunkStepStatusUpdater("chunk-parallel", func(_, _ string) error {
		return nil
	}, WithStatusInterval(time.Hour))
	u.Stop()

	u.SetStatusLine("Checking parallel tools")
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, StepType: "agent_response"})
	u.mu.Lock()
	gotProse, gotTool := u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Checking parallel tools", gotProse, "after agent_response: prose")
	require.Equal(t, thinkingStatusLine, gotTool, "after agent_response: tool")

	// Same-name parallel calls match by ToolCallID so completing the first keeps the second active.
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolCallID: "c1", ToolName: "read_file", ToolDetail: "a.go"})
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolCallID: "c2", ToolName: "read_file", ToolDetail: "b.go"})
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "DONE", Type: stepTypeToolCall, ToolCallID: "c1", ToolName: "read_file"})
	u.mu.Lock()
	gotProse, gotTool = u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Checking parallel tools", gotProse, "after first same-name tool done: prose")
	require.Equal(t, "Reading `b.go`...", gotTool, "after first same-name tool done: tool")
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "DONE", Type: stepTypeToolCall, ToolCallID: "c2", ToolName: "read_file"})

	// Parallel MCP calls completing out of order match exact command before generic call_mcp_tool fallback.
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolName: "call_mcp_tool", ToolDetail: "get_me"})
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "RUNNING", Type: stepTypeToolCall, ToolName: "call_mcp_tool", ToolDetail: "list_issues"})
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "DONE", Type: stepTypeToolCall, ToolName: "get_me"})
	u.mu.Lock()
	gotProse, gotTool = u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Checking parallel tools", gotProse, "after out-of-order MCP tool done: prose")
	require.Equal(t, "Calling `list_issues`...", gotTool, "after out-of-order MCP tool done: tool")
	u.HandleStep(&runner.StepUpdateEvent{Event: eventStepUpdate, State: "DONE", Type: stepTypeToolCall, ToolName: "list_issues"})
	u.mu.Lock()
	gotProse, gotTool = u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Checking parallel tools", gotProse, "immediately after all parallel tools done (latched): prose")
	require.Equal(t, "Calling `list_issues`...", gotTool, "immediately after all parallel tools done (latched): tool")
	u.mu.Lock()
	u.lastCompletedAt = time.Now().Add(-u.toolLatchDuration - time.Millisecond)
	gotProse, gotTool = u.currentDualLinesLocked()
	u.mu.Unlock()
	require.Equal(t, "Checking parallel tools", gotProse, "after latch expiry: prose")
	require.Equal(t, thinkingStatusLine, gotTool, "after latch expiry: tool")
}
