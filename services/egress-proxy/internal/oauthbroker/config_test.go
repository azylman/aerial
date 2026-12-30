package oauthbroker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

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

func TestProviderConfig_MultiAccountHelpers(t *testing.T) {
	t.Parallel()

	single := ProviderConfig{
		Scopes: []string{"read"},
	}
	assert.Equal(t, []string{DefaultAccount}, single.EffectiveAccounts())
	assert.Equal(t, []string{"read"}, single.EffectiveScopes(""))
	assert.Equal(t, []string{"read"}, single.EffectiveScopes(DefaultAccount))
	assert.True(t, single.HasAccount(""))
	assert.True(t, single.HasAccount(DefaultAccount))
	assert.False(t, single.HasAccount("work"))

	multi := ProviderConfig{
		Scopes: []string{"base"},
		Accounts: map[string]AccountConfig{
			"work":     {Scopes: []string{"work.read", "work.write"}},
			"personal": {},
		},
	}
	assert.Equal(t, []string{"personal", "work"}, multi.EffectiveAccounts())
	assert.Equal(t, []string{"work.read", "work.write"}, multi.EffectiveScopes("work"))
	assert.Equal(t, []string{"base"}, multi.EffectiveScopes("personal"))
	assert.True(t, multi.HasAccount("work"))
	assert.True(t, multi.HasAccount("personal"))
	assert.False(t, multi.HasAccount(""))
	assert.False(t, multi.HasAccount(DefaultAccount))
	assert.False(t, multi.HasAccount("unknown"))
}

func TestConfig_ValidateAccounts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name: "valid_multi_account_oauth2",
			cfg: Config{
				CallbackBaseURL: "https://oauth.lan.example",
				Providers: map[string]ProviderConfig{
					"google": {
						UpstreamURL:     "https://mcp.google.example/mcp",
						AuthType:        AuthTypeOAuth2,
						AuthURL:         "https://accounts.google.example/auth",
						TokenURL:        "https://accounts.google.example/token",
						ClientIDEnv:     "G_ID",
						ClientSecretEnv: "G_SECRET",
						Accounts: map[string]AccountConfig{
							"personal": {Scopes: []string{"email"}},
							"work":     {},
						},
					},
				},
			},
		},
		{
			name: "invalid_account_name_with_slash",
			cfg: Config{
				CallbackBaseURL: "https://oauth.lan.example",
				Providers: map[string]ProviderConfig{
					"google": {
						UpstreamURL:     "https://mcp.google.example/mcp",
						AuthType:        AuthTypeOAuth2,
						AuthURL:         "https://accounts.google.example/auth",
						TokenURL:        "https://accounts.google.example/token",
						ClientIDEnv:     "G_ID",
						ClientSecretEnv: "G_SECRET",
						Accounts:        map[string]AccountConfig{"bad/name": {}},
					},
				},
			},
			wantErr: "invalid account name",
		},
		{
			name: "invalid_account_name_with_at",
			cfg: Config{
				CallbackBaseURL: "https://oauth.lan.example",
				Providers: map[string]ProviderConfig{
					"google": {
						UpstreamURL:     "https://mcp.google.example/mcp",
						AuthType:        AuthTypeOAuth2,
						AuthURL:         "https://accounts.google.example/auth",
						TokenURL:        "https://accounts.google.example/token",
						ClientIDEnv:     "G_ID",
						ClientSecretEnv: "G_SECRET",
						Accounts:        map[string]AccountConfig{"@work": {}},
					},
				},
			},
			wantErr: "invalid account name",
		},
		{
			name: "invalid_empty_account_name",
			cfg: Config{
				CallbackBaseURL: "https://oauth.lan.example",
				Providers: map[string]ProviderConfig{
					"google": {
						UpstreamURL:     "https://mcp.google.example/mcp",
						AuthType:        AuthTypeOAuth2,
						AuthURL:         "https://accounts.google.example/auth",
						TokenURL:        "https://accounts.google.example/token",
						ClientIDEnv:     "G_ID",
						ClientSecretEnv: "G_SECRET",
						Accounts:        map[string]AccountConfig{"": {}},
					},
				},
			},
			wantErr: "invalid account name",
		},
		{
			name: "accounts_rejected_on_static_provider",
			cfg: Config{
				Providers: map[string]ProviderConfig{
					"cf": {
						UpstreamURL:    "https://mcp.cf.example/mcp",
						AuthType:       AuthTypeStatic,
						StaticTokenEnv: "CF_TOKEN",
						Accounts:       map[string]AccountConfig{"work": {}},
					},
				},
			},
			wantErr: "accounts is not supported for static auth_type",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestParseOAuthPath_MultiAccount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		path        string
		wantProv    string
		wantAccount string
		wantAction  string
		wantOK      bool
	}{
		{
			name:        "default_start",
			path:        "/oauth/x/start",
			wantProv:    "x",
			wantAccount: DefaultAccount,
			wantAction:  "start",
			wantOK:      true,
		},
		{
			name:        "explicit_account_start",
			path:        "/oauth/google/personal/start",
			wantProv:    "google",
			wantAccount: "personal",
			wantAction:  "start",
			wantOK:      true,
		},
		{
			name:        "single_callback",
			path:        "/oauth/google/callback",
			wantProv:    "google",
			wantAccount: "",
			wantAction:  "callback",
			wantOK:      true,
		},
		{
			name:   "account_callback_rejected",
			path:   "/oauth/google/personal/callback",
			wantOK: false,
		},
		{
			name:   "empty_account_start_rejected",
			path:   "/oauth/google//start",
			wantOK: false,
		},
		{
			name:   "too_many_segments_rejected",
			path:   "/oauth/google/personal/extra/start",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prov, acc, action, ok := parseOAuthPath(tc.path)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantProv, prov)
			assert.Equal(t, tc.wantAccount, acc)
			assert.Equal(t, tc.wantAction, action)
		})
	}
}

func TestOAuthHandler_MultiAccountSharedCallbackAndIsolation(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "https://oauth.lan.example/oauth/google/callback", r.Form.Get("redirect_uri"))
		code := r.Form.Get("code")
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-" + code,
			"refresh_token": "refresh-" + code,
			"token_type":    "Bearer",
			"scope":         "email",
			"expires_in":    3600,
		}))
	}))
	t.Cleanup(tokenSrv.Close)

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"google": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://accounts.google.example/o/oauth2/v2/auth",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "G_ID",
				ClientSecretEnv: "G_SECRET",
				Scopes:          []string{"openid", "email"},
				Accounts: map[string]AccountConfig{
					"personal": {Scopes: []string{"openid", "email", "calendar"}},
					"work":     {},
				},
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"G_ID": "gid", "G_SECRET": "gsec"})),
		WithTokenClient(tokenSrv.Client()),
	)
	require.NoError(t, err)
	handler := OAuthHandler(broker)

	// GET confirmation form preserves non-default account path segment.
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/oauth/google/personal/start", http.NoBody))
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), `"action_path":"/oauth/google/personal/start"`)
	assert.Contains(t, getRec.Body.String(), "Connect Google")
	assert.Contains(t, getRec.Body.String(), "personal")
	assert.Contains(t, getRec.Body.String(), "calendar")

	// Unknown account returns 404 on GET start.
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/oauth/google/nope/start", http.NoBody))
	assert.Equal(t, http.StatusNotFound, badRec.Code)

	// Authorize personal and work sequentially via the single /oauth/google/callback URL.
	for _, tc := range []struct {
		account   string
		code      string
		wantScope string
	}{
		{account: "personal", code: "code-personal", wantScope: "openid email calendar"},
		{account: "work", code: "code-work", wantScope: "openid email"},
	} {
		postReq := httptest.NewRequest(http.MethodPost, "/oauth/google/"+tc.account+"/start", http.NoBody)
		postReq.Header.Set("Origin", "https://oauth.lan.example")
		postReq.Header.Set("Sec-Fetch-Site", "same-origin")
		postRec := httptest.NewRecorder()
		handler.ServeHTTP(postRec, postReq)
		require.Equal(t, http.StatusFound, postRec.Code)

		loc, parseErr := url.Parse(postRec.Header().Get("Location"))
		require.NoError(t, parseErr)
		assert.Equal(t, "https://oauth.lan.example/oauth/google/callback", loc.Query().Get("redirect_uri"))
		assert.Equal(t, tc.wantScope, loc.Query().Get("scope"))

		cookies := postRec.Result().Cookies()
		require.Len(t, cookies, 1)
		cbReq := httptest.NewRequest(http.MethodGet, "/oauth/google/callback?code="+tc.code+"&state="+loc.Query().Get("state"), http.NoBody)
		cbReq.AddCookie(cookies[0])
		cbRec := httptest.NewRecorder()
		handler.ServeHTTP(cbRec, cbReq)
		require.Equal(t, http.StatusOK, cbRec.Code)
		assert.Contains(t, cbRec.Body.String(), "Google Connected")
		assert.Contains(t, cbRec.Body.String(), tc.account)
	}

	// Verify per-account token isolation.
	tokPersonal, err := broker.GetAccessToken(t.Context(), "google", "personal")
	require.NoError(t, err)
	assert.Equal(t, "access-code-personal", tokPersonal)

	tokWork, err := broker.GetAccessToken(t.Context(), "google", "work")
	require.NoError(t, err)
	assert.Equal(t, "access-code-work", tokWork)

	// Unknown account returns ErrUnknownAccount.
	_, err = broker.GetAccessToken(t.Context(), "google", "missing")
	assert.ErrorIs(t, err, ErrUnknownAccount)

	// Status emits both accounts sorted by (provider, account).
	statuses, err := broker.Status(t.Context())
	require.NoError(t, err)
	require.Len(t, statuses, 2)
	assert.Equal(t, "google", statuses[0].Provider)
	assert.Equal(t, "personal", statuses[0].Account)
	assert.True(t, statuses[0].Connected)
	assert.Equal(t, "google", statuses[1].Provider)
	assert.Equal(t, "work", statuses[1].Account)
	assert.True(t, statuses[1].Connected)
}

func TestBroker_MultiAccountRefreshIsolation(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var alertMsg string
	alertSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		alertMsg = body["content"]
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(alertSrv.Close)

	tokenSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		if r.Form.Get("refresh_token") == "revoked-work-refresh" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"revoked"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "fresh-personal-tok",
			"refresh_token": "fresh-personal-ref",
			"token_type":    "Bearer",
			"expires_in":    3600,
		}))
	}))
	t.Cleanup(tokenSrv.Close)

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	holder, err := NewConfigHolder(&Config{
		CallbackBaseURL: "https://oauth.lan.example",
		AlertURL:        alertSrv.URL + "/discord/message",
		Providers: map[string]ProviderConfig{
			"google": {
				UpstreamURL:     tokenSrv.URL + "/mcp",
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://accounts.google.example/auth",
				TokenURL:        tokenSrv.URL + "/token",
				ClientIDEnv:     "G_ID",
				ClientSecretEnv: "G_SECRET",
				Accounts: map[string]AccountConfig{
					"personal": {},
					"work":     {},
				},
			},
		},
	})
	require.NoError(t, err)
	broker, err := NewBroker(holder, st,
		WithGetenv(envMap(map[string]string{"G_ID": "gid", "G_SECRET": "gsec"})),
		WithTokenClient(tokenSrv.Client()),
		WithAlertClient(alertSrv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	expired := now.Add(-time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "google",
		Account:      "personal",
		AccessToken:  "old-personal-tok",
		RefreshToken: "valid-personal-refresh",
		ExpiresAt:    &expired,
	}))
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "google",
		Account:      "work",
		AccessToken:  "old-work-tok",
		RefreshToken: "revoked-work-refresh",
		ExpiresAt:    &expired,
	}))

	// Refreshing personal succeeds without affecting work.
	gotPersonal, err := broker.GetAccessToken(t.Context(), "google", "personal")
	require.NoError(t, err)
	assert.Equal(t, "fresh-personal-tok", gotPersonal)

	// Refreshing work fails permanently with ErrNeedsReauth and alerts with account name.
	_, err = broker.GetAccessToken(t.Context(), "google", "work")
	require.ErrorIs(t, err, ErrNeedsReauth)
	assert.Contains(t, alertMsg, "google (work)")

	// Personal remains active and unaffected.
	gotPersonalAgain, err := broker.GetAccessToken(t.Context(), "google", "personal")
	require.NoError(t, err)
	assert.Equal(t, "fresh-personal-tok", gotPersonalAgain)
}
