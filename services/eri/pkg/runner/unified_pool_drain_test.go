package runner

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type poolDrainCase struct {
	name               string
	seedIdle           bool
	holdLease          bool
	acquireDuringDrain bool
	wantEphemeralOK    bool
	wantIdleEvicted    bool
	wantReleaseEvicts  bool
	wantRotatedSkipped bool
	wantGetOrCreateOK  bool
}

func seedDrainIdleDaemon(ctx context.Context, t *testing.T, pool *UnifiedProcessPool, target, sessID string) {
	t.Helper()
	_, err := pool.GetOrCreate(ctx, target, sessID, 5)
	require.NoError(t, err, "seed GetOrCreate failed")
	require.True(t, poolHasDaemon(pool, target), "expected seeded idle daemon to exist")
}

func checkDrainRefusals(ctx context.Context, t *testing.T, pool *UnifiedProcessPool, sessID string, tc poolDrainCase) {
	t.Helper()
	if tc.wantEphemeralOK {
		res, err := pool.ExecuteEphemeral(ctx, "drain-ephemeral-target", "hi")
		require.NoError(t, err, "expected ExecuteEphemeral to succeed during drain")
		assert.Equal(t, "ok", res)
	}
	if tc.wantGetOrCreateOK {
		_, err := pool.GetOrCreate(ctx, "drain-held-target", sessID, 5)
		assert.NoError(t, err, "expected GetOrCreate to still succeed during drain")
	}
}

func checkDrainReleaseEvicts(t *testing.T, pool *UnifiedProcessPool, lease SessionLease, target string, rotated *atomic.Bool, tc poolDrainCase) {
	t.Helper()
	if !tc.wantReleaseEvicts {
		return
	}
	require.NoError(t, lease.Release(), "Release during drain failed")
	waitPoolBackground(pool)
	assert.False(t, poolHasDaemon(pool, target), "expected held daemon to be evicted on Release during drain")
	if tc.wantRotatedSkipped {
		assert.False(t, rotated.Load(), "expected OnSessionRotated NOT to be called on Release during drain")
	}
}

func runPoolDrainCase(t *testing.T, tc poolDrainCase) {
	t.Helper()
	ctx := context.Background()
	pinnedSessID := uuid.New().String()
	var rotated atomic.Bool
	pool := NewUnifiedProcessPool(PoolConfig{
		MaxSessionTurns: 5,
		GetSessionRecord: func(ctx context.Context, targetKey string) (SessionRecord, error) {
			return SessionRecord{ActiveSessionID: pinnedSessID, TurnCount: 5}, nil
		},
		OnSessionRotated: func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error {
			rotated.Store(true)
			return nil
		},
	}, newPipeMockSpawner(pipeMockSpawnerOpts{pid: 351, initSessID: pinnedSessID, echoRes: "ok"}))
	defer pool.Close()

	const idleTarget = "drain-idle-target"
	const heldTarget = "drain-held-target"
	const pinnedTarget = "drain-pinned-target"
	if tc.seedIdle {
		seedDrainIdleDaemon(ctx, t, pool, idleTarget, pinnedSessID)
	}

	var lease SessionLease
	releaseTarget := heldTarget
	if tc.holdLease {
		var err error
		lease, err = pool.AcquireLease(ctx, heldTarget)
		require.NoError(t, err, "AcquireLease failed")
		defer lease.Release()
	}

	pool.BeginDrain()
	pool.BeginDrain()
	require.True(t, pool.Draining(), "expected pool to report draining after BeginDrain")
	waitPoolBackground(pool)

	if tc.wantIdleEvicted {
		assert.False(t, poolHasDaemon(pool, idleTarget), "expected idle daemon %q to be evicted by BeginDrain", idleTarget)
	}
	if tc.acquireDuringDrain {
		var err error
		lease, err = pool.AcquireLease(ctx, pinnedTarget)
		require.NoError(t, err, "expected AcquireLease to succeed during drain for pinned turn")
		defer lease.Release()
		releaseTarget = pinnedTarget
	}
	checkDrainRefusals(ctx, t, pool, pinnedSessID, tc)
	checkDrainReleaseEvicts(t, pool, lease, releaseTarget, &rotated, tc)
}

func TestUnifiedProcessPool_BeginDrain_Suite(t *testing.T) {
	tests := []poolDrainCase{
		{
			name:     "drain evicts idle and allows ephemeral spawns",
			seedIdle: true, wantEphemeralOK: true, wantIdleEvicted: true,
		},
		{
			name:      "drain release evicts without rotation callback",
			holdLease: true, wantReleaseEvicts: true, wantRotatedSkipped: true,
		},
		{
			name:      "drain allows pinned AcquireLease and evicts on Release",
			holdLease: true, acquireDuringDrain: true, wantGetOrCreateOK: true,
			wantReleaseEvicts: true, wantRotatedSkipped: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runPoolDrainCase(t, tc)
		})
	}
}

type drainColdCase struct {
	name       string
	turnCount  int
	recordSess string
	daemonSess string
	wantCold   bool
}

func runDrainColdCase(t *testing.T, tc drainColdCase) {
	t.Helper()
	assert.Equal(t, tc.wantCold, isLeaseCold(tc.turnCount, tc.recordSess, tc.daemonSess), "isLeaseCold(turns=%d record=%q daemon=%q)", tc.turnCount, tc.recordSess, tc.daemonSess)
}

func TestUnifiedProcessPool_AcquireLease_DrainColdCheck_Suite(t *testing.T) {
	tests := []drainColdCase{
		{name: "matching session stays warm", turnCount: 5, recordSess: "sess-record-1", daemonSess: "sess-record-1", wantCold: false},
		{name: "empty daemon session falls back to record", turnCount: 5, recordSess: "sess-record-1", daemonSess: "", wantCold: false},
		{name: "mismatched daemon session is cold", turnCount: 5, recordSess: "sess-record-1", daemonSess: "sess-daemon-2", wantCold: true},
		{name: "empty record session is cold", turnCount: 5, recordSess: "", daemonSess: "sess-daemon-2", wantCold: true},
		{name: "first turn is cold", turnCount: 1, recordSess: "sess-record-1", daemonSess: "sess-record-1", wantCold: true},
		{name: "zero turns is cold", turnCount: 0, recordSess: "sess-record-1", daemonSess: "sess-record-1", wantCold: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runDrainColdCase(t, tc)
		})
	}
}

func TestUnifiedProcessPool_DrainDuringBackgroundRotation(t *testing.T) {
	ctx := context.Background()
	spawnStarted := make(chan struct{})
	proceedSpawn := make(chan struct{})
	var spawnCount atomic.Int32
	var onRotatedCalled atomic.Bool

	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:        352,
		initSessID: uuid.New().String(),
		echoRes:    "ok",
		onSpawn: func(cfg DaemonConfig) {
			if spawnCount.Add(1) == 2 {
				close(spawnStarted)
				<-proceedSpawn
			}
		},
	})

	pool := NewUnifiedProcessPool(PoolConfig{
		MaxSessionTurns: 1,
		OnSessionRotated: func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error {
			onRotatedCalled.Store(true)
			return nil
		},
	}, mock)
	defer pool.Close()

	const targetKey = "drain-bg-target"
	lease, err := pool.AcquireLease(ctx, targetKey)
	require.NoError(t, err, "AcquireLease failed")

	_, err = lease.Execute(ctx, &TurnContext{TurnID: "t1", Prompt: "p1", Ctx: ctx})
	require.NoError(t, err, "Execute failed")

	// Release triggers background rotation (spawnCount reaches 2)
	require.NoError(t, lease.Release(), "Release failed")

	<-spawnStarted
	// While spawner is blocked in RotateDaemon during background rotation, begin drain:
	pool.BeginDrain()
	require.True(t, pool.Draining(), "expected pool to be draining")

	// Unblock spawn and wait for background upkeep to settle
	close(proceedSpawn)
	waitPoolBackground(pool)

	assert.False(t, poolHasDaemon(pool, targetKey), "expected daemon to be evicted when pool drained during background rotation")
	assert.False(t, onRotatedCalled.Load(), "expected OnSessionRotated NOT to be called when pool drains during background rotation")
}

func TestUnifiedProcessPool_ClearDrain(t *testing.T) {
	ctx := context.Background()
	var nilPool *UnifiedProcessPool
	nilPool.ClearDrain()

	const prewarmTargetKey = "clear-drain-prewarm-target"
	pool := NewUnifiedProcessPool(PoolConfig{
		MaxSessionTurns:  5,
		PrewarmedTargets: []string{prewarmTargetKey},
	}, newPipeMockSpawner(pipeMockSpawnerOpts{pid: 353, initSessID: uuid.New().String(), echoRes: "ok"}))
	defer pool.Close()

	require.NoError(t, pool.Initialize(ctx))
	require.True(t, poolHasDaemon(pool, prewarmTargetKey), "expected prewarmed target to be live after Initialize")

	pool.BeginDrain()
	require.True(t, pool.Draining())
	waitPoolBackground(pool)
	require.False(t, poolHasDaemon(pool, prewarmTargetKey), "expected BeginDrain to evict idle prewarmed daemon")

	pool.ClearDrain()
	assert.False(t, pool.Draining(), "expected ClearDrain to exit drain mode")
	waitPoolBackground(pool)
	assert.True(t, poolHasDaemon(pool, prewarmTargetKey), "expected ClearDrain to automatically re-warm evicted prewarmed target")

	pool.BeginDrain()
	assert.True(t, pool.Draining(), "expected BeginDrain to latch again after ClearDrain")
}
