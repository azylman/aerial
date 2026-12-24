package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

func (p *InterchangeablePool) Workers() []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.workers))
	copy(out, p.workers)
	return out
}

func (p *InterchangeablePool) AvailableCount() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.free)
}

func (p *InterchangeablePool) WaitBackground() {
	if p == nil {
		return
	}
	p.bgWg.Wait()
	if p.underlying != nil {
		waitPoolBackground(p.underlying)
	}
}

func handleTestSpawnerInput(inR io.Reader, outW io.WriteCloser, sessUUID string, id int64, onPrompt []func(prompt string)) {
	defer outW.Close()
	if _, err := fmt.Fprintf(outW, `{"event":"init","conversation_id":%q}`+"\n", sessUUID); err != nil {
		return
	}
	buf := make([]byte, 4096)
	for {
		n, err := inR.Read(buf)
		if err != nil {
			return
		}
		if n <= 0 {
			continue
		}
		prompt := string(buf[:n])
		for _, fn := range onPrompt {
			if fn != nil {
				fn(prompt)
			}
		}
		resp := fmt.Sprintf("response-to-%d", id)
		if strings.Contains(prompt, "custom-prompt") {
			resp = "custom-result-ok"
		}
		if _, err := fmt.Fprintf(outW, `{"event":"result","result":{"status":"SUCCESS","response":%q}}`+"\n", resp); err != nil {
			return
		}
	}
}

// Helper mock spawner that generates deterministic sequential session UUIDs
// and responds to user prompts with structured result events.
func createTestSpawner(onPrompt ...func(prompt string)) *MockDaemonSpawner {
	var spawnCount atomic.Int64
	return &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			id := spawnCount.Add(1)
			sessUUID := fmt.Sprintf("550e8400-e29b-41d4-a716-%012d", id)
			outR, outW := io.Pipe()
			inR, inW := io.Pipe()
			go handleTestSpawnerInput(inR, outW, sessUUID, id, onPrompt)
			return inW, outR, io.NopCloser(strings.NewReader("")), &MockProcessHandle{pid: int(id * 100)}, nil
		},
	}
}

func newTestInterchangeablePool(t *testing.T, workers int, prefix, model string, spawner DaemonSpawner) *InterchangeablePool {
	t.Helper()
	if spawner == nil {
		spawner = createTestSpawner()
	}
	cfg := PoolConfig{}
	if model != "" {
		cfg.DefaultModel = model
	}
	underlying := NewUnifiedProcessPool(cfg, spawner)
	t.Cleanup(func() { _ = underlying.Close() })
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{WorkerCount: workers, KeyPrefix: prefix})
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func TestInterchangeablePool_InitializationAndConfig(t *testing.T) {
	var spawns atomic.Int32
	mock := createTestSpawner()
	orig := mock.SpawnFn
	mock.SpawnFn = func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
		spawns.Add(1)
		return orig(ctx, cfg)
	}
	pool := newTestInterchangeablePool(t, 3, "custom:worker", "test-model", mock)
	require.NoError(t, pool.Initialize(context.Background()), "Initialize failed")
	waitPoolBackground(pool.Underlying())
	workers := pool.Workers()
	require.Equal(t, []string{"custom:worker-0", "custom:worker-1", "custom:worker-2"}, workers, "worker keys")
	require.Equal(t, 3, pool.AvailableCount(), "available workers")
	require.GreaterOrEqual(t, spawns.Load(), int32(3), "spawns")
	defPool := newTestInterchangeablePool(t, 0, "", "", nil)
	require.Empty(t, defPool.Workers(), "zero worker count should register zero prewarmed workers")
	require.Equal(t, 0, defPool.AvailableCount(), "zero worker count should have zero available prewarmed workers")

	negPool := newTestInterchangeablePool(t, -2, "", "", nil)
	require.Empty(t, negPool.Workers(), "negative worker count should clamp to zero")
}

func TestInterchangeablePool_ZeroPrewarmedWorkersOnDemand(t *testing.T) {
	t.Parallel()

	var spawns atomic.Int32
	mock := createTestSpawner()
	orig := mock.SpawnFn
	mock.SpawnFn = func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
		spawns.Add(1)
		return orig(ctx, cfg)
	}

	pool := newTestInterchangeablePool(t, 0, "", "", mock)
	ctx := context.Background()
	require.NoError(t, pool.Initialize(ctx), "Initialize failed")
	waitPoolBackground(pool.Underlying())

	require.Empty(t, pool.Workers(), "expected zero prewarmed workers")
	require.Equal(t, int32(0), spawns.Load(), "expected zero prewarmed spawns on Initialize")

	resp, err := pool.ExecuteEphemeral(ctx, "classifier-target", "custom-prompt")
	require.NoError(t, err, "ExecuteEphemeral with zero prewarmed workers")
	assert.Equal(t, "custom-result-ok", resp)
	assert.Equal(t, int32(1), spawns.Load(), "expected one on-demand spawn")

	pool.WaitBackground()
	_, exists := pool.Underlying().Get("ephemeral:worker-ondemand-1")
	assert.False(t, exists, "expected on-demand worker to be evicted on release")
}

func TestInterchangeablePool_LeaseAutoRotateAndRelease(t *testing.T) {
	pool := newTestInterchangeablePool(t, 1, "", "", nil)
	ctx := context.Background()

	l1, err1 := pool.AcquireLease(ctx, "target-1")
	require.NoError(t, err1, "AcquireLease l1")
	res1, execErr1 := l1.Execute(ctx, &TurnContext{TurnID: "turn-1", Prompt: "hello 1", Ctx: ctx})
	require.NoError(t, execErr1, "l1.Execute")
	require.NoError(t, l1.Release(), "l1.Release")
	pool.WaitBackground()
	l2, err2 := pool.AcquireLease(ctx, "target-1")
	require.NoError(t, err2, "AcquireLease l2")
	res2, execErr2 := l2.Execute(ctx, &TurnContext{TurnID: "turn-2", Prompt: "hello 2", Ctx: ctx})
	require.NoError(t, execErr2, "l2.Execute")
	require.NoError(t, l2.Release(), "l2.Release")
	pool.WaitBackground()

	require.NotEmpty(t, l1.SessionID(), "l1 session ID")
	require.NotEmpty(t, l2.SessionID(), "l2 session ID")
	require.NotEqual(t, l1.SessionID(), l2.SessionID(), "auto-rotated session ID")
	require.Equal(t, "response-to-1", res1.Response)
	require.Equal(t, "response-to-2", res2.Response)
	require.Equal(t, 1, pool.AvailableCount(), "available workers")

	errMock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			outR, outW := io.Pipe()
			inR, inW := io.Pipe()
			_ = inR.Close()
			go func() {
				defer outW.Close()
				_, _ = outW.Write([]byte(`{"event":"init","session_id":"550e8400-e29b-41d4-a716-446655440002"}` + "\n"))
			}()
			return inW, outR, io.NopCloser(strings.NewReader("")), &MockProcessHandle{pid: 500}, nil
		},
	}
	errPool := newTestInterchangeablePool(t, 1, "", "", errMock)
	_, ephErr := errPool.ExecuteEphemeral(ctx, "target", "trigger write error")
	require.Error(t, ephErr, "expected write error")
	errPool.WaitBackground()

	lNilCtx, acqNilErr := pool.AcquireLease(ctx, "target-nil")
	require.NoError(t, acqNilErr, "AcquireLease lNilCtx")
	_, nilExecErr := lNilCtx.Execute(ctx, nil)
	require.Error(t, nilExecErr, "expected nil TurnContext error")
	require.NoError(t, lNilCtx.Release(), "lNilCtx.Release")
	pool.WaitBackground()

	assert.Equal(t, 1, errPool.AvailableCount(), "expected worker released after send error")
	assert.Equal(t, 1, pool.AvailableCount(), "expected worker released after nil turnCtx")
}

func verifyOnDemandLease(ctx context.Context, t *testing.T, pool *InterchangeablePool, targetKey, workerKey, prompt string) {
	t.Helper()
	lease, err := pool.AcquireLease(ctx, targetKey)
	require.NoError(t, err, "AcquireLease %s error", targetKey)
	d, ok := pool.Underlying().Get(workerKey)
	require.True(t, ok, "expected on-demand worker %s active", workerKey)
	require.NotNil(t, d, "expected on-demand worker %s active", workerKey)
	_, err = lease.Execute(ctx, &TurnContext{TurnID: "turn-" + targetKey, Prompt: prompt, Ctx: ctx})
	require.NoError(t, err, "lease %s Execute error", targetKey)
	require.NoError(t, lease.Release(), "lease %s Release", targetKey)
	pool.WaitBackground()
	dAfter, ok := pool.Underlying().Get(workerKey)
	require.False(t, ok, "expected on-demand worker %s evicted", workerKey)
	require.Nil(t, dAfter, "expected on-demand worker %s evicted", workerKey)
}

func TestInterchangeablePool_ConcurrencyAndSaturation(t *testing.T) {
	turnBlockers := make(map[string]chan struct{})
	var mu sync.Mutex

	mock := createTestSpawner(func(prompt string) {
		mu.Lock()
		var blocker chan struct{}
		for k, ch := range turnBlockers {
			if strings.Contains(prompt, k) {
				blocker = ch
				break
			}
		}
		mu.Unlock()
		if blocker != nil {
			<-blocker
		}
	})

	pool := newTestInterchangeablePool(t, 2, "", "", mock)
	ctx := context.Background()

	b1, b2 := make(chan struct{}), make(chan struct{})
	mu.Lock()
	turnBlockers["prompt-1"], turnBlockers["prompt-2"] = b1, b2
	mu.Unlock()

	l1, err := pool.AcquireLease(ctx, "c1")
	require.NoError(t, err, "l1 AcquireLease error")
	l2, err := pool.AcquireLease(ctx, "c2")
	require.NoError(t, err, "l2 AcquireLease error")

	require.Zero(t, pool.AvailableCount(), "available workers")

	verifyOnDemandLease(ctx, t, pool, "c3", "ephemeral:worker-ondemand-1", "prompt-3")
	verifyOnDemandLease(ctx, t, pool, "c4", "ephemeral:worker-ondemand-2", "custom-prompt")

	close(b1)
	_, err = l1.Execute(ctx, &TurnContext{TurnID: "t1", Prompt: "prompt-1", Ctx: ctx})
	require.NoError(t, err, "l1.Execute")
	require.NoError(t, l1.Release(), "l1.Release")
	close(b2)
	_, err = l2.Execute(ctx, &TurnContext{TurnID: "t2", Prompt: "prompt-2", Ctx: ctx})
	require.NoError(t, err, "l2.Execute")
	require.NoError(t, l2.Release(), "l2.Release")
	pool.WaitBackground()
	assert.Equal(t, 2, pool.AvailableCount(), "available workers")
}

func TestInterchangeablePool_ContextCancellation(t *testing.T) {
	pool := newTestInterchangeablePool(t, 1, "", "", nil)
	ctxCancelled, cancelTimeout := context.WithCancel(context.Background())
	cancelTimeout()
	_, err2 := pool.AcquireLease(ctxCancelled, "c2")
	assert.ErrorIs(t, err2, context.Canceled)

	ctx, cancel := context.WithCancel(context.Background())
	mockSlow := createTestSpawner(func(string) {
		cancel()
		<-t.Context().Done()
	})
	poolSlow := newTestInterchangeablePool(t, 1, "", "", mockSlow)
	lSlow, err := poolSlow.AcquireLease(ctx, "c-cancel")
	require.NoError(t, err, "AcquireLease lSlow")
	_, err = lSlow.Execute(ctx, &TurnContext{TurnID: "t-cancel", Prompt: "long running", Ctx: ctx})
	require.Error(t, err, "expected canceled error")
	require.NoError(t, lSlow.Release(), "lSlow.Release")
	poolSlow.WaitBackground()
	assert.Equal(t, 1, poolSlow.AvailableCount(), "expected worker returned after cancelled turn")
}

func TestInterchangeablePool_BoundedOverflowAndQueueing(t *testing.T) {
	t.Parallel()
	mock := createTestSpawner()
	underlying := NewUnifiedProcessPool(PoolConfig{}, mock)
	t.Cleanup(func() { _ = underlying.Close() })

	// Pool with 1 prewarmed worker and MaxOverflow: 1
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 1,
		MaxOverflow: 1,
		KeyPrefix:   "test:overflow",
	})
	t.Cleanup(func() { _ = pool.Close() })

	ctx := context.Background()

	// 1. Lease 1 takes the 1 prewarmed worker.
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err, "unexpected error acquiring l1")
	if isl1, ok := l1.(*interchangeableSessionLease); assert.True(t, ok, "l1 type") {
		assert.False(t, isl1.IsOverflow(), "expected l1 to not be overflow")
	}

	// 2. Lease 2 takes the 1 overflow slot.
	l2, err := pool.AcquireLease(ctx, "req-2")
	require.NoError(t, err, "unexpected error acquiring l2")
	if isl2, ok := l2.(*interchangeableSessionLease); assert.True(t, ok, "l2 type") {
		assert.True(t, isl2.IsOverflow(), "expected l2 to be overflow")
	}

	// 3. Lease 3 with timeout should block and fail with DeadlineExceeded because both slots are busy.
	ctxTimeout, cancelTimeout := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancelTimeout()
	_, err = pool.AcquireLease(ctxTimeout, "req-3")
	require.ErrorIs(t, err, context.DeadlineExceeded, "l3")

	// 4. Release overflow lease l2. Now an overflow slot opens up.
	err = l2.Release()
	require.NoError(t, err, "unexpected error releasing l2")

	// 5. Now lease 4 can successfully acquire the overflow slot.
	l4, err := pool.AcquireLease(ctx, "req-4")
	require.NoError(t, err, "unexpected error acquiring l4")
	if isl4, ok := l4.(*interchangeableSessionLease); assert.True(t, ok, "l4 type") {
		assert.True(t, isl4.IsOverflow(), "expected l4 to be overflow")
	}
	require.NoError(t, l4.Release(), "l4.Release")
	require.NoError(t, l1.Release(), "l1.Release")
	pool.WaitBackground()
}

func TestInterchangeablePool_BoundedOverflow_ContextCancellation(t *testing.T) {
	t.Parallel()
	mock := createTestSpawner()
	underlying := NewUnifiedProcessPool(PoolConfig{}, mock)
	t.Cleanup(func() { _ = underlying.Close() })

	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 1,
		MaxOverflow: 1,
	})
	t.Cleanup(func() { _ = pool.Close() })

	ctx := context.Background()
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err, "l1 error")
	defer l1.Release()
	l2, err := pool.AcquireLease(ctx, "req-2")
	require.NoError(t, err, "l2 error")
	defer l2.Release()

	cancelCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan error, 1)
	go func() {
		_, err := pool.AcquireLease(cancelCtx, "req-wait")
		doneCh <- err
	}()

	cancel()

	select {
	case err := <-doneCh:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for cancelled lease acquisition")
	}
}

func TestInterchangeablePool_BoundedOverflow_WaitingForWorkerReturn(t *testing.T) {
	t.Parallel()
	mock := createTestSpawner()
	underlying := NewUnifiedProcessPool(PoolConfig{}, mock)
	t.Cleanup(func() { _ = underlying.Close() })

	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 1,
		MaxOverflow: 1,
	})
	t.Cleanup(func() { _ = pool.Close() })

	ctx := context.Background()
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err, "l1")
	l2, err := pool.AcquireLease(ctx, "req-2")
	require.NoError(t, err, "l2")
	defer l2.Release()

	l3Ch := make(chan SessionLease, 1)
	errCh := make(chan error, 1)
	go func() {
		l, err := pool.AcquireLease(ctx, "req-3")
		if err != nil {
			errCh <- err
			return
		}
		l3Ch <- l
	}()

	require.NoError(t, l1.Release(), "l1.Release")

	select {
	case l3 := <-l3Ch:
		if isl, ok := l3.(*interchangeableSessionLease); assert.True(t, ok, "l3 type") {
			assert.False(t, isl.IsOverflow(), "expected l3 to acquire prewarmed worker, got overflow")
		}
		require.NoError(t, l3.Release(), "l3.Release")
	case err := <-errCh:
		require.FailNow(t, "unexpected error for l3", "%v", err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for l3 to acquire returned prewarmed worker")
	}
}

func TestInterchangeablePool_BoundedOverflow_PoolCloseWhileWaiting(t *testing.T) {
	t.Parallel()
	mock := createTestSpawner()
	underlying := NewUnifiedProcessPool(PoolConfig{}, mock)
	t.Cleanup(func() { _ = underlying.Close() })

	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 1,
		MaxOverflow: 1,
	})

	ctx := context.Background()
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err, "l1")
	defer l1.Release()
	l2, err := pool.AcquireLease(ctx, "req-2")
	require.NoError(t, err, "l2")
	defer l2.Release()

	errCh := make(chan error, 1)
	go func() {
		_, err := pool.AcquireLease(ctx, "req-3")
		errCh <- err
	}()

	_ = pool.Close()

	select {
	case err := <-errCh:
		require.ErrorContains(t, err, "closed")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for pool close to unblock waiter")
	}
}

func TestTurnError_Unwrap(t *testing.T) {
	t.Parallel()
	baseErr := errors.New("underlying error")
	te := &TurnError{Err: baseErr, Usage: AgyUsage{InputTokens: 5}}
	require.ErrorIs(t, te, baseErr)
	require.ErrorIs(t, te.Unwrap(), baseErr, "Unwrap")
}

func checkInterchangeableNilPool(ctx context.Context, t *testing.T) {
	t.Helper()
	var nilPool *InterchangeablePool
	_, ngErr := nilPool.AcquireLease(ctx, "t")
	_, neErr := nilPool.ExecuteEphemeral(ctx, "t", "p")
	_, nlErr := nilPool.EphemeralLLMFunc("t")(ctx, "m", "p")
	nilPool.SetTranscriptRescuer(nil)
	nilPool.UpdateModel("claude-sonnet-5-5-low")
	nilPool.UpdateEngine("claude", "claude")
	nilPool.UpdateWorkerCount(2)
	nilPool.MarkDirty()
	nilPool.WaitBackground()
	nilPool.SetSessionManager(nil)
	nilPool.returnWorker("ephemeral:worker-0")
	assert.NoError(t, nilPool.Close(), "nilPool.Close")
	assert.Nil(t, nilPool.Workers(), "nilPool.Workers")
	assert.Zero(t, nilPool.AvailableCount(), "nilPool.AvailableCount")
	assert.Error(t, nilPool.Initialize(ctx), "nilPool.Initialize")
	assert.Error(t, ngErr, "nilPool.AcquireLease")
	assert.Error(t, neErr, "nilPool.ExecuteEphemeral")
	assert.Error(t, nlErr, "nilPool.EphemeralLLMFunc")
}

func checkInterchangeableClosedAndFailurePools(ctx context.Context, t *testing.T) {
	t.Helper()
	poolWaiting := newTestInterchangeablePool(t, 1, "", "", nil)
	wLease, err := poolWaiting.AcquireLease(ctx, "t1")
	require.NoError(t, err, "AcquireLease wLease")
	wOverflowLease, err := poolWaiting.AcquireLease(ctx, "t2")
	require.NoError(t, err, "AcquireLease wOverflowLease")
	_ = poolWaiting.Close()
	require.NoError(t, wLease.Release(), "wLease.Release")
	require.NoError(t, wOverflowLease.Release(), "wOverflowLease.Release")
	poolWaiting.evictOverflow("ephemeral:worker-ondemand-closed")
	runtime.Gosched()

	_, wgErr := poolWaiting.AcquireLease(ctx, "target")
	_, weErr := poolWaiting.ExecuteEphemeral(ctx, "target", "prompt")
	assert.ErrorContains(t, wgErr, "closed", "AcquireLease on closed poolWaiting")
	assert.NoError(t, poolWaiting.Close(), "second Close")
	assert.Error(t, poolWaiting.Initialize(ctx), "Initialize on closed poolWaiting")
	assert.Error(t, weErr, "ExecuteEphemeral on closed poolWaiting")

	poolNoUnderlying := NewInterchangeablePool(nil, InterchangeablePoolConfig{WorkerCount: 1})
	defer poolNoUnderlying.Close()
	_, nuErr := poolNoUnderlying.AcquireLease(ctx, "t")
	failSpawner := &MockDaemonSpawner{SpawnFn: func(context.Context, DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
		return nil, nil, nil, nil, errors.New("spawn error")
	}}
	failPool := newTestInterchangeablePool(t, 1, "", "", failSpawner)
	_, fErr := failPool.AcquireLease(ctx, "t")
	assert.NoError(t, poolNoUnderlying.Initialize(ctx), "Initialize without underlying")
	assert.Error(t, nuErr, "AcquireLease without underlying")
	assert.Error(t, fErr, "AcquireLease with failing spawner")
	assert.Equal(t, 1, failPool.AvailableCount(), "failPool available workers")
}

func TestInterchangeablePool_DelegationAndErrorGuards(t *testing.T) {
	pool := newTestInterchangeablePool(t, 2, "", "gemini-2.5-flash", nil)
	underlying := pool.Underlying()
	ctx := context.Background()

	res, eErr := pool.ExecuteEphemeral(ctx, "any-target", "custom-prompt-1")
	res2, lErr := pool.EphemeralLLMFunc("any-target")(ctx, "model", "custom-prompt-2")
	require.NoError(t, eErr, "ExecuteEphemeral")
	require.Equal(t, "custom-result-ok", res, "ExecuteEphemeral")
	require.NoError(t, lErr, "EphemeralLLMFunc")
	require.Equal(t, "custom-result-ok", res2, "EphemeralLLMFunc")
	pool.WaitBackground()

	pool.SetTranscriptRescuer(func(context.Context, string, time.Time) string { return "rescued" })
	pool.UpdateModel("claude-sonnet-5-5-low")
	pool.UpdateEngine("claude", "/usr/bin/claude")
	pool.MarkDirty()
	pool.WaitBackground()
	require.Equal(t, "claude-sonnet-5-5-low", underlying.cfg.Model, "underlying model")
	require.Equal(t, "claude", underlying.cfg.Engine, "underlying engine")
	require.Equal(t, "/usr/bin/claude", underlying.cfg.ClaudeBin, "underlying ClaudeBin")
	lease, sErr := pool.AcquireLease(ctx, "any")
	pool.SetSessionManager(nil)
	require.NoError(t, sErr, "unexpected AcquireLease error")
	require.NoError(t, lease.Release(), "lease.Release")
	pool.WaitBackground()

	checkInterchangeableNilPool(ctx, t)
	checkInterchangeableClosedAndFailurePools(ctx, t)

	var nilDaemon *StreamingDaemon
	assert.Empty(t, nilDaemon.SessionID(), "nil daemon SessionID")
}

func checkInterchangeableNilLease(ctx context.Context, t *testing.T) {
	t.Helper()
	var nilLease *interchangeableSessionLease
	nilLease.MarkDirty()
	_, nlExec := nilLease.Execute(ctx, nil)
	assert.Empty(t, nilLease.SessionID(), "nilLease.SessionID")
	assert.Zero(t, nilLease.TurnCount(), "nilLease.TurnCount")
	assert.Empty(t, nilLease.PreviousSessionID(), "nilLease.PreviousSessionID")
	assert.False(t, nilLease.IsCold(), "nilLease.IsCold")
	assert.True(t, nilLease.IsEphemeral(), "nilLease.IsEphemeral")
	assert.Error(t, nlExec, "nilLease.Execute")
	assert.NoError(t, nilLease.Release(), "nilLease.Release")
}

func checkInterchangeableInvalidAcquires(ctx context.Context, t *testing.T) {
	t.Helper()
	var nilPool *InterchangeablePool
	closedPool := newTestInterchangeablePool(t, 1, "", "", nil)
	require.NoError(t, closedPool.Initialize(ctx), "Initialize")
	_ = closedPool.Close()

	poolCancelled := newTestInterchangeablePool(t, 1, "", "", nil)
	_, popped := poolCancelled.tryPopFree()
	require.True(t, popped)
	ctxCancelled, cancel := context.WithCancel(ctx)
	cancel()

	pNoUnder := &InterchangeablePool{free: []string{"w1"}, activeSet: map[string]bool{"w1": true}, checkedOut: make(map[string]bool)}
	pClosedFlag := &InterchangeablePool{free: []string{"w1"}, activeSet: map[string]bool{"w1": true}, checkedOut: make(map[string]bool)}
	pClosedFlag.closed.Store(true)

	for name, p := range map[string]*InterchangeablePool{"nil": nilPool, "closed": closedPool, "cancelled": poolCancelled, "noUnder": pNoUnder, "closedFlag": pClosedFlag} {
		c := ctx
		if name == "cancelled" {
			c = ctxCancelled
		}
		_, aErr := p.AcquireLease(c, "k")
		assert.Error(t, aErr, "expected error from %s pool AcquireLease", name)
	}
}

func TestInterchangeablePool_AcquireLeaseAndMetadata(t *testing.T) {
	pool := newTestInterchangeablePool(t, 2, "", "", nil)
	ctx := context.Background()
	require.NoError(t, pool.Initialize(ctx), "Initialize error")

	lease, err := pool.AcquireLease(ctx, "target-key")
	require.NoError(t, err, "AcquireLease error")
	firstSessionID := lease.SessionID()
	lease.MarkDirty()
	require.NotEmpty(t, firstSessionID, "lease session ID")
	require.Empty(t, lease.PreviousSessionID(), "lease PreviousSessionID")
	require.False(t, lease.IsCold(), "lease IsCold")
	require.True(t, lease.IsEphemeral(), "lease IsEphemeral")
	require.GreaterOrEqual(t, lease.TurnCount(), 0, "lease TurnCount")

	res, execErr := lease.Execute(ctx, &TurnContext{TurnID: "turn-1", Prompt: "custom-prompt", Ctx: ctx})
	availBefore := pool.AvailableCount()
	relErr1 := lease.Release()
	pool.WaitBackground()
	relErr2 := lease.Release()
	require.NoError(t, execErr, "Execute")
	require.NotNil(t, res, "Execute result")
	require.Equal(t, "custom-result-ok", res.Response)
	require.NoError(t, relErr1, "first Release")
	require.NoError(t, relErr2, "second Release")
	require.Equal(t, availBefore+1, pool.AvailableCount(), "available workers after Release")

	leaseSum, sumErr := pool.AcquireLease(ctx, "target-key")
	require.NoError(t, sumErr, "AcquireLease leaseSum")
	_, execSumErr := leaseSum.Execute(ctx, &TurnContext{TurnID: "turn-sum", Prompt: "custom-prompt", ThreadSummary: "should-be-stripped", Ctx: ctx})
	require.NoError(t, execSumErr, "leaseSum.Execute")
	require.NoError(t, leaseSum.Release(), "leaseSum.Release")
	pool.WaitBackground()

	verifyInterchangeableLeaseRotation(ctx, t, pool, firstSessionID)

	checkInterchangeableNilLease(ctx, t)
	checkInterchangeableInvalidAcquires(ctx, t)
}

func verifyInterchangeableLeaseRotation(ctx context.Context, t *testing.T, pool *InterchangeablePool, firstSessionID string) {
	t.Helper()
	lease2, err := pool.AcquireLease(ctx, "target-key")
	require.NoError(t, err, "AcquireLease lease2")
	lease3, err := pool.AcquireLease(ctx, "target-key")
	require.NoError(t, err, "AcquireLease lease3")
	require.NoError(t, lease2.Release(), "lease2.Release")
	require.NoError(t, lease3.Release(), "lease3.Release")
	pool.WaitBackground()
	assert.NotEqual(t, firstSessionID, lease2.SessionID(), "expected rotated session ID for lease2")
	assert.NotEqual(t, firstSessionID, lease3.SessionID(), "expected rotated session ID for lease3")
}

// replySpawner returns a spawner whose daemons announce a session and answer every prompt
// with reply.
func replySpawner(reply string) *MockDaemonSpawner {
	return &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			outR, outW := io.Pipe()
			inR, inW := io.Pipe()
			go func() {
				defer outW.Close()
				if _, err := fmt.Fprintln(outW, `{"event":"init","conversation_id":"550e8400-e29b-41d4-a716-000000000001"}`); err != nil {
					return
				}
				buf := make([]byte, 4096)
				for {
					if _, err := inR.Read(buf); err != nil {
						return
					}
					if _, err := fmt.Fprintln(outW, reply); err != nil {
						return
					}
				}
			}()
			return inW, outR, io.NopCloser(strings.NewReader("")), &MockProcessHandle{pid: 100}, nil
		},
	}
}

type wantEphemeralSpan struct {
	name       string
	parent     string // name of the parent span
	attrs      []attribute.KeyValue
	statusCode codes.Code
	statusDesc string
}

func TestInterchangeablePool_ExecuteEphemeralSpans(t *testing.T) {
	t.Parallel()
	const (
		okReply  = `{"event":"result","result":{"status":"SUCCESS","response":"a caption","usage":{"input_tokens":120,"output_tokens":30,"cache_read_tokens":80}}}`
		errReply = `{"event":"result","result":{"status":"ERROR","error":"model overloaded"}}`
	)
	usage := []attribute.KeyValue{
		attribute.Int("gen_ai.usage.input_tokens", 120), attribute.Int("gen_ai.usage.output_tokens", 30),
		attribute.Int("gen_ai.usage.cache_read.input_tokens", 80), attribute.Int("gen_ai.usage.cache_creation.input_tokens", 0),
	}
	zeroUsage := []attribute.KeyValue{
		attribute.Int("gen_ai.usage.input_tokens", 0), attribute.Int("gen_ai.usage.output_tokens", 0),
		attribute.Int("gen_ai.usage.cache_read.input_tokens", 0), attribute.Int("gen_ai.usage.cache_creation.input_tokens", 0),
	}
	agentAttrs := func(target string, u []attribute.KeyValue) []attribute.KeyValue {
		return append([]attribute.KeyValue{
			attribute.String("gen_ai.operation.name", "invoke_agent"), attribute.String("aerial.ephemeral.target", target),
			attribute.String("gen_ai.request.model", "claude-sonnet-5-5"), attribute.String("gen_ai.provider.name", "anthropic"),
		}, u...)
	}
	promptAttr := attribute.String("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"describe this frame"}]}]`)
	captionAttr := attribute.String("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"a caption"}]}]`)
	emptyReplyAttr := attribute.String("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":""}]}]`)
	tests := []struct {
		name       string
		target     string
		poolClosed bool
		capture    bool // pool records prompt/response content
		reply      string
		wantResp   string
		wantErr    string
		wantDeltas map[string]float64
		wantSpans  []wantEphemeralSpan
	}{
		{
			name: "success nests invoke_agent under caller and chat under invoke_agent", target: "vision:caption-success", reply: okReply, wantResp: "a caption",
			wantDeltas: map[string]float64{"input": 120, "output": 30, "cache_read": 80, "total": 150},
			wantSpans: []wantEphemeralSpan{
				{name: "invoke_agent", parent: "caller", attrs: agentAttrs("vision:caption-success", usage)},
				{name: "chat", parent: "invoke_agent", attrs: append([]attribute.KeyValue{attribute.String("gen_ai.operation.name", "chat")}, usage...)},
			},
		},
		{
			name: "captured content on success", target: "vision:caption-capture", capture: true, reply: okReply, wantResp: "a caption",
			wantDeltas: map[string]float64{"input": 120, "output": 30, "cache_read": 80, "total": 150},
			wantSpans: []wantEphemeralSpan{
				{name: "invoke_agent", parent: "caller", attrs: append(agentAttrs("vision:caption-capture", usage), promptAttr, captionAttr)},
				{name: "chat", parent: "invoke_agent", attrs: append([]attribute.KeyValue{attribute.String("gen_ai.operation.name", "chat")}, usage...)},
			},
		},
		{
			name: "captured content on error keeps the prompt", target: "vision:caption-err-capture", capture: true, reply: errReply, wantErr: "model overloaded",
			wantSpans: []wantEphemeralSpan{
				{name: "invoke_agent", parent: "caller", attrs: append(agentAttrs("vision:caption-err-capture", zeroUsage), promptAttr, emptyReplyAttr), statusCode: codes.Error, statusDesc: "model overloaded"},
				{name: "chat", parent: "invoke_agent", attrs: []attribute.KeyValue{attribute.String("gen_ai.operation.name", "chat")}, statusCode: codes.Error, statusDesc: "model overloaded"},
			},
		},
		{
			name: "lease acquire error", target: "vision:caption-lease-err", poolClosed: true,
			wantErr: "failed to acquire leased session: interchangeable pool is closed",
			wantSpans: []wantEphemeralSpan{
				{name: "invoke_agent", parent: "caller", attrs: agentAttrs("vision:caption-lease-err", zeroUsage), statusCode: codes.Error, statusDesc: "failed to acquire leased session: interchangeable pool is closed"},
			},
		},
		{
			name: "execute error", target: "vision:caption-exec-err", reply: errReply, wantErr: "model overloaded",
			wantSpans: []wantEphemeralSpan{
				{name: "invoke_agent", parent: "caller", attrs: agentAttrs("vision:caption-exec-err", zeroUsage), statusCode: codes.Error, statusDesc: "model overloaded"},
				{name: "chat", parent: "invoke_agent", attrs: []attribute.KeyValue{attribute.String("gen_ai.operation.name", "chat")}, statusCode: codes.Error, statusDesc: "model overloaded"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := newTestInterchangeablePool(t, 1, "", "claude-sonnet-5-5", replySpawner(tc.reply))
			pool.capture = tc.capture
			if tc.poolClosed {
				_ = pool.Close()
			}
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
			ctx, caller := tp.Tracer("test").Start(context.Background(), "caller")
			defer caller.End()

			targetKey := tc.target
			if targetKey == "" {
				targetKey = "vision:caption"
			}
			channelLabel := metrics.SanitizeChannelLabel(targetKey)

			baseline := make(map[string]float64, len(tc.wantDeltas))
			for tokenType := range tc.wantDeltas {
				baseline[tokenType] = testutil.ToFloat64(metrics.TokensTotal.WithLabelValues(tokenType, "claude-sonnet-5-5", channelLabel))
			}

			resp, err := pool.ExecuteEphemeral(ctx, targetKey, "describe this frame")
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			require.Equal(t, tc.wantResp, resp, "ExecuteEphemeral response")
			require.Equal(t, tc.wantErr, gotErr, "ExecuteEphemeral error")
			for tokenType, want := range tc.wantDeltas {
				got := testutil.ToFloat64(metrics.TokensTotal.WithLabelValues(tokenType, "claude-sonnet-5-5", channelLabel)) - baseline[tokenType]
				assert.Equal(t, want, got, "tokens_total{type=%q,model=%q,channel=%q} delta", tokenType, "claude-sonnet-5-5", channelLabel)
			}
			assertEphemeralSpans(t, rec.Ended(), caller.SpanContext().SpanID(), tc.wantSpans)
		})
	}
}

// assertEphemeralSpans checks that the ended invoke_agent and chat spans are exactly want, with
// the listed parents, attribute sets and statuses.
func assertEphemeralSpans(t *testing.T, ended []sdktrace.ReadOnlySpan, callerID trace.SpanID, want []wantEphemeralSpan) {
	t.Helper()
	ids := map[string]trace.SpanID{"caller": callerID}
	got := map[string]sdktrace.ReadOnlySpan{}
	var names []string
	for _, s := range ended {
		if s.Name() == OperationInvokeAgent || s.Name() == OperationChat {
			names = append(names, s.Name())
			got[s.Name()] = s
			ids[s.Name()] = s.SpanContext().SpanID()
		}
	}
	wantNames := make([]string, 0, len(want))
	for _, w := range want {
		wantNames = append(wantNames, w.name)
	}
	require.ElementsMatch(t, wantNames, names, "ended spans")
	for _, w := range want {
		s := got[w.name]
		assert.Equal(t, ids[w.parent], s.Parent().SpanID(), "%s parent, want %s", w.name, w.parent)
		gotAttrs, wantAttrs := attribute.NewSet(s.Attributes()...), attribute.NewSet(w.attrs...)
		assert.True(t, gotAttrs.Equals(&wantAttrs), "%s attrs = %v, want %v", w.name, gotAttrs.Encoded(attribute.DefaultEncoder()), wantAttrs.Encoded(attribute.DefaultEncoder()))
		assert.Equal(t, w.statusCode, s.Status().Code, "%s status code", w.name)
		assert.Equal(t, w.statusDesc, s.Status().Description, "%s status description", w.name)
	}
}

func TestInterchangeablePool_Model(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pool *InterchangeablePool
		want string
	}{
		{name: "nil underlying", pool: &InterchangeablePool{}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.pool.Model(), "Model()")
		})
	}
}

func TestInterchangeablePool_UnderlyingAndSessionCallbacks(t *testing.T) {
	t.Parallel()
	var nilPool *InterchangeablePool
	assert.Nil(t, nilPool.Underlying(), "expected nil Underlying from nil pool")
	nilPool.SetSessionCallbacks(nil, nil)

	pool := newTestInterchangeablePool(t, 2, "test", "test-model", nil)
	underlying := pool.Underlying()
	assert.Same(t, underlying, pool.Underlying(), "Underlying()")

	getFn := func(ctx context.Context, targetKey string) (SessionRecord, error) {
		return SessionRecord{ActiveSessionID: "sess-123"}, nil
	}
	onRotFn := func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error {
		return nil
	}
	pool.SetSessionCallbacks(getFn, onRotFn)
	underlying.mu.Lock()
	hasGet := underlying.cfg.GetSessionRecord != nil
	hasRot := underlying.cfg.OnSessionRotated != nil
	underlying.mu.Unlock()
	assert.True(t, hasGet, "expected SetSessionCallbacks to configure underlying get callback")
	assert.True(t, hasRot, "expected SetSessionCallbacks to configure underlying rotated callback")
}

func TestInterchangeablePool_LeaseRelease_CancelsInnerRotation(t *testing.T) {
	t.Parallel()
	var onSessionRotatedCalled atomic.Bool
	spawner := createTestSpawner()
	cfg := PoolConfig{
		MaxSessionTurns: 1,
		OnSessionRotated: func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error {
			onSessionRotatedCalled.Store(true)
			return nil
		},
	}
	underlying := NewUnifiedProcessPool(cfg, spawner)
	defer underlying.Close()
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{WorkerCount: 1})
	defer pool.Close()

	ctx := context.Background()
	lease, err := pool.AcquireLease(ctx, "target-1")
	require.NoError(t, err, "AcquireLease")
	initialSessID := lease.SessionID()
	_, execErr := lease.Execute(ctx, &TurnContext{TurnID: "t1", Prompt: "p1", Ctx: ctx})
	require.NoError(t, execErr, "Execute")
	require.NoError(t, lease.Release(), "Release")
	pool.WaitBackground()

	assert.False(t, onSessionRotatedCalled.Load(), "expected OnSessionRotated never to be called for interchangeable worker lease")

	lease2, err := pool.AcquireLease(ctx, "target-2")
	require.NoError(t, err, "AcquireLease 2")
	defer lease2.Release()
	assert.NotEmpty(t, lease2.SessionID(), "expected fresh rotated session ID from worker-release path")
	assert.NotEqual(t, initialSessID, lease2.SessionID(), "expected fresh rotated session ID from worker-release path")
}

func prewarmedTargetsOf(p *UnifiedProcessPool) []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]string, len(p.cfg.PrewarmedTargets))
	copy(out, p.cfg.PrewarmedTargets)
	return out
}

func TestInterchangeablePool_UpdateWorkerCount_Transitions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		initial       int
		updates       []int
		wantWorkers   []string
		wantAvailable int
		wantPrewarmed []string
	}{
		{
			name:          "grow from 1 to 3",
			initial:       1,
			updates:       []int{3},
			wantWorkers:   []string{"w-0", "w-1", "w-2"},
			wantAvailable: 3,
			wantPrewarmed: []string{"w-0", "w-1", "w-2"},
		},
		{
			name:          "shrink from 3 to 1",
			initial:       3,
			updates:       []int{1},
			wantWorkers:   []string{"w-0"},
			wantAvailable: 1,
			wantPrewarmed: []string{"w-0"},
		},
		{
			name:          "shrink to 0",
			initial:       2,
			updates:       []int{0},
			wantWorkers:   []string{},
			wantAvailable: 0,
			wantPrewarmed: []string{},
		},
		{
			name:          "shrink to 0 then grow back to 2",
			initial:       2,
			updates:       []int{0, 2},
			wantWorkers:   []string{"w-0", "w-1"},
			wantAvailable: 2,
			wantPrewarmed: []string{"w-0", "w-1"},
		},
		{
			name:          "negative count clamps to 0",
			initial:       2,
			updates:       []int{-5},
			wantWorkers:   []string{},
			wantAvailable: 0,
			wantPrewarmed: []string{},
		},
		{
			name:          "no-op when count unchanged",
			initial:       2,
			updates:       []int{2},
			wantWorkers:   []string{"w-0", "w-1"},
			wantAvailable: 2,
			wantPrewarmed: []string{"w-0", "w-1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := newTestInterchangeablePool(t, tc.initial, "w", "", nil)
			for _, next := range tc.updates {
				pool.UpdateWorkerCount(next)
			}
			pool.WaitBackground()

			assert.Equal(t, tc.wantWorkers, pool.Workers())
			assert.Equal(t, tc.wantAvailable, pool.AvailableCount())
			assert.Equal(t, tc.wantPrewarmed, prewarmedTargetsOf(pool.Underlying()))
		})
	}
}

type doneSignalContext struct {
	context.Context

	once sync.Once
	ch   chan struct{}
}

func (c *doneSignalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.ch) })
	return c.Context.Done()
}

func TestInterchangeablePool_UpdateWorkerCount_GrowWakesBlockedWaiters(t *testing.T) {
	t.Parallel()
	mock := createTestSpawner()
	underlying := NewUnifiedProcessPool(PoolConfig{}, mock)
	t.Cleanup(func() { _ = underlying.Close() })

	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 0,
		MaxOverflow: 1,
		KeyPrefix:   "w",
	})
	t.Cleanup(func() { _ = pool.Close() })

	ctx := context.Background()
	overflowLease, err := pool.AcquireLease(ctx, "overflow-holder")
	require.NoError(t, err)
	defer overflowLease.Release()

	type acqResult struct {
		lease SessionLease
		err   error
	}
	resCh := make(chan acqResult, 2)
	entered := make([]chan struct{}, 2)
	for i := range 2 {
		entered[i] = make(chan struct{})
		wCtx := &doneSignalContext{Context: ctx, ch: entered[i]}
		go func(idx int, c context.Context) {
			l, acqErr := pool.AcquireLease(c, fmt.Sprintf("waiter-%d", idx))
			resCh <- acqResult{lease: l, err: acqErr}
		}(i, wCtx)
	}

	// Wait until both waiters have reached the blocking select before growing.
	for i, ch := range entered {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			require.FailNow(t, fmt.Sprintf("timed out waiting for waiter %d to enter blocking select", i))
		}
	}
	pool.UpdateWorkerCount(2)

	// Receive both leases before releasing either so a missing grow signal or
	// missing re-signal in tryPopFree cannot be masked by an earlier release.
	leases := make([]SessionLease, 0, 2)
	gotKeys := make([]string, 0, 2)
	for range 2 {
		select {
		case res := <-resCh:
			require.NoError(t, res.err)
			require.NotNil(t, res.lease)
			iLease, ok := res.lease.(*interchangeableSessionLease)
			require.True(t, ok)
			assert.False(t, iLease.IsOverflow())
			gotKeys = append(gotKeys, iLease.workerKey)
			leases = append(leases, res.lease)
		case <-time.After(5 * time.Second):
			require.FailNow(t, "timed out waiting for UpdateWorkerCount grow to wake blocked waiter")
		}
	}
	for _, l := range leases {
		require.NoError(t, l.Release())
	}
	assert.ElementsMatch(t, []string{"w-0", "w-1"}, gotKeys)
	assert.Equal(t, []string{"w-0", "w-1"}, prewarmedTargetsOf(underlying))
	pool.WaitBackground()
}

func TestInterchangeablePool_UpdateWorkerCount_ShrinkEvictsIdleWorkers(t *testing.T) {
	t.Parallel()
	pool := newTestInterchangeablePool(t, 3, "ephemeral:worker", "", nil)
	require.NoError(t, pool.Initialize(context.Background()))
	waitPoolBackground(pool.Underlying())

	for _, key := range []string{"ephemeral:worker-0", "ephemeral:worker-1", "ephemeral:worker-2"} {
		_, ok := pool.Underlying().Get(key)
		require.True(t, ok, "expected %s live before shrink", key)
	}

	pool.UpdateWorkerCount(1)
	pool.WaitBackground()

	assert.Equal(t, []string{"ephemeral:worker-0"}, pool.Workers())
	assert.Equal(t, 1, pool.AvailableCount())
	assert.Equal(t, []string{"ephemeral:worker-0"}, prewarmedTargetsOf(pool.Underlying()))

	_, ok0 := pool.Underlying().Get("ephemeral:worker-0")
	_, ok1 := pool.Underlying().Get("ephemeral:worker-1")
	_, ok2 := pool.Underlying().Get("ephemeral:worker-2")
	assert.True(t, ok0, "retained worker-0 should remain live")
	assert.False(t, ok1, "retired idle worker-1 should be evicted")
	assert.False(t, ok2, "retired idle worker-2 should be evicted")
}

func TestInterchangeablePool_UpdateWorkerCount_ShrinkWithBusyWorker(t *testing.T) {
	t.Parallel()
	pool := newTestInterchangeablePool(t, 2, "ephemeral:worker", "", nil)
	ctx := context.Background()
	require.NoError(t, pool.Initialize(ctx))
	waitPoolBackground(pool.Underlying())

	l0, err := pool.AcquireLease(ctx, "req-0")
	require.NoError(t, err)
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err)
	require.Equal(t, 0, pool.AvailableCount())

	pool.UpdateWorkerCount(1)
	pool.WaitBackground()

	// Busy retired worker stays alive until released.
	_, ok1Before := pool.Underlying().Get("ephemeral:worker-1")
	assert.True(t, ok1Before, "in-flight retired worker-1 must not be evicted before release")
	assert.Equal(t, []string{"ephemeral:worker-0"}, pool.Workers())
	assert.Equal(t, []string{"ephemeral:worker-0"}, prewarmedTargetsOf(pool.Underlying()))

	// Releasing retired worker-1 evicts it and does not return it to the free list.
	require.NoError(t, l1.Release())
	pool.WaitBackground()
	_, ok1After := pool.Underlying().Get("ephemeral:worker-1")
	assert.False(t, ok1After, "retired worker-1 should be evicted on release")
	assert.Equal(t, 0, pool.AvailableCount(), "retired worker-1 must not return to free list")

	// Releasing active worker-0 returns it to the free list.
	require.NoError(t, l0.Release())
	pool.WaitBackground()
	_, ok0After := pool.Underlying().Get("ephemeral:worker-0")
	assert.True(t, ok0After, "active worker-0 should remain live after release")
	assert.Equal(t, 1, pool.AvailableCount(), "active worker-0 should return to free list")
}

func TestInterchangeablePool_UpdateWorkerCount_ClosedNoOp(t *testing.T) {
	t.Parallel()
	pool := newTestInterchangeablePool(t, 2, "w", "", nil)
	require.NoError(t, pool.Close())
	pool.UpdateWorkerCount(4)
	pool.UpdateWorkerCount(0)
	assert.Equal(t, []string{"w-0", "w-1"}, pool.Workers())
}

func TestInterchangeablePool_UpdateWorkerCount_ShrinkThenGrowWhileCheckedOut(t *testing.T) {
	t.Parallel()
	pool := newTestInterchangeablePool(t, 2, "ephemeral:worker", "", nil)
	ctx := context.Background()
	require.NoError(t, pool.Initialize(ctx))
	waitPoolBackground(pool.Underlying())

	l0, err := pool.AcquireLease(ctx, "req-0")
	require.NoError(t, err)
	l1, err := pool.AcquireLease(ctx, "req-1")
	require.NoError(t, err)
	require.Equal(t, 0, pool.AvailableCount())

	// Shrink out worker-1, then grow back to 2 while worker-1 is still leased.
	// worker-1 must stay checked out and unavailable until l1 releases and rotates.
	pool.UpdateWorkerCount(1)
	pool.UpdateWorkerCount(2)
	assert.Equal(t, []string{"ephemeral:worker-0", "ephemeral:worker-1"}, pool.Workers())
	assert.Equal(t, 0, pool.AvailableCount(), "checked-out worker-1 must not be re-added to free on grow")

	require.NoError(t, l1.Release())
	pool.WaitBackground()
	assert.Equal(t, 1, pool.AvailableCount(), "worker-1 should return once after release and rotation")

	l1Again, err := pool.AcquireLease(ctx, "req-2")
	require.NoError(t, err)
	iLease, ok := l1Again.(*interchangeableSessionLease)
	require.True(t, ok)
	assert.False(t, iLease.IsOverflow())
	assert.Equal(t, "ephemeral:worker-1", iLease.workerKey)

	require.NoError(t, l1Again.Release())
	require.NoError(t, l0.Release())
	pool.WaitBackground()
	assert.Equal(t, 2, pool.AvailableCount())
}

type wakeCancelContext struct {
	context.Context

	once     sync.Once
	entered  chan struct{}
	canceled atomic.Bool
}

func (c *wakeCancelContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return nil
}

func (c *wakeCancelContext) Err() error {
	if c.canceled.Load() {
		return context.Canceled
	}
	return nil
}

func TestInterchangeablePool_AcquireWorkerSlot_CancelPreservesWake(t *testing.T) {
	t.Parallel()
	underlying := NewUnifiedProcessPool(PoolConfig{}, createTestSpawner())
	t.Cleanup(func() { _ = underlying.Close() })
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount: 1,
		MaxOverflow: 1,
		KeyPrefix:   "w",
	})
	t.Cleanup(func() { _ = pool.Close() })
	ctx := context.Background()
	k0, ok := pool.tryPopFree()
	require.True(t, ok)

	// Drain the initial wakeCh token so only returnWorker can wake the waiter.
	select {
	case <-pool.wakeCh:
	default:
	}

	overflowLease, err := pool.AcquireLease(ctx, "overflow-holder")
	require.NoError(t, err)
	defer overflowLease.Release()

	entered := make(chan struct{})
	wCtx := &wakeCancelContext{Context: ctx, entered: entered}
	errCh := make(chan error, 1)
	go func(c context.Context) {
		_, _, acqErr := pool.acquireWorkerSlot(c)
		errCh <- acqErr
	}(wCtx)

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for waiter to enter blocking select")
	}

	// Flip Err() to Canceled while Done() stays open, then return k0 through the
	// real returnWorker path so the waiter can exit only by consuming wakeCh and
	// hitting the loop-top ctx.Err() check (which must call signalIfFree).
	wCtx.canceled.Store(true)
	pool.returnWorker(k0)

	select {
	case acqErr := <-errCh:
		require.ErrorIs(t, acqErr, context.Canceled)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for wake-then-cancelled waiter to return")
	}

	assert.Equal(t, 1, pool.AvailableCount())
	select {
	case <-pool.wakeCh:
	default:
		require.FailNow(t, "expected wakeCh to remain signaled while free list is non-empty")
	}
}

func TestInterchangeablePool_ReturnWorker_RetiredAndGuards(t *testing.T) {
	t.Parallel()
	pool := newTestInterchangeablePool(t, 2, "ephemeral:worker", "", nil)
	require.NoError(t, pool.Initialize(context.Background()))
	waitPoolBackground(pool.Underlying())

	// Simulate an in-flight worker-1 whose pool shrinks while rotation is running,
	// so returnWorker sees !activeSet[key].
	k0, ok := pool.tryPopFree()
	require.True(t, ok)
	k1, ok := pool.tryPopFree()
	require.True(t, ok)
	require.Equal(t, "ephemeral:worker-0", k0)
	require.Equal(t, "ephemeral:worker-1", k1)

	pool.UpdateWorkerCount(1)
	pool.returnWorker(k1)
	pool.WaitBackground()

	_, ok1 := pool.Underlying().Get(k1)
	assert.False(t, ok1, "retired worker returned directly should be evicted")
	assert.Equal(t, 0, pool.AvailableCount())

	// Returning an active worker twice must not duplicate it in free.
	pool.returnWorker(k0)
	pool.returnWorker(k0)
	assert.Equal(t, 1, pool.AvailableCount())

	// Returning on a closed pool is a no-op even when k0 is checked out.
	popped, ok := pool.tryPopFree()
	require.True(t, ok)
	require.Equal(t, k0, popped)
	require.NoError(t, pool.Close())
	pool.returnWorker(k0)
	assert.Equal(t, 0, pool.AvailableCount())
}
