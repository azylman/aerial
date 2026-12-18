package queue

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/db"
)

func assertAlignmentSpan(t *testing.T, spans []sdktrace.ReadOnlySpan, wantErrored bool, wantRepairs, wantChars int) {
	t.Helper()
	for _, s := range spans {
		if s.Name() != spanPromptAlignmentContext {
			continue
		}
		if wantErrored {
			assert.Equal(t, codes.Error, s.Status().Code)
			return
		}
		attrs := make(map[attribute.Key]attribute.Value)
		for _, a := range s.Attributes() {
			attrs[a.Key] = a.Value
		}
		assert.Equal(t, attribute.IntValue(wantRepairs), attrs[attrPromptAlignmentRepairs])
		assert.Equal(t, attribute.IntValue(wantChars), attrs[attrPromptAlignmentChars])
		return
	}
	assert.Failf(t, "missing span", "expected %s span to be recorded", spanPromptAlignmentContext)
}

type alignmentContextCase struct {
	name             string
	agentName        string
	statusCode       int
	responseBody     string
	disableCovenURL  bool
	wantCalled       bool
	wantAgentQuery   string
	wantSpanErrored  bool
	wantContains     []string
	wantExcludes     []string
	wantRepairCount  int
	wantContextChars int
}

func runAlignmentContextCase(t *testing.T, tc alignmentContextCase) {
	t.Helper()

	var called atomic.Bool
	var gotMethod, gotPath, gotAgent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/entities/match" {
			w.WriteHeader(http.StatusOK)
			_, writeErr := io.WriteString(w, `{"entities":[],"context":""}`)
			assert.NoError(t, writeErr)
			return
		}
		called.Store(true)
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAgent = r.URL.Query().Get("agent")
		w.WriteHeader(tc.statusCode)
		_, writeErr := io.WriteString(w, tc.responseBody)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)

	covenURL := srv.URL
	if tc.disableCovenURL {
		covenURL = ""
	}
	appCfg := newTestAppConfigWithCovenURL(covenURL)

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})

	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			AgentName:      tc.agentName,
			EriHTTPClient:  srv.Client(),
			TracerProvider: tp,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-align-1",
		effectiveName: "general",
		burst:         []db.Message{{Content: "hello there"}},
	}

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	err := te.buildTurnPrompt(ctx)
	root.End()

	require.NoError(t, err)
	assert.Equal(t, tc.wantCalled, called.Load())
	if tc.wantCalled {
		assert.Equal(t, http.MethodGet, gotMethod)
		assert.Equal(t, "/alignment/active", gotPath)
		assert.Equal(t, tc.wantAgentQuery, gotAgent)
		assertAlignmentSpan(t, sr.Ended(), tc.wantSpanErrored, tc.wantRepairCount, tc.wantContextChars)
	}
	for _, sub := range tc.wantContains {
		assert.Contains(t, te.turnPrompt, sub)
	}
	for _, sub := range tc.wantExcludes {
		assert.NotContains(t, te.turnPrompt, sub)
	}
}

func TestBuildTurnPrompt_AlignmentContext(t *testing.T) {
	t.Parallel()

	synthesisAndRepairs := "Keep replies concise.\n\nOpen alignment repairs:\n- Avoid repeating disclaimers."
	repairsOnly := "Open alignment repairs:\n- Confirm timezone before scheduling."

	tests := []alignmentContextCase{
		{
			name:             "synthesis and open repairs inject ALIGNMENT_CONTEXT",
			agentName:        "aerial",
			statusCode:       http.StatusOK,
			responseBody:     `{"agent":"aerial","synthesis":"Keep replies concise.","open_repairs":[{"id":1,"summary":"Avoid repeating disclaimers."}]}`,
			wantCalled:       true,
			wantAgentQuery:   "aerial",
			wantContains:     []string{"<ALIGNMENT_CONTEXT>", "Keep replies concise.", "Open alignment repairs:", "- Avoid repeating disclaimers.", "</ALIGNMENT_CONTEXT>", "hello there"},
			wantRepairCount:  1,
			wantContextChars: len(synthesisAndRepairs),
		},
		{
			name:             "open repairs only inject ALIGNMENT_CONTEXT",
			agentName:        "miorine",
			statusCode:       http.StatusOK,
			responseBody:     `{"agent":"miorine","synthesis":"","open_repairs":[{"id":2,"summary":"Confirm timezone before scheduling."},{"id":3,"summary":"   "}]}`,
			wantCalled:       true,
			wantAgentQuery:   "miorine",
			wantContains:     []string{"<ALIGNMENT_CONTEXT>", "Open alignment repairs:", "- Confirm timezone before scheduling.", "</ALIGNMENT_CONTEXT>"},
			wantRepairCount:  1,
			wantContextChars: len(repairsOnly),
		},
		{
			name:             "empty synthesis and no open repairs omit ALIGNMENT_CONTEXT with zero extra tokens",
			agentName:        "aerial",
			statusCode:       http.StatusOK,
			responseBody:     `{"agent":"aerial","synthesis":"   ","open_repairs":[]}`,
			wantCalled:       true,
			wantAgentQuery:   "aerial",
			wantContains:     []string{"hello there"},
			wantExcludes:     []string{"<ALIGNMENT_CONTEXT>"},
			wantRepairCount:  0,
			wantContextChars: 0,
		},
		{
			name:            "empty CovenURL bypasses alignment lookup",
			agentName:       "aerial",
			disableCovenURL: true,
			wantCalled:      false,
			wantContains:    []string{"hello there"},
			wantExcludes:    []string{"<ALIGNMENT_CONTEXT>"},
		},
		{
			name:            "HTTP 500 fails open without aborting turn",
			agentName:       "aerial",
			statusCode:      http.StatusInternalServerError,
			responseBody:    `{"error":"database down"}`,
			wantCalled:      true,
			wantAgentQuery:  "aerial",
			wantSpanErrored: true,
			wantContains:    []string{"hello there"},
			wantExcludes:    []string{"<ALIGNMENT_CONTEXT>"},
		},
		{
			name:            "HTTP 404 fails open without aborting turn",
			agentName:       "aerial",
			statusCode:      http.StatusNotFound,
			responseBody:    `{"error":"not found"}`,
			wantCalled:      true,
			wantAgentQuery:  "aerial",
			wantSpanErrored: true,
			wantContains:    []string{"hello there"},
			wantExcludes:    []string{"<ALIGNMENT_CONTEXT>"},
		},
		{
			name:            "invalid JSON fails open without aborting turn",
			agentName:       "aerial",
			statusCode:      http.StatusOK,
			responseBody:    `{"synthesis": [broken`,
			wantCalled:      true,
			wantAgentQuery:  "aerial",
			wantSpanErrored: true,
			wantContains:    []string{"hello there"},
			wantExcludes:    []string{"<ALIGNMENT_CONTEXT>"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runAlignmentContextCase(t, tc)
		})
	}
}

func TestBuildTurnPrompt_AlignmentContext_TimeoutFailsOpen(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/entities/match" {
			w.WriteHeader(http.StatusOK)
			_, writeErr := io.WriteString(w, `{"entities":[],"context":""}`)
			assert.NoError(t, writeErr)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})

	client := srv.Client()
	client.Timeout = 50 * time.Millisecond

	pool := &WorkerPool{
		appCfg: newTestAppConfigWithCovenURL(srv.URL),
		cfg: WorkerPoolConfig{
			AgentName:      "aerial",
			EriHTTPClient:  client,
			TracerProvider: tp,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-align-timeout",
		effectiveName: "general",
		burst:         []db.Message{{Content: "check alignment timeout"}},
	}

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	err := te.buildTurnPrompt(ctx)
	root.End()

	require.NoError(t, err)
	assert.Contains(t, te.turnPrompt, "check alignment timeout")
	assert.NotContains(t, te.turnPrompt, "<ALIGNMENT_CONTEXT>")
	assertAlignmentSpan(t, sr.Ended(), true, 0, 0)
}

func TestBuildTurnPrompt_AlignmentContext_BearerAuth(t *testing.T) {
	t.Parallel()

	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("sa-coven-align-token\n"), 0o600))

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/entities/match" {
			w.WriteHeader(http.StatusOK)
			_, writeErr := io.WriteString(w, `{"entities":[],"context":""}`)
			assert.NoError(t, writeErr)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, writeErr := io.WriteString(w, `{"agent":"aerial","synthesis":"Stay direct.","open_repairs":[]}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)

	pool := &WorkerPool{
		appCfg: newTestAppConfigWithCovenURL(srv.URL),
		cfg: WorkerPoolConfig{
			AgentName:   "aerial",
			SATokenPath: tokenPath,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-align-auth",
		effectiveName: "general",
		burst:         []db.Message{{Content: "hello"}},
	}

	require.NoError(t, te.buildTurnPrompt(context.Background()))
	assert.Equal(t, "Bearer sa-coven-align-token", gotAuth)
	assert.Contains(t, te.turnPrompt, "<ALIGNMENT_CONTEXT>")
}
