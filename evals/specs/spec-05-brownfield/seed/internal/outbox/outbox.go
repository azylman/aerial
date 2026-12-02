package outbox

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultPollInterval controls how frequently the outbox relay checks for pending events.
const DefaultPollInterval = 250 * time.Millisecond

// Publisher publishes serialized event payloads to a messaging subject.
type Publisher interface {
	Publish(ctx context.Context, subject string, data []byte) error
}

// Event represents a pending row in outbox_events.
type Event struct {
	ID      int64
	OrderID string
	Subject string
	Payload []byte
}

// Relay asynchronously publishes rows from outbox_events to JetStream.
type Relay struct {
	pool         *pgxpool.Pool
	pub          Publisher
	pollInterval time.Duration
	batchSize    int
}

// NewRelay constructs an outbox Relay.
func NewRelay(pool *pgxpool.Pool, pub Publisher, pollInterval time.Duration) *Relay {
	if pollInterval <= 0 {
		pollInterval = DefaultPollInterval
	}
	return &Relay{
		pool:         pool,
		pub:          pub,
		pollInterval: pollInterval,
		batchSize:    20,
	}
}

// Enqueue inserts a new pending event into outbox_events.
func (r *Relay) Enqueue(ctx context.Context, orderID, subject string, payload []byte) error {
	const q = `
INSERT INTO outbox_events (order_id, subject, payload)
VALUES ($1, $2, $3)
`
	_, err := r.pool.Exec(ctx, q, orderID, subject, payload)
	if err != nil {
		return fmt.Errorf("enqueue outbox event for %s: %w", orderID, err)
	}
	return nil
}

// Run polls outbox_events until ctx is cancelled.
func (r *Relay) Run(ctx context.Context) {
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := r.FlushBatch(ctx); err != nil && ctx.Err() == nil {
				log.Printf("outbox flush error: %v", err)
			}
		}
	}
}

// FlushBatch reads pending outbox rows and publishes them via the configured Publisher.
func (r *Relay) FlushBatch(ctx context.Context) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin outbox tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	const selectQ = `
SELECT id, order_id, subject, payload
FROM outbox_events
WHERE published = FALSE
ORDER BY id ASC
LIMIT $1
FOR UPDATE
`
	rows, err := tx.Query(ctx, selectQ, r.batchSize)
	if err != nil {
		return 0, fmt.Errorf("query outbox events: %w", err)
	}

	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.OrderID, &e.Subject, &e.Payload); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan outbox event: %w", err)
		}
		events = append(events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(events) == 0 {
		return 0, nil
	}

	for _, e := range events {
		if err := r.pub.Publish(ctx, e.Subject, e.Payload); err != nil {
			log.Printf("outbox publish %s (%s): %v", e.OrderID, e.Subject, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox_events SET published = TRUE, published_at = NOW() WHERE id = $1`, e.ID); err != nil {
			return 0, fmt.Errorf("mark outbox event %d published: %w", e.ID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit outbox tx: %w", err)
	}
	return len(events), nil
}
