package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestUnifiedProcessPool_SessionPropagation_Suite(t *testing.T) {
	tests := []struct {
		name, inputSessID, secondSessID, expectCapturedSess, expectSessID string
		initialTurns, expectSpawns                                        int
		expectSecondDiff                                                  bool
	}{
		{name: "PropagatesCustomSessionID", inputSessID: "11111111-2222-3333-4444-555555555555", secondSessID: "11111111-2222-3333-4444-555555555555", expectCapturedSess: "11111111-2222-3333-4444-555555555555", expectSessID: "11111111-2222-3333-4444-555555555555", expectSpawns: 1},
		{name: "FreshSessionOnEmptyID", inputSessID: "", expectCapturedSess: "", expectSessID: "00000000-0000-0000-0000-000000000001", expectSpawns: 1},
		{name: "MismatchedSessionIDRotates", inputSessID: "11111111-1111-1111-1111-111111111111", secondSessID: "22222222-2222-2222-2222-222222222222", expectCapturedSess: "11111111-1111-1111-1111-111111111111", expectSessID: "11111111-1111-1111-1111-111111111111", expectSecondDiff: true, expectSpawns: 2},
		{name: "PropagatesInitialTurnCount", inputSessID: "44444444-4444-4444-4444-444444444444", initialTurns: 5, expectCapturedSess: "44444444-4444-4444-4444-444444444444", expectSessID: "44444444-4444-4444-4444-444444444444", expectSpawns: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var capturedCfg DaemonConfig
			var spawnCount atomic.Int32
			mock := newPipeMockSpawner(pipeMockSpawnerOpts{
				onSpawn: func(cfg DaemonConfig) {
					spawnCount.Add(1)
					capturedCfg = cfg
				},
			})
			pool := NewUnifiedProcessPool(PoolConfig{}, mock)
			defer pool.Close()

			ctx := context.Background()
			var daemon *StreamingDaemon
			var err error
			if tc.initialTurns > 0 {
				daemon, err = pool.GetOrCreate(ctx, "target-prop", tc.inputSessID, tc.initialTurns)
			} else {
				daemon, err = pool.GetOrCreate(ctx, "target-prop", tc.inputSessID)
			}
			require.NoError(t, err, "GetOrCreate failed")

			assert.Equal(t, tc.expectCapturedSess, capturedCfg.SessionID, "captured session ID")
			assert.Equal(t, tc.expectSessID, daemon.SessionID(), "daemon session ID")
			if tc.initialTurns > 0 {
				assert.Equal(t, tc.initialTurns, daemon.TurnCount(), "daemon TurnCount")
			}
			if tc.secondSessID != "" {
				d2, err2 := pool.GetOrCreate(ctx, "target-prop", tc.secondSessID)
				require.NoError(t, err2, "second call")
				if tc.expectSecondDiff {
					require.NotSame(t, daemon, d2, "second call mismatch: expected a different daemon")
				} else {
					require.Same(t, daemon, d2, "second call mismatch: expected the same daemon")
				}
			}
			assert.Equal(t, tc.expectSpawns, int(spawnCount.Load()), "expected %d total spawns, got %d", tc.expectSpawns, spawnCount.Load())
		})
	}
}

type acquireLeaseSuiteCase struct {
	name, customExistingSessID, respPayload, respErr, respStatus, expectPrevSess, expectSubstantive string
	existingTurnCount, maxTurns, expectTurnCount                                                    int
	onRotatedErr                                                                                    error
	twoAttemptsThrottle, expectCold                                                                 bool
	expectExecErr, expectRotated                                                                    bool
}

func executeLeaseTurn(ctx context.Context, t *testing.T, lease SessionLease, tc acquireLeaseSuiteCase) (*TurnResult, error) {
	t.Helper()
	turnCtx := &TurnContext{TurnID: "turn-1", Prompt: "prompt-1", Ctx: ctx}
	res, execErr := lease.Execute(ctx, turnCtx)
	if tc.twoAttemptsThrottle {
		require.Error(t, execErr, "expected attempt 1 to fail on throttle")
		turnCtx2 := &TurnContext{TurnID: "turn-1-retry", Prompt: "attempt 2", Ctx: ctx}
		return lease.Execute(ctx, turnCtx2)
	}
	return res, execErr
}

func assertLeaseExecutionState(t *testing.T, res *TurnResult, execErr error, lease SessionLease, tc acquireLeaseSuiteCase) {
	t.Helper()
	if tc.expectExecErr {
		require.Error(t, execErr, "expected Execute error, got nil")
	} else {
		require.NoError(t, execErr, "unexpected Execute error")
	}
	if tc.expectSubstantive != "" && assert.NotNil(t, res, "expected response containing %q", tc.expectSubstantive) {
		assert.Contains(t, res.Response, tc.expectSubstantive, "response")
	}
	if tc.expectCold {
		assert.False(t, lease.IsCold(), "expected IsCold to be false after execution")
	}
	if tc.expectTurnCount > 0 {
		assert.Equal(t, tc.expectTurnCount, lease.TurnCount(), "TurnCount")
	}
}

func assertLeaseReleaseAndRotation(t *testing.T, pool *UnifiedProcessPool, lease SessionLease, targetKey, pinnedSessID string, rotatedOld, rotatedNew *string, rotationCalled *bool, tc acquireLeaseSuiteCase) {
	t.Helper()
	relErr := lease.Release()
	waitPoolBackground(pool)
	if tc.onRotatedErr != nil {
		require.NoError(t, relErr, "expected nil Release error")
		assert.False(t, poolHasDaemon(pool, targetKey), "expected daemon evicted")
		return
	}
	require.NoError(t, relErr, "unexpected Release error")

	if tc.expectRotated {
		assert.True(t, *rotationCalled, "expected rotation to be called")
		assert.Equal(t, pinnedSessID, *rotatedOld, "rotated old session")
		assert.NotEmpty(t, *rotatedNew, "rotated new session")
		assert.NotEqual(t, *rotatedOld, *rotatedNew, "rotated new session must differ from old")
	} else {
		assert.False(t, *rotationCalled, "expected rotation NOT to be called")
	}
}

func runAcquireLeaseSuiteCase(t *testing.T, tc acquireLeaseSuiteCase) {
	t.Helper()
	ctx := context.Background()

	var rotationCalled bool
	var rotatedOld, rotatedNew string
	pinnedSessID := tc.customExistingSessID
	if pinnedSessID == "" {
		pinnedSessID = uuid.New().String()
	}

	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:        350,
		initSessID: pinnedSessID,
		onUser: func(attempt int, line string) (string, string, string) {
			if tc.twoAttemptsThrottle {
				if attempt == 1 {
					return "", "RESOURCE_EXHAUSTED: quota exceeded. Resets in 5s.", "ERROR"
				}
				return "Retry succeeded with substantive output.", "", "DONE"
			}
			return tc.respPayload, tc.respErr, tc.respStatus
		},
	})

	poolCfg := PoolConfig{
		MaxSessionTurns: tc.maxTurns,
		GetSessionRecord: func(ctx context.Context, targetKey string) (SessionRecord, error) {
			return SessionRecord{ActiveSessionID: pinnedSessID, PreviousSessionID: tc.expectPrevSess, TurnCount: tc.existingTurnCount}, nil
		},
		OnSessionRotated: func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error {
			rotationCalled = true
			rotatedOld, rotatedNew = oldSessionID, newSessionID
			return tc.onRotatedErr
		},
	}

	pool := NewUnifiedProcessPool(poolCfg, mock)
	defer pool.Close()

	targetKey := "thread-lease-" + uuid.New().String()
	lease, err := pool.AcquireLease(ctx, targetKey)
	require.NoError(t, err, "unexpected AcquireLease error")
	if tc.expectCold {
		assert.True(t, lease.IsCold(), "expected IsCold before execution to be true")
	}
	if tc.expectPrevSess != "" {
		assert.Equal(t, tc.expectPrevSess, lease.PreviousSessionID(), "prev session")
	}
	assert.Equal(t, pinnedSessID, lease.SessionID(), "session")
	assert.False(t, rotationCalled, "rotation must NOT be called before release")

	res, execErr := executeLeaseTurn(ctx, t, lease, tc)
	assertLeaseExecutionState(t, res, execErr, lease, tc)
	assertLeaseReleaseAndRotation(t, pool, lease, targetKey, pinnedSessID, &rotatedOld, &rotatedNew, &rotationCalled, tc)
}

func TestUnifiedProcessPool_AcquireLease_ValidationAndLocking(t *testing.T) {
	ctx := context.Background()

	t.Run("Validation_NilPool", func(t *testing.T) {
		var nilPool *UnifiedProcessPool
		_, err := nilPool.AcquireLease(ctx, "target")
		assert.Error(t, err, "expected error from nil pool AcquireLease")
	})

	t.Run("Validation_EmptyTarget", func(t *testing.T) {
		pool := NewUnifiedProcessPool(PoolConfig{}, &MockDaemonSpawner{})
		defer pool.Close()
		_, err := pool.AcquireLease(ctx, "   ")
		assert.Error(t, err, "expected error from empty targetKey AcquireLease")
	})

	t.Run("ConcurrencySerialization", func(t *testing.T) {
		pinnedSessID := uuid.New().String()
		mock := newPipeMockSpawner(pipeMockSpawnerOpts{
			pid:        350,
			initSessID: pinnedSessID,
			onUser: func(attempt int, line string) (string, string, string) {
				return "ok", "", ""
			},
		})

		poolCfg := PoolConfig{
			TargetLockTimeout: 200 * time.Millisecond,
			GetSessionRecord: func(ctx context.Context, targetKey string) (SessionRecord, error) {
				return SessionRecord{ActiveSessionID: pinnedSessID}, nil
			},
		}

		pool := NewUnifiedProcessPool(poolCfg, mock)
		defer pool.Close()

		targetKey := "thread-lease-" + uuid.New().String()
		lease, err := pool.AcquireLease(ctx, targetKey)
		require.NoError(t, err, "unexpected AcquireLease error")

		ctxTimeout, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		_, cErr := pool.AcquireLease(ctxTimeout, targetKey)
		require.Error(t, cErr, "expected concurrent AcquireLease timeout")

		turnCtx := &TurnContext{TurnID: "turn-1", Prompt: "prompt-1", Ctx: ctx}
		_, execErr := lease.Execute(ctx, turnCtx)
		require.NoError(t, execErr, "unexpected Execute error")

		require.NoError(t, lease.Release(), "unexpected Release error")

		lease3, err3 := pool.AcquireLease(ctx, targetKey)
		require.NoError(t, err3, "lease3 error")
		require.NoError(t, lease3.Release(), "lease3 release error")
	})
}

func TestUnifiedProcessPool_AcquireLease_Suite(t *testing.T) {
	tests := []acquireLeaseSuiteCase{
		{name: "BasicExecution", customExistingSessID: "550e8400-e29b-41d4-a716-446655440001", expectPrevSess: "550e8400-e29b-41d4-a716-446655440000", respPayload: "lease reply", expectTurnCount: 1, expectSubstantive: "lease reply", expectCold: true},
		{name: "RotationAndPersistence", maxTurns: 1, respPayload: "ok", expectRotated: true},
		{name: "PersistenceFailureRollback", maxTurns: 1, respPayload: "ok", onRotatedErr: errors.New("simulated DB latch timeout")},
		{name: "CancelRotationOnQuotaExhausted", maxTurns: 1, respErr: "RESOURCE_EXHAUSTED: quota exceeded. Resets in 30s.", respStatus: "ERROR", expectExecErr: true, expectRotated: false},
		{name: "RotatesWhenResponseSubstantiveDespiteStderrThrottle", maxTurns: 1, respPayload: "Task completed successfully and verified.", respErr: "API error (attempt 1): RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s.", respStatus: "DONE", expectRotated: true, expectSubstantive: "Task completed successfully and verified."},
		{name: "ClearsCancelRotationOnSuccessfulRetry", maxTurns: 1, twoAttemptsThrottle: true, expectRotated: true, expectSubstantive: "Retry succeeded with substantive output."},
		{name: "ConversationalRateLimitTextDoesNotCancelRotation", maxTurns: 1, respPayload: "I hit an external rate limit reached earlier, but I cached the result.", respStatus: "DONE", expectRotated: true, expectSubstantive: "rate limit reached"},
		{name: "EmptyResponse_NonQuota_MarksDirty", maxTurns: 1, respPayload: "", respStatus: "DONE", expectRotated: true},
		{name: "EmptyResponse_Quota_CancelsRotation", maxTurns: 1, respPayload: "", respErr: "RESOURCE_EXHAUSTED: quota exceeded. Resets in 30s.", respStatus: "DONE", expectRotated: false},
		{name: "PropagatesInitialTurnCountAndRotates", existingTurnCount: DefaultMaxSessionTurns - 1, respPayload: "ok", expectRotated: true, expectTurnCount: DefaultMaxSessionTurns},
		{name: "DefersRotationToTurnEndEvenIfExceeded", existingTurnCount: DefaultMaxSessionTurns, respPayload: "ok", expectRotated: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runAcquireLeaseSuiteCase(t, tc)
		})
	}
}

func TestUnifiedProcessPool_LeaseTurnSinkWrapper_AllMethods(t *testing.T) {
	inner := newMockTurnSink()
	buf := NewBufferingTurnSink(BufferingTurnSinkConfig{})
	wrapper := &leaseTurnSinkWrapper{inner: inner, buf: buf}

	wrapper.OnTurnStarted()
	wrapper.OnThinking()
	wrapper.OnStepStarted(1)
	wrapper.OnToolCall(ToolCall{Name: "bash", Command: "ls"})
	wrapper.OnToolCompleted(ToolCall{Name: "bash"}, "native", 10*time.Millisecond, "ok")
	wrapper.OnSkillActivated("self-improvement", "discord")
	wrapper.OnTextDelta("delta")
	res := &TurnResult{Response: "ok"}
	wrapper.OnResult(res)
	testErr := errors.New("test error")
	wrapper.OnError(testErr)

	assert.True(t, inner.started, "expected inner.started")
	assert.Equal(t, 1, inner.thinking, "expected inner.thinking == 1")

	nilWrapper := &leaseTurnSinkWrapper{inner: nil, buf: NewBufferingTurnSink(BufferingTurnSinkConfig{})}
	nilWrapper.OnTurnStarted()
	nilWrapper.OnThinking()
	nilWrapper.OnStepStarted(1)
	nilWrapper.OnToolCall(ToolCall{Name: "bash", Command: "ls"})
	nilWrapper.OnToolCompleted(ToolCall{Name: "bash"}, "native", 10*time.Millisecond, "ok")
	nilWrapper.OnSkillActivated("self-improvement", "discord")
	nilWrapper.OnTextDelta("delta")
	nilWrapper.OnResult(res)
	nilWrapper.OnError(testErr)
}

func TestUnifiedProcessPool_SetSessionCallbacks(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{}, nil)
	defer pool.Close()
	getRec := func(ctx context.Context, targetKey string) (SessionRecord, error) {
		return SessionRecord{ActiveSessionID: "s1"}, nil
	}
	onRot := func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error { return nil }
	pool.SetSessionCallbacks(getRec, onRot)
	require.NotNil(t, pool.cfg.GetSessionRecord, "expected GetSessionRecord to be registered on pool")
	require.NotNil(t, pool.cfg.OnSessionRotated, "expected OnSessionRotated to be registered on pool")
	var nilPool *UnifiedProcessPool
	nilPool.SetSessionCallbacks(getRec, onRot)
}

func verifyThrowawayTurnSink(t *testing.T) {
	t.Helper()
	throwaway := NewThrowawayTurnSink()
	throwaway.OnTurnStarted()
	throwaway.OnThinking()
	throwaway.OnToolCall(ToolCall{Name: "tool", Command: "cmd"})
	throwaway.OnToolCompleted(ToolCall{Name: "tool"}, "srv", 0, "ok")
	throwaway.OnSkillActivated("skill", "src")
	throwaway.OnTextDelta("delta")
	throwaway.OnResult(&TurnResult{Response: "ok"})
	throwaway.OnError(errors.New("err"))
}

func verifyHandshakeRetryPool(ctx context.Context, t *testing.T, pinnedSessID string) {
	t.Helper()
	var retryAttempts atomic.Int32
	retryMock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:               700,
		initSessID:        pinnedSessID,
		skipInitOnAttempt: 1,
		onSpawn:           func(cfg DaemonConfig) { retryAttempts.Add(1) },
	})
	// Attempt 1 never sends init and always times out; the timeout must still leave attempt 2
	// room to hand-shake on a loaded -race CI runner (5ms flaked there).
	retryPool := NewUnifiedProcessPool(PoolConfig{HandshakeTimeout: 250 * time.Millisecond}, retryMock)
	defer retryPool.Close()
	dRetry, rErr := retryPool.GetOrCreate(ctx, "thread-handshake-retry", "")
	require.NoError(t, rErr, "expected handshake timeout retry")
	require.NotNil(t, dRetry, "expected handshake timeout retry daemon")
	require.Equal(t, int32(2), retryAttempts.Load(), "expected handshake timeout retry attempts")
}

func verifyVanadisWarmupLease(ctx context.Context, t *testing.T, pool *UnifiedProcessPool) {
	t.Helper()
	lease0, err := pool.AcquireLease(ctx, "thread-vanadis")
	require.NoError(t, err, "unexpected lease0 error")
	require.False(t, lease0.IsEphemeral(), "lease0 ephemeral")
	require.Equal(t, "prev-sess-1", lease0.PreviousSessionID(), "lease0 previous session")
	require.True(t, lease0.IsCold(), "lease0 cold")
	require.Zero(t, lease0.TurnCount(), "lease0 turn count")
	_, err = lease0.Execute(ctx, nil)
	require.Error(t, err, "expected error for nil TurnContext")
	_, err = lease0.Execute(ctx, &TurnContext{TurnID: "t0", Prompt: "warmup", ChannelInstructions: "chan-rules", ThreadSummary: "summary-text", CoordinationContext: "coord-text"})
	require.NoError(t, err, "Execute 0 error")
	require.NoError(t, lease0.Release(), "lease0.Release")
}

func TestUnifiedProcessPool_VanadisChunkIDEnvAndRefresh(t *testing.T) {
	setTurnSATokenSrc(t, "token")
	filteredEnv := filterVanadisChunkEnv([]string{"NO_EQUALS_ENTRY", "AERIAL_VANADIS_CHUNK_ID=stale", "VANADIS_CHUNK_ID=stale2", "KEEP_ME=1"})
	require.Equal(t, []string{"NO_EQUALS_ENTRY", "KEEP_ME=1"}, filteredEnv, "unexpected filteredEnv")

	verifyThrowawayTurnSink(t)

	var mu sync.Mutex
	var spawnedEnvs [][]string
	var spawnedSessions []string
	pinnedSessID := uuid.New().String()
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) {
			mu.Lock()
			spawnedEnvs = append(spawnedEnvs, append([]string(nil), cfg.Env...))
			spawnedSessions = append(spawnedSessions, cfg.SessionID)
			mu.Unlock()
		},
		onUser: func(attempt int, line string) (string, string, string) { return "ok", "", "SUCCESS" },
	})

	pool := NewUnifiedProcessPool(PoolConfig{
		GeminiHomeDir: t.TempDir(),
		Env:           []string{"AERIAL_VANADIS_CHUNK_ID=stale-parent", "BASE_VAR=1"},
		GetSessionRecord: func(ctx context.Context, targetKey string) (SessionRecord, error) {
			return SessionRecord{ActiveSessionID: pinnedSessID, PreviousSessionID: "prev-sess-1", TurnCount: 0}, nil
		},
	}, mock)
	defer pool.Close()

	ctx := context.Background()
	verifyVanadisWarmupLease(ctx, t, pool)

	for i, chunk := range []string{"chunk 1", "chunk 2"} {
		l, err := pool.AcquireLease(ctx, "thread-vanadis")
		require.NoError(t, err, "AcquireLease %d error", i+1)
		if i == 0 {
			require.Equal(t, pinnedSessID, l.SessionID(), "AcquireLease %d session", i+1)
		}
		_, err = l.Execute(ctx, &TurnContext{TurnID: fmt.Sprintf("t%d", i+1), Prompt: chunk, Ctx: ctx})
		require.NoError(t, err, "Execute %d error", i+1)
		require.NoError(t, l.Release(), "l.Release %d error", i+1)
	}

	d3, err := pool.GetOrCreate(ctx, "thread-vanadis", "")
	require.NoError(t, err, "GetOrCreate 3 failed")
	require.Equal(t, pinnedSessID, d3.SessionID(), "GetOrCreate 3 session")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, spawnedEnvs, 1, "spawn env validation failed")
	require.NotContains(t, strings.Join(spawnedEnvs[0], "\n"), "AERIAL_VANADIS_CHUNK_ID=", "spawn env validation failed")
	require.Equal(t, pinnedSessID, spawnedSessions[0], "spawn session validation failed")

	verifyHandshakeRetryPool(ctx, t, pinnedSessID)
}

func TestUnifiedProcessPool_PrewarmAndLeaseResilience(t *testing.T) {
	setTurnSATokenSrc(t, "token")
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:    900,
		onUser: func(att int, line string) (string, string, string) { return "ok", "", "SUCCESS" },
	})
	pool := NewUnifiedProcessPool(PoolConfig{
		GeminiHomeDir:    t.TempDir(),
		PrewarmedTargets: []string{"discord:worker-0", "discord:worker-1"},
	}, mock)
	defer pool.Close()

	ctx := context.Background()
	lease, err := pool.AcquireLease(ctx, "discord:worker-0")
	require.NoError(t, err, "AcquireLease failed")
	dBefore, ok := pool.Get("discord:worker-0")
	require.True(t, ok, "initial lease daemon missing")
	require.NotNil(t, dBefore, "initial lease daemon missing")
	require.NoError(t, pool.prewarmTarget(ctx, "   "), "initial prewarm of blank target")
	require.NoError(t, pool.Initialize(ctx), "initial Initialize")
	waitPoolBackground(pool)
	dAfterInit, okInit := pool.Get("discord:worker-0")
	require.True(t, okInit, "expected worker-0 untouched after Initialize")
	require.Same(t, dBefore, dAfterInit, "expected worker-0 untouched after Initialize")
	require.NotEqual(t, StateClosed, dBefore.State(), "expected worker-0 untouched after Initialize")
	require.True(t, poolHasDaemon(pool, "discord:worker-1"), "expected worker-1 pre-warmed after Initialize")

	pool.MarkDirty()
	waitPoolBackground(pool)
	require.NoError(t, pool.prewarmTarget(ctx, "discord:worker-0"), "prewarmTarget while locked failed")
	require.NotEqual(t, StateClosed, dBefore.State(), "MarkDirty or prewarmTarget while locked closed the daemon")

	_ = dBefore.Close()
	res, err := lease.Execute(ctx, &TurnContext{TurnID: "retry-2", Prompt: "retry", Ctx: ctx})
	require.NoError(t, err, "expected lease.Execute refresh on retry")
	require.NotNil(t, res, "expected lease.Execute refresh on retry")
	require.Equal(t, "ok", res.Response, "expected lease.Execute refresh on retry")
	require.NoError(t, lease.Release(), "lease.Release")

	dWorker1, okWorker1 := pool.Get("discord:worker-1")
	require.True(t, okWorker1, "expected discord:worker-1 to exist")
	require.NotNil(t, dWorker1, "expected discord:worker-1 to exist")
	verifyEvictedDaemonInflightClose(t, dWorker1)
}

func verifyEvictedDaemonInflightClose(t *testing.T, dWorker1 *StreamingDaemon) {
	t.Helper()
	dWorker1.inflightMu.Lock()
	dWorker1.inflight = append(dWorker1.inflight, &TurnContext{TurnID: "inflight-1"})
	dWorker1.inflightMu.Unlock()
	closeEvictedDaemon(dWorker1, "discord:worker-1")
	require.NotEqual(t, StateClosed, dWorker1.State(), "expected closeEvictedDaemon not to close daemon while inflight > 0")
	dWorker1.inflightMu.Lock()
	dWorker1.inflight = nil
	cb := dWorker1.onTurnFinished
	dWorker1.inflightMu.Unlock()
	require.NotNil(t, cb, "expected onTurnFinished callback on in-flight evicted daemon")
	cb(dWorker1)
	require.Equal(t, StateClosed, dWorker1.State(), "expected evicted daemon to close once onTurnFinished fires")
	closeEvictedDaemon(nil, "discord:worker-1")
}

func TestUnifiedSessionLease_ExecuteFailure_MarksDirty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:    401,
		onUser: func(att int, line string) (string, string, string) { return "", "simulated failure", "ERROR" },
	})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	defer pool.Close()

	lease, err := pool.AcquireLease(ctx, "target-exec-fail")
	require.NoError(t, err, "AcquireLease failed")
	defer lease.Release()

	_, execErr := lease.Execute(ctx, &TurnContext{TurnID: "t1", Prompt: "p", Ctx: ctx})
	require.Error(t, execErr, "expected Execute error")
	assert.True(t, requireType[*unifiedSessionLease](t, lease).daemon.IsDirty(), "expected daemon to be marked dirty after execution failure")
}

func TestUnifiedSessionLease_DirectMarkDirty(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{}, &MockDaemonSpawner{})
	defer pool.Close()
	lease, err := pool.AcquireLease(context.Background(), "target-mark-dirty")
	require.NoError(t, err, "AcquireLease failed")
	defer lease.Release()
	uLease := requireType[*unifiedSessionLease](t, lease)
	require.False(t, uLease.daemon.IsDirty(), "expected daemon to not be dirty initially")
	assert.False(t, uLease.ShouldRotate(), "expected ShouldRotate() to be false on clean lease")
	lease.MarkDirty()
	assert.True(t, uLease.daemon.IsDirty(), "expected daemon to be dirty after lease.MarkDirty()")
	assert.True(t, uLease.ShouldRotate(), "expected ShouldRotate() to be true after lease.MarkDirty()")
	var nilLease *unifiedSessionLease
	nilLease.MarkDirty()
	assert.False(t, nilLease.ShouldRotate(), "expected ShouldRotate() to be false on nil lease")
}

func TestUnifiedSessionLease_Release_RotationFailurePaths(t *testing.T) {
	ctx := context.Background()
	pool1 := NewUnifiedProcessPool(PoolConfig{MaxSessionTurns: 1}, &MockDaemonSpawner{})
	lease1, err := pool1.AcquireLease(ctx, "target-rot-fail")
	require.NoError(t, err, "AcquireLease failed")
	requireType[*unifiedSessionLease](t, lease1).turnCount = 2
	pool1.Close()
	assert.Error(t, lease1.Release(), "expected Release error when RotateDaemon fails on closed pool")

	cbErr := errors.New("persistence failed")
	pool2 := NewUnifiedProcessPool(PoolConfig{
		MaxSessionTurns:  1,
		OnSessionRotated: func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error { return cbErr },
	}, &MockDaemonSpawner{})
	defer pool2.Close()
	lease2, err := pool2.AcquireLease(ctx, "target-cb-fail")
	require.NoError(t, err, "AcquireLease failed")
	requireType[*unifiedSessionLease](t, lease2).turnCount = 2
	assert.NoError(t, lease2.Release(), "expected nil Release error")
	waitPoolBackground(pool2)
	assert.False(t, poolHasDaemon(pool2, "target-cb-fail"), "expected daemon evicted on callback failure")
}

func TestUnifiedProcessPool_EvictSessionAndTranscriptRescuer(t *testing.T) {
	t.Parallel()
	var nilUnified *UnifiedProcessPool
	assert.NoError(t, nilUnified.EvictSession("target-1"), "expected nil error on nil UnifiedProcessPool.EvictSession")
	mock := createTestSpawner()
	uPool := NewUnifiedProcessPool(PoolConfig{Model: "gemini-2.5-flash"}, mock)
	defer uPool.Close()
	assert.NoError(t, uPool.EvictSession("nonexistent"), "expected nil error on nonexistent target eviction")
	sess, err := uPool.GetOrCreate(context.Background(), "target-evict-live", "")
	require.NoError(t, err, "unexpected error in evict flow")
	require.NotNil(t, sess, "unexpected nil session in evict flow")
	require.NoError(t, uPool.EvictSession("target-evict-live"), "unexpected error in evict flow")
	require.False(t, poolHasDaemon(uPool, "target-evict-live"), "expected daemon evicted in evict flow")
	var nilPool *UnifiedProcessPool
	nilPool.SetTranscriptRescuer(func(ctx context.Context, convID string, since time.Time) string { return "" })

	uPoolRescuer := NewUnifiedProcessPool(PoolConfig{Model: "gemini-2.5-flash"}, mock)
	defer uPoolRescuer.Close()
	_, err = uPoolRescuer.GetOrCreate(context.Background(), "target-rescuer", "")
	require.NoError(t, err, "GetOrCreate target-rescuer failed")
	rescuerCalled := false
	uPoolRescuer.SetTranscriptRescuer(func(ctx context.Context, convID string, since time.Time) string {
		rescuerCalled = true
		return "rescued"
	})
	if assert.NotNil(t, uPoolRescuer.cfg.TranscriptRescuer, "expected rescuer callback to be set") {
		if !rescuerCalled {
			assert.Equal(t, "rescued", uPoolRescuer.cfg.TranscriptRescuer(context.Background(), "conv-1", time.Now()), "expected rescuer callback result")
		}
		assert.True(t, rescuerCalled, "expected rescuer callback to be invoked")
	}
}

func TestIsDaemonMatch_Comprehensive(t *testing.T) {
	t.Parallel()
	dClosed, dDirty := &StreamingDaemon{state: StateClosed}, &StreamingDaemon{dirty: true, state: StateReady}
	dReady, dEmpty := &StreamingDaemon{state: StateReady, sessionID: "sess-abc"}, &StreamingDaemon{state: StateReady, sessionID: ""}
	tests := []struct {
		d    *StreamingDaemon
		sess string
		want bool
	}{
		{nil, "", false},
		{dClosed, "", false},
		{dDirty, "", false},
		{dReady, "", true},
		{dEmpty, "sess-target", true},
		{dReady, "sess-abc", true},
		{dReady, "sess-xyz", false},
	}
	for _, tc := range tests {
		got := isDaemonMatch(tc.d, tc.sess)
		assert.Equal(t, tc.want, got, "isDaemonMatch(%v, %q) = %v, want %v", tc.d, tc.sess, got, tc.want)
	}
}

// Compile-time interface checks for pool/session implementations and the
// mocks other tests in this package substitute for them.
var (
	_ AgentPool    = (*UnifiedProcessPool)(nil)
	_ AgentSession = (*StreamingDaemon)(nil)
	_ AgentPool    = (*mockVoicePool)(nil)
	_ AgentSession = (*mockVoiceSession)(nil)
)

func runUnifiedSessionLeaseWriters(wg *sync.WaitGroup, lease *unifiedSessionLease, writers, iterations int) {
	for i := range writers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range iterations {
				lease.mu.Lock()
				lease.sessionID = fmt.Sprintf("sess-%d-%d", idx, j)
				lease.mu.Unlock()
			}
		}(i)
	}
}

func runUnifiedSessionLeaseReaders(t *testing.T, wg *sync.WaitGroup, lease *unifiedSessionLease, readers, iterations int) {
	t.Helper()
	for range readers {
		wg.Go(func() {
			for range iterations {
				assert.NotEmpty(t, lease.SessionID(), "expected non-empty session ID")
				lease.MarkDirty()
			}
		})
	}
}

func TestUnifiedSessionLease_ThreadSafety(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		initialID  string
		writers    int
		readers    int
		iterations int
	}{
		{name: "concurrent reads and writes", initialID: "init-id", writers: 4, readers: 8, iterations: 50},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lease := &unifiedSessionLease{sessionID: tc.initialID}
			var wg sync.WaitGroup
			runUnifiedSessionLeaseReaders(t, &wg, lease, tc.readers, tc.iterations)
			runUnifiedSessionLeaseWriters(&wg, lease, tc.writers, tc.iterations)
			wg.Wait()
		})
	}
}

func verifyDaemonSpawnForSession(t *testing.T, poolCfg PoolConfig, target, sessionID string) DaemonConfig {
	t.Helper()
	var mu sync.Mutex
	var spawnCfg DaemonConfig
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(c DaemonConfig) {
			mu.Lock()
			spawnCfg = c
			mu.Unlock()
		},
	})
	pool := NewUnifiedProcessPool(poolCfg, mock)
	defer pool.Close()

	ctx := context.Background()
	daemon, err := pool.GetOrCreate(ctx, target, sessionID)
	require.NoError(t, err, "unexpected GetOrCreate error")
	require.NotNil(t, daemon, "unexpected nil GetOrCreate daemon")
	mu.Lock()
	defer mu.Unlock()
	return spawnCfg
}

// seedEngineSessionFiles writes one on-disk session per resumable engine under root (the
// session manager's data dir): a codex rollout and a muse session log.
func seedEngineSessionFiles(t *testing.T, root, codexSessID, museSessID string) {
	t.Helper()
	files := map[string]string{
		filepath.Join(root, "codex", "sessions", "2026", "11", "15", "rollout-20261115-"+codexSessID+".jsonl"): `{"type":"response_item","payload":{"type":"message","role":"user","content":"hello"}}`,
		filepath.Join(root, "muse", "sessions", museSessID+".jsonl"):                                           `{"version":1,"payload_type":"runtime.session","payload":{"type":"event","event":{"kind":"assistant_message_committed"}}}`,
	}
	for path, body := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755), "create session dir")
		require.NoError(t, os.WriteFile(path, []byte(body+"\n"), 0o644), "write session file")
	}
}

func TestUnifiedProcessPool_BuildDaemonConfig(t *testing.T) {
	t.Parallel()
	const codexSessID, museSessID = "th_existing_on_disk_123", "018e3f94-9b56-7890-a123-456789abcdef"
	tmpDir := t.TempDir()
	seedEngineSessionFiles(t, tmpDir, codexSessID, museSessID)
	sm := session.New(tmpDir, tmpDir)

	tests := []struct {
		name        string
		engine      string
		sessionID   string
		wantResume  bool
		wantNewUUID bool
	}{
		{name: "claude empty session id mints a uuid", engine: "claude", wantNewUUID: true},
		{name: "codex empty session id does not resume", engine: "codex"},
		{name: "codex unknown session id does not resume", engine: "codex", sessionID: "th_non_existent_999"},
		{name: "codex session on disk resumes", engine: "codex", sessionID: codexSessID, wantResume: true},
		{name: "muse empty session id does not resume", engine: "muse"},
		{name: "muse unknown session id does not resume", engine: "muse", sessionID: "018e3f94-0000-0000-0000-000000000000"},
		{name: "muse session on disk resumes", engine: "muse", sessionID: museSessID, wantResume: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := verifyDaemonSpawnForSession(t, PoolConfig{
				Engine:         tc.engine,
				ClaudeBin:      "/custom/bin/claude",
				CodexBin:       "/custom/bin/codex",
				MuseBin:        "/custom/bin/muse",
				SessionManager: sm,
			}, "target-"+tc.name, tc.sessionID)

			assert.Equal(t, tc.engine, got.Engine, "engine")
			assert.Equal(t, "/custom/bin/claude", got.ClaudeBin, "claude bin")
			assert.Equal(t, "/custom/bin/codex", got.CodexBin, "codex bin")
			assert.Equal(t, "/custom/bin/muse", got.MuseBin, "muse bin")
			assert.Equal(t, tc.wantResume, got.ResumeSession, "ResumeSession = %v, want %v", got.ResumeSession, tc.wantResume)
			if tc.sessionID != "" {
				assert.Equal(t, tc.sessionID, got.SessionID, "SessionID")
			}
			assert.Equal(t, tc.wantNewUUID, tc.sessionID == "" && IsValidUUID(got.SessionID), "SessionID = %q, want minted uuid %v", got.SessionID, tc.wantNewUUID)
		})
	}
}

func TestUnifiedProcessPool_ResolveBaseEnv(t *testing.T) {
	t.Parallel()
	homeDir := t.TempDir()
	token := "first-token"
	got := verifyDaemonSpawnForSession(t, PoolConfig{
		Engine:        "claude",
		GeminiHomeDir: homeDir,
		Env:           []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=stale-token"},
		ResolveBaseEnv: func(baseEnv []string) []string {
			out := make([]string, 0, len(baseEnv)+1)
			for _, e := range baseEnv {
				if !strings.HasPrefix(e, "CLAUDE_CODE_OAUTH_TOKEN=") {
					out = append(out, e)
				}
			}
			return append(out, "CLAUDE_CODE_OAUTH_TOKEN="+token)
		},
	}, "target-resolve-env", "")
	assert.Contains(t, got.Env, "CLAUDE_CODE_OAUTH_TOKEN=first-token")
	assert.NotContains(t, got.Env, "CLAUDE_CODE_OAUTH_TOKEN=stale-token")
}

func TestUnifiedProcessPool_UpdateEngine(t *testing.T) {
	t.Parallel()
	var nilPool *UnifiedProcessPool
	nilPool.UpdateEngine("codex", "/bin/claude") // nil receiver is a no-op, not a panic

	tests := []struct {
		name    string
		initial PoolConfig
		args    []string
		want    [4]string // engine, claude, codex, muse
	}{
		{"codex sets claude and codex bins", PoolConfig{Engine: "agy"}, []string{"codex", "/bin/claude", "/bin/codex"}, [4]string{"codex", "/bin/claude", "/bin/codex", ""}},
		{"muse sets every bin", PoolConfig{Engine: "agy"}, []string{"muse", "/bin/claude", "/bin/codex", "/bin/muse"}, [4]string{"muse", "/bin/claude", "/bin/codex", "/bin/muse"}},
		{"omitted codex and muse bins are preserved", PoolConfig{Engine: "muse", CodexBin: "/bin/codex", MuseBin: "/bin/muse"}, []string{"claude", "/usr/local/bin/claude"}, [4]string{"claude", "/usr/local/bin/claude", "/bin/codex", "/bin/muse"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := NewUnifiedProcessPool(tc.initial, NewMockSpawner())
			defer pool.Close()

			pool.UpdateEngine(tc.args[0], tc.args[1], tc.args[2:]...)
			pool.mu.RLock()
			got := [4]string{pool.cfg.Engine, pool.cfg.ClaudeBin, pool.cfg.CodexBin, pool.cfg.MuseBin}
			pool.mu.RUnlock()
			assert.Equal(t, tc.want, got, "engine/claude/codex/muse = %q, want %q", got, tc.want)
		})
	}
}

func runReleaseUpkeepContextCase(t *testing.T, closeDuring bool) {
	t.Helper()
	entered, proceed := make(chan struct{}), make(chan struct{})
	finalErrCh := make(chan error, 1)
	cfg := PoolConfig{MaxSessionTurns: 1, OnSessionRotated: func(ctx context.Context, _, _, _ string) error {
		assert.NoError(t, ctx.Err(), "upkeep inherited request cancellation")
		deadline, ok := ctx.Deadline()
		if assert.True(t, ok, "missing bounded upkeep deadline") {
			assert.LessOrEqual(t, time.Until(deadline), 35*time.Second, "missing bounded upkeep deadline")
		}
		close(entered)
		if closeDuring {
			<-ctx.Done()
		} else {
			<-proceed
		}
		err := ctx.Err()
		finalErrCh <- err
		return err
	}}
	pool := NewUnifiedProcessPool(cfg, &MockDaemonSpawner{})
	defer pool.Close()
	request, cancel := context.WithCancel(context.Background())
	lease, err := pool.AcquireLease(request, "target")
	require.NoError(t, err)
	requireType[*unifiedSessionLease](t, lease).turnCount = 2
	cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Release() }()
	<-entered
	require.NoError(t, <-done, "release error")
	if closeDuring {
		pool.Close()
	} else {
		close(proceed)
	}
	waitPoolBackground(pool)
	finalErr := <-finalErrCh
	if closeDuring {
		require.ErrorIs(t, finalErr, context.Canceled, "expected context.Canceled, got %v", finalErr)
	} else {
		require.NoError(t, finalErr, "expected nil final error")
	}
}

func TestUnifiedProcessPool_ReleaseUpkeepContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		closeDuring bool
	}{{"request canceled", false}, {"pool closed", true}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runReleaseUpkeepContextCase(t, tc.closeDuring)
		})
	}
}

func TestUnifiedProcessPool_StartupCancellation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		preCancel bool
		failure   error
	}{{"before first attempt", true, syscall.ETXTBSY}, {"after transient failure", false, syscall.ETXTBSY}, {"after permanent failure", false, syscall.EINVAL}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.preCancel {
				cancel()
			}
			processContexts := make(chan context.Context, 2)
			spawner := &DefaultDaemonSpawner{RetryDelays: []time.Duration{time.Hour}, spawnOnceFn: func(lifetime context.Context, _ string, _ []string, _ DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
				processContexts <- lifetime
				cancel()
				return nil, nil, nil, nil, tc.failure
			}}
			pool := NewUnifiedProcessPool(PoolConfig{}, spawner)
			defer pool.Close()
			_, err := pool.spawnStreamingDaemonWithRetry(ctx, "target", "", nil)
			require.ErrorIs(t, err, context.Canceled, "startup error = %v, want canceled", err)
			if !tc.preCancel {
				require.NoError(t, (<-processContexts).Err(), "process lifetime inherited startup cancellation")
			}
		})
	}
}

// requireType asserts v's concrete type, failing the test with the actual
// type on mismatch.
func requireType[T any](t *testing.T, v any) T {
	t.Helper()
	got, ok := v.(T)
	var want T
	require.True(t, ok, "value is %T, want %T", v, want)
	return got
}

func TestIsStaleIsolatedSession(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	// Scenario 1: Symlinked conversations directory
	symlinkHome := filepath.Join(tmpDir, "symlink-home")
	realStorage := filepath.Join(tmpDir, "shared-storage")
	require.NoError(t, os.MkdirAll(realStorage, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(symlinkHome, ".gemini", "antigravity-cli"), 0o755))
	require.NoError(t, os.Symlink(realStorage, filepath.Join(symlinkHome, ".gemini", "antigravity-cli", "conversations")))

	// Scenario 2: Real isolated directory without session files
	isolatedEmptyHome := filepath.Join(tmpDir, "isolated-empty-home")
	require.NoError(t, os.MkdirAll(filepath.Join(isolatedEmptyHome, ".gemini", "antigravity-cli", "conversations"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(isolatedEmptyHome, ".gemini", "antigravity-cli", "brain"), 0o755))

	// Scenario 3: Real isolated directory with pb file
	isolatedPbHome := filepath.Join(tmpDir, "isolated-pb-home")
	convPbDir := filepath.Join(isolatedPbHome, ".gemini", "antigravity-cli", "conversations")
	require.NoError(t, os.MkdirAll(convPbDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(convPbDir, "sess-1.pb"), []byte("data"), 0o644))

	// Scenario 4: Real isolated directory with db file
	isolatedDbHome := filepath.Join(tmpDir, "isolated-db-home")
	convDbDir := filepath.Join(isolatedDbHome, ".gemini", "antigravity-cli", "conversations")
	require.NoError(t, os.MkdirAll(convDbDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(convDbDir, "sess-2.db"), []byte("data"), 0o644))

	// Scenario 5: Real isolated directory with brain/<id> dir
	isolatedBrainHome := filepath.Join(tmpDir, "isolated-brain-home")
	brainSubDir := filepath.Join(isolatedBrainHome, ".gemini", "antigravity-cli", "brain", "sess-3")
	require.NoError(t, os.MkdirAll(brainSubDir, 0o755))

	// Scenario 6: Symlinked voice-sessions directory without session file (stale)
	voiceSessionsEmptyTarget := filepath.Join(tmpDir, "voice-sessions", "sess-empty")
	require.NoError(t, os.MkdirAll(filepath.Join(voiceSessionsEmptyTarget, "conversations"), 0o755))
	voiceSymlinkEmptyHome := filepath.Join(tmpDir, "voice-symlink-empty-home")
	require.NoError(t, os.MkdirAll(filepath.Join(voiceSymlinkEmptyHome, ".gemini", "antigravity-cli"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(voiceSessionsEmptyTarget, "conversations"), filepath.Join(voiceSymlinkEmptyHome, ".gemini", "antigravity-cli", "conversations")))

	// Scenario 7: Symlinked voice-sessions directory with session file present (not stale)
	voiceSessionsPresentTarget := filepath.Join(tmpDir, "voice-sessions", "sess-present", "conversations")
	require.NoError(t, os.MkdirAll(voiceSessionsPresentTarget, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(voiceSessionsPresentTarget, "sess-voice.pb"), []byte("data"), 0o644))
	voiceSymlinkPresentHome := filepath.Join(tmpDir, "voice-symlink-present-home")
	require.NoError(t, os.MkdirAll(filepath.Join(voiceSymlinkPresentHome, ".gemini", "antigravity-cli"), 0o755))
	require.NoError(t, os.Symlink(voiceSessionsPresentTarget, filepath.Join(voiceSymlinkPresentHome, ".gemini", "antigravity-cli", "conversations")))

	testCases := []struct {
		name      string
		homeDir   string
		sessionID string
		wantStale bool
	}{
		{name: "empty home dir", homeDir: "", sessionID: "sess-1", wantStale: false},
		{name: "empty session id", homeDir: isolatedEmptyHome, sessionID: "", wantStale: false},
		{name: "non-existent home dir", homeDir: filepath.Join(tmpDir, "non-existent"), sessionID: "sess-1", wantStale: false},
		{name: "symlinked conversations dir", homeDir: symlinkHome, sessionID: "sess-1", wantStale: false},
		{name: "isolated empty dir lacking session", homeDir: isolatedEmptyHome, sessionID: "sess-unknown", wantStale: true},
		{name: "isolated dir with pb file present", homeDir: isolatedPbHome, sessionID: "sess-1", wantStale: false},
		{name: "isolated dir with db file present", homeDir: isolatedDbHome, sessionID: "sess-2", wantStale: false},
		{name: "isolated dir with brain dir present", homeDir: isolatedBrainHome, sessionID: "sess-3", wantStale: false},
		{name: "symlinked voice-sessions dir lacking session", homeDir: voiceSymlinkEmptyHome, sessionID: "sess-voice-missing", wantStale: true},
		{name: "symlinked voice-sessions dir with session file present", homeDir: voiceSymlinkPresentHome, sessionID: "sess-voice", wantStale: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := isStaleIsolatedSession(tc.homeDir, tc.sessionID)
			require.Equal(t, tc.wantStale, got, "isStaleIsolatedSession(%q, %q) = %v, want %v", tc.homeDir, tc.sessionID, got, tc.wantStale)
		})
	}
}

func TestUnifiedProcessPool_ResolveTargetSessionRecord(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		engine        string
		targetKey     string
		recordSession string
		recordTurns   int
		hasFileOnDisk bool
		wantSession   string
		wantTurns     int
	}{
		{
			name:          "empty targetKey returns empty record",
			targetKey:     "  ",
			recordSession: "sess-should-not-reach",
			recordTurns:   7,
			hasFileOnDisk: true,
			wantSession:   "",
			wantTurns:     0,
		},
		{
			name:          "targetKey containing colon skips getRec",
			targetKey:     "ephemeral:worker-0",
			recordSession: "sess-ephem",
			recordTurns:   3,
			hasFileOnDisk: true,
			wantSession:   "",
			wantTurns:     0,
		},
		{
			name:          "valid session on disk preserved",
			targetKey:     "living-room",
			recordSession: "sess-valid",
			recordTurns:   5,
			hasFileOnDisk: true,
			wantSession:   "sess-valid",
			wantTurns:     5,
		},
		{
			name:          "stale session lacking on disk cleared",
			targetKey:     "kitchen",
			recordSession: "sess-stale",
			recordTurns:   8,
			hasFileOnDisk: false,
			wantSession:   "",
			wantTurns:     0,
		},
		{
			name:          "non-agy engine preserves voice session without agy artifacts",
			engine:        "claude",
			targetKey:     "office",
			recordSession: "sess-claude",
			recordTurns:   4,
			hasFileOnDisk: false,
			wantSession:   "sess-claude",
			wantTurns:     4,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subTmp := t.TempDir()
			isolatedHome := filepath.Join(subTmp, "voice-home")
			convDir := filepath.Join(isolatedHome, ".gemini", "antigravity-cli", "conversations")
			require.NoError(t, os.MkdirAll(convDir, 0o755))

			if tc.hasFileOnDisk && tc.recordSession != "" {
				require.NoError(t, os.WriteFile(filepath.Join(convDir, tc.recordSession+".pb"), []byte("data"), 0o644))
			}

			pool := NewUnifiedProcessPool(PoolConfig{
				Engine:        tc.engine,
				GeminiHomeDir: isolatedHome,
				GetSessionRecord: func(ctx context.Context, key string) (SessionRecord, error) {
					return SessionRecord{
						ActiveSessionID: tc.recordSession,
						TurnCount:       tc.recordTurns,
					}, nil
				},
			}, &MockDaemonSpawner{})
			defer pool.Close()

			got := pool.resolveTargetSessionRecord(context.Background(), tc.targetKey)
			require.Equal(t, tc.wantSession, got.ActiveSessionID, "session")
			require.Equal(t, tc.wantTurns, got.TurnCount, "turns")
		})
	}
}

func TestUnifiedSessionLease_ExecuteCancel_ClosesDaemonSynchronously(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	turnStarted := make(chan struct{})
	unblockAttempt1 := make(chan struct{})
	t.Cleanup(func() { close(unblockAttempt1) })

	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid: 402,
		onUser: func(att int, line string) (string, string, string) {
			if att == 1 {
				close(turnStarted)
				<-unblockAttempt1
				return "", "", ""
			}
			return "replayed ok", "", "OK"
		},
	})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	defer pool.Close()

	lease1, err := pool.AcquireLease(ctx, "target-cancel-sync")
	require.NoError(t, err, "AcquireLease 1 failed")
	firstDaemon := requireType[*unifiedSessionLease](t, lease1).daemon
	require.NotNil(t, firstDaemon)

	execCtx, cancelExec := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		_, execErr := lease1.Execute(execCtx, &TurnContext{TurnID: "t1", Prompt: "blocked", Ctx: execCtx})
		errCh <- execErr
	}()

	select {
	case <-turnStarted:
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for first turn to start")
	}
	cancelExec()

	var execErr error
	select {
	case execErr = <-errCh:
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for cancelled Execute to return")
	}
	require.ErrorIs(t, execErr, context.Canceled)
	require.Equal(t, StateClosed, firstDaemon.State(), "expected aborted daemon to be closed synchronously before Execute returns")
	assert.True(t, firstDaemon.IsDirty(), "expected aborted daemon to be marked dirty")
	assert.False(t, poolHasDaemon(pool, "target-cancel-sync"), "expected aborted daemon to be evicted from pool")

	require.NoError(t, lease1.Release(), "lease1.Release failed")

	lease2, err := pool.AcquireLease(ctx, "target-cancel-sync")
	require.NoError(t, err, "AcquireLease 2 failed")
	defer lease2.Release()

	secondDaemon := requireType[*unifiedSessionLease](t, lease2).daemon
	require.NotNil(t, secondDaemon)
	require.NotSame(t, firstDaemon, secondDaemon, "expected replay lease to use a fresh daemon")

	res, err := lease2.Execute(ctx, &TurnContext{TurnID: "t2", Prompt: "replay", Ctx: ctx})
	require.NoError(t, err, "replay Execute failed")
	require.NotNil(t, res)
	assert.Equal(t, "replayed ok", res.Response)
}

func TestCloseEvictedDaemon_DirtyInflight_ClosesImmediately(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool := NewUnifiedProcessPool(PoolConfig{}, &MockDaemonSpawner{})
	defer pool.Close()

	d, err := pool.GetOrCreate(ctx, "target-dirty-inflight", "")
	require.NoError(t, err, "GetOrCreate failed")
	require.NotNil(t, d)

	d.inflightMu.Lock()
	d.inflight = append(d.inflight, &TurnContext{TurnID: "inflight-dirty"})
	d.inflightMu.Unlock()
	d.MarkDirty()

	closeEvictedDaemon(d, "target-dirty-inflight")
	require.Equal(t, StateClosed, d.State(), "expected already-dirty in-flight daemon to close immediately on eviction")
}

func TestUnifiedProcessPool_EngineAndModelAccessors(t *testing.T) {
	t.Parallel()
	var nilPool *UnifiedProcessPool
	assert.Equal(t, "", nilPool.Engine())
	assert.Equal(t, "", nilPool.Model())

	pool := NewUnifiedProcessPool(PoolConfig{Engine: "agy", Model: "gemini-2.5-flash"}, &MockDaemonSpawner{})
	defer pool.Close()

	pool.UpdateEngine("claude", "claude-bin")
	pool.UpdateModel("sonnet")
	assert.Equal(t, "claude", pool.Engine())
	assert.Equal(t, "sonnet", pool.Model())
}
