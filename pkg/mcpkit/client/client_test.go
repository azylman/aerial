package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

type paramHeaderServer struct {
	*httptest.Server

	srv        *mcp.Server
	inits      atomic.Int32
	listCalls  atomic.Int32
	mu         sync.Mutex
	lastHeader http.Header
}

func newParamHeaderServer(t *testing.T) *paramHeaderServer {
	t.Helper()
	ps := &paramHeaderServer{
		srv: mcp.NewServer(&mcp.Implementation{Name: "param-hdr-mcp", Version: "1.0"}, nil),
	}
	ps.srv.AddTool(&mcp.Tool{
		Name: "repo_action",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"owner": map[string]any{
					"type":         "string",
					"x-mcp-header": "owner",
				},
				"repo": map[string]any{
					"type":         "string",
					"x-mcp-header": "repo",
				},
				"issue_number": map[string]any{
					"type":         "integer",
					"x-mcp-header": "issue-number",
				},
				"draft": map[string]any{
					"type":         "boolean",
					"x-mcp-header": "draft",
				},
				"optional": map[string]any{
					"type":         "string",
					"x-mcp-header": "optional",
				},
				"target": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": map[string]any{
							"type":         "string",
							"x-mcp-header": "repo.name",
						},
					},
				},
			},
			"required": []string{"owner", "repo"},
		},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
				return nil, err
			}
		}
		text := fmt.Sprintf("%v/%v", args["owner"], args["repo"])
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
	})
	ps.srv.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			switch method {
			case "initialize":
				ps.inits.Add(1)
			case "tools/list":
				ps.listCalls.Add(1)
			}
			return next(ctx, method, req)
		}
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return ps.srv }, nil)
	ps.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, isToolCall := parseToolCallRequest(r); isToolCall {
			ps.mu.Lock()
			ps.lastHeader = r.Header.Clone()
			ps.mu.Unlock()
			if r.Header.Get("Mcp-Param-Owner") == "" || r.Header.Get("Mcp-Param-Repo") == "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"header mismatch: missing Mcp-Param-owner header"}}`))
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ps.Close)
	return ps
}

func parseToolCallRequest(r *http.Request) (map[string]any, bool) {
	if r.Method != http.MethodPost || r.Body == nil {
		return nil, false
	}
	body, err := readAllAndRestore(r)
	if err != nil {
		return nil, false
	}
	var rpc struct {
		Method string `json:"method"`
		Params struct {
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &rpc) != nil || rpc.Method != "tools/call" {
		return nil, false
	}
	return rpc.Params.Arguments, true
}

func readAllAndRestore(r *http.Request) ([]byte, error) {
	var buf strings.Builder
	tmp := make([]byte, 1024)
	for {
		n, err := r.Body.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, err
		}
	}
	_ = r.Body.Close()
	data := []byte(buf.String())
	r.Body = http.NoBody
	if len(data) > 0 {
		r.Body = ioNopCloser(strings.NewReader(string(data)))
	}
	return data, nil
}

type nopCloser struct {
	*strings.Reader
}

func (nopCloser) Close() error { return nil }

func ioNopCloser(r *strings.Reader) nopCloser { return nopCloser{r} }

func (ps *paramHeaderServer) forgetSessions() {
	for ss := range ps.srv.Sessions() {
		_ = ss.Close()
	}
}

func (ps *paramHeaderServer) headerValue(key string) string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.lastHeader == nil {
		return ""
	}
	return ps.lastHeader.Get(key)
}

func TestClientParamHeaders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		primeList     bool
		secondCall    bool
		forgetSession bool
		args          map[string]any
		wantText      string
		wantListCalls int32
		wantHeaders   map[string]string
		wantAbsent    []string
	}{
		{
			name: "fresh CallTool lazily discovers and mirrors x-mcp-header params",
			args: map[string]any{
				"owner":        "octocat",
				"repo":         "hello-world",
				"issue_number": 42,
				"draft":        true,
			},
			wantText:      "octocat/hello-world",
			wantListCalls: 1,
			wantHeaders: map[string]string{
				"Mcp-Param-owner":        "octocat",
				"Mcp-Param-repo":         "hello-world",
				"Mcp-Param-issue-number": "42",
				"Mcp-Param-draft":        "true",
			},
			wantAbsent: []string{"Mcp-Param-optional"},
		},
		{
			name:       "subsequent CallTool reuses cached schema without extra tools/list",
			secondCall: true,
			args: map[string]any{
				"owner": "octocat",
				"repo":  "second-repo",
			},
			wantText:      "octocat/second-repo",
			wantListCalls: 1,
			wantHeaders: map[string]string{
				"Mcp-Param-owner": "octocat",
				"Mcp-Param-repo":  "second-repo",
			},
		},
		{
			name:      "ListTools populates cache so following CallTool issues zero extra tools/list",
			primeList: true,
			args: map[string]any{
				"owner": "octocat",
				"repo":  "primed-repo",
			},
			wantText:      "octocat/primed-repo",
			wantListCalls: 1,
			wantHeaders: map[string]string{
				"Mcp-Param-owner": "octocat",
				"Mcp-Param-repo":  "primed-repo",
			},
		},
		{
			name:          "reconnect after session loss refreshes cached tool headers",
			primeList:     true,
			forgetSession: true,
			args: map[string]any{
				"owner": "octocat",
				"repo":  "reconnected-repo",
			},
			wantText:      "octocat/reconnected-repo",
			wantListCalls: 2,
			wantHeaders: map[string]string{
				"Mcp-Param-owner": "octocat",
				"Mcp-Param-repo":  "reconnected-repo",
			},
		},
		{
			name: "CRLF, non-ASCII, whitespace, and sentinel values are base64-encoded per SEP-2243",
			args: map[string]any{
				"owner":    "octocat",
				"repo":     "safe-repo",
				"optional": "bad\r\nInjected: yes",
				"target": map[string]any{
					"name": " café ",
				},
			},
			wantText:      "octocat/safe-repo",
			wantListCalls: 1,
			wantHeaders: map[string]string{
				"Mcp-Param-owner":     "octocat",
				"Mcp-Param-repo":      "safe-repo",
				"Mcp-Param-optional":  "=?base64?" + base64.StdEncoding.EncodeToString([]byte("bad\r\nInjected: yes")) + "?=",
				"Mcp-Param-repo.name": "=?base64?" + base64.StdEncoding.EncodeToString([]byte(" café ")) + "?=",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ps := newParamHeaderServer(t)
			c := NewClient(ps.URL, "test-client", ps.Client())
			t.Cleanup(func() { _ = c.Close() })
			ctx := context.Background()

			if tc.primeList {
				_, err := c.ListTools(ctx)
				require.NoError(t, err, "prime ListTools()")
			}
			if tc.secondCall {
				_, err := c.CallTool(ctx, "repo_action", map[string]any{"owner": "first", "repo": "one"})
				require.NoError(t, err, "first CallTool()")
			}
			if tc.forgetSession {
				ps.forgetSessions()
			}

			got, err := c.CallTool(ctx, "repo_action", tc.args)
			require.NoError(t, err, "CallTool()")
			assert.Equal(t, tc.wantText, got, "CallTool() text")
			assert.Equal(t, tc.wantListCalls, ps.listCalls.Load(), "tools/list count")
			for k, want := range tc.wantHeaders {
				assert.Equal(t, want, ps.headerValue(k), "header %s", k)
			}
			for _, absent := range tc.wantAbsent {
				assert.Empty(t, ps.headerValue(absent), "header %s should be absent", absent)
			}
		})
	}
}

func TestClientParamHeaders_ConcurrentNoBleed(t *testing.T) {
	t.Parallel()

	srv := mcp.NewServer(&mcp.Implementation{Name: "concurrent-hdr-mcp", Version: "1.0"}, nil)
	srv.AddTool(&mcp.Tool{
		Name: "repo_action",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"owner": map[string]any{"type": "string", "x-mcp-header": "owner"},
				"repo":  map[string]any{"type": "string", "x-mcp-header": "repo"},
			},
		},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: fmt.Sprintf("%v/%v", args["owner"], args["repo"]),
		}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)

	var mismatch atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if args, isToolCall := parseToolCallRequest(r); isToolCall {
			wantOwner, _ := args["owner"].(string)
			wantRepo, _ := args["repo"].(string)
			if r.Header.Get("Mcp-Param-Owner") != wantOwner || r.Header.Get("Mcp-Param-Repo") != wantRepo {
				mismatch.Add(1)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32020,"message":"header mismatch"}}`))
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	c := NewClient(ts.URL, "test-client", ts.Client())
	t.Cleanup(func() { _ = c.Close() })

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			owner := fmt.Sprintf("owner-%d", idx)
			repo := fmt.Sprintf("repo-%d", idx)
			got, err := c.CallTool(context.Background(), "repo_action", map[string]any{
				"owner": owner,
				"repo":  repo,
			})
			if err != nil {
				errs <- err
				return
			}
			if got != owner+"/"+repo {
				errs <- fmt.Errorf("got %q, want %q", got, owner+"/"+repo)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Zero(t, mismatch.Load(), "concurrent header bleed detected")
}

func TestExtractToolParamHeadersAndFormatValue(t *testing.T) {
	t.Parallel()

	tools := []*mcp.Tool{
		{Name: "", InputSchema: map[string]any{}},
		{Name: "no_schema"},
		{
			Name:        "non_object_schema",
			InputSchema: "not-an-object",
		},
		{
			Name: "annotated_tool",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"owner":    map[string]any{"type": "string", "x-mcp-header": "owner"},
					"invalid":  map[string]any{"type": "string", "x-mcp-header": "bad/name"},
					"bad_prop": "not-a-map",
					"nested": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"repo": map[string]any{"type": "string", "x-mcp-header": "repo.name"},
						},
					},
				},
			},
		},
	}

	got := extractToolParamHeaders(tools)
	require.Len(t, got, 1)
	assert.ElementsMatch(t, []paramHeaderBinding{
		{path: []string{"owner"}, header: "owner"},
		{path: []string{"nested", "repo"}, header: "repo.name"},
	}, got["annotated_tool"])

	valTests := []struct {
		name   string
		in     any
		want   string
		wantOK bool
	}{
		{name: "string", in: "abc", want: "abc", wantOK: true},
		{name: "empty string", in: "", want: "", wantOK: true},
		{name: "string with CRLF base64-encoded", in: "a\r\nb", want: "=?base64?YQ0KYg==?=", wantOK: true},
		{name: "string with surrounding space base64-encoded", in: " hi ", want: "=?base64?IGhpIA==?=", wantOK: true},
		{name: "non-ASCII string base64-encoded", in: "café", want: "=?base64?Y2Fmw6k=?=", wantOK: true},
		{name: "literal sentinel string base64-encoded", in: "=?base64?abc?=", want: "=?base64?PT9iYXNlNjQ/YWJjPz0=?=", wantOK: true},
		{name: "bool", in: true, want: "true", wantOK: true},
		{name: "int", in: -7, want: "-7", wantOK: true},
		{name: "int8", in: int8(-8), want: "-8", wantOK: true},
		{name: "int16", in: int16(-16), want: "-16", wantOK: true},
		{name: "int32", in: int32(-32), want: "-32", wantOK: true},
		{name: "int64", in: int64(42), want: "42", wantOK: true},
		{name: "uint", in: uint(1), want: "1", wantOK: true},
		{name: "uint8", in: uint8(8), want: "8", wantOK: true},
		{name: "uint16", in: uint16(16), want: "16", wantOK: true},
		{name: "uint32", in: uint32(32), want: "32", wantOK: true},
		{name: "uint64", in: uint64(99), want: "99", wantOK: true},
		{name: "float32", in: float32(1.5), want: "1.5", wantOK: true},
		{name: "float64", in: float64(1234567), want: "1234567", wantOK: true},
		{name: "float64 NaN skipped", in: math.NaN(), wantOK: false},
		{name: "float64 Inf skipped", in: math.Inf(1), wantOK: false},
		{name: "json.Number", in: json.Number("8080"), want: "8080", wantOK: true},
		{name: "nil skipped", in: nil, wantOK: false},
		{name: "slice skipped", in: []string{"a"}, wantOK: false},
		{name: "map skipped", in: map[string]any{"k": "v"}, wantOK: false},
	}
	for _, tc := range valTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotVal, ok := formatParamHeaderValue(tc.in)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.want, gotVal)
		})
	}
}
