//go:build restateintegration

package approvals

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/restatetest"
)

type stubCardPoster struct {
	mu    sync.Mutex
	posts []Approval
	edits []Approval
	seq   atomic.Int64
}

func (s *stubCardPoster) PostCard(_ context.Context, a Approval) (string, error) {
	s.mu.Lock()
	s.posts = append(s.posts, a)
	s.mu.Unlock()
	id := s.seq.Add(1)
	return "msg-" + time.Now().Format("150405") + "-" + string(rune('0'+id%10)), nil
}

func (s *stubCardPoster) EditCard(_ context.Context, a Approval) error {
	s.mu.Lock()
	s.edits = append(s.edits, a)
	s.mu.Unlock()
	return nil
}

func (s *stubCardPoster) hasEdit(id, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.edits {
		if e.ID == id && e.Status == status {
			return true
		}
	}
	return false
}

type testMCPStats struct {
	step1Calls       atomic.Int32
	step2RateLimits  atomic.Int32
	rateLimitStep2On atomic.Bool
}

func isStep2ToolCall(body []byte) bool {
	var rpc struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	return json.Unmarshal(body, &rpc) == nil && rpc.Method == "tools/call" && rpc.Params.Name == "step2"
}

func startTestMCPServer(t *testing.T, stats *testMCPStats) *httptest.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-mcp", Version: "1.0"}, nil)
	emptySchema := map[string]any{"type": "object"}
	srv.AddTool(&mcp.Tool{Name: "step1", Description: "first step", InputSchema: emptySchema}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stats.step1Calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "step1-ok"}}}, nil
	})
	srv.AddTool(&mcp.Tool{Name: "step2", Description: "second step", InputSchema: emptySchema}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "step2-ok"}}}, nil
	})
	srv.AddTool(&mcp.Tool{Name: "fail_tool", Description: "always errors", InputSchema: emptySchema}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "boom-tool-error"}}}, nil
	})

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server { return srv }, nil)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Inject a single 429 on the first tools/call to step2 when requested.
		if stats.rateLimitStep2On.Load() && r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err == nil {
				r.Body = io.NopCloser(bytes.NewReader(body))
				if isStep2ToolCall(body) && stats.step2RateLimits.CompareAndSwap(0, 1) {
					w.Header().Set("Retry-After", "0.1")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
			}
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestApprovalRestateAlwaysReplay(t *testing.T) {
	stats := &testMCPStats{}
	stats.rateLimitStep2On.Store(true)
	mcpSrv := startTestMCPServer(t, stats)
	poster := &stubCardPoster{}

	obj := NewApprovalObject(nil, "aerial")
	exec := NewApprovalExecutor(ExecutorConfig{
		AgentName:  "aerial",
		CardPoster: poster,
		ServerResolver: func() map[string]env.ResolvedMCPServer {
			return map[string]env.ResolvedMCPServer{
				"demo": {
					Name:      "demo",
					ServerURL: mcpSrv.URL,
					Policy: env.ServerPolicy{
						UpstreamURL:   mcpSrv.URL,
						DisabledTools: map[string]bool{"blocked_tool": true},
					},
				},
			}
		},
	})

	h := restatetest.StartWithOptions(t, restatetest.Options{
		Env: []string{"RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m"},
	},
		restate.Reflect(obj),
		restate.Reflect(exec),
	)

	objName := ApprovalObjectName("aerial")

	t.Run("Stage and Choose empty-action option", func(t *testing.T) {
		id := "app-empty-1"
		var staged Approval
		status := h.Call(objName, id, "Stage", StageRequest{
			ChannelID: "chan-1",
			Title:     "Dismiss test",
			Options: []ApprovalOption{
				{ID: "dismiss", Label: "Dismiss", Style: StyleSecondary},
			},
		}, &staged)
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, StatusPending, staged.Status)

		// Wait for initial card post to record message_id.
		h.Eventually("card posted", 10*time.Second, func() bool {
			var cur Approval
			return h.Call(objName, id, "Get", nil, &cur) == http.StatusOK && cur.MessageID != ""
		})

		var chosen Approval
		status = h.Call(objName, id, "Choose", ChooseRequest{
			ApprovalID: id,
			OptionID:   "dismiss",
			DecidedBy:  "user-1",
		}, &chosen)
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, StatusCompleted, chosen.Status)
		assert.Empty(t, chosen.Options, "raw options must be scrubbed on terminal state")

		// Subsequent Choose must return 412.
		status = h.Call(objName, id, "Choose", ChooseRequest{
			ApprovalID: id,
			OptionID:   "dismiss",
			DecidedBy:  "user-1",
		}, nil)
		assert.Equal(t, http.StatusPreconditionFailed, status)
	})

	t.Run("Choose multi-step with 429 continuation", func(t *testing.T) {
		id := "app-multi-1"
		var staged Approval
		status := h.Call(objName, id, "Stage", StageRequest{
			ChannelID: "chan-1",
			Title:     "Multi-step test",
			Options: []ApprovalOption{
				{
					ID:    "run",
					Label: "Run",
					Style: StyleSuccess,
					Actions: []ApprovalAction{
						{Server: "demo", Tool: "step1"},
						{Server: "demo", Tool: "step2"},
					},
				},
			},
		}, &staged)
		require.Equal(t, http.StatusOK, status)

		var chosen Approval
		status = h.Call(objName, id, "Choose", ChooseRequest{
			ApprovalID: id,
			OptionID:   "run",
			DecidedBy:  "user-1",
		}, &chosen)
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, StatusExecuting, chosen.Status)

		var final Approval
		h.Eventually("multi-step completed", 15*time.Second, func() bool {
			return h.Call(objName, id, "Get", nil, &final) == http.StatusOK && final.Status == StatusCompleted
		})
		require.Len(t, final.Results, 2)
		assert.True(t, final.Results[0].OK)
		assert.Equal(t, "step1-ok", final.Results[0].Output)
		assert.True(t, final.Results[1].OK)
		assert.Equal(t, "step2-ok", final.Results[1].Output)
		assert.Empty(t, final.Options)
		assert.Equal(t, int32(1), stats.step2RateLimits.Load(), "expected exactly one 429 injection on step2")
		assert.Equal(t, int32(1), stats.step1Calls.Load(), "expected step1 to execute exactly once across 429 continuation")
	})

	t.Run("Terminal failure reports back and never strands executing", func(t *testing.T) {
		testApprovalTerminalFailure(t, h, objName, stats)
	})

	t.Run("Cancel pending approval", func(t *testing.T) {
		testApprovalCancelAndExpire(t, h, objName, poster)
	})

	t.Run("Delayed execution fires and cancel prevents firing", func(t *testing.T) {
		testApprovalDelayedExecution(t, h, objName, poster)
	})
}

func testApprovalTerminalFailure(t *testing.T, h *restatetest.Harness, objName string, stats *testMCPStats) {
	t.Helper()
	stats.rateLimitStep2On.Store(false)
	id := "app-fail-1"
	var staged Approval
	status := h.Call(objName, id, "Stage", StageRequest{
		ChannelID: "chan-1",
		Title:     "Fail test",
		Options: []ApprovalOption{
			{
				ID:    "run",
				Label: "Run",
				Style: StyleDanger,
				Actions: []ApprovalAction{
					{Server: "demo", Tool: "step1"},
					{Server: "demo", Tool: "fail_tool"},
				},
			},
		},
	}, &staged)
	require.Equal(t, http.StatusOK, status)

	status = h.Call(objName, id, "Choose", ChooseRequest{
		ApprovalID: id,
		OptionID:   "run",
		DecidedBy:  "user-1",
	}, nil)
	require.Equal(t, http.StatusOK, status)

	var final Approval
	h.Eventually("failed outcome recorded", 15*time.Second, func() bool {
		return h.Call(objName, id, "Get", nil, &final) == http.StatusOK && final.Status == StatusFailed
	})
	require.Len(t, final.Results, 2)
	assert.True(t, final.Results[0].OK)
	assert.False(t, final.Results[1].OK)
	assert.Contains(t, final.ErrorMessage, "boom-tool-error")
}

func testApprovalCancelAndExpire(t *testing.T, h *restatetest.Harness, objName string, poster *stubCardPoster) {
	t.Helper()

	id := "app-cancel-1"
	status := h.Call(objName, id, "Stage", StageRequest{
		ChannelID: "chan-1",
		Title:     "Cancel test",
		Options:   []ApprovalOption{{ID: "ok", Label: "OK"}},
	}, nil)
	require.Equal(t, http.StatusOK, status)

	var cancelled Approval
	status = h.Call(objName, id, "Cancel", CancelRequest{
		ApprovalID: id,
		DecidedBy:  "admin",
		Reason:     "no longer needed",
	}, &cancelled)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, StatusCancelled, cancelled.Status)
	assert.Empty(t, cancelled.Options)

	expID := "app-expire-1"
	status = h.Call(objName, expID, "Stage", StageRequest{
		ChannelID:  "chan-1",
		Title:      "Expire test",
		TTLSeconds: 1,
		Options:    []ApprovalOption{{ID: "ok", Label: "OK"}},
	}, nil)
	require.Equal(t, http.StatusOK, status)

	var expired Approval
	h.Eventually("expired by TTL", 10*time.Second, func() bool {
		return h.Call(objName, expID, "Get", nil, &expired) == http.StatusOK && expired.Status == StatusExpired
	})
	assert.Empty(t, expired.Options)
	h.Eventually("cancelled card edited", 10*time.Second, func() bool {
		return poster.hasEdit(id, StatusCancelled)
	})
	h.Eventually("expired card edited", 10*time.Second, func() bool {
		return poster.hasEdit(expID, StatusExpired)
	})
}

func testApprovalDelayedExecution(t *testing.T, h *restatetest.Harness, objName string, poster *stubCardPoster) {
	t.Helper()

	execID := "app-delay-fire-1"
	status := h.Call(objName, execID, "Stage", StageRequest{
		ChannelID: "chan-1",
		Title:     "Delayed execute test",
		Options: []ApprovalOption{
			{
				ID:           "run_later",
				Label:        "Run in 1s",
				Style:        StyleSuccess,
				DelaySeconds: 1,
				Actions:      []ApprovalAction{{Server: "demo", Tool: "step2"}},
			},
		},
	}, nil)
	require.Equal(t, http.StatusOK, status)

	var scheduled Approval
	status = h.Call(objName, execID, "Choose", ChooseRequest{
		ApprovalID: execID,
		OptionID:   "run_later",
		DecidedBy:  "user-1",
	}, &scheduled)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, StatusScheduled, scheduled.Status)
	require.NotNil(t, scheduled.ScheduledFor)
	assert.Len(t, scheduled.Options, 1)

	var final Approval
	h.Eventually("delayed approval completed", 15*time.Second, func() bool {
		return h.Call(objName, execID, "Get", nil, &final) == http.StatusOK && final.Status == StatusCompleted
	})
	require.Len(t, final.Results, 1)
	assert.True(t, final.Results[0].OK)
	assert.Equal(t, "step2-ok", final.Results[0].Output)
	assert.Empty(t, final.Options)

	cancelID := "app-delay-cancel-1"
	status = h.Call(objName, cancelID, "Stage", StageRequest{
		ChannelID: "chan-1",
		Title:     "Delayed cancel test",
		Options: []ApprovalOption{
			{
				ID:           "run_later",
				Label:        "Run in 2s",
				Style:        StyleDanger,
				DelaySeconds: 2,
				Actions:      []ApprovalAction{{Server: "demo", Tool: "step2"}},
			},
		},
	}, nil)
	require.Equal(t, http.StatusOK, status)

	status = h.Call(objName, cancelID, "Choose", ChooseRequest{
		ApprovalID: cancelID,
		OptionID:   "run_later",
		DecidedBy:  "user-1",
	}, &scheduled)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, StatusScheduled, scheduled.Status)

	var cancelled Approval
	status = h.Call(objName, cancelID, "Cancel", CancelRequest{
		ApprovalID: cancelID,
		DecidedBy:  "admin",
		Reason:     "abort delayed action",
	}, &cancelled)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, StatusCancelled, cancelled.Status)
	assert.Empty(t, cancelled.Options)

	// Explicit stale FireScheduled must no-op and keep approval cancelled.
	status = h.Call(objName, cancelID, "FireScheduled", FireScheduledRequest{Generation: scheduled.Generation}, nil)
	require.Equal(t, http.StatusOK, status)

	var check Approval
	status = h.Call(objName, cancelID, "Get", nil, &check)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, StatusCancelled, check.Status)
	assert.Empty(t, check.Results)

	h.Eventually("scheduled cancel card edited", 10*time.Second, func() bool {
		return poster.hasEdit(cancelID, StatusCancelled)
	})
}
