package oauthbroker

import (
	"net/http"
	"net/http/httptest"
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
	assert.Contains(t, acctRec.Header().Get("Content-Security-Policy"), "form-action 'self' https:")
	assert.Contains(t, acctRec.Body.String(), `action="/oauth/x/aerial/start"`)
	assert.Contains(t, acctRec.Body.String(), "aerial")
	assert.Contains(t, acctRec.Body.String(), "tweet.write")

	// Browser Accept: text/html receives styled HTML error pages; JSON/empty Accept receives JSON.
	const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	cases := []struct {
		name         string
		method       string
		path         string
		headers      map[string]string
		wantCode     int
		wantTryAgain string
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
			name:         "invalid_state_cookie_callback",
			method:       http.MethodGet,
			path:         "/oauth/x/callback?code=abc&state=xyz",
			wantCode:     http.StatusForbidden,
			wantTryAgain: `href="/oauth/x/start"`,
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
			assert.Contains(t, htmlRec.Header().Get("Content-Security-Policy"), "form-action 'none'")
			if tc.wantTryAgain != "" {
				assert.Contains(t, htmlRec.Body.String(), tc.wantTryAgain)
			}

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
	assert.Contains(t, noStoreHTMLRec.Header().Get("Content-Security-Policy"), "form-action 'none'")

	// /oauth/status always returns JSON even when browser Accept header is sent.
	statusReq := httptest.NewRequest(http.MethodGet, "/oauth/status", http.NoBody)
	statusReq.Header.Set("Accept", browserAccept)
	statusRec := httptest.NewRecorder()
	handler.ServeHTTP(statusRec, statusReq)
	require.Equal(t, http.StatusOK, statusRec.Code)
	assert.Contains(t, statusRec.Header().Get("Content-Type"), "application/json")
}
