package chaos

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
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
	var lastProto1 atomic.Int32
	s1 := newH2CTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits1.Add(1)
		lastProto1.Store(int32(r.ProtoMajor))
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

	// Verify h2c (unencrypted HTTP/2) forwarding works end-to-end.
	h2cClient := s2.Client()
	h2cClient.Timeout = 2 * time.Second
	if tr, ok := h2cClient.Transport.(*http.Transport); ok {
		h2cProtos := new(http.Protocols)
		h2cProtos.SetUnencryptedHTTP2(true)
		tr.Protocols = h2cProtos
	}
	h2cReq, err := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL()+"/v1/builds", http.NoBody)
	require.NoError(t, err)
	h2cResp, err := h2cClient.Do(h2cReq)
	require.NoError(t, err)
	require.NoError(t, h2cResp.Body.Close())
	require.Equal(t, http.StatusOK, h2cResp.StatusCode)
	require.Equal(t, 2, h2cResp.ProtoMajor)
	require.Equal(t, int32(2), lastProto1.Load())
	require.Equal(t, []uint64{4, 3}, proxy.Counts())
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

func TestReverseProxyDynamicTargetsRollingDeploy(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	s1 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("r1"))
	})
	s2 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("r2"))
	})
	s3 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("r3"))
	})

	proxy, err := StartReverseProxy(ctx, []string{s1.URL, s2.URL})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })

	// Add replacement replica 3 (and verify duplicate AddTarget is a no-op).
	require.NoError(t, proxy.AddTarget(s3.URL))
	require.NoError(t, proxy.AddTarget(s3.URL))
	require.Len(t, proxy.Counts(), 3)

	// Removing an unknown or malformed target while multiple backends exist exercises the no-match path.
	require.False(t, proxy.RemoveTarget("http://127.0.0.1:1"))
	require.False(t, proxy.RemoveTarget("://bad"))
	require.Len(t, proxy.Counts(), 3)

	// Remove dead replicas 2 and 1; close them to prove no traffic is sent to them.
	require.True(t, proxy.RemoveTarget(s2.URL))
	s2.Close()
	require.True(t, proxy.RemoveTarget(s1.URL))
	s1.Close()

	// Removing the last remaining backend returns false.
	require.False(t, proxy.RemoveTarget(s3.URL))
	require.Len(t, proxy.Counts(), 1)

	client := s3.Client()
	client.Timeout = 2 * time.Second
	for range 4 {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL()+"/v1/builds", http.NoBody)
		require.NoError(t, reqErr)
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		raw, readErr := io.ReadAll(resp.Body)
		require.NoError(t, readErr)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, http.StatusOK, resp.StatusCode)
		require.Equal(t, "r3", string(raw))
	}
	require.Equal(t, []uint64{4}, proxy.Counts())
}

func TestReverseProxyAddTargetValidation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	s1 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	proxy, err := StartReverseProxy(ctx, []string{s1.URL})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })

	cases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "invalid_url", raw: "://bad"},
		{name: "missing_scheme", raw: "//127.0.0.1:8080"},
		{name: "missing_host", raw: "http://"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Error(t, proxy.AddTarget(tc.raw))
		})
	}
}

func TestReverseProxyConcurrentTargetMutations(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	s1 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	s2 := newH2CTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	proxy, err := StartReverseProxy(ctx, []string{s1.URL})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, proxy.Close()) })

	client := s1.Client()
	client.Timeout = 2 * time.Second

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for range 20 {
			if addErr := proxy.AddTarget(s2.URL); addErr != nil {
				t.Errorf("AddTarget: %v", addErr)
				return
			}
			if len(proxy.Counts()) == 0 {
				t.Error("Counts returned empty slice")
				return
			}
			if !proxy.RemoveTarget(s2.URL) {
				t.Error("RemoveTarget returned false")
				return
			}
		}
	}()
	for range 2 {
		go func() {
			defer wg.Done()
			sendProxyHealthRequests(ctx, t, client, proxy.URL()+"/v1/health", 20)
		}()
	}
	wg.Wait()
	require.NotEmpty(t, proxy.Counts())
}

func sendProxyHealthRequests(ctx context.Context, t *testing.T, client *http.Client, targetURL string, count int) {
	t.Helper()
	for range count {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, http.NoBody)
		if reqErr != nil {
			t.Errorf("NewRequestWithContext: %v", reqErr)
			return
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			t.Errorf("client.Do: %v", doErr)
			return
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("unexpected status code: got %d, want %d", resp.StatusCode, http.StatusOK)
		}
		if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
			t.Errorf("io.Copy: %v", copyErr)
		}
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("resp.Body.Close: %v", closeErr)
		}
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
