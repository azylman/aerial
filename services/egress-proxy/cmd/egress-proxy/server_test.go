package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/egress-proxy/internal/oauthbroker"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/egressscan"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
)

func TestLoadServerConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		env     map[string]string
		wantCfg ServerConfig
	}{
		{
			name:    "defaults when unset",
			env:     map[string]string{},
			wantCfg: ServerConfig{ProxyPort: "4029", AdminPort: "4031", OAuthPort: "4032"},
		},
		{
			name: "custom ports and oauth settings trimmed",
			env: map[string]string{
				"PROXY_PORT":        " 14029 ",
				"ADMIN_PORT":        " 14031 ",
				"OAUTH_PORT":        " 14032 ",
				"OAUTH_CONFIG_PATH": " /share/aerial-config/services/egress-proxy/oauth.yaml ",
				"POSTGRES_URL":      " postgres://egress_proxy@postgres-19-rw:5432/aerial ",
				"ERI_URL":           " http://eri.aerial ",
			},
			wantCfg: ServerConfig{
				ProxyPort:       "14029",
				AdminPort:       "14031",
				OAuthPort:       "14032",
				OAuthConfigPath: "/share/aerial-config/services/egress-proxy/oauth.yaml",
				PostgresURL:     "postgres://egress_proxy@postgres-19-rw:5432/aerial",
				EriURL:          "http://eri.aerial",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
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
	mux := newProxyMuxWithOAuth(appCfg, nil, nil, nil)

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
			name:       "github fork mounted (503 without PAT)",
			method:     http.MethodPost,
			path:       githubproxy.ForkPath,
			body:       `{"owner":"upstream-org","repo":"target-repo"}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "github fork rejects non-POST (405)",
			method:     http.MethodGet,
			path:       githubproxy.ForkPath,
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "github fork pr mounted (503 without PAT)",
			method:     http.MethodPost,
			path:       githubproxy.ForkPRPath,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"Body"}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "github fork pr rejects non-POST (405)",
			method:     http.MethodGet,
			path:       githubproxy.ForkPRPath,
			wantStatus: http.StatusMethodNotAllowed,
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

		authedMux := newProxyMuxWithOAuth(config.NewFromData(&config.ConfigData{GitHubPAT: "ghp_proxy_test"}), nil, nil, nil)
		req := httptest.NewRequest(http.MethodPost, githubproxy.MCPPrefix, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		rec := httptest.NewRecorder()
		authedMux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("oauth mcp mounted when broker enabled", func(t *testing.T) {
		holder, err := oauthbroker.NewConfigHolder(&oauthbroker.Config{
			Providers: map[string]oauthbroker.ProviderConfig{
				"cloudflare": {
					UpstreamURL:    "https://mcp.cloudflare.example/sse",
					AuthType:       oauthbroker.AuthTypeStatic,
					StaticTokenEnv: "CF_TOKEN",
				},
			},
		})
		require.NoError(t, err)
		broker, err := oauthbroker.NewBroker(holder, nil, oauthbroker.WithGetenv(func(string) string { return "" }))
		require.NoError(t, err)

		brokerMux := newProxyMuxWithOAuth(config.NewFromData(&config.ConfigData{}), nil, newReloadableOAuth(broker, nil, false, nil, nil), nil)
		req := httptest.NewRequest(http.MethodPost, oauthbroker.ProxyPrefix+"unknown", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		brokerMux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)
		assert.Contains(t, rec.Body.String(), "unknown provider")
	})
}

func TestNewOAuthMuxIsolation(t *testing.T) {
	t.Parallel()

	t.Run("nil broker returns empty providers on status and 404 elsewhere", func(t *testing.T) {
		t.Parallel()
		mux := newOAuthMuxWithState(newReloadableOAuth(nil, nil, false, nil, nil))

		req := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"providers":[]}`, rec.Body.String())

		startReq := httptest.NewRequest(http.MethodGet, "/oauth/x/start", http.NoBody)
		startRec := httptest.NewRecorder()
		mux.ServeHTTP(startRec, startReq)
		assert.Equal(t, http.StatusNotFound, startRec.Code)
	})

	t.Run("init error returns 503 on status and 404 elsewhere", func(t *testing.T) {
		t.Parallel()
		mux := newOAuthMuxWithState(newReloadableOAuth(nil, nil, false, nil, errors.New("bad oauth config")))

		req := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.JSONEq(t, `{"error":"oauth broker initialization failed"}`, rec.Body.String())

		startReq := httptest.NewRequest(http.MethodGet, "/oauth/x/start", http.NoBody)
		startRec := httptest.NewRecorder()
		mux.ServeHTTP(startRec, startReq)
		assert.Equal(t, http.StatusNotFound, startRec.Code)
	})

	t.Run("serves oauth routes only and blocks proxy and admin paths", func(t *testing.T) {
		t.Parallel()
		holder, err := oauthbroker.NewConfigHolder(&oauthbroker.Config{
			Providers: map[string]oauthbroker.ProviderConfig{
				"cloudflare": {
					UpstreamURL:    "https://mcp.cloudflare.example/sse",
					AuthType:       oauthbroker.AuthTypeStatic,
					StaticTokenEnv: "CF_TOKEN",
				},
			},
		})
		require.NoError(t, err)
		broker, err := oauthbroker.NewBroker(holder, nil, oauthbroker.WithGetenv(func(k string) string {
			if k == "CF_TOKEN" {
				return "cf-static-token-value"
			}
			return ""
		}))
		require.NoError(t, err)

		mux := newOAuthMuxWithState(newReloadableOAuth(broker, nil, false, nil, nil))

		statusReq := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
		statusRec := httptest.NewRecorder()
		mux.ServeHTTP(statusRec, statusReq)
		assert.Equal(t, http.StatusOK, statusRec.Code)
		assert.Contains(t, statusRec.Body.String(), "cloudflare")

		for _, blocked := range []string{RedactPath, "/healthz", "/metrics", githubproxy.MCPPrefix, oauthbroker.ProxyPrefix + "cloudflare"} {
			req := httptest.NewRequest(http.MethodGet, blocked, http.NoBody)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusNotFound, rec.Code, "path %s must not be exposed on oauth mux", blocked)
		}
	})
}

func TestNewOAuthMux_ServesAssetsWhenBrokerNil(t *testing.T) {
	assetsDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "oauth.css"), []byte(":root{--ae-canvas:#181825}"), 0o600))
	t.Setenv("OAUTH_ASSETS_DIR", assetsDir)

	mux := newOAuthMuxWithState(newReloadableOAuth(nil, nil, false, nil, nil))
	req := httptest.NewRequest(http.MethodGet, "/oauth/assets/oauth.css", http.NoBody)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, ":root{--ae-canvas:#181825}", rec.Body.String())
}

func TestInitOAuthBroker(t *testing.T) {
	t.Run("unset path disables broker", func(t *testing.T) {
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{}, func(string) string { return "" })
		require.NoError(t, err)
		defer cleanup()
		assert.Nil(t, broker)
		assert.Nil(t, holder)
		assert.False(t, hasStore)
	})

	t.Run("missing file disables broker cleanly", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing-oauth.yaml")
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{OAuthConfigPath: missing}, func(string) string { return "" })
		require.NoError(t, err)
		defer cleanup()
		assert.Nil(t, broker)
		assert.Nil(t, holder)
		assert.False(t, hasStore)
	})

	t.Run("invalid yaml returns error", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "oauth.yaml")
		require.NoError(t, os.WriteFile(badPath, []byte("providers:\n  bad:\n    auth_type: bogus\n"), 0o600))
		_, _, _, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{OAuthConfigPath: badPath}, func(string) string { return "" })
		defer cleanup()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "load oauth config")
	})

	t.Run("static-only config succeeds without postgres or encryption key", func(t *testing.T) {
		sanitizer.ResetSensitiveTokensForTest()
		t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

		cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
		yamlBody := "providers:\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/sse\n    auth_type: static\n    static_token_env: CF_STATIC_TOKEN\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		getenv := func(k string) string {
			if k == "CF_STATIC_TOKEN" {
				return "cf_secret_static_token_12345"
			}
			return ""
		}
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{
			OAuthConfigPath: cfgPath,
			EriURL:          "http://eri.aerial",
		}, getenv)
		require.NoError(t, err)
		defer cleanup()
		require.NotNil(t, broker)
		require.NotNil(t, holder)
		assert.False(t, hasStore)
		assert.Equal(t, "http://eri.aerial/discord/message", holder.Current().AlertURL)
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("cf_secret_static_token_12345"))
	})

	t.Run("oauth2 config initializes store and registers client secret", func(t *testing.T) {
		sanitizer.ResetSensitiveTokensForTest()
		t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

		cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
		yamlBody := "callback_base_url: https://oauth.aerial.local\nalert_url: https://custom.alert/hook\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		getenv := func(k string) string {
			switch k {
			case oauthbroker.EncryptionKeyEnv:
				return strings.Repeat("a", 64)
			case "X_CLIENT_SECRET":
				return "x_oauth_client_secret_999"
			default:
				return ""
			}
		}
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{
			OAuthConfigPath: cfgPath,
			PostgresURL:     "postgres://egress_proxy@127.0.0.1:5432/aerial",
			EriURL:          "http://eri.aerial",
		}, getenv)
		require.NoError(t, err)
		defer cleanup()
		require.NotNil(t, broker)
		require.NotNil(t, holder)
		assert.True(t, hasStore)
		assert.Equal(t, "https://custom.alert/hook", holder.Current().AlertURL)
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("x_oauth_client_secret_999"))
	})
}

func TestInitOAuthBroker_DegradedFallback(t *testing.T) {
	t.Run("oauth2 config without postgres url degrades oauth2 and keeps static active", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
		yamlBody := "callback_base_url: https://oauth.aerial.local\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/mcp\n    auth_type: static\n    static_token_env: CF_STATIC_TOKEN\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		getenv := func(k string) string {
			if k == "CF_STATIC_TOKEN" {
				return "cf-static-token"
			}
			return ""
		}
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{OAuthConfigPath: cfgPath}, getenv)
		defer cleanup()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "POSTGRES_URL")
		require.NotNil(t, broker)
		require.NotNil(t, holder)
		assert.False(t, hasStore)
		tok, tokErr := broker.GetAccessToken(t.Context(), "cloudflare", "")
		require.NoError(t, tokErr)
		assert.Equal(t, "cf-static-token", tok)
		_, oauthErr := broker.GetAccessToken(t.Context(), "x", "")
		assert.ErrorIs(t, oauthErr, oauthbroker.ErrStoreUnavailable)
	})

	t.Run("mixed config without encryption key keeps static providers active and degrades oauth2 to 503", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
		yamlBody := "callback_base_url: https://oauth.aerial.local\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/mcp\n    auth_type: static\n    static_token_env: CF_STATIC_TOKEN\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		getenv := func(k string) string {
			if k == "CF_STATIC_TOKEN" {
				return "cf-live-static"
			}
			return ""
		}
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{
			OAuthConfigPath: cfgPath,
			PostgresURL:     "postgres://egress_proxy@localhost:5432/aerial",
		}, getenv)
		defer cleanup()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "init oauth token cipher")
		require.NotNil(t, broker)
		require.NotNil(t, holder)
		assert.False(t, hasStore)

		tok, tokErr := broker.GetAccessToken(t.Context(), "cloudflare", "")
		require.NoError(t, tokErr)
		assert.Equal(t, "cf-live-static", tok)

		proxyMux := newProxyMuxWithOAuth(config.NewFromData(&config.ConfigData{}), getenv, newReloadableOAuth(broker, nil, false, nil, nil), nil)
		oauthRec := httptest.NewRecorder()
		proxyMux.ServeHTTP(oauthRec, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x/", strings.NewReader(`{}`)))
		assert.Equal(t, http.StatusServiceUnavailable, oauthRec.Code)

		oauthMux := newOAuthMuxWithState(newReloadableOAuth(broker, nil, false, nil, err))
		statusRec := httptest.NewRecorder()
		oauthMux.ServeHTTP(statusRec, httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody))
		assert.Equal(t, http.StatusOK, statusRec.Code)
		assert.Contains(t, statusRec.Body.String(), `"status":"configured"`)
		assert.Contains(t, statusRec.Body.String(), `"status":"store_unavailable"`)
	})

	t.Run("oauth2 config with invalid postgres url degrades oauth2 cleanly", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
		yamlBody := "callback_base_url: https://oauth.aerial.local\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlBody), 0o600))

		getenv := func(k string) string {
			if k == oauthbroker.EncryptionKeyEnv {
				return strings.Repeat("a", 64)
			}
			return ""
		}
		broker, holder, hasStore, cleanup, err := initOAuthBroker(t.Context(), ServerConfig{
			OAuthConfigPath: cfgPath,
			PostgresURL:     "://bad-url",
		}, getenv)
		defer cleanup()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "connect postgres")
		require.NotNil(t, broker)
		require.NotNil(t, holder)
		assert.False(t, hasStore)
	})
}

func TestMakeReloadFunc(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	cfgPath := filepath.Join(t.TempDir(), "oauth.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("providers:\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/sse\n    auth_type: static\n    static_token_env: CF_RELOAD_TOKEN\n"), 0o600))

	holder, err := oauthbroker.NewConfigHolder(&oauthbroker.Config{Providers: map[string]oauthbroker.ProviderConfig{}})
	require.NoError(t, err)

	getenv := func(k string) string {
		if k == "CF_RELOAD_TOKEN" {
			return "cf_reloaded_secret_token_555"
		}
		return ""
	}
	appCfg := config.NewFromData(&config.ConfigData{})
	tokenSrc := newReloadableTokenSource(appCfg, getenv, nil)
	oauthState := newReloadableOAuth(nil, holder, false, nil, nil)
	t.Cleanup(oauthState.Close)
	reloadFn := makeReloadFunc(t.Context(), appCfg, oauthState, ServerConfig{
		OAuthConfigPath: cfgPath,
		EriURL:          "http://eri.aerial",
	}, getenv, tokenSrc)

	reloadFn("test-valid")
	assert.Equal(t, "http://eri.aerial/discord/message", holder.Current().AlertURL)
	assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("cf_reloaded_secret_token_555"))

	require.NoError(t, os.WriteFile(cfgPath, []byte("providers:\n  bad:\n    auth_type: bogus\n"), 0o600))
	reloadFn("test-invalid")
	assert.Contains(t, holder.Current().Providers, "cloudflare")

	// Reloading a mixed config when store was not initialized at boot keeps static updates live while OAuth2 stays degraded.
	require.NoError(t, os.WriteFile(cfgPath, []byte("callback_base_url: https://oauth.aerial.local\nproviders:\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/sse\n    auth_type: static\n    static_token_env: CF_RELOAD_TOKEN\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n"), 0o600))
	reloadFn("test-oauth2-without-store")
	assert.Contains(t, holder.Current().Providers, "cloudflare")
	assert.Contains(t, holder.Current().Providers, "x")

	reloadOAuthConfig(t.Context(), "test-empty-path", nil, ServerConfig{}, nil)
	lateState := newReloadableOAuth(nil, nil, false, nil, nil)
	t.Cleanup(lateState.Close)
	reloadOAuthConfig(t.Context(), "test-file-still-missing", lateState, ServerConfig{OAuthConfigPath: filepath.Join(t.TempDir(), "missing.yaml")}, getenv)
	assert.Nil(t, lateState.holder)

	// Nil proxy handler returns 404 before broker is enabled.
	nilProxyRec := httptest.NewRecorder()
	lateState.ProxyHandler().ServeHTTP(nilProxyRec, httptest.NewRequest(http.MethodPost, oauthbroker.ProxyPrefix+"x/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, nilProxyRec.Code)

	// Malformed file appearing after boot records initErr and keeps broker nil.
	badLatePath := filepath.Join(t.TempDir(), "bad-oauth.yaml")
	require.NoError(t, os.WriteFile(badLatePath, []byte("providers:\n  bad:\n    auth_type: bogus\n"), 0o600))
	reloadOAuthConfig(t.Context(), "test-bad-file-appeared", lateState, ServerConfig{OAuthConfigPath: badLatePath}, getenv)
	assert.Nil(t, lateState.broker)
	assert.Error(t, lateState.initErr)

	reloadOAuthConfig(t.Context(), "test-file-appeared-after-boot", lateState, ServerConfig{OAuthConfigPath: cfgPath}, getenv)
	assert.NotNil(t, lateState.holder)

	// Lazily initialize the OAuth2 store when PostgresURL and encryption key are available on reload.
	envWithKey := func(k string) string {
		if k == oauthbroker.EncryptionKeyEnv {
			return strings.Repeat("c", 64)
		}
		return getenv(k)
	}
	reloadOAuthConfig(t.Context(), "test-lazy-store-init", oauthState, ServerConfig{
		OAuthConfigPath: cfgPath,
		PostgresURL:     "postgres://egress_proxy@127.0.0.1:5432/aerial",
		EriURL:          "http://eri.aerial",
	}, envWithKey)
	assert.True(t, oauthState.hasStore)
	assert.NotNil(t, oauthState.broker)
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
	oauthLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	oauthPath := filepath.Join(t.TempDir(), "oauth.yaml")
	require.NoError(t, os.WriteFile(oauthPath, []byte("providers:\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/sse\n    auth_type: static\n    static_token_env: CF_TEST_TOKEN\n"), 0o600))
	t.Setenv("CF_TEST_TOKEN", "cf_static_test_token_98765")

	appCfg := config.NewFromData(&config.ConfigData{
		GitHubPAT: "ghp_testtoken1234567890",
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, ServerConfig{OAuthConfigPath: oauthPath, EriURL: "http://eri.aerial"}, appCfg, proxyLn, adminLn, oauthLn)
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

	// Verify oauth /oauth/status is serving on dedicated oauth listener.
	oauthResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
	require.NoError(t, err)
	defer oauthResp.Body.Close()
	assert.Equal(t, http.StatusOK, oauthResp.StatusCode)

	// Verify proxy /internal/guard/redact scrubs the token registered on startup.
	resp, err := http.Post(
		"http://"+proxyLn.Addr().String()+RedactPath,
		"application/json",
		strings.NewReader(`{"text":"pat=ghp_testtoken1234567890 cf=cf_static_test_token_98765"}`),
	)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	var out redactResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	assert.Equal(t, "pat=[REDACTED] cf=[REDACTED]", out.Text)

	// Rewrite oauth.yaml with a second static provider and verify /-/reload publishes it to /oauth/status.
	updatedYAML := "providers:\n  cloudflare:\n    upstream_url: https://mcp.cloudflare.example/sse\n    auth_type: static\n    static_token_env: CF_TEST_TOKEN\n  ubereats:\n    upstream_url: https://mcp.ubereats.example/mcp\n    auth_type: static\n    static_token_env: CF_TEST_TOKEN\n"
	require.NoError(t, os.WriteFile(oauthPath, []byte(updatedYAML), 0o600))

	reloadResp, err := http.Post("http://"+adminLn.Addr().String()+"/-/reload", "application/json", http.NoBody)
	require.NoError(t, err)
	_ = reloadResp.Body.Close()
	assert.Equal(t, http.StatusOK, reloadResp.StatusCode)

	require.Eventually(t, func() bool {
		statusResp, getErr := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
		if getErr != nil {
			return false
		}
		defer statusResp.Body.Close()
		body, readErr := io.ReadAll(statusResp.Body)
		return readErr == nil && strings.Contains(string(body), "ubereats")
	}, 2*time.Second, 20*time.Millisecond)

	cancel()
	select {
	case runErr := <-errCh:
		assert.NoError(t, runErr)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "Run did not shut down cleanly")
	}
}

func TestRun_HotEnableOAuthOnReload(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	oauthLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	oauthPath := filepath.Join(t.TempDir(), "oauth.yaml")
	t.Setenv("X_CLIENT_ID", "x-client-id-hot-reload")
	t.Setenv("X_CLIENT_SECRET", "x-client-secret-hot-reload")
	t.Setenv(oauthbroker.EncryptionKeyEnv, strings.Repeat("b", 64))

	appCfg := config.NewFromData(&config.ConfigData{})
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, ServerConfig{
			OAuthConfigPath: oauthPath,
			PostgresURL:     "postgres://egress_proxy@127.0.0.1:5432/aerial",
			EriURL:          "http://eri.aerial",
		}, appCfg, proxyLn, adminLn, oauthLn)
	}()

	require.Eventually(t, func() bool {
		resp, getErr := http.Get("http://" + adminLn.Addr().String() + "/healthz")
		if getErr != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 2*time.Second, 20*time.Millisecond)

	// Before oauth.yaml exists, /oauth/status returns 200 with empty providers and /oauth/x/start returns 404.
	statusResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
	require.NoError(t, err)
	statusBody, err := io.ReadAll(statusResp.Body)
	_ = statusResp.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, statusResp.StatusCode)
	assert.JSONEq(t, `{"providers":[]}`, string(statusBody))

	startBeforeResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/x/start")
	require.NoError(t, err)
	_ = startBeforeResp.Body.Close()
	assert.Equal(t, http.StatusNotFound, startBeforeResp.StatusCode)

	// Write a valid oauth.yaml and trigger POST /-/reload to hot-enable the OAuth broker.
	oauthYAML := "callback_base_url: https://oauth.aerial.local\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n"
	require.NoError(t, os.WriteFile(oauthPath, []byte(oauthYAML), 0o600))

	reloadResp, err := http.Post("http://"+adminLn.Addr().String()+"/-/reload", "application/json", http.NoBody)
	require.NoError(t, err)
	_ = reloadResp.Body.Close()
	assert.Equal(t, http.StatusOK, reloadResp.StatusCode)

	require.Eventually(t, func() bool {
		resp, getErr := http.Get("http://" + oauthLn.Addr().String() + "/oauth/x/start")
		if getErr != nil {
			return false
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(resp.Body)
		return readErr == nil && resp.StatusCode == http.StatusOK && strings.Contains(string(body), "Connect X")
	}, 2*time.Second, 20*time.Millisecond)

	startAfterResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/x/start")
	require.NoError(t, err)
	startAfterBody, err := io.ReadAll(startAfterResp.Body)
	_ = startAfterResp.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, startAfterResp.StatusCode)
	assert.Contains(t, string(startAfterBody), `"action_path":"/oauth/x/start"`)

	cancel()
	select {
	case runErr := <-errCh:
		assert.NoError(t, runErr)
	case <-time.After(3 * time.Second):
		require.FailNow(t, "Run did not shut down cleanly")
	}
}

func TestRun_HotEnableOAuthStatusOnReload(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	adminLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	oauthLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	oauthPath := filepath.Join(t.TempDir(), "oauth.yaml")
	appCfg := config.NewFromData(&config.ConfigData{})
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, ServerConfig{
			OAuthConfigPath: oauthPath,
			EriURL:          "http://eri.aerial",
		}, appCfg, proxyLn, adminLn, oauthLn)
	}()

	require.Eventually(t, func() bool {
		resp, getErr := http.Get("http://" + adminLn.Addr().String() + "/healthz")
		if getErr != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 2*time.Second, 20*time.Millisecond)

	statusBeforeResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
	require.NoError(t, err)
	statusBeforeBody, err := io.ReadAll(statusBeforeResp.Body)
	_ = statusBeforeResp.Body.Close()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, statusBeforeResp.StatusCode)
	assert.JSONEq(t, `{"providers":[]}`, string(statusBeforeBody))

	oauthYAML := "callback_base_url: https://oauth.aerial.local\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n"
	require.NoError(t, os.WriteFile(oauthPath, []byte(oauthYAML), 0o600))

	reloadResp, err := http.Post("http://"+adminLn.Addr().String()+"/-/reload", "application/json", http.NoBody)
	require.NoError(t, err)
	_ = reloadResp.Body.Close()
	assert.Equal(t, http.StatusOK, reloadResp.StatusCode)

	require.Eventually(t, func() bool {
		resp, getErr := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
		if getErr != nil {
			return false
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(resp.Body)
		return readErr == nil && resp.StatusCode == http.StatusOK && strings.Contains(string(body), `"provider":"x"`)
	}, 2*time.Second, 20*time.Millisecond)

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
		err := Run(ctx, ServerConfig{ProxyPort: "0", AdminPort: "0", OAuthPort: "0"}, appCfg, nil, nil, nil)
		assert.NoError(t, err)
	})

	t.Run("defaults oauth port when unset", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := Run(ctx, ServerConfig{ProxyPort: "0", AdminPort: "0"}, appCfg, nil, nil, nil)
		assert.NoError(t, err)
	})

	t.Run("returns error on invalid proxy port", func(t *testing.T) {
		err := Run(context.Background(), ServerConfig{ProxyPort: "invalid-port", AdminPort: "0", OAuthPort: "0"}, appCfg, nil, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen proxy")
	})

	t.Run("returns error on invalid admin port", func(t *testing.T) {
		err := Run(context.Background(), ServerConfig{ProxyPort: "0", AdminPort: "invalid-port", OAuthPort: "0"}, appCfg, nil, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen admin")
	})

	t.Run("returns error on invalid oauth port", func(t *testing.T) {
		err := Run(context.Background(), ServerConfig{ProxyPort: "0", AdminPort: "0", OAuthPort: "invalid-port"}, appCfg, nil, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "listen oauth")
	})

	t.Run("starts cleanly with oauth disabled on malformed oauth config", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "oauth.yaml")
		require.NoError(t, os.WriteFile(badPath, []byte("providers:\n  bad:\n    auth_type: bogus\n"), 0o600))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := Run(ctx, ServerConfig{ProxyPort: "0", AdminPort: "0", OAuthPort: "0", OAuthConfigPath: badPath}, appCfg, nil, nil, nil)
		assert.NoError(t, err)
	})

	t.Run("serves 503 on oauth status and keeps admin active on malformed oauth config", func(t *testing.T) {
		badPath := filepath.Join(t.TempDir(), "oauth.yaml")
		require.NoError(t, os.WriteFile(badPath, []byte("providers:\n  bad:\n    auth_type: bogus\n"), 0o600))

		proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		adminLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		oauthLn, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- Run(ctx, ServerConfig{OAuthConfigPath: badPath}, appCfg, proxyLn, adminLn, oauthLn)
		}()

		require.Eventually(t, func() bool {
			resp, getErr := http.Get("http://" + adminLn.Addr().String() + "/healthz")
			if getErr != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}, 2*time.Second, 20*time.Millisecond)

		statusResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/status")
		require.NoError(t, err)
		defer statusResp.Body.Close()
		assert.Equal(t, http.StatusServiceUnavailable, statusResp.StatusCode)
		statusBody, err := io.ReadAll(statusResp.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"error":"oauth broker initialization failed"}`, string(statusBody))

		startResp, err := http.Get("http://" + oauthLn.Addr().String() + "/oauth/x/start")
		require.NoError(t, err)
		defer startResp.Body.Close()
		assert.Equal(t, http.StatusNotFound, startResp.StatusCode)

		cancel()
		select {
		case runErr := <-errCh:
			assert.NoError(t, runErr)
		case <-time.After(3 * time.Second):
			require.FailNow(t, "Run did not shut down cleanly")
		}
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
		runFn = func(context.Context, ServerConfig, *config.Config, net.Listener, net.Listener, net.Listener) error {
			return errors.New("serve fail")
		}
		exitFn = func(string, ...any) { exited = true }
		main()
		assert.True(t, exited)
	})
}

func generateTestRSAPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func TestReloadableTokenSource(t *testing.T) {
	t.Parallel()
	keyPEM := generateTestRSAPEM(t)

	var mintCount atomic.Int32
	mintSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/app/installations/99/access_tokens", r.URL.Path)
		n := mintCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, err := fmt.Fprintf(w, `{"token":"ghs_minted_app_token_%d","expires_at":"2099-01-01T00:00:00Z"}`, n)
		assert.NoError(t, err)
	}))
	t.Cleanup(mintSrv.Close)

	getenv := func(k string) string {
		switch k {
		case "GITHUB_APP_PRIVATE_KEY":
			return keyPEM
		case "GITHUB_API_URL":
			return mintSrv.URL
		default:
			return ""
		}
	}

	// Start with only PAT configured (Phase 1 before App IDs are added to config.yaml).
	appCfg := config.NewFromData(&config.ConfigData{
		GitHubPAT: "ghp_fallback_pat",
	})
	src := newReloadableTokenSource(appCfg, getenv, mintSrv.Client())

	tok, source, err := src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghp_fallback_pat", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// Hot-reload adds App IDs; Reload rebuilds the underlying TokenSource and switches to App.
	appCfg.Update(&config.ConfigData{
		GitHubPAT:               "ghp_fallback_pat",
		GitHubAppID:             "42",
		GitHubAppInstallationID: "99",
		GitHubCredential:        githubauth.SourceApp,
	})
	src.Reload(appCfg, getenv)

	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_minted_app_token_1", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Equal(t, int32(1), mintCount.Load())

	// Toggle github_credential to pat without rebuilding.
	appCfg.Update(&config.ConfigData{
		GitHubPAT:               "ghp_fallback_pat",
		GitHubAppID:             "42",
		GitHubAppInstallationID: "99",
		GitHubCredential:        githubauth.SourcePAT,
	})
	src.Reload(appCfg, getenv)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghp_fallback_pat", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// Toggle back to app, invalidate cached token, and confirm a fresh token is minted.
	appCfg.Update(&config.ConfigData{
		GitHubPAT:               "ghp_fallback_pat",
		GitHubAppID:             "42",
		GitHubAppInstallationID: "99",
		GitHubCredential:        githubauth.SourceApp,
	})
	src.Invalidate("ghs_minted_app_token_1")
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_minted_app_token_2", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Equal(t, int32(2), mintCount.Load())

	// Unchanged Reload preserves the cached token without re-minting.
	src.Reload(appCfg, getenv)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_minted_app_token_2", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Equal(t, int32(2), mintCount.Load())

	// Private key supplied only through ConfigData.GitHubAppPrivateKey mints an App token.
	cfgKeyOnly := config.NewFromData(&config.ConfigData{
		GitHubAppID:             "42",
		GitHubAppInstallationID: "99",
		GitHubAppPrivateKey:     keyPEM,
	})
	envURLOnly := func(k string) string {
		if k == "GITHUB_API_URL" {
			return mintSrv.URL
		}
		return ""
	}
	srcFromCfg := newReloadableTokenSource(cfgKeyOnly, envURLOnly, mintSrv.Client())
	tok, source, err = srcFromCfg.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_minted_app_token_3", tok)
	assert.Equal(t, githubauth.SourceApp, source)
}
