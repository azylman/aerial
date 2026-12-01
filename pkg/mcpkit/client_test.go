package mcpkit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
	mcp.AddTool(ts.srv, &mcp.Tool{Name: "echo", InputSchema: InputSchema[partsArgs]()}, func(_ context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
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
	if tool == "missing" && err == nil {
		t.Fatalf("expected missing prime tool to fail")
	}
	if tool != "missing" && err != nil {
		t.Fatalf("unexpected prime tool error: %v", err)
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
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("CallTool() err = %v, want containing %q", err, tc.wantErr)
				}
			} else if err != nil || got != tc.wantText {
				t.Fatalf("CallTool() = (%q, %v), want %q", got, err, tc.wantText)
			}
			if n := srv.inits.Load(); n != tc.wantInits {
				t.Errorf("initialize count = %d, want %d", n, tc.wantInits)
			}
			sessions := 0
			for range srv.srv.Sessions() {
				sessions++
			}
			if sessions != tc.wantSessions {
				t.Errorf("live server sessions = %d, want %d", sessions, tc.wantSessions)
			}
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
				if _, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"x"}}); err != nil {
					t.Fatalf("CallTool() err = %v", err)
				}
			}
			if err := c.Close(); err != nil {
				t.Fatalf("Close() err = %v", err)
			}
			if err := c.Close(); err != nil {
				t.Fatalf("second Close() err = %v", err)
			}
			if got, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"y"}}); err != nil || got != "y" {
				t.Fatalf("CallTool() after Close = (%q, %v), want y", got, err)
			}
			if n := srv.inits.Load(); n != tc.wantInitsAfterNext {
				t.Errorf("initialize count = %d, want %d", n, tc.wantInitsAfterNext)
			}
		})
	}
}

func assertToolsResult(t *testing.T, got []*mcp.Tool, err error, wantTools []string, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("ListTools() err = %v, want containing %q", err, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("ListTools() err = %v", err)
	}
	if len(got) != len(wantTools) {
		t.Fatalf("ListTools() len = %d, want %d", len(got), len(wantTools))
	}
	for i, want := range wantTools {
		if got[i].Name != want {
			t.Errorf("tools[%d].Name = %q, want %q", i, got[i].Name, want)
		}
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
				if _, err := c.ListTools(ctx); err != nil {
					t.Fatalf("prime ListTools() err = %v", err)
				}
			}
			if tc.forget {
				srv.forgetSessions()
			}
			got, err := c.ListTools(ctx)
			assertToolsResult(t, got, err, tc.wantTools, tc.wantErr)
			if n := srv.inits.Load(); n != tc.wantInits {
				t.Errorf("initialize count = %d, want %d", n, tc.wantInits)
			}
		})
	}
}

func TestClientWithHeaders(t *testing.T) {
	t.Parallel()
	srv := mcp.NewServer(&mcp.Implementation{Name: "hdr-mcp", Version: "1.0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "ping", InputSchema: InputSchema[partsArgs]()}, func(_ context.Context, _ *mcp.CallToolRequest, _ partsArgs) (*mcp.CallToolResult, any, error) {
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

	if baseClient.Transport != origTransport {
		t.Fatalf("caller http.Client.Transport was mutated")
	}

	got, err := c.CallTool(context.Background(), "ping", map[string]any{"parts": []string{"x"}})
	if err != nil || got != "pong" {
		t.Fatalf("CallTool() = (%q, %v), want pong", got, err)
	}
	if v, _ := gotAuth.Load().(string); v != "Bearer secret" {
		t.Errorf("Authorization = %q, want %q", v, "Bearer secret")
	}
	if v, _ := gotCustom.Load().(string); v != "val" {
		t.Errorf("X-Custom = %q, want %q", v, "val")
	}
	if ct, _ := gotContentType.Load().(string); ct == "text/plain" {
		t.Errorf("Content-Type was overwritten to %q", ct)
	}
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
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		t.Fatalf("Do() err = %v", err)
	}
	_ = resp.Body.Close()

	if got, _ := targetAuth.Load().(string); got != "" {
		t.Errorf("redirect target received Authorization = %q, want empty", got)
	}
	if got, _ := targetCustom.Load().(string); got != "" {
		t.Errorf("redirect target received X-Custom = %q, want empty", got)
	}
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
	mcp.AddTool(srv, &mcp.Tool{Name: "stall", InputSchema: InputSchema[partsArgs]()}, func(ctx context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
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
	if got, err := c.CallTool(context.Background(), "stall", map[string]any{"parts": []string{"fast"}}); err != nil || got != "fast-ok" {
		t.Fatalf("prime CallTool() = (%q, %v), want fast-ok", got, err)
	}

	// Slow call with a short deadline must return promptly without waiting on DELETE.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.CallTool(ctx, "stall", map[string]any{"parts": []string{"slow"}})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow CallTool() err = %v, want DeadlineExceeded", err)
	}
	if elapsed > time.Second {
		t.Fatalf("slow CallTool() took %v, expected prompt return near 50ms deadline", elapsed)
	}

	// Session must still be cached and reusable without re-initializing.
	if got, err := c.CallTool(context.Background(), "stall", map[string]any{"parts": []string{"fast"}}); err != nil || got != "fast-ok" {
		t.Fatalf("follow-up CallTool() = (%q, %v), want fast-ok", got, err)
	}
	if n := inits.Load(); n != 1 {
		t.Errorf("initialize count = %d, want 1 (session kept after caller timeout)", n)
	}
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
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"Session not found"}}`,
			op:         "call",
		},
		{
			name:       "ListTools reconnects on 404 with JSON-RPC error body",
			statusCode: http.StatusNotFound,
			body:       `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"Session not found"}}`,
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
			mcp.AddTool(srv, &mcp.Tool{Name: "echo", InputSchema: InputSchema[partsArgs]()}, func(_ context.Context, _ *mcp.CallToolRequest, args partsArgs) (*mcp.CallToolResult, any, error) {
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
			if _, err := c.ListTools(ctx); err != nil {
				t.Fatalf("prime ListTools() err = %v", err)
			}
			rejectOnce.Store(true)

			if tc.op == "call" {
				got, err := c.CallTool(ctx, "echo", map[string]any{"parts": []string{"recovered"}})
				if err != nil || got != "recovered" {
					t.Fatalf("CallTool() = (%q, %v), want recovered", got, err)
				}
			} else {
				tools, err := c.ListTools(ctx)
				assertToolsResult(t, tools, err, []string{"echo"}, "")
			}
			if n := inits.Load(); n != 2 {
				t.Errorf("initialize count = %d, want 2", n)
			}
		})
	}
}
