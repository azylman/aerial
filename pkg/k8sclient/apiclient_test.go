package k8sclient

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestCA(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, data, 0o600), "write %s", path)
	return path
}

func TestNewAPIServerClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(srv.Close)
	validPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	dir := t.TempDir()
	validCA := writeTestCA(t, dir, "valid.crt", validPEM)
	garbageCA := writeTestCA(t, dir, "garbage.crt", []byte("not pem"))
	base := srv.Client()
	base.Timeout = 7 * time.Second

	tests := []struct {
		name          string
		apiServer     string
		base          *http.Client
		caPath        string
		wantSameBase  bool
		wantTimeout   time.Duration
		wantTransport bool
		wantRootCAs   bool
	}{
		{name: "http server returns base", apiServer: "http://kube.test", base: base, caPath: validCA, wantSameBase: true, wantTimeout: 7 * time.Second},
		{name: "http server nil base gets 15s client", apiServer: "http://kube.test", wantTimeout: 15 * time.Second},
		{name: "empty server nil base gets 15s client", apiServer: "", wantTimeout: 15 * time.Second},
		{name: "https server keeps base timeout and trusts CA", apiServer: srv.URL, base: base, caPath: validCA, wantTimeout: 7 * time.Second, wantTransport: true, wantRootCAs: true},
		{name: "https server nil base gets 15s with CA", apiServer: srv.URL, caPath: validCA, wantTimeout: 15 * time.Second, wantTransport: true, wantRootCAs: true},
		{name: "https server garbage CA leaves default roots", apiServer: srv.URL, base: base, caPath: garbageCA, wantTimeout: 7 * time.Second, wantTransport: true},
		{name: "https server missing CA leaves default roots", apiServer: srv.URL, caPath: filepath.Join(dir, "missing.crt"), wantTimeout: 15 * time.Second, wantTransport: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := NewAPIServerClient(tc.apiServer, tc.base, tc.caPath)
			require.Equal(t, tc.wantSameBase, client == tc.base, "returned base")
			assert.Equal(t, tc.wantTimeout, client.Timeout, "Timeout")
			if tc.wantSameBase {
				return
			}
			transport, ok := client.Transport.(*http.Transport)
			require.Equal(t, tc.wantTransport, ok, "dedicated transport (%T)", client.Transport)
			if !ok {
				return
			}
			assert.NotNil(t, transport.Proxy, "transport proxy")
			assert.NotNil(t, transport.DialContext, "transport dial")
			assert.Equal(t, 90*time.Second, transport.IdleConnTimeout, "transport idle timeout")
			gotRootCAs := transport.TLSClientConfig != nil && transport.TLSClientConfig.RootCAs != nil
			require.Equal(t, tc.wantRootCAs, gotRootCAs, "RootCAs set")
			if !tc.wantRootCAs {
				return
			}
			assertTrustedTLSClient(t, client, transport, srv.URL)
		})
	}
}

func assertTrustedTLSClient(t *testing.T, client *http.Client, transport *http.Transport, url string) {
	t.Helper()
	assert.Equal(t, uint16(tls.VersionTLS12), transport.TLSClientConfig.MinVersion, "MinVersion")
	resp, err := client.Get(url)
	require.NoError(t, err, "GET trusted server")
	resp.Body.Close()
	client.CloseIdleConnections()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, "status")
}

func TestInClusterAPIServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		host string
		port string
		want string
	}{
		{name: "ipv4 host and port", host: "192.0.2.1", port: "443", want: "https://192.0.2.1:443"},
		{name: "ipv6 host and port", host: "2001:db8::1", port: "6443", want: "https://[2001:db8::1]:6443"},
		{name: "trims whitespace", host: "  kubernetes.default.svc \n", port: "\t443 ", want: "https://kubernetes.default.svc:443"},
		{name: "missing host", host: "   ", port: "443", want: ""},
		{name: "missing port", host: "192.0.2.1", port: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, InClusterAPIServer(tc.host, tc.port), "InClusterAPIServer(%q, %q)", tc.host, tc.port)
		})
	}
}

func TestAPIStatusErrorAndIsNotFound(t *testing.T) {
	t.Parallel()

	notFoundErr := &APIStatusError{StatusCode: http.StatusNotFound, Method: http.MethodGet, Path: "/api/v1/pods/missing", Body: `{"reason":"NotFound"}`}
	emptyBodyErr := &APIStatusError{StatusCode: http.StatusBadGateway, Method: http.MethodPost, Path: "/api/v1/nodes"}

	assert.EqualError(t, notFoundErr, `kube GET /api/v1/pods/missing returned status 404: {"reason":"NotFound"}`)
	assert.EqualError(t, emptyBodyErr, "kube POST /api/v1/nodes returned status 502")

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "direct 404", err: notFoundErr, want: true},
		{name: "wrapped 404", err: fmt.Errorf("fetch pod: %w", notFoundErr), want: true},
		{name: "non-404 status", err: emptyBodyErr, want: false},
		{name: "other error", err: errors.New("boom"), want: false},
		{name: "nil error", err: nil, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsNotFound(tc.err), "IsNotFound(%v)", tc.err)
		})
	}
}

type capturedRequest struct {
	method      string
	accept      string
	contentType string
	auth        string
	body        string
}

type testRoute struct {
	status int
	body   string
}

func newDoJSONTestServer(t *testing.T, routes map[string]testRoute, captured *capturedRequest) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if captured != nil {
			*captured = capturedRequest{
				method:      r.Method,
				accept:      r.Header.Get("Accept"),
				contentType: r.Header.Get("Content-Type"),
				auth:        r.Header.Get("Authorization"),
				body:        string(raw),
			}
		}
		route, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.WriteHeader(route.status)
		if route.body != "" {
			_, err := io.WriteString(w, route.body)
			assert.NoError(t, err, "write response")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDoJSON_Success(t *testing.T) {
	t.Parallel()

	routes := map[string]testRoute{
		"/ok":      {status: http.StatusOK, body: `{"ok":true}`},
		"/created": {status: http.StatusCreated, body: `{"created":true}`},
		"/large":   {status: http.StatusOK, body: "0123456789abcdef"},
	}

	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		token       string
		body        []byte
		maxBytes    int64
		wantBody    string
		wantAuth    string
	}{
		{
			name:        "post with headers and body",
			method:      http.MethodPost,
			path:        "/created",
			contentType: "application/merge-patch+json",
			token:       "secret-tok",
			body:        []byte(`{"a":1}`),
			wantBody:    `{"created":true}`,
			wantAuth:    "Bearer secret-tok",
		},
		{
			name:     "get nil body omits optional headers",
			method:   http.MethodGet,
			path:     "/ok",
			wantBody: `{"ok":true}`,
		},
		{
			name:     "maxBytes bounds response body",
			method:   http.MethodGet,
			path:     "/large",
			maxBytes: 6,
			wantBody: "012345",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var captured capturedRequest
			srv := newDoJSONTestServer(t, routes, &captured)
			got, err := DoJSON(context.Background(), srv.Client(), tc.method, srv.URL+tc.path, tc.contentType, tc.token, tc.body, tc.maxBytes)
			require.NoError(t, err, "DoJSON()")
			assert.Equal(t, tc.wantBody, string(got), "body")
			want := capturedRequest{method: tc.method, accept: "application/json", contentType: tc.contentType, auth: tc.wantAuth, body: string(tc.body)}
			assert.Equal(t, want, captured, "captured request")
		})
	}
}

func TestDoJSON_Errors(t *testing.T) {
	t.Parallel()

	srv := newDoJSONTestServer(t, map[string]testRoute{
		"/notfound": {status: http.StatusNotFound, body: "  pod not found\n"},
		"/longerr":  {status: http.StatusInternalServerError, body: strings.Repeat("x", 600)},
		"/emptyerr": {status: http.StatusServiceUnavailable},
	}, nil)

	statusTests := []struct {
		name         string
		method       string
		pathAndQuery string
		wantStatus   int
		wantPath     string
		wantBody     string
		wantNotFound bool
	}{
		{
			name:         "404 strips query string",
			method:       http.MethodGet,
			pathAndQuery: "/notfound?token=secret",
			wantStatus:   http.StatusNotFound,
			wantPath:     "/notfound",
			wantBody:     "pod not found",
			wantNotFound: true,
		},
		{
			name:         "500 truncates body at 512 bytes",
			method:       http.MethodGet,
			pathAndQuery: "/longerr",
			wantStatus:   http.StatusInternalServerError,
			wantPath:     "/longerr",
			wantBody:     strings.Repeat("x", 512) + "...",
		},
		{
			name:         "503 empty body",
			method:       http.MethodDelete,
			pathAndQuery: "/emptyerr",
			wantStatus:   http.StatusServiceUnavailable,
			wantPath:     "/emptyerr",
		},
	}

	for _, tc := range statusTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := DoJSON(context.Background(), srv.Client(), tc.method, srv.URL+tc.pathAndQuery, "", "", nil, 0)
			require.Equal(t, tc.wantNotFound, IsNotFound(err), "IsNotFound(%v)", err)
			var statusErr *APIStatusError
			require.ErrorAs(t, err, &statusErr)
			want := &APIStatusError{StatusCode: tc.wantStatus, Method: tc.method, Path: tc.wantPath, Body: tc.wantBody}
			assert.Equal(t, want, statusErr, "APIStatusError")
		})
	}

	t.Run("transport error wrapped", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("dial tcp: connection refused")
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, boom
		})}
		_, err := DoJSON(context.Background(), client, http.MethodGet, "https://kube.test/api/v1/pods", "", "", nil, 0)
		require.ErrorIs(t, err, boom)
	})

	t.Run("invalid endpoint returns create request error", func(t *testing.T) {
		t.Parallel()
		_, err := DoJSON(context.Background(), nil, http.MethodGet, "://bad-url", "", "", nil, 0)
		require.ErrorContains(t, err, "create request:")
	})

	t.Run("body read error returns read response error", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("read failed")
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       errReadCloser{err: boom},
			}, nil
		})}
		_, err := DoJSON(context.Background(), client, http.MethodGet, "https://kube.test/api/v1/pods", "", "", nil, 0)
		require.ErrorIs(t, err, boom)
	})
}

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (errReadCloser) Close() error               { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
