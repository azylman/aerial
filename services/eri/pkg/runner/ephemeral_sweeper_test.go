package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createAgedFile(t *testing.T, path string, age time.Duration, now time.Time) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("data"), 0o600))
	ts := now.Add(-age)
	require.NoError(t, os.Chtimes(path, ts, ts))
}

func TestSweepEphemeralRuntimeHome_RemovesExpiredAndPreservesActiveAndRecent(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	now := time.Now()
	ttl := 1 * time.Hour
	activeID := "11111111-1111-1111-1111-111111111111"
	expiredID := "22222222-2222-2222-2222-222222222222"
	recentID := "33333333-3333-3333-3333-333333333333"

	// Agy flat directories: conversations, brain, presence.
	convDir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	brainDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain")
	presDir := filepath.Join(home, ".gemini", "antigravity-cli", "presence")

	expiredDB := filepath.Join(convDir, expiredID+".db")
	expiredWAL := filepath.Join(convDir, expiredID+".db-wal")
	activeWAL := filepath.Join(convDir, activeID+".db-wal")
	recentWAL := filepath.Join(convDir, recentID+".db-wal")
	createAgedFile(t, expiredDB, 2*time.Hour, now)
	createAgedFile(t, expiredWAL, 2*time.Hour, now)
	createAgedFile(t, activeWAL, 3*time.Hour, now)
	createAgedFile(t, recentWAL, 10*time.Minute, now)

	expiredBrain := filepath.Join(brainDir, expiredID)
	createAgedFile(t, filepath.Join(expiredBrain, "notes.md"), 2*time.Hour, now)
	oldTime := now.Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(expiredBrain, oldTime, oldTime))

	activeBrain := filepath.Join(brainDir, activeID)
	createAgedFile(t, filepath.Join(activeBrain, "notes.md"), 3*time.Hour, now)
	require.NoError(t, os.Chtimes(activeBrain, oldTime, oldTime))

	expiredPres := filepath.Join(presDir, expiredID)
	createAgedFile(t, expiredPres, 2*time.Hour, now)

	// Nested engine directories: claude, codex, muse.
	claudeExpired := filepath.Join(home, ".claude", "projects", "proj-a", expiredID+".jsonl")
	claudeActive := filepath.Join(home, ".claude", "projects", "proj-a", activeID+".jsonl")
	createAgedFile(t, claudeExpired, 2*time.Hour, now)
	createAgedFile(t, claudeActive, 3*time.Hour, now)

	codexEmptyDir := filepath.Join(home, ".codex", "sessions", "2026-12-18")
	codexExpired := filepath.Join(codexEmptyDir, "rollout-1-"+expiredID+".jsonl")
	createAgedFile(t, codexExpired, 2*time.Hour, now)
	require.NoError(t, os.Chtimes(codexEmptyDir, oldTime, oldTime))

	museExpired := filepath.Join(home, ".local", "share", "muse", "sessions", expiredID+".jsonl")
	createAgedFile(t, museExpired, 2*time.Hour, now)

	activeIDs := map[string]struct{}{activeID: {}}
	removed := sweepEphemeralRuntimeHome(home, ttl, now, activeIDs)
	assert.GreaterOrEqual(t, removed, 7)

	// Expired inactive artifacts are removed.
	for _, p := range []string{expiredDB, expiredWAL, expiredBrain, expiredPres, claudeExpired, codexExpired, codexEmptyDir, museExpired} {
		_, err := os.Stat(p)
		assert.True(t, os.IsNotExist(err), "expected %s to be removed", p)
	}

	// Active and recent artifacts are preserved.
	for _, p := range []string{activeWAL, recentWAL, activeBrain, claudeActive} {
		_, err := os.Stat(p)
		assert.NoError(t, err, "expected %s to be preserved", p)
	}
}

func TestSweepEphemeralRuntimeHome_SkipsSymlinkedDirsAndEntries(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	persistent := t.TempDir()
	now := time.Now()

	persistentFile := filepath.Join(persistent, "persistent-session.db")
	createAgedFile(t, persistentFile, 48*time.Hour, now)

	// Symlink conversations -> persistent (mirrors discord runtime layout).
	agyRoot := filepath.Join(home, ".gemini", "antigravity-cli")
	require.NoError(t, os.MkdirAll(agyRoot, 0o755))
	require.NoError(t, os.Symlink(persistent, filepath.Join(agyRoot, "conversations")))

	// Symlink entry inside a real presence dir.
	presDir := filepath.Join(agyRoot, "presence")
	require.NoError(t, os.MkdirAll(presDir, 0o755))
	symEntry := filepath.Join(presDir, "link-entry")
	require.NoError(t, os.Symlink(persistentFile, symEntry))

	removed := sweepEphemeralRuntimeHome(home, 1*time.Hour, now, nil)
	assert.Equal(t, 0, removed)

	_, err := os.Stat(persistentFile)
	assert.NoError(t, err)
	_, err = os.Lstat(symEntry)
	assert.NoError(t, err)
}

func TestSweepEphemeralRuntimeHome_InvalidInputs(t *testing.T) {
	t.Parallel()

	now := time.Now()
	assert.Equal(t, 0, sweepEphemeralRuntimeHome("", time.Hour, now, nil))
	assert.Equal(t, 0, sweepEphemeralRuntimeHome(t.TempDir(), 0, now, nil))
	assert.Equal(t, 0, sweepEphemeralRuntimeHome(filepath.Join(t.TempDir(), "missing"), time.Hour, now, nil))
}

func TestUnifiedProcessPool_GeminiHomeDirAndActiveSessionIDs(t *testing.T) {
	t.Parallel()

	var nilPool *UnifiedProcessPool
	assert.Empty(t, nilPool.GeminiHomeDir())
	assert.Nil(t, nilPool.ActiveSessionIDs())

	home := t.TempDir()
	pool := NewUnifiedProcessPool(PoolConfig{GeminiHomeDir: "  " + home + "  "}, nil)
	t.Cleanup(func() { _ = pool.Close() })

	assert.Equal(t, home, pool.GeminiHomeDir())
	assert.Empty(t, pool.ActiveSessionIDs())

	liveDaemon := &StreamingDaemon{
		sessionID: "sess-live",
		state:     StateReady,
		inflight: []*TurnContext{
			{
				pendingAgySubagents:    []pendingAgySubagent{{conversationID: "agy-child-1"}},
				museChildParentID:      map[string]string{"muse-child-parent": "item-1"},
				museSubscribedChildren: map[string]bool{"muse-child-sub": true},
				museItemChildSession:   map[string]string{"item-2": "muse-child-item"},
			},
			nil,
		},
	}
	closedDaemon := &StreamingDaemon{
		sessionID: "sess-closed",
		state:     StateClosed,
		inflight:  []*TurnContext{{pendingAgySubagents: []pendingAgySubagent{{conversationID: "closed-child"}}}},
	}
	pool.mu.Lock()
	pool.daemons["w-0"] = liveDaemon
	pool.daemons["w-1"] = closedDaemon
	pool.daemons["w-2"] = nil
	pool.mu.Unlock()

	ids := pool.ActiveSessionIDs()
	assert.Equal(t, map[string]struct{}{
		"sess-live":         {},
		"agy-child-1":       {},
		"muse-child-parent": {},
		"muse-child-sub":    {},
		"muse-child-item":   {},
	}, ids)
}

func TestSweepEphemeralRuntimeHome_PreservesAgedBrainDirWithRecentNestedTranscript(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	now := time.Now()
	ttl := 2 * time.Minute
	oldTime := now.Add(-10 * time.Minute)
	brainDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain")

	childBrain := filepath.Join(brainDir, "child-active-transcript")
	childLogsDir := filepath.Join(childBrain, ".system_generated", "logs")
	childTranscript := filepath.Join(childLogsDir, "transcript.jsonl")
	createAgedFile(t, childTranscript, 10*time.Second, now)
	require.NoError(t, os.Chtimes(childLogsDir, oldTime, oldTime))
	require.NoError(t, os.Chtimes(filepath.Join(childBrain, ".system_generated"), oldTime, oldTime))
	require.NoError(t, os.Chtimes(childBrain, oldTime, oldTime))

	finishedBrain := filepath.Join(brainDir, "finished-session")
	finishedTranscript := filepath.Join(finishedBrain, ".system_generated", "logs", "transcript.jsonl")
	createAgedFile(t, finishedTranscript, 10*time.Minute, now)
	require.NoError(t, os.Chtimes(filepath.Dir(finishedTranscript), oldTime, oldTime))
	require.NoError(t, os.Chtimes(filepath.Join(finishedBrain, ".system_generated"), oldTime, oldTime))
	require.NoError(t, os.Chtimes(finishedBrain, oldTime, oldTime))

	removed := sweepEphemeralRuntimeHome(home, ttl, now, map[string]struct{}{"parent-live": {}})
	assert.Equal(t, 1, removed)

	_, err := os.Stat(childTranscript)
	assert.NoError(t, err, "expected brain dir with recent nested transcript to survive")

	_, err = os.Stat(finishedBrain)
	assert.True(t, os.IsNotExist(err), "expected finished unrelated brain dir to be removed")
}

func TestInterchangeablePool_InitializeSweepsExpiredArtifactsAndStopsCleanly(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	now := time.Now()
	convDir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	firstExpired := filepath.Join(convDir, "startup-expired.db-wal")
	createAgedFile(t, firstExpired, 2*time.Hour, now)

	underlying := NewUnifiedProcessPool(PoolConfig{GeminiHomeDir: home}, nil)
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{
		WorkerCount:   0,
		SweepInterval: 20 * time.Millisecond,
		SweepTTL:      1 * time.Hour,
	})
	t.Cleanup(func() { _ = pool.Close() })

	require.NoError(t, pool.Initialize(context.Background()))

	require.Eventually(t, func() bool {
		_, err := os.Stat(firstExpired)
		return os.IsNotExist(err)
	}, 2*time.Second, 10*time.Millisecond)

	// Confirm the periodic ticker sweeps artifacts created after startup.
	laterExpired := filepath.Join(convDir, "tick-expired.db-wal")
	createAgedFile(t, laterExpired, 2*time.Hour, time.Now())

	require.Eventually(t, func() bool {
		_, err := os.Stat(laterExpired)
		return os.IsNotExist(err)
	}, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, pool.Close())
}
