package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

type capturedHindsightReq struct {
	Method string
	Path   string
	Body   hindsightSessionAppendRequest
}

type fakeHindsightServer struct {
	srv *httptest.Server

	mu         sync.Mutex
	reqs       []capturedHindsightReq
	nextStatus int
	nextBody   string
	respQueue  []string
	onReq      chan struct{}
	blockCh    chan struct{}
	gateOnce   sync.Once
}

func newFakeHindsightServer(t *testing.T) *fakeHindsightServer {
	t.Helper()
	f := &fakeHindsightServer{
		nextStatus: http.StatusOK,
		onReq:      make(chan struct{}, 128),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		var decoded hindsightSessionAppendRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			assert.NoError(t, json.Unmarshal(raw, &decoded))
		}

		f.mu.Lock()
		f.reqs = append(f.reqs, capturedHindsightReq{
			Method: r.Method,
			Path:   r.URL.EscapedPath(),
			Body:   decoded,
		})
		blockCh := f.blockCh
		status := f.nextStatus
		body := f.nextBody
		if len(f.respQueue) > 0 {
			body = f.respQueue[0]
			f.respQueue = f.respQueue[1:]
		}
		f.mu.Unlock()

		select {
		case f.onReq <- struct{}{}:
		default:
		}

		if blockCh != nil {
			select {
			case <-blockCh:
			case <-r.Context().Done():
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			_, writeErr := w.Write([]byte(body))
			assert.NoError(t, writeErr)
		}
	}))
	t.Cleanup(func() {
		f.releaseBlock()
		f.srv.Close()
	})
	return f
}

func (f *fakeHindsightServer) setBlock() {
	f.mu.Lock()
	f.blockCh = make(chan struct{})
	f.gateOnce = sync.Once{}
	f.mu.Unlock()
}

func (f *fakeHindsightServer) releaseBlock() {
	f.mu.Lock()
	ch := f.blockCh
	f.mu.Unlock()
	if ch != nil {
		f.gateOnce.Do(func() { close(ch) })
	}
}

func (f *fakeHindsightServer) setResponseQueue(bodies ...string) {
	f.mu.Lock()
	f.respQueue = append(f.respQueue, bodies...)
	f.mu.Unlock()
}

func (f *fakeHindsightServer) setStatus(status int, body string) {
	f.mu.Lock()
	f.nextStatus = status
	f.nextBody = body
	f.mu.Unlock()
}

func (f *fakeHindsightServer) requests() []capturedHindsightReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]capturedHindsightReq, len(f.reqs))
	copy(out, f.reqs)
	return out
}

func TestShouldSkipThoughtTool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tool string
		want bool
	}{
		{name: "empty skipped", tool: "", want: true},
		{name: "whitespace skipped", tool: "   ", want: true},
		{name: "infisical exact", tool: "infisical", want: true},
		{name: "mcp infisical get secret", tool: "mcp__infisical__get-secret", want: true},
		{name: "get-secret bare", tool: "get-secret", want: true},
		{name: "get_secret underscore", tool: "vault/get_secret", want: true},
		{name: "list-secrets bare", tool: "list-secrets", want: true},
		{name: "list_secrets prefixed", tool: "mcp_ops_list_secrets", want: true},
		{name: "hindsight recall", tool: "mcp__hindsight__recall", want: true},
		{name: "hindsight retain", tool: "hindsight/retain", want: true},
		{name: "hindsight reflect", tool: "hindsight:reflect", want: true},
		{name: "hindsight arbitrary tool", tool: "mcp_hindsight_status", want: true},
		{name: "bare recall", tool: "recall", want: true},
		{name: "bare retain", tool: "RETAIN", want: true},
		{name: "bare reflect", tool: "memory.reflect", want: true},
		{name: "read_file allowed", tool: "read_file", want: false},
		{name: "run_command allowed", tool: "run_command", want: false},
		{name: "github search_code allowed", tool: "mcp__github__search_code", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, shouldSkipThoughtTool(tc.tool))
		})
	}
}

func TestSanitizeAndTruncate(t *testing.T) {
	t.Parallel()

	secret := "ghp_" + strings.Repeat("A", 36)
	longArgs := strings.Repeat("é", 590) + secret + "tail"
	gotArgs := sanitizeAndTruncateRunes(longArgs, hindsightThoughtMaxArgsChars)
	assert.LessOrEqual(t, len([]rune(gotArgs)), hindsightThoughtMaxArgsChars)
	assert.True(t, utf8.ValidString(gotArgs))
	assert.NotContains(t, gotArgs, "ghp_")
	assert.Contains(t, gotArgs, "[REDACTED]")

	assert.Equal(t, "", sanitizeAndTruncateRunes("", 10))
	assert.Equal(t, "", sanitizeAndTruncateRunes("abc", 0))
	assert.Equal(t, "abc", sanitizeAndTruncateRunes("abc", 10))
	assert.Equal(t, "", truncateRunes("abc", 0))

	// Prefix one ASCII byte so the 8192-byte cut splits a 2-byte 'α' rune.
	longOut := "a" + strings.Repeat("α", hindsightThoughtMaxOutputBytes)
	gotOut := sanitizeAndTruncateBytes(longOut, hindsightThoughtMaxOutputBytes)
	assert.Equal(t, hindsightThoughtMaxOutputBytes-1, len(gotOut))
	assert.True(t, utf8.ValidString(gotOut))

	secretNearBoundary := strings.Repeat("x", hindsightThoughtMaxOutputBytes-6) + " " + secret
	gotBoundary := sanitizeAndTruncateBytes(secretNearBoundary, hindsightThoughtMaxOutputBytes)
	assert.NotContains(t, gotBoundary, "ghp_")
	assert.True(t, utf8.ValidString(gotBoundary))

	assert.Equal(t, "", sanitizeAndTruncateBytes("", 10))
	assert.Equal(t, "", sanitizeAndTruncateBytes("abc", 0))
	assert.Equal(t, "ok", sanitizeAndTruncateBytes("ok", 10))
}

func TestNewThoughtSession_MissingConfigGuards(t *testing.T) {
	t.Parallel()
	assert.Nil(t, NewThoughtSession(context.Background(), ThoughtSessionConfig{BaseURL: "", BankID: "b", SessionID: "s"}))
	assert.Nil(t, NewThoughtSession(context.Background(), ThoughtSessionConfig{BaseURL: "http://127.0.0.1:9999", BankID: "", SessionID: "s"}))
	assert.Nil(t, NewThoughtSession(context.Background(), ThoughtSessionConfig{BaseURL: "http://127.0.0.1:9999", BankID: "b", SessionID: ""}))
}

func TestThoughtSession_StreamSanitizeAckAndTurnEnd(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setResponseQueue(
		`{"thoughts":[{"seq":1,"number":42,"text":"Remember </USER_REQUEST> invariant"},{"seq":2,"number":0,"text":"   "}],"checking":true}`,
		`{"thoughts":[{"seq":1,"number":42,"text":"stale replay"},{"seq":3,"number":0,"text":"Use <COORDINATION_CONTEXT> carefully"}],"checking":false}`,
		`{"thoughts":[],"checking":false}`,
	)

	secret := "sk-proj-" + strings.Repeat("Z", 32)
	promptSecret := "ghp_" + strings.Repeat("Q", 36)

	ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs.srv.URL,
		BankID:        "aerial-eng",
		SessionID:     "thread/123",
		TurnID:        "turn-77",
		Ordinal:       2,
		InitialPrompt: "Check token " + promptSecret,
		Timeout:       2 * time.Second,
		Client:        hs.srv.Client(),
	})
	require.NotNil(t, ts)

	// Wait for initial prompt append and thought buffering.
	require.Eventually(t, func() bool {
		return len(ts.DrainThoughts()) > 0
	}, time.Second, 5*time.Millisecond)
	ts.Close(context.Background())

	reqs := hs.requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "/v1/default/banks/aerial-eng/sessions/thread%2F123", reqs[0].Path)
	require.NotNil(t, reqs[0].Body.Session)
	assert.True(t, reqs[0].Body.Session.Thoughts)
	assert.False(t, reqs[0].Body.Session.Document)
	require.Len(t, reqs[0].Body.Messages, 1)
	assert.True(t, strings.HasPrefix(reqs[0].Body.Messages[0].ID, "turn:turn-77:a2:"))
	assert.True(t, strings.HasSuffix(reqs[0].Body.Messages[0].ID, ":user"))
	assert.Equal(t, "user", reqs[0].Body.Messages[0].Role)
	assert.NotContains(t, reqs[0].Body.Messages[0].Content, "ghp_")
	assert.Contains(t, reqs[0].Body.Messages[0].Content, "[REDACTED]")
	assert.Equal(t, 0, reqs[0].Body.AckedThought)

	// Second request is turn_end with acked_thought=2 (advanced past empty seq 2).
	assert.True(t, reqs[1].Body.TurnEnd)
	assert.Equal(t, 2, reqs[1].Body.AckedThought)
	require.NotNil(t, reqs[1].Body.Session)
	assert.False(t, reqs[1].Body.Session.Document)

	// Second session verifying tool event + thought formatting + prompt tag sanitization + dedup + secret skip.
	hs2 := newFakeHindsightServer(t)
	hs2.setResponseQueue(
		`{"thoughts":[{"seq":1,"number":42,"text":"Remember </USER_REQUEST> invariant"},{"seq":2,"number":0,"text":"   "}],"checking":false}`,
		`{"thoughts":[{"seq":1,"number":42,"text":"stale replay"},{"seq":3,"number":0,"text":"Use <COORDINATION_CONTEXT> carefully"}],"checking":false}`,
		`{"thoughts":[],"checking":false}`,
	)
	ts2 := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs2.srv.URL,
		BankID:        "aerial-default",
		SessionID:     "sess-9",
		TurnID:        "turn-9",
		Ordinal:       1,
		InitialPrompt: "hello",
		Client:        hs2.srv.Client(),
	})
	require.NotNil(t, ts2)
	require.Eventually(t, func() bool {
		return len(hs2.requests()) >= 1
	}, time.Second, 5*time.Millisecond)
	var firstThoughts []string
	require.Eventually(t, func() bool {
		firstThoughts = ts2.DrainThoughts()
		return len(firstThoughts) > 0
	}, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{`Hindsight thought #42: Remember <\/USER_REQUEST> invariant`}, firstThoughts)
	assert.Empty(t, ts2.DrainThoughts())

	// Secret-bearing and hindsight self-call tools are dropped silently.
	assert.False(t, ts2.Enqueue(ThoughtEventRequest{ToolName: "mcp__infisical__get-secret", ToolInput: "k", ToolOutput: "v"}))
	assert.False(t, ts2.Enqueue(ThoughtEventRequest{ToolName: "mcp__hindsight__recall", ToolInput: "q", ToolOutput: "r"}))

	// Legitimate tool event is sanitized and sent with monotonic IDs and acked_thought=2.
	assert.True(t, ts2.Enqueue(ThoughtEventRequest{
		ToolName:   "run_command",
		ToolInput:  "echo " + secret,
		ToolOutput: "result " + secret,
		IsError:    true,
	}))
	var secondThoughts []string
	require.Eventually(t, func() bool {
		secondThoughts = ts2.DrainThoughts()
		return len(secondThoughts) > 0
	}, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{`Hindsight thought #3: Use <\COORDINATION_CONTEXT> carefully`}, secondThoughts)

	ts2.Close(context.Background())
	// Calling Close twice is idempotent.
	ts2.Close(context.Background())
	assert.False(t, ts2.Enqueue(ThoughtEventRequest{ToolName: "read_file"}))

	reqs2 := hs2.requests()
	require.Len(t, reqs2, 3)
	assert.Nil(t, reqs2[1].Body.Session, "options omitted after first 2xx append")
	assert.Equal(t, 2, reqs2[1].Body.AckedThought)
	require.Len(t, reqs2[1].Body.Messages, 2)
	assert.True(t, strings.HasPrefix(reqs2[1].Body.Messages[0].ID, "turn:turn-9:a1:"))
	assert.True(t, strings.HasSuffix(reqs2[1].Body.Messages[0].ID, ":call:1"))
	assert.Equal(t, "assistant", reqs2[1].Body.Messages[0].Role)
	require.Len(t, reqs2[1].Body.Messages[0].ToolCalls, 1)
	callID := reqs2[1].Body.Messages[0].ToolCalls[0].ID
	assert.True(t, strings.HasPrefix(callID, "turn:turn-9:a1:"))
	assert.True(t, strings.HasSuffix(callID, ":tc:1"))
	assert.Equal(t, "function", reqs2[1].Body.Messages[0].ToolCalls[0].Type)
	assert.Equal(t, "run_command", reqs2[1].Body.Messages[0].ToolCalls[0].Function.Name)
	assert.NotContains(t, reqs2[1].Body.Messages[0].ToolCalls[0].Function.Arguments, "sk-proj-")
	assert.True(t, strings.HasPrefix(reqs2[1].Body.Messages[1].ID, "turn:turn-9:a1:"))
	assert.True(t, strings.HasSuffix(reqs2[1].Body.Messages[1].ID, ":result:1"))
	assert.Equal(t, "tool", reqs2[1].Body.Messages[1].Role)
	assert.Equal(t, callID, reqs2[1].Body.Messages[1].ToolCallID)
	assert.True(t, reqs2[1].Body.Messages[1].IsError)
	assert.NotContains(t, reqs2[1].Body.Messages[1].Content, "sk-proj-")

	assert.True(t, reqs2[2].Body.TurnEnd)
	assert.Equal(t, 3, reqs2[2].Body.AckedThought)
}

func TestThoughtSession_UniqueMessageIDsAcrossResumes(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)

	for range 2 {
		ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
			BaseURL:       hs.srv.URL,
			BankID:        "b1",
			SessionID:     "thread-resume",
			TurnID:        "turn-same",
			Ordinal:       1,
			InitialPrompt: "resume prompt",
			Client:        hs.srv.Client(),
		})
		require.NotNil(t, ts)
		assert.True(t, ts.Enqueue(ThoughtEventRequest{ToolName: "read_file", ToolInput: "a.go", ToolOutput: "ok"}))
		ts.Close(context.Background())
	}

	reqs := hs.requests()
	require.Len(t, reqs, 6)
	seen := make(map[string]struct{}, 6)
	for _, r := range reqs {
		for _, m := range r.Body.Messages {
			_, dup := seen[m.ID]
			assert.False(t, dup, "duplicate message ID across resumed sessions: %s", m.ID)
			seen[m.ID] = struct{}{}
		}
	}
	assert.Len(t, seen, 6)
}

func TestThoughtSession_QueueOverflowAndCancelAbort(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setBlock()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs.srv.URL,
		BankID:        "b1",
		SessionID:     "s1",
		InitialPrompt: "start",
		Client:        hs.srv.Client(),
		Logger:        logger,
	})
	require.NotNil(t, ts)
	// Wait until worker pulls the initial prompt and blocks on the server.
	<-hs.onReq

	accepted := 0
	dropped := 0
	for i := range hindsightThoughtQueueCap + 10 {
		if ts.Enqueue(ThoughtEventRequest{ToolName: "read_file", ToolInput: fmt.Sprintf("i=%d", i)}) {
			accepted++
		} else {
			dropped++
		}
	}
	assert.Equal(t, hindsightThoughtQueueCap, accepted)
	assert.Equal(t, 10, dropped)
	assert.Contains(t, logBuf.String(), "hindsight thought queue full; dropping tool event")

	// Cancel context aborts immediately without sending turn_end.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	ts.Close(cancelCtx)
	assert.Less(t, time.Since(start), time.Second)
	for _, req := range hs.requests() {
		assert.False(t, req.Body.TurnEnd, "canceled close must not send turn_end")
	}
}

func TestThoughtSession_ErrorResponsesAndEmptyBody(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setStatus(http.StatusInternalServerError, `{"error":"boom"}`)

	ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs.srv.URL,
		BankID:        "b1",
		SessionID:     "s1",
		InitialPrompt: "hello",
		Client:        hs.srv.Client(),
	})
	require.NotNil(t, ts)
	<-hs.onReq
	ts.Close(context.Background())

	reqs := hs.requests()
	require.Len(t, reqs, 2)
	// Since first append failed, options must still be sent on the next append.
	require.NotNil(t, reqs[1].Body.Session)
	assert.True(t, reqs[1].Body.Session.Thoughts)
	assert.False(t, reqs[1].Body.Session.Document)

	// Empty 200 body succeeds and marks session options sent, so the next tool event omits session.
	hsEmpty := newFakeHindsightServer(t)
	hsEmpty.setStatus(http.StatusOK, "   ")
	tsEmpty := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hsEmpty.srv.URL,
		BankID:        "b1",
		SessionID:     "s2",
		InitialPrompt: "hi",
		Client:        hsEmpty.srv.Client(),
	})
	require.NotNil(t, tsEmpty)
	assert.True(t, tsEmpty.Enqueue(ThoughtEventRequest{ToolName: "read_file", ToolInput: "a.go", ToolOutput: "ok"}))
	tsEmpty.Close(context.Background())
	emptyReqs := hsEmpty.requests()
	require.Len(t, emptyReqs, 3)
	assert.NotNil(t, emptyReqs[0].Body.Session)
	assert.Nil(t, emptyReqs[1].Body.Session, "blank 2xx response must mark options sent")
	assert.True(t, emptyReqs[2].Body.TurnEnd)

	// Malformed JSON response fails decoding so session options are resent on the next tool event.
	hsBad := newFakeHindsightServer(t)
	hsBad.setStatus(http.StatusOK, "{not json")
	tsBad := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hsBad.srv.URL,
		BankID:        "b1",
		SessionID:     "s3",
		InitialPrompt: "hi",
		Client:        hsBad.srv.Client(),
	})
	require.NotNil(t, tsBad)
	assert.True(t, tsBad.Enqueue(ThoughtEventRequest{ToolName: "read_file", ToolInput: "a.go", ToolOutput: "ok"}))
	tsBad.Close(context.Background())
	badReqs := hsBad.requests()
	require.Len(t, badReqs, 3)
	assert.NotNil(t, badReqs[0].Body.Session)
	assert.NotNil(t, badReqs[1].Body.Session, "malformed JSON must keep optionsSent false")
	assert.True(t, badReqs[2].Body.TurnEnd)

	// Transport failure still allows subsequent appends including turn_end to be attempted.
	var attempts atomic.Int32
	var lastTurnEnd atomic.Bool
	errClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body hindsightSessionAppendRequest
		raw, readErr := io.ReadAll(req.Body)
		assert.NoError(t, readErr)
		if len(bytes.TrimSpace(raw)) > 0 {
			assert.NoError(t, json.Unmarshal(raw, &body))
		}
		attempts.Add(1)
		lastTurnEnd.Store(body.TurnEnd)
		return nil, errors.New("dial failed")
	})}
	tsErr := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       "http://127.0.0.1:1",
		BankID:        "b1",
		SessionID:     "s4",
		InitialPrompt: "hi",
		Client:        errClient,
	})
	require.NotNil(t, tsErr)
	assert.True(t, tsErr.Enqueue(ThoughtEventRequest{ToolName: "read_file", ToolInput: "a.go", ToolOutput: "ok"}))
	tsErr.Close(context.Background())
	assert.Equal(t, int32(3), attempts.Load())
	assert.True(t, lastTurnEnd.Load())
}

func TestThoughtSession_CloseTimeoutBoundsHungServer(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setBlock()

	ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs.srv.URL,
		BankID:        "b1",
		SessionID:     "s-hung",
		InitialPrompt: "start",
		Timeout:       5 * time.Second,
		Client:        hs.srv.Client(),
	})
	require.NotNil(t, ts)
	<-hs.onReq

	start := time.Now()
	ts.Close(context.Background())
	elapsed := time.Since(start)
	assert.Less(t, elapsed, hindsightThoughtCloseTimeout+time.Second)
}

func TestHandleThoughtEvent_HTTPContract(t *testing.T) {
	t.Parallel()

	hs := newFakeHindsightServer(t)
	var hitCount atomic.Int32
	var mu sync.Mutex
	var capturedPayloads []hindsightSessionAppendRequest
	hs.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		var decoded hindsightSessionAppendRequest
		if len(bytes.TrimSpace(raw)) > 0 {
			assert.NoError(t, json.Unmarshal(raw, &decoded))
		}
		mu.Lock()
		capturedPayloads = append(capturedPayloads, decoded)
		mu.Unlock()
		n := hitCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, writeErr := w.Write([]byte(`{"thoughts":[{"seq":1,"number":7,"text":"Use existing helper"}],"checking":false}`))
			assert.NoError(t, writeErr)
			return
		}
		_, writeErr := w.Write([]byte(`{"thoughts":[],"checking":false}`))
		assert.NoError(t, writeErr)
	})

	appCfg := config.NewFromData(&config.ConfigData{
		Hindsight: config.HindsightConfig{
			URL:             hs.srv.URL,
			ThoughtsEnabled: true,
			BankID:          "aerial-default",
		},
	})
	pool := New(appCfg, WorkerPoolConfig{EriHTTPClient: hs.srv.Client()})
	defer pool.Stop()
	mux := http.NewServeMux()
	RegisterThoughtHandler(mux, pool)

	// Method not allowed.
	recGet := httptest.NewRecorder()
	reqGet := httptest.NewRequest(http.MethodGet, ThoughtEventPath, http.NoBody)
	reqGet.RemoteAddr = "127.0.0.1:1234"
	pool.HandleThoughtEvent(recGet, reqGet)
	assert.Equal(t, http.StatusMethodNotAllowed, recGet.Code)

	// Invalid JSON.
	recBadJSON := httptest.NewRecorder()
	reqBadJSON := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{`))
	reqBadJSON.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recBadJSON, reqBadJSON)
	assert.Equal(t, http.StatusBadRequest, recBadJSON.Code)

	// Missing identifiers.
	recMissingID := httptest.NewRecorder()
	reqMissingID := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"tool_name":"read_file"}`))
	reqMissingID.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recMissingID, reqMissingID)
	assert.Equal(t, http.StatusBadRequest, recMissingID.Code)

	// No active turn.
	recMiss := httptest.NewRecorder()
	reqMiss := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"daemon_id":"unknown"}`))
	reqMiss.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recMiss, reqMiss)
	assert.Equal(t, http.StatusNotFound, recMiss.Code)

	// Active turn without ThoughtSession returns empty thoughts.
	teNoThoughts := &turnExecution{pool: pool, activeTurnDaemon: "daemon-off", threadID: "th-off", turnID: "t-off"}
	releaseOff, ok := pool.turns.Begin(context.Background(), "t-off", teNoThoughts)
	require.True(t, ok)
	defer releaseOff()

	recOff := httptest.NewRecorder()
	reqOff := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"daemon_id":"daemon-off","tool_name":"read_file"}`))
	reqOff.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recOff, reqOff)
	assert.Equal(t, http.StatusOK, recOff.Code)
	assert.JSONEq(t, `{"thoughts":[]}`, recOff.Body.String())

	// Active turn with ThoughtSession drains buffered thought and enqueues event non-blockingly.
	teOn := &turnExecution{pool: pool, activeTurnDaemon: "daemon-on", threadID: "th-on", turnID: "t-on"}
	releaseOn, ok := pool.turns.Begin(context.Background(), "t-on", teOn)
	require.True(t, ok)
	defer releaseOn()

	ts := teOn.startThoughtSession(context.Background(), 1, "check repo")
	require.NotNil(t, ts)
	defer ts.Close(context.Background())

	var gotResp ThoughtEventResponse
	require.Eventually(t, func() bool {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"daemon_id":"daemon-on","tool_name":"read_file","tool_input":"README.md","tool_output":"ok"}`))
		req.RemoteAddr = "127.0.0.1:1234"
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			return false
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &gotResp); err != nil {
			return false
		}
		return len(gotResp.Thoughts) > 0
	}, time.Second, 5*time.Millisecond)
	assert.Equal(t, []string{"Hindsight thought #7: Use existing helper"}, gotResp.Thoughts)
	assert.Eventually(t, func() bool {
		return hitCount.Load() >= 2
	}, time.Second, 5*time.Millisecond)

	// Large (~1 MB) tool output is accepted with 200 and truncated server-side to <= 8 KiB.
	bigOut := strings.Repeat("z", 1024*1024)
	largePayload, marshalErr := json.Marshal(ThoughtEventRequest{
		DaemonID:   "daemon-on",
		ToolName:   "run_command",
		ToolInput:  "cat big.log",
		ToolOutput: bigOut,
	})
	require.NoError(t, marshalErr)
	recBig := httptest.NewRecorder()
	reqBig := httptest.NewRequest(http.MethodPost, ThoughtEventPath, bytes.NewReader(largePayload))
	reqBig.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recBig, reqBig)
	assert.Equal(t, http.StatusOK, recBig.Code)

	assert.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range capturedPayloads {
			for _, m := range p.Messages {
				if m.Role == "tool" && strings.HasPrefix(m.Content, "zzz") {
					return len(m.Content) == hindsightThoughtMaxOutputBytes
				}
			}
		}
		return false
	}, time.Second, 5*time.Millisecond)
}

func TestResolveHindsightThoughtsConfig_AndDefaults(t *testing.T) {
	t.Parallel()
	appCfg := config.NewFromData(&config.ConfigData{
		Hindsight: config.HindsightConfig{
			URL:                   "http://127.0.0.1:8888",
			ThoughtsEnabled:       true,
			BankID:                "default-bank",
			EngineeringBankID:     "eng-bank",
			EngineeringChannelIDs: []string{"chan-eng"},

			ThoughtsExcludeDispatchSources: []string{"heartbeat"},
		},
	})
	pool := New(appCfg, WorkerPoolConfig{})

	_, _, okEx := (&turnExecution{pool: pool, effectiveID: "c", threadID: "t", dispatch: &db.Dispatch{Source: " Heartbeat "}}).resolveHindsightThoughtsConfig()
	assert.False(t, okEx)
	_, _, okV := (&turnExecution{pool: pool, effectiveID: "c", threadID: "t", dispatch: &db.Dispatch{Source: "vanadis"}}).resolveHindsightThoughtsConfig()
	assert.True(t, okV)

	teEng := &turnExecution{pool: pool, effectiveID: "chan-eng", threadID: "th-1", turnID: "turn-1"}
	cfg, bank, ok := teEng.resolveHindsightThoughtsConfig()
	assert.True(t, ok)
	assert.Equal(t, "eng-bank", bank)
	assert.True(t, cfg.ThoughtsEnabled)

	// Missing sessionID (both threadID and turnID empty) returns nil.
	assert.Nil(t, (&turnExecution{pool: pool}).startThoughtSession(context.Background(), 1, "hi"))

	// Default client, logger, timeout, and turnID fallback against fake Hindsight server.
	hs := newFakeHindsightServer(t)
	ts := NewThoughtSession(context.Background(), ThoughtSessionConfig{
		BaseURL:       hs.srv.URL,
		BankID:        "b",
		SessionID:     "s",
		InitialPrompt: "hello default",
	})
	require.NotNil(t, ts)
	ts.Close(context.Background())

	reqs := hs.requests()
	require.Len(t, reqs, 2)
	require.Len(t, reqs[0].Body.Messages, 1)
	assert.True(t, strings.HasPrefix(reqs[0].Body.Messages[0].ID, "turn:s:a0:"))
	assert.True(t, strings.HasSuffix(reqs[0].Body.Messages[0].ID, ":user"))
	assert.Equal(t, "hello default", reqs[0].Body.Messages[0].Content)
	assert.True(t, reqs[1].Body.TurnEnd)
}

func TestHandleThoughtEvent_SkipDrainAndDrainOnly(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setResponseQueue(
		`{"thoughts":[{"seq":1,"number":11,"text":"Buffered until PreInvocation"}],"checking":false}`,
		`{"thoughts":[],"checking":false}`,
	)

	appCfg := config.NewFromData(&config.ConfigData{
		Hindsight: config.HindsightConfig{
			URL:             hs.srv.URL,
			ThoughtsEnabled: true,
			BankID:          "aerial-default",
		},
	})
	pool := New(appCfg, WorkerPoolConfig{EriHTTPClient: hs.srv.Client()})
	defer pool.Stop()
	mux := http.NewServeMux()
	RegisterThoughtHandler(mux, pool)

	te := &turnExecution{pool: pool, activeTurnDaemon: "daemon-agy", threadID: "th-agy", turnID: "t-agy"}
	release, ok := pool.turns.Begin(context.Background(), "t-agy", te)
	require.True(t, ok)
	defer release()

	ts := te.startThoughtSession(context.Background(), 1, "initial prompt")
	require.NotNil(t, ts)
	defer ts.Close(context.Background())

	// Wait until the initial prompt response has buffered thought #11.
	require.Eventually(t, func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		return len(ts.buffered) == 1
	}, time.Second, 5*time.Millisecond)

	// 1. skip_drain=true enqueues the tool event without draining the buffered thought.
	recSkip := httptest.NewRecorder()
	reqSkip := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"daemon_id":"daemon-agy","tool_name":"read_file","tool_input":"a.go","tool_output":"ok","skip_drain":true}`))
	reqSkip.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recSkip, reqSkip)
	assert.Equal(t, http.StatusOK, recSkip.Code)
	assert.JSONEq(t, `{"thoughts":[]}`, recSkip.Body.String())

	// Confirm the tool event was forwarded to Hindsight while thought #11 stayed buffered.
	require.Eventually(t, func() bool {
		return len(hs.requests()) >= 2
	}, time.Second, 5*time.Millisecond)

	// 2. drain_only=true drains the buffered thought without enqueuing another tool event.
	recDrain := httptest.NewRecorder()
	reqDrain := httptest.NewRequest(http.MethodPost, ThoughtEventPath, strings.NewReader(`{"daemon_id":"daemon-agy","tool_name":"ignored_tool","drain_only":true}`))
	reqDrain.RemoteAddr = "127.0.0.1:1234"
	mux.ServeHTTP(recDrain, reqDrain)
	assert.Equal(t, http.StatusOK, recDrain.Code)
	var got ThoughtEventResponse
	require.NoError(t, json.Unmarshal(recDrain.Body.Bytes(), &got))
	assert.Equal(t, []string{"Hindsight thought #11: Buffered until PreInvocation"}, got.Thoughts)

	// Flush the async worker queue before checking captured requests so a dropped
	// drain_only guard cannot race past the assertion; the deferred Close is idempotent.
	ts.Close(context.Background())

	var toolNames []string
	for _, r := range hs.requests() {
		for _, m := range r.Body.Messages {
			for _, tc := range m.ToolCalls {
				toolNames = append(toolNames, tc.Function.Name)
			}
		}
	}
	assert.Equal(t, []string{"read_file"}, toolNames)
}
