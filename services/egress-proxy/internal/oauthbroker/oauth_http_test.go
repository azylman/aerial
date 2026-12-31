package oauthbroker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuthHandler_HTMLErrorNegotiationAndNamedAccount(t *testing.T) {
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
				Scopes:          []string{"tweet.read"},
				Accounts: map[string]AccountConfig{
					"aerial": {
						Scopes: []string{"tweet.read", "tweet.write"},
					},
				},
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)

	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	// Named account start page includes account badge, account-scoped action path, and account scopes.
	acctReq := httptest.NewRequest(http.MethodGet, "/oauth/x/aerial/start", http.NoBody)
	acctRec := httptest.NewRecorder()
	handler.ServeHTTP(acctRec, acctReq)
	require.Equal(t, http.StatusOK, acctRec.Code)
	assert.Contains(t, acctRec.Body.String(), `"action_path":"/oauth/x/aerial/start"`)
	assert.Contains(t, acctRec.Body.String(), "aerial")
	assert.Contains(t, acctRec.Body.String(), "tweet.write")

	// Browser Accept: text/html receives styled HTML error pages; JSON/empty Accept receives JSON.
	const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	cases := []struct {
		name     string
		method   string
		path     string
		headers  map[string]string
		wantCode int
	}{
		{
			name:     "unknown_provider_start",
			method:   http.MethodGet,
			path:     "/oauth/nope/start",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "missing_client_id_post_start",
			method:   http.MethodPost,
			path:     "/oauth/x/aerial/start",
			headers:  map[string]string{"Sec-Fetch-Site": "same-origin"},
			wantCode: http.StatusServiceUnavailable,
		},
		{
			name:     "invalid_state_cookie_callback",
			method:   http.MethodGet,
			path:     "/oauth/x/callback?code=abc&state=xyz",
			wantCode: http.StatusForbidden,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			htmlReq := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			htmlReq.Header.Set("Accept", browserAccept)
			for k, v := range tc.headers {
				htmlReq.Header.Set(k, v)
			}
			htmlRec := httptest.NewRecorder()
			handler.ServeHTTP(htmlRec, htmlReq)
			assert.Equal(t, tc.wantCode, htmlRec.Code)
			assert.Contains(t, htmlRec.Header().Get("Content-Type"), "text/html")
			assert.NotContains(t, htmlRec.Body.String(), `"try_again_url":"/oauth/x/start"`)

			jsonReq := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			jsonReq.Header.Set("Accept", "application/json")
			for k, v := range tc.headers {
				jsonReq.Header.Set(k, v)
			}
			jsonRec := httptest.NewRecorder()
			handler.ServeHTTP(jsonRec, jsonReq)
			assert.Equal(t, tc.wantCode, jsonRec.Code)
			assert.Contains(t, jsonRec.Header().Get("Content-Type"), "application/json")
		})
	}

	// Nil-store 503 renders HTML for browsers and JSON for API callers.
	noStoreBroker := &Broker{cfg: holder, getenv: envMap(map[string]string{})}
	noStoreHandler := OAuthHandler(noStoreBroker)
	noStoreHTML := httptest.NewRequest(http.MethodGet, "/oauth/x/aerial/start", http.NoBody)
	noStoreHTML.Header.Set("Accept", browserAccept)
	noStoreHTMLRec := httptest.NewRecorder()
	noStoreHandler.ServeHTTP(noStoreHTMLRec, noStoreHTML)
	assert.Equal(t, http.StatusServiceUnavailable, noStoreHTMLRec.Code)
	assert.Contains(t, noStoreHTMLRec.Header().Get("Content-Type"), "text/html")

	// /oauth/status always returns JSON even when browser Accept header is sent.
	statusReq := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
	statusReq.Header.Set("Accept", browserAccept)
	statusRec := httptest.NewRecorder()
	handler.ServeHTTP(statusRec, statusReq)
	require.Equal(t, http.StatusOK, statusRec.Code)
	assert.Contains(t, statusRec.Header().Get("Content-Type"), "application/json")
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestOAuthHandler_PopupCookiePropagation(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"google": {
				UpstreamURL:     "https://mcp.google.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://accounts.google.com/o/oauth2/v2/auth",
				TokenURL:        "https://oauth2.googleapis.com/token",
				ClientIDEnv:     "GOOGLE_ID",
				ClientSecretEnv: "GOOGLE_SECRET",
				Scopes:          []string{"email"},
			},
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
				Scopes:          []string{"tweet.read"},
				Accounts: map[string]AccountConfig{
					"aerial": {
						Scopes: []string{"tweet.read", "tweet.write"},
					},
				},
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{})))
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	cases := []struct {
		name           string
		path           string
		cookieName     string
		wantCookiePath string
		wantValue      string
		wantMaxAge     int
	}{
		{
			name:           "default_account_popup_enabled",
			path:           "/oauth/google/start?popup=1",
			cookieName:     "oauth_popup_google",
			wantCookiePath: "/oauth/google/callback",
			wantValue:      "1",
			wantMaxAge:     int(pkceStateTTL.Seconds()),
		},
		{
			name:           "named_account_popup_enabled",
			path:           "/oauth/x/aerial/start?popup=1",
			cookieName:     "oauth_popup_x",
			wantCookiePath: "/oauth/x/callback",
			wantValue:      "1",
			wantMaxAge:     int(pkceStateTTL.Seconds()),
		},
		{
			name:           "default_account_clears_stale_popup",
			path:           "/oauth/google/start",
			cookieName:     "oauth_popup_google",
			wantCookiePath: "/oauth/google/callback",
			wantValue:      "",
			wantMaxAge:     -1,
		},
		{
			name:           "default_account_popup_zero_clears_stale_popup",
			path:           "/oauth/google/start?popup=0",
			cookieName:     "oauth_popup_google",
			wantCookiePath: "/oauth/google/callback",
			wantValue:      "",
			wantMaxAge:     -1,
		},
		{
			name:           "named_account_clears_stale_popup",
			path:           "/oauth/x/aerial/start",
			cookieName:     "oauth_popup_x",
			wantCookiePath: "/oauth/x/callback",
			wantValue:      "",
			wantMaxAge:     -1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)

			c := findCookie(rec.Result().Cookies(), tc.cookieName)
			require.NotNil(t, c)
			assert.Equal(t, tc.wantValue, c.Value)
			assert.Equal(t, tc.wantCookiePath, c.Path)
			assert.Equal(t, tc.wantMaxAge, c.MaxAge)
			assert.True(t, c.HttpOnly)
			assert.True(t, c.Secure)
			assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
		})
	}
}

func TestOAuthHandler_CallbackPopupAndDiscordReturn(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "test-access-token",
			"refresh_token": "test-refresh-token",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}))
	t.Cleanup(tokenSrv.Close)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"x": {
				UpstreamURL:     "https://mcp.x.example/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/authorize",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
				Scopes:          []string{"tweet.read"},
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(
		holder,
		st,
		WithGetenv(envMap(map[string]string{"X_ID": "cid", "X_SECRET": "csec"})),
		WithTokenClient(tokenSrv.Client()),
	)
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	startFlow := func(t *testing.T, startPath string) (*http.Cookie, *http.Cookie, string) {
		t.Helper()
		getReq := httptest.NewRequest(http.MethodGet, startPath, http.NoBody)
		getRec := httptest.NewRecorder()
		handler.ServeHTTP(getRec, getReq)
		require.Equal(t, http.StatusOK, getRec.Code)
		popupCookie := findCookie(getRec.Result().Cookies(), "oauth_popup_x")
		require.NotNil(t, popupCookie)

		postReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
		postReq.Header.Set("Origin", "https://oauth.lan.example")
		postReq.Header.Set("Sec-Fetch-Site", "same-origin")
		postRec := httptest.NewRecorder()
		handler.ServeHTTP(postRec, postReq)
		require.Equal(t, http.StatusFound, postRec.Code)

		stateCookie := findCookie(postRec.Result().Cookies(), "oauth_state_x")
		require.NotNil(t, stateCookie)
		loc, err := url.Parse(postRec.Header().Get("Location"))
		require.NoError(t, err)
		return popupCookie, stateCookie, loc.Query().Get("state")
	}

	t.Run("popup_success", func(t *testing.T) {
		t.Parallel()
		popupCookie, stateCookie, state := startFlow(t, "/oauth/x/start?popup=1")
		require.Equal(t, "1", popupCookie.Value)

		cbReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=auth-1&state="+state, http.NoBody)
		cbReq.AddCookie(stateCookie)
		cbReq.AddCookie(popupCookie)
		cbRec := httptest.NewRecorder()
		handler.ServeHTTP(cbRec, cbReq)
		require.Equal(t, http.StatusOK, cbRec.Code)

		clearedPopup := findCookie(cbRec.Result().Cookies(), "oauth_popup_x")
		require.NotNil(t, clearedPopup)
		assert.Equal(t, -1, clearedPopup.MaxAge)
		assert.Equal(t, "/oauth/x/callback", clearedPopup.Path)

		body := cbRec.Body.String()
		assert.Contains(t, body, "X is ready to use in Aerial.")
		assert.Contains(t, body, `"popup_mode":true`)
		assert.NotContains(t, body, `"return_url":"discord://"`)
		assert.NotContains(t, body, "Back to Discord")
	})

	t.Run("standard_success_discord_return", func(t *testing.T) {
		t.Parallel()
		_, stateCookie, state := startFlow(t, "/oauth/x/start")

		cbReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=auth-2&state="+state, http.NoBody)
		cbReq.AddCookie(stateCookie)
		cbRec := httptest.NewRecorder()
		handler.ServeHTTP(cbRec, cbReq)
		require.Equal(t, http.StatusOK, cbRec.Code)

		clearedPopup := findCookie(cbRec.Result().Cookies(), "oauth_popup_x")
		require.NotNil(t, clearedPopup)
		assert.Equal(t, -1, clearedPopup.MaxAge)
		assert.Equal(t, "/oauth/x/callback", clearedPopup.Path)

		body := cbRec.Body.String()
		assert.Contains(t, body, "X is ready to use in Aerial.")
		assert.Contains(t, body, `"popup_mode":false`)
		assert.Contains(t, body, `"return_url":"discord://"`)
		assert.Contains(t, body, "Back to Discord")
	})

	errorCases := []struct {
		name     string
		path     string
		wantCode int
	}{
		{
			name:     "provider_error_clears_popup_cookie",
			path:     "/oauth/x/callback?error=access_denied",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "missing_code_clears_popup_cookie",
			path:     "/oauth/x/callback?state=abc",
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "invalid_state_cookie_clears_popup_cookie",
			path:     "/oauth/x/callback?code=abc&state=xyz",
			wantCode: http.StatusForbidden,
		},
	}

	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			req.Header.Set("Accept", "text/html")
			req.AddCookie(&http.Cookie{Name: "oauth_popup_x", Value: "1"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantCode, rec.Code)

			clearedPopup := findCookie(rec.Result().Cookies(), "oauth_popup_x")
			require.NotNil(t, clearedPopup)
			assert.Equal(t, -1, clearedPopup.MaxAge)
			assert.Equal(t, "/oauth/x/callback", clearedPopup.Path)
		})
	}
}

func TestOAuthHandler_ServesAssetsFromEnvDir(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)
	assetsDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "oauth.css"), []byte(":root{--ae-canvas:#181825}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "oauth.js"), []byte("console.log('oauth');"), 0o600))

	holder, err := NewConfigHolder(&Config{CallbackBaseURL: "https://oauth.lan.example"})
	require.NoError(t, err)
	broker, err := NewBroker(holder, st, WithGetenv(envMap(map[string]string{
		"OAUTH_ASSETS_DIR": assetsDir,
	})))
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	cssRec := httptest.NewRecorder()
	handler.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, "/oauth/assets/oauth.css", http.NoBody))
	assert.Equal(t, http.StatusOK, cssRec.Code)
	assert.Equal(t, "text/css; charset=utf-8", cssRec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", cssRec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "no-cache, must-revalidate", cssRec.Header().Get("Cache-Control"))
	assert.Equal(t, ":root{--ae-canvas:#181825}", cssRec.Body.String())

	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, "/oauth/assets/oauth.js", http.NoBody))
	assert.Equal(t, http.StatusOK, jsRec.Code)
	assert.Equal(t, "text/javascript; charset=utf-8", jsRec.Header().Get("Content-Type"))
	assert.Equal(t, "console.log('oauth');", jsRec.Body.String())

	missRec := httptest.NewRecorder()
	handler.ServeHTTP(missRec, httptest.NewRequest(http.MethodGet, "/oauth/assets/other.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, missRec.Code)
}
