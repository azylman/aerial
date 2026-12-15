package oauthbroker

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestProxyHandler_EgressScanHardening(t *testing.T) {
	t.Parallel()
	var gotEncoding string
	var gotBody []byte
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEncoding = r.Header.Get("Content-Encoding")
		b, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		gotBody = b
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	cfg := &Config{
		Providers: map[string]ProviderConfig{
			"p": {
				UpstreamURL:    upstream.URL + "/mcp",
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "P_TOK",
				ScanEgress:     new(true),
			},
		},
	}
	holder, err := NewConfigHolder(cfg)
	require.NoError(t, err)
	broker, err := NewBroker(holder, nil,
		WithGetenv(envMap(map[string]string{"P_TOK": "tok"})),
		WithProxyClient(upstream.Client()),
	)
	require.NoError(t, err)
	h := ProxyHandler(broker)

	secret := "ghp_" + strings.Repeat("a", 36)

	// Gzip-compressed secret is blocked.
	gzSecret := gzipBytes(t, []byte(`{"token":"`+secret+`"}`))
	req := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", bytes.NewReader(gzSecret))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Clean gzip body is forwarded unchanged.
	gzClean := gzipBytes(t, []byte(`{"ok":true,"nested":"{\"inner\":1}"}`))
	reqClean := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", bytes.NewReader(gzClean))
	reqClean.Header.Set("Content-Encoding", "gzip")
	recClean := httptest.NewRecorder()
	h.ServeHTTP(recClean, reqClean)
	require.Equal(t, http.StatusOK, recClean.Code)
	assert.Equal(t, "gzip", gotEncoding)
	assert.Equal(t, gzClean, gotBody)

	// Invalid gzip body is rejected with 400.
	reqBadGz := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", strings.NewReader("not-gzip"))
	reqBadGz.Header.Set("Content-Encoding", "gzip")
	recBadGz := httptest.NewRecorder()
	h.ServeHTTP(recBadGz, reqBadGz)
	assert.Equal(t, http.StatusBadRequest, recBadGz.Code)

	// Unsupported Content-Encoding is rejected with 415.
	reqBr := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", strings.NewReader("br-data"))
	reqBr.Header.Set("Content-Encoding", "br")
	recBr := httptest.NewRecorder()
	h.ServeHTTP(recBr, reqBr)
	assert.Equal(t, http.StatusUnsupportedMediaType, recBr.Code)

	// JSON \uXXXX-escaped secret is blocked.
	escapedSecret := `\u0067hp_` + strings.Repeat("a", 36)
	reqEsc := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", strings.NewReader(`{"v":["`+escapedSecret+`"]}`))
	recEsc := httptest.NewRecorder()
	h.ServeHTTP(recEsc, reqEsc)
	assert.Equal(t, http.StatusForbidden, recEsc.Code)

	// Secret in query string is blocked even with empty body.
	reqQ := httptest.NewRequest(http.MethodGet, "/internal/oauth-mcp/p?q="+secret, http.NoBody)
	recQ := httptest.NewRecorder()
	h.ServeHTTP(recQ, reqQ)
	assert.Equal(t, http.StatusForbidden, recQ.Code)

	// Secret in subpath is blocked.
	reqSub := httptest.NewRequest(http.MethodGet, "/internal/oauth-mcp/p/"+secret, http.NoBody)
	recSub := httptest.NewRecorder()
	h.ServeHTTP(recSub, reqSub)
	assert.Equal(t, http.StatusForbidden, recSub.Code)

	// Double-encoded secret in subpath retains %5F in r.URL.Path so only PathUnescape reveals it.
	reqPct := httptest.NewRequest(http.MethodGet, "/internal/oauth-mcp/p/ghp%255F"+strings.Repeat("a", 36), http.NoBody)
	recPct := httptest.NewRecorder()
	h.ServeHTTP(recPct, reqPct)
	assert.Equal(t, http.StatusForbidden, recPct.Code)

	// NUL-prefixed JSON string leaf cannot bypass regex scanning via binary detection.
	reqNul := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", strings.NewReader(`{"v":"\u0000`+secret+`"}`))
	recNul := httptest.NewRecorder()
	h.ServeHTTP(recNul, reqNul)
	assert.Equal(t, http.StatusForbidden, recNul.Code)

	// Multiple or comma-listed Content-Encoding values are rejected with 415.
	reqMultiEnc := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", bytes.NewReader(gzSecret))
	reqMultiEnc.Header.Add("Content-Encoding", "identity")
	reqMultiEnc.Header.Add("Content-Encoding", "gzip")
	recMultiEnc := httptest.NewRecorder()
	h.ServeHTTP(recMultiEnc, reqMultiEnc)
	assert.Equal(t, http.StatusUnsupportedMediaType, recMultiEnc.Code)

	// Semicolon-delimited query string rejected by url.ParseQuery returns 400.
	reqSemi := httptest.NewRequest(http.MethodGet, "/internal/oauth-mcp/p?a=1;b=2", http.NoBody)
	recSemi := httptest.NewRecorder()
	h.ServeHTTP(recSemi, reqSemi)
	assert.Equal(t, http.StatusBadRequest, recSemi.Code)

	// Gzip bomb exceeding 4 MiB decompressed limit is rejected with 413.
	gzBomb := gzipBytes(t, bytes.Repeat([]byte("A"), maxProxyBodyBytes+1024))
	reqBomb := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", bytes.NewReader(gzBomb))
	reqBomb.Header.Set("Content-Encoding", "gzip")
	recBomb := httptest.NewRecorder()
	h.ServeHTTP(recBomb, reqBomb)
	assert.Equal(t, http.StatusRequestEntityTooLarge, recBomb.Code)

	// Truncated gzip body is rejected with 400.
	reqTrunc := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", bytes.NewReader(gzClean[:len(gzClean)-4]))
	reqTrunc.Header.Set("Content-Encoding", "gzip")
	recTrunc := httptest.NewRecorder()
	h.ServeHTTP(recTrunc, reqTrunc)
	assert.Equal(t, http.StatusBadRequest, recTrunc.Code)

	// Empty provider segment (/internal/oauth-mcp//foo) returns 404.
	reqEmptyProv := httptest.NewRequest(http.MethodGet, "/internal/oauth-mcp//foo", http.NoBody)
	recEmptyProv := httptest.NewRecorder()
	h.ServeHTTP(recEmptyProv, reqEmptyProv)
	assert.Equal(t, http.StatusNotFound, recEmptyProv.Code)

	// Nested JSON string leaves within maxScanJSONDepth are decoded and blocked.
	nestJSON := func(leaf string, depth int) string {
		s := `"` + leaf + `"`
		for range depth {
			s = `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
		}
		return `{"deep":` + s + `}`
	}
	reqNestedWithin := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p", strings.NewReader(nestJSON(escapedSecret, 2)))
	recNestedWithin := httptest.NewRecorder()
	h.ServeHTTP(recNestedWithin, reqNestedWithin)
	assert.Equal(t, http.StatusForbidden, recNestedWithin.Code)

	// Nested JSON string leaves past maxScanJSONDepth stop recursing and forward cleanly.
	reqDeep := httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/p?empty=", strings.NewReader(nestJSON(escapedSecret, maxScanJSONDepth+2)))
	recDeep := httptest.NewRecorder()
	h.ServeHTTP(recDeep, reqDeep)
	assert.Equal(t, http.StatusOK, recDeep.Code)
}

func TestBroker_DegradedNilStore(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer static-live-token", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)

	holder, err := NewConfigHolder(&Config{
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
				UpstreamURL:    upstream.URL,
				AuthType:       AuthTypeStatic,
				StaticTokenEnv: "STATIC_TOK",
			},
		},
	})
	require.NoError(t, err)

	degraded, err := NewBroker(holder, nil,
		WithGetenv(envMap(map[string]string{"STATIC_TOK": "static-live-token"})),
		WithProxyClient(upstream.Client()),
	)
	require.NoError(t, err)

	gotStatic, err := degraded.GetAccessToken(t.Context(), "static_p", "")
	require.NoError(t, err)
	assert.Equal(t, "static-live-token", gotStatic)
	_, err = degraded.GetAccessToken(t.Context(), "x", "")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = degraded.RefreshIfTokenMatches(t.Context(), "x", "", "old")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = degraded.ExchangeAuthCode(t.Context(), "x", "", "code", "verifier")
	assert.ErrorIs(t, err, ErrStoreUnavailable)

	statuses, err := degraded.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []ProviderStatus{
		{Provider: "static_p", Account: DefaultAccount, AuthType: AuthTypeStatic, Connected: true, Status: "configured"},
		{Provider: "x", Account: DefaultAccount, AuthType: AuthTypeOAuth2, Connected: false, Status: "store_unavailable"},
	}, statuses)

	proxyH := ProxyHandler(degraded)
	staticRec := httptest.NewRecorder()
	proxyH.ServeHTTP(staticRec, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/static_p/", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusOK, staticRec.Code)
	assert.JSONEq(t, `{"ok":true}`, staticRec.Body.String())

	oauthProxyRec := httptest.NewRecorder()
	proxyH.ServeHTTP(oauthProxyRec, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x/", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusServiceUnavailable, oauthProxyRec.Code)

	oauthStartRec := httptest.NewRecorder()
	OAuthHandler(degraded).ServeHTTP(oauthStartRec, httptest.NewRequest(http.MethodGet, "/oauth/x/start", http.NoBody))
	assert.Equal(t, http.StatusServiceUnavailable, oauthStartRec.Code)
}

func TestParseProxyPath_MultiAccount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		path        string
		wantProv    string
		wantAccount string
		wantSubpath string
		wantOK      bool
	}{
		{
			name:        "provider_only_defaults_account",
			path:        "/internal/oauth-mcp/x",
			wantProv:    "x",
			wantAccount: DefaultAccount,
			wantSubpath: "",
			wantOK:      true,
		},
		{
			name:        "provider_and_subpath_defaults_account",
			path:        "/internal/oauth-mcp/x/mcp",
			wantProv:    "x",
			wantAccount: DefaultAccount,
			wantSubpath: "mcp",
			wantOK:      true,
		},
		{
			name:        "explicit_account_no_subpath",
			path:        "/internal/oauth-mcp/google/@work",
			wantProv:    "google",
			wantAccount: "work",
			wantSubpath: "",
			wantOK:      true,
		},
		{
			name:        "explicit_account_with_subpath",
			path:        "/internal/oauth-mcp/google/@personal/v1/mcp",
			wantProv:    "google",
			wantAccount: "personal",
			wantSubpath: "v1/mcp",
			wantOK:      true,
		},
		{
			name:   "empty_account_after_at_rejected",
			path:   "/internal/oauth-mcp/google/@/mcp",
			wantOK: false,
		},
		{
			name:   "bare_at_rejected",
			path:   "/internal/oauth-mcp/google/@",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prov, acc, sub, ok := parseProxyPath(tc.path)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantProv, prov)
			assert.Equal(t, tc.wantAccount, acc)
			assert.Equal(t, tc.wantSubpath, sub)
		})
	}
}

func TestProxyHandler_MultiAccountRouting(t *testing.T) {
	t.Parallel()

	st := testStoreOnly(t)
	var gotAuth, gotPath string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(upstream.Close)

	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:    "google",
		Account:     "personal",
		AccessToken: "tok-personal",
	}))
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:    "google",
		Account:     "work",
		AccessToken: "tok-work",
	}))
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:    "x",
		Account:     DefaultAccount,
		AccessToken: "tok-x-default",
	}))

	holder, err := NewConfigHolder(&Config{
		CallbackBaseURL: "https://oauth.lan.example",
		Providers: map[string]ProviderConfig{
			"google": {
				UpstreamURL:     upstream.URL,
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://accounts.google.example/auth",
				TokenURL:        "https://accounts.google.example/token",
				ClientIDEnv:     "G_ID",
				ClientSecretEnv: "G_SECRET",
				Accounts: map[string]AccountConfig{
					"personal": {},
					"work":     {},
				},
			},
			"x": {
				UpstreamURL:     upstream.URL,
				AuthType:        AuthTypeOAuth2,
				AuthURL:         "https://x.example/auth",
				TokenURL:        "https://x.example/token",
				ClientIDEnv:     "X_ID",
				ClientSecretEnv: "X_SECRET",
			},
		},
	})
	require.NoError(t, err)
	broker, err := NewBroker(holder, st, WithProxyClient(upstream.Client()))
	require.NoError(t, err)
	h := ProxyHandler(broker)

	// Explicit @personal account routes with tok-personal and strips /@personal from upstream path.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/google/@personal/mcp", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusOK, rec1.Code)
	assert.Equal(t, "Bearer tok-personal", gotAuth)
	assert.Equal(t, "/mcp", gotPath)

	// Explicit @work account routes with tok-work.
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/google/@work/mcp", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Equal(t, "Bearer tok-work", gotAuth)
	assert.Equal(t, "/mcp", gotPath)

	// Backward-compatible single-account path without /@account routes to default.
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x/mcp", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusOK, rec3.Code)
	assert.Equal(t, "Bearer tok-x-default", gotAuth)
	assert.Equal(t, "/mcp", gotPath)

	// Unknown account returns 404.
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/google/@unknown/mcp", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusNotFound, rec4.Code)
	assert.Contains(t, rec4.Body.String(), "unknown account")

	// Omitting /@account on a multi-account provider without "default" returns 404.
	rec5 := httptest.NewRecorder()
	h.ServeHTTP(rec5, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/google/mcp", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusNotFound, rec5.Code)
	assert.Contains(t, rec5.Body.String(), "unknown account")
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

func TestBroker_InvalidRequestRefreshTokenLifecycle(t *testing.T) {
	t.Parallel()
	st := testStoreOnly(t)

	var mode atomic.Int32 // 0 = transient invalid_request, 1 = permanent invalid_request
	var alertCalls atomic.Int32

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.WriteHeader(http.StatusBadRequest)
			if mode.Load() == 0 {
				_, writeErr := io.WriteString(w, `{"error":"invalid_request","error_description":"Missing required parameter [client_id]."}`)
				assert.NoError(t, writeErr)
				return
			}
			_, writeErr := io.WriteString(w, `{"error":"invalid_request","error_description":"Value passed for the token was invalid."}`)
			assert.NoError(t, writeErr)
		case "/alert":
			alertCalls.Add(1)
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

	// Generic invalid_request remains transient and rolls back without mutating status.
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNeedsReauth)

	conn, err := st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, StatusActive, conn.Status)
	assert.Equal(t, "orig-refresh", conn.RefreshToken)
	assert.Equal(t, int32(0), alertCalls.Load())

	// Refresh-token invalid_request marks needs_reauth, records last_error, and alerts once.
	mode.Store(1)
	_, err = broker.GetAccessToken(t.Context(), "x", "")
	require.ErrorIs(t, err, ErrNeedsReauth)
	assert.Equal(t, int32(1), alertCalls.Load())

	conn, err = st.GetConnection(t.Context(), "x", "")
	require.NoError(t, err)
	assert.Equal(t, StatusNeedsReauth, conn.Status)
	assert.Contains(t, conn.LastError, "invalid_request")
	assert.Contains(t, conn.LastError, "token was invalid")
	assert.NotNil(t, conn.AlertedAt)
}

func TestProxyHandler_TokenErrorLogging(t *testing.T) {
	// Mutates global slog default; intentionally sequential before parallel tests.
	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	st := testStoreOnly(t)
	initialSecret := "ghp_" + strings.Repeat("a", 36)
	retrySecret := "sk-proj-" + strings.Repeat("b", 36)

	var phase atomic.Int32 // 0 = initial failure, 1 = retry failure
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.WriteHeader(http.StatusUnauthorized)
		case "/token":
			w.WriteHeader(http.StatusBadRequest)
			if phase.Load() == 0 {
				_, writeErr := io.WriteString(w, `{"error":"temporarily_unavailable","error_description":"bad token `+initialSecret+`"}`)
				assert.NoError(t, writeErr)
				return
			}
			_, writeErr := io.WriteString(w, `{"error":"temporarily_unavailable","error_description":"bad retry `+retrySecret+`"}`)
			assert.NoError(t, writeErr)
		}
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-1 * time.Minute)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "old-access",
		RefreshToken: "ref-tok",
		ExpiresAt:    &expired,
	}))

	cfg := &Config{
		CallbackBaseURL: "https://oauth.lan.example",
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
		WithGetenv(envMap(map[string]string{"X_ID": "id", "X_SECRET": "sec"})),
		WithTokenClient(srv.Client()),
		WithProxyClient(srv.Client()),
		WithClock(func() time.Time { return now }),
	)
	require.NoError(t, err)

	// 1. Initial phase GetAccessToken error logs sanitized warning.
	recInitial := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(recInitial, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusBadGateway, recInitial.Code)

	initialLog := logBuf.String()
	assert.Contains(t, initialLog, `"provider":"x"`)
	assert.Contains(t, initialLog, `"account":"default"`)
	assert.Contains(t, initialLog, `"phase":"initial"`)
	assert.Contains(t, initialLog, `[REDACTED]`)
	assert.NotContains(t, initialLog, initialSecret)

	// 2. Retry phase RefreshIfTokenMatches error logs sanitized warning.
	logBuf.Reset()
	phase.Store(1)
	future := now.Add(1 * time.Hour)
	require.NoError(t, st.UpsertConnection(t.Context(), &Connection{
		Provider:     "x",
		AccessToken:  "unexpired-access",
		RefreshToken: "ref-tok",
		ExpiresAt:    &future,
	}))

	recRetry := httptest.NewRecorder()
	ProxyHandler(broker).ServeHTTP(recRetry, httptest.NewRequest(http.MethodPost, "/internal/oauth-mcp/x", strings.NewReader(`{}`)))
	assert.Equal(t, http.StatusBadGateway, recRetry.Code)

	retryLog := logBuf.String()
	assert.Contains(t, retryLog, `"provider":"x"`)
	assert.Contains(t, retryLog, `"account":"default"`)
	assert.Contains(t, retryLog, `"phase":"retry"`)
	assert.Contains(t, retryLog, `[REDACTED]`)
	assert.NotContains(t, retryLog, retrySecret)
}
