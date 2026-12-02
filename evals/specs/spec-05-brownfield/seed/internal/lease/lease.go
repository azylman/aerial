package lease

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/dockyard/internal/store"
)

// DefaultTTL is the duration a worker holds an exclusive processing lease on an order.
const DefaultTTL = 5 * time.Minute

// Manager coordinates order processing leases in PostgreSQL.
type Manager struct {
	pool     *pgxpool.Pool
	holderID string
	ttl      time.Duration
}

// NewManager creates a lease Manager for a worker instance.
func NewManager(pool *pgxpool.Pool, holderID string, ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Manager{
		pool:     pool,
		holderID: holderID,
		ttl:      ttl,
	}
}

// HolderID returns the identifier of this lease holder.
func (m *Manager) HolderID() string {
	return m.holderID
}

// TTL returns the configured lease duration.
func (m *Manager) TTL() time.Duration {
	return m.ttl
}

// Claim acquires a processing lease for orderID if no active lease is currently held.
func (m *Manager) Claim(ctx context.Context, orderID string) (bool, error) {
	const q = `
UPDATE orders
SET status = $1,
    leased_by = $2,
    leased_until = $3,
    updated_at = NOW()
WHERE id = $4
  AND (leased_until IS NULL OR leased_until < NOW() OR leased_by = $2)
`
	until := time.Now().UTC().Add(m.ttl)
	tag, err := m.pool.Exec(ctx, q, store.StatusProcessing, m.holderID, until, orderID)
	if err != nil {
		return false, fmt.Errorf("claim lease for %s: %w", orderID, err)
	}
	return tag.RowsAffected() > 0, nil
}

// Release clears the lease metadata for orderID.
func (m *Manager) Release(ctx context.Context, orderID string) error {
	const q = `
UPDATE orders
SET leased_by = NULL,
    leased_until = NULL,
    updated_at = NOW()
WHERE id = $1 AND leased_by = $2
`
	_, err := m.pool.Exec(ctx, q, orderID, m.holderID)
	return err
}

// IsExpired reports whether a lease timestamp has elapsed relative to now.
func IsExpired(until *time.Time, now time.Time) bool {
	if until == nil {
		return true
	}
	return !until.After(now)
}
