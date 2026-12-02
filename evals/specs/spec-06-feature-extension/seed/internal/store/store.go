package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

const (
	TransactionTypeCredit = "credit"
	TransactionTypeDebit  = "debit"

	schemaAdvisoryLockID int64 = 765432109876543210
)

var (
	ErrNotFound = errors.New("resource not found")
	ErrInvalid  = errors.New("invalid input")
	ErrConflict = errors.New("resource already exists")
)

// Account represents a tenant ledger account.
type Account struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Currency     string    `json:"currency"`
	BalanceCents int64     `json:"balance_cents"`
	CreatedAt    time.Time `json:"created_at"`
}

// Transaction represents a posted credit or debit on a ledger account.
type Transaction struct {
	ID          string    `json:"id"`
	AccountID   string    `json:"account_id"`
	TenantID    string    `json:"tenant_id"`
	AmountCents int64     `json:"amount_cents"`
	Type        string    `json:"type"`
	CreatedAt   time.Time `json:"created_at"`
}

// BalanceDelta returns the signed balance adjustment for a transaction type and amount.
func BalanceDelta(txType string, amountCents int64) (int64, error) {
	if amountCents <= 0 {
		return 0, fmt.Errorf("%w: amount_cents must be positive", ErrInvalid)
	}
	switch txType {
	case TransactionTypeCredit:
		return amountCents, nil
	case TransactionTypeDebit:
		return -amountCents, nil
	default:
		return 0, fmt.Errorf("%w: unsupported transaction type %q", ErrInvalid, txType)
	}
}

// Store wraps PostgreSQL persistence for Ledgerline accounts and transactions.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates a Store backed by pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Pool returns the underlying PostgreSQL connection pool.
func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

// EnsureSchema initializes the accounts and transactions tables if they do not exist.
// An advisory transaction lock serializes concurrent startup across replicas.
func (s *Store) EnsureSchema(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, schemaAdvisoryLockID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, schemaSQL); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// CreateAccount inserts a new ledger account with a zero initial balance.
func (s *Store) CreateAccount(ctx context.Context, a Account) (Account, error) {
	const q = `
INSERT INTO accounts (id, tenant_id, currency, balance_cents)
VALUES ($1, $2, $3, 0)
RETURNING id, tenant_id, currency, balance_cents, created_at
`
	var out Account
	err := s.pool.QueryRow(ctx, q, a.ID, a.TenantID, a.Currency).Scan(
		&out.ID, &out.TenantID, &out.Currency, &out.BalanceCents, &out.CreatedAt,
	)
	if isUniqueViolation(err) {
		return Account{}, ErrConflict
	}
	if err != nil {
		return Account{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	return out, nil
}

// GetAccount loads an account by ID.
func (s *Store) GetAccount(ctx context.Context, id string) (Account, error) {
	const q = `
SELECT id, tenant_id, currency, balance_cents, created_at
FROM accounts
WHERE id = $1
`
	var out Account
	err := s.pool.QueryRow(ctx, q, id).Scan(
		&out.ID, &out.TenantID, &out.Currency, &out.BalanceCents, &out.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	return out, nil
}

// CreateTransaction atomically records a transaction and updates the account balance.
func (s *Store) CreateTransaction(ctx context.Context, txRecord Transaction) (Transaction, error) {
	delta, err := BalanceDelta(txRecord.Type, txRecord.AmountCents)
	if err != nil {
		return Transaction{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Transaction{}, err
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	tag, err := tx.Exec(ctx, `
UPDATE accounts
SET balance_cents = balance_cents + $1
WHERE id = $2 AND tenant_id = $3
`, delta, txRecord.AccountID, txRecord.TenantID)
	if err != nil {
		return Transaction{}, err
	}
	if tag.RowsAffected() == 0 {
		return Transaction{}, ErrNotFound
	}

	const insertQ = `
INSERT INTO transactions (id, account_id, tenant_id, amount_cents, type)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, account_id, tenant_id, amount_cents, type, created_at
`
	var out Transaction
	err = tx.QueryRow(ctx, insertQ, txRecord.ID, txRecord.AccountID, txRecord.TenantID, txRecord.AmountCents, txRecord.Type).Scan(
		&out.ID, &out.AccountID, &out.TenantID, &out.AmountCents, &out.Type, &out.CreatedAt,
	)
	if isUniqueViolation(err) {
		return Transaction{}, ErrConflict
	}
	if err != nil {
		return Transaction{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Transaction{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	return out, nil
}

// GetTransaction loads a transaction by ID.
func (s *Store) GetTransaction(ctx context.Context, id string) (Transaction, error) {
	const q = `
SELECT id, account_id, tenant_id, amount_cents, type, created_at
FROM transactions
WHERE id = $1
`
	var out Transaction
	err := s.pool.QueryRow(ctx, q, id).Scan(
		&out.ID, &out.AccountID, &out.TenantID, &out.AmountCents, &out.Type, &out.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transaction{}, ErrNotFound
	}
	if err != nil {
		return Transaction{}, err
	}
	out.CreatedAt = out.CreatedAt.UTC()
	return out, nil
}
