package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
	"github.com/azylman/aerial/services/eri/pkg/mcp"
)

type echoArgs struct {
	Parts []string `json:"parts,omitempty"`
}

type fakeMCPServer struct {
	*httptest.Server

	srv         *sdkmcp.Server
	lastAuth    atomic.Value
	lastTraceID atomic.Value
}

func newFakeMCPServer(t *testing.T, toolNames ...string) *fakeMCPServer {
	t.Helper()
	fs := &fakeMCPServer{
		srv: sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake-mcp", Version: "1.0"}, nil),
	}
	for _, name := range toolNames {
		toolName := name
		sdkmcp.AddTool(fs.srv, &sdkmcp.Tool{
			Name:        toolName,
			InputSchema: mcpserver.InputSchema[echoArgs](),
		}, func(_ context.Context, _ *sdkmcp.CallToolRequest, args echoArgs) (*sdkmcp.CallToolResult, any, error) {
			parts := args.Parts
			if len(parts) == 0 {
				parts = []string{toolName + "-ok"}
			}
			content := make([]sdkmcp.Content, 0, len(parts))
			for _, p := range parts {
				content = append(content, &sdkmcp.TextContent{Text: p})
			}
			return &sdkmcp.CallToolResult{Content: content}, nil, nil
		})
	}
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return fs.srv }, nil)
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.lastAuth.Store(r.Header.Get("Authorization"))
		if tp := r.Header.Get("Traceparent"); tp != "" {
			fs.lastTraceID.Store(tp)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(fs.Close)
	return fs
}

func closedServerURL() string {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	return dead.URL
}

func assertExecuteResult(t *testing.T, got string, err error, wantText, wantErr string) {
	t.Helper()
	if wantErr != "" {
		require.ErrorContains(t, err, wantErr, "Execute()")
		return
	}
	require.NoError(t, err, "Execute()")
	require.Equal(t, wantText, got, "Execute()")
}

func TestDefaultDispatcher_Execute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		prime        bool
		includeDead  bool
		headers      map[string]string
		allowedTools []string
		tool         string
		args         map[string]any
		wantText     string
		wantErr      string
		wantAuth     string
	}{
		{
			name:     "primed route executes tool",
			prime:    true,
			tool:     "alpha",
			args:     map[string]any{"parts": []string{"hello", "world"}},
			wantText: "hello\nworld",
		},
		{
			name:     "JIT discovery finds tool without Prime",
			prime:    false,
			tool:     "beta",
			wantText: "beta-ok",
		},
		{
			name:        "JIT discovery skips dead server",
			prime:       false,
			includeDead: true,
			tool:        "beta",
			wantText:    "beta-ok",
		},
		{
			name:        "dead server does not block Prime or Execute on healthy server",
			prime:       true,
			includeDead: true,
			tool:        "alpha",
			wantText:    "alpha-ok",
		},
		{
			name:         "allowedTools permits listed tool",
			prime:        true,
			allowedTools: []string{"alpha"},
			tool:         "alpha",
			wantText:     "alpha-ok",
		},
		{
			name:         "allowedTools rejects unlisted tool",
			prime:        true,
			allowedTools: []string{"alpha"},
			tool:         "beta",
			wantErr:      `tool "beta" is not allowed`,
		},
		{
			name:    "unknown tool returns error",
			prime:   true,
			tool:    "nonexistent",
			wantErr: `unknown tool "nonexistent"`,
		},
		{
			name:     "custom headers forwarded to server",
			prime:    true,
			headers:  map[string]string{"Authorization": "Bearer tok-123"},
			tool:     "alpha",
			wantText: "alpha-ok",
			wantAuth: "Bearer tok-123",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			srvA := newFakeMCPServer(t, "alpha")
			srvB := newFakeMCPServer(t, "beta")
			servers := []mcp.ServerConfig{
				{Name: "blank", ServerURL: "   "},
				{Name: "srv-a", ServerURL: srvA.URL, Headers: tc.headers},
				{Name: "srv-b", ServerURL: srvB.URL},
			}
			if tc.includeDead {
				servers = append([]mcp.ServerConfig{{Name: "dead", ServerURL: closedServerURL()}}, servers...)
			}

			d := mcp.NewDispatcher(servers, srvA.Client(), tc.allowedTools)
			t.Cleanup(func() {
				assert.NoError(t, d.Close(), "Close()")
			})

			if tc.prime {
				require.NoError(t, d.Prime(ctx), "Prime()")
			}

			got, err := d.Execute(ctx, tc.tool, tc.args)
			assertExecuteResult(t, got, err, tc.wantText, tc.wantErr)
			if tc.wantAuth != "" {
				gotAuth, _ := srvA.lastAuth.Load().(string)
				assert.Equal(t, tc.wantAuth, gotAuth, "Authorization header")
			}
		})
	}
}

func TestDefaultDispatcher_OTelTracePropagation(t *testing.T) {
	// Not parallel because it configures the global OTel tracer provider and propagator.
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	tp := sdktrace.NewTracerProvider()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	srv := newFakeMCPServer(t, "traced")
	// nil *http.Client defaults to tracing.Client(...)
	d := mcp.NewDispatcher([]mcp.ServerConfig{{Name: "srv", ServerURL: srv.URL}}, nil)
	t.Cleanup(func() { _ = d.Close() })

	ctx, span := tp.Tracer("test").Start(context.Background(), "parent-op")
	wantTraceID := span.SpanContext().TraceID().String()
	defer span.End()

	got, err := d.Execute(ctx, "traced", nil)
	require.NoError(t, err, "Execute()")
	require.Equal(t, "traced-ok", got, "Execute()")
	tpHeader, _ := srv.lastTraceID.Load().(string)
	require.Contains(t, tpHeader, wantTraceID, "Traceparent header")
}

func TestDefaultDispatcher_ListTools(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		includeDead  bool
		primeFirst   bool
		jitTool      string
		allowedTools []string
		wantNames    []string
	}{
		{
			name:      "unprimed ListTools primes and sorts across servers",
			wantNames: []string{"alpha", "beta", "gamma"},
		},
		{
			name:       "primed ListTools returns cached descriptors",
			primeFirst: true,
			wantNames:  []string{"alpha", "beta", "gamma"},
		},
		{
			name:         "allowedTools filters descriptors",
			allowedTools: []string{"gamma", "alpha"},
			wantNames:    []string{"alpha", "gamma"},
		},
		{
			name:        "dead server does not fail ListTools",
			includeDead: true,
			wantNames:   []string{"alpha", "beta", "gamma"},
		},
		{
			name:      "JIT discovery caches tool descriptors",
			jitTool:   "beta",
			wantNames: []string{"alpha", "beta", "gamma"},
		},
		{
			name:         "JIT discovery skips disallowed tools",
			jitTool:      "beta",
			allowedTools: []string{"beta"},
			wantNames:    []string{"beta"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			srvA := newFakeMCPServer(t, "gamma", "alpha")
			srvB := newFakeMCPServer(t, "beta")
			servers := []mcp.ServerConfig{
				{Name: "srv-a", ServerURL: srvA.URL},
				{Name: "srv-b", ServerURL: srvB.URL},
			}
			if tc.includeDead {
				servers = append([]mcp.ServerConfig{{Name: "dead", ServerURL: closedServerURL()}}, servers...)
			}

			d := mcp.NewDispatcher(servers, srvA.Client(), tc.allowedTools)
			t.Cleanup(func() {
				assert.NoError(t, d.Close(), "Close()")
			})

			if tc.primeFirst {
				require.NoError(t, d.Prime(ctx), "Prime()")
			}
			if tc.jitTool != "" {
				_, err := d.Execute(ctx, tc.jitTool, nil)
				require.NoError(t, err, "Execute()")
			}

			tools, err := d.ListTools(ctx)
			require.NoError(t, err, "ListTools()")

			gotNames := make([]string, 0, len(tools))
			for _, tool := range tools {
				gotNames = append(gotNames, tool.Name)
				assert.NotNil(t, tool.InputSchema, "tool %s InputSchema", tool.Name)
			}
			assert.Equal(t, tc.wantNames, gotNames)
		})
	}
}

func TestDefaultDispatcher_ListTools_CanceledContext(t *testing.T) {
	t.Parallel()

	srv := newFakeMCPServer(t, "alpha")
	d := mcp.NewDispatcher([]mcp.ServerConfig{{Name: "srv", ServerURL: srv.URL}}, srv.Client())
	t.Cleanup(func() {
		assert.NoError(t, d.Close(), "Close()")
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tools, err := d.ListTools(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, tools)
}
