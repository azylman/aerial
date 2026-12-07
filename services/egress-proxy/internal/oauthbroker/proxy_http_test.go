package oauthbroker

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

	gotStatic, err := degraded.GetAccessToken(t.Context(), "static_p")
	require.NoError(t, err)
	assert.Equal(t, "static-live-token", gotStatic)
	_, err = degraded.GetAccessToken(t.Context(), "x")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = degraded.RefreshIfTokenMatches(t.Context(), "x", "old")
	assert.ErrorIs(t, err, ErrStoreUnavailable)
	_, err = degraded.ExchangeAuthCode(t.Context(), "x", "code", "verifier")
	assert.ErrorIs(t, err, ErrStoreUnavailable)

	statuses, err := degraded.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []ProviderStatus{
		{Provider: "static_p", AuthType: AuthTypeStatic, Connected: true, Status: "configured"},
		{Provider: "x", AuthType: AuthTypeOAuth2, Connected: false, Status: "store_unavailable"},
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
