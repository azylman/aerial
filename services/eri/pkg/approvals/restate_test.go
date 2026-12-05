package approvals

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
)

func TestApprovalServiceNames(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "ApprovalObject", ApprovalObjectName(""))
	assert.Equal(t, "ApprovalObject", ApprovalObjectName("aerial"))
	assert.Equal(t, "ApprovalObject-alpha", ApprovalObjectName("alpha"))
	assert.Equal(t, "ApprovalObject-beta", ApprovalObjectName("beta"))

	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName(""))
	assert.Equal(t, "ApprovalExecutor", ApprovalExecutorName("aerial"))
	assert.Equal(t, "ApprovalExecutor-alpha", ApprovalExecutorName("alpha"))
	assert.Equal(t, "ApprovalExecutor-beta", ApprovalExecutorName("beta"))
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

func TestResolveDiscordMCPServers(t *testing.T) {
	t.Parallel()

	cfg := config.NewFromData(&config.ConfigData{
		McpServers: config.TargetMcpConfig{
			Common: map[string]json.RawMessage{
				"ha":        json.RawMessage(`{"serverUrl":"http://ha-mcp.aerial/mcp","headers":{"X-Test":"1"},"enabledTools":["turn_on","turn_off"],"disabledTools":["turn_off"]}`),
				"stdio_srv": json.RawMessage(`{"command":"/usr/bin/foo","args":["--bar"]}`),
				"sse_srv":   json.RawMessage(`{"type":"sse","url":"http://sse.aerial/events"}`),
				"approvals": json.RawMessage(`{"url":"http://127.0.0.1:8080/internal/approvals/mcp"}`),
				"checklist": json.RawMessage(`{"url":"http://127.0.0.1:4028/internal/checklist/mcp"}`),
			},
			Discord: map[string]json.RawMessage{
				"docket": json.RawMessage(`{"url":"http://docket-mcp.aerial/mcp"}`),
			},
		},
	})

	servers := env.ResolveDiscordMCPServers(cfg, t.TempDir())
	assert.Contains(t, servers, "ha")
	assert.Contains(t, servers, "docket")
	assert.NotContains(t, servers, "stdio_srv")
	assert.NotContains(t, servers, "sse_srv")
	assert.NotContains(t, servers, "approvals")
	assert.NotContains(t, servers, "checklist")

	ha := servers["ha"]
	assert.Equal(t, "http://ha-mcp.aerial/mcp", ha.ServerURL)
	assert.Equal(t, "1", ha.Headers["X-Test"])
	assert.True(t, ha.Policy.AllowsTool("turn_on"))
	assert.False(t, ha.Policy.AllowsTool("turn_off"))
	assert.False(t, ha.Policy.AllowsTool("other_tool"))
	assert.False(t, strings.EqualFold(ha.ServerURL, ""))
}
