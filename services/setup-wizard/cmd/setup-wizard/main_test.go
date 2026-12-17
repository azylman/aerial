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
		"GITHUB_APP_ID":              "42",
		"GITHUB_APP_INSTALLATION_ID": "77",
		"GITHUB_APP_PRIVATE_KEY":     "PEM-VALUE",
		"GATEWAY_PORT":               " 30080 ",
	}
	deps := buildDeps(func(k string) string { return env[k] }, nil, func() (server.K8sClient, error) { return nil, nil })
	assert.NotNil(t, deps.Infisical)
	require.NotNil(t, deps.NewInfisicalClient)
	lazyClient, err := deps.NewInfisicalClient("lazy-tok")
	require.NoError(t, err)
	assert.NotNil(t, lazyClient)
	assert.NotNil(t, deps.StaticFS)
	assert.Equal(t, []string{"setup.example.lan", "other.lan"}, deps.GuardOptions.AllowedHosts)
	assert.Equal(t, int64(42), deps.GitHubAppID)
	assert.Equal(t, int64(77), deps.GitHubAppInstallationID)
	assert.Equal(t, "PEM-VALUE", deps.GitHubAppPrivateKeyPEM)
	assert.Equal(t, "30080", deps.GatewayPort)
	assert.Equal(t, "http://google-mcp.default.svc.cluster.local:8000", deps.GoogleMCPBaseURL)
	assert.NotNil(t, deps.LookupFunnelHost)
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
}

func TestBuildDeps_GoogleMCPURLOverride(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"GOOGLE_MCP_URL": "http://custom-google-mcp.local:9000",
	}
	deps := buildDeps(func(k string) string { return env[k] }, nil, nil)
	assert.Equal(t, "http://custom-google-mcp.local:9000", deps.GoogleMCPBaseURL)
}
