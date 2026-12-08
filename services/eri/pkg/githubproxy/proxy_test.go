package githubproxy

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

type upstreamEcho struct {
	Auth       string `json:"auth"`
	Path       string `json:"path"`
	Query      string `json:"query"`
	APIVersion string `json:"api_version"`
	Method     string `json:"method"`
	Body       string `json:"body"`
}

func newEchoUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/"); r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "repos" {
			if _, err := fmt.Fprintf(w, `{"private":%t}`, strings.HasPrefix(parts[2], "private")); err != nil {
				return
			}
			return
		}
		w.Header().Set("X-Upstream", "echo")
		_ = json.NewEncoder(w).Encode(upstreamEcho{
			Auth:       r.Header.Get("Authorization"),
			Path:       r.URL.Path,
			Query:      r.URL.RawQuery,
			APIVersion: r.Header.Get("X-Github-Api-Version"),
			Method:     r.Method,
			Body:       string(body),
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func cfgWithPAT(pat string) *config.Config {
	return config.NewFromData(&config.ConfigData{
		GitHubPAT: pat,
		PushScan: config.PushScanConfig{
			SecretAllowlist: []string{
				"acme/private-repo:hooks:GITHUB_WEBHOOK_SECRET",
				"org/*:hooks:GITHUB_WEBHOOK_SECRET",
			},
		},
	})
}

func TestRegister(t *testing.T) {
	upstream := newEchoUpstream(t)
	t.Setenv("GITHUB_API_URL", upstream.URL)
	t.Setenv("AERIAL_GITHUB_GIT_UPSTREAM", upstream.URL+"/")
	t.Setenv("AERIAL_GHCR_TOKEN_UPSTREAM", upstream.URL+"/token")
	t.Setenv("AERIAL_GITHUB_MCP_UPSTREAM", upstream.URL+"/mcp")

	const pat = "dummy-proxy-pat"
	// base64("x-access-token:dummy-proxy-pat"), derived by hand.
	const gitBasic = "Basic eC1hY2Nlc3MtdG9rZW46ZHVtbXktcHJveHktcGF0"

	tests := []struct {
		name       string
		cfg        *config.Config
		method     string
		target     string
		remoteAddr string
		headers    map[string]string
		body       string
		wantStatus int
		wantSubstr string
		wantEcho   *upstreamEcho
	}{
		{
			name: "api injects token auth and passes query", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-api/repos/org/repo/pulls?state=open&per_page=5", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: "token dummy-proxy-pat", Path: "/repos/org/repo/pulls", Query: "state=open&per_page=5", Method: http.MethodGet},
		},
		{
			name: "api strips client authorization and forwards other headers", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-api/user", remoteAddr: "[::1]:5000",
			headers:    map[string]string{"Authorization": "token client-supplied", "X-Github-Api-Version": "2022-11-28"},
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: "token dummy-proxy-pat", Path: "/user", APIVersion: "2022-11-28", Method: http.MethodGet},
		},
		{
			name: "git injects basic auth and forwards body", cfg: cfgWithPAT(pat), method: http.MethodPost,
			target: "/internal/github-git/org/repo.git/git-upload-pack", remoteAddr: "127.0.0.1:5000",
			headers:    map[string]string{"Authorization": "Basic Y2xpZW50OmNsaWVudA=="},
			body:       "0000PACK",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: gitBasic, Path: "/org/repo.git/git-upload-pack", Method: http.MethodPost, Body: "0000PACK"},
		},
		{
			name: "git passes service query", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-git/org/repo.git/info/refs?service=git-receive-pack", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: gitBasic, Path: "/org/repo.git/info/refs", Query: "service=git-receive-pack", Method: http.MethodGet},
		},
		{
			name: "ghcr token forwards read-only pull scope", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial-sidecar-vision:pull&service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			headers:    map[string]string{"Authorization": "token client-token", "X-Custom": "val"},
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: gitBasic, Path: "/token", Query: "scope=repository%3Aazylman%2Faerial-sidecar-vision%3Apull&service=ghcr.io%2Ftoken", Method: http.MethodGet},
		},
		{
			name: "ghcr token supports ghcr.io service", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial:pull&service=ghcr.io", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: gitBasic, Path: "/token", Query: "scope=repository%3Aazylman%2Faerial%3Apull&service=ghcr.io", Method: http.MethodGet},
		},
		{
			name: "ghcr token missing scope rejected", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token?service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusForbidden, wantSubstr: "Scope is required",
		},
		{
			name: "ghcr token wrong subpath rejected", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token/extra?scope=repository:azylman/aerial:pull&service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusForbidden, wantSubstr: "Forbidden path",
		},
		{
			name: "ghcr token non-pull scope rejected", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial:push&service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusForbidden, wantSubstr: "Unauthorized scope",
		},
		{
			name: "ghcr token invalid service rejected", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial:pull&service=docker.io", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusForbidden, wantSubstr: "Invalid or unauthorized service",
		},
		{
			name: "ghcr token method not allowed for post", cfg: cfgWithPAT(pat), method: http.MethodPost,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial:pull&service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusMethodNotAllowed, wantSubstr: "Method not allowed",
		},
		{
			name: "ghcr token missing PAT returns 503", cfg: cfgWithPAT(""), method: http.MethodGet,
			target: "/internal/github-ghcr-token?scope=repository:azylman/aerial:pull&service=ghcr.io/token", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
		{
			name: "api missing PAT returns 503", cfg: cfgWithPAT(""), method: http.MethodGet,
			target: "/internal/github-api/user", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
		{
			name: "git nil config returns 503", cfg: nil, method: http.MethodGet,
			target: "/internal/github-git/org/repo.git/info/refs", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
		{
			name: "git config without snapshot returns 503", cfg: &config.Config{}, method: http.MethodGet,
			target: "/internal/github-git/org/repo.git/info/refs", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
		{
			name: "mcp forwards post with bearer auth and strips client auth", cfg: cfgWithPAT(pat), method: http.MethodPost,
			target: "/internal/github-mcp", remoteAddr: "127.0.0.1:5000",
			headers:    map[string]string{"Authorization": "Bearer client-supplied", "X-Github-Api-Version": "2022-11-28"},
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: "Bearer dummy-proxy-pat", Path: "/mcp", APIVersion: "2022-11-28", Method: http.MethodPost, Body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`},
		},
		{
			name: "mcp forwards get with query and trailing slash", cfg: cfgWithPAT(pat), method: http.MethodGet,
			target: "/internal/github-mcp/?session=abc", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: "Bearer dummy-proxy-pat", Path: "/mcp", Query: "session=abc", Method: http.MethodGet},
		},
		{
			name: "mcp forwards delete", cfg: cfgWithPAT(pat), method: http.MethodDelete,
			target: "/internal/github-mcp", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusOK,
			wantEcho:   &upstreamEcho{Auth: "Bearer dummy-proxy-pat", Path: "/mcp", Method: http.MethodDelete},
		},
		{
			name: "mcp rejects unexpected subpath with 404", cfg: cfgWithPAT(pat), method: http.MethodPost,
			target: "/internal/github-mcp/extra", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "mcp missing PAT returns 503", cfg: cfgWithPAT(""), method: http.MethodPost,
			target: "/internal/github-mcp", remoteAddr: "127.0.0.1:5000",
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mountProxyRoutes(mux, tc.cfg)
			checkProxyResponse(t, mux, tc.method, tc.target, tc.remoteAddr, tc.body, tc.headers, tc.wantStatus, tc.wantSubstr, tc.wantEcho)
		})
	}
}

// mountProxyRoutes mounts the handlers the way egress-proxy's server does.
func mountProxyRoutes(mux *http.ServeMux, cfg *config.Config) {
	mux.Handle(APIPrefix, APIHandler(cfg))
	mux.Handle(GitPrefix, GitHandler(cfg))
	mux.Handle(GHCRTokenPrefix, GHCRTokenHandler(cfg))
	mux.Handle(GHCRTokenPrefix+"/", GHCRTokenHandler(cfg))
	mux.Handle(MCPPrefix, MCPHandler(cfg))
	mux.Handle(MCPPrefix+"/", MCPHandler(cfg))
}

func checkProxyResponse(t *testing.T, handler http.Handler, method, target, remoteAddr, body string, headers map[string]string, wantStatus int, wantSubstr string, wantEcho *upstreamEcho) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, wantStatus, rec.Code, "status (body: %s)", rec.Body.String())
	if wantSubstr != "" {
		require.Contains(t, rec.Body.String(), wantSubstr, "body")
	}
	if wantEcho == nil {
		return
	}
	assert.Equal(t, "echo", rec.Header().Get("X-Upstream"), "X-Upstream header")
	var got upstreamEcho
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got), "decode upstream echo (body: %s)", rec.Body.String())
	assert.Equal(t, *wantEcho, got, "upstream saw")
}

func TestAPIHandler(t *testing.T) {
	runProxyHandlerErrors(t, "GITHUB_API_URL", "/internal/github-api/user", APIHandler)
}

func TestGHCRTokenHandler(t *testing.T) {
	runProxyHandlerErrors(t, "AERIAL_GHCR_TOKEN_UPSTREAM", "/internal/github-ghcr-token?scope=repository:azylman/aerial:pull&service=ghcr.io/token", GHCRTokenHandler)
}

func TestMCPHandler(t *testing.T) {
	runProxyHandlerErrors(t, "AERIAL_GITHUB_MCP_UPSTREAM", "/internal/github-mcp", MCPHandler)

	t.Run("streams SSE chunks", func(t *testing.T) {
		sseUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer dummy-proxy-pat", r.Header.Get("Authorization"))
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)
			_, _ = io.WriteString(w, "event: message\ndata: {\"id\":1}\n\n")
			flusher.Flush()
			_, _ = io.WriteString(w, "event: message\ndata: {\"id\":2}\n\n")
			flusher.Flush()
		}))
		t.Cleanup(sseUpstream.Close)
		t.Setenv("AERIAL_GITHUB_MCP_UPSTREAM", sseUpstream.URL+"/mcp")

		req := httptest.NewRequest(http.MethodPost, MCPPrefix, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		rec := httptest.NewRecorder()
		MCPHandler(cfgWithPAT("dummy-proxy-pat"))(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
		assert.True(t, rec.Flushed)
		assert.Equal(t, "event: message\ndata: {\"id\":1}\n\nevent: message\ndata: {\"id\":2}\n\n", rec.Body.String())
	})
}

func runProxyHandlerErrors(t *testing.T, envVar, reqPath string, getHandler func(cfg *config.Config) http.HandlerFunc) {
	t.Helper()
	tests := []struct {
		name       string
		upstream   string
		wantStatus int
		wantSubstr string
	}{
		{name: "unreachable upstream returns 502", upstream: "http://127.0.0.1:0", wantStatus: http.StatusBadGateway, wantSubstr: "Upstream proxy error"},
		{name: "unparseable upstream returns 500", upstream: "http://bad host", wantStatus: http.StatusInternalServerError, wantSubstr: "Failed to create proxy request"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envVar, tc.upstream)
			req := httptest.NewRequest(http.MethodGet, reqPath, http.NoBody)
			rec := httptest.NewRecorder()
			getHandler(cfgWithPAT("dummy-proxy-pat"))(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "status (body: %s)", rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.wantSubstr, "body")
		})
	}
}

type nonFlusherWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (n *nonFlusherWriter) Header() http.Header {
	if n.header == nil {
		n.header = make(http.Header)
	}
	return n.header
}
func (n *nonFlusherWriter) Write(b []byte) (int, error) { return n.buf.Write(b) }
func (n *nonFlusherWriter) WriteHeader(code int)        { n.code = code }

type failingWriter struct{ nonFlusherWriter }

func (*failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (*failingWriter) Flush()                    {}

func TestStreamResponse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		w          http.ResponseWriter
		status     int
		body       string
		wantBody   string
		wantCustom string
	}{
		{name: "flusher copies body and drops hop headers", w: httptest.NewRecorder(), status: http.StatusCreated, body: "hello proxy", wantBody: "hello proxy", wantCustom: "val"},
		{name: "non-flusher copies body", w: &nonFlusherWriter{}, status: http.StatusOK, body: "plain copy", wantBody: "plain copy", wantCustom: "val"},
		{name: "write failure stops copy", w: &failingWriter{}, status: http.StatusOK, body: "lost", wantBody: "", wantCustom: "val"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp := &http.Response{
				StatusCode: tc.status,
				Header:     http.Header{"X-Custom": []string{"val"}, "Connection": []string{"close"}, "Transfer-Encoding": []string{"chunked"}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			StreamResponse(tc.w, resp)

			var gotCode int
			var gotBody string
			switch w := tc.w.(type) {
			case *httptest.ResponseRecorder:
				gotCode, gotBody = w.Code, w.Body.String()
			case *failingWriter:
				gotCode, gotBody = w.code, w.buf.String()
			case *nonFlusherWriter:
				gotCode, gotBody = w.code, w.buf.String()
			}
			require.Equal(t, tc.status, gotCode, "code")
			require.Equal(t, tc.wantBody, gotBody, "body")
			h := tc.w.Header()
			require.Equal(t, tc.wantCustom, h.Get("X-Custom"), "unexpected headers: %v", h)
			require.Empty(t, h.Get("Connection"), "unexpected headers: %v", h)
			require.Empty(t, h.Get("Transfer-Encoding"), "unexpected headers: %v", h)
		})
	}
}

const proxySecret = "dummy-proxy-secret-value"

func pktFixture(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// receivePackBody builds a one-ref push whose pack holds one object per blob.
func receivePackBody(caps string, blobs ...string) []byte {
	return receivePackRefBody("refs/heads/feat/test", caps, blobs...)
}

func receivePackRefBody(ref, caps string, blobs ...string) []byte {
	var buf bytes.Buffer
	buf.WriteString(pktFixture(strings.Repeat("0", 40) + " " + strings.Repeat("a", 40) + " " + ref + "\x00" + caps + "\n"))
	buf.WriteString("0000PACK")
	buf.Write([]byte{0, 0, 0, 2, 0, 0, 0, byte(len(blobs))})
	for _, blob := range blobs {
		size := len(blob)
		c := byte(3<<4) | byte(size&0x0f)
		for size >>= 4; size > 0; size >>= 7 {
			buf.WriteByte(c | 0x80)
			c = byte(size & 0x7f)
		}
		buf.WriteByte(c)
		zw := zlib.NewWriter(&buf)
		if _, err := zw.Write([]byte(blob)); err != nil {
			panic(err)
		}
		if err := zw.Close(); err != nil {
			panic(err)
		}
	}
	buf.Write(make([]byte, 20))
	return buf.Bytes()
}

func jsonLossy(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	var out string
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return out
}

func gzipped(b []byte) string {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.String()
}

type scanWriteTestCase struct {
	name        string
	method      string
	target      string
	encoding    string
	body        string
	wantStatus  int
	wantEcho    bool
	wantBody    string
	wantSubstrs []string
}

func runScanWriteCase(t *testing.T, tc scanWriteTestCase) {
	t.Helper()
	mux := http.NewServeMux()
	mountProxyRoutes(mux, cfgWithPAT("dummy-proxy-pat"))
	req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
	req.RemoteAddr = "127.0.0.1:5000"
	if tc.encoding != "" {
		req.Header.Set("Content-Encoding", tc.encoding)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, tc.wantStatus, rec.Code, "status (body: %q)", rec.Body.String())
	require.Equal(t, tc.wantEcho, rec.Header().Get("X-Upstream") == "echo", "forwarded (body: %q)", rec.Body.String())
	if tc.wantEcho {
		var echo upstreamEcho
		// The echo upstream JSON-encodes the body, which maps invalid UTF-8
		// bytes to U+FFFD; apply the same mapping to the expectation.
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &echo), "decode upstream body")
		require.Equal(t, jsonLossy(tc.wantBody), echo.Body, "upstream body")
	}
	for _, s := range tc.wantSubstrs {
		assert.Contains(t, rec.Body.String(), s, "body")
	}
	if !tc.wantEcho {
		assert.NotContains(t, rec.Body.String(), proxySecret, "rejection leaked the raw secret")
	}
}

func TestScanWrites(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	sameMaskSecret := "du-different-token-secret-value"
	shortSecret := "shrt"
	nestedPass := "dbpass1234"
	connURL := "postgres://user:dbpass1234@localhost:5432/db"
	sanitizer.RegisterSensitiveTokens(proxySecret, sameMaskSecret, shortSecret, connURL, nestedPass)
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	origSharedSecrets := config.SharedSecretsPath
	tmpSecrets := t.TempDir()
	config.SharedSecretsPath = tmpSecrets
	t.Cleanup(func() {
		config.SharedSecretsPath = origSharedSecrets
	})
	require.NoError(t, os.WriteFile(filepath.Join(tmpSecrets, "GITHUB_WEBHOOK_SECRET"), []byte(proxySecret), 0o600), "write secret file")

	upstream := newEchoUpstream(t)
	t.Setenv("GITHUB_API_URL", upstream.URL)
	t.Setenv("AERIAL_GITHUB_GIT_UPSTREAM", upstream.URL)

	cleanPush := string(receivePackBody("report-status side-band-64k", "hello\n"))
	secretBlob := "key: " + proxySecret + "\n"
	contentsBody := `{"message":"add","content":"` + base64.StdEncoding.EncodeToString([]byte(secretBlob)) + `"}`

	tests := []scanWriteTestCase{
		{
			name: "clean push forwarded with original bytes", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			body: cleanPush, wantStatus: http.StatusOK, wantEcho: true, wantBody: cleanPush,
		},
		{
			name: "direct push to refs/heads/main rejected", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			body: string(receivePackRefBody("refs/heads/main", "report-status side-band-64k", "hello\n")), wantStatus: http.StatusOK,
			wantSubstrs: []string{"ng refs/heads/main secret scan blocked push: refs/heads/main [DirectMainPush]", "direct push to refs/heads/main is prohibited"},
		},
		{
			name: "secret push rejected over side-band", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			body: string(receivePackBody("report-status side-band-64k", secretBlob)), wantStatus: http.StatusOK,
			wantSubstrs: []string{"\x02secret scan blocked push: blob ", "[InfisicalSecret]", "sample du***ue", "\x01000eunpack ok\n", "ng refs/heads/feat/test secret scan blocked push"},
		},
		{
			name: "secret push rejected over small side-band", method: http.MethodPost, target: "/internal/github-git/acme/repo/git-receive-pack",
			body: string(receivePackBody("report-status side-band", secretBlob)), wantStatus: http.StatusOK,
			wantSubstrs: []string{"\x02secret scan blocked push", "\x01000eunpack ok\n"},
		},
		{
			name: "secret push rejected without side-band", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			body: string(receivePackBody("report-status", secretBlob)), wantStatus: http.StatusOK,
			wantSubstrs: []string{"000eunpack ok\n", "ng refs/heads/feat/test secret scan blocked push: blob "},
		},
		{
			name: "gzip secret push decoded and rejected", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			encoding: "gzip", body: gzipped(receivePackBody("report-status", secretBlob)), wantStatus: http.StatusOK,
			wantSubstrs: []string{"ng refs/heads/feat/test secret scan blocked push"},
		},
		{
			name: "corrupt pack fails closed", method: http.MethodPost, target: "/internal/github-git/acme/private-repo.git/git-receive-pack",
			body: pktFixture(strings.Repeat("0", 40)+" "+strings.Repeat("a", 40)+" refs/heads/feat/test\x00report-status\n") + "0000PACKjunk", wantStatus: http.StatusOK,
			wantSubstrs: []string{"ng refs/heads/feat/test secret scan failed: missing PACK header"},
		},
		{
			name: "malformed receive-pack is 400", method: http.MethodPost, target: "/internal/github-git/acme/repo.git/git-receive-pack",
			body: "zz", wantStatus: http.StatusBadRequest, wantSubstrs: []string{"malformed receive-pack request"},
		},
		{
			name: "push path without repo is 400", method: http.MethodPost, target: "/internal/github-git/git-receive-pack",
			body: cleanPush, wantStatus: http.StatusBadRequest, wantSubstrs: []string{"cannot determine repository"},
		},
		{
			name: "bad gzip is rejected", method: http.MethodPost, target: "/internal/github-git/acme/repo.git/git-receive-pack",
			encoding: "gzip", body: "not gzip", wantStatus: http.StatusRequestEntityTooLarge, wantSubstrs: []string{"decode gzip body"},
		},
		{
			name: "issue comment secret rejected", method: http.MethodPost, target: "/internal/github-api/repos/acme/private-repo/issues/1/comments",
			body: `{"body":"` + proxySecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{`"category":"InfisicalSecret"`, "du***ue"},
		},
		{
			name: "contents put decodes base64", method: http.MethodPut, target: "/internal/github-api/repos/acme/private-repo/contents/docs/key.md",
			body: contentsBody, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"docs/key.md:1 [InfisicalSecret]"},
		},
		{
			name: "utf-8 blob create rejected", method: http.MethodPost, target: "/internal/github-api/repos/acme/repo/git/blobs",
			body: `{"content":"` + proxySecret + `","encoding":"utf-8"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "graphql gets value match", method: http.MethodPost, target: "/internal/github-api/graphql",
			body: `{"query":"` + proxySecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"request body:1 [InfisicalSecret]"},
		},
		{
			name: "gzip api body decoded and rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/repo/pulls/2",
			encoding: "gzip", body: gzipped([]byte(`{"body":"` + proxySecret + `"}`)), wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "bad gzip api body rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/repo/pulls/2",
			encoding: "gzip", body: "nope", wantStatus: http.StatusRequestEntityTooLarge, wantSubstrs: []string{"decode gzip body"},
		},
		{
			name: "clean api write forwarded", method: http.MethodPatch, target: "/internal/github-api/repos/acme/repo/pulls/2",
			body: `{"title":"hi"}`, wantStatus: http.StatusOK, wantEcho: true, wantBody: `{"title":"hi"}`,
		},
		{
			name: "webhook config patch with allowlisted secret forwarded", method: http.MethodPatch, target: "/internal/github-api/repos/acme/private-repo/hooks/123/config",
			body: `{"secret":"` + proxySecret + `"}`, wantStatus: http.StatusOK, wantEcho: true, wantBody: `{"secret":"` + proxySecret + `"}`,
		},
		{
			name: "secret with same mask as allowlisted secret is rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/private-repo/hooks/123/config",
			body: `{"secret":"` + sameMaskSecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "same mask secret alongside allowlisted secret is rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/private-repo/hooks/123/config",
			body: `{"secret":"` + proxySecret + `","other":"` + sameMaskSecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "unrelated short secret on allowlisted route is rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/private-repo/hooks/123/config",
			body: `{"secret":"` + shortSecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "nested secret on allowlisted route is rejected", method: http.MethodPatch, target: "/internal/github-api/repos/acme/private-repo/hooks/123/config",
			body: `{"password":"` + nestedPass + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "wildcard pattern webhook config patch forwarded", method: http.MethodPatch, target: "/internal/github-api/repos/org/repo/hooks/123/config",
			body: `{"secret":"` + proxySecret + `"}`, wantStatus: http.StatusOK, wantEcho: true, wantBody: `{"secret":"` + proxySecret + `"}`,
		},
		{
			name: "repo with hash rejected from secret exemption", method: http.MethodPatch, target: "/internal/github-api/repos/org/repo%23/hooks",
			body: `{"description":"` + proxySecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "repo with question mark rejected from secret exemption", method: http.MethodPatch, target: "/internal/github-api/repos/org/repo%3F/hooks",
			body: `{"description":"` + proxySecret + `"}`, wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runScanWriteCase(t, tc)
		})
	}
}

func TestScanMCPCalls(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	sanitizer.RegisterSensitiveTokens(proxySecret)
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	upstream := newEchoUpstream(t)
	t.Setenv("AERIAL_GITHUB_MCP_UPSTREAM", upstream.URL+"/mcp")

	tests := []scanWriteTestCase{
		{
			name: "mcp tools/call with secret rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_issue_comment","arguments":{"body":"` + proxySecret + `"}}}`,
			wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "mcp tools/call clean workflow dispatch forwarded", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":"run_workflow","workflow_id":"deploy.yml"}}}`,
			wantStatus: http.StatusOK, wantEcho: true,
			wantBody: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":"run_workflow","workflow_id":"deploy.yml"}}}`,
		},
		{
			name: "mcp tools/call destructive actions_run_trigger method blocked", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":"cancel_workflow_run","run_id":42}}}`,
			wantStatus: http.StatusForbidden, wantSubstrs: []string{"actions_run_trigger method cancel_workflow_run is blocked"},
		},
		{
			name: "mcp tools/call legacy destructive actions tool blocked", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"delete_workflow_run_logs","arguments":{"run_id":42}}}`,
			wantStatus: http.StatusForbidden, wantSubstrs: []string{"tool delete_workflow_run_logs is blocked"},
		},
		{
			name: "mcp bad gzip rejected", method: http.MethodPost, target: "/internal/github-mcp",
			encoding: "gzip", body: "not gzip", wantStatus: http.StatusRequestEntityTooLarge, wantSubstrs: []string{"decode gzip body"},
		},
		{
			name: "mcp batch destructive actions call blocked", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":"cancel_workflow_run","run_id":42}}}]`,
			wantStatus: http.StatusForbidden, wantSubstrs: []string{"actions_run_trigger method cancel_workflow_run is blocked"},
		},
		{
			name: "mcp batch with secret rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `[{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_issue_comment","arguments":{"body":"` + proxySecret + `"}}}]`,
			wantStatus: http.StatusUnprocessableEntity, wantSubstrs: []string{"InfisicalSecret"},
		},
		{
			name: "mcp case-variant envelope method key rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"ping","params":{"name":"cancel_workflow_run"}}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"duplicate or case-variant JSON key"},
		},
		{
			name: "mcp case-variant actions_run_trigger method key rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":"cancel_workflow_run","Method":"run_workflow","run_id":42}}}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"duplicate or case-variant JSON key"},
		},
		{
			name: "mcp malformed json rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `not-json`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid JSON-RPC payload"},
		},
		{
			name: "mcp empty body rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `   `,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"empty JSON-RPC payload"},
		},
		{
			name: "mcp empty batch rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `[]`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid JSON-RPC batch"},
		},
		{
			name: "mcp trailing json token rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/list"} {}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"unexpected trailing JSON token"},
		},
		{
			name: "mcp non-object json rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `123`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"expected JSON object"},
		},
		{
			name: "mcp response without method forwarded", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"result":{}}`,
			wantStatus: http.StatusOK, wantEcho: true,
			wantBody: `{"jsonrpc":"2.0","id":1,"result":{}}`,
		},
		{
			name: "mcp non-string method rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":123}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid JSON-RPC method"},
		},
		{
			name: "mcp tools/call missing params rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call"}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"tools/call missing params"},
		},
		{
			name: "mcp tools/call non-object params rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":123}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid tools/call params"},
		},
		{
			name: "mcp tools/call non-string name rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":123}}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid tools/call name"},
		},
		{
			name: "mcp actions_run_trigger non-object arguments rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":123}}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid actions_run_trigger arguments"},
		},
		{
			name: "mcp actions_run_trigger non-string method rejected", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"method":123}}}`,
			wantStatus: http.StatusBadRequest, wantSubstrs: []string{"invalid actions_run_trigger method"},
		},
		{
			name: "mcp actions_run_trigger without method forwarded", method: http.MethodPost, target: "/internal/github-mcp",
			body:       `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"workflow_id":"deploy.yml"}}}`,
			wantStatus: http.StatusOK, wantEcho: true,
			wantBody: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"actions_run_trigger","arguments":{"workflow_id":"deploy.yml"}}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runScanWriteCase(t, tc)
		})
	}
}

func TestAllowedSecretValues(t *testing.T) {
	origShared := config.SharedSecretsPath
	tmp := t.TempDir()
	config.SharedSecretsPath = tmp
	t.Cleanup(func() { config.SharedSecretsPath = origShared })

	require.NoError(t, os.WriteFile(filepath.Join(tmp, "CASE_INSENSITIVE_KEY"), []byte("case-secret-value-9999"), 0o600), "write")

	cfg := config.NewFromData(&config.ConfigData{
		PushScan: config.PushScanConfig{
			SecretAllowlist: []string{
				"acme/widgets:hooks:case_insensitive_key",
				"acme/widgets:hooks:MISSING_KEY",
			},
		},
	})

	got := allowedSecretValues(cfg, "acme", "widgets", "hooks")
	want := []string{"case-secret-value-9999"}
	require.Equal(t, want, got, "allowedSecretValues()")
}

func TestAPIFetcher(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/widgets/git/blobs/b64":
			_, _ = io.WriteString(w, `{"content":"aGVs\nbG8K","encoding":"base64"}`)
		case "/repos/acme/widgets/git/blobs/utf8":
			_, _ = io.WriteString(w, `{"content":"plain","encoding":"utf-8"}`)
		case "/repos/acme/widgets/git/trees/t1":
			_, _ = io.WriteString(w, `{"tree":[{"mode":"100644","path":"a.txt","sha":"1111111111111111111111111111111111111111"},{"mode":"040000","path":"d","sha":"2222222222222222222222222222222222222222"}]}`)
		case "/repos/acme/widgets/git/trees/bad":
			_, _ = io.WriteString(w, `{"tree":[{"mode":"100644","path":"a.txt","sha":"zz"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name     string
		base     string
		sha      string
		wantType string
		wantData string
		wantErr  string
	}{
		{name: "base64 blob", base: srv.URL, sha: "b64", wantType: "blob", wantData: "hello\n"},
		{name: "utf-8 blob", base: srv.URL, sha: "utf8", wantType: "blob", wantData: "plain"},
		{
			name: "tree rebuilt from json", base: srv.URL, sha: "t1", wantType: "tree",
			wantData: "100644 a.txt\x00" + strings.Repeat("\x11", 20) + "40000 d\x00" + strings.Repeat("\x22", 20),
		},
		{name: "invalid tree sha", base: srv.URL, sha: "bad", wantErr: "invalid sha"},
		{name: "unknown object", base: srv.URL, sha: "missing", wantErr: "GitHub API returned 404"},
		{name: "transport error", base: "http://127.0.0.1:0", sha: "b64", wantErr: "connect"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			typ, data, err := apiFetcher{base: tc.base, pat: "p"}.Fetch(t.Context(), "acme", "widgets", tc.sha)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			require.Equal(t, tc.wantType, typ, "type")
			require.Equal(t, tc.wantData, string(data), "data")
		})
	}
}

func TestVisibilityCacheIsPublic(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/open":
			_, _ = io.WriteString(w, `{"private":false}`)
		case "/repos/acme/closed":
			_, _ = io.WriteString(w, `{"private":true}`)
		case "/repos/acme/nofield":
			_, _ = io.WriteString(w, `{}`)
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name string
		repo string
		want bool
	}{
		{name: "public repo", repo: "open", want: true},
		{name: "private repo", repo: "closed", want: false},
		{name: "private repo served from cache", repo: "closed", want: false},
		{name: "missing field treated as public", repo: "nofield", want: true},
		{name: "lookup error treated as public", repo: "broken", want: true},
	}
	cache := &visibilityCache{entries: map[string]visibilityEntry{}}
	for _, tc := range tests {
		assert.Equal(t, tc.want, cache.isPublic(t.Context(), srv.URL, "acme", tc.repo, "p"), "%s: isPublic", tc.name)
	}
}

type stubTokenSource struct {
	mu          sync.Mutex
	tok         string
	src         string
	err         error
	invalidated []string
}

func (s *stubTokenSource) Token(context.Context) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tok, s.src, s.err
}

func (s *stubTokenSource) Invalidate(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidated = append(s.invalidated, v)
}

func TestTokenSourceHandlers(t *testing.T) {
	var upstreamStatus int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if upstreamStatus != 0 {
			w.WriteHeader(upstreamStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(upstreamEcho{
			Auth: r.Header.Get("Authorization"),
			Path: r.URL.Path,
		})
	}))
	t.Cleanup(upstream.Close)

	t.Setenv("GITHUB_API_URL", upstream.URL)
	t.Setenv("AERIAL_GITHUB_GIT_UPSTREAM", upstream.URL)
	t.Setenv("AERIAL_GHCR_TOKEN_UPSTREAM", upstream.URL+"/token")
	t.Setenv("AERIAL_GITHUB_MCP_UPSTREAM", upstream.URL+"/mcp")

	// base64("x-access-token:ghs_app_tok") = eC1hY2Nlc3MtdG9rZW46Z2hzX2FwcF90b2s=
	// base64("x-access-token:ghp_static_pat") = eC1hY2Nlc3MtdG9rZW46Z2hwX3N0YXRpY19wYXQ=
	tests := []struct {
		name           string
		target         string
		method         string
		tok            string
		src            string
		upstreamStatus int
		wantStatus     int
		wantAuth       string
		wantInvalidate bool
	}{
		{
			name: "api uses app token", target: "/internal/github-api/user", method: http.MethodGet,
			tok: "ghs_app_tok", src: githubauth.SourceApp, wantStatus: http.StatusOK, wantAuth: "token ghs_app_tok",
		},
		{
			name: "git uses app token", target: "/internal/github-git/org/repo.git/info/refs", method: http.MethodGet,
			tok: "ghs_app_tok", src: githubauth.SourceApp, wantStatus: http.StatusOK, wantAuth: "Basic eC1hY2Nlc3MtdG9rZW46Z2hzX2FwcF90b2s=",
		},
		{
			name: "mcp uses app token", target: "/internal/github-mcp", method: http.MethodPost,
			tok: "ghs_app_tok", src: githubauth.SourceApp, wantStatus: http.StatusOK, wantAuth: "Bearer ghs_app_tok",
		},
		{
			name: "ghcr stays strictly on PAT", target: "/internal/github-ghcr-token?service=ghcr.io&scope=repository:org/app:pull", method: http.MethodGet,
			tok: "ghs_app_tok", src: githubauth.SourceApp, wantStatus: http.StatusOK, wantAuth: "Basic eC1hY2Nlc3MtdG9rZW46Z2hwX3N0YXRpY19wYXQ=",
		},
		{
			name: "api 401 invalidates app token", target: "/internal/github-api/user", method: http.MethodGet,
			tok: "ghs_app_tok", src: githubauth.SourceApp, upstreamStatus: http.StatusUnauthorized,
			wantStatus: http.StatusUnauthorized, wantInvalidate: true,
		},
		{
			name: "mcp 401 invalidates app token", target: "/internal/github-mcp", method: http.MethodPost,
			tok: "ghs_app_tok", src: githubauth.SourceApp, upstreamStatus: http.StatusUnauthorized,
			wantStatus: http.StatusUnauthorized, wantInvalidate: true,
		},
		{
			name: "api 401 does not invalidate PAT", target: "/internal/github-api/user", method: http.MethodGet,
			tok: "ghp_static_pat", src: githubauth.SourcePAT, upstreamStatus: http.StatusUnauthorized,
			wantStatus: http.StatusUnauthorized, wantInvalidate: false,
		},
		{
			name: "empty token returns 503", target: "/internal/github-api/user", method: http.MethodGet,
			tok: "", src: githubauth.SourcePAT, wantStatus: http.StatusServiceUnavailable,
		},
	}

	cfg := cfgWithPAT("ghp_static_pat")
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstreamStatus = tc.upstreamStatus
			stub := &stubTokenSource{tok: tc.tok, src: tc.src}
			mux := http.NewServeMux()
			mux.Handle(APIPrefix, APIHandlerWithTokenSource(cfg, stub))
			mux.Handle(GitPrefix, GitHandlerWithTokenSource(cfg, stub))
			mux.Handle(GHCRTokenPrefix, GHCRTokenHandler(cfg))
			mux.Handle(MCPPrefix, MCPHandlerWithTokenSource(cfg, stub))

			rec := httptest.NewRecorder()
			var reqBody io.Reader = http.NoBody
			if tc.method == http.MethodPost {
				reqBody = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			}
			req := httptest.NewRequest(tc.method, tc.target, reqBody)
			mux.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantAuth != "" {
				var echo upstreamEcho
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &echo))
				assert.Equal(t, tc.wantAuth, echo.Auth)
			}
			if tc.wantInvalidate {
				assert.Equal(t, []string{tc.tok}, stub.invalidated)
			} else {
				assert.Empty(t, stub.invalidated)
			}
		})
	}
}
