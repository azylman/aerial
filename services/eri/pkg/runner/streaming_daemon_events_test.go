package runner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamingDaemon_ToolCallIdentity(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		engine          string
		lines           []string
		wantCalls       []ToolCall
		wantCompletions []ToolCall
	}{
		{
			name:   "claude subagent children carry parent_tool_use_id",
			engine: "claude",
			lines: []string{
				`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_agent","name":"Agent","input":{"description":"research"}}]}}`,
				`{"type":"assistant","parent_tool_use_id":"toolu_agent","message":{"content":[{"type":"tool_use","id":"toolu_a","name":"Grep","input":{"pattern":"x"}},{"type":"tool_use","id":"toolu_b","name":"Grep","input":{"pattern":"y"}}]}}`,
				`{"type":"user","parent_tool_use_id":"toolu_agent","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_b","is_error":true}]}}`,
				`{"type":"user","parent_tool_use_id":"toolu_agent","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_a"}]}}`,
				`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_agent"}]}}`,
			},
			wantCalls: []ToolCall{
				{ID: "toolu_agent", Name: "Agent", Subagent: true},
				{ID: "toolu_a", ParentID: "toolu_agent", Name: "Grep"},
				{ID: "toolu_b", ParentID: "toolu_agent", Name: "Grep"},
			},
			wantCompletions: []ToolCall{
				{ID: "toolu_b", ParentID: "toolu_agent", Name: "Grep"},
				{ID: "toolu_a", ParentID: "toolu_agent", Name: "Grep"},
				{ID: "toolu_agent", Name: "Agent", Subagent: true},
			},
		},
		{
			name:   "agy steps use step index ids and subagent step type",
			engine: "",
			lines: []string{
				`{"event":"step_update","step_update":{"step_index":3,"type":"subagent","tool_name":"invoke_subagent"}}`,
				`{"event":"step_update","step_update":{"step_index":4,"type":"tool_call","tool_name":"grep_search"}}`,
				`{"event":"step_update","step_update":{"step_index":4,"type":"tool_call","state":"DONE"}}`,
				`{"event":"step_update","step_update":{"step_index":3,"type":"subagent","state":"ERROR"}}`,
			},
			wantCalls: []ToolCall{
				{ID: "step-3", Name: "invoke_subagent", Subagent: true},
				{ID: "step-4", Name: "grep_search"},
			},
			wantCompletions: []ToolCall{
				{ID: "step-4", Name: "grep_search"},
				{ID: "step-3", Name: "invoke_subagent", Subagent: true},
			},
		},
		{
			name:   "claude mcp tools carry their server and tool",
			engine: "claude",
			lines: []string{
				`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_m","name":"mcp__docket__create","input":{}},{"type":"tool_use","id":"toolu_n","name":"Grep","input":{}}]}}`,
				`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_m"}]}}`,
			},
			wantCalls: []ToolCall{
				{ID: "toolu_m", Name: "create", MCPServer: "docket", MCPTool: "create"},
				{ID: "toolu_n", Name: "Grep"},
			},
			wantCompletions: []ToolCall{{ID: "toolu_m", Name: "create"}},
		},
		{
			name:   "agy call_mcp_tool keeps its name and carries the resolved server and tool",
			engine: "",
			lines: []string{
				`{"event":"step_update","step_update":{"step_index":5,"type":"tool_call","tool_name":"call_mcp_tool","tool_info":{"parameters":{"ServerName":"github","ToolName":"get_me"}}}}`,
				`{"event":"step_update","step_update":{"step_index":6,"type":"tool_call","tool_name":"call_mcp_tool","tool_info":{"parameters":{"ToolName":"get_me"}}}}`,
				`{"event":"step_update","step_update":{"step_index":5,"type":"tool_call","state":"DONE"}}`,
			},
			wantCalls: []ToolCall{
				{ID: "step-5", Name: "call_mcp_tool", Command: "get_me", MCPServer: "github", MCPTool: "get_me"},
				{ID: "step-6", Name: "call_mcp_tool", Command: "get_me"},
			},
			wantCompletions: []ToolCall{{ID: "step-5", Name: "get_me"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := DaemonConfig{Engine: tc.engine, SessionID: "99999999-8888-7777-6666-000000000001", ClaudeBin: "claude", GeminiHomeDir: t.TempDir()}
			h := startTestStreamingDaemon(t, cfg, "", true)
			defer h.daemon.Close()
			sink := newMockTurnSink()
			turn := &TurnContext{TurnID: "identity", Prompt: "p", Sink: sink, CreatedAt: time.Now()}
			require.NoError(t, h.daemon.Send(turn.Prompt, turn), "send failed")
			for _, line := range tc.lines {
				h.daemon.dispatchNDJSONLine(line)
			}
			sink.mu.Lock()
			defer sink.mu.Unlock()
			assert.Equal(t, tc.wantCalls, sink.calls, "calls")
			assert.Equal(t, tc.wantCompletions, sink.completions, "completions")
		})
	}
}

func TestStreamingDaemon_OnTurnFinishedCallback(t *testing.T) {
	daemon := &StreamingDaemon{sessionID: "test-on-turn-finished", state: StateExecuting}
	cbCalled := make(chan *StreamingDaemon, 1)
	daemon.SetOnTurnFinished(func(d *StreamingDaemon) { cbCalled <- d })
	sink := newMockTurnSink()
	enqueueInflightTurn(daemon, "t-1", sink)
	daemon.dispatchNDJSONLine(`{"event":"result","result":{"status":"SUCCESS","response":"done"}}`)
	select {
	case d := <-cbCalled:
		assert.Same(t, daemon, d, "expected callback with daemon")
	case <-time.After(500 * time.Millisecond):
		require.FailNow(t, "timed out waiting for onTurnFinished callback")
	}

	var secondCbCalled atomic.Bool
	daemon.SetOnTurnFinished(func(d *StreamingDaemon) { secondCbCalled.Store(true) })
	enqueueInflightTurn(daemon, "t-1", newMockTurnSink())
	enqueueInflightTurn(daemon, "t-2", newMockTurnSink())
	daemon.dispatchNDJSONLine(`{"event":"result","result":{"status":"SUCCESS","response":"done-1"}}`)
	assert.False(t, secondCbCalled.Load(), "expected onTurnFinished NOT to be called when inflight turns remain")
}

func TestStreamingDaemon_ToolAndSkillLifecycleEvents(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000201"), "", true)
	sink := newMockTurnSink()
	turn := &TurnContext{TurnID: "turn-tools-1", Prompt: "run tool check", Sink: sink, CreatedAt: time.Now()}
	require.NoError(t, h.daemon.Send(turn.Prompt, turn), "send failed")

	events := `{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":1,"tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"echo hello"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":1,"tool_name":"run_command"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":2,"tool_name":"call_mcp_tool","tool_info":{"parameters":{"ServerName":"github","ToolName":"get_me"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":2,"tool_name":"call_mcp_tool"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":3,"tool_name":"view_file","tool_info":{"parameters":{"AbsolutePath":"/share/aerial-config/custom-skills/home-assistant/SKILL.md"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":3,"tool_name":"view_file"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":4,"tool_name":"invoke_subagent","tool_info":{"parameters":{"Role":"Researcher"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"subagent","step_index":4,"tool_name":"invoke_subagent"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"tool","step_index":5,"tool_name":"custom_step_tool","tool_info":{"parameters":{}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"ERROR","step_type":"generic","step_index":5,"tool_name":"custom_step_tool"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":6,"tool_name":"read_file","tool_info":{"parameters":{"Path":"/data/runtimes/discord/.gemini/config/skills/incident-triage/SKILL.md"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":6,"tool_name":"read_file","tool_info":{"parameters":{"Path":"/data/runtimes/discord/.gemini/config/skills/incident-triage/SKILL.md"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":6,"tool_name":"read_file"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":7,"tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"cat /share/aerial/.agents/skills/discord/self-improvement/SKILL.md","toolSummary":"Read skill"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":7,"tool_name":"run_command"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":8,"tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"rg -n foo /share/aerial/.agents/skills/discord/self-improvement/SKILL.md","toolSummary":"Search skill"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":8,"tool_name":"run_command"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":9,"tool_name":"edit_file","tool_info":{"parameters":{"Path":"/share/aerial/.agents/skills/discord/self-improvement/SKILL.md"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":9,"tool_name":"edit_file"}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":10,"tool_name":"manage_task","tool_info":{"parameters":{}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"agent_response","step_index":11}}` + "\n" +
		`{"event":"result","result":{"status":"SUCCESS","response":"done"}}` + "\n"
	_, _ = h.outW.Write([]byte(events))

	waitAndAssertSinkResult(t, "ToolEvents", sink, "done", "", "")
	sink.mu.Lock()
	defer sink.mu.Unlock()
	require.Len(t, sink.completedToolDetails, 10, "completed tool records")
	expectedDetails := []mockCompletedTool{
		{ToolName: "run_command", MCPServer: "native", Status: "ok"},
		{ToolName: "get_me", MCPServer: "github", Status: "ok"},
		{ToolName: "view_file", MCPServer: "native", Status: "ok"},
		{ToolName: "invoke_subagent", MCPServer: "native", Status: "ok"},
		{ToolName: "custom_step_tool", MCPServer: "native", Status: "error"},
		{ToolName: "read_file", MCPServer: "native", Status: "ok"},
		{ToolName: "run_command", MCPServer: "native", Status: "ok"},
		{ToolName: "run_command", MCPServer: "native", Status: "ok"},
		{ToolName: "edit_file", MCPServer: "native", Status: "ok"},
		{ToolName: "manage_task", MCPServer: "native", Status: "aborted"},
	}
	for i, exp := range expectedDetails {
		c := sink.completedToolDetails[i]
		assert.Equal(t, exp.ToolName, c.ToolName, "record %d ToolName", i)
		assert.Equal(t, exp.MCPServer, c.MCPServer, "record %d MCPServer", i)
		assert.Equal(t, exp.Status, c.Status, "record %d Status", i)
	}
	wantSkills := []string{"home-assistant:discord", "incident-triage:discord", "self-improvement:discord"}
	assert.Equal(t, wantSkills, sink.activatedSkills, "skill activations")
	for i, tc := range []string{"run_command:echo", "call_mcp_tool:get_me", "view_file:SKILL.md", "invoke_subagent:Researcher", "custom_step_tool:", "read_file:SKILL.md", "run_command:Read skill", "run_command:Search skill", "edit_file:SKILL.md", "manage_task:"} {
		if assert.Greater(t, len(sink.toolCalls), i, "tool calls %v", sink.toolCalls) {
			assert.Equal(t, tc, sink.toolCalls[i], "tool call %d", i)
		}
	}
}

func TestExtractToolDetail(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		toolName    string
		params      map[string]any
		fallbackCmd string
		want        string
	}{
		{
			name:     "edit_file extracts path basename",
			toolName: "edit_file",
			params:   map[string]any{"Path": "/path/to/main.go"},
			want:     "main.go",
		},
		{
			name:     "write_file extracts target_file",
			toolName: "write_file",
			params:   map[string]any{"target_file": "server.ts"},
			want:     "server.ts",
		},
		{
			name:     "run_command prefers toolSummary",
			toolName: "run_command",
			params:   map[string]any{"toolSummary": "Build Go Binary", "CommandLine": "go build ./..."},
			want:     "Build Go Binary",
		},
		{
			name:     "run_command falls back to sanitized command from CommandLine",
			toolName: "run_command",
			params:   map[string]any{"CommandLine": "echo 'first line'\necho 'second line'"},
			want:     "echo",
		},
		{
			name:     "run_command sanitizes command with environment variables and flags",
			toolName: "run_command",
			params:   map[string]any{"CommandLine": "FOO=bar ./deploy.sh --prod"},
			want:     "deploy.sh",
		},
		{
			name:     "call_mcp_tool extracts ToolName",
			toolName: "call_mcp_tool",
			params:   map[string]any{"ToolName": "ha_get_overview"},
			want:     "ha_get_overview",
		},
		{
			name:     "grep_search extracts query",
			toolName: "grep_search",
			params:   map[string]any{"query": "ExtractToolDetail"},
			want:     "ExtractToolDetail",
		},
		{
			name:     "invoke_subagent extracts role",
			toolName: "invoke_subagent",
			params:   map[string]any{"Role": "Research Analyst"},
			want:     "Research Analyst",
		},
		{
			name:        "fallbackCmd used when params empty",
			toolName:    "unknown_tool",
			params:      nil,
			fallbackCmd: "fallback-value",
			want:        "fallback-value",
		},
		{
			name:        "run_command rejects unsanitized subshell command without leaking fallback",
			toolName:    "run_command",
			params:      map[string]any{"CommandLine": "(cd dir && make)"},
			fallbackCmd: "(cd dir && make)",
			want:        "",
		},
		{
			name:        "run_command rejects env-only command without leaking fallback",
			toolName:    "run_command",
			params:      map[string]any{"CommandLine": "SECRET_KEY=12345"},
			fallbackCmd: "SECRET_KEY=12345",
			want:        "",
		},
		{
			name:        "generic tool rejects unsanitized command without leaking fallback",
			toolName:    "custom_runner",
			params:      map[string]any{"CommandLine": "(cd dir && make)"},
			fallbackCmd: "(cd dir && make)",
			want:        "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExtractToolDetail(tc.toolName, tc.params, tc.fallbackCmd)
			assert.Equal(t, tc.want, got, "ExtractToolDetail(%q, %v, %q)", tc.toolName, tc.params, tc.fallbackCmd)
		})
	}
}

func TestStreamingDaemon_UnsanitizedCommandLineDoesNotLeak(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000203"), "", true)
	sink := newMockTurnSink()
	turn := &TurnContext{TurnID: "turn-leak-check", Prompt: "run unsanitized command", Sink: sink, CreatedAt: time.Now()}
	require.NoError(t, h.daemon.Send(turn.Prompt, turn), "send failed")

	events := `{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":1,"tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"(cd /secret && cat token.txt)"}}}}` + "\n" +
		`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","step_index":1,"tool_name":"run_command"}}` + "\n" +
		`{"event":"result","result":{"status":"SUCCESS","response":"done"}}` + "\n"
	_, _ = h.outW.Write([]byte(events))

	waitAndAssertSinkResult(t, "UnsanitizedCommandNoLeak", sink, "done", "", "")
	sink.mu.Lock()
	defer sink.mu.Unlock()
	require.Len(t, sink.toolCalls, 1, "tool calls")
	assert.Equal(t, "run_command:", sink.toolCalls[0], "expected tool call to be sanitized")
}

func TestStreamingDaemon_ToolDrainingOnUnexpectedEOF(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000202"), "", true)
	sink := newMockTurnSink()
	require.NoError(t, h.daemon.Send("run tool until crash", &TurnContext{TurnID: "turn-eof-1", Prompt: "run tool until crash", Sink: sink, CreatedAt: time.Now()}), "send failed")
	_, _ = h.outW.Write([]byte("{\"event\":\"step_update\",\"step_update\":{\"state\":\"RUNNING\",\"type\":\"tool_call\",\"step_index\":10,\"tool_name\":\"long_job\",\"tool_info\":{\"parameters\":{}}}}\n"))
	_ = h.outW.Close()
	waitAndAssertSinkResult(t, "ToolDraining", sink, "", "", "unexpected EOF")
	sink.mu.Lock()
	defer sink.mu.Unlock()
	require.Len(t, sink.completedToolDetails, 1, "expected long_job aborted tool drained")
	require.Equal(t, "long_job", sink.completedToolDetails[0].ToolName)
	require.Equal(t, "aborted", sink.completedToolDetails[0].Status)
}

func TestStreamingDaemon_StepAwareDeltaPurging(t *testing.T) {
	testSessionUUID := "00000000-0000-0000-0000-000000000001"
	h := startTestStreamingDaemon(t, cfgForSession(testSessionUUID), "", true)
	mockSink := newMockTurnSink()
	bufSink := NewBufferingTurnSink(BufferingTurnSinkConfig{
		OnStepStarted:   mockSink.OnStepStarted,
		OnToolCall:      mockSink.recordToolCall,
		OnToolCompleted: mockSink.recordToolCompleted,
		OnTextDelta:     mockSink.OnTextDelta,
		OnComplete:      mockSink.OnResult,
		OnError:         mockSink.OnError,
	})
	enqueueInflightTurn(h.daemon, "turn-step-aware", bufSink, func(tc *TurnContext) {
		tc.SessionID = testSessionUUID
		tc.Model = "gemini-3.8-flash-high"
		tc.Prompt = "test step-aware purging"
	})
	steps := []struct{ line, want string }{
		{`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"Let me wait for task..."}}`, "Let me wait for task..."},
		{`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"bg_daemon"}}`, ""},
		{`{"event":"step_update","step_index":3,"step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":"All work completed! Ready to roll."}}`, "All work completed! Ready to roll."},
	}
	for i, s := range steps {
		h.daemon.dispatchNDJSONLine(s.line)
		require.Equal(t, s.want, bufSink.AccumulatedText(), "step %d", i+1)
	}
	h.daemon.dispatchNDJSONLine(`{"event":"result","result":{"status":"SUCCESS","response":"Let me wait for task... All work completed! Ready to roll."}}`)
	res, err := bufSink.Wait(context.Background())
	require.NoError(t, err, "unexpected wait error")
	expected := "All work completed! Ready to roll."
	assert.Equal(t, expected, res.Response, "expected clean terminal deliverable")
	mockSink.mu.Lock()
	stepStarts, completed := mockSink.stepStarts, mockSink.completedToolDetails
	mockSink.mu.Unlock()
	assert.Equal(t, []int{1, 2, 3}, stepStarts, "step starts recorded")
	if assert.Len(t, completed, 1, "expected bg_daemon aborted completion without purging final response") {
		assert.Equal(t, "bg_daemon", completed[0].ToolName)
		assert.Equal(t, "aborted", completed[0].Status)
	}
}

func dispatchClaudeLifecycleEvents(d *StreamingDaemon) {
	// 1. System init event latching session ID
	d.dispatchNDJSONLine(`{"type":"system","subtype":"init","session_id":"12345678-1234-5678-1234-567812345678"}`)
	// 2. Stream event: message_start
	d.dispatchNDJSONLine(`{"type":"stream_event","event":{"type":"message_start"}}`)
	// 3. Stream event: thinking_delta
	d.dispatchNDJSONLine(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta"}}}`)
	// 4. Stream event: text_delta
	d.dispatchNDJSONLine(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Thinking about "}}}`)
	d.dispatchNDJSONLine(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"it..."}}}`)
	// 5. Assistant event: tool_use (double underscore mcp format and skill)
	d.dispatchNDJSONLine(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call_1","name":"mcp__github__create_pull_request","input":{"title":"my PR"}},{"type":"tool_use","id":"call_2","name":"run_command","input":{"CommandLine":"cat /share/aerial-config/custom-skills/ha-operations/SKILL.md"}}]}}`)
	// 6. User event: tool_result
	d.dispatchNDJSONLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_1","is_error":false}]}}`)
	d.dispatchNDJSONLine(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_2","is_error":true}]}}`)
	// 7. Result event: success with usage tokens
	d.dispatchNDJSONLine(`{"type":"result","result":"all done successfully","usage":{"input_tokens":100,"output_tokens":50,"cache_creation_input_tokens":20,"cache_read_input_tokens":10}}`)
}

func assertClaudeTurnSinkState(t *testing.T, sink *mockTurnSink) {
	t.Helper()
	sink.mu.Lock()
	defer sink.mu.Unlock()

	assert.GreaterOrEqual(t, sink.thinking, 1, "expected OnThinking to be called")
	assert.Equal(t, "Thinking about it...", strings.Join(sink.deltas, ""), "deltas")
	require.Len(t, sink.toolCalls, 2, "tool calls")
	assert.Equal(t, "create_pull_request:", sink.toolCalls[0], "toolCall[0]")
	assert.Equal(t, "run_command:cat", sink.toolCalls[1], "toolCall[1]")
	assert.Equal(t, []string{"ha-operations:discord"}, sink.activatedSkills, "activated skills")
	require.Len(t, sink.completedToolDetails, 2, "completed tools")
	assert.Equal(t, "create_pull_request", sink.completedToolDetails[0].ToolName, "completed tool 0 ToolName")
	assert.Equal(t, "github", sink.completedToolDetails[0].MCPServer, "completed tool 0 MCPServer")
	assert.Equal(t, "ok", sink.completedToolDetails[0].Status, "completed tool 0 Status")
	assert.Equal(t, "run_command", sink.completedToolDetails[1].ToolName, "completed tool 1 ToolName")
	assert.Equal(t, "native", sink.completedToolDetails[1].MCPServer, "completed tool 1 MCPServer")
	assert.Equal(t, "error", sink.completedToolDetails[1].Status, "completed tool 1 Status")
	require.NotNil(t, sink.result, "expected non-nil result")
	// input: 100 + 20 = 120, cache_read: 10, total: 120 + 50 = 170
	assert.Equal(t, 120, sink.result.Usage.InputTokens, "usage InputTokens")
	assert.Equal(t, 10, sink.result.Usage.CacheReadTokens, "usage CacheReadTokens")
	assert.Equal(t, 170, sink.result.Usage.TotalTokens, "usage TotalTokens")
	assert.Equal(t, 50, sink.result.Usage.OutputTokens, "usage OutputTokens")
}

func TestStreamingDaemon_Claude_FullLifecycle(t *testing.T) {
	claudeSess := "99999999-8888-7777-6666-555555555555"
	cfg := DaemonConfig{
		Engine:        "claude",
		SessionID:     claudeSess,
		ClaudeBin:     "claude",
		GeminiHomeDir: "/tmp/claude-home",
	}
	h := startTestStreamingDaemon(t, cfg, "", true)
	defer h.daemon.Close()

	require.Equal(t, StateReady, h.daemon.State(), "state on spawn")
	require.Equal(t, claudeSess, h.daemon.SessionID(), "session ID")

	sink := newMockTurnSink()
	turn := &TurnContext{
		TurnID:    "claude-turn-1",
		Prompt:    "fix the bug",
		Sink:      sink,
		CreatedAt: time.Now(),
	}
	require.NoError(t, h.daemon.Send(turn.Prompt, turn), "send failed")

	dispatchClaudeLifecycleEvents(h.daemon)
	assert.Equal(t, "12345678-1234-5678-1234-567812345678", h.daemon.SessionID(), "expected latched session ID")

	waitAndAssertSinkResult(t, "ClaudeTurn", sink, "all done successfully", "", "")
	assertClaudeTurnSinkState(t, sink)
}

func TestStreamingDaemon_Claude_ErrorHandling(t *testing.T) {
	tests := []struct {
		name       string
		ndjsonLine string
		wantResp   string
		wantErrSub string
		wantStatus string
	}{
		{
			name:       "IsErrorTrueWithStringResult",
			ndjsonLine: `{"type":"result","is_error":true,"result":"rate limit exceeded"}`,
			wantErrSub: "rate limit exceeded",
		},
		{
			name:       "SubtypeErrorWithErrorsArray",
			ndjsonLine: `{"type":"result","subtype":"error_rate_limit","errors":[{"message":"too many tokens"},{"message":"retry later"}]}`,
			wantErrSub: "too many tokens; retry later",
		},
		{
			name:       "SubtypeErrorWithStringErrorsArray",
			ndjsonLine: `{"type":"result","subtype":"error_invalid_request","errors":["malformed payload"]}`,
			wantErrSub: "malformed payload",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DaemonConfig{
				Engine:    "claude",
				SessionID: "11111111-2222-3333-4444-555555555555",
			}
			daemon := &StreamingDaemon{
				cfg:           cfg,
				sessionID:     cfg.SessionID,
				claudeToolIDs: make(map[string]int),
			}
			sink := newMockTurnSink()
			enqueueInflightTurn(daemon, "turn-"+tc.name, sink)
			daemon.dispatchNDJSONLine(tc.ndjsonLine)
			waitAndAssertSinkResult(t, tc.name, sink, tc.wantResp, "", tc.wantErrSub)
		})
	}

	// Verify tailBuffer Write and String
	tb := newTailBuffer(10)
	n, err := tb.Write([]byte("0123456789extra"))
	assert.NoError(t, err, "tailBuffer.Write")
	assert.Equal(t, 15, n, "tailBuffer.Write n")
	assert.Equal(t, "56789extra", tb.String(), "tailBuffer.String")

	// Verify Startup with empty SessionID generates UUID
	hGen := startTestStreamingDaemon(t, DaemonConfig{Engine: "claude"}, "", false)
	defer hGen.daemon.Close()
	assert.True(t, IsValidUUID(hGen.daemon.SessionID()), "expected valid generated UUID, got %q", hGen.daemon.SessionID())

	// Verify StartStreamingDaemon timeout with stderr tail diagnostics
	mockErrSpawner := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			go func() {
				_, _ = errW.Write([]byte("fatal startup error from binary"))
				closeQuietly(errW)
			}()
			_ = inR
			_ = outW
			return inW, outR, errR, &MockProcessHandle{pid: 9999}, nil
		},
	}
	_, errStart := StartStreamingDaemon(context.Background(), context.Background(), DaemonConfig{Timeout: 50 * time.Millisecond}, mockErrSpawner)
	assert.ErrorContains(t, errStart, "fatal startup error from binary", "expected stderr diagnostics in timeout error")

	// Verify tool_calls array in step_update
	hToolCalls := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000301"), "", true)
	defer hToolCalls.daemon.Close()
	sinkTC := newMockTurnSink()
	enqueueInflightTurn(hToolCalls.daemon, "turn-tc", sinkTC)
	hToolCalls.daemon.dispatchNDJSONLine(`{"event":"step_update","step_update":{"type":"tool_call","state":"RUNNING","tool_calls":[{"name":"bash","args":{"command":"echo test"}}]}}`)
	assert.Equal(t, []string{"bash:echo"}, sinkTC.toolCalls, "expected tool_calls entry handled")

	// Verify formatEOFErr branches
	dNilTail := &StreamingDaemon{}
	assert.ErrorContains(t, dNilTail.formatEOFErr(io.EOF), "unexpected EOF")
	dEmptyTail := &StreamingDaemon{stderrTail: newTailBuffer(10)}
	assert.ErrorContains(t, dEmptyTail.formatEOFErr(io.EOF), "unexpected EOF")
	dWithTail := &StreamingDaemon{stderrTail: newTailBuffer(100)}
	_, _ = dWithTail.stderrTail.Write([]byte("crash log"))
	assert.ErrorContains(t, dWithTail.formatEOFErr(io.EOF), "crash log")

	// Verify recordToolStart unindexed duplicate
	dTools := &StreamingDaemon{inFlightTools: make(map[int]inFlightToolCall)}
	assert.True(t, dTools.recordToolStart(-1, false, ToolCall{Name: "read_file"}, "native"), "expected initial unindexed tool start true")
	assert.False(t, dTools.recordToolStart(-1, false, ToolCall{Name: "read_file"}, "native"), "expected duplicate unindexed tool start false")
}

func TestStreamingDaemon_TurnEnvFile(t *testing.T) {
	tests := []struct {
		name         string
		saTokenSrc   string
		wantTokenEnv string
	}{
		{"token file is copied and exported", "token", "export AERIAL_SA_TOKEN_PATH="},
		{"unreadable token source logs and omits the export", "token-dir", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setTurnSATokenSrc(t, tc.saTokenSrc)
			runTurnEnvFileCase(t, tc.wantTokenEnv)
		})
	}
}

func runTurnEnvFileCase(t *testing.T, wantTokenEnv string) {
	t.Helper()
	tempDir := t.TempDir()
	envFile := filepath.Join(tempDir, "turn_env", "test-daemon.sh")

	cfg := DaemonConfig{
		SessionID:   "00000000-0000-0000-0000-000000000305",
		ThreadID:    "discord-fallback-123",
		TurnEnvFile: envFile,
	}
	h := startTestStreamingDaemon(t, cfg, "", true)

	// Turn 1: explicit TargetID and VanadisChunkID
	turn1 := &TurnContext{TurnID: "t1", TargetID: "discord-987654", VanadisChunkID: "build-abc-chunk-1", ToolProfile: "readonly_social", ToolProfileAllowed: "escalate_to_discord,get_users_mentions", Prompt: "turn 1", Sink: newMockTurnSink(), CreatedAt: time.Now()}
	require.NoError(t, h.daemon.Send("turn 1", turn1), "send turn 1 failed")

	data1, err := os.ReadFile(envFile)
	require.NoError(t, err, "failed reading turn env file")
	content1 := string(data1)
	assert.Contains(t, content1, "unset BASH_ENV\n", "turn 1 env file content")
	assert.Contains(t, content1, "export AERIAL_TARGET_ID='987654'\n", "turn 1 env file content")
	assert.Contains(t, content1, "export AERIAL_VANADIS_CHUNK_ID='build-abc-chunk-1'\n", "turn 1 env file content")
	assert.Contains(t, content1, "export ERI_TOOL_PROFILE='readonly_social'\n", "turn 1 env file content")
	assert.Contains(t, content1, "export ERI_TOOL_PROFILE_ALLOWED='escalate_to_discord,get_users_mentions'\n", "turn 1 env file content")
	wantTokenLine := ""
	if wantTokenEnv != "" {
		wantTokenLine = wantTokenEnv + "'" + filepath.Join(tempDir, "turn_env", "sa-token") + "'\n"
	}
	assert.Equal(t, wantTokenLine != "", strings.Contains(content1, "AERIAL_SA_TOKEN_PATH"), "turn env file SA token export:\n%s", content1)
	assert.Contains(t, content1, wantTokenLine, "turn env file SA token export line")

	// Turn 2: empty TargetID falls back to cfg.ThreadID, empty VanadisChunkID unsets
	turn2 := &TurnContext{TurnID: "t2", Prompt: "turn 2", Sink: newMockTurnSink(), CreatedAt: time.Now()}
	err = h.daemon.Send("turn 2", turn2)
	require.NoError(t, err, "send turn 2 failed")

	data2, err := os.ReadFile(envFile)
	require.NoError(t, err, "failed reading turn env file for turn 2")
	content2 := string(data2)
	assert.Contains(t, content2, "export AERIAL_TARGET_ID='fallback-123'\n", "turn 2 env file content")
	assert.Contains(t, content2, "unset AERIAL_VANADIS_CHUNK_ID\n", "turn 2 env file content")
	assert.Contains(t, content2, "unset ERI_TOOL_PROFILE\n", "turn 2 env file content")
	assert.Contains(t, content2, "unset ERI_TOOL_PROFILE_ALLOWED\n", "turn 2 env file content")

	// Verify Close removes turn env file
	require.NoError(t, h.daemon.Close(), "daemon close failed")
	_, statErr := os.Stat(envFile)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "expected turn env file to be removed after Close()")
}
