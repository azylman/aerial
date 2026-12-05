package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/egressscan"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
)

func TestLoadServerConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantCfg ServerConfig
	}{
		{
			name:    "defaults when unset",
			env:     map[string]string{},
			wantCfg: ServerConfig{ProxyPort: "4029", AdminPort: "4031"},
		},
		{
			name: "custom ports trimmed",
			env: map[string]string{
				"PROXY_PORT": " 14029 ",
				"ADMIN_PORT": " 14031 ",
			},
			wantCfg: ServerConfig{ProxyPort: "14029", AdminPort: "14031"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := LoadServerConfig(func(k string) string { return tc.env[k] })
			assert.Equal(t, tc.wantCfg, got)
		})
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) {
	return 0, errors.New("boom")
}

func TestRedactHandler(t *testing.T) {
	tests := []struct {
		name       string
		tokens     []string
		body       io.Reader
		wantStatus int
		wantText   string
		wantErrSub string
	}{
		{
			name:       "redacts registered secret",
			tokens:     []string{"super-secret-token-xyz123"},
			body:       strings.NewReader(`{"text":"hello super-secret-token-xyz123 world"}`),
			wantStatus: http.StatusOK,
			wantText:   "hello [REDACTED] world",
		},
		{
			name:       "fails closed when zero tokens registered",
			tokens:     nil,
			body:       strings.NewReader(`{"text":"hello world"}`),
			wantStatus: http.StatusServiceUnavailable,
			wantErrSub: "no registered secret values loaded",
		},
		{
			name:       "rejects invalid json",
			tokens:     []string{"super-secret-token-xyz123"},
			body:       strings.NewReader(`{"text":`),
			wantStatus: http.StatusBadRequest,
			wantErrSub: "invalid json payload",
		},
		{
			name:       "rejects read error",
			tokens:     []string{"super-secret-token-xyz123"},
			body:       errReader{},
			wantStatus: http.StatusBadRequest,
			wantErrSub: "failed to read body",
		},
		{
			name:       "rejects oversize body",
			tokens:     []string{"super-secret-token-xyz123"},
			body:       bytes.NewReader(bytes.Repeat([]byte("a"), maxRedactRequestBytes+1)),
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErrSub: "request body too large",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sanitizer.ResetSensitiveTokensForTest()
			t.Cleanup(sanitizer.ResetSensitiveTokensForTest)
			if len(tc.tokens) > 0 {
				sanitizer.RegisterSensitiveTokens(tc.tokens...)
			}

			req := httptest.NewRequest(http.MethodPost, RedactPath, tc.body)
			rec := httptest.NewRecorder()
			RedactHandler().ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK {
				var resp redactResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantText, resp.Text)
			} else {
				assert.Contains(t, rec.Body.String(), tc.wantErrSub)
			}
		})
	}
}

func TestNewProxyMuxRoutes(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)
	sanitizer.RegisterSensitiveTokens("proxy-secret-value-999")

	appCfg := config.NewFromData(&config.ConfigData{})
	mux := NewProxyMux(appCfg, nil)

	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
	}{
		{
			name:       "github api mounted (503 without PAT)",
			method:     http.MethodGet,
			path:       githubproxy.APIPrefix + "user",
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "github git mounted (503 without PAT)",
			method:     http.MethodGet,
			path:       githubproxy.GitPrefix + "azylman/aerial.git/info/refs",
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "ghcr token mounted (403 on missing query params)",
			method:     http.MethodGet,
			path:       githubproxy.GHCRTokenPrefix,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "ghcr token trailing slash mounted (403 on forbidden path)",
			method:     http.MethodGet,
			path:       githubproxy.GHCRTokenPrefix + "/extra",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "github mcp mounted (503 without PAT)",
			method:     http.MethodPost,
			path:       githubproxy.MCPPrefix,
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "egress scan mounted",
			method:     http.MethodPost,
			path:       egressscan.Path,
			body:       `{"server":"github","tool":"list_issues","arguments":{}}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "redact mounted",
			method:     http.MethodPost,
			path:       RedactPath,
			body:       `{"text":"leak proxy-secret-value-999"}`,
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}

	t.Run("github mcp mounted (200 with PAT)", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer ghp_proxy_test", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{}}`)
		}))
		t.Cleanup(upstream.Close)
		t.Setenv("AERIAL_GITHUB_MCP_UPSTREAM", upstream.URL+"/mcp")

		authedMux := NewProxyMux(config.NewFromData(&config.ConfigData{GitHubPAT: "ghp_proxy_test"}), nil)
		req := httptest.NewRequest(http.MethodPost, githubproxy.MCPPrefix, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		rec := httptest.NewRecorder()
		authedMux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestNewAdminMuxRoutes(t *testing.T) {
	reloaded := make(chan string, 1)
	trigger := bootstrap.NewReloadTrigger(t.Context(), func(src string) {
		reloaded <- src
	})
	mux := NewAdminMux(trigger)

	tests := []struct {
		name       string
		method     string
		path       string
		remoteAddr string
		wantStatus int
	}{
		{
			name:       "health",
			method:     http.MethodGet,
			path:       "/health",
			remoteAddr: "198.51.100.5:12345",
			wantStatus: http.StatusOK,
		},
		{
			name:       "healthz",
			method:     http.MethodGet,
			path:       "/healthz",
			remoteAddr: "198.51.100.5:12345",
			wantStatus: http.StatusOK,
		},
		{
			name:       "metrics",
			method:     http.MethodGet,
			path:       "/metrics",
			remoteAddr: "198.51.100.5:12345",
			wantStatus: http.StatusOK,
		},
		{
			name:       "reload rejected from non-loopback",
			method:     http.MethodPost,
			path:       "/-/reload",
			remoteAddr: "198.51.100.5:12345",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "reload accepted from loopback",
			method:     http.MethodPost,
			path:       "/-/reload",
			remoteAddr: "127.0.0.1:12345",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			req.RemoteAddr = tc.remoteAddr
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}

	select {
	case src := <-reloaded:
		assert.Equal(t, "git-sync webhook", src)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected reload trigger to fire")
	}
}

func TestRunGracefulShutdown(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	appCfg := config.NewFromData(&config.ConfigData{
		GitHubPAT: "ghp_testtoken1234567890",
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, ServerConfig{}, appCfg, proxyLn, adminLn)
	}()

	// Verify admin /healthz is serving.
	require.Eventually(t, func() bool {
		resp, getErr := http.Get("http://" + adminLn.Addr().String() + "/healthz")
		if getErr != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 2*time.Second, 20*time.Millisecond)

	// Verify proxy /internal/guard/redact scrubs the token registered on startup.
	resp, err := http.Post(
		"http://"+proxyLn.Addr().String()+RedactPath,
		"application/json",
		strings.NewReader(`{"text":"pat=ghp_testtoken1234567890"}`),
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	var out redactResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Equal(t, "pat=[REDACTED]", out.Text)

	cancel()
	select {
	case runErr := <-errCh:
		assert.NoError(t, runErr)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "Run did not shut down cleanly")
	}
}

func TestRunListenPaths(t *testing.T) {
	appCfg := config.NewFromData(&config.ConfigData{})

	t.Run("binds ephemeral ports when listeners are nil", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := Run(ctx, ServerConfig{ProxyPort: "0", AdminPort: "0"}, appCfg, nil, nil)
		assert.NoError(t, err)
	})

	t.Run("returns error on invalid proxy port", func(t *testing.T) {
		err := Run(context.Background(), ServerConfig{ProxyPort: "invalid-port", AdminPort: "0"}, appCfg, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen proxy")
	})

	t.Run("returns error on invalid admin port", func(t *testing.T) {
		err := Run(context.Background(), ServerConfig{ProxyPort: "0", AdminPort: "invalid-port"}, appCfg, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen admin")
	})
}

func TestMainFlow(t *testing.T) {
	origNewConfig := newConfigFn
	origRun := runFn
	origInitTracing := initTracingFn
	origExit := exitFn
	t.Cleanup(func() {
		newConfigFn = origNewConfig
		runFn = origRun
		initTracingFn = origInitTracing
		exitFn = origExit
	})

	t.Run("config error calls exitFn", func(t *testing.T) {
		var exited bool
		newConfigFn = func() (*config.Config, error) { return nil, errors.New("bad cfg") }
		exitFn = func(string, ...any) { exited = true }
		main()
		assert.True(t, exited)
	})

	t.Run("run error calls exitFn", func(t *testing.T) {
		var exited bool
		newConfigFn = func() (*config.Config, error) { return config.NewFromData(&config.ConfigData{}), nil }
		initTracingFn = func(context.Context, string, string) (tracing.Config, func()) { return tracing.Config{}, func() {} }
		runFn = func(context.Context, ServerConfig, *config.Config, net.Listener, net.Listener) error {
			return errors.New("serve fail")
		}
		exitFn = func(string, ...any) { exited = true }
		main()
		assert.True(t, exited)
	})
}
