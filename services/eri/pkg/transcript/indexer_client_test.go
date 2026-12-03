package transcript

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIndexerClientWatermarkDisabled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		baseURL string
	}{
		{name: "empty base url disabled", baseURL: ""},
		{name: "whitespace base url disabled", baseURL: "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewIndexerClient(tc.baseURL, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := c.Watermark(ctx, "aerial", "s1")
			assert.NoError(t, err, "Watermark disabled")
			assert.Equal(t, -1, got, "Watermark disabled")
		})
	}
}

func TestIndexerClientWatermarkRoundTrip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		body    string
		stack   string
		session string
		want    int
		wantErr string
	}{
		{name: "indexed step returned", status: http.StatusOK, body: `{"last_indexed_step":7}`, stack: "aerial", session: "s1", want: 7},
		{name: "zero step", status: http.StatusOK, body: `{"last_indexed_step":0}`, stack: "aerial", session: "s1", want: 0},
		{name: "server error surfaces", status: http.StatusInternalServerError, body: `boom`, stack: "aerial", session: "s1", wantErr: "indexer watermark status 500"},
		{name: "bad json surfaces", status: http.StatusOK, body: `{bad`, stack: "aerial", session: "s1", wantErr: "decode indexer watermark"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotStack, gotSession string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotStack = r.URL.Query().Get("stack")
				gotSession = r.URL.Query().Get("session_id")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := NewIndexerClient(srv.URL, srv.Client())
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := c.Watermark(ctx, tc.stack, tc.session)
			if tc.wantErr != "" {
				require.Error(t, err, "expected error containing %q, got nil", tc.wantErr)
				require.Contains(t, err.Error(), tc.wantErr, "error %q does not contain %q", err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err, "unexpected error")
			assert.Equal(t, tc.stack, gotStack, "stack query")
			assert.Equal(t, tc.session, gotSession, "session_id query")
			assert.Equal(t, tc.want, got, "Watermark")
		})
	}
}

func TestNewIndexerClient_DefaultClientBearerAuth(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("sa-jwt-token-val"), 0o600), "write token file")
	t.Setenv("AERIAL_SA_TOKEN_PATH", tokenFile)

	var capturedAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"last_indexed_step":42}`))
	}))
	defer srv.Close()

	c := NewIndexerClient(srv.URL, nil)
	got, err := c.Watermark(context.Background(), "aerial", "s1")
	require.NoError(t, err, "Watermark() err")
	assert.Equal(t, 42, got, "Watermark()")
	assert.Equal(t, "Bearer sa-jwt-token-val", capturedAuth, "Authorization header")
}
