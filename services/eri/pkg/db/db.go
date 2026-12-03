package db

import (
	"context"
	"database/sql"
	"io"
	"strings"
	"time"

	// Register pgx stdlib driver for database/sql.
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

// New establishes a database connection pool using the DatabaseURL from cfg.
func New(cfg *config.Config) (*sql.DB, error) {
	if cfg == nil {
		return nil, oops.In(errDomain).New("db: config cannot be nil")
	}
	cur := cfg.Current()
	if cur == nil {
		return nil, oops.In(errDomain).New("db: config snapshot is nil")
	}
	if strings.TrimSpace(cur.DatabaseURL) == "" {
		return nil, oops.In(errDomain).New("db: database URL cannot be empty")
	}
	return Open(cur.DatabaseURL)
}

// Open establishes a database connection pool from dsn.
func Open(dsn string) (*sql.DB, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, oops.In(errDomain).New("database_url is required (PostgreSQL DSN expected)")
	}
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return nil, oops.In(errDomain).Errorf("unsupported database DSN scheme in %q: only postgres:// and postgresql:// are supported in production", dsn)
	}
	db, err := pgutil.OpenTracedPgxDB(dsn)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to open postgres database")
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		closeWarn(db, "database on ping failure")
		return nil, oops.In(errDomain).Wrapf(err, "failed to ping postgres database")
	}
	metrics.RegisterDBStats(db)
	return db, nil
}

func closeWarn(closer io.Closer, name string) {
	httpkit.CloseWarn(closer, name)
}
