package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type partsArgs struct {
	Parts []string `json:"parts"`
	Fail  bool     `json:"fail,omitempty"`
}

// testMCPServer is an in-process go-sdk streamable server with one "echo"
// tool. It counts initialize requests so tests can see session reuse.
type testMCPServer struct {
	*httptest.Server

	srv   *mcp.Server
	inits atomic.Int32
}

func newTestMCPServer(t *testing.T) *testMCPServer {
	t.Helper()
	ts := &testMCPServer{srv: mcp.NewServer(&mcp.Implementation{Name: "test-mcp", Version: "1.0"}, nil)}
	mcp.AddTool(ts.srv, &mcp.Tool{Name: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
		content := make([]mcp.Content, 0, len(args.Parts))
		for _, p := range args.Parts {
			content = append(content, &mcp.TextContent{Text: p})
		}
		return &mcp.CallToolResult{IsError: args.Fail, Content: content}, nil, nil
	})
	ts.srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "initialize" {
				ts.inits.Add(1)
			}
			return next(ctx, method, req)
		}
	})
	ts.Server = httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ts.srv }, nil))
	t.Cleanup(ts.Close)
	return ts
}

// forgetSessions closes every server-side session, so the next request with
// an old session ID gets 404 session not found.
func (s *testMCPServer) forgetSessions() {
	for ss := range s.srv.Sessions() {
		_ = ss.Close()
	}
}

func closedEndpoint() string {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	return dead.URL
}

func primeClientSession(t *testing.T, c *Client, tool string) {
	t.Helper()
	_, err := c.CallTool(context.Background(), tool, map[string]any{"parts": []string{"first"}})
	if tool == "missing" {
		require.Error(t, err, "expected missing prime tool to fail")
	} else {
		require.NoError(t, err, "unexpected prime tool error")
	}
}

func TestClientCallTool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		closed       bool
		primeTool    string
		forget       bool
		tool         string
		args         map[string]any
		wantText     string
		wantErr      string
		wantInits    int32
		wantSessions int
	}{
		{name: "text result", tool: "echo", args: map[string]any{"parts": []string{"ok"}}, wantText: "ok", wantInits: 1, wantSessions: 1},
		{name: "multi-part text joins with newline and skips empty blocks", tool: "echo", args: map[string]any{"parts": []string{"Line 1", "", "Line 2"}}, wantText: "Line 1\nLine 2", wantInits: 1, wantSessions: 1},
		{name: "isError result becomes an error carrying its text", tool: "echo", args: map[string]any{"parts": []string{"quota exceeded"}, "fail": true}, wantErr: "tool returned error: quota exceeded", wantInits: 1, wantSessions: 1},
		{name: "unknown tool jsonrpc error keeps the session", tool: "missing", wantErr: "failed to call tool missing", wantInits: 1, wantSessions: 1},
		{name: "closed endpoint fails session init", closed: true, tool: "echo", wantErr: "session init failed", wantInits: 0, wantSessions: 0},
		{name: "session reused across calls", primeTool: "echo", tool: "echo", args: map[string]any{"parts": []string{"again"}}, wantText: "again", wantInits: 1, wantSessions: 1},
		{name: "jsonrpc error session reused by next call", primeTool: "missing", tool: "echo", args: map[string]any{"parts": []string{"still here"}}, wantText: "still here", wantInits: 1, wantSessions: 1},
		{name: "forgotten session retried exactly once", primeTool: "echo", forget: true, tool: "echo", args: map[string]any{"parts": []string{"back"}}, wantText: "back", wantInits: 2, wantSessions: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestMCPServer(t)
			endpoint := srv.URL
			if tc.closed {
				endpoint = closedEndpoint()
			}
			c := NewClient(endpoint, "test-client", nil)
			t.Cleanup(func() { _ = c.Close() })
			ctx := context.Background()
			if tc.primeTool != "" {
				primeClientSession(t, c, tc.primeTool)
			}
			if tc.forget {
				srv.forgetSessions()
			}
			got, err := c.CallTool(ctx, tc.tool, tc.args)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "CallTool()")
			} else {
				require.NoError(t, err, "CallTool()")
				require.Equal(t, tc.wantText, got, "CallTool()")
			}
			assert.Equal(t, tc.wantInits, srv.inits.Load(), "initialize count")
			sessions := 0
			for range srv.srv.Sessions() {
				sessions++
			}
			assert.Equal(t, tc.wantSessions, sessions, "live server sessions")
		})
	}
}

func TestClientClose(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		callFirst          bool
		wantInitsAfterNext int32
	}{
		{name: "without a session is a no-op", callFirst: false, wantInitsAfterNext: 1},
		{name: "with a session ends it so the next call reconnects", callFirst: true, wantInitsAfterNext: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestMCPServer(t)
			c := NewClient(srv.URL, "test-client", srv.Client())
			t.Cleanup(func() { _ = c.Close() })
			ctx := context.Background()
			if tc.callFirst {
				_, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"x"}})
				require.NoError(t, err, "CallTool()")
			}
			require.NoError(t, c.Close(), "Close()")
			require.NoError(t, c.Close(), "second Close()")
			got, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"y"}})
			require.NoError(t, err, "CallTool() after Close")
			require.Equal(t, "y", got, "CallTool() after Close")
			assert.Equal(t, tc.wantInitsAfterNext, srv.inits.Load(), "initialize count")
		})
	}
}

func assertToolsResult(t *testing.T, got []*mcp.Tool, err error, wantTools []string, wantErr string) {
	t.Helper()
	if wantErr != "" {
		require.ErrorContains(t, err, wantErr, "ListTools()")
		return
	}
	require.NoError(t, err, "ListTools()")
	require.Len(t, got, len(wantTools), "ListTools()")
	for i, want := range wantTools {
		assert.Equal(t, want, got[i].Name, "tools[%d].Name", i)
	}
}

func TestClientListTools(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		closed    bool
		prime     bool
		forget    bool
		wantTools []string
		wantErr   string
		wantInits int32
	}{
		{name: "lists tools on fresh session", wantTools: []string{"echo"}, wantInits: 1},
		{name: "reuses cached session", prime: true, wantTools: []string{"echo"}, wantInits: 1},
		{name: "reconnects once on forgotten session", prime: true, forget: true, wantTools: []string{"echo"}, wantInits: 2},
		{name: "closed endpoint fails session init", closed: true, wantErr: "session init failed", wantInits: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestMCPServer(t)
			endpoint := srv.URL
			if tc.closed {
				endpoint = closedEndpoint()
			}
			c := NewClient(endpoint, "test-client", nil)
			t.Cleanup(func() { _ = c.Close() })
			ctx := context.Background()
			if tc.prime {
				_, err := c.ListTools(ctx)
				require.NoError(t, err, "prime ListTools()")
			}
			if tc.forget {
				srv.forgetSessions()
			}
			got, err := c.ListTools(ctx)
			assertToolsResult(t, got, err, tc.wantTools, tc.wantErr)
			assert.Equal(t, tc.wantInits, srv.inits.Load(), "initialize count")
		})
	}
}

func TestClientWithHeaders(t *testing.T) {
	t.Parallel()
	srv := mcp.NewServer(&mcp.Implementation{Name: "hdr-mcp", Version: "1.0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "ping"}, func(_ context.Context, _ *mcp.CallToolRequest, _ partsArgs) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)

	var gotAuth, gotCustom, gotContentType atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		gotCustom.Store(r.Header.Get("X-Custom"))
		gotContentType.Store(r.Header.Get("Content-Type"))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	baseClient := ts.Client()
	origTransport := baseClient.Transport

	headers := map[string]string{"Authorization": "Bearer secret", "X-Custom": "val", "Content-Type": "text/plain"}
	c := NewClient(ts.URL, "test-client", baseClient, WithHeaders(headers))
	t.Cleanup(func() { _ = c.Close() })

	require.Same(t, origTransport, baseClient.Transport, "caller http.Client.Transport was mutated")

	got, err := c.CallTool(context.Background(), "ping", map[string]any{"parts": []string{"x"}})
	require.NoError(t, err, "CallTool()")
	require.Equal(t, "pong", got, "CallTool()")
	auth, _ := gotAuth.Load().(string)
	assert.Equal(t, "Bearer secret", auth, "Authorization")
	custom, _ := gotCustom.Load().(string)
	assert.Equal(t, "val", custom, "X-Custom")
	ct, _ := gotContentType.Load().(string)
	assert.NotEqual(t, "text/plain", ct, "Content-Type was overwritten")
}

func TestClientWithHeaders_CrossHostRedirectStripsHeaders(t *testing.T) {
	t.Parallel()

	var targetAuth, targetCustom atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetAuth.Store(r.Header.Get("Authorization"))
		targetCustom.Store(r.Header.Get("X-Custom"))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(origin.Close)

	c := NewClient(origin.URL, "test-client", origin.Client(), WithHeaders(map[string]string{
		"Authorization": "Bearer top-secret",
		"X-Custom":      "only-origin",
	}))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, origin.URL, http.NoBody)
	require.NoError(t, err, "NewRequest")
	resp, err := c.httpClient.Do(req)
	require.NoError(t, err, "Do()")
	_ = resp.Body.Close()

	auth, _ := targetAuth.Load().(string)
	assert.Empty(t, auth, "redirect target received Authorization")
	custom, _ := targetCustom.Load().(string)
	assert.Empty(t, custom, "redirect target received X-Custom")
}

func TestClientCallTool_DeadlineKeepsSessionAndReturnsPromptly(t *testing.T) {
	t.Parallel()

	unblock := make(chan struct{})
	srv := mcp.NewServer(&mcp.Implementation{Name: "slow-mcp", Version: "1.0"}, nil)
	var inits atomic.Int32
	srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "initialize" {
				inits.Add(1)
			}
			return next(ctx, method, req)
		}
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "stall"}, func(ctx context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
		if len(args.Parts) > 0 && args.Parts[0] == "slow" {
			select {
			case <-unblock:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fast-ok"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			select {
			case <-unblock:
			case <-r.Context().Done():
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	c := NewClient(ts.URL, "test-client", ts.Client())
	t.Cleanup(func() { _ = c.Close() })
	t.Cleanup(func() { close(unblock) })

	// Prime the session with a fast call.
	got, err := c.CallTool(context.Background(), "stall", map[string]any{"parts": []string{"fast"}})
	require.NoError(t, err, "prime CallTool()")
	require.Equal(t, "fast-ok", got, "prime CallTool()")

	// Slow call with a short deadline must return promptly without waiting on DELETE.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = c.CallTool(ctx, "stall", map[string]any{"parts": []string{"slow"}})
	elapsed := time.Since(start)
	require.ErrorIs(t, err, context.DeadlineExceeded, "slow CallTool()")
	require.LessOrEqual(t, elapsed, time.Second, "slow CallTool() expected prompt return near 50ms deadline")

	// Session must still be cached and reusable without re-initializing.
	got, err = c.CallTool(context.Background(), "stall", map[string]any{"parts": []string{"fast"}})
	require.NoError(t, err, "follow-up CallTool()")
	require.Equal(t, "fast-ok", got, "follow-up CallTool()")
	assert.Equal(t, int32(1), inits.Load(), "initialize count (session kept after caller timeout)")
}

func TestClient_StaleSessionJSONRPCErrorBodyReconnects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		op         string
	}{
		{
			name:       "CallTool reconnects on 404 with JSON-RPC error body",
			statusCode: http.StatusNotFound,
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"Session not found"}}`,
			op:         "call",
		},
		{
			name:       "ListTools reconnects on 404 with JSON-RPC error body",
			statusCode: http.StatusNotFound,
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"Session not found"}}`,
			op:         "list",
		},
		{
			name:       "CallTool reconnects on 400 with session JSON-RPC error body",
			statusCode: http.StatusBadRequest,
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"Bad Request: No valid session ID provided"}}`,
			op:         "call",
		},
		{
			name:       "ListTools reconnects on 400 with session JSON-RPC error body",
			statusCode: http.StatusBadRequest,
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"Bad Request: No valid session ID provided"}}`,
			op:         "list",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var rejectOnce atomic.Bool
			srv := mcp.NewServer(&mcp.Implementation{Name: "jsonrpc-stale-mcp", Version: "1.0"}, nil)
			var inits atomic.Int32
			srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (sdkResult mcp.Result, err error) {
					if method == "initialize" {
						inits.Add(1)
					}
					return next(ctx, method, req)
				}
			})
			mcp.AddTool(srv, &mcp.Tool{Name: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Join(args.Parts, "\n")}}}, nil, nil
			})
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Mcp-Session-Id") != "" && r.Method == http.MethodPost && rejectOnce.CompareAndSwap(true, false) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.statusCode)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(ts.Close)

			c := NewClient(ts.URL, "test-client", ts.Client())
			t.Cleanup(func() { _ = c.Close() })
			ctx := context.Background()

			// Prime the session.
			_, err := c.ListTools(ctx)
			require.NoError(t, err, "prime ListTools()")
			rejectOnce.Store(true)

			if tc.op == "call" {
				got, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"recovered"}})
				require.NoError(t, err, "CallTool()")
				require.Equal(t, "recovered", got, "CallTool()")
			} else {
				tools, err := c.ListTools(ctx)
				assertToolsResult(t, tools, err, []string{"echo"}, "")
			}
			assert.Equal(t, int32(2), inits.Load(), "initialize count")
		})
	}
}
