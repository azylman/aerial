package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeBus struct {
	closeErr error
}

func (fakeBus) Publish(_ context.Context, _, _ string, _ any) error { return nil }
func (f fakeBus) Close() error                                      { return f.closeErr }

func writeTestConfig(t *testing.T, listenAddr string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := "listen_addr: \"" + listenAddr + "\"\n" +
		"pds_url: \"http://127.0.0.1:1\"\n" +
		"poll_interval: \"1h\"\n" +
		"accounts:\n" +
		"  aerial:\n" +
		"    handle: \"bot.example.com\"\n" +
		"    alias: \"aerial\"\n" +
		"    password_env: \"BOT_PW\"\n" +
		"  personal:\n" +
		"    handle: \"user.example.com\"\n" +
		"    alias: \"personal\"\n" +
		"    password_env: \"USER_PW\"\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestRun_ServesHealthReadyAndShutdown(t *testing.T) {
	t.Parallel()

	cfgPath := writeTestConfig(t, "127.0.0.1:0")
	var ready atomic.Bool
	ready.Store(true)

	dial := func(_ context.Context, _ string, _ func(string) string, _ *slog.Logger) (eventBus, func() bool, error) {
		return fakeBus{}, ready.Load, nil
	}

	env := func(k string) string {
		switch k {
		case "BOT_PW":
			return "pw1"
		case "USER_PW":
			return "pw2"
		case "NATS_URL":
			return "nats://127.0.0.1:4222"
		default:
			return ""
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	var stderr bytes.Buffer

	go func() {
		errCh <- run(ctx, []string{"--config", cfgPath}, env, &stderr, dial, func(addr net.Addr) {
			addrCh <- addr.String()
		})
	}()

	addr := <-addrCh
	tr := &http.Transport{}
	httpClient := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	t.Cleanup(httpClient.CloseIdleConnections)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/healthz", http.NoBody)
	require.NoError(t, err)
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/readyz", http.NoBody)
	require.NoError(t, err)
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	// Flip NATS readiness to false -> 503
	ready.Store(false)
	req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/readyz", http.NoBody)
	require.NoError(t, err)
	resp, err = httpClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	httpClient.CloseIdleConnections()
	cancel()
	require.NoError(t, <-errCh)
}

func TestRun_Errors(t *testing.T) {
	t.Parallel()

	var stderr bytes.Buffer
	env := func(k string) string {
		switch k {
		case "BOT_PW":
			return "pw1"
		case "USER_PW":
			return "pw2"
		case "NATS_URL":
			return "nats://127.0.0.1:4222"
		default:
			return ""
		}
	}

	// Bad flag
	err := run(t.Context(), []string{"--unknown-flag"}, env, &stderr, defaultBusDialer, nil)
	require.Error(t, err)

	// Missing config
	err = run(t.Context(), []string{"--config", filepath.Join(t.TempDir(), "missing.yaml")}, env, &stderr, defaultBusDialer, nil)
	require.ErrorContains(t, err, "load config")

	// Dialer failure
	cfgPath := writeTestConfig(t, "127.0.0.1:0")
	failDial := func(_ context.Context, _ string, _ func(string) string, _ *slog.Logger) (eventBus, func() bool, error) {
		return nil, nil, errors.New("nats unreachable")
	}
	err = run(t.Context(), []string{"--config", cfgPath}, env, &stderr, failDial, nil)
	require.ErrorContains(t, err, "nats unreachable")

	// Invalid listen address (also exercises NATS Close error logging)
	badAddrCfg := writeTestConfig(t, "127.0.0.1:99999")
	okDial := func(_ context.Context, _ string, _ func(string) string, _ *slog.Logger) (eventBus, func() bool, error) {
		return fakeBus{closeErr: errors.New("close failed")}, func() bool { return true }, nil
	}
	var closeStderr bytes.Buffer
	err = run(t.Context(), []string{"--config", badAddrCfg}, env, &closeStderr, okDial, nil)
	require.ErrorContains(t, err, "listen")
	assert.Contains(t, closeStderr.String(), "nats close failed")
	assert.Contains(t, closeStderr.String(), "close failed")

	// Default NATS dialer fails cleanly on invalid URL scheme, forwards NATS_USER/NATS_PASSWORD, and reports not-ready when disconnected
	logger := slog.New(slog.DiscardHandler)
	_, _, err = defaultBusDialer(t.Context(), "://bad-url", env, logger)
	require.ErrorContains(t, err, "connect nats")

	authEnv := func(k string) string {
		switch k {
		case "NATS_USER":
			return "aerial"
		case "NATS_PASSWORD":
			return "secret"
		default:
			return ""
		}
	}
	plainOpts := nats.GetDefaultOptions()
	for _, opt := range buildNATSOptions("nats://127.0.0.1:4222", authEnv, logger) {
		require.NoError(t, opt(&plainOpts))
	}
	assert.Equal(t, "aerial", plainOpts.User)
	assert.Equal(t, "secret", plainOpts.Password)

	embeddedOpts := nats.GetDefaultOptions()
	for _, opt := range buildNATSOptions("nats://user:pass@127.0.0.1:4222", authEnv, logger) {
		require.NoError(t, opt(&embeddedOpts))
	}
	assert.Empty(t, embeddedOpts.User)
	assert.Empty(t, embeddedOpts.Password)

	bus, readyFn, err := defaultBusDialer(t.Context(), "nats://127.0.0.1:1", authEnv, logger)
	require.NoError(t, err)
	require.NotNil(t, readyFn)
	assert.False(t, readyFn())
	require.NoError(t, bus.Close())

	// realMain returns non-zero on invalid flags and zero on clean cancel
	assert.Equal(t, 1, realMain(t.Context(), []string{"--unknown-flag"}, env, &stderr))

	noNATSEnv := func(k string) string {
		if k == "BOT_PW" || k == "USER_PW" {
			return "pw"
		}
		return ""
	}
	shortCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	assert.Equal(t, 0, realMain(shortCtx, []string{"--config", cfgPath}, noNATSEnv, &stderr))
}
