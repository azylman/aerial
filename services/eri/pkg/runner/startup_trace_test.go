package runner

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type startupSpanTestCase struct {
	name         string
	opts         pipeMockSpawnerOpts
	engine       string
	inTurn       bool
	wantErr      bool
	wantSpans    []string
	wantEngine   string
	wantAttempts int
	wantSpawnErr bool
}

func checkStartupSpanAttributes(t *testing.T, s sdktrace.ReadOnlySpan, tc startupSpanTestCase) {
	t.Helper()
	if s.Name() != spanDaemonSpawn {
		return
	}
	have := map[attribute.Key]attribute.Value{}
	for _, kv := range s.Attributes() {
		have[kv.Key] = kv.Value
	}
	assert.Equal(t, attribute.StringValue(tc.wantEngine), have[attrAgentEngine], "daemon.spawn engine attr")
	assert.Equal(t, attribute.IntValue(tc.wantAttempts), have[attrDaemonAttempts], "daemon.spawn attempts attr")
	assert.Equal(t, tc.wantSpawnErr, s.Status().Code == codes.Error, "daemon.spawn status = %v", s.Status())
}

func runStartupSpansCase(t *testing.T, tc startupSpanTestCase, idx int) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	ctx := context.Background()
	var turn trace.Span
	if tc.inTurn {
		ctx, turn = tp.Tracer("test").Start(ctx, "turn")
	}
	handshakeTimeout := time.Second
	if tc.opts.skipInitOnAttempt > 0 {
		handshakeTimeout = 50 * time.Millisecond
	}
	pool := NewUnifiedProcessPool(PoolConfig{Engine: tc.engine, HandshakeTimeout: handshakeTimeout}, newPipeMockSpawner(tc.opts))
	defer pool.Close()

	lease, err := pool.AcquireLease(ctx, fmt.Sprintf("startup-%d", idx))
	if tc.wantErr {
		require.Error(t, err, "AcquireLease")
	} else {
		require.NoError(t, err, "AcquireLease")
	}
	if lease != nil {
		require.NoError(t, lease.Release(), "lease.Release")
	}
	if turn != nil {
		turn.End()
	}

	var got []string
	for _, s := range rec.Ended() {
		if s.Name() == "turn" {
			continue
		}
		got = append(got, s.Name())
		assert.Equal(t, turn.SpanContext().SpanID(), s.Parent().SpanID(), "span %q parent, want the turn span", s.Name())
		checkStartupSpanAttributes(t, s, tc)
	}
	slices.Sort(got)
	assert.Equal(t, tc.wantSpans, got, "spans")
}

func TestUnifiedProcessPool_StartupSpans(t *testing.T) {
	t.Parallel()
	tests := []startupSpanTestCase{
		{name: "turn lease records lock wait and agy spawn", inTurn: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "agy", wantAttempts: 1},
		{name: "handshake timeout retry counts both attempts", opts: pipeMockSpawnerOpts{skipInitOnAttempt: 1}, inTurn: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "agy", wantAttempts: 2},
		{name: "claude spawn covers the fork", engine: "claude", inTurn: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "claude", wantAttempts: 1},
		{name: "codex spawn covers the fork", engine: "codex", inTurn: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "codex", wantAttempts: 1},
		{name: "muse spawn covers the fork", engine: "muse", inTurn: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "muse", wantAttempts: 1},
		{name: "spawn failure marks the span", opts: pipeMockSpawnerOpts{spawnErrOn: 1}, inTurn: true, wantErr: true, wantSpans: []string{spanDaemonSpawn, spanSessionLockWait}, wantEngine: "agy", wantAttempts: 1, wantSpawnErr: true},
		{name: "background lease without a turn records nothing"},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runStartupSpansCase(t, tc, i)
		})
	}
}

func TestStreamingDaemon_RecordDaemonInit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		line       string
		inflight   bool
		wantEvents []string
	}{
		{name: "claude init marks the in-flight turn", line: `{"type":"system","subtype":"init","session_id":"11111111-2222-3333-4444-555555555555"}`, inflight: true, wantEvents: []string{eventDaemonInit}},
		{name: "other system messages are ignored", line: `{"type":"system","subtype":"status"}`, inflight: true},
		{name: "init with no in-flight turn records nothing", line: `{"type":"system","subtype":"init","session_id":"11111111-2222-3333-4444-555555555555"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			ctx, turn := tp.Tracer("test").Start(context.Background(), "turn")
			d := &StreamingDaemon{cfg: DaemonConfig{Engine: "claude"}, claudeToolIDs: make(map[string]int)}
			if tc.inflight {
				enqueueInflightTurn(d, "t1", newMockTurnSink(), func(tc *TurnContext) { tc.Ctx = ctx })
			}
			d.dispatchNDJSONLine(tc.line)
			turn.End()

			events := rec.Ended()[0].Events()
			got := make([]string, 0, len(events))
			for _, ev := range events {
				got = append(got, ev.Name)
			}
			if len(tc.wantEvents) == 0 {
				assert.Empty(t, got, "turn events")
			} else {
				assert.Equal(t, tc.wantEvents, got, "turn events")
			}
		})
	}
}
