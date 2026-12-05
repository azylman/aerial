package k8sauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// writeTokenFile writes content to path, failing the test on error.
func writeTokenFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600), "write token file")
}

// tokenErrText returns err's text with path replaced by TOKEN, or "" for a
// nil error.
func tokenErrText(err error, path string) string {
	if err == nil {
		return ""
	}
	return strings.ReplaceAll(err.Error(), path, "TOKEN")
}

func TestTokenSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		initial  string
		nilClock bool
		update   string
		advance  time.Duration
		want     string
		wantErr  string
	}{
		{name: "initial read with nil clock", initial: "tok-1", nilClock: true, want: "tok-1"},
		{name: "cached within reload ttl", initial: "tok-1", update: "tok-2", advance: 30 * time.Second, want: "tok-1"},
		{name: "reloaded after reload ttl", initial: "tok-1", update: "tok-2", advance: 61 * time.Second, want: "tok-2"},
		{name: "missing file", wantErr: "read serviceaccount token from TOKEN: open TOKEN: no such file or directory"},
		{name: "whitespace-only file", initial: "  \t\n  ", wantErr: "serviceaccount token at TOKEN is empty"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "token")
			if tc.initial != "" {
				writeTokenFile(t, path, tc.initial)
			}
			now := time.Date(2026, 11, 20, 1, 0, 0, 0, time.UTC)
			clock := func() time.Time { return now }
			if tc.nilClock {
				clock = nil
			}
			ts := NewTokenSource(path, clock)
			got, err := ts.Token()
			if tc.update != "" {
				require.NoError(t, err, "initial Token()")
				require.Equal(t, tc.initial, got, "initial Token()")
				writeTokenFile(t, path, tc.update)
				now = now.Add(tc.advance)
				got, err = ts.Token()
			}
			require.Equal(t, tc.want, got, "Token() value")
			require.Equal(t, tc.wantErr, tokenErrText(err, path), "Token() error")
		})
	}
}

func TestNewTokenSourcePath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "empty path uses projected token mount", path: "", want: "/var/run/secrets/kubernetes.io/serviceaccount/token"},
		{name: "explicit path kept", path: "/tmp/sa/token", want: "/tmp/sa/token"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, NewTokenSource(tc.path, nil).tokenPath, "tokenPath")
		})
	}
}

func TestServiceAccountTransport_RoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		token    string
		base     http.RoundTripper
		wantAuth string
		wantErr  string
	}{
		{name: "explicit base gets bearer header", token: "valid-sa-jwt", base: &http.Transport{}, wantAuth: "Bearer valid-sa-jwt"},
		{name: "nil base uses default transport", token: "default-base-token", wantAuth: "Bearer default-base-token"},
		{
			name: "missing token fails before sending", base: &http.Transport{},
			wantErr: "k8sauth: obtain serviceaccount token: read serviceaccount token from TOKEN: open TOKEN: no such file or directory",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotAuth := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth <- r.Header.Get("Authorization")
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			path := filepath.Join(t.TempDir(), "token")
			if tc.token != "" {
				writeTokenFile(t, path, tc.token)
			}
			transport := NewServiceAccountTransport(tc.base, path)
			defer (&http.Client{Transport: transport}).CloseIdleConnections()

			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, http.NoBody)
			require.NoError(t, err, "NewRequest")
			resp, err := transport.RoundTrip(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			require.Equal(t, tc.wantErr, tokenErrText(err, path), "RoundTrip() error")
			auth := ""
			select {
			case auth = <-gotAuth:
			default:
			}
			require.Equal(t, tc.wantAuth, auth, "Authorization header")
		})
	}
}

type idleCloseRecorder struct {
	closed bool
}

func (*idleCloseRecorder) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, nil
}

func (r *idleCloseRecorder) CloseIdleConnections() {
	r.closed = true
}

func TestServiceAccountTransport_CloseIdleConnections(t *testing.T) {
	t.Parallel()

	recorder := &idleCloseRecorder{}
	transport := NewServiceAccountTransport(recorder, "/nonexistent")
	client := &http.Client{Transport: transport}
	client.CloseIdleConnections()

	require.True(t, recorder.closed, "expected base transport CloseIdleConnections() to be called")
}
