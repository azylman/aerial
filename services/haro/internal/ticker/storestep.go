package ticker

import (
	"context"
	"database/sql"
	"time"

	"github.com/azylman/aerial/pkg/restatekit"
)

// storeStepTimeout bounds every Postgres call made inside a restate.Run step
// so a hung query becomes a retryable error instead of a stuck step.
const storeStepTimeout = 5 * time.Second

// classifyStoreError makes deterministic store failures terminal (runbook 3.4):
// not-found is 404 and constraint/data/syntax-class SQLSTATEs are 400. Connection
// errors, timeouts, serialization failures, deadlocks, and rolling-migration
// SQLSTATEs (42703/42P01) stay retryable.
func classifyStoreError(err error) error {
	return restatekit.ClassifyStoreError(err, restatekit.WithNotFoundErrors(sql.ErrNoRows))
}

// withStoreTimeout runs a store call under storeStepTimeout and classifies its error.
func withStoreTimeout[T any](ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	return restatekit.WithStoreTimeout(ctx, storeStepTimeout, fn, restatekit.WithNotFoundErrors(sql.ErrNoRows))
}
