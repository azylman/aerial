package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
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

type startupLegacySecretK8s struct {
	server.K8sClient

	onEnsure func(namespace, secretName string)
}

func (k *startupLegacySecretK8s) EnsureLegacyImagePullSecretIfReferenced(_ context.Context, namespace, secretName string) (bool, error) {
	k.onEnsure(namespace, secretName)
	return true, nil
}

func TestRun_EnsuresLegacyImagePullSecretOnStartup(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var got [2]string
	kc := &startupLegacySecretK8s{
		onEnsure: func(namespace, secretName string) {
			got = [2]string{namespace, secretName}
			cancel()
		},
	}
	env := map[string]string{
		"PORT": "127.0.0.1:0",
	}
	err := run(ctx, func(k string) string { return env[k] }, fstest.MapFS{
		"index.html": {Data: []byte("<html>ok</html>")},
	}, func() (server.K8sClient, error) { return kc, nil })
	require.NoError(t, err)
	assert.Equal(t, [2]string{"default", "ghcr-creds"}, got)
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
	assert.False(t, deps.Auth.Enabled)
}

func TestBuildDeps_K8sAuthEnabled(t *testing.T) {
	t.Parallel()

	deps := buildDeps(func(k string) string {
		if k == "K8S_AUTH_ENABLED" {
			return "true"
		}
		return ""
	}, nil, nil)
	assert.True(t, deps.Auth.Enabled)

	depsInvalid := buildDeps(func(k string) string {
		if k == "K8S_AUTH_ENABLED" {
			return "not-a-bool"
		}
		return ""
	}, nil, nil)
	assert.False(t, depsInvalid.Auth.Enabled)

	err := run(t.Context(), func(k string) string {
		if k == "K8S_AUTH_ENABLED" {
			return "not-a-bool"
		}
		return ""
	}, nil, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "parse k8s auth config")
}

func TestBuildDeps_GitSyncRefresher(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		natsURL string
		wantSet bool
	}{
		{name: "wired when authenticated URL present", natsURL: "nats://aerial:secret@nats.aerial:4222", wantSet: true},
		{name: "wired when unauthenticated URL present", natsURL: "nats://127.0.0.1:4222", wantSet: true},
		{name: "nil when URL missing", natsURL: "", wantSet: false},
		{name: "nil when password empty", natsURL: "nats://aerial:@nats.aerial:4222", wantSet: false},
		{name: "nil when k8s var unexpanded", natsURL: "nats://aerial:$(NATS_AERIAL_PASSWORD)@nats.aerial:4222", wantSet: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := map[string]string{"NATS_URL": tc.natsURL}
			deps := buildDeps(func(k string) string { return env[k] }, nil, nil)
			if tc.wantSet {
				assert.NotNil(t, deps.GitSyncRefresher)
			} else {
				assert.Nil(t, deps.GitSyncRefresher)
			}
		})
	}
}

func TestNATSGitsyncRefresher_PublishAndErrors(t *testing.T) {
	t.Parallel()

	ns, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1})
	require.NoError(t, err)
	go ns.Start()
	require.True(t, ns.ReadyForConnections(5*time.Second))
	t.Cleanup(ns.Shutdown)

	subConn, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	t.Cleanup(subConn.Close)

	type gotMsg struct {
		subject string
		data    string
	}
	msgCh := make(chan gotMsg, 1)
	sub, err := subConn.Subscribe("aerial.gitsync.refresh.*", func(m *nats.Msg) {
		msgCh <- gotMsg{subject: m.Subject, data: string(m.Data)}
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = sub.Unsubscribe() })
	require.NoError(t, subConn.Flush())

	refresher := natsGitSyncRefresher{natsURL: ns.ClientURL()}
	require.NoError(t, refresher.RefreshGitSync(t.Context(), "aerial-config"))

	select {
	case got := <-msgCh:
		assert.Equal(t, "aerial.gitsync.refresh.aerial-config", got.subject)
		assert.JSONEq(t, `{"repo":"aerial-config"}`, got.data)
	case <-time.After(3 * time.Second):
		require.Fail(t, "timed out waiting for git-sync refresh message")
	}

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorContains(t, refresher.RefreshGitSync(canceledCtx, "aerial-config"), "flush git-sync refresh")

	closedConn, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	closedConn.Close()
	assert.ErrorContains(t, publishGitSyncRefresh(t.Context(), closedConn, "aerial-config"), "publish git-sync refresh")

	assert.NoError(t, (natsGitSyncRefresher{}).RefreshGitSync(t.Context(), "aerial-config"))
	assert.ErrorContains(t, (natsGitSyncRefresher{natsURL: "://bad-url"}).RefreshGitSync(t.Context(), "aerial-config"), "connect to nats")
}
