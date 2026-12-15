package gitsyncwatch

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func atomicSwapSymlink(t *testing.T, linkPath, newTarget string) {
	t.Helper()
	tmpLink := linkPath + ".tmp"
	_ = os.Remove(tmpLink)
	require.NoError(t, os.Symlink(newTarget, tmpLink))
	require.NoError(t, os.Rename(tmpLink, linkPath))
}

func TestWatch_InitialSeedAndAtomicSwap(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	rev1 := filepath.Join(dir, "rev1")
	rev2 := filepath.Join(dir, "rev2")
	require.NoError(t, os.Mkdir(rev1, 0o755))
	require.NoError(t, os.Mkdir(rev2, 0o755))

	link := filepath.Join(dir, "aerial-config")
	require.NoError(t, os.Symlink(rev1, link))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	changes := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		Watch(ctx, []string{link}, 10*time.Millisecond, func(path string) {
			changes <- path
		})
	}()

	// Initial seed must not fire onChange even across several ticks.
	select {
	case got := <-changes:
		require.Failf(t, "unexpected change on initial seed", "got %q", got)
	case <-time.After(50 * time.Millisecond):
	}

	// Atomic symlink swap should trigger onChange with the link path.
	atomicSwapSymlink(t, link, rev2)

	select {
	case got := <-changes:
		assert.Equal(t, link, got)
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for symlink swap notification")
	}

	// Unchanged target must stay quiet after the swap.
	select {
	case got := <-changes:
		require.Failf(t, "unexpected duplicate change for unchanged target", "got %q", got)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "Watch did not exit after context cancellation")
	}
}

func TestWatch_MissingPathToleranceAndLateAppearance(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	rev1 := filepath.Join(dir, "rev1")
	require.NoError(t, os.Mkdir(rev1, 0o755))

	missingLink := filepath.Join(dir, "late-repo")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	changes := make(chan string, 2)
	done := make(chan struct{})
	go func() {
		defer close(done)
		Watch(ctx, []string{missingLink}, 10*time.Millisecond, func(path string) {
			changes <- path
		})
	}()

	// Missing path must be tolerated quietly without crashing.
	select {
	case got := <-changes:
		require.Failf(t, "unexpected change for missing path", "got %q", got)
	case <-time.After(50 * time.Millisecond):
	}

	// Creating the symlink later should trigger onChange.
	require.NoError(t, os.Symlink(rev1, missingLink))
	select {
	case got := <-changes:
		assert.Equal(t, missingLink, got)
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for late symlink creation")
	}

	cancel()
	<-done
}

func TestWatch_DefaultIntervalAndNoopGuards(t *testing.T) {
	t.Parallel()

	// Empty paths and nil callback return immediately without blocking.
	Watch(t.Context(), nil, 10*time.Millisecond, func(string) {})
	Watch(t.Context(), []string{"/nonexistent"}, 10*time.Millisecond, nil)

	// Non-positive interval falls back to DefaultInterval and exits cleanly on cancel.
	ctx, cancel := context.WithCancel(t.Context())
	var called atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		Watch(ctx, []string{filepath.Join(t.TempDir(), "missing")}, 0, func(string) {
			called.Add(1)
		})
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "Watch with default interval did not exit on cancel")
	}
	assert.Equal(t, int32(0), called.Load())
}
