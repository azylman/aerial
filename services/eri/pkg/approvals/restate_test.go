package approvals

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApprovalServiceNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "ApprovalObject", ApprovalObjectName(""))
	assert.Equal(t, "ApprovalObject", ApprovalObjectName("aerial"))
	assert.Equal(t, "ApprovalObject-alpha", ApprovalObjectName("alpha"))

	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName(""))
	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName("aerial"))
	assert.Equal(t, "ApprovalExecutor-alpha", ApprovalExecutorName("alpha"))
}

func TestClassifyStoreError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		err      error
		terminal bool
	}{
		{"nil", nil, false},
		{"generic", errors.New("connection refused"), false},
		{"undefined_column_retryable", &pgconn.PgError{Code: "42703"}, false},
		{"undefined_table_retryable", &pgconn.PgError{Code: "42P01"}, false},
		{"syntax_error_terminal", &pgconn.PgError{Code: "42601"}, true},
		{"data_exception_terminal", &pgconn.PgError{Code: "22P02"}, true},
		{"unique_violation_terminal", &pgconn.PgError{Code: "23505"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := classifyStoreError(tc.err)
			if tc.err == nil {
				assert.NoError(t, out)
				return
			}
			assert.Equal(t, tc.terminal, restate.IsTerminalError(out))
		})
	}
}

func TestApprovalRoundTripper_AuthAndStatusHandling(t *testing.T) {
	t.Parallel()

	tokFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokFile, []byte("sa-secret-token\n"), 0o600))

	exec := NewApprovalExecutor(ExecutorConfig{
		AgentName: "aerial",
		TokenPath: tokFile,
	})

	t.Run("injects bearer on internal host when Authorization empty", func(t *testing.T) {
		t.Parallel()
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClient()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, "Bearer sa-secret-token", gotAuth)
	})

	t.Run("preserves existing Authorization header", func(t *testing.T) {
		t.Parallel()
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClient()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer caller-token")
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, "Bearer caller-token", gotAuth)
	})

	t.Run("never injects bearer on external host", func(t *testing.T) {
		t.Parallel()
		u, err := url.Parse("https://api.example.com/mcp")
		require.NoError(t, err)
		assert.False(t, exec.shouldInjectBearer(u))

		for _, internal := range []string{
			"http://ha-mcp.aerial/mcp",
			"http://service.default.svc.cluster.local:8080/mcp",
			"http://foo.lan/mcp",
			"http://localhost:9000/mcp",
			"http://127.0.0.1:9000/mcp",
		} {
			iu, parseErr := url.Parse(internal)
			require.NoError(t, parseErr)
			assert.True(t, exec.shouldInjectBearer(iu), "expected internal host for %s", internal)
		}
	})

	t.Run("intercepts 429 with Retry-After into RateLimitError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClient()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		var rl *RateLimitError
		require.ErrorAs(t, err, &rl)
		assert.Equal(t, 2*time.Second, rl.RetryAfter)
	})

	t.Run("intercepts 4xx into UpstreamStatusError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "forbidden action", http.StatusForbidden)
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClient()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		resp, err := cli.Do(req)
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		var statusErr *UpstreamStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusForbidden, statusErr.StatusCode)
		assert.Contains(t, statusErr.Body, "forbidden action")
		assert.True(t, isTerminalMCPError(err))
	})

	t.Run("passes through 404 with Mcp-Session-Id for session re-init", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "session gone")
		}))
		defer srv.Close()

		cli := exec.newMCPHTTPClient()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Mcp-Session-Id", "sess-123")
		resp, err := cli.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

type fakeTimeoutError struct{}

func (fakeTimeoutError) Error() string   { return "i/o timeout" }
func (fakeTimeoutError) Timeout() bool   { return true }
func (fakeTimeoutError) Temporary() bool { return true }

func TestIsPostSendTimeout(t *testing.T) {
	t.Parallel()
	assert.True(t, isTerminalMCPError(context.DeadlineExceeded))
	assert.False(t, isTerminalMCPError(&net.OpError{Op: "dial", Err: context.DeadlineExceeded}))
	assert.True(t, isTerminalMCPError(&net.OpError{Op: "read", Err: fakeTimeoutError{}}))
	assert.False(t, isTerminalMCPError(&net.OpError{Op: "dial", Err: fakeTimeoutError{}}))
}

func TestSanitizePGTextAndOutcomeTerminalDBError(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "", sanitizePGText(""))
	assert.Equal(t, "hello world", sanitizePGText("hello\x00 \xffworld"))

	sanitized := sanitizeResults([]ActionResult{{Output: "ok\x00\xff", Error: "bad\x00"}})
	require.Len(t, sanitized, 1)
	assert.Equal(t, "ok", sanitized[0].Output)
	assert.Equal(t, "bad", sanitized[0].Error)

	// Terminal PG error in OnExecutionOutcome must not strand the object in executing.
	termStore := errStore{err: &pgconn.PgError{Code: "22021"}}
	obj := NewApprovalObject(termStore, "aerial")
	kv := &memApprovalKV{
		has: true,
		state: approvalState{
			Initialized: true,
			Approval: Approval{
				ID:         "app-term-pg",
				ChannelID:  "c1",
				MessageID:  "m1",
				Status:     StatusExecuting,
				Generation: 2,
			},
		},
	}
	ctx := restate.WithMockContext(newApprovalMockCtx(t, "app-term-pg", kv, nil))
	_, err := obj.OnExecutionOutcome(ctx, ExecutionOutcomeRequest{
		Generation: 2,
		Status:     StatusCompleted,
		Results:    []ActionResult{{Server: "s", Tool: "t", OK: true, Output: "out\x00"}},
	})
	require.NoError(t, err)
	assert.Equal(t, StatusCompleted, kv.state.Status)
	assert.Equal(t, "out", kv.state.Results[0].Output)
}
