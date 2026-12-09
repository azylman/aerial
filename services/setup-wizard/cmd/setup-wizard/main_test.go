package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/server"
)

func TestRun_GracefulShutdown(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	env := map[string]string{
		"PORT":            "127.0.0.1:0",
		"INFISICAL_TOKEN": "tok-test",
		"ALLOWED_HOSTS":   "setup.example.lan",
	}
	err := run(ctx, func(k string) string { return env[k] }, fstest.MapFS{
		"index.html": {Data: []byte("<html>ok</html>")},
	}, func() (server.K8sClient, error) { return nil, nil })
	require.NoError(t, err)
}

func TestRun_InvalidAddr(t *testing.T) {
	t.Parallel()

	err := run(t.Context(), func(k string) string {
		switch k {
		case "PORT":
			return "127.0.0.1:-1"
		case "STATIC_DIR":
			return t.TempDir()
		default:
			return ""
		}
	}, nil, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "listen on")
}

func TestBuildDeps_EnvParsing(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"STATIC_DIR":                 t.TempDir(),
		"INFISICAL_TOKEN":            "tok-test",
		"ALLOWED_HOSTS":              " setup.example.lan , , other.lan ",
		"SETUP_TOKEN":                " tok-setup-123 ",
		"GITHUB_APP_ID":              "42",
		"GITHUB_APP_INSTALLATION_ID": "77",
		"GITHUB_APP_PRIVATE_KEY":     "PEM-VALUE",
	}
	deps := buildDeps(func(k string) string { return env[k] }, nil, func() (server.K8sClient, error) { return nil, nil })
	assert.NotNil(t, deps.Infisical)
	assert.NotNil(t, deps.StaticFS)
	assert.Equal(t, []string{"setup.example.lan", "other.lan"}, deps.GuardOptions.AllowedHosts)
	assert.Equal(t, "tok-setup-123", deps.GuardOptions.SetupToken)
	assert.Equal(t, int64(42), deps.GitHubAppID)
	assert.Equal(t, int64(77), deps.GitHubAppInstallationID)
	assert.Equal(t, "PEM-VALUE", deps.GitHubAppPrivateKeyPEM)
	assert.Equal(t, ":8090", resolveAddr(func(string) string { return "" }))
	assert.Equal(t, "127.0.0.1:9000", resolveAddr(func(string) string { return "127.0.0.1:9000" }))
	assert.NoError(t, filterServeErr(nil))
	assert.NoError(t, filterServeErr(http.ErrServerClosed))
	assert.ErrorContains(t, filterServeErr(errors.New("boom")), "serve http")

	// Closed listener exercises immediate serve-error return path.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, ln.Close())
	err = serveUntilDone(t.Context(), ln, http.NewServeMux())
	assert.ErrorContains(t, err, "serve http")

	var exitCode int
	exitOnErr(nil, func(code int) { exitCode = code })
	assert.Equal(t, 0, exitCode)
	exitOnErr(errors.New("fatal"), func(code int) { exitCode = code })
	assert.Equal(t, 1, exitCode)

	tok, generated, err := resolveSetupToken(func(string) string { return "explicit-tok" }, nil)
	require.NoError(t, err)
	assert.False(t, generated)
	assert.Equal(t, "explicit-tok", tok)

	_, _, err = resolveSetupToken(func(string) string { return "" }, func([]byte) (int, error) {
		return 0, errors.New("entropy failure")
	})
	require.ErrorContains(t, err, "entropy failure")
}
