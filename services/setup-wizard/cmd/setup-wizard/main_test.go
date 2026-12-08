package main

import (
	"context"
	"errors"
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

func TestBuildDeps_Defaults(t *testing.T) {
	t.Parallel()

	deps := buildDeps(func(k string) string {
		if k == "STATIC_DIR" {
			return t.TempDir()
		}
		return ""
	}, nil, func() (server.K8sClient, error) { return nil, nil })
	assert.NotNil(t, deps.Discord)
	assert.NotNil(t, deps.Haro)
	assert.NotNil(t, deps.StaticFS)
	assert.Equal(t, defaultEgressOAuth, deps.EgressOAuthBaseURL)
	assert.Equal(t, ":8090", resolveAddr(func(string) string { return "" }))
	assert.Equal(t, "127.0.0.1:9000", resolveAddr(func(string) string { return "127.0.0.1:9000" }))
	assert.NoError(t, filterServeErr(nil))
	assert.NoError(t, filterServeErr(http.ErrServerClosed))
	assert.ErrorContains(t, filterServeErr(errors.New("boom")), "serve http")
	kc, k8sErr := defaultK8sClient()
	if k8sErr == nil {
		assert.NotNil(t, kc)
	}
}
