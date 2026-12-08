package oauthbroker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderConfig_ResolveClientID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pc   ProviderConfig
		env  map[string]string
		want string
	}{
		{
			name: "inline_trimmed",
			pc:   ProviderConfig{ClientID: "  inline-id  "},
			env:  map[string]string{},
			want: "inline-id",
		},
		{
			name: "env_fallback",
			pc:   ProviderConfig{ClientIDEnv: "X_ID"},
			env:  map[string]string{"X_ID": "  env-id  "},
			want: "env-id",
		},
		{
			name: "empty_both",
			pc:   ProviderConfig{},
			env:  map[string]string{"X_ID": "env-id"},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.pc.ResolveClientID(envMap(tc.env)))
		})
	}

	assert.Equal(t, "", (ProviderConfig{ClientIDEnv: "X_ID"}).ResolveClientID(nil))
}

func TestOAuthHandler_InlineClientIDStartAndExchange(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var gotBasicUser, gotBasicPass string
	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		gotBasicUser, gotBasicPass, ok = r.BasicAuth()
		assert.True(t, ok)
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "inline-access-token",
			"refresh_token": "inline-refresh-token",
			"token_type":    "Bearer",
			"expires_in":    3600,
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
				ClientID:        "public-x-client-id",
				ClientSecretEnv: "X_SECRET",
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	// No client_id env var is set; only X_SECRET is provided.
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"X_SECRET": "csec"})),
		WithTokenClient(tokenSrv.Client()),
	)
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	postReq := httptest.NewRequest(http.MethodPost, "/oauth/x/start", http.NoBody)
	postReq.Header.Set("Origin", "https://oauth.lan.example")
	postReq.Header.Set("Sec-Fetch-Site", "same-origin")
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	require.Equal(t, http.StatusFound, postRec.Code)

	loc, err := url.Parse(postRec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "public-x-client-id", loc.Query().Get("client_id"))

	cookies := postRec.Result().Cookies()
	require.Len(t, cookies, 1)
	cbReq := httptest.NewRequest(http.MethodGet, "/oauth/x/callback?code=auth-code-123&state="+loc.Query().Get("state"), http.NoBody)
	cbReq.AddCookie(cookies[0])
	cbRec := httptest.NewRecorder()
	handler.ServeHTTP(cbRec, cbReq)
	require.Equal(t, http.StatusOK, cbRec.Code)
	assert.Equal(t, "public-x-client-id", gotBasicUser)
	assert.Equal(t, "csec", gotBasicPass)

	// Missing inline client_id directly on exchangeToken returns ErrMissingCredential without naming client_id_env.
	_, err = broker.exchangeToken(t.Context(), "x", ProviderConfig{TokenURL: tokenSrv.URL + "/token", AuthStyle: AuthStylePKCEPublic}, url.Values{"grant_type": {"refresh_token"}})
	require.ErrorIs(t, err, ErrMissingCredential)
	assert.NotContains(t, err.Error(), "client_id_env")
}
