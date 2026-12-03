package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runMockCodexHandshakeServer(inR io.Reader, outW io.WriteCloser, replies []string, onTurnStart chan<- []byte) {
	defer closeQuietly(outW)
	scanner := bufio.NewScanner(inR)
	replyIdx := 0
	for scanner.Scan() {
		line := scanner.Text()
		var req codexRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.Method == "initialized" {
			continue
		}
		if req.Method == "turn/start" && onTurnStart != nil {
			onTurnStart <- []byte(line)
		}
		if replyIdx < len(replies) {
			rep := replies[replyIdx]
			replyIdx++
			if rep == "CLOSE" {
				_ = outW.Close()
				return
			}
			_, _ = outW.Write([]byte(rep))
		}
	}
}

func TestStreamingDaemon_Codex_Handshake(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		cfg           DaemonConfig
		mockReplies   []string
		wantErrSub    string
		wantSessionID string
	}{
		{
			name: "start new thread",
			cfg:  DaemonConfig{Engine: "codex", Timeout: 2 * time.Second},
			mockReplies: []string{
				`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n",
				`{"jsonrpc":"2.0","id":3,"result":{"thread":{"id":"th_started_123"}}}` + "\n",
			},
			wantSessionID: "th_started_123",
		},
		{
			name: "resume existing thread",
			cfg:  DaemonConfig{Engine: "codex", SessionID: "th_existing_456", ResumeSession: true, Timeout: 2 * time.Second},
			mockReplies: []string{
				`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n",
				`{"jsonrpc":"2.0","id":2,"result":{"thread":{"id":"th_existing_456"}}}` + "\n",
			},
			wantSessionID: "th_existing_456",
		},
		{
			name: "resume error falls back to start",
			cfg:  DaemonConfig{Engine: "codex", SessionID: "th_stale", ResumeSession: true, Timeout: 2 * time.Second},
			mockReplies: []string{
				`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n",
				`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"thread not found"}}` + "\n",
				`{"jsonrpc":"2.0","id":3,"result":{"thread":{"id":"th_fallback_789"}}}` + "\n",
			},
			wantSessionID: "th_fallback_789",
		},
		{
			name: "initialize error",
			cfg:  DaemonConfig{Engine: "codex", Timeout: 2 * time.Second},
			mockReplies: []string{
				`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"unauthorized client"}}` + "\n",
			},
			wantErrSub: "unauthorized client",
		},
		{
			name: "thread start error",
			cfg:  DaemonConfig{Engine: "codex", Timeout: 2 * time.Second},
			mockReplies: []string{
				`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n",
				`{"jsonrpc":"2.0","id":3,"error":{"code":-32000,"message":"sandbox failed"}}` + "\n",
			},
			wantErrSub: "sandbox failed",
		},
		{
			name:        "handshake timeout",
			cfg:         DaemonConfig{Engine: "codex", Timeout: 50 * time.Millisecond},
			mockReplies: nil,
			wantErrSub:  "timed out waiting for init event",
		},
		{
			name:        "stdout closed immediately",
			cfg:         DaemonConfig{Engine: "codex", Timeout: 2 * time.Second},
			mockReplies: []string{"CLOSE"},
			wantErrSub:  "daemon stdout closed before init event",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertHandshakeReplySession(t, tc.cfg, tc.mockReplies, tc.wantErrSub, tc.wantSessionID)
		})
	}
}

func assertHandshakeReplySession(t *testing.T, cfg DaemonConfig, mockReplies []string, wantErrSub, wantSessionID string) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	defer closeAll(inR, inW, outR, outW, errR, errW)

	switch {
	case len(mockReplies) > 0 && mockReplies[0] == "CLOSE":
		go func() {
			if _, err := io.Copy(io.Discard, inR); err != nil {
				return
			}
		}()
		closeQuietly(outW)
	case mockReplies != nil:
		go runMockCodexHandshakeServer(inR, outW, mockReplies, nil)
	default:
		go func() {
			if _, err := io.Copy(io.Discard, inR); err != nil {
				return
			}
		}()
	}

	handle := &MockProcessHandle{pid: 888}
	mock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return inW, outR, errR, handle, nil
		},
	}

	daemon, err := StartStreamingDaemon(context.Background(), context.Background(), cfg, mock)
	if wantErrSub != "" {
		require.ErrorContains(t, err, wantErrSub)
		return
	}
	require.NoError(t, err, "unexpected StartStreamingDaemon error")
	defer daemon.Close()

	assert.Equal(t, StateReady, daemon.State(), "expected StateReady")
	assert.Equal(t, wantSessionID, daemon.SessionID(), "SessionID")
}

func TestStreamingDaemon_Codex_FullLifecycle(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	defer closeAll(inR, inW, outR, outW, errR, errW)

	mockReplies := []string{
		`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n",
		`{"jsonrpc":"2.0","id":3,"result":{"thread":{"id":"th_codex_life_1"}}}` + "\n",
	}
	readTurnStart := make(chan []byte, 1)
	go runMockCodexHandshakeServer(inR, outW, mockReplies, readTurnStart)

	handle := &MockProcessHandle{pid: 999}
	mock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return inW, outR, errR, handle, nil
		},
	}

	cfg := DaemonConfig{
		Engine:    "codex",
		Model:     "gpt-5-high",
		Effort:    "low",
		SessionID: "th_codex_life_1",
	}
	daemon, err := StartStreamingDaemon(context.Background(), context.Background(), cfg, mock)
	require.NoError(t, err, "StartStreamingDaemon failed")
	defer daemon.Close()

	sink := newMockTurnSink()
	turn := &TurnContext{
		TurnID:    "turn-codex-1",
		Prompt:    "hello codex",
		Sink:      sink,
		CreatedAt: time.Now(),
	}

	require.NoError(t, daemon.Send(turn.Prompt, turn), "Send failed")

	var rawSent []byte
	select {
	case rawSent = <-readTurnStart:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out reading turn/start from stdin")
	}

	var sentReq codexRPCRequest
	require.NoError(t, json.Unmarshal(rawSent, &sentReq), "failed unmarshaling sent turn/start")
	assert.Equal(t, "turn/start", sentReq.Method, "expected method turn/start")
	paramsMap, ok := sentReq.Params.(map[string]any)
	require.True(t, ok, "expected map params, got %T", sentReq.Params)
	assert.Equal(t, "gpt-5", paramsMap["model"], "expected model gpt-5")
	assert.Equal(t, "high", paramsMap["effort"], "expected effort high")

	streamEvents := []string{
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"item-mcp-1","type":"mcpToolCall","server":"docket","tool":"mcp_docket_create","arguments":{"title":"fix bug"}}}}`,
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"item-cmd-1","type":"commandExecution","command":"git status"}}}`,
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"item-file-1","type":"fileChange","path":"/path/to/main.go"}}}`,
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"item-web-1","type":"webSearch","query":"aerial project"}}}`,
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"item-collab-1","type":"collabAgentToolCall","agent":"researcher"}}}`,
		`{"jsonrpc":"2.0","method":"item/reasoning/textDelta","params":{"itemId":"reason-1","delta":"thinking step 1"}}`,
		`{"jsonrpc":"2.0","method":"item/reasoning/textDelta","params":{"itemId":"reason-1","delta":"thinking step 2"}}`,
		`{"jsonrpc":"2.0","method":"item/reasoning/summaryTextDelta","params":{"itemId":"reason-2","delta":"summary step 1"}}`,
		`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"Here is the result"}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-mcp-1","type":"mcpToolCall","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-cmd-1","type":"commandExecution","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-file-1","type":"fileChange","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-web-1","type":"webSearch","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-collab-1","type":"collabAgentToolCall","status":"completed"}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-msg-1","type":"agentMessage","text":"Here is the full completed result."}}}`,
		`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":120,"cachedInputTokens":20,"outputTokens":60,"reasoningOutputTokens":15,"totalTokens":180}}}}`,
		`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
	}

	for _, ev := range streamEvents {
		daemon.dispatchNDJSONLine(ev)
	}

	verifyCodexLifecycleSink(t, sink)
}

func verifyCodexLifecycleSink(t *testing.T, sink *mockTurnSink) {
	t.Helper()
	waitAndAssertSinkResult(t, "CodexFullLifecycle", sink, "Here is the full completed result.", "", "")

	sink.mu.Lock()
	defer sink.mu.Unlock()

	assert.Equal(t, 2, sink.thinking, "expected 2 thinking notifications (one per reasoning item ID)")
	assert.Equal(t, []string{"Here is the result"}, sink.deltas, "unexpected deltas")
	assert.Len(t, sink.toolCalls, 5, "expected 5 tool calls")
	assert.Len(t, sink.completedTools, 5, "expected 5 completed tools")

	assert.Equal(t, 100, sink.result.Usage.InputTokens, "usage InputTokens")
	assert.Equal(t, 20, sink.result.Usage.CacheReadTokens, "usage CacheReadTokens")
	assert.Equal(t, 60, sink.result.Usage.OutputTokens, "usage OutputTokens")
	assert.Equal(t, 15, sink.result.Usage.ThinkingTokens, "usage ThinkingTokens")
	assert.Equal(t, 180, sink.result.Usage.TotalTokens, "usage TotalTokens")
}

type daemonErrorTestCase struct {
	name       string
	ndjsonLine string
	wantErrSub string
}

func runDaemonErrorTests(t *testing.T, engine string, tests []daemonErrorTestCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertDaemonErrorResponse(t, engine, tc.name, tc.ndjsonLine, tc.wantErrSub)
		})
	}
}

func TestStreamingDaemon_Codex_ErrorHandling(t *testing.T) {
	t.Parallel()

	runDaemonErrorTests(t, "codex", []daemonErrorTestCase{
		{
			name:       "turn failed with error message",
			ndjsonLine: `{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"rate limit reached"}}}}`,
			wantErrSub: "rate limit reached",
		},
		{
			name:       "turn aborted",
			ndjsonLine: `{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"aborted"}}}`,
			wantErrSub: "turn aborted",
		},
		{
			name:       "turn error status without error message",
			ndjsonLine: `{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"error"}}}`,
			wantErrSub: "turn error",
		},
		{
			name:       "rpc error response",
			ndjsonLine: `{"jsonrpc":"2.0","id":4,"error":{"message":"internal error in codex engine"}}`,
			wantErrSub: "internal error in codex engine",
		},
	})
}

func assertDaemonErrorResponse(t *testing.T, engine, name, line, wantErrSub string) {
	t.Helper()
	daemon := &StreamingDaemon{
		cfg:           DaemonConfig{Engine: engine},
		claudeToolIDs: make(map[string]int),
	}
	sink := newMockTurnSink()
	enqueueInflightTurn(daemon, "turn-"+name, sink)
	daemon.dispatchNDJSONLine(line)
	waitAndAssertSinkResult(t, name, sink, "", "", wantErrSub)
}

func TestCodexProtocol_Helpers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"thread object with id", `{"thread":{"id":"th_1"}}`, "th_1"},
		{"threadId field", `{"threadId":"th_2"}`, "th_2"},
		{"id field", `{"id":"th_3"}`, "th_3"},
		{"empty string", ``, ""},
		{"invalid json", `{bad json`, ""},
		{"no id field", `{"other":"val"}`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, extractThreadID(json.RawMessage(tc.raw)), "extractThreadID(%q)", tc.raw)
		})
	}

	// Empty model and effort
	bEmpty, err := marshalCodexTurnStart("th_1", "hello", "", "")
	require.NoError(t, err, "marshalCodexTurnStart empty failed")
	assert.NotContains(t, string(bEmpty), `"model"`, "expected model omitted when empty")
	assert.NotContains(t, string(bEmpty), `"effort"`, "expected effort omitted when empty")
}

func TestCodexProtocol_ExtractAgentMessageText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		item map[string]any
		want string
	}{
		{name: "text string takes precedence", item: map[string]any{"text": "direct reply", "content": []any{"ignored"}}, want: "direct reply"},
		{name: "content slice of strings", item: map[string]any{"content": []any{"part 1 ", "part 2"}}, want: "part 1 part 2"},
		{
			name: "content slice of map blocks with text or content",
			item: map[string]any{"content": []any{map[string]any{"text": "block 1\n"}, map[string]any{"content": "block 2"}}},
			want: "block 1\nblock 2",
		},
		{name: "non-slice content", item: map[string]any{"content": "not-a-slice"}, want: ""},
		{name: "empty item", item: map[string]any{}, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, extractCodexAgentMessageText(tc.item), "extractCodexAgentMessageText()")
		})
	}
}

func TestCodexProtocol_IsChildCodexThread(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		params       map[string]any
		rootThreadID string
		want         bool
	}{
		{
			name:         "empty root thread id returns false",
			params:       map[string]any{"threadId": "child_123"},
			rootThreadID: "",
			want:         false,
		},
		{name: "nil params returns false", params: nil, rootThreadID: "root_123", want: false},
		{
			name:         "matching root thread id returns false",
			params:       map[string]any{"threadId": "root_123"},
			rootThreadID: "root_123",
			want:         false,
		},
		{
			name:         "top-level threadId mismatch returns true",
			params:       map[string]any{"threadId": "child_456"},
			rootThreadID: "root_123",
			want:         true,
		},
		{
			name:         "top-level snake_case thread_id mismatch returns true",
			params:       map[string]any{"thread_id": "child_456"},
			rootThreadID: "root_123",
			want:         true,
		},
		{
			name: "nested turn threadId mismatch returns true",
			params: map[string]any{
				"turn": map[string]any{"threadId": "child_turn_789"},
			},
			rootThreadID: "root_123",
			want:         true,
		},
		{
			name: "nested item thread_id mismatch returns true",
			params: map[string]any{
				"item": map[string]any{"thread_id": "child_item_999"},
			},
			rootThreadID: "root_123",
			want:         true,
		},
		{name: "no threadId in params returns false", params: map[string]any{"other": "value"}, rootThreadID: "root_123", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isChildCodexThread(tc.params, tc.rootThreadID), "isChildCodexThread(%v, %q)", tc.params, tc.rootThreadID)
		})
	}
}

func TestCodexProtocol_DispatchStreamEvents(t *testing.T) {
	t.Parallel()

	daemon := &StreamingDaemon{
		cfg: DaemonConfig{
			Engine: "codex",
			Model:  "gpt-5",
			Effort: "medium",
		},
		claudeToolIDs: make(map[string]int),
		stderrTail:    newTailBuffer(4096),
	}
	daemon.sessionID = "root-thread-1"

	daemon.dispatchCodexJSONRPCLine("")
	daemon.dispatchCodexJSONRPCLine("not-json")
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"unknown/method"}`)

	sink := newMockTurnSink()
	turn := enqueueInflightTurn(daemon, "turn-branches", sink)

	// Child subagent events carrying a different threadId must be ignored and not pollute deltas or thinking
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"child-thread-2","delta":"child message delta"}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/reasoning/textDelta","params":{"threadId":"child-thread-2","itemId":"r-child"}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"child-thread-2","turn":{"status":"completed"}}}`)

	sink.mu.Lock()
	assert.Empty(t, sink.deltas, "expected 0 deltas after child event")
	assert.Zero(t, sink.thinking, "expected 0 thinking after child reasoning delta")
	assert.Nil(t, sink.result, "expected nil result after child turn/completed")
	sink.mu.Unlock()

	// Map-form text delta for root thread
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"root-thread-1","delta":{"text":"streamed map text"}}}`)
	sink.mu.Lock()
	deltas := append([]string{}, sink.deltas...)
	sink.mu.Unlock()
	if assert.NotEmpty(t, deltas, "expected streamed map text in sink.deltas") {
		assert.Equal(t, "streamed map text", deltas[len(deltas)-1], "sink.deltas = %v", deltas)
	}

	// String-form text delta
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"plain delta string"}}`)
	sink.mu.Lock()
	deltas = append([]string{}, sink.deltas...)
	sink.mu.Unlock()
	if assert.NotEmpty(t, deltas, "expected plain delta string in sink.deltas") {
		assert.Equal(t, "plain delta string", deltas[len(deltas)-1], "sink.deltas = %v", deltas)
	}

	// Reasoning delta
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/reasoning/textDelta","params":{"itemId":"r-new"}}`)
	sink.mu.Lock()
	thinkingCount := sink.thinking
	sink.mu.Unlock()
	assert.NotZero(t, thinkingCount, "expected thinking count to increase")

	// First model call token usage
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":50.0,"cachedInputTokens":10.0,"outputTokens":20.0,"totalTokens":0.0}}}}`)

	daemon.inflightMu.Lock()
	usage := turn.streamUsage["codex-turn"]
	daemon.inflightMu.Unlock()
	assert.Equal(t, 70, usage.TotalTokens, "expected fallback total tokens 70")

	// Subagent child thread token usage: MUST be accumulated into turn.streamUsage["codex-turn"]
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"threadId":"child-thread-2","tokenUsage":{"last":{"inputTokens":10,"cachedInputTokens":2,"outputTokens":5,"reasoningOutputTokens":3,"totalTokens":15}}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"tokenUsage":{}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"thread/tokenUsage/updated"}`)

	daemon.inflightMu.Lock()
	usage = turn.streamUsage["codex-turn"]
	daemon.inflightMu.Unlock()
	assert.Equal(t, 85, usage.TotalTokens, "expected accumulated total tokens")
	assert.Equal(t, 3, usage.ThinkingTokens, "expected accumulated thinking tokens")

	// Commentary message: must NOT latch codexResponseText
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"type":"agentMessage","phase":"commentary","text":"commentary preamble"}}}`)
	daemon.inflightMu.Lock()
	latchedText := turn.codexResponseText
	daemon.inflightMu.Unlock()
	assert.Empty(t, latchedText, "expected empty codexResponseText after commentary message")

	// Pre-tool message latch followed by tool item start: tool start MUST clear codexResponseText
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"type":"agentMessage","text":"pre-tool message"}}}`)
	daemon.inflightMu.Lock()
	assert.Equal(t, "pre-tool message", turn.codexResponseText, "expected pre-tool message latched")
	daemon.inflightMu.Unlock()

	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"tool-pre-clear","type":"mcpToolCall","tool":"test_tool"}}}`)
	daemon.inflightMu.Lock()
	assert.Empty(t, turn.codexResponseText, "expected codexResponseText cleared on tool start")
	daemon.inflightMu.Unlock()

	// Child item/completed: must NOT latch codexResponseText
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"child-thread-2","item":{"type":"agentMessage","text":"child message text"}}}`)
	daemon.inflightMu.Lock()
	assert.Empty(t, turn.codexResponseText, "expected codexResponseText untouched by child item/completed")
	daemon.inflightMu.Unlock()

	// Completed root agent message and turn completion
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"type":"agentMessage","text":"final answer text"}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`)
	sink.mu.Lock()
	res := sink.result
	sink.mu.Unlock()
	if assert.NotNil(t, res, "expected completed turn result") {
		assert.Equal(t, "final answer text", res.Response, "completed turn result response")
	}
}

func TestCodexProtocol_CommentaryBufferingTurnSink(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		wrapLease      bool
		events         []string
		wantResponse   string
		wantHookDeltas int
	}{
		{
			name:      "commentary-only deltas purged on commentary item completion through tracing and lease wrappers",
			wrapLease: true,
			events: []string{
				`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"msg-c1","type":"agentMessage"}}}`,
				`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"itemId":"msg-c1","delta":"Let me inspect the files first."}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"msg-c1","type":"agentMessage","phase":"commentary","text":"Let me inspect the files first."}}}`,
				`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
			},
			wantResponse:   "",
			wantHookDeltas: 1,
		},
		{
			name:      "commentary-only with phase on item started suppresses deltas and returns empty via lease wrapper",
			wrapLease: true,
			events: []string{
				`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"msg-c2","type":"agentMessage","phase":"commentary"}}}`,
				`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"itemId":"msg-c2","delta":"Spawning subagent now."}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"msg-c2","type":"agentMessage","phase":"commentary","text":"Spawning subagent now."}}}`,
				`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
			},
			wantResponse:   "",
			wantHookDeltas: 0,
		},
		{
			name:      "commentary deltas followed by final answer deltas preserves only final answer",
			wrapLease: true,
			events: []string{
				`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"itemId":"msg-c3","delta":"Commentary preamble. "}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"msg-c3","type":"agentMessage","phase":"commentary","text":"Commentary preamble. "}}}`,
				`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"msg-f3","type":"agentMessage","phase":"final_answer"}}}`,
				`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"itemId":"msg-f3","delta":"Clean final answer."}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"msg-f3","type":"agentMessage","phase":"final_answer","text":"Clean final answer."}}}`,
				`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
			},
			wantResponse:   "Clean final answer.",
			wantHookDeltas: 2,
		},
		{
			name:      "commentary and tool call followed by non-delta final item completion preserves final answer",
			wrapLease: true,
			events: []string{
				`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"Pre-tool delta"}}`,
				`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"tool-c4","type":"commandExecution","command":"ls"}}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"tool-c4","type":"commandExecution","status":"completed"}}}`,
				`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"msg-f4","type":"agentMessage","text":"Completed final text."}}}`,
				`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
			},
			wantResponse:   "Completed final text.",
			wantHookDeltas: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			daemon := &StreamingDaemon{
				cfg:           DaemonConfig{Engine: "codex"},
				claudeToolIDs: make(map[string]int),
				stderrTail:    newTailBuffer(4096),
			}
			daemon.sessionID = "root-thread-1"

			var hookDeltas int
			innerBuf := NewBufferingTurnSink(BufferingTurnSinkConfig{
				OnTextDelta: func(_ string) { hookDeltas++ },
			})
			var activeSink TurnSink = innerBuf
			var leaseBuf *BufferingTurnSink
			if tc.wrapLease {
				leaseBuf = NewBufferingTurnSink(BufferingTurnSinkConfig{})
				tracingSink := NewTracingTurnSink(context.Background(), innerBuf)
				activeSink = &leaseTurnSinkWrapper{inner: tracingSink, buf: leaseBuf}
			}

			enqueueInflightTurn(daemon, "turn-"+tc.name, activeSink)
			for _, ev := range tc.events {
				daemon.dispatchCodexJSONRPCLine(ev)
			}

			res, err := innerBuf.Wait(context.Background())
			require.NoError(t, err, "unexpected inner sink error")
			if assert.NotNil(t, res, "innerBuf response") {
				assert.Equal(t, tc.wantResponse, res.Response, "innerBuf response")
			}
			if leaseBuf != nil {
				leaseRes, leaseErr := leaseBuf.Wait(context.Background())
				require.NoError(t, leaseErr, "unexpected lease sink error")
				if assert.NotNil(t, leaseRes, "leaseBuf response") {
					assert.Equal(t, tc.wantResponse, leaseRes.Response, "leaseBuf response")
				}
			}
			assert.Equal(t, tc.wantHookDeltas, hookDeltas, "hookDeltas")
		})
	}
}

func TestCodexProtocol_DispatchStreamToolEvents(t *testing.T) {
	t.Parallel()

	daemon := &StreamingDaemon{
		cfg: DaemonConfig{
			Engine: "codex",
		},
		claudeToolIDs: make(map[string]int),
	}
	daemon.sessionID = "root-thread-1"

	sink := newMockTurnSink()
	enqueueInflightTurn(daemon, "turn-tools", sink)

	// Child thread tool event: must be ignored and not record tool start
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"child-thread-2","item":{"id":"child-tool-1","type":"mcpToolCall","server":"docket","tool":"mcp_tool"}}}`)
	sink.mu.Lock()
	assert.Empty(t, sink.calls, "expected 0 calls after child tool start")
	sink.mu.Unlock()

	// Tool call starts
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"tool-1","type":"mcpToolCall","server":"docket","tool":"mcp_tool"}}}`)

	// A non-tool reasoning item completes while tool-1 is in flight: must NOT complete tool-1
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"reason-1","type":"reasoning"}}}`)
	sink.mu.Lock()
	completedBefore := len(sink.completedTools)
	sink.mu.Unlock()
	assert.Zero(t, completedBefore, "expected 0 completed tools after reasoning completion")

	// Child thread item completed: must NOT complete tool-1
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"child-thread-2","item":{"id":"tool-1","type":"mcpToolCall","is_error":true}}}`)
	sink.mu.Lock()
	completedChild := len(sink.completedTools)
	sink.mu.Unlock()
	assert.Zero(t, completedChild, "expected 0 completed tools after child tool complete")

	// Tool-1 completes with is_error: true
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"tool-1","type":"mcpToolCall","is_error":true}}}`)
	sink.mu.Lock()
	completedAfter := len(sink.completedTools)
	var completedInfo string
	if completedAfter > 0 {
		completedInfo = sink.completedTools[0]
	}
	sink.mu.Unlock()
	assert.Equal(t, 1, completedAfter, "expected 1 completed tool with error status")
	assert.Contains(t, completedInfo, ":error", "expected completed tool with error status")

	// Command execution tool completes with status: failed
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"cmd-1","type":"commandExecution","command":"ls"}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"cmd-1","type":"commandExecution","status":"failed"}}}`)
	sink.mu.Lock()
	var foundFailedCmd bool
	for _, comp := range sink.completedTools {
		if strings.Contains(comp, "bash") && strings.Contains(comp, ":error") {
			foundFailedCmd = true
			break
		}
	}
	sink.mu.Unlock()
	assert.True(t, foundFailedCmd, "expected failed bash tool in completedTools: %v", sink.completedTools)
}

func TestCodexProtocol_DispatchStreamToolVarieties(t *testing.T) {
	t.Parallel()

	daemon := &StreamingDaemon{
		cfg: DaemonConfig{
			Engine: "codex",
		},
		claudeToolIDs: make(map[string]int),
	}

	sink := newMockTurnSink()
	enqueueInflightTurn(daemon, "turn-varieties", sink)

	// Tool item starts for fileChange, webSearch, and collabAgentToolCall
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"edit-1","type":"fileChange","path":"/path/to/file.go"}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"search-1","type":"webSearch","query":"test query"}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"subagent-1","type":"collabAgentToolCall","agent":"reviewer"}}}`)

	// MCP tool with string arguments (both valid JSON and raw string fallback)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"tool-json-str","type":"mcpToolCall","tool":"mcp_tool","arguments":"{\"query\":\"hello\"}"}}}`)
	daemon.dispatchCodexJSONRPCLine(`{"jsonrpc":"2.0","method":"item/started","params":{"item":{"id":"tool-raw-str","type":"mcpToolCall","tool":"mcp_tool","arguments":"not-json"}}}`)

	sink.mu.Lock()
	callsByID := make(map[string]ToolCall)
	for _, call := range sink.calls {
		callsByID[call.ID] = call
	}
	sink.mu.Unlock()

	for id, wantName := range map[string]string{
		"edit-1":        "edit",
		"search-1":      "search_web",
		"subagent-1":    canonicalToolSubagent,
		"tool-json-str": "mcp_tool",
		"tool-raw-str":  "mcp_tool",
	} {
		if assert.Contains(t, callsByID, id, "expected %s tool call", id) {
			assert.Equal(t, wantName, callsByID[id].Name, "tool call %s name", id)
		}
	}
}

func TestCodexProtocol_TurnOutcomeAndErrors(t *testing.T) {
	t.Parallel()

	status, errStr := parseCodexTurnOutcome(nil)
	assert.Equal(t, statusUpperDone, status, "nil outcome status")
	assert.Empty(t, errStr, "nil outcome error")
	status, errStr = parseCodexTurnOutcome(map[string]any{"status": "custom_fail"})
	assert.Equal(t, statusUpperDone, status, "expected non-error status to remain done")
	assert.Empty(t, errStr, "expected non-error status to have empty error")
	status, errStr = parseCodexTurnOutcome(map[string]any{"error": "direct error"})
	assert.Equal(t, statusUpperError, status, "expected direct error status")
	assert.Equal(t, "direct error", errStr, "expected direct error")

	daemon := &StreamingDaemon{
		cfg:        DaemonConfig{Engine: "codex"},
		stderrTail: newTailBuffer(4096),
	}
	daemon.stderrTail.Write([]byte("some error log"))
	assert.Contains(t, daemon.appendStderrTail("failed"), "some error log", "appendStderrTail missing log tail")
}

func TestCodexProtocol_HandshakeAndResume(t *testing.T) {
	t.Parallel()

	daemonNoResume := &StreamingDaemon{
		cfg: DaemonConfig{Engine: "codex", ResumeSession: false},
	}
	id, err := daemonNoResume.tryResumeCodexThread(context.Background(), nil, time.Now())
	assert.NoError(t, err, "expected resume without error")
	assert.Empty(t, id, "expected empty resume")
	daemonNoID := &StreamingDaemon{
		cfg: DaemonConfig{Engine: "codex", ResumeSession: true, SessionID: ""},
	}
	id, err = daemonNoID.tryResumeCodexThread(context.Background(), nil, time.Now())
	assert.NoError(t, err, "expected resume without error")
	assert.Empty(t, id, "expected empty resume")

	daemonWithTail := &StreamingDaemon{
		stderrTail: newTailBuffer(1024),
	}
	daemonWithTail.stderrTail.Write([]byte("fatal crash in codex"))
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelErr := daemonWithTail.handleHandshakeReadErr(cancelCtx, cancelCtx.Err())
	assert.ErrorContains(t, cancelErr, "cancelled")
	timeoutErr := daemonWithTail.handleHandshakeReadErr(context.Background(), errors.New("timeout"))
	assert.ErrorContains(t, timeoutErr, "fatal crash in codex", "expected stderr tail in timeout error")
	readErr := daemonWithTail.handleHandshakeReadErr(context.Background(), io.EOF)
	assert.ErrorContains(t, readErr, "fatal crash in codex", "expected stderr tail in read error")
}

func TestCodexProtocol_ToolItemTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		itemType string
		want     bool
	}{
		{codexToolCollabAgent, true},
		{codexToolCommandExecution, true},
		{codexToolFileChange, true},
		{codexToolWebSearch, true},
		{codexToolMCP, true},
		{"unrelated", false},
	}
	for _, tc := range tests {
		t.Run(tc.itemType, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isCodexToolItemType(tc.itemType), "isCodexToolItemType(%q)", tc.itemType)
		})
	}
}
