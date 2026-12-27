// Package ticker runs the periodic expired-preview reaper loop.
package ticker

import (
	"context"
	"log/slog"
	"time"

	"github.com/samber/oops"
)

const errDomain = "preview.ticker"

// Sweeper removes expired previews and returns the number evicted.
type Sweeper interface {
	SweepExpired(ctx context.Context, now time.Time) (int, error)
}

// Reaper periodically invokes a Sweeper until its context is canceled.
type Reaper struct {
	sweeper  Sweeper
	interval time.Duration
	logger   *slog.Logger
}

// NewReaper constructs a Reaper. A nil logger defaults to slog.Default().
func NewReaper(sweeper Sweeper, interval time.Duration, logger *slog.Logger) (*Reaper, error) {
	if sweeper == nil {
		return nil, oops.In(errDomain).New("sweeper must not be nil")
	}
	if interval <= 0 {
		return nil, oops.In(errDomain).With("interval", interval).New("sweep interval must be positive")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Reaper{
		sweeper:  sweeper,
		interval: interval,
		logger:   logger,
	}, nil
}

// Run blocks until ctx is canceled, invoking SweepExpired on each interval tick.
func (r *Reaper) Run(ctx context.Context) {
	t := time.NewTicker(r.interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			r.sweepOnce(ctx, now.UTC())
		}
	}
}

func (r *Reaper) sweepOnce(ctx context.Context, now time.Time) {
	n, err := r.sweeper.SweepExpired(ctx, now)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		r.logger.ErrorContext(ctx, "preview sweep failed", "error", err)
		return
	}
	if n > 0 {
		r.logger.InfoContext(ctx, "expired previews swept", "count", n)
	}
}
