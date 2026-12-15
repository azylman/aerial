// Package gitsyncwatch watches symlink paths managed by git-sync and invokes a
// callback whenever a symlink target changes.
package gitsyncwatch

import (
	"context"
	"os"
	"time"
)

// DefaultInterval is the polling interval used when Watch is called with a
// non-positive interval.
const DefaultInterval = 2 * time.Second

// Watch polls each symlink path in paths every interval (defaulting to
// DefaultInterval when interval <= 0) until ctx is cancelled. It records the
// initial os.Readlink targets on entry without invoking onChange, and calls
// onChange(path) whenever a symlink's resolved target changes or first appears
// after being absent at startup. Transient missing or unreadable paths are
// ignored without crashing.
func Watch(ctx context.Context, paths []string, interval time.Duration, onChange func(path string)) {
	if len(paths) == 0 || onChange == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultInterval
	}

	seen := make(map[string]string, len(paths))
	for _, p := range paths {
		if target, err := os.Readlink(p); err == nil {
			seen[p] = target
		}
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, p := range paths {
				target, err := os.Readlink(p)
				if err != nil {
					continue
				}
				if prev, ok := seen[p]; !ok || target != prev {
					seen[p] = target
					onChange(p)
				}
			}
		}
	}
}
