package approvals

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/env"
)

func TestApprovalServiceNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "ApprovalObject", ApprovalObjectName(""))
	assert.Equal(t, "ApprovalObject", ApprovalObjectName("aerial"))
	assert.Equal(t, "ApprovalObject-alpha", ApprovalObjectName("alpha"))

	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName(""))
	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName("aerial"))
	assert.Equal(t, "ApprovalExecutor-alpha", ApprovalExecutorName("alpha"))
}

func TestClassifyStoreError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		err      error
		terminal bool
	}{
		{"nil", nil, false},
		{"generic", errors.New("connection refused"), false},
		{"undefined_column_retryable", &pgconn.PgError{Code: "42703"}, false},
		{"undefined_table_retryable", &pgconn.PgError{Code: "42P01"}, false},
		{"syntax_error_terminal", &pgconn.PgError{Code: "42601"}, true},
		{"data_exception_terminal", &pgconn.PgError{Code: "22P02"}, true},
		{"unique_violation_terminal", &pgconn.PgError{Code: "23505"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := classifyStoreError(tc.err)
			if tc.err == nil {
				assert.NoError(t, out)
				return
			}
			assert.Equal(t, tc.terminal, restate.IsTerminalError(out))
		})
	}
}

func TestApprovalRoundTripper_AuthAndStatusHandling(t *testing.T) {
	t.Parallel()

	tokFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokFile, []byte("sa-secret-token\n"), 0o600))

	exec := NewApprovalExecutor(ExecutorConfig{
		AgentName: "aerial",
		TokenPath: tokFile,
	})

	t.Run("injects bearer and X-Aerial-Approved on internal host when Authorization empty", func(t *testing.T) {
		t.Parallel()
		var gotAuth, gotApproved string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotApproved = r.Header.Get(env.HeaderAerialApproved)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClientWithHooks(nil, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, "Bearer sa-secret-token", gotAuth)
		assert.Equal(t, "true", gotApproved)
	})

	t.Run("preserves existing Authorization header and still injects X-Aerial-Approved on internal host", func(t *testing.T) {
		t.Parallel()
		var gotAuth, gotApproved string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotApproved = r.Header.Get(env.HeaderAerialApproved)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClientWithHooks(nil, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer caller-token")
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, "Bearer caller-token", gotAuth)
		assert.Equal(t, "true", gotApproved)
	})

	t.Run("never injects bearer or X-Aerial-Approved on external host", func(t *testing.T) {
		t.Parallel()
		u, err := url.Parse("https://api.example.com/mcp")
		require.NoError(t, err)
		assert.False(t, exec.shouldInjectBearer(u))

		var gotAuth, gotApproved string
		rt := &approvalRoundTripper{
			base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				gotAuth = r.Header.Get("Authorization")
				gotApproved = r.Header.Get(env.HeaderAerialApproved)
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			}),
			shouldInjectAuth: exec.shouldInjectBearer,
			bearerToken:      func() string { return "sa-secret-token" },
		}
		extReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, u.String(), http.NoBody)
		require.NoError(t, err)
		resp, err := rt.RoundTrip(extReq)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Empty(t, gotAuth)
		assert.Empty(t, gotApproved)

		for _, internal := range []string{
			"http://ha-mcp.aerial/mcp",
			"http://service.default.svc.cluster.local:8080/mcp",
			"http://foo.lan/mcp",
			"http://localhost:9000/mcp",
			"http://127.0.0.1:9000/mcp",
		} {
			iu, parseErr := url.Parse(internal)
			require.NoError(t, parseErr)
			assert.True(t, exec.shouldInjectBearer(iu), "expected internal host for %s", internal)
		}
	})

	t.Run("intercepts 429 with Retry-After into RateLimitError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClientWithHooks(nil, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		var rl *RateLimitError
		require.ErrorAs(t, err, &rl)
		assert.Equal(t, 2*time.Second, rl.RetryAfter)
	})

	t.Run("intercepts 4xx into UpstreamStatusError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "forbidden action", http.StatusForbidden)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClientWithHooks(nil, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		var statusErr *UpstreamStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusForbidden, statusErr.StatusCode)
		assert.Contains(t, statusErr.Body, "forbidden action")
		assert.True(t, isTerminalMCPError(err))
	})

	t.Run("passes through 404 with Mcp-Session-Id for session re-init", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "session gone")
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClientWithHooks(nil, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Mcp-Session-Id", "sess-123")
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

func TestExecute_PostSendStreamDropIsTerminal(t *testing.T) {
	t.Parallel()
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "drop-mcp", Version: "1.0"}, nil)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server { return mcpSrv }, nil)

	var toolCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isToolsCallRequest(r) {
			toolCalls.Add(1)
			// Flush SSE headers and immediately terminate without a JSON-RPC response.
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer ts.Close()

	exec := NewApprovalExecutor(ExecutorConfig{
		AgentName: "aerial",
		ServerResolver: func() map[string]env.ResolvedMCPServer {
			return map[string]env.ResolvedMCPServer{
				"demo": {Name: "demo", ServerURL: ts.URL, Policy: env.ServerPolicy{UpstreamURL: ts.URL}},
			}
		},
	})

	kv := &memApprovalKV{}
	ctx := restate.WithMockContext(newApprovalMockCtx(t, "app-drop", kv, nil))
	_, err := exec.Execute(ctx, ExecuteRequest{
		ApprovalID: "app-drop",
		Agent:      "aerial",
		Generation: 2,
		Actions:    []ApprovalAction{{Server: "demo", Tool: "non_idempotent"}},
	})
	require.NoError(t, err, "lost response after tools/call send must be terminal, not retryable")
	assert.Equal(t, int32(1), toolCalls.Load())
	sends := kv.takeSends()
	require.Len(t, sends, 1)
	assert.Equal(t, "OnExecutionOutcome", sends[0].handler)
	outcome, ok := sends[0].payload.(ExecutionOutcomeRequest)
	require.True(t, ok)
	assert.Equal(t, StatusFailed, outcome.Status)
	assert.Contains(t, outcome.ErrorMessage, "outcome unknown after send")

	// Explicit HTTP 503 on tools/call remains retryable (returns error instead of terminal outcome).
	ts503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isToolsCallRequest(r) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer ts503.Close()

	exec503 := NewApprovalExecutor(ExecutorConfig{
		AgentName: "aerial",
		ServerResolver: func() map[string]env.ResolvedMCPServer {
			return map[string]env.ResolvedMCPServer{
				"demo": {Name: "demo", ServerURL: ts503.URL, Policy: env.ServerPolicy{UpstreamURL: ts503.URL}},
			}
		},
	})
	kv503 := &memApprovalKV{}
	ctx503 := restate.WithMockContext(newApprovalMockCtx(t, "app-503", kv503, nil))
	_, err = exec503.Execute(ctx503, ExecuteRequest{
		ApprovalID: "app-503",
		Agent:      "aerial",
		Generation: 2,
		Actions:    []ApprovalAction{{Server: "demo", Tool: "non_idempotent"}},
	})
	require.Error(t, err, "HTTP 503 on tools/call must remain retryable")
	assert.Empty(t, kv503.takeSends())
}

type advancingCardPoster struct {
	edits int
	state *Approval
}

func (*advancingCardPoster) PostCard(_ context.Context, _ Approval) (string, error) {
	return "m1", nil
}

func (p *advancingCardPoster) EditCard(_ context.Context, _ Approval) error {
	p.edits++
	p.state.Generation = 3
	p.state.Status = StatusCompleted
	return nil
}

func TestSyncCardEdit_ReSyncsWhenGenerationAdvances(t *testing.T) {
	t.Parallel()
	kv := &memApprovalKV{}
	live := &Approval{ID: "app-race", ChannelID: "c1", MessageID: "m1", Status: StatusExecuting, Generation: 2}
	poster := &advancingCardPoster{state: live}
	mc := newApprovalMockCtx(t, "app-race", kv, live)
	exec := NewApprovalExecutor(ExecutorConfig{AgentName: "aerial", CardPoster: poster})
	_, err := exec.SyncCard(restate.WithMockContext(mc), SyncCardRequest{
		Approval:   Approval{ID: "app-race", ChannelID: "c1", MessageID: "m1", Status: StatusExecuting},
		Generation: 2,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, poster.edits)
	sends := kv.takeSends()
	require.Len(t, sends, 1)
	assert.Equal(t, "SyncCard", sends[0].handler)
	syncReq, ok := sends[0].payload.(SyncCardRequest)
	require.True(t, ok)
	assert.Equal(t, 3, syncReq.Generation)
	assert.Equal(t, StatusCompleted, syncReq.Approval.Status)
}

func TestSanitizePGTextAndOutcomeTerminalDBError(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "", sanitizePGText(""))
	assert.Equal(t, "hello world", sanitizePGText("hello\x00 \xffworld"))

	sanitized := sanitizeResults([]ActionResult{{Output: "ok\x00\xff", Error: "bad\x00"}})
	require.Len(t, sanitized, 1)
	assert.Equal(t, "ok", sanitized[0].Output)
	assert.Equal(t, "bad", sanitized[0].Error)

	// Terminal PG error in OnExecutionOutcome must not strand the object in executing.
	termStore := errStore{err: &pgconn.PgError{Code: "22021"}}
	obj := NewApprovalObject(termStore, "aerial")
	kv := &memApprovalKV{
		has: true,
		state: approvalState{
			Initialized: true,
			Approval: Approval{
				ID:         "app-term-pg",
				ChannelID:  "c1",
				MessageID:  "m1",
				Status:     StatusExecuting,
				Generation: 2,
			},
		},
	}
	ctx := restate.WithMockContext(newApprovalMockCtx(t, "app-term-pg", kv, nil))
	_, err := obj.OnExecutionOutcome(ctx, ExecutionOutcomeRequest{
		Generation: 2,
		Status:     StatusCompleted,
		Results:    []ActionResult{{Server: "s", Tool: "t", OK: true, Output: "out\x00"}},
	})
	require.NoError(t, err)
	assert.Equal(t, StatusCompleted, kv.state.Status)
	assert.Equal(t, "out", kv.state.Results[0].Output)
}

func TestApprovalObject_StoreErrorsPropagate(t *testing.T) {
	t.Parallel()
	boom := errors.New("db down")
	badObj := NewApprovalObject(errStore{err: boom}, "aerial")

	kv := &memApprovalKV{}
	ctx := restate.WithMockContext(newApprovalMockCtx(t, "app-err", kv, nil))
	_, err := badObj.Stage(ctx, StageRequest{
		ChannelID: "c1",
		Title:     "T",
		Options:   []ApprovalOption{{ID: "ok", Label: "OK"}},
	})
	require.Error(t, err)

	// Seed pending state in kv to exercise OnCardPosted, Choose, Cancel, Expire, FireScheduled, OnExecutionOutcome store errors.
	seeded := Approval{
		ID:         "app-err",
		ChannelID:  "c1",
		Status:     StatusPending,
		Generation: 1,
		Options: []ApprovalOption{
			{ID: "empty", Label: "Empty"},
			{ID: "act", Label: "Act", Actions: []ApprovalAction{{Server: "s", Tool: "t"}}},
			{ID: "dly", Label: "Delayed", DelaySeconds: 60, Actions: []ApprovalAction{{Server: "s", Tool: "t"}}},
			{ID: "dly_wake", Label: "Delayed Wake", DelaySeconds: 60, WakePrompt: "wake later"},
		},
	}
	kv.state = approvalState{Approval: seeded, Initialized: true}
	kv.has = true

	_, err = badObj.OnCardPosted(ctx, CardPostedRequest{MessageID: "m1", Generation: 1})
	require.Error(t, err)
	_, err = badObj.Choose(ctx, ChooseRequest{OptionID: "empty", DecidedBy: "a"})
	require.Error(t, err)
	_, err = badObj.Choose(ctx, ChooseRequest{OptionID: "act", DecidedBy: "a"})
	require.Error(t, err)
	_, err = badObj.Choose(ctx, ChooseRequest{OptionID: "dly", DecidedBy: "a"})
	require.Error(t, err)
	_, err = badObj.Cancel(ctx, CancelRequest{DecidedBy: "a"})
	require.Error(t, err)
	_, err = badObj.Expire(ctx, ExpireRequest{Generation: 1})
	require.Error(t, err)

	kv.state.Status = StatusScheduled
	kv.state.ChosenOptionID = "dly"
	_, err = badObj.FireScheduled(ctx, FireScheduledRequest{Generation: 1})
	require.Error(t, err)
	kv.state.ChosenOptionID = "dly_wake"
	_, err = badObj.FireScheduled(ctx, FireScheduledRequest{Generation: 1})
	require.Error(t, err)

	kv.state.Status = StatusExecuting
	_, err = badObj.OnExecutionOutcome(ctx, ExecutionOutcomeRequest{Generation: 1, Status: StatusCompleted})
	require.Error(t, err)
}

func TestApprovalObject_DelayedActionExecution(t *testing.T) {
	t.Parallel()

	obj := NewApprovalObject(noopStore{}, "aerial")
	kv := &memApprovalKV{}
	ctx := restate.WithMockContext(newApprovalMockCtx(t, "appr-delay-act", kv, nil))

	// Uninitialized FireScheduled is a clean no-op.
	_, err := obj.FireScheduled(ctx, FireScheduledRequest{Generation: 1})
	require.NoError(t, err)
	assert.Empty(t, kv.takeSends())

	_, err = obj.Stage(ctx, StageRequest{
		ChannelID: "chan-1",
		Title:     "Delayed action",
		Options: []ApprovalOption{
			{
				ID:           "approve_later",
				Label:        "Approve in 2m",
				Style:        StyleSuccess,
				DelaySeconds: 120,
				WakePrompt:   "verify afterward",
				Actions:      []ApprovalAction{{Server: "demo", Tool: "run"}},
			},
		},
	})
	require.NoError(t, err)
	_, err = obj.OnCardPosted(ctx, CardPostedRequest{MessageID: "msg-1", Generation: 1})
	require.NoError(t, err)
	kv.takeSends()

	sched, err := obj.Choose(ctx, ChooseRequest{OptionID: "approve_later", DecidedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, sched.Status)
	assert.Equal(t, 2, sched.Generation)
	require.NotNil(t, sched.ScheduledFor)
	require.NotNil(t, sched.DecidedAt)
	assert.Equal(t, sched.DecidedAt.Add(120*time.Second), *sched.ScheduledFor)
	require.Len(t, sched.Options, 1, "options must be retained until FireScheduled executes")

	sends := kv.takeSends()
	require.Len(t, sends, 2)
	assert.Equal(t, "FireScheduled", sends[0].handler)
	assert.True(t, sends[0].delayed)
	fireReq, ok := sends[0].payload.(FireScheduledRequest)
	require.True(t, ok)
	assert.Equal(t, 2, fireReq.Generation)
	assert.Equal(t, "SyncCard", sends[1].handler)

	// Choose while scheduled returns 412.
	_, err = obj.Choose(ctx, ChooseRequest{OptionID: "approve_later", DecidedBy: "admin"})
	require.Error(t, err)
	assert.Equal(t, restate.Code(http.StatusPreconditionFailed), restate.AsTerminalError(err).Code())

	// Expire while scheduled is a no-op.
	stillSched, err := obj.Expire(ctx, ExpireRequest{Generation: 1})
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, stillSched.Status)

	// FireScheduled with stale generation is a no-op.
	_, err = obj.FireScheduled(ctx, FireScheduledRequest{Generation: 1})
	require.NoError(t, err)
	assert.Empty(t, kv.takeSends())
	got, err := obj.Get(ctx, restate.Void{})
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, got.Status)

	// Matching FireScheduled transitions to executing and dispatches Execute + SyncCard.
	_, err = obj.FireScheduled(ctx, FireScheduledRequest{Generation: 2})
	require.NoError(t, err)
	got, err = obj.Get(ctx, restate.Void{})
	require.NoError(t, err)
	assert.Equal(t, StatusExecuting, got.Status)
	assert.Equal(t, 3, got.Generation)

	fireSends := kv.takeSends()
	require.Len(t, fireSends, 2)
	assert.Equal(t, "Execute", fireSends[0].handler)
	execReq, ok := fireSends[0].payload.(ExecuteRequest)
	require.True(t, ok)
	assert.Equal(t, 3, execReq.Generation)
	assert.Equal(t, "verify afterward", execReq.WakePrompt)
	assert.Len(t, execReq.Actions, 1)
	assert.Equal(t, "SyncCard", fireSends[1].handler)
}

func TestApprovalObject_DelayedWakePromptAndCancel(t *testing.T) {
	t.Parallel()

	obj := NewApprovalObject(noopStore{}, "aerial")

	// Wake-prompt-only delayed option completes and enqueues ThreadSession wake when fired.
	kvWake := &memApprovalKV{}
	ctxWake := restate.WithMockContext(newApprovalMockCtx(t, "appr-delay-wake", kvWake, nil))
	_, err := obj.Stage(ctxWake, StageRequest{
		ChannelID: "chan-wake",
		Title:     "Delayed wake",
		Options: []ApprovalOption{
			{ID: "remind", Label: "Remind", DelaySeconds: 60, WakePrompt: "follow up now"},
		},
	})
	require.NoError(t, err)
	_, err = obj.OnCardPosted(ctxWake, CardPostedRequest{MessageID: "msg-w", Generation: 1})
	require.NoError(t, err)
	kvWake.takeSends()

	sched, err := obj.Choose(ctxWake, ChooseRequest{OptionID: "remind", DecidedBy: "admin", SkipInitialCardSync: true})
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, sched.Status)
	chooseSends := kvWake.takeSends()
	require.Len(t, chooseSends, 1)
	assert.Equal(t, "FireScheduled", chooseSends[0].handler)

	_, err = obj.FireScheduled(ctxWake, FireScheduledRequest{Generation: sched.Generation})
	require.NoError(t, err)
	done, err := obj.Get(ctxWake, restate.Void{})
	require.NoError(t, err)
	assert.Equal(t, StatusCompleted, done.Status)
	assert.Equal(t, 3, done.Generation)
	assert.Empty(t, done.Options)

	wakeSends := kvWake.takeSends()
	require.Len(t, wakeSends, 2)
	assert.Equal(t, "SyncCard", wakeSends[0].handler)
	assert.Equal(t, "ThreadSession", wakeSends[1].service)
	assert.Equal(t, "Enqueue", wakeSends[1].handler)

	// Cancel while scheduled scrubs options, increments generation, and makes FireScheduled no-op.
	kvCancel := &memApprovalKV{}
	ctxCancel := restate.WithMockContext(newApprovalMockCtx(t, "appr-delay-cancel", kvCancel, nil))
	_, err = obj.Stage(ctxCancel, StageRequest{
		ChannelID: "chan-c",
		Title:     "Cancel scheduled",
		Options: []ApprovalOption{
			{ID: "later", Label: "Later", DelaySeconds: 300, Actions: []ApprovalAction{{Server: "demo", Tool: "run"}}},
		},
	})
	require.NoError(t, err)
	_, err = obj.OnCardPosted(ctxCancel, CardPostedRequest{MessageID: "msg-c", Generation: 1})
	require.NoError(t, err)
	schedCancel, err := obj.Choose(ctxCancel, ChooseRequest{OptionID: "later", DecidedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, StatusScheduled, schedCancel.Status)
	kvCancel.takeSends()

	cancelled, err := obj.Cancel(ctxCancel, CancelRequest{DecidedBy: "admin", Reason: "changed mind"})
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, cancelled.Status)
	assert.Equal(t, 3, cancelled.Generation)
	assert.Empty(t, cancelled.Options)
	cancelSends := kvCancel.takeSends()
	require.Len(t, cancelSends, 1)
	assert.Equal(t, "SyncCard", cancelSends[0].handler)

	_, err = obj.FireScheduled(ctxCancel, FireScheduledRequest{Generation: schedCancel.Generation})
	require.NoError(t, err)
	assert.Empty(t, kvCancel.takeSends())
	stillCancelled, err := obj.Get(ctxCancel, restate.Void{})
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, stillCancelled.Status)

	// Corrupted scheduled state with missing option returns terminal 412.
	kvCorrupt := &memApprovalKV{
		has: true,
		state: approvalState{
			Initialized: true,
			Approval: Approval{
				ID:             "appr-delay-corrupt",
				Status:         StatusScheduled,
				Generation:     2,
				ChosenOptionID: "missing",
			},
		},
	}
	ctxCorrupt := restate.WithMockContext(newApprovalMockCtx(t, "appr-delay-corrupt", kvCorrupt, nil))
	_, err = obj.FireScheduled(ctxCorrupt, FireScheduledRequest{Generation: 2})
	require.Error(t, err)
	assert.Equal(t, restate.Code(http.StatusPreconditionFailed), restate.AsTerminalError(err).Code())
}
