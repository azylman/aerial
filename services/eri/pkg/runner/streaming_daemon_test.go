package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockCompletedTool struct {
	ToolName, MCPServer, Status string
	Duration                    time.Duration
}

type mockTurnSink struct {
	mu                   sync.Mutex
	started              bool
	thinking             int
	stepStarts           []int
	toolCalls            []string
	calls                []ToolCall
	completions          []ToolCall
	completedTools       []string
	completedToolDetails []mockCompletedTool
	activatedSkills      []string
	deltas               []string
	result               *TurnResult
	err                  error
	done                 chan struct{}
}

func newMockTurnSink() *mockTurnSink { return &mockTurnSink{done: make(chan struct{})} }

func (s *mockTurnSink) notifyDone() {
	if s.done != nil {
		select {
		case <-s.done:
		default:
			close(s.done)
		}
	}
}

func (s *mockTurnSink) OnTurnStarted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = true
}

func (s *mockTurnSink) OnThinking() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.thinking++
}

func (s *mockTurnSink) OnStepStarted(idx int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stepStarts = append(s.stepStarts, idx)
}

func (s *mockTurnSink) OnToolCall(call ToolCall) {
	s.recordToolCall(call.Name, call.Command)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
}

func (s *mockTurnSink) recordToolCall(tool, cmd string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.toolCalls = append(s.toolCalls, tool+":"+cmd)
}

func (s *mockTurnSink) OnToolCompleted(call ToolCall, srv string, d time.Duration, st string) {
	s.recordToolCompleted(call.Name, srv, d, st)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completions = append(s.completions, call)
}

func (s *mockTurnSink) recordToolCompleted(tool, srv string, d time.Duration, st string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completedTools = append(s.completedTools, tool+":"+srv+":"+st)
	s.completedToolDetails = append(s.completedToolDetails, mockCompletedTool{tool, srv, st, d})
}

func (s *mockTurnSink) OnSkillActivated(skill, src string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activatedSkills = append(s.activatedSkills, skill+":"+src)
}

func (s *mockTurnSink) OnTextDelta(delta string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deltas = append(s.deltas, delta)
}

func (s *mockTurnSink) OnResult(res *TurnResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.result = res
	s.notifyDone()
}

func (s *mockTurnSink) OnError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
	s.notifyDone()
}

func closeAll(closers ...io.Closer) {
	for _, c := range closers {
		closeQuietly(c)
	}
}

func enqueueInflightTurn(d *StreamingDaemon, turnID string, sink TurnSink, opts ...func(*TurnContext)) *TurnContext {
	turn := &TurnContext{TurnID: turnID, Prompt: "test", Sink: sink, CreatedAt: time.Now()}
	for _, opt := range opts {
		opt(turn)
	}
	d.inflightMu.Lock()
	d.inflight = append(d.inflight, turn)
	d.inflightMu.Unlock()
	return turn
}

func waitAndAssertSinkResult(t *testing.T, label string, sink *mockTurnSink, wantResp, wantStderr, wantErrSubstr string) {
	t.Helper()
	select {
	case <-sink.done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for sink result", label)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if wantErrSubstr != "" {
		assert.ErrorContains(t, sink.err, wantErrSubstr, label)
		assert.Nil(t, sink.result, "%s: expected nil result on error", label)
		return
	}
	assert.NoError(t, sink.err, label)
	if assert.NotNil(t, sink.result, "%s: expected result", label) {
		assert.Equal(t, wantResp, sink.result.Response, "%s: response", label)
		if wantStderr != "" {
			assert.Equal(t, wantStderr, sink.result.Stderr, "%s: stderr", label)
		}
	}
}

type daemonTestHarness struct {
	daemon          *StreamingDaemon
	inR             *io.PipeReader
	inW, outW, errW *io.PipeWriter
	handle          *MockProcessHandle
}

func cfgForSession(id string) DaemonConfig { return DaemonConfig{SessionID: id} }

func startTestStreamingDaemon(t *testing.T, cfg DaemonConfig, initLine string, discardStdin bool) *daemonTestHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	handle := &MockProcessHandle{pid: 999}
	mock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return inW, outR, errR, handle, nil
		},
	}
	if initLine == "" {
		initLine = fmt.Sprintf("{\"event\":\"init\",\"session_id\":%q}\n", cfg.SessionID)
	}
	go func() { _, _ = outW.Write([]byte(initLine)) }()
	if discardStdin {
		go func() {
			if _, err := io.Copy(io.Discard, inR); err != nil {
				return
			}
		}()
	}
	daemon, err := StartStreamingDaemon(context.Background(), context.Background(), cfg, mock)
	require.NoError(t, err, "startTestStreamingDaemon failed")
	t.Cleanup(func() {
		_ = daemon.Close()
		closeAll(inR, inW, outW, errW)
	})
	return &daemonTestHarness{daemon: daemon, inR: inR, inW: inW, outW: outW, errW: errW, handle: handle}
}

func tryStartWithPipes(ctx context.Context, t *testing.T, cfg DaemonConfig, closeOutImmediately bool, initLine string, optHandle ...*MockProcessHandle) (*MockProcessHandle, error) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	defer closeAll(outR, outW, inR, inW, errR, errW)
	handle := &MockProcessHandle{pid: 777}
	if len(optHandle) > 0 && optHandle[0] != nil {
		handle = optHandle[0]
	}
	if initLine != "" {
		go func() {
			defer outW.Close()
			_, _ = outW.Write([]byte(initLine))
		}()
	} else if closeOutImmediately {
		closeQuietly(outW)
	}
	mock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return inW, outR, errR, handle, nil
		},
	}
	_, err := StartStreamingDaemon(ctx, ctx, cfg, mock)
	return handle, err
}

func TestStreamingDaemon_HandshakeSuccessAndDefaults(t *testing.T) {
	cfg := DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000001", Timeout: 2 * time.Second}
	h := startTestStreamingDaemon(t, cfg, "", false)
	d := h.daemon
	assert.Equal(t, StateReady, d.State(), "initial state")
	assert.Equal(t, cfg.SessionID, d.SessionID(), "initial session")
	assert.Zero(t, d.TurnCount(), "initial turns")
	assert.LessOrEqual(t, time.Since(d.LastUsed()), 5*time.Second, "initial LastUsed")
	require.Equal(t, 30*time.Second, DefaultHandshakeTimeout, "DefaultHandshakeTimeout")
	hDefault := startTestStreamingDaemon(t, DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000099", Timeout: 0}, "{\"event\":\"init\",\"conversation_id\":\"00000000-0000-0000-0000-000000000099\"}\n", false)
	assert.Equal(t, "00000000-0000-0000-0000-000000000099", hDefault.daemon.SessionID(), "expected session ID 00000000-0000-0000-0000-000000000099, got: %s", hDefault.daemon.SessionID())
	hInitTurn := startTestStreamingDaemon(t, DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000002", InitialTurnCount: 4}, "", false)
	assert.Equal(t, 4, hInitTurn.daemon.TurnCount(), "expected TurnCount 4, got %d", hInitTurn.daemon.TurnCount())
}

func TestStreamingDaemon_HandshakeFailures(t *testing.T) {
	mockHandle := &MockProcessHandle{pid: 888, killErr: errors.New("kill error on startup")}
	handle, err := tryStartWithPipes(context.Background(), t, DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000001", Timeout: 50 * time.Millisecond}, false, "", mockHandle)
	mockHandle.mu.Lock()
	killed := mockHandle.killed
	mockHandle.mu.Unlock()
	require.ErrorContains(t, err, "timed out waiting for init event", "expected handshake timeout error")
	require.True(t, killed, "expected killed process")

	_, err = tryStartWithPipes(context.Background(), t, cfgForSession("00000000-0000-0000-0000-000000000001"), true, "")
	require.ErrorContains(t, err, "daemon stdout closed before init event", "expected stdout closed error")

	mock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return nil, nil, nil, nil, errors.New("spawn binary not found")
		},
	}
	_, err = StartStreamingDaemon(context.Background(), context.Background(), cfgForSession("00000000-0000-0000-0000-000000000001"), mock)
	require.ErrorContains(t, err, "failed spawning daemon", "expected spawn error")

	_, err = StartStreamingDaemon(context.Background(), context.Background(), DaemonConfig{AgyBin: "nonexistent-executable-binary-12345", SessionID: "00000000-0000-0000-0000-000000000001"}, nil)
	require.ErrorContains(t, err, "failed spawning daemon", "expected spawn error with nil spawner")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = tryStartWithPipes(ctx, t, cfgForSession("00000000-0000-0000-0000-000000000001"), false, "")
	require.ErrorContains(t, err, "cancelled", "expected cancellation error")
	_ = handle
}

func TestStreamingDaemon_HandshakeMalformedInit(t *testing.T) {
	tests := []struct{ name, line string }{
		{"invalid json", "not json at all\n"},
		{"missing session_id", `{"event":"init"}` + "\n"},
		{"not an init event", `{"event":"other","session_id":"00000000-0000-0000-0000-000000000001"}` + "\n"},
		{"invalid uuid in init event", `{"event":"init","session_id":"not-a-valid-uuid"}` + "\n"},
	}
	for _, tc := range tests {
		_, err := tryStartWithPipes(context.Background(), t, cfgForSession("00000000-0000-0000-0000-000000000001"), false, tc.line)
		assert.ErrorContains(t, err, "failed parsing init event", tc.name)
	}
}

func TestStreamingDaemon_DispatchEvents(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000001"), "", false)
	sink := newMockTurnSink()
	enqueueInflightTurn(h.daemon, "turn-1", sink, func(tc *TurnContext) {
		tc.Prompt, tc.CreatedAt = "hello", time.Now().Add(-100*time.Millisecond)
	})

	events := `{"event":"step_update","thinking":true}` + "\n" +
		`{"event":"step_update","delta":"chunk1"}` + "\n" +
		`{"event":"step_update","tool_call":{"name":"bash","command":"ls -la"}}` + "\n" +
		`{"event":"step_update","delta":"chunk2"}` + "\n" +
		"invalid json line\n" +
		`{"event":"result","result":{"response":"completed answer"}}` + "\n"
	_, _ = h.outW.Write([]byte(events))

	waitAndAssertSinkResult(t, "DispatchEvents", sink, "completed answer", "", "")
	sink.mu.Lock()
	thinking, deltas, toolCalls := sink.thinking, sink.deltas, sink.toolCalls
	sink.mu.Unlock()

	assert.Equal(t, 1, thinking, "thinking events")
	assert.Equal(t, []string{"chunk1", "chunk2"}, deltas, "deltas")
	assert.Equal(t, []string{"bash:ls -la"}, toolCalls, "tool calls")
	assert.Equal(t, 1, h.daemon.TurnCount(), "turn count")
	assert.Equal(t, StateReady, h.daemon.State(), "state")
}

func TestStreamingDaemon_UnexpectedStdoutEOFDuringInflight(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000001"), "", false)
	sink := newMockTurnSink()
	enqueueInflightTurn(h.daemon, "turn-eof", sink)
	closeQuietly(h.outW)
	waitAndAssertSinkResult(t, "UnexpectedStdoutEOF", sink, "", "", "unexpected EOF")
	assert.Equal(t, StateClosed, h.daemon.State(), "expected StateClosed on stdout EOF")
}

func TestStreamingDaemon_CloseWhileInflightAndKillError(t *testing.T) {
	hClose := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000002"), "", false)
	sink := newMockTurnSink()
	enqueueInflightTurn(hClose.daemon, "turn-close", sink)
	require.NoError(t, hClose.daemon.Close(), "unexpected close error")
	require.NoError(t, hClose.daemon.Close(), "non-idempotent close error")
	closeQuietly(hClose.outW)
	waitAndAssertSinkResult(t, "CloseWhileInflight", sink, "", "", "daemon closed while turn was in-flight")
	hClose.handle.mu.Lock()
	killed := hClose.handle.killed
	hClose.handle.mu.Unlock()
	assert.Equal(t, StateClosed, hClose.daemon.State(), "expected StateClosed")
	assert.True(t, killed, "expected killed handle")

	hKill := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000003"), "", false)
	hKill.handle.killErr = errors.New("kill failed")
	closeQuietly(hKill.outW)
	assert.ErrorContains(t, hKill.daemon.Close(), "kill failed", "expected kill failed error from Close()")
}

func TestStreamingDaemon_CloseRaceAndStderrDrain(t *testing.T) {
	hRace := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000004"), "", false)
	enqueueInflightTurn(hRace.daemon, "turn-close-race", newMockTurnSink())
	require.NoError(t, hRace.daemon.Close(), "failed to close daemon")
	hRace.daemon.dispatchNDJSONLine(`{"event":"result","result":{"response":"late result"}}`)
	assert.Equal(t, StateClosed, hRace.daemon.State(), "daemon state regressed from StateClosed on late result event")

	hStderr := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000005"), "", false)
	go func() {
		_, _ = hStderr.errW.Write([]byte("some stderr log\n"))
		closeQuietly(hStderr.errW)
	}()
	require.NoError(t, hStderr.daemon.Close(), "unexpected Close error")
}

func TestStreamingDaemon_NilSinkAndNilActiveTurnGuards(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000006"), "", false)
	enqueueInflightTurn(h.daemon, "turn-nil-sink", nil)
	sinkActive := newMockTurnSink()
	enqueueInflightTurn(h.daemon, "turn-with-sink", sinkActive)

	h.daemon.dispatchNDJSONLine(`{"event":"step_update","delta":"nil-sink-delta"}`)
	h.daemon.dispatchNDJSONLine(`{"event":"result","result":{"response":"turn1 answer"}}`)

	h.daemon.inflightMu.Lock()
	rem := len(h.daemon.inflight)
	headID := ""
	if rem > 0 {
		headID = h.daemon.inflight[0].TurnID
	}
	h.daemon.inflightMu.Unlock()
	require.Equal(t, 1, rem, "expected 1 turn remaining")
	require.Equal(t, "turn-with-sink", headID, "remaining turn")
	require.Equal(t, 1, h.daemon.TurnCount(), "turn count")

	h.daemon.dispatchNDJSONLine(`{"event":"step_update","delta":"turn2-delta"}`)
	h.daemon.dispatchNDJSONLine(`{"event":"result","result":{"response":"turn2 answer"}}`)
	waitAndAssertSinkResult(t, "turn2", sinkActive, "turn2 answer", "", "")

	sinkActive.mu.Lock()
	deltas := sinkActive.deltas
	sinkActive.mu.Unlock()
	assert.Equal(t, []string{"turn2-delta"}, deltas, "turn2 deltas")
	assert.Equal(t, 2, h.daemon.TurnCount(), "turn count")

	hNoPanic := startTestStreamingDaemon(t, DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000302", Model: "test-model"}, "", false)
	hNoPanic.daemon.dispatchNDJSONLine(`{"event":"result","result":{"status":"OK","response":"Unsolicited"}}`)
}

func TestStreamingDaemon_SetTranscriptRescuerAndStreamQuietly(t *testing.T) {
	closeStreamQuietly(nil, "nil-stream")
	closeStreamQuietly(&errCloser{err: errors.New("stream close failure")}, "err-stream")

	var nilDaemon *StreamingDaemon
	nilDaemon.SetTranscriptRescuer(nil)
	dRescuer := &StreamingDaemon{}
	var rescuerCalled bool
	dRescuer.SetTranscriptRescuer(func(ctx context.Context, convID string, since time.Time) string {
		rescuerCalled = true
		return "rescued"
	})
	require.NotNil(t, dRescuer.cfg.TranscriptRescuer, "TranscriptRescuer was not configured")
	require.Equal(t, "rescued", dRescuer.cfg.TranscriptRescuer(context.Background(), "conv", time.Now()), "TranscriptRescuer result")
	require.True(t, rescuerCalled, "TranscriptRescuer was not executed")
}

func TestStreamingDaemon_SendFIFOPipelining(t *testing.T) {
	hPipe := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000002"), "", true)
	sink1, sink2 := newMockTurnSink(), newMockTurnSink()
	require.NoError(t, hPipe.daemon.Send("first prompt", &TurnContext{TurnID: "turn-1", Prompt: "first prompt", Sink: sink1, CreatedAt: time.Now()}), "failed sending turn1")
	require.NoError(t, hPipe.daemon.Send("second prompt", &TurnContext{TurnID: "turn-2", Prompt: "second prompt", Sink: sink2, CreatedAt: time.Now()}), "failed sending turn2")
	require.Equal(t, 2, hPipe.daemon.InflightCount(), "expected 2 inflight turns, got %d", hPipe.daemon.InflightCount())
	go func() {
		payload := `{"event":"step_update","delta":"hello "}` + "\n" +
			`{"event":"result","result":{"response":"hello world"}}` + "\n" +
			`{"event":"step_update","delta":"second "}` + "\n" +
			`{"event":"result","result":{"response":"second response"}}` + "\n"
		_, _ = hPipe.outW.Write([]byte(payload))
	}()
	waitAndAssertSinkResult(t, "turn 1", sink1, "hello world", "", "")
	waitAndAssertSinkResult(t, "turn 2", sink2, "second response", "", "")
	assert.Equal(t, 0, hPipe.daemon.InflightCount(), "expected 0 inflight turns remaining, got %d", hPipe.daemon.InflightCount())
}

func TestStreamingDaemon_SendClosedAndWriteErrors(t *testing.T) {
	hClosed := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000003"), "", false)
	require.False(t, hClosed.daemon.IsDirty(), "unexpected dirty state")
	require.NoError(t, hClosed.daemon.Close(), "unexpected close error")
	require.ErrorContains(t, hClosed.daemon.Send("test", &TurnContext{TurnID: "turn-closed", Prompt: "test"}), "cannot send to closed streaming daemon")

	hWriteErr := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000004"), "", false)
	_ = hWriteErr.inR.Close()
	_ = hWriteErr.inW.Close()
	require.ErrorContains(t, hWriteErr.daemon.Send("fail", &TurnContext{TurnID: "turn-write-err", Prompt: "fail", Sink: newMockTurnSink()}), "failed writing prompt to daemon stdin", "expected write error")
	assert.True(t, hWriteErr.daemon.IsDirty(), "expected dirty state")
	assert.Equal(t, StateClosed, hWriteErr.daemon.State(), "expected closed state")
}

func TestStreamingDaemon_SendConcurrency(t *testing.T) {
	hConc := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000005"), "", true)
	const concurrency = 20
	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)
	for i := range concurrency {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := hConc.daemon.Send(fmt.Sprintf("prompt-%d", idx), &TurnContext{TurnID: fmt.Sprintf("turn-%d", idx), Sink: newMockTurnSink(), CreatedAt: time.Now()}); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for sendErr := range errCh {
		assert.NoError(t, sendErr, "concurrent send failed")
	}
	assert.Equal(t, concurrency, hConc.daemon.InflightCount(), "inflight turns")
}

func TestStreamingDaemon_DispatchLines(t *testing.T) {
	h := startTestStreamingDaemon(t, cfgForSession("00000000-0000-0000-0000-000000000001"), "", false)
	daemon := h.daemon
	for _, line := range []string{"", "   \n", `{"event":"step_update","delta":"orphan"}`} {
		daemon.dispatchNDJSONLine(line)
	}
	enqueueInflightTurn(daemon, "nil-sink", nil)
	daemon.dispatchNDJSONLine(`{"event":"step_update","delta":"no-sink"}`)

	daemon.inflightMu.Lock()
	daemon.inflight = nil
	daemon.inflightMu.Unlock()

	sink := newMockTurnSink()
	enqueueInflightTurn(daemon, "t-1", sink)
	daemon.dispatchNDJSONLine(`{"event":"unknown_event_type"}`)
	daemon.dispatchNDJSONLine(`{"event":"step_update","delta":""}`)
	assert.Empty(t, sink.deltas, "expected 0 deltas for empty string, got %d", len(sink.deltas))

	daemon.dispatchNDJSONLine(`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","tool_name":"no_idx_tool"}}`)
	daemon.dispatchNDJSONLine(`{"event":"step_update","step_update":{"state":"DONE","type":"tool_call","tool_name":"no_idx_tool"}}`)
	assert.Equal(t, []string{"no_idx_tool:"}, sink.toolCalls, "tool calls")
	if assert.Len(t, sink.completedToolDetails, 1, "completed tool details") {
		assert.Equal(t, "no_idx_tool", sink.completedToolDetails[0].ToolName, "completed tool name")
	}

	daemon.inflightMu.Lock()
	daemon.inflight = nil
	daemon.inflightMu.Unlock()

	sinkNested := newMockTurnSink()
	enqueueInflightTurn(daemon, "t-nested", sinkNested)

	nestedEvents := []string{
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","text_delta":"nested chunk 1"}}`,
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","delta":"nested chunk 2"}}`,
		`{"event":"step_update","text_delta":"root text_delta"}`,
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","thinking":"internal thought"}}`,
	}
	for _, ne := range nestedEvents {
		daemon.dispatchNDJSONLine(ne)
	}
	assert.Equal(t, []string{"nested chunk 1", "nested chunk 2", "root text_delta"}, sinkNested.deltas, "nested deltas")
	assert.Equal(t, 1, sinkNested.thinking, "nested thinking")
}

func TestStreamingDaemon_ResultStatusAndErrorHandling(t *testing.T) {
	tests := []struct{ name, rescuedText, ndjsonLine, wantResp, wantStderr, wantErrSubstr string }{
		{"SubstantiveResponseWithStatusError", "", `{"event":"result","result":{"conversation_id":"conv-1","status":"ERROR","error":"API error (attempt 2): RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 1s.","response":"Here is the full and complete answer to your query."}}`, "Here is the full and complete answer to your query.", "", ""},
		{"EmptyResponseWithStatusError", "", `{"event":"result","result":{"conversation_id":"conv-2","status":"ERROR","error":"hard model failure","response":""}}`, "", "", "hard model failure"},
		{"FlatStatusErrorWithSubstantiveResponse", "", `{"event":"result","status":"error","error":"429 quota exhaustion","response":"Here is the flat result string."}`, "Here is the flat result string.", "", ""},
		{"NestedStatusErrorWithResponseInResult", "", `{"event":"result","result":{"status":"error","error":"model retry notice","result":"Here is nested result string."}}`, "Here is nested result string.", "", ""},
		{"ResultWithErrorStatus_RecordsCapacityThrottle", "", `{"event":"result","result":{"status":"ERROR","error":"RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 1s.","response":"Recovered test text."}}`, "Recovered test text.", "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 1s.", ""},
		{"TranscriptRescue_RecordsCapacityThrottle", "Rescued from transcript successfully.", `{"event":"result","result":{"status":"ERROR","error":"RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s.","response":""}}`, "Rescued from transcript successfully.", "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s.", ""},
	}
	for _, tc := range tests {
		cfg := DaemonConfig{SessionID: "00000000-0000-0000-0000-000000000001", Model: "gemini-3.8-flash-high"}
		if tc.rescuedText != "" {
			cfg.TranscriptRescuer = func(ctx context.Context, convID string, since time.Time) string { return tc.rescuedText }
		}
		daemon := &StreamingDaemon{cfg: cfg, sessionID: cfg.SessionID}
		sink := newMockTurnSink()
		enqueueInflightTurn(daemon, "turn-"+tc.name, sink, func(trn *TurnContext) { trn.Model = "gemini-3.8-flash-high" })
		daemon.dispatchNDJSONLine(tc.ndjsonLine)
		waitAndAssertSinkResult(t, tc.name, sink, tc.wantResp, tc.wantStderr, tc.wantErrSubstr)
	}
}

func TestStreamingDaemon_TranscriptRescue_ResultEvents(t *testing.T) {
	tests := []struct{ name, rescuedText, resultLine, wantResp, wantErrSubstr string }{
		{"EmptyResponse", "Rescued substantive response from transcript", "{\"event\":\"result\",\"result\":{\"response\":\"\"}}\n", "Rescued substantive response from transcript", ""},
		{"ErrorSuppression", "Rescued substantive response after error", "{\"event\":\"result\",\"result\":{\"status\":\"ERROR\",\"error\":\"quota exhausted\"}}\n", "Rescued substantive response after error", ""},
		{"FallbackOnError", "", "{\"event\":\"result\",\"result\":{\"status\":\"ERROR\",\"error\":\"quota limit reached\",\"response\":\"\"}}\n", "", "quota limit reached"},
	}
	for _, tc := range tests {
		cfg := DaemonConfig{
			SessionID:         "00000000-0000-0000-0000-000000000101",
			TranscriptRescuer: func(ctx context.Context, convID string, since time.Time) string { return tc.rescuedText },
		}
		h := startTestStreamingDaemon(t, cfg, "", true)
		sink := newMockTurnSink()
		require.NoError(t, h.daemon.Send("hello", &TurnContext{TurnID: "turn-" + tc.name, Prompt: "hello", Sink: sink, CreatedAt: time.Now()}), "%s: send failed", tc.name)
		_, _ = h.outW.Write([]byte(tc.resultLine))
		waitAndAssertSinkResult(t, tc.name, sink, tc.wantResp, "", tc.wantErrSubstr)
	}
}

func TestStreamingDaemon_TranscriptRescue_UnexpectedEOF(t *testing.T) {
	tests := []struct{ name, rescuedText, wantResp, wantErrSubstr string }{
		{"EOFRescue", "Rescued substantive response on EOF", "Rescued substantive response on EOF", ""},
		{"FallbackOnError", "", "", "unexpected EOF"},
	}
	for _, tc := range tests {
		cfg := DaemonConfig{
			SessionID:         "00000000-0000-0000-0000-000000000103",
			TranscriptRescuer: func(ctx context.Context, convID string, since time.Time) string { return tc.rescuedText },
		}
		h := startTestStreamingDaemon(t, cfg, "", true)
		sink := newMockTurnSink()
		require.NoError(t, h.daemon.Send("hello", &TurnContext{TurnID: "turn-" + tc.name, Prompt: "hello", Sink: sink, CreatedAt: time.Now()}), "%s: send failed", tc.name)
		_ = h.outW.Close()
		waitAndAssertSinkResult(t, tc.name, sink, tc.wantResp, "", tc.wantErrSubstr)
	}
}

func TestStreamingDaemon_Send_ContextRetrievers(t *testing.T) {
	tests := []struct {
		name, memoryBlock, ambientBlock, prompt, wantContentSub string
		turnCount                                               int
		wantMemCalled, wantAmbCalled                            bool
	}{
		{"MemoryInjected", "<retrieved_memory>\n- User prefers dark mode\n</retrieved_memory>", "", "Hello Aerial", "<retrieved_memory>\n- User prefers dark mode\n</retrieved_memory>", 0, true, false},
		{"MemorySkippedWhenAlreadyPresent", "<retrieved_memory>second</retrieved_memory>", "", "<retrieved_memory>first</retrieved_memory>\nHello", "<retrieved_memory>first</retrieved_memory>", 0, false, false},
		{"AmbientInjectedTurn0", "", "<ambient_context>\nLiving Room: ON\n</ambient_context>", "Turn off lights", "<ambient_context>\nLiving Room: ON\n</ambient_context>", 0, false, true},
		{"AmbientSkippedWhenAlreadyPresent", "", "<ambient_context>second</ambient_context>", "<ambient_context>first</ambient_context>\nHello", "<ambient_context>first</ambient_context>", 0, false, false},
		{"AmbientInjectedSubsequentTurn", "", "<ambient_context>subsequent</ambient_context>", "Clean prompt turn 3", "<ambient_context>subsequent</ambient_context>\n\nClean prompt turn 3", 1, false, true},
	}
	for _, tc := range tests {
		var memCalled, ambCalled atomic.Bool
		cfg := cfgForSession("00000000-0000-0000-0000-000000000002")
		if tc.memoryBlock != "" {
			cfg.MemoryRetriever = func(ctx context.Context, query string) (string, error) {
				memCalled.Store(true)
				return tc.memoryBlock, nil
			}
		}
		if tc.ambientBlock != "" {
			cfg.AmbientContextRetriever = func(ctx context.Context) (string, error) {
				ambCalled.Store(true)
				return tc.ambientBlock, nil
			}
		}
		h := startTestStreamingDaemon(t, cfg, "", false)
		if tc.turnCount > 0 {
			h.daemon.mu.Lock()
			h.daemon.turnCount = tc.turnCount
			h.daemon.mu.Unlock()
		}
		readDone := make(chan []byte, 1)
		go func() {
			buf := make([]byte, 2048)
			n, err := h.inR.Read(buf)
			if !errors.Is(err, io.EOF) && !assert.NoError(t, err, "%s: inR.Read", tc.name) {
				return
			}
			readDone <- buf[:n]
		}()
		require.NoError(t, h.daemon.Send(tc.prompt, &TurnContext{TurnID: "turn-" + tc.name, Prompt: tc.prompt, Sink: newMockTurnSink(), CreatedAt: time.Now()}), "%s: failed sending turn", tc.name)
		var received []byte
		select {
		case received = <-readDone:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "timed out reading stdin", tc.name)
		}
		assert.Equal(t, tc.wantMemCalled, memCalled.Load(), "%s: mem called", tc.name)
		assert.Equal(t, tc.wantAmbCalled, ambCalled.Load(), "%s: amb called", tc.name)
		var payload streamInputPayload
		assert.NoError(t, json.Unmarshal(received, &payload), "%s: unmarshal", tc.name)
		assert.Contains(t, payload.Message.Content, tc.wantContentSub, "%s: content", tc.name)
	}
}

func TestDeduplicateRetrievedMemory(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		initialIDs []string
		prompt     string
		want       string
		wantSeen   []string
	}{
		{name: "no memory block unchanged", prompt: "Hello world", want: "Hello world"},
		{name: "unclosed memory block unchanged", prompt: "<retrieved_memory>\n- [id:1] fact one", want: "<retrieved_memory>\n- [id:1] fact one"},
		{
			name:   "empty memory block unchanged",
			prompt: "<retrieved_memory>\n</retrieved_memory>\n\nHello",
			want:   "<retrieved_memory>\n</retrieved_memory>\n\nHello",
		},
		{
			name:     "first turn retains all facts and records IDs",
			prompt:   "<retrieved_memory>\n- [id:10] User likes tea\n- [id:20] User uses Linux\n</retrieved_memory>\n\nHello",
			want:     "<retrieved_memory>\n- [id:10] User likes tea\n- [id:20] User uses Linux\n</retrieved_memory>\n\nHello",
			wantSeen: []string{"10", "20"},
		},
		{
			name:       "partial overlap retains only unseen fact",
			initialIDs: []string{"10"},
			prompt:     "<retrieved_memory>\n- [id:10] User likes tea\n- [id:20] User uses Linux\n</retrieved_memory>\n\nFollow up",
			want:       "<retrieved_memory>\n- [id:20] User uses Linux\n</retrieved_memory>\n\nFollow up",
			wantSeen:   []string{"10", "20"},
		},
		{
			name:       "all facts already seen strips entire retrieved_memory block",
			initialIDs: []string{"10", "20"},
			prompt:     "<retrieved_memory>\n- [id:10] User likes tea\n- [id:20] User uses Linux\n</retrieved_memory>\n\nFollow up",
			want:       "Follow up",
			wantSeen:   []string{"10", "20"},
		},
		{
			name:       "all facts seen with ambient context preserves ambient block",
			initialIDs: []string{"10"},
			prompt:     "<ambient_context>\nLiving Room: ON\n</ambient_context>\n\n<retrieved_memory>\n- [id:10] User likes tea\n</retrieved_memory>\n\nFollow up",
			want:       "<ambient_context>\nLiving Room: ON\n</ambient_context>\n\nFollow up",
			wantSeen:   []string{"10"},
		},
		{
			name:     "lines without id prefix are retained",
			prompt:   "<retrieved_memory>\n- Custom note without id\n- [id:unclosed\n</retrieved_memory>\n\nHello",
			want:     "<retrieved_memory>\n- Custom note without id\n- [id:unclosed\n</retrieved_memory>\n\nHello",
			wantSeen: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seen := make(map[string]bool)
			for _, id := range tc.initialIDs {
				seen[id] = true
			}
			got := deduplicateRetrievedMemory(tc.prompt, seen)
			assert.Equal(t, tc.want, got, "deduplicateRetrievedMemory() = %q, want %q", got, tc.want)
			for _, id := range tc.wantSeen {
				assert.True(t, seen[id], "expected ID %q to be marked seen", id)
			}
		})
	}
	assert.Contains(t, deduplicateRetrievedMemory("<retrieved_memory>\n- [id:1] x\n</retrieved_memory>", nil), "[id:1]", "expected nil seen map to return prompt unchanged")
}

func TestExtractResponseStringAndPopulateUsage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  map[string]any
		want string
	}{
		{map[string]any{"result": map[string]any{"response": "res-resp"}}, "res-resp"},
		{map[string]any{"result": map[string]any{"result": "res-res"}}, "res-res"},
		{map[string]any{"result": map[string]any{"content": "res-content"}}, "res-content"},
		{map[string]any{"result": map[string]any{"text": "res-text"}}, "res-text"},
		{map[string]any{"response": "root-resp"}, "root-resp"},
		{map[string]any{"content": "root-content"}, "root-content"},
		{map[string]any{"text": "root-text"}, "root-text"},
		{map[string]any{"unknown": "val"}, ""},
		{map[string]any{"result": "not-a-map"}, "not-a-map"},
		{map[string]any{}, ""},
		{nil, ""},
	}
	for _, tc := range cases {
		got := extractResponseString(tc.raw)
		assert.Equal(t, tc.want, got, "extractResponseString(%v) = %q, want %q", tc.raw, got, tc.want)
	}
	assertUsage := func(r *TurnResult, in, out, tot, cacheRead int) {
		t.Helper()
		assert.Equal(t, in, r.Usage.InputTokens, "usage InputTokens")
		assert.Equal(t, out, r.Usage.OutputTokens, "usage OutputTokens")
		assert.Equal(t, tot, r.Usage.TotalTokens, "usage TotalTokens")
		assert.Equal(t, cacheRead, r.Usage.CacheReadTokens, "usage CacheReadTokens")
	}
	res := &TurnResult{}
	populateUsage(nil, nil)
	populateUsage(res, nil)
	populateUsage(nil, map[string]any{"usage": map[string]any{}})
	populateUsage(res, map[string]any{"usage": map[string]any{"input_tokens": float64(10), "output_tokens": float64(20), "total_tokens": float64(30)}})
	assertUsage(res, 10, 20, 30, 0)

	res2 := &TurnResult{}
	populateUsage(res2, map[string]any{"result": map[string]any{"usage": map[string]any{"input_tokens": float64(40), "output_tokens": float64(50), "total_tokens": float64(90)}}})
	assertUsage(res2, 40, 50, 90, 0)

	// Claude usage payloads: cache_creation_input_tokens added to InputTokens,
	// cache_read_input_tokens assigned to CacheReadTokens without inflating InputTokens or TotalTokens,
	// and TotalTokens defaults to InputTokens + OutputTokens when total_tokens is omitted.
	resClaude := &TurnResult{}
	populateUsage(resClaude, map[string]any{
		"usage": map[string]any{
			"input_tokens":                float64(100),
			"output_tokens":               float64(50),
			"cache_creation_input_tokens": float64(20),
			"cache_read_input_tokens":     float64(10),
		},
	})
	assertUsage(resClaude, 120, 50, 170, 10)
	assert.Equal(t, 20, resClaude.Usage.CacheCreationTokens, "CacheCreationTokens = %d, want 20", resClaude.Usage.CacheCreationTokens)
}

func TestDeliverResultToSink_PurgedBufferErrorPropagation(t *testing.T) {
	t.Parallel()
	usageMap := map[string]any{
		"input_tokens":  float64(80),
		"output_tokens": float64(20),
		"total_tokens":  float64(100),
	}
	wantUsage := AgyUsage{InputTokens: 80, OutputTokens: 20, TotalTokens: 100}

	tests := []struct {
		name        string
		events      []purgeEvent
		raw         map[string]any
		wantResp    string
		wantErr     string
		wantTurnErr bool
		wantUsage   AgyUsage
	}{
		{
			name:   "pre-tool text purged then ERROR with stale pre-tool response fails with TurnError",
			events: []purgeEvent{purgeDelta("Checking logs..."), purgeToolCall(), purgeToolDone("run_command", "DONE")},
			raw: map[string]any{
				"result": map[string]any{
					"response": "Checking logs...",
					"status":   "ERROR",
					"error":    "404 model not found",
					"usage":    usageMap,
				},
			},
			wantErr:     "404 model not found",
			wantTurnErr: true,
			wantUsage:   wantUsage,
		},
		{
			name:   "pre-tool text purged then OK returns empty response with nil error",
			events: []purgeEvent{purgeDelta("Spawning subagent..."), purgeToolCall(), purgeToolDone("invoke_subagent", "DONE")},
			raw: map[string]any{
				"result": map[string]any{
					"response": "Spawning subagent...",
					"status":   "OK",
					"usage":    usageMap,
				},
			},
			wantResp: "",
		},
		{
			name: "post-tool text with ERROR still succeeds",
			events: []purgeEvent{
				purgeDelta("Checking logs..."),
				purgeToolCall(),
				purgeToolDone("run_command", "DONE"),
				purgeDelta("Here is the final answer."),
			},
			raw: map[string]any{
				"result": map[string]any{
					"response": "Checking logs... Here is the final answer.",
					"status":   "ERROR",
					"error":    "trailing stream error",
					"usage":    usageMap,
				},
			},
			wantResp: "Here is the final answer.",
		},
		{
			name: "non-purged substantive response with ERROR still succeeds",
			raw: map[string]any{
				"result": map[string]any{
					"response": "Direct substantive response.",
					"status":   "ERROR",
					"error":    "trailing stream error",
					"usage":    usageMap,
				},
			},
			wantResp: "Direct substantive response.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := &StreamingDaemon{cfg: DaemonConfig{Model: "test-model"}, sessionID: "sess-purged"}
			sink := NewBufferingTurnSink(BufferingTurnSinkConfig{})
			replayPurgeEvents(sink, tc.events)
			turn := &TurnContext{TurnID: "t1", Sink: sink, CreatedAt: time.Now()}

			d.deliverResultToSink(turn, tc.raw)
			res, err := sink.Wait(context.Background())

			if tc.wantErr != "" {
				assertPurgedTurnError(t, res, err, tc.wantErr, tc.wantTurnErr, tc.wantUsage)
				return
			}

			require.NoError(t, err, "unexpected error")
			require.NotNil(t, res, "expected result")
			require.Equal(t, tc.wantResp, res.Response, "response")
		})
	}
}

type recordingProcessHandle struct {
	mu        sync.Mutex
	pid       int
	killErr   error
	killCount int
	waitCount int
	events    *[]string
	eventsMu  *sync.Mutex
}

func (h *recordingProcessHandle) Pid() int { return h.pid }

func (h *recordingProcessHandle) Kill() error {
	h.mu.Lock()
	h.killCount++
	err := h.killErr
	h.mu.Unlock()
	if h.events != nil && h.eventsMu != nil {
		h.eventsMu.Lock()
		*h.events = append(*h.events, "kill")
		h.eventsMu.Unlock()
	}
	return err
}

func (h *recordingProcessHandle) Wait() error {
	h.mu.Lock()
	h.waitCount++
	h.mu.Unlock()
	return nil
}

func (h *recordingProcessHandle) counts() (kills, waits int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.killCount, h.waitCount
}

type orderingTurnSink struct {
	*mockTurnSink

	events   *[]string
	eventsMu *sync.Mutex
}

func (s *orderingTurnSink) OnError(err error) {
	if s.events != nil && s.eventsMu != nil {
		s.eventsMu.Lock()
		*s.events = append(*s.events, "error")
		s.eventsMu.Unlock()
	}
	s.mockTurnSink.OnError(err)
}

func TestStreamingDaemon_HandleStdoutEOF_ReapsProcessGroupBeforeFailTurn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		killErr error
	}{
		{
			name:    "kill succeeds before failTurn",
			killErr: nil,
		},
		{
			name:    "kill error logs warning and still fails turn",
			killErr: errors.New("synthetic kill error"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			t.Cleanup(func() { closeAll(inR, inW, outW, errW) })

			var eventsMu sync.Mutex
			var events []string
			handle := &recordingProcessHandle{
				pid:      4242,
				killErr:  tc.killErr,
				events:   &events,
				eventsMu: &eventsMu,
			}
			spawner := &MockDaemonSpawner{
				SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
					return inW, outR, errR, handle, nil
				},
			}

			sessID := "00000000-0000-0000-0000-000000000123"
			go func() {
				_, writeErr := fmt.Fprintf(outW, "{\"event\":\"init\",\"session_id\":%q}\n", sessID)
				assert.NoError(t, writeErr)
			}()

			d, err := StartStreamingDaemon(context.Background(), context.Background(), DaemonConfig{SessionID: sessID}, spawner)
			require.NoError(t, err)

			sink := &orderingTurnSink{
				mockTurnSink: newMockTurnSink(),
				events:       &events,
				eventsMu:     &eventsMu,
			}
			enqueueInflightTurn(d, "turn-eof-reap", sink)

			// Trigger unexpected stdout EOF while daemon is open.
			closeQuietly(outW)
			waitAndAssertSinkResult(t, tc.name, sink.mockTurnSink, "", "", "daemon stdout unexpected EOF")

			eventsMu.Lock()
			gotEvents := append([]string(nil), events...)
			eventsMu.Unlock()
			require.Equal(t, []string{"kill", "error"}, gotEvents, "ProcessHandle.Kill must run before OnError")

			// Subsequent Close() must complete cleanly without deadlocking and still reap via Wait().
			closeDone := make(chan error, 1)
			go func() {
				closeDone <- d.Close()
			}()
			select {
			case closeErr := <-closeDone:
				if tc.killErr != nil {
					assert.ErrorIs(t, closeErr, tc.killErr)
				} else {
					assert.NoError(t, closeErr)
				}
			case <-time.After(2 * time.Second):
				require.FailNow(t, "Close() deadlocked after unexpected stdout EOF")
			}

			kills, waits := handle.counts()
			assert.GreaterOrEqual(t, kills, 1, "expected Kill to be called")
			assert.Equal(t, 1, waits, "expected Wait to be called once during Close")
		})
	}
}

func TestStreamingDaemon_ExpectedClose_NoRedundantKillInHandleStdoutEOF(t *testing.T) {
	t.Parallel()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	t.Cleanup(func() { closeAll(inR, inW, outW, errW) })

	handle := &recordingProcessHandle{pid: 5151}
	spawner := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, c DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return inW, outR, errR, handle, nil
		},
	}

	sessID := "00000000-0000-0000-0000-000000000124"
	go func() {
		_, writeErr := fmt.Fprintf(outW, "{\"event\":\"init\",\"session_id\":%q}\n", sessID)
		assert.NoError(t, writeErr)
	}()

	d, err := StartStreamingDaemon(context.Background(), context.Background(), DaemonConfig{SessionID: sessID}, spawner)
	require.NoError(t, err)

	require.NoError(t, d.Close())

	// Calling handleStdoutEOF directly after Close() must also be a no-op.
	d.handleStdoutEOF(io.EOF)

	kills, waits := handle.counts()
	assert.Equal(t, 1, kills, "expected exactly one Kill from Close(), none from handleStdoutEOF")
	assert.Equal(t, 1, waits, "expected exactly one Wait from Close()")
}
