package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
)

func TestRun_HealthzAndGracefulShutdown(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	logger := slog.New(slog.DiscardHandler)

	factory := func(cfg kube.JobTemplateConfig, l *slog.Logger) (kube.JobClient, error) {
		return kube.NewK8sClient(fake.NewClientset(), cfg, l), nil
	}

	go func() {
		errCh <- run(ctx, []string{"--listen=127.0.0.1:0", "--namespace=aerial"}, factory, logger, func(addr net.Addr) {
			addrCh <- addr.String()
		})
	}()

	addr := <-addrCh
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
	require.NoError(t, err, "dial /healthz")
	defer func() { _ = conn.Close() }()
	_, err = fmt.Fprintf(conn, "GET /healthz HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", addr)
	require.NoError(t, err, "write /healthz request")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "read /healthz response")
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, "GET /healthz status")

	cancel()
	require.NoError(t, <-errCh, "run() returned error on shutdown")
}

func TestRun_ErrorPaths(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.DiscardHandler)
	okFactory := func(cfg kube.JobTemplateConfig, l *slog.Logger) (kube.JobClient, error) {
		return kube.NewK8sClient(fake.NewClientset(), cfg, l), nil
	}
	failFactory := func(kube.JobTemplateConfig, *slog.Logger) (kube.JobClient, error) {
		return nil, errors.New("factory boom")
	}

	require.Error(t, run(context.Background(), []string{"--unknown-flag"}, okFactory, logger, nil))
	require.Error(t, run(context.Background(), []string{"--namespace="}, okFactory, logger, nil))
	require.Error(t, run(context.Background(), []string{"--listen=127.0.0.1:0"}, failFactory, logger, nil))
	require.Error(t, run(context.Background(), []string{"--listen=invalid:addr:99999"}, okFactory, logger, nil))
	require.Equal(t, 1, runCLI([]string{"--unknown-flag"}, okFactory, logger))
	_, err := defaultClientFactory(kube.JobTemplateConfig{}, logger)
	require.Error(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var gotCfg kube.JobTemplateConfig
	captureFactory := func(cfg kube.JobTemplateConfig, l *slog.Logger) (kube.JobClient, error) {
		gotCfg = cfg
		return kube.NewK8sClient(fake.NewClientset(), cfg, l), nil
	}
	require.Equal(t, 0, runMain(ctx, []string{
		"--listen=127.0.0.1:0",
		"--trial-harness-image=ghcr.io/azylman/aerial-rrsi-trial-agy:v1",
		"--runner-image=ghcr.io/azylman/aerial-rrsi-domains-trial:v1",
		"--runner-image-agy=ghcr.io/azylman/aerial-rrsi-trial-agy:v1",
		"--runner-image-claude=ghcr.io/azylman/aerial-rrsi-trial-claude:v1",
		"--runner-image-codex=ghcr.io/azylman/aerial-rrsi-trial-codex:v1",
		"--runner-image-muse=ghcr.io/azylman/aerial-rrsi-trial-muse:v1",
		"--allowed-runner-images=localhost:5000/custom/trial:v2, ghcr.io/org/extra:v1",
		"--harness-image-prefix=ghcr.io/azylman/aerial-harness-",
		"--domain-image-prefix=ghcr.io/example/domain-",
		"--domain-image-tag=v3",
		"--allowed-domain-images=localhost:5000/custom/domain:v1, ghcr.io/org/domain:v2",
		"--image-pull-secret=",
	}, captureFactory, logger))
	require.Equal(t, "ghcr.io/azylman/aerial-rrsi-trial-agy:v1", gotCfg.TrialHarnessImage)
	require.Equal(t, "ghcr.io/azylman/aerial-rrsi-domains-trial:v1", gotCfg.RunnerImage)
	require.Equal(t, map[string]string{
		"agy":    "ghcr.io/azylman/aerial-rrsi-trial-agy:v1",
		"claude": "ghcr.io/azylman/aerial-rrsi-trial-claude:v1",
		"codex":  "ghcr.io/azylman/aerial-rrsi-trial-codex:v1",
		"muse":   "ghcr.io/azylman/aerial-rrsi-trial-muse:v1",
	}, gotCfg.RunnerImages)
	require.Equal(t, []string{"localhost:5000/custom/trial:v2", "ghcr.io/org/extra:v1"}, gotCfg.AllowedRunnerImages)
	require.Equal(t, "ghcr.io/azylman/aerial-harness-", gotCfg.HarnessImagePrefix)
	require.Equal(t, "ghcr.io/example/domain-", gotCfg.DomainImagePrefix)
	require.Equal(t, "v3", gotCfg.DomainImageTag)
	require.Equal(t, []string{"localhost:5000/custom/domain:v1", "ghcr.io/org/domain:v2"}, gotCfg.AllowedDomainImages)
	require.Empty(t, gotCfg.ImagePullSecret)

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_ = ln.Close()
	require.Error(t, serveHTTP(context.Background(), ln, http.NewServeMux(), logger, "aerial"))
}

func TestParseFlags_RustToolchainImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		wantImage string
	}{
		{
			name:      "default",
			args:      nil,
			wantImage: "ghcr.io/azylman/aerial-toolchain-rust:latest",
		},
		{
			name:      "override",
			args:      []string{"--rust-toolchain-image=ghcr.io/example/rust:v2"},
			wantImage: "ghcr.io/example/rust:v2",
		},
		{
			name:      "disabled",
			args:      []string{"--rust-toolchain-image="},
			wantImage: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, cfg, err := parseFlags(tc.args)
			require.NoError(t, err)
			require.Equal(t, tc.wantImage, cfg.RustToolchainImage)
		})
	}
}
