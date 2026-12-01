package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/azylman/aerial/pkg/mcpkit"
	"github.com/azylman/aerial/services/eri/pkg/mcp"
)

type echoArgs struct {
	Parts []string `json:"parts,omitempty"`
	Fail  bool     `json:"fail,omitempty"`
}

type fakeMCPServer struct {
	*httptest.Server

	srv         *sdkmcp.Server
	inits       atomic.Int32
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
			InputSchema: mcpkit.InputSchema[echoArgs](),
		}, func(_ context.Context, _ *sdkmcp.CallToolRequest, args echoArgs) (*sdkmcp.CallToolResult, any, error) {
			parts := args.Parts
			if len(parts) == 0 {
				parts = []string{toolName + "-ok"}
			}
			content := make([]sdkmcp.Content, 0, len(parts))
			for _, p := range parts {
				content = append(content, &sdkmcp.TextContent{Text: p})
			}
			return &sdkmcp.CallToolResult{IsError: args.Fail, Content: content}, nil, nil
		})
	}
	fs.srv.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "initialize" {
				fs.inits.Add(1)
			}
			return next(ctx, method, req)
		}
	})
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

func (f *fakeMCPServer) forgetSessions() {
	for ss := range f.srv.Sessions() {
		_ = ss.Close()
	}
}

func closedServerURL() string {
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	return dead.URL
}

func TestDefaultDispatcher_NilSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var d *mcp.DefaultDispatcher
	if err := d.Prime(ctx); err != nil {
		t.Fatalf("nil Prime() err = %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("nil Close() err = %v", err)
	}
	_, err := d.Execute(ctx, "alpha", nil)
	if err == nil || !strings.Contains(err.Error(), "mcp dispatcher is nil") {
		t.Fatalf("nil Execute() err = %v, want containing %q", err, "mcp dispatcher is nil")
	}
}

func assertExecuteResult(t *testing.T, got string, err error, wantText, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("Execute() err = %v, want containing %q", err, wantErr)
		}
		return
	}
	if err != nil || got != wantText {
		t.Fatalf("Execute() = (%q, %v), want %q", got, err, wantText)
	}
}

func TestDefaultDispatcher_Execute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		prime        bool
		forget       bool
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
			name:    "isError tool result returns error with message",
			prime:   true,
			tool:    "alpha",
			args:    map[string]any{"parts": []string{"bad input"}, "fail": true},
			wantErr: "tool returned error: bad input",
		},
		{
			name:     "forgotten session reconnects transparently",
			prime:    true,
			forget:   true,
			tool:     "alpha",
			wantText: "alpha-ok",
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
				if err := d.Close(); err != nil {
					t.Errorf("Close() err = %v", err)
				}
			})

			if tc.prime {
				if err := d.Prime(ctx); err != nil {
					t.Fatalf("Prime() err = %v", err)
				}
			}
			if tc.forget {
				srvA.forgetSessions()
			}

			got, err := d.Execute(ctx, tc.tool, tc.args)
			assertExecuteResult(t, got, err, tc.wantText, tc.wantErr)
			if tc.wantAuth != "" {
				if gotAuth, _ := srvA.lastAuth.Load().(string); gotAuth != tc.wantAuth {
					t.Errorf("Authorization header = %q, want %q", gotAuth, tc.wantAuth)
				}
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
	if err != nil || got != "traced-ok" {
		t.Fatalf("Execute() = (%q, %v), want traced-ok", got, err)
	}
	tpHeader, _ := srv.lastTraceID.Load().(string)
	if !strings.Contains(tpHeader, wantTraceID) {
		t.Fatalf("Traceparent header = %q, want containing trace ID %q", tpHeader, wantTraceID)
	}
}
