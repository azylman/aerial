package ticker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSweeper struct {
	mu    sync.Mutex
	calls []time.Time
	count int
	err   error
	hitCh chan struct{}
}

func (f *fakeSweeper) SweepExpired(ctx context.Context, now time.Time) (int, error) {
	f.mu.Lock()
	f.calls = append(f.calls, now)
	count, err := f.count, f.err
	f.mu.Unlock()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if f.hitCh != nil {
		select {
		case f.hitCh <- struct{}{}:
		default:
		}
	}
	return count, err
}

func TestNewReaper_Validation(t *testing.T) {
	t.Parallel()

	_, err := NewReaper(nil, time.Second, nil)
	require.Error(t, err)

	_, err = NewReaper(&fakeSweeper{}, 0, nil)
	require.Error(t, err)

	r, err := NewReaper(&fakeSweeper{err: errors.New("boom")}, time.Second, nil)
	require.NoError(t, err)
	assert.NotNil(t, r)
	require.NotPanics(t, func() {
		r.sweepOnce(t.Context(), time.Now().UTC())
	})
}

func TestReaper_RunSweepsAndStopsOnCancel(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	sw := &fakeSweeper{
		count: 2,
		hitCh: make(chan struct{}, 4),
	}
	r, err := NewReaper(sw, 5*time.Millisecond, logger)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()

	select {
	case <-sw.hitCh:
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for sweep tick")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for reaper exit")
	}

	sw.mu.Lock()
	callCount := len(sw.calls)
	sw.mu.Unlock()
	assert.GreaterOrEqual(t, callCount, 1)
	assert.Contains(t, logBuf.String(), "count=2")
}

func TestReaper_SweepOnceLogsErrorAndIgnoresCanceledCtx(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	sw := &fakeSweeper{err: errors.New("disk full")}
	r, err := NewReaper(sw, time.Minute, logger)
	require.NoError(t, err)

	r.sweepOnce(t.Context(), time.Now().UTC())
	assert.Contains(t, logBuf.String(), "disk full")

	logBuf.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.sweepOnce(ctx, time.Now().UTC())
	assert.Empty(t, logBuf.String())
}
