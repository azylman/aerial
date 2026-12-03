package queue

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	traceA      = "4bf92f3577b34da6a3ce929d0e0e4736"
	spanA       = "00f067aa0ba902b7"
	traceparA   = "00-" + traceA + "-" + spanA + "-01"
	traceB      = "5bf92f3577b34da6a3ce929d0e0e4737"
	traceparB   = "00-" + traceB + "-00f067aa0ba902b8-01"
	traceC      = "6bf92f3577b34da6a3ce929d0e0e4738"
	traceparC   = "00-" + traceC + "-00f067aa0ba902b9-01"
	malformedTP = "00-not-a-trace-01"
)

type startTurnSpanCase struct {
	name         string
	items        []queuedTurnItem
	wantTrace    string // "" means a fresh root trace
	wantLinks    []string
	wantWait     bool
	wantStart    time.Time
	agentName    string
	wantAgent    bool
	wantRestarts int
	wantRetries  int
	wantResumed  bool
	wantFirstMs  int64 // aerial.queue.first_enqueued_unix_ms; 0 means absent
}

func assertTurnSpanAttrs(t *testing.T, tc startTurnSpanCase, root sdktrace.ReadOnlySpan) {
	t.Helper()
	have := attrMap(root.Attributes())
	assert.Equal(t, attribute.StringValue("thread-1"), have[runner.AttrGenAIConversationID], "root attrs = %v", root.Attributes())
	assert.Equal(t, attribute.StringValue("invoke_agent"), have[runner.AttrGenAIOperationName], "root attrs = %v", root.Attributes())
	_, ok := have[runner.AttrGenAIAgentName]
	assert.Equal(t, tc.wantAgent, ok, "agent name present")
	assert.Equal(t, attribute.IntValue(tc.wantRestarts), have[attrRestartCount], "restart attr")
	assert.Equal(t, attribute.IntValue(tc.wantRetries), have[attrRetryCount], "retry attr")
	resumed, ok := have[attrResumed]
	assert.Equal(t, tc.wantResumed, ok, "resumed attr present")
	if ok {
		assert.True(t, resumed.AsBool(), "resumed attr = %v", resumed)
	}
	firstMs, ok := have[attrFirstEnqueuedMs]
	assert.Equal(t, tc.wantFirstMs != 0, ok, "first_enqueued attr present")
	if ok {
		assert.Equal(t, tc.wantFirstMs, firstMs.AsInt64(), "first_enqueued attr")
	}
}

func runStartTurnSpanCase(t *testing.T, tc startTurnSpanCase, pickup time.Time) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	ctx, span := startTurnSpan(context.Background(), tp.Tracer("test"), turnSpanSpec{items: tc.items, conversationID: "thread-1", agentName: tc.agentName, triggerType: "discord", pickup: pickup})
	require.Equal(t, span, trace.SpanFromContext(ctx), "returned context does not carry the turn span")
	span.End()

	var root, wait sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		switch s.Name() {
		case runner.OperationInvokeAgent:
			root = s
		case spanQueueWait:
			wait = s
		}
	}
	require.NotNil(t, root, "no invoke_agent span ended")
	gotTrace := root.SpanContext().TraceID().String()
	if tc.wantTrace != "" {
		assert.Equal(t, tc.wantTrace, gotTrace, "root trace")
		assert.Equal(t, spanA, root.Parent().SpanID().String(), "root parent")
	}
	if tc.wantTrace == "" {
		assert.False(t, root.Parent().IsValid(), "root has parent %v, want none", root.Parent())
	}
	links := make([]string, 0, len(root.Links()))
	for _, l := range root.Links() {
		links = append(links, l.SpanContext.TraceID().String())
	}
	assert.Equal(t, fmt.Sprint(tc.wantLinks), fmt.Sprint(links), "links = %v, want %v", links, tc.wantLinks)
	assert.True(t, root.StartTime().Equal(tc.wantStart), "root start = %v, want %v", root.StartTime(), tc.wantStart)
	require.Equal(t, tc.wantWait, wait != nil, "queue.wait present")
	if wait != nil {
		assert.True(t, wait.StartTime().Equal(tc.wantStart), "queue.wait start = %v, want %v", wait.StartTime(), tc.wantStart)
		assert.True(t, wait.EndTime().Equal(pickup), "queue.wait end = %v, want %v", wait.EndTime(), pickup)
		assert.Equal(t, root.SpanContext().SpanID(), wait.Parent().SpanID(), "queue.wait parent")
	}
	assertTurnSpanAttrs(t, tc, root)
}

func TestStartTurnSpan(t *testing.T) {
	t.Parallel()
	pickup := time.Date(2026, 11, 13, 8, 0, 10, 0, time.UTC)
	enq := pickup.Add(-3 * time.Second)
	firstEnq := pickup.Add(-40 * time.Minute)
	tests := []startTurnSpanCase{
		{name: "single message parents to its traceparent", items: []queuedTurnItem{{traceparent: traceparA, createdAt: enq}}, wantTrace: traceA, wantWait: true, wantStart: enq, agentName: "aerial", wantAgent: true},
		{name: "burst links the rest", items: []queuedTurnItem{{traceparent: traceparA, createdAt: enq}, {traceparent: traceparB, createdAt: enq}, {traceparent: malformedTP}, {traceparent: traceparC}}, wantTrace: traceA, wantLinks: []string{traceB, traceC}, wantWait: true, wantStart: enq},
		{name: "untraced first message starts a root and links the others", items: []queuedTurnItem{{createdAt: enq}, {traceparent: traceparB}}, wantLinks: []string{traceB}, wantWait: true, wantStart: enq},
		{name: "no enqueue time skips queue wait", items: []queuedTurnItem{{traceparent: traceparA}}, wantTrace: traceA, wantStart: pickup},
		{name: "clock skew skips queue wait", items: []queuedTurnItem{{traceparent: traceparA, createdAt: pickup.Add(time.Second)}}, wantTrace: traceA, wantStart: pickup},
		{name: "first attempt dispatch waits from creation", items: []queuedTurnItem{{traceparent: traceparA, createdAt: enq, retryCount: 1}}, wantTrace: traceA, wantWait: true, wantStart: enq, wantRetries: 1},
		{name: "resumed burst waits from its requeue", items: []queuedTurnItem{{traceparent: traceparA, createdAt: firstEnq, requeuedAt: enq, restartCount: 2}, {traceparent: traceparB, createdAt: firstEnq}}, wantTrace: traceA, wantLinks: []string{traceB}, wantWait: true, wantStart: enq, wantRestarts: 2, wantResumed: true, wantFirstMs: firstEnq.UnixMilli()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runStartTurnSpanCase(t, tc, pickup)
		})
	}
}

func attrMap(kvs []attribute.KeyValue) map[attribute.Key]attribute.Value {
	m := make(map[attribute.Key]attribute.Value, len(kvs))
	for _, kv := range kvs {
		m[kv.Key] = kv.Value
	}
	return m
}

func TestTurnSpanEndAttributes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		model        string
		status       string
		wantProvider string
	}{
		{name: "claude", model: "claude-opus-5-5", status: "success", wantProvider: "anthropic"},
		{name: "gemini", model: "gemini-3-pro", status: "failed", wantProvider: "gcp.gemini"},
		{name: "unknown model has no provider", model: "local-gguf", status: "", wantProvider: ""},
		{name: "no model", model: "", status: "success", wantProvider: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			have := attrMap(turnSpanEndAttributes(tc.model, runner.AgyUsage{InputTokens: 9, OutputTokens: 4, CacheReadTokens: 2, CacheCreationTokens: 1}, tc.status))
			assert.Equal(t, attribute.IntValue(9), have[runner.AttrGenAIUsageInputTokens], "input tokens")
			assert.Equal(t, attribute.IntValue(4), have[runner.AttrGenAIUsageOutputTokens], "output tokens")
			assert.Equal(t, attribute.IntValue(2), have[runner.AttrGenAIUsageCacheRead], "cache read tokens")
			assert.Equal(t, attribute.IntValue(1), have[runner.AttrGenAIUsageCacheCreation], "cache creation tokens")
			assert.Equal(t, tc.wantProvider, have[runner.AttrGenAIProviderName].AsString(), "provider")
			assert.Equal(t, tc.model, have[runner.AttrGenAIRequestModel].AsString(), "model")
			assert.Equal(t, tc.status, have[attrTurnStatus].AsString(), "status")
		})
	}
}

func TestEndTurnSpanContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		capture    bool // WorkerPoolConfig.TraceContent
		wantInput  string
		wantOutput string
	}{
		{
			name: "capture on records prompt and response", capture: true,
			wantInput:  `[{"role":"user","parts":[{"type":"text","content":"what's the weather?"}]}]`,
			wantOutput: `[{"role":"assistant","parts":[{"type":"text","content":"Hello from mock voice."}]}]`,
		},
		{name: "capture off records no content"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			pool := New(nil, WorkerPoolConfig{TraceContent: tc.capture, TracerProvider: tp})
			spawner := newEventDrivenVoiceDaemonSpawner(voiceProcessPoolSpawnerConfig{
				resultStatus:   "SUCCESS",
				resultResponse: "Hello from mock voice.",
			})
			pool.voiceProcessPool = runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, spawner)
			defer pool.Stop()
			_, _, err := pool.ExecuteVoiceTurn(context.Background(), "what's the weather?", "kiosk", nil)
			require.NoError(t, err, "ExecuteVoiceTurn")
			var roots []sdktrace.ReadOnlySpan
			for _, s := range rec.Ended() {
				if s.Name() == runner.OperationInvokeAgent {
					roots = append(roots, s)
				}
			}
			require.Len(t, roots, 1, "ended invoke_agent spans")
			have := attrMap(roots[0].Attributes())
			assert.Equal(t, tc.wantInput, have[tracing.AttrGenAIInputMessages].AsString(), "input")
			assert.Equal(t, tc.wantOutput, have[tracing.AttrGenAIOutputMessages].AsString(), "output")
		})
	}
}

// overflowTestLease is a lease served by an InterchangeablePool worker.
type overflowTestLease struct {
	testSessionLease

	overflow bool
}

func (l *overflowTestLease) IsOverflow() bool { return l.overflow }

func TestLeaseSpanAttributes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		lease     runner.SessionLease
		ephemeral bool
		want      map[attribute.Key]attribute.Value
	}{
		{name: "new conversation", lease: &testSessionLease{turnCount: 1}, want: map[attribute.Key]attribute.Value{attrNewConversation: attribute.BoolValue(true), attrSessionEphemeral: attribute.BoolValue(false)}},
		{name: "resumed conversation", lease: &testSessionLease{turnCount: 7}, want: map[attribute.Key]attribute.Value{attrNewConversation: attribute.BoolValue(false), attrSessionEphemeral: attribute.BoolValue(false)}},
		{name: "fixed interchangeable worker", lease: &overflowTestLease{}, ephemeral: true, want: map[attribute.Key]attribute.Value{attrNewConversation: attribute.BoolValue(true), attrSessionEphemeral: attribute.BoolValue(true), attrSessionOverflow: attribute.BoolValue(false)}},
		{name: "on-demand overflow worker", lease: &overflowTestLease{overflow: true}, ephemeral: true, want: map[attribute.Key]attribute.Value{attrNewConversation: attribute.BoolValue(true), attrSessionEphemeral: attribute.BoolValue(true), attrSessionOverflow: attribute.BoolValue(true)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, fmt.Sprint(tc.want), fmt.Sprint(attrMap(leaseSpanAttributes(tc.lease, tc.ephemeral))), "leaseSpanAttributes")
		})
	}
}

// wantPromptSpan describes one expected span: its parent span name ("" skips the parent check),
// a subset of its attributes, and whether it carries an error status.
type wantPromptSpan struct {
	name, parent string
	attrs        []attribute.KeyValue
	errored      bool
}

// newPromptBuildRecorder returns a tracer provider recording into rec and a ctx carrying an open
// prompt.build span from it.
func newPromptBuildRecorder() (*tracetest.SpanRecorder, *sdktrace.TracerProvider, context.Context, trace.Span) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt) //nolint:spancheck // the caller ends the span
	return rec, tp, ctx, root                                              //nolint:spancheck // the caller ends the span
}

// assertPromptSpans checks every wanted span exists exactly once with the wanted parent, attributes
// and status, and that no absent span was recorded.
func assertPromptSpans(t *testing.T, ended []sdktrace.ReadOnlySpan, want []wantPromptSpan, absent []string) {
	t.Helper()
	byName, counts := map[string]sdktrace.ReadOnlySpan{}, map[string]int{}
	for _, s := range ended {
		byName[s.Name()] = s
		counts[s.Name()]++
	}
	for _, w := range want {
		s, ok := byName[w.name]
		if !assert.True(t, ok, "missing span %q", w.name) {
			continue
		}
		assert.Equal(t, 1, counts[w.name], "span %q recorded", w.name)
		if w.parent != "" {
			p, ok := byName[w.parent]
			if assert.True(t, ok, "parent span %q missing for %q", w.parent, w.name) {
				assert.Equal(t, p.SpanContext().SpanID(), s.Parent().SpanID(), "span %q not parented under %q", w.name, w.parent)
			}
		}
		have := attrMap(s.Attributes())
		for _, kv := range w.attrs {
			got, ok := have[kv.Key]
			assert.True(t, ok, "span %q attr %s present", w.name, kv.Key)
			assert.Equal(t, kv.Value, got, "span %q attr %s", w.name, kv.Key)
		}
		assert.Equal(t, w.errored, s.Status().Code == codes.Error, "span %q errored (status %v)", w.name, s.Status())
	}
	for _, name := range absent {
		assert.Equal(t, 0, counts[name], "unexpected span %q", name)
	}
}
