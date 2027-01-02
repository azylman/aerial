package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/hermetictest"
	"github.com/azylman/aerial/services/preview/internal/config"
)

func mapGetenv(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	port := tcpAddr.Port
	require.NoError(t, ln.Close())
	return port
}

func writeConfigFile(t *testing.T, dataDir string, port int) string {
	t.Helper()
	uiDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(uiDir, "index.html"), []byte(`<!doctype html><html lang="en"><body><div id="root"></div></body></html>`), 0o644))
	p := filepath.Join(t.TempDir(), "preview.yaml")
	content := fmt.Sprintf("port: %d\ndata_dir: %q\nui_dir: %q\nsweep_interval: 50ms\n", port, dataDir, uiDir)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func makeTarBundle(t *testing.T, html string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: "index.html",
		Mode: 0o644,
		Size: int64(len(html)),
	}))
	_, err := tw.Write([]byte(html))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	return buf.Bytes()
}

func runForTest(ctx context.Context, getenv func(string) string, onListen func(net.Addr)) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	return runWithConfig(ctx, cfg, onListen)
}

func TestRun_BadConfigAndPort(t *testing.T) {
	t.Parallel()

	err := runForTest(t.Context(), mapGetenv(map[string]string{"CONFIG_PATH": filepath.Join(t.TempDir(), "missing.yaml")}), nil)
	assert.ErrorContains(t, err, "load preview config")

	cfgPath := writeConfigFile(t, t.TempDir(), 4033)
	err = runForTest(t.Context(), mapGetenv(map[string]string{"CONFIG_PATH": cfgPath, "PORT": "notaport"}), nil)
	assert.ErrorContains(t, err, "invalid PORT")

	err = runForTest(t.Context(), mapGetenv(map[string]string{"CONFIG_PATH": cfgPath, "PORT": "70000"}), nil)
	assert.ErrorContains(t, err, "invalid PORT")

	// Unwritable data dir (regular file in place of directory).
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	badDataCfg := writeConfigFile(t, blocker, freePort(t))
	err = runForTest(t.Context(), mapGetenv(map[string]string{"CONFIG_PATH": badDataCfg}), nil)
	assert.ErrorContains(t, err, "init preview store")
}

func TestRun_OccupiedPort(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", ":0")
	require.NoError(t, err)
	defer ln.Close()

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	port := tcpAddr.Port
	cfgPath := writeConfigFile(t, t.TempDir(), port)
	err = runForTest(t.Context(), mapGetenv(map[string]string{"CONFIG_PATH": cfgPath}), nil)
	assert.ErrorContains(t, err, "listen tcp")
}

func TestServe_ClosedListener(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())

	cfg := config.Config{
		Port:              4033,
		DataDir:           t.TempDir(),
		DefaultTTL:        time.Hour,
		MaxBundleBytes:    1024,
		MaxExtractedBytes: 2048,
		MaxFiles:          10,
		MaxPreviews:       10,
		SweepInterval:     time.Minute,
	}
	err = serve(t.Context(), cfg, ln, nil)
	assert.ErrorContains(t, err, "serve http")

	// Zero SweepInterval fails reaper initialization.
	ln2, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	cfg.SweepInterval = 0
	err = serve(t.Context(), cfg, ln2, nil)
	assert.ErrorContains(t, err, "init preview reaper")
}

func TestServiceSpec_Wiring(t *testing.T) {
	t.Parallel()

	port := freePort(t)
	cfgPath := writeConfigFile(t, t.TempDir(), port)
	spec := newServiceSpec(mapGetenv(map[string]string{
		"CONFIG_PATH": cfgPath,
	}), "", nil, func(string, ...any) {})

	assert.Equal(t, cfgPath, spec.ConfigPath)

	cfg, err := spec.Load(cfgPath)
	require.NoError(t, err)
	assert.Equal(t, port, cfg.Port)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, spec.Run(ctx, cfg))
}

func TestRun_ServesAndShutsDownCleanly(t *testing.T) {
	t.Parallel()

	port := freePort(t)
	cfgPath := writeConfigFile(t, t.TempDir(), port)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	addrCh := make(chan net.Addr, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- runForTest(ctx, mapGetenv(map[string]string{
			"CONFIG_PATH": cfgPath,
			"PORT":        strconv.Itoa(port),
		}), func(addr net.Addr) {
			addrCh <- addr
		})
	}()

	addr := <-addrCh
	tcpAddr, ok := addr.(*net.TCPAddr)
	require.True(t, ok)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", tcpAddr.Port)
	baseTransport := &http.Transport{}
	t.Cleanup(baseTransport.CloseIdleConnections)
	client := &http.Client{Transport: &hermetictest.Transport{Base: baseTransport}, Timeout: 5 * time.Second}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/healthz", http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	bundle := makeTarBundle(t, "<h1>live test</h1>")
	pubReq, err := http.NewRequestWithContext(t.Context(), http.MethodPut, baseURL+"/api/v1/previews/smoke?title=Smoke", bytes.NewReader(bundle))
	require.NoError(t, err)
	pubResp, err := client.Do(pubReq)
	require.NoError(t, err)
	require.NoError(t, pubResp.Body.Close())
	assert.Equal(t, http.StatusCreated, pubResp.StatusCode)

	shellReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+"/preview/smoke/", http.NoBody)
	require.NoError(t, err)
	shellResp, err := client.Do(shellReq)
	require.NoError(t, err)
	require.NoError(t, shellResp.Body.Close())
	assert.Equal(t, http.StatusOK, shellResp.StatusCode)

	// Hold an SSE stream open with no client Timeout (context deadline well above
	// the 10s shutdownTimeout) so shutdown only succeeds if RegisterOnShutdown closes the broker.
	sseClient := &http.Client{Transport: &hermetictest.Transport{Base: baseTransport}}
	sseCtx, sseCancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/preview/smoke/events", http.NoBody)
	require.NoError(t, err)
	sseResp, err := sseClient.Do(sseReq)
	require.NoError(t, err)
	defer sseResp.Body.Close()
	assert.Equal(t, http.StatusOK, sseResp.StatusCode)
	assert.Equal(t, "text/event-stream", sseResp.Header.Get("Content-Type"))

	cancel()
	require.NoError(t, <-errCh)
	_, err = io.ReadAll(sseResp.Body)
	require.NoError(t, err)
}

type failingCloser struct {
	err error
}

func (f failingCloser) Close() error {
	return f.err
}

func TestCloseAndWrap_JoinsCloseError(t *testing.T) {
	t.Parallel()

	err := closeAndWrap(failingCloser{err: errors.New("close failed")}, errors.New("init failed"), "startup")
	assert.ErrorContains(t, err, "startup")
	assert.ErrorContains(t, err, "init failed")
	assert.ErrorContains(t, err, "close failed")
}
