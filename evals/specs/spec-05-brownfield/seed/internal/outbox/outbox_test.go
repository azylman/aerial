package outbox

import (
	"context"
	"testing"
	"time"
)

type stubPublisher struct{}

func (stubPublisher) Publish(_ context.Context, _ string, _ []byte) error { return nil }

func TestNewRelayDefaults(t *testing.T) {
	t.Parallel()

	r := NewRelay(nil, stubPublisher{}, 0)
	if r.pollInterval != DefaultPollInterval {
		t.Fatalf("pollInterval = %v, want %v", r.pollInterval, DefaultPollInterval)
	}
	if r.batchSize <= 0 {
		t.Fatalf("batchSize = %d, want > 0", r.batchSize)
	}

	rCustom := NewRelay(nil, stubPublisher{}, 50*time.Millisecond)
	if rCustom.pollInterval != 50*time.Millisecond {
		t.Fatalf("pollInterval = %v, want 50ms", rCustom.pollInterval)
	}
}
