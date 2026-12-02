package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusFulfilled  = "fulfilled"
	StatusCancelled  = "cancelled"
	StatusFailed     = "failed"
)

var (
	ErrNotFound = errors.New("order not found")
	ErrConflict = errors.New("order state conflict")
)

// Order represents a persisted customer order.
type Order struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenant_id"`
	Status      string          `json:"status"`
	CallbackURL string          `json:"callback_url"`
	Payload     json.RawMessage `json:"payload"`
	LeasedBy    *string         `json:"-"`
	LeasedUntil *time.Time      `json:"-"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Store wraps PostgreSQL persistence for orders.
type Store struct {
	pool *pgxpool.Pool
}

// New creates a Store backed by pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Pool returns the underlying PostgreSQL connection pool.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// EnsureSchema initializes the orders and outbox tables if they do not already exist.
func (s *Store) EnsureSchema(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, schemaSQL)
	return err
}

// CreateOrder inserts a new pending order.
func (s *Store) CreateOrder(ctx context.Context, o Order) (Order, error) {
	if len(o.Payload) == 0 {
		o.Payload = json.RawMessage(`{}`)
	}
	if o.Status == "" {
		o.Status = StatusPending
	}
	const q = `
INSERT INTO orders (id, tenant_id, status, callback_url, payload)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, tenant_id, status, callback_url, payload, leased_by, leased_until, created_at, updated_at
`
	var out Order
	err := s.pool.QueryRow(ctx, q, o.ID, o.TenantID, o.Status, o.CallbackURL, o.Payload).Scan(
		&out.ID, &out.TenantID, &out.Status, &out.CallbackURL, &out.Payload,
		&out.LeasedBy, &out.LeasedUntil, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Order{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	out.UpdatedAt = out.UpdatedAt.UTC()
	return out, nil
}

// GetOrder loads an order by ID.
func (s *Store) GetOrder(ctx context.Context, id string) (Order, error) {
	const q = `
SELECT id, tenant_id, status, callback_url, payload, leased_by, leased_until, created_at, updated_at
FROM orders
WHERE id = $1
`
	var out Order
	err := s.pool.QueryRow(ctx, q, id).Scan(
		&out.ID, &out.TenantID, &out.Status, &out.CallbackURL, &out.Payload,
		&out.LeasedBy, &out.LeasedUntil, &out.CreatedAt, &out.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	out.UpdatedAt = out.UpdatedAt.UTC()
	return out, nil
}

// MarkProcessing transitions an order to processing.
func (s *Store) MarkProcessing(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2`, StatusProcessing, id)
	return err
}

// MarkFulfilled transitions an order to fulfilled.
func (s *Store) MarkFulfilled(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2`, StatusFulfilled, id)
	return err
}

// MarkFailed transitions an order to failed.
func (s *Store) MarkFailed(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2`, StatusFailed, id)
	return err
}

// CancelOrder transitions an order to cancelled if it is not already fulfilled or failed.
func (s *Store) CancelOrder(ctx context.Context, id string) (Order, error) {
	existing, err := s.GetOrder(ctx, id)
	if err != nil {
		return Order{}, err
	}
	if existing.Status == StatusFulfilled || existing.Status == StatusFailed {
		return Order{}, ErrConflict
	}
	if existing.Status == StatusCancelled {
		return existing, nil
	}
	const q = `
UPDATE orders
SET status = $1, updated_at = NOW()
WHERE id = $2
RETURNING id, tenant_id, status, callback_url, payload, leased_by, leased_until, created_at, updated_at
`
	var out Order
	err = s.pool.QueryRow(ctx, q, StatusCancelled, id).Scan(
		&out.ID, &out.TenantID, &out.Status, &out.CallbackURL, &out.Payload,
		&out.LeasedBy, &out.LeasedUntil, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Order{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	out.UpdatedAt = out.UpdatedAt.UTC()
	return out, nil
}

// IsTerminal reports whether status is a terminal order state.
func IsTerminal(status string) bool {
	switch status {
	case StatusFulfilled, StatusCancelled, StatusFailed:
		return true
	default:
		return false
	}
}
