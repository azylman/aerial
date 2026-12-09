package guard_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func TestMiddleware_SafeMethodsHostValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		host       string
		wantStatus int
	}{
		{name: "localhost", method: http.MethodGet, host: "localhost:8090", wantStatus: http.StatusOK},
		{name: "loopback ipv4", method: http.MethodGet, host: "127.0.0.1:8090", wantStatus: http.StatusOK},
		{name: "loopback ipv6", method: http.MethodGet, host: "[::1]:8090", wantStatus: http.StatusOK},
		{name: "loopback ipv6 no port", method: http.MethodGet, host: "[::1]", wantStatus: http.StatusOK},
		{name: "lan domain", method: http.MethodGet, host: "aerial.lan", wantStatus: http.StatusOK},
		{name: "local domain", method: http.MethodHead, host: "setup.local:8090", wantStatus: http.StatusOK},
		{name: "tailscale domain", method: http.MethodOptions, host: "node.tail1234.ts.net", wantStatus: http.StatusOK},
		{name: "aerial cluster domain", method: http.MethodGet, host: "setup-wizard.aerial:8090", wantStatus: http.StatusOK},
		{name: "private rfc1918 ip", method: http.MethodGet, host: "10." + "0.0.1:8090", wantStatus: http.StatusOK},
		{name: "tailscale cgnat ip", method: http.MethodGet, host: "100.64.12.34:8090", wantStatus: http.StatusOK},
		{name: "dns rebinding public domain", method: http.MethodGet, host: "evil.example.com", wantStatus: http.StatusForbidden},
		{name: "public ip rejected", method: http.MethodGet, host: "8.8.8.8:8090", wantStatus: http.StatusForbidden},
		{name: "empty host rejected", method: http.MethodGet, host: "", wantStatus: http.StatusForbidden},
		{name: "bare ipv6 rejected", method: http.MethodGet, host: "::1", wantStatus: http.StatusForbidden},
		{name: "malformed bracket host", method: http.MethodGet, host: "[::1", wantStatus: http.StatusForbidden},
		{name: "malformed ipv6 split", method: http.MethodGet, host: "[::1]:bad:port", wantStatus: http.StatusForbidden},
	}

	handler := guard.Middleware(okHandler())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, "http://placeholder/setup", http.NoBody)
			req.Host = tc.host
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestMiddleware_MutationsCSRFAndOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		method       string
		host         string
		origin       string
		setupHeader  string
		secFetchSite string
		wantStatus   int
	}{
		{
			name:         "valid post same origin",
			method:       http.MethodPost,
			host:         "aerial.lan",
			origin:       "https://aerial.lan",
			setupHeader:  "1",
			secFetchSite: "same-origin",
			wantStatus:   http.StatusOK,
		},
		{
			name:        "valid put with port",
			method:      http.MethodPut,
			host:        "localhost:8090",
			origin:      "http://localhost:8090",
			setupHeader: "1",
			wantStatus:  http.StatusOK,
		},
		{
			name:        "valid delete default https port",
			method:      http.MethodDelete,
			host:        "aerial.lan:443",
			origin:      "https://aerial.lan",
			setupHeader: "1",
			wantStatus:  http.StatusOK,
		},
		{
			name:        "missing setup header",
			method:      http.MethodPost,
			host:        "aerial.lan",
			origin:      "https://aerial.lan",
			setupHeader: "",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "wrong setup header",
			method:      http.MethodPatch,
			host:        "aerial.lan",
			origin:      "https://aerial.lan",
			setupHeader: "true",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:         "cross-site sec-fetch-site",
			method:       http.MethodPost,
			host:         "aerial.lan",
			origin:       "https://aerial.lan",
			setupHeader:  "1",
			secFetchSite: "cross-site",
			wantStatus:   http.StatusForbidden,
		},
		{
			name:        "missing origin on post",
			method:      http.MethodPost,
			host:        "aerial.lan",
			origin:      "",
			setupHeader: "1",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "mismatched origin host",
			method:      http.MethodPost,
			host:        "aerial.lan",
			origin:      "https://evil.example.com",
			setupHeader: "1",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "mismatched origin port",
			method:      http.MethodPost,
			host:        "localhost:8090",
			origin:      "http://localhost:9999",
			setupHeader: "1",
			wantStatus:  http.StatusForbidden,
		},
		{
			name:        "non-http origin scheme",
			method:      http.MethodPost,
			host:        "localhost:8090",
			origin:      "javascript://localhost:8090",
			setupHeader: "1",
			wantStatus:  http.StatusForbidden,
		},
	}

	handler := guard.Middleware(okHandler())
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, "http://placeholder/setup/api", http.NoBody)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.setupHeader != "" {
				req.Header.Set(guard.SetupHeader, tc.setupHeader)
			}
			if tc.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestNewMiddleware_CustomAllowedHost(t *testing.T) {
	t.Parallel()

	handler := guard.NewMiddleware(guard.Options{
		AllowedHosts: []string{"setup.home.arpa."},
	})(okHandler())

	req := httptest.NewRequest(http.MethodPost, "http://placeholder/setup/api", http.NoBody)
	req.Host = "setup.home.arpa"
	req.Header.Set("Origin", "http://setup.home.arpa")
	req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestSanitizeResponse(t *testing.T) {
	t.Parallel()

	assert.Nil(t, guard.SanitizeResponse(nil))

	input := map[string]any{
		"status":        "ok",
		"client_id":     "cid-123",
		"client_secret": "super-secret",
		"pem":           "pem-fixture-value",
		"nested": map[string]any{
			"handle":       "user.bsky.social",
			"app_password": "pw",
			"api_token":    "tok",
		},
		"items": []any{
			map[string]any{
				"alias":         "main",
				"webhookSecret": "whs",
			},
			"plain",
		},
	}

	got := guard.SanitizeResponse(input)
	require.NotNil(t, got)
	assert.Equal(t, "ok", got["status"])
	assert.Equal(t, "cid-123", got["client_id"])
	assert.NotContains(t, got, "client_secret")
	assert.NotContains(t, got, "pem")

	nested, ok := got["nested"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "user.bsky.social", nested["handle"])
	assert.NotContains(t, nested, "app_password")
	assert.NotContains(t, nested, "api_token")

	items, ok := got["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, 2)
	item0, ok := items[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "main", item0["alias"])
	assert.NotContains(t, item0, "webhookSecret")
	assert.Equal(t, "plain", items[1])
}

func TestNewMiddleware_SetupTokenAuth(t *testing.T) {
	t.Parallel()

	handler := guard.NewMiddleware(guard.Options{
		SetupToken: "secret-setup-token-123",
	})(okHandler())

	tests := []struct {
		name       string
		method     string
		path       string
		tokenHdr   string
		authHdr    string
		wantStatus int
	}{
		{
			name:       "valid setup token header on GET",
			method:     http.MethodGet,
			path:       "/api/status",
			tokenHdr:   "secret-setup-token-123",
			wantStatus: http.StatusOK,
		},
		{
			name:       "valid bearer token on POST",
			method:     http.MethodPost,
			path:       "/api/bootstrap",
			authHdr:    "Bearer secret-setup-token-123",
			wantStatus: http.StatusOK,
		},
		{
			name:       "spoofed host and origin without token rejected",
			method:     http.MethodPost,
			path:       "/api/bootstrap",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "missing token on GET rejected",
			method:     http.MethodGet,
			path:       "/api/status",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "wrong token rejected",
			method:     http.MethodPost,
			path:       "/api/bootstrap",
			tokenHdr:   "secret-setup-token-124",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "github callback exempt from setup token",
			method:     http.MethodGet,
			path:       "/api/github/callback?code=abc&state=xyz",
			wantStatus: http.StatusOK,
		},
		{
			name:       "github setup callback GET exempt from setup token",
			method:     http.MethodGet,
			path:       "/api/github/setup-callback?installation_id=123&setup_action=install",
			wantStatus: http.StatusOK,
		},
		{
			name:       "github setup callback POST still requires setup token",
			method:     http.MethodPost,
			path:       "/api/github/setup-callback",
			wantStatus: http.StatusUnauthorized,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, "http://localhost:30090"+tc.path, http.NoBody)
			req.Host = "localhost:30090"
			if tc.method != http.MethodGet {
				req.Header.Set("Origin", "http://localhost:30090")
				req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
			}
			if tc.tokenHdr != "" {
				req.Header.Set(guard.SetupTokenHeader, tc.tokenHdr)
			}
			if tc.authHdr != "" {
				req.Header.Set("Authorization", tc.authHdr)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestIsSecretKey_AuthKeyVariants(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  string
		want bool
	}{
		{name: "tailscale authkey", key: "TAILSCALE_AUTHKEY", want: true},
		{name: "tailscale auth_key", key: "tailscale_auth_key", want: true},
		{name: "generic authkey", key: "authkey", want: true},
		{name: "non-secret hostname", key: "TAILSCALE_FUNNEL_HOSTNAME", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, guard.IsSecretKey(tc.key))
		})
	}
}
