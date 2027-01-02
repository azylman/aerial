package restatekit

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
)

const defaultStoreStepTimeout = 5 * time.Second

type storeErrorConfig struct {
	terminalCode restate.Code
	notFoundErrs []error
}

// StoreErrorOption configures ClassifyStoreError and WithStoreTimeout.
type StoreErrorOption func(*storeErrorConfig)

// WithTerminalCode sets the Restate terminal error code assigned to
// deterministic Postgres SQLSTATE errors (default http.StatusBadRequest).
func WithTerminalCode(code restate.Code) StoreErrorOption {
	return func(c *storeErrorConfig) {
		c.terminalCode = code
	}
}

// WithNotFoundErrors registers sentinel errors mapped to terminal HTTP 404.
func WithNotFoundErrors(errs ...error) StoreErrorOption {
	return func(c *storeErrorConfig) {
		c.notFoundErrs = append(c.notFoundErrs, errs...)
	}
}

// ClassifyStoreError wraps deterministic Postgres errors in a Restate terminal
// error while leaving transient failures retryable. Existing Restate terminal
// errors are preserved verbatim. Postgres SQLSTATE 42703 (undefined_column)
// and 42P01 (undefined_table) are explicitly left retryable so in-flight
// steps survive rolling schema migrations.
func ClassifyStoreError(err error, opts ...StoreErrorOption) error {
	if err == nil || restate.IsTerminalError(err) {
		return err
	}
	cfg := storeErrorConfig{terminalCode: http.StatusBadRequest}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	for _, target := range cfg.notFoundErrs {
		if target != nil && errors.Is(err, target) {
			return restate.ToTerminalError(err, restate.WithErrorCode(http.StatusNotFound))
		}
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && len(pgErr.Code) >= 2 {
		code := strings.ToUpper(pgErr.Code)
		if code == "42703" || code == "42P01" {
			return err
		}
		switch code[:2] {
		case "22", "23", "42", "0A", "2B", "2D", "25":
			return restate.ToTerminalError(err, restate.WithErrorCode(cfg.terminalCode))
		}
	}
	return err
}

// WithStoreTimeout runs fn under timeout (defaulting to 5s when <= 0) and
// classifies any returned error via ClassifyStoreError.
func WithStoreTimeout[T any](ctx context.Context, timeout time.Duration, fn func(context.Context) (T, error), opts ...StoreErrorOption) (T, error) {
	if timeout <= 0 {
		timeout = defaultStoreStepTimeout
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := fn(tctx)
	return out, ClassifyStoreError(err, opts...)
}
