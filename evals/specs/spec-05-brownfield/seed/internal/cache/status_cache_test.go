package cache

import (
	"testing"
	"time"

	"example.com/dockyard/internal/store"
)

func TestStatusCacheSetGetInvalidate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	c := NewStatusCache(30 * time.Second)
	c.now = func() time.Time { return now }

	order := store.Order{ID: "ord-1", TenantID: "t1", Status: store.StatusPending}
	c.Set(order)

	got, ok := c.Get("ord-1")
	if !ok || got.Status != store.StatusPending {
		t.Fatalf("Get(ord-1) = (%+v, %v), want pending, true", got, ok)
	}
	if c.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", c.Len())
	}

	// Advance past TTL.
	now = now.Add(31 * time.Second)
	if _, ok := c.Get("ord-1"); ok {
		t.Fatalf("Get(ord-1) after TTL = true, want false")
	}
	if c.Len() != 0 {
		t.Fatalf("Len() after expiry = %d, want 0", c.Len())
	}
}
