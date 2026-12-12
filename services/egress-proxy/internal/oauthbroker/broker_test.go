package oauthbroker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func testKeyBase64(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(b)
}

func testStoreOnly(t *testing.T) *Store {
	t.Helper()
	st, pool := testStore(t)
	require.NotNil(t, pool)
	return st
}

func testStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.NewDSN(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	c, err := NewCipher(testKeyBase64(t))
	require.NoError(t, err)
	st, err := NewStore(pool, c)
	require.NoError(t, err)
	return st, pool
}

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestConfig_ValidationTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{name: "valid_static_only", yaml: "providers:\n  ubereats:\n    upstream_url: https://mcp.ubereats.example/mcp\n    auth_type: static\n    static_token_env: UBEREATS_TOKEN\n"},
		{name: "valid_oauth2_basic", yaml: "callback_base_url: https://oauth.lan.example\nalert_url: http://eri.aerial/discord/message\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n    auth_style: basic\n    scopes: [tweet.read, offline.access]\n"},
		{name: "valid_oauth2_pkce_public", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    auth_style: pkce_public\n"},
		{name: "valid_oauth2_inline_client_id", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id: public-client-id-123\n    client_secret_env: X_CLIENT_SECRET\n    auth_style: basic\n"},
		{name: "oauth2_missing_client_id_and_env", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_secret_env: X_CLIENT_SECRET\n", wantErr: "client_id"},
		{name: "oauth2_both_client_id_and_env", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id: public-client-id-123\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n", wantErr: "mutually exclusive"},
		{name: "http_upstream_rejected", yaml: "providers:\n  ubereats:\n    upstream_url: http://insecure.example/mcp\n    auth_type: static\n    static_token_env: UBEREATS_TOKEN\n", wantErr: "https"},
		{name: "static_missing_env", yaml: "providers:\n  ubereats:\n    upstream_url: https://mcp.ubereats.example/mcp\n    auth_type: static\n", wantErr: "static_token_env"},
		{name: "oauth2_missing_callback_base_url", yaml: "providers:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    client_secret_env: X_CLIENT_SECRET\n", wantErr: "callback_base_url"},
		{name: "oauth2_missing_client_secret_for_params", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    auth_style: params\n", wantErr: "client_secret_env"},
		{name: "oauth2_invalid_auth_style", yaml: "callback_base_url: https://oauth.lan.example\nproviders:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: oauth2\n    auth_url: https://x.example/authorize\n    token_url: https://x.example/token\n    client_id_env: X_CLIENT_ID\n    auth_style: unknown\n", wantErr: "unsupported auth_style"},
		{name: "unsupported_auth_type", yaml: "providers:\n  x:\n    upstream_url: https://mcp.x.example/mcp\n    auth_type: mtls\n", wantErr: "unsupported auth_type"},
		{name: "negative_refresh_leeway", yaml: "providers:\n  ubereats:\n    upstream_url: https://mcp.ubereats.example/mcp\n    auth_type: static\n    static_token_env: UBEREATS_TOKEN\n    refresh_leeway: -1m\n", wantErr: "refresh_leeway"},
		{name: "invalid_provider_name", yaml: "providers:\n  \"bad/name\":\n    upstream_url: https://mcp.example/mcp\n    auth_type: static\n    static_token_env: TOKEN\n", wantErr: "invalid provider name"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := ParseConfig([]byte(tc.yaml))
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, cfg)
		})
	}
}

func TestConfigHolder_ReloadAndDefaults(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "oauth.yaml")
	validYAML := `
providers:
  ubereats:
    upstream_url: https://mcp.ubereats.example/mcp
    auth_type: static
    static_token_env: UBEREATS_TOKEN
`
	require.NoError(t, os.WriteFile(path, []byte(validYAML), 0o600))

	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	assert.Equal(t, DefaultRefreshLeeway, cfg.Providers["ubereats"].EffectiveRefreshLeeway())
	assert.True(t, cfg.Providers["ubereats"].ShouldScanEgress())
	assert.Equal(t, DefaultSystemChannel, cfg.EffectiveSystemChannel())
	assert.False(t, cfg.HasOAuth2Providers())

	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	assert.Equal(t, cfg, holder.Current())

	// Bad reload preserves LKGC.
	require.NoError(t, os.WriteFile(path, []byte("providers: [invalid"), 0o600))
	require.Error(t, holder.ReloadFile(path))
	assert.Equal(t, cfg, holder.Current())

	// Valid reload updates snapshot.
	updatedYAML := `
system_channel: "#ops"
providers:
  cloudflare:
    upstream_url: https://mcp.cloudflare.example/mcp
    auth_type: static
    static_token_env: CF_TOKEN
    scan_egress: false
    refresh_leeway: 2m
`
	require.NoError(t, os.WriteFile(path, []byte(updatedYAML), 0o600))
	require.NoError(t, holder.ReloadFile(path))
	assert.Equal(t, "#ops", holder.Current().EffectiveSystemChannel())
	assert.False(t, holder.Current().Providers["cloudflare"].ShouldScanEgress())
	assert.Equal(t, 2*time.Minute, holder.Current().Providers["cloudflare"].EffectiveRefreshLeeway())
	assert.Error(t, holder.Store(nil))
}

func TestCipher_KeyFormatsAndErrors(t *testing.T) {
	t.Parallel()
	raw := make([]byte, 32)
	_, err := rand.Read(raw)
	require.NoError(t, err)

	keys := []struct {
		name string
		key  string
	}{
		{"hex", hex.EncodeToString(raw)},
		{"std_b64", base64.StdEncoding.EncodeToString(raw)},
		{"raw_std_b64", base64.RawStdEncoding.EncodeToString(raw)},
		{"url_b64", base64.URLEncoding.EncodeToString(raw)},
		{"raw_url_b64", base64.RawURLEncoding.EncodeToString(raw)},
	}
	for _, tc := range keys {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, cipherErr := NewCipherFromEnv(envMap(map[string]string{EncryptionKeyEnv: tc.key}))
			require.NoError(t, cipherErr)

			ct, encErr := c.Encrypt("secret-token-value")
			require.NoError(t, encErr)
			pt, decErr := c.Decrypt(ct)
			require.NoError(t, decErr)
			assert.Equal(t, "secret-token-value", pt)

			// Tampered ciphertext must fail authentication.
			ct[len(ct)-1] ^= 0xff
			_, decErr = c.Decrypt(ct)
			assert.Error(t, decErr)
		})
	}

	_, err = NewCipher("")
	assert.Error(t, err)
	_, err = NewCipher("short")
	assert.Error(t, err)

	c, err := NewCipher(base64.StdEncoding.EncodeToString(raw))
	require.NoError(t, err)
	_, err = c.Decrypt([]byte("short"))
	assert.Error(t, err)
}

func TestBroker_StaticProviderDBLessOperation(t *testing.T) {
	t.Parallel()
	var gotAuth, gotPath, gotQuery, gotBody string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		b, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		gotBody = string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, writeErr := io.WriteString(w, "data: ok\n\n")
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(upstream.Close)

	cfg := &Config{
		Providers: map[string]ProviderConfig{
			"ubereats": {
				UpstreamURL:    upstream.URL + "/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "UBEREATS_TOKEN",
				ScanEgress:     new(true),
			},
			"cloudflare": {
				UpstreamURL:    upstream.URL + "/cf",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "CF_TOKEN",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)

	// Static-only config must work with nil Store and nil Cipher.
	broker, err := NewBroker(holder, nil,
		WithGetenv(envMap(map[string]string{"UBEREATS_TOKEN": "static-uber-tok"})),
		WithProxyClient(upstream.Client()),
	)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/ubereats/tools?foo=bar", strings.NewReader(`{"jsonrpc":"2.0"}`))
	req.Header.Set("Authorization", "Bearer attacker-supplied")
	rec := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Bearer static-uber-tok", gotAuth)
	assert.Equal(t, "/mcp/tools", gotPath)
	assert.Equal(t, "foo=bar", gotQuery)
	assert.Equal(t, `{"jsonrpc":"2.0"}`, gotBody)
	assert.Equal(t, "data: ok\n\n", rec.Body.String())

	// Missing static env returns 503.
	reqMissing := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/cloudflare", strings.NewReader(`{}`))
	recMissing := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(recMissing, reqMissing)
	assert.Equal(t, http.StatusServiceUnavailable, recMissing.Code)

	// /oauth/status works without DB.
	statusReq := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
	statusRec := httptest.NewRecorder()
	OAuthHandler(broker).ServeHTTP(statusRec, statusReq)
	require.Equal(t, http.StatusOK, statusRec.Code)
	var statusBody struct {
		Providers []ProviderStatus `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(statusRec.Body.Bytes(), &statusBody))
	require.Len(t, statusBody.Providers, 2)
	assert.Equal(t, "cloudflare", statusBody.Providers[0].Provider)
	assert.False(t, statusBody.Providers[0].Connected)
	assert.Equal(t, "ubereats", statusBody.Providers[1].Provider)
	assert.True(t, statusBody.Providers[1].Connected)
}

func TestBroker_ConcurrentRefreshSerializationAndRotation(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var tokenCalls atomic.Int32
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := tokenCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"access_token":  "fresh-access-1",
			"refresh_token": "rotated-refresh-2",
			"token_type":    "Bearer",
			"expires_in":    3600,
		}
		if n > 1 {
			resp["access_token"] = "duplicate-should-not-happen"
		}
		assert.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(tokenSrv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	expired := now.Add(2 * time.Minute) // inside 5m leeway
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "old-access",
		RefreshToken: "single-use-refresh-1",
		ExpiresAt:    &expired,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         tokenSrv.URL + "/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
				AuthStyle:       AuthStyleBasic,
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)

	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(tokenSrv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	const workers = 8
	var wg sync.WaitGroup
	tokens := make([]string, workers)
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = broker.GetAccessToken(t.Context(), "x", "")
		}(i)
	}
	wg.Wait()

	for i := range workers {
		require.NoError(t, errs[i])
		assert.Equal(t, "fresh-access-1", tokens[i])
	}
	// FOR UPDATE serialization guarantees the upstream token endpoint was hit exactly once.
	assert.Equal(t, int32(1), tokenCalls.Load())

	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, "rotated-refresh-2", conn.RefreshToken)
}

func TestBroker_CallerCancelPreservesRotatedRefreshToken(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	inTokenEndpoint := make(chan struct{})
	releaseTokenEndpoint := make(chan struct{})
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inTokenEndpoint)
		<-releaseTokenEndpoint
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "detached-access-2",
			"refresh_token": "detached-refresh-2",
			"expires_in":    3600,
		}))
	}))
	t.Cleanup(tokenSrv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "old-access",
		RefreshToken: "single-use-refresh-1",
		ExpiresAt:    &expired,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{"x": {
			UpstreamURL: tokenSrv.URL + "/mcp", AuthType: AuthTypeOAuth2,
			AuthURL: tokenSrv.URL + "/authorize", TokenURL: tokenSrv.URL + "/token",
			ClientIDEnv: "X_ID", ClientSecretEnv: "X_SECRET",
		}},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})), WithTokenClient(tokenSrv.Client()), WithClock(func() time.Time { return now }))
	require.NoError(t, err)

	callerCtx, cancelCaller := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, callErr := broker.GetAccessToken(callerCtx, "x", "")
		done <- callErr
	}()
	<-inTokenEndpoint
	cancelCaller()
	close(releaseTokenEndpoint)

	require.NoError(t, <-done)
	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, "detached-access-2", conn.AccessToken)
	assert.Equal(t, "detached-refresh-2", conn.RefreshToken)
}

func TestBroker_RefreshRetainsExistingRefreshTokenWhenOmitted(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Omit refresh_token from response.
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token": "new-access-no-rot",
			"expires_in":   3600,
		}))
	}))
	t.Cleanup(tokenSrv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-1 * time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "old-access",
		RefreshToken: "keep-this-refresh",
		ExpiresAt:    &expired,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         tokenSrv.URL + "/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
				AuthStyle:       AuthStyleParams,
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(tokenSrv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	tok, err := broker.GetAccessToken(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, "new-access-no-rot", tok)

	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, "keep-this-refresh", conn.RefreshToken)
}

func TestBroker_401CASReplayAndProxyRetry(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var tokenCalls atomic.Int32
	var upstreamCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "cas-fresh-token",
				"refresh_token": "cas-refresh-2",
				"expires_in":    3600,
			}))
		case "/mcp":
			upstreamCalls.Add(1)
			b, readErr := io.ReadAll(r.Body)
			assert.NoError(t, readErr)
			if r.Header.Get("Authorization") != "Bearer cas-fresh-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, writeErr := w.Write(b)
			assert.NoError(t, writeErr)
		}
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	future := now.Add(1 * time.Hour)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "stale-access-token",
		RefreshToken: "cas-refresh-1",
		ExpiresAt:    &future,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL: srv.URL + "/mcp",
				AuthType:    AuthTypeOAuth2,
				AuthURL:     srv.URL + "/authorize",
				TokenURL:    srv.URL + "/token",
				ClientIDEnv: "X_ID",
				AuthStyle:   AuthStylePKCEPublic,
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid"})),
		WithTokenClient(srv.Client()),
		WithProxyClient(srv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x", strings.NewReader(`{"method":"tools/list"}`))
	rec := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, `{"method":"tools/list"}`, rec.Body.String())
	assert.Equal(t, int32(2), upstreamCalls.Load())
	assert.Equal(t, int32(1), tokenCalls.Load())

	// Second caller presenting the old stale token gets the fresh token via CAS without another refresh.
	tok, err := broker.RefreshIfTokenMatches(t.Context(), "x", "", "stale-access-token")
	require.NoError(t, err)
	assert.Equal(t, "cas-fresh-token", tok)
	assert.Equal(t, int32(1), tokenCalls.Load())
}

func TestBroker_PermanentErrorSingleAlertAndTransientRollback(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var mode atomic.Int32 // 0 = transient 503, 1 = permanent invalid_grant
	var alertCalls atomic.Int32
	var alertChannel string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if mode.Load() == 0 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, writeErr := io.WriteString(w, `{"error":"temporarily_unavailable"}`)
				assert.NoError(t, writeErr)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, writeErr := io.WriteString(w, `{"error":"invalid_grant","error_description":"refresh token revoked"}`)
			assert.NoError(t, writeErr)
		case "/alert":
			alertCalls.Add(1)
			var payload map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			alertChannel = payload["channel_id"]
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-1 * time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "old-access",
		RefreshToken: "orig-refresh",
		ExpiresAt:    &expired,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		AlertURL:        srv.URL + "/alert",
		SystemChannel:   "#aerial-dev",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     srv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         srv.URL + "/authorize",
				TokenURL:        srv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(srv.Client()),
		WithAlertClient(srv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	// 1. Transient 503 rolls back without mutating refresh_token or status.
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNeedsReauth)

	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, StatusActive, conn.Status)
	assert.Equal(t, "orig-refresh", conn.RefreshToken)
	assert.Equal(t, int32(0), alertCalls.Load())

	// 2. Permanent invalid_grant sets status=needs_reauth and fires exactly one alert.
	mode.Store(1)
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	require.ErrorIs(t, err, ErrNeedsReauth)
	assert.Equal(t, int32(1), alertCalls.Load())
	assert.Equal(t, "#aerial-dev", alertChannel)

	conn, err = st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, StatusNeedsReauth, conn.Status)
	assert.Contains(t, conn.LastError, "invalid_grant")
	assert.NotNil(t, conn.AlertedAt)

	// Subsequent calls return ErrNeedsReauth without firing a second alert.
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	require.ErrorIs(t, err, ErrNeedsReauth)
	assert.Equal(t, int32(1), alertCalls.Load())
}

func TestOAuthHandler_FullPKCEFlowAndCSRFGuards(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var exchangedVerifier string
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		exchangedVerifier = r.FormValue("code_verifier")
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "super-secret-access-token",
			"refresh_token": "super-secret-refresh-token",
			"token_type":    "Bearer",
			"scope":         "tweet.read offline.access",
			"expires_in":    7200,
		}))
	}))
	t.Cleanup(tokenSrv.Close)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/i/oauth2/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
				Scopes:          []string{"tweet.read", "offline.access"},
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(tokenSrv.Client()),
	)
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	// 1. GET /oauth/x/start renders confirmation page with POST form, scopes, and enforcing CSP.
	getReq := httptest.NewRequest(http.MethodGet, "/oauth/x/start", http.NoBody)
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, getRec.Header().Get("Content-Security-Policy"), "form-action 'self' https:")
	assert.Contains(t, getRec.Body.String(), `method="POST"`)
	assert.Contains(t, getRec.Body.String(), `action="/oauth/x/start"`)
	assert.Contains(t, getRec.Body.String(), "tweet.read")
	assert.Contains(t, getRec.Body.String(), "offline.access")
	assert.Contains(t, getRec.Body.String(), "Connect X")

	// 2. POST /oauth/x/start without Origin/Sec-Fetch-Site is rejected (403).
	badPost := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badPost)
	assert.Equal(t, http.StatusForbidden, badRec.Code)

	// Cross-site Sec-Fetch-Site is rejected (403).
	crossPost := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	crossPost.Header.Set("Sec-Fetch-Site", "cross-site")
	crossRec := httptest.NewRecorder()
	handler.ServeHTTP(crossRec, crossPost)
	assert.Equal(t, http.StatusForbidden, crossRec.Code)

	// 3. Valid same-origin POST /oauth/x/start sets HttpOnly; Secure; SameSite=Lax cookie and redirects 302.
	postReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	postReq.Header.Set("Origin", "https://oauth.lan.example")
	postReq.Header.Set("Sec-Fetch-Site", "same-origin")
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	require.Equal(t, http.StatusFound, postRec.Code)

	cookies := postRec.Result().Cookies()
	require.Len(t, cookies, 1)
	stateCookie := cookies[0]
	assert.Equal(t, "oauth_state_x", stateCookie.Name)
	assert.True(t, stateCookie.HttpOnly)
	assert.True(t, stateCookie.Secure)
	assert.Equal(t, http.SameSiteLaxMode, stateCookie.SameSite)

	loc, err := url.Parse(postRec.Header().Get("Location"))
	require.NoError(t, err)
	state := loc.Query().Get("state")
	assert.Equal(t, stateCookie.Value, state)
	assert.Equal(t, "S256", loc.Query().Get("code_challenge_method"))
	assert.NotEmpty(t, loc.Query().Get("code_challenge"))

	// 4. GET /oauth/x/callback with missing or mismatched cookie is rejected (403).
	cbNoCookie := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=abc&state="+state, http.NoBody)
	cbNoCookieRec := httptest.NewRecorder()
	handler.ServeHTTP(cbNoCookieRec, cbNoCookie)
	assert.Equal(t, http.StatusForbidden, cbNoCookieRec.Code)

	cbBadCookie := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=abc&state="+state, http.NoBody)
	cbBadCookie.AddCookie(&http.Cookie{Name: "oauth_state_x", Value: "wrong-state"})
	cbBadCookieRec := httptest.NewRecorder()
	handler.ServeHTTP(cbBadCookieRec, cbBadCookie)
	assert.Equal(t, http.StatusForbidden, cbBadCookieRec.Code)

	// 5. Valid callback consumes state, exchanges code+verifier, upserts connection, and returns styled HTML with zero tokens.
	cbReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=auth-code-123&state="+state, http.NoBody)
	cbReq.AddCookie(stateCookie)
	cbRec := httptest.NewRecorder()
	handler.ServeHTTP(cbRec, cbReq)
	require.Equal(t, http.StatusOK, cbRec.Code)
	assert.Contains(t, cbRec.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, cbRec.Header().Get("Content-Security-Policy"), "form-action 'none'")
	assert.Contains(t, cbRec.Body.String(), "X Connected")
	assert.Contains(t, cbRec.Body.String(), "X is ready to use in Aerial.")
	assert.Contains(t, cbRec.Body.String(), "Back to Discord")
	assert.Contains(t, cbRec.Body.String(), `href="discord://"`)
	assert.NotEmpty(t, exchangedVerifier)
	assert.NotContains(t, cbRec.Body.String(), "super-secret-access-token")
	assert.NotContains(t, cbRec.Body.String(), "super-secret-refresh-token")

	// 6. Replaying the same callback state fails with styled HTML error and Try Again link.
	replayReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=auth-code-123&state="+state, http.NoBody)
	replayReq.AddCookie(stateCookie)
	replayRec := httptest.NewRecorder()
	handler.ServeHTTP(replayRec, replayReq)
	assert.Equal(t, http.StatusBadRequest, replayRec.Code)
	assert.Contains(t, replayRec.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, replayRec.Header().Get("Content-Security-Policy"), "form-action 'none'")
	assert.Contains(t, replayRec.Body.String(), `href="/oauth/x/start"`)

	// 7. GET /oauth/status shows x connected with zero token values.
	stReq := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
	stRec := httptest.NewRecorder()
	handler.ServeHTTP(stRec, stReq)
	require.Equal(t, http.StatusOK, stRec.Code)
	assert.NotContains(t, stRec.Body.String(), "super-secret-access-token")
	assert.Contains(t, stRec.Body.String(), `"status":"active"`)
}

func TestStore_PKCEStateCapAt20(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	// Insert an expired state first to verify pruning.
	require.NoError(t, st.CreatePKCEState(t.Context(), "x", "", "expired-state", "v0", time.Now().Add(-1*time.Minute), MaxPendingPKCEStates))

	future := time.Now().Add(10 * time.Minute)
	for i := range MaxPendingPKCEStates {
		state, err := randomBase64URL(16)
		require.NoError(t, err)
		require.NoError(t, st.CreatePKCEState(t.Context(), "x", "", state, "verifier", future, MaxPendingPKCEStates), "iteration %d", i)
	}

	// 21st pending state must fail with ErrTooManyPKCEStates.
	err := st.CreatePKCEState(t.Context(), "x", "", "state-21", "verifier", future, MaxPendingPKCEStates)
	assert.ErrorIs(t, err, ErrTooManyPKCEStates)
}

func TestProxyHandler_BodyLimitAndEgressScan(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	cfg := &Config{
		Providers: map[string]ProviderConfig{
			"scan_on": {
				UpstreamURL:    upstream.URL + "/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "TOK",
				ScanEgress:     new(true),
			},
			"scan_off": {
				UpstreamURL:    upstream.URL + "/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "TOK",
				ScanEgress:     new(false),
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, nil,
		WithGetenv(envMap(map[string]string{"TOK": "static-tok"})),
		WithProxyClient(upstream.Client()),
	)
	require.NoError(t, err)
	handler := ProxyHandler(broker)

	// 1. Body > 4Mi returns 413.
	oversized := bytes.Repeat([]byte("a"), maxProxyBodyBytes+1)
	reqBig := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/scan_on", bytes.NewReader(oversized))
	recBig := httptest.NewRecorder()
	handler.ServeHTTP(recBig, reqBig)
	assert.Equal(t, http.StatusRequestEntityTooLarge, recBig.Code)

	// 2. Egress scan blocks private IPv4 when ScanEgress is true.
	privateIPPayload := `{"host":"10.` + `42.0.5"}`
	reqSecret := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/scan_on", strings.NewReader(privateIPPayload))
	recSecret := httptest.NewRecorder()
	handler.ServeHTTP(recSecret, reqSecret)
	assert.Equal(t, http.StatusForbidden, recSecret.Code)
	assert.Contains(t, recSecret.Body.String(), "PrivateIPv4")

	// 3. ScanEgress: false bypasses scan and forwards upstream.
	reqNoScan := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/scan_off", strings.NewReader(privateIPPayload))
	recNoScan := httptest.NewRecorder()
	handler.ServeHTTP(recNoScan, reqNoScan)
	assert.Equal(t, http.StatusOK, recNoScan.Code)

	// 4. Unknown provider returns 404.
	reqUnknown := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/nonexistent", http.NoBody)
	recUnknown := httptest.NewRecorder()
	handler.ServeHTTP(recUnknown, reqUnknown)
	assert.Equal(t, http.StatusNotFound, recUnknown.Code)

	// 5. Missing provider segment returns 404.
	reqEmpty := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/", http.NoBody)
	recEmpty := httptest.NewRecorder()
	handler.ServeHTTP(recEmpty, reqEmpty)
	assert.Equal(t, http.StatusNotFound, recEmpty.Code)

	// 6. Upstream URL with existing query string appends with &, escapes ?/# in subpath, and rejects dot segments.
	gotURL, err := buildUpstreamURL("https://mcp.example/v1?a=1", "tools", "b=2")
	require.NoError(t, err)
	assert.Equal(t, "https://mcp.example/v1/tools?a=1&b=2", gotURL)

	escapedURL, err := buildUpstreamURL("https://mcp.example/v1", "items?foo#bar", "")
	require.NoError(t, err)
	assert.Equal(t, "https://mcp.example/v1/items%3Ffoo%23bar", escapedURL)

	reqTraversal := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/scan_off/%2e%2e/admin", http.NoBody)
	recTraversal := httptest.NewRecorder()
	handler.ServeHTTP(recTraversal, reqTraversal)
	assert.Equal(t, http.StatusBadRequest, recTraversal.Code)
}

func TestStore_ClosedPoolAndConstructors(t *testing.T) {
	t.Parallel()
	st, pool := testStore(t)

	_, err := NewStore(nil, st.cipher)
	assert.Error(t, err)
	_, err = NewStore(pool, nil)
	assert.Error(t, err)

	_, err = st.GetConnection(t.Context(), "missing", "")
	assert.ErrorIs(t, err, ErrNotFound)

	_, _, err = st.ConsumePKCEState(t.Context(), "x", "nonexistent")
	assert.ErrorIs(t, err, ErrInvalidPKCEState)

	_, err = st.WithLockedConnection(t.Context(), "missing", "", func(_ context.Context, _ *Connection) (*RefreshUpdate, error) {
		return &RefreshUpdate{NoChange: true}, nil
	})
	assert.ErrorIs(t, err, ErrNotFound)

	// Close pool to exercise DB error branches.
	pool.Close()
	_, err = st.GetConnection(t.Context(), "x", "")
	assert.Error(t, err)
	_, err = st.ListConnectionStatuses(t.Context())
	assert.Error(t, err)
	err = st.UpsertConnection(t.Context(), &Connection{Provider: "x", AccessToken: "tok"})
	assert.Error(t, err)
	err = st.CreatePKCEState(t.Context(), "x", "", "s1", "v1", time.Now().Add(time.Minute), 20)
	assert.Error(t, err)
	_, _, err = st.ConsumePKCEState(t.Context(), "x", "s1")
	assert.Error(t, err)
	_, err = st.WithLockedConnection(t.Context(), "x", "", func(_ context.Context, _ *Connection) (*RefreshUpdate, error) {
		return &RefreshUpdate{NoChange: true}, nil
	})
	assert.Error(t, err)
}

func TestBroker_TokenErrorClassification(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	_, err := NewBroker(nil, st)
	assert.Error(t, err)

	oauthCfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
			"static_p": {
				UpstreamURL:    "https://mcp.static.example/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "STATIC_TOK",
			},
		},
	}
	holder, err := NewConfigHolder(oauthCfg)
	require.NoError(t, err)

	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)

	_, err = broker.GetAccessToken(t.Context(), "unknown", "")
	assert.ErrorIs(t, err, ErrUnknownProvider)

	_, err = broker.RefreshIfTokenMatches(t.Context(), "static_p", "", "tok")
	assert.Error(t, err)

	_, err = broker.ExchangeAuthCode(t.Context(), "static_p", "", "code", "verifier")
	assert.Error(t, err)

	// Missing client_id / client_secret during exchange.
	_, err = broker.ExchangeAuthCode(t.Context(), "x", "", "code", "verifier")
	assert.ErrorIs(t, err, ErrMissingCredential)

	brokerWithID, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{"X_ID": "cid"})))
	require.NoError(t, err)
	_, err = brokerWithID.ExchangeAuthCode(t.Context(), "x", "", "code", "verifier")
	assert.ErrorIs(t, err, ErrMissingCredential)

	// Permanent vs transient error classification.
	for _, code := range []string{"invalid_grant", "invalid_client", "unauthorized_client"} {
		classErr := classifyTokenError(http.StatusBadRequest, []byte(`{"error":"`+code+`","error_description":"desc"}`))
		var tokErr *oauthTokenError
		require.ErrorAs(t, classErr, &tokErr)
		assert.True(t, tokErr.permanent)
		assert.Contains(t, tokErr.Error(), code)
	}
	errEmpty := classifyTokenError(http.StatusBadGateway, []byte("not-json"))
	var tokErr *oauthTokenError
	require.ErrorAs(t, errEmpty, &tokErr)
	assert.False(t, tokErr.permanent)
	assert.Contains(t, tokErr.Error(), "Bad Gateway")

	longErr := sanitizeErrorText(strings.Repeat("x", maxLastErrorLen+50))
	assert.Len(t, longErr, maxLastErrorLen)

	// Missing refresh token triggers permanent needs_reauth.
	past := time.Now().Add(-time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:    "x",
		AccessToken: "old",
		ExpiresAt:   &past,
	}))
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrNeedsReauth)

	// writeTokenError status mapping.
	errCases := []struct {
		err      error
		wantCode int
	}{
		{ErrNeedsReauth, http.StatusServiceUnavailable},
		{ErrNotFound, http.StatusServiceUnavailable},
		{ErrMissingCredential, http.StatusServiceUnavailable},
		{ErrStoreUnavailable, http.StatusServiceUnavailable},
		{assert.AnError, http.StatusBadGateway},
	}
	for _, tc := range errCases {
		rec := httptest.NewRecorder()
		writeTokenError(rec, tc.err)
		assert.Equal(t, tc.wantCode, rec.Code)
	}
}

func TestOAuthHandler_MethodAndValidationGuards(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	cases := []struct {
		name     string
		method   string
		path     string
		headers  map[string]string
		wantCode int
	}{
		{"status_wrong_method", http.MethodPost, "/oauth/status", nil, http.StatusMethodNotAllowed},
		{"unknown_path", http.MethodGet, "/oauth/onlyone", nil, http.StatusNotFound},
		{"unknown_action", http.MethodGet, "/oauth/x/other", nil, http.StatusNotFound},
		{"start_wrong_method", http.MethodDelete, "/oauth/x/start", nil, http.StatusMethodNotAllowed},
		{"callback_wrong_method", http.MethodPost, "/oauth/x/callback", nil, http.StatusMethodNotAllowed},
		{"start_unknown_provider", http.MethodGet, "/oauth/nope/start", nil, http.StatusNotFound},
		{"post_start_unknown_provider", http.MethodPost, "/oauth/nope/start", nil, http.StatusNotFound},
		{"post_start_missing_client_id", http.MethodPost, "/oauth/x/start", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusServiceUnavailable},
		{"post_start_bad_origin", http.MethodPost, "/oauth/x/start", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"callback_unknown_provider", http.MethodGet, "/oauth/nope/callback", nil, http.StatusNotFound},
		{"callback_provider_error", http.MethodGet, "/oauth/x/callback?error=access_denied", nil, http.StatusBadRequest},
		{"callback_missing_params", http.MethodGet, "/oauth/x/callback", nil, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantCode, rec.Code)
		})
	}
}

func TestOAuthHandler_RateLimitAndExchangeFailure(t *testing.T) {
	t.Parallel()
	st, pool := testStore(t)

	badTokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, writeErr := io.WriteString(w, `{"error":"server_error"}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(badTokenSrv.Close)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     badTokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        badTokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(badTokenSrv.Client()),
	)
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	// Start via r.Host match when Origin matches r.Host.
	startReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	startReq.Host = "local.lan:4032"
	startReq.Header.Set("Origin", "https://local.lan:4032")
	startRec := httptest.NewRecorder()
	handler.ServeHTTP(startRec, startReq)
	require.Equal(t, http.StatusFound, startRec.Code)

	cookie := startRec.Result().Cookies()[0]
	// Callback fails token exchange -> 502.
	cbReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=bad&state="+cookie.Value, http.NoBody)
	cbReq.AddCookie(cookie)
	cbRec := httptest.NewRecorder()
	handler.ServeHTTP(cbRec, cbReq)
	assert.Equal(t, http.StatusBadGateway, cbRec.Code)

	// Fill 20 states -> 21st POST /start returns 429.
	future := time.Now().Add(10 * time.Minute)
	for range MaxPendingPKCEStates {
		s, err := randomBase64URL(16)
		require.NoError(t, err)
		require.NoError(t, st.CreatePKCEState(t.Context(), "x", "", s, "v", future, MaxPendingPKCEStates))
	}
	overReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	overReq.Header.Set("Sec-Fetch-Site", "same-origin")
	overRec := httptest.NewRecorder()
	handler.ServeHTTP(overRec, overReq)
	assert.Equal(t, http.StatusTooManyRequests, overRec.Code)

	// Closed pool -> 500 on status, start, callback.
	pool.Close()
	stRec := httptest.NewRecorder()
	handler.ServeHTTP(stRec, httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody))
	assert.Equal(t, http.StatusInternalServerError, stRec.Code)

	startErrRec := httptest.NewRecorder()
	startErrReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	startErrReq.Header.Set("Sec-Fetch-Site", "same-origin")
	handler.ServeHTTP(startErrRec, startErrReq)
	assert.Equal(t, http.StatusInternalServerError, startErrRec.Code)

	cbErrRec := httptest.NewRecorder()
	cbErrReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=c&state=s", http.NoBody)
	cbErrReq.AddCookie(&http.Cookie{Name: "oauth_state_x", Value: "s"})
	handler.ServeHTTP(cbErrRec, cbErrReq)
	assert.Equal(t, http.StatusInternalServerError, cbErrRec.Code)
}

func TestProxyHandler_UpstreamFailureAndBadTokenResponse(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	// Closed server to simulate unreachable upstream.
	deadSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadSrv.URL
	deadClient := deadSrv.Client()
	deadSrv.Close()

	// Token server returning empty access_token or invalid JSON.
	var badMode atomic.Int32
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if badMode.Load() == 0 {
			_, writeErr := io.WriteString(w, "not-json")
			assert.NoError(t, writeErr)
			return
		}
		_, writeErr := io.WriteString(w, `{"access_token":""}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(tokenSrv.Close)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		AlertURL:        deadURL + "/alert",
		Providers: map[string]ProviderConfig{
			"dead": {
				UpstreamURL:    deadURL + "/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "TOK",
			},
			"x": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	require.NoError(t, holder.Store(cfg))

	_, err = NewConfigHolder(nil)
	assert.Error(t, err)
	_, err = LoadConfig(filepath.Join(t.TempDir(), "missing.yaml"))
	assert.Error(t, err)

	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"TOK": "t", "X_ID": "id", "X_SECRET": "sec"})),
		WithTokenClient(tokenSrv.Client()),
		WithProxyClient(deadClient),
		WithAlertClient(deadClient),
	)
	require.NoError(t, err)

	// Unreachable upstream -> 502.
	rec := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/dead", http.NoBody))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	// Invalid JSON from token endpoint.
	_, err = broker.ExchangeAuthCode(t.Context(), "x", "", "c", "v")
	assert.Error(t, err)

	// Empty access_token from token endpoint.
	badMode.Store(1)
	_, err = broker.ExchangeAuthCode(t.Context(), "x", "", "c", "v")
	assert.Error(t, err)

	// 401 retry when refresh fails -> 502.
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "valid-tok",
		RefreshToken: "ref-tok",
	}))
	brokerLive, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "id", "X_SECRET": "sec"})),
		WithTokenClient(tokenSrv.Client()),
		WithProxyClient(tokenSrv.Client()),
		WithAlertClient(deadClient),
	)
	require.NoError(t, err)
	recRetryFail := httptest.NewRecorder()
	ProxyHandler(brokerLive).ServeHTTP(recRetryFail, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusBadGateway, recRetryFail.Code)

	// buildUpstreamURL with base query only & parseProxyPath/parseOAuthPath without prefix.
	baseOnlyURL, err := buildUpstreamURL("https://mcp.example/v1?a=1", "", "")
	require.NoError(t, err)
	assert.Equal(t, "https://mcp.example/v1?a=1", baseOnlyURL)
	_, _, _, ok := parseProxyPath("/other/path")
	assert.False(t, ok)
	_, _, _, ok = parseOAuthPath("/other/path")
	assert.False(t, ok)
}

func TestStore_DecryptMismatchAndNilStoreGuards(t *testing.T) {
	t.Parallel()
	st, pool := testStore(t)

	// Store with a different key triggers decrypt errors on GetConnection, WithLockedConnection, ConsumePKCEState.
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "a",
		RefreshToken: "r",
	}))
	require.NoError(t, st.CreatePKCEState(t.Context(), "x", "", "s-wrong-key", "v", time.Now().Add(time.Minute), 0))

	wrongCipher, err := NewCipher(testKeyBase64(t))
	require.NoError(t, err)
	wrongStore, err := NewStore(pool, wrongCipher)
	require.NoError(t, err)

	_, err = wrongStore.GetConnection(t.Context(), "x", "")
	assert.Error(t, err)
	_, _, err = wrongStore.ConsumePKCEState(t.Context(), "x", "s-wrong-key")
	assert.Error(t, err)
	_, err = wrongStore.WithLockedConnection(t.Context(), "x", "", func(_ context.Context, _ *Connection) (*RefreshUpdate, error) {
		return &RefreshUpdate{NoChange: true}, nil
	})
	assert.Error(t, err)

	// Nil-store guards on Broker and OAuthHandler.
	oauthCfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(oauthCfg)
	require.NoError(t, err)
	noStoreBroker := &Broker{cfg: holder, getenv: envMap(map[string]string{})}

	_, err = noStoreBroker.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = noStoreBroker.RefreshIfTokenMatches(t.Context(), "x", "", "tok")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = noStoreBroker.RefreshIfTokenMatches(t.Context(), "missing", "", "tok")
	assert.ErrorIs(t, err, ErrUnknownProvider)
	_, err = noStoreBroker.ExchangeAuthCode(t.Context(), "x", "", "c", "v")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = noStoreBroker.ExchangeAuthCode(t.Context(), "missing", "", "c", "v")
	assert.ErrorIs(t, err, ErrUnknownProvider)

	recStart := httptest.NewRecorder()
	OAuthHandler(noStoreBroker).ServeHTTP(recStart, httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody))
	assert.Equal(t, http.StatusServiceUnavailable, recStart.Code)
	recCB := httptest.NewRecorder()
	OAuthHandler(noStoreBroker).ServeHTTP(recCB, httptest.NewRequest(http.MethodGet, "/oauth/x/callback", http.NoBody))
	assert.Equal(t, http.StatusServiceUnavailable, recCB.Code)

	// Remaining config validation branches.
	for _, y := range []string{
		"callback_base_url: https://cb.example\nproviders:\n  x:\n    upstream_url: https://u.example\n    auth_type: oauth2\n    auth_url: http://bad\n    token_url: https://t.example\n    client_id_env: ID\n    client_secret_env: SEC\n",
		"callback_base_url: https://cb.example\nproviders:\n  x:\n    upstream_url: https://u.example\n    auth_type: oauth2\n    auth_url: https://a.example\n    token_url: http://bad\n    client_id_env: ID\n    client_secret_env: SEC\n",
		"callback_base_url: https://cb.example\nproviders:\n  x:\n    upstream_url: https://u.example\n    auth_type: oauth2\n    auth_url: https://a.example\n    token_url: https://t.example\n    client_secret_env: SEC\n",
	} {
		_, parseErr := ParseConfig([]byte(y))
		assert.Error(t, parseErr)
	}
	emptyCfg, err := ParseConfig([]byte(""))
	require.NoError(t, err)
	assert.Empty(t, emptyCfg.Providers)

	// classifyTokenError with error_description only.
	errDescOnly := classifyTokenError(http.StatusBadRequest, []byte(`{"error_description":"only desc"}`))
	assert.EqualError(t, errDescOnly, "only desc")

	// Disconnected oauth2 provider appears in Status().
	brokerWithStore, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `DELETE FROM oauth_connections WHERE provider = 'x'`)
	require.NoError(t, err)
	statuses, err := brokerWithStore.Status(t.Context())
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.Equal(t, "disconnected", statuses[0].Status)

	// Corrupted refresh_token_enc with valid access_token_enc hits decryptTokens refresh error branch.
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "valid-access",
		RefreshToken: "valid-refresh",
	}))
	_, err = pool.Exec(t.Context(), `UPDATE oauth_connections SET refresh_token_enc = $1 WHERE provider = 'x'`, []byte("corrupt"))
	require.NoError(t, err)
	_, err = st.GetConnection(t.Context(), "x", "")
	assert.Error(t, err)

	assert.False(t, originMatchesExpected("://bad-origin", "https://oauth.lan.example", "local.lan"))
	assert.Error(t, validateHTTPSURL("test", "://bad-url"))

	// GetAccessToken on unconnected provider returns ErrNotFound.
	_, err = pool.Exec(t.Context(), `DELETE FROM oauth_connections WHERE provider = 'x'`)
	require.NoError(t, err)
	_, err = brokerWithStore.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestBroker_InvalidURLAndNeedsReauthGuards(t *testing.T) {
	t.Parallel()
	st, pool := testStore(t)

	oauthCfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(oauthCfg)
	require.NoError(t, err)
	brokerWithStore, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)

	// RefreshIfTokenMatches on needs_reauth connection returns ErrNeedsReauth.
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "a",
		RefreshToken: "r",
	}))
	_, err = pool.Exec(t.Context(), `UPDATE oauth_connections SET status = 'needs_reauth' WHERE provider = 'x'`)
	require.NoError(t, err)
	_, err = brokerWithStore.RefreshIfTokenMatches(t.Context(), "x", "", "a")
	assert.ErrorIs(t, err, ErrNeedsReauth)

	// Permanent invalid_grant with unreachable AlertURL still returns ErrNeedsReauth and persists status.
	alertFailSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.WriteHeader(http.StatusBadRequest)
			_, writeErr := io.WriteString(w, `{"error":"invalid_grant"}`)
			assert.NoError(t, writeErr)
		case "/alert":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(alertFailSrv.Close)

	expired := time.Now().Add(-time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{Provider: "x", AccessToken: "old", RefreshToken: "ref", ExpiresAt: &expired}))
	alertFailCfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		AlertURL:        alertFailSrv.URL + "/alert",
		Providers: map[string]ProviderConfig{"x": {
			UpstreamURL: alertFailSrv.URL + "/mcp", AuthType: AuthTypeOAuth2,
			AuthURL: "https://x.example/authorize", TokenURL: alertFailSrv.URL + "/token",
			ClientIDEnv: "X_ID", ClientSecretEnv: "X_SECRET",
		}},
	}
	alertFailHolder, err := NewConfigHolder(alertFailCfg)
	require.NoError(t, err)
	alertFailBroker, err := NewBroker(alertFailHolder, st, WithGetenv(envMap(map[string]string{"X_ID": "id", "X_SECRET": "sec"})), WithTokenClient(alertFailSrv.Client()), WithAlertClient(alertFailSrv.Client()))
	require.NoError(t, err)
	_, err = alertFailBroker.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrNeedsReauth)
	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, StatusNeedsReauth, conn.Status)

	// Unreachable TokenURL and unreachable AlertURL trigger network errors.
	deadSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := deadSrv.URL
	deadClient := deadSrv.Client()
	deadSrv.Close()
	deadBroker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "id", "X_SECRET": "sec"})),
		WithTokenClient(deadClient),
	)
	require.NoError(t, err)
	deadPC := oauthCfg.Providers["x"]
	deadPC.TokenURL = deadURL + "/token"
	_, err = deadBroker.exchangeToken(t.Context(), "x", deadPC, url.Values{"grant_type": {"refresh_token"}})
	assert.Error(t, err)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{Provider: "x", AccessToken: "old", RefreshToken: "ref", ExpiresAt: &expired}))
	alertFailCfg.AlertURL = deadURL + "/alert"
	_, err = alertFailBroker.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrNeedsReauth)
}

func TestBroker_ProactiveRefreshTransientFallback(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(tokenSrv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_ID": "id", "X_SECRET": "sec"})),
		WithTokenClient(tokenSrv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	// Within proactive leeway (2m left < 5m leeway) but not yet expired: transient 503 falls back to existing token.
	expSoon := now.Add(2 * time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "still-valid-tok",
		RefreshToken: "ref-tok",
		ExpiresAt:    &expSoon,
	}))
	tok, err := broker.GetAccessToken(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, "still-valid-tok", tok)

	// Already expired: transient 503 must return an error.
	expPast := now.Add(-time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "expired-tok",
		RefreshToken: "ref-tok",
		ExpiresAt:    &expPast,
	}))
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	assert.Error(t, err)
}
