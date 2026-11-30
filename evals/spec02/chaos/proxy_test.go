package chaos

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStartReverseProxyRoundRobin(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var hits1, hits2 atomic.Int64
	s1 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits1.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("r1"))
	})
	s2 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		hits2.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("r2"))
	})

	proxy, err := StartReverseProxy(ctx, []string{s1.URL, s2.URL})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })
	require.Positive(t, proxy.Port())

	client := s1.Client()
	client.Timeout = 2 * time.Second

	bodies := make([]string, 0, 6)
	for range 6 {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL()+"/v1/builds", http.NoBody)
		require.NoError(t, reqErr)
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		raw, readErr := io.ReadAll(resp.Body)
		require.NoError(t, readErr)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode)
		bodies = append(bodies, string(raw))
	}

	require.Equal(t, int64(3), hits1.Load())
	require.Equal(t, int64(3), hits2.Load())
	require.Equal(t, []uint64{3, 3}, proxy.Counts())
	require.Equal(t, []string{"r1", "r2", "r1", "r2", "r1", "r2"}, bodies)
}

func TestStartReverseProxyValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		addr    string
		targets []string
	}{
		{name: "empty_targets", addr: "127.0.0.1:0", targets: nil},
		{name: "invalid_url", addr: "127.0.0.1:0", targets: []string{"://bad"}},
		{name: "missing_host", addr: "127.0.0.1:0", targets: []string{"/relative"}},
		{name: "invalid_listen_addr", addr: "127.0.0.1:999999", targets: []string{"http://127.0.0.1:8080"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := StartReverseProxyOnAddr(t.Context(), tc.addr, tc.targets)
			require.Error(t, err)
		})
	}
}

func newH2CTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	protos := new(http.Protocols)
	protos.SetHTTP1(true)
	protos.SetUnencryptedHTTP2(true)
	srv.Config.Protocols = protos
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}
