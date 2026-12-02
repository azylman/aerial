package lease

import (
	"testing"
	"time"
)

func TestLeaseManagerDefaultsAndExpiry(t *testing.T) {
	t.Parallel()

	mgr := NewManager(nil, "worker-1", 0)
	if mgr.HolderID() != "worker-1" {
		t.Fatalf("HolderID() = %q, want worker-1", mgr.HolderID())
	}
	if mgr.TTL() != DefaultTTL {
		t.Fatalf("TTL() = %v, want %v", mgr.TTL(), DefaultTTL)
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Second)
	future := now.Add(time.Minute)

	if !IsExpired(nil, now) {
		t.Fatalf("IsExpired(nil) = false, want true")
	}
	if !IsExpired(&past, now) {
		t.Fatalf("IsExpired(past) = false, want true")
	}
	if IsExpired(&future, now) {
		t.Fatalf("IsExpired(future) = true, want false")
	}
}
