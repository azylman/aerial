package pgutil

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/samber/oops"
)

// PoolOptions configures NewPool.
type PoolOptions struct {
	MaxConns, MinConns int32
	// Ping verifies connectivity (5s timeout) and closes the pool on failure.
	Ping bool
}

// NewPool parses dsn, applies the connection bounds and opens a pgx pool.
func NewPool(ctx context.Context, dsn string, opts PoolOptions) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "parse postgres url")
	}
	if hasTLSConfig(cfg.ConnConfig) && !strings.Contains(dsn, "pool_max_conn_lifetime") {
		cfg.MaxConnLifetime = defaultTLSMaxConnLifetime
	}
	cfg.ConnConfig.Tracer = NewQueryTracer()
	cfg.MaxConns, cfg.MinConns = opts.MaxConns, opts.MinConns
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "create pgxpool")
	}
	if opts.Ping {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := pool.Ping(pingCtx); err != nil {
			pool.Close()
			return nil, oops.In(errDomain).Wrapf(err, "ping postgres")
		}
	}
	return pool, nil
}
