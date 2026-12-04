package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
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
		errCh <- run(ctx, []string{"--listen=127.0.0.1:0", "--namespace=aerial", "--runner-image=ghcr.io/azylman/aerial-eval-runner-agy:latest"}, factory, logger, func(addr net.Addr) {
			addrCh <- addr.String()
		})
	}()

	addr := <-addrCh
	resp, err := http.Get("http://" + addr + "/healthz")
	require.NoError(t, err, "GET /healthz")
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

	require.Error(t, run(context.Background(), []string{"--unknown-flag"}, okFactory, logger, nil), "expected error for unknown flag")
	require.Error(t, run(context.Background(), []string{"--namespace="}, okFactory, logger, nil), "expected error for empty namespace")
	require.Error(t, run(context.Background(), []string{"--listen=127.0.0.1:0"}, okFactory, logger, nil), "expected error when no runner image is configured")
	require.Error(t, run(context.Background(), []string{"--listen=127.0.0.1:0", "--runner-image=ghcr.io/azylman/aerial-eval-runner-agy:latest"}, failFactory, logger, nil), "expected error for failing factory")
	require.Error(t, run(context.Background(), []string{"--listen=invalid:addr:99999", "--runner-image=ghcr.io/azylman/aerial-eval-runner-agy:latest"}, okFactory, logger, nil), "expected error for invalid listen address")
	require.Equal(t, 1, runCLI([]string{"--unknown-flag"}, okFactory, logger), "runCLI invalid flag code")
	_, err := defaultClientFactory(kube.JobTemplateConfig{}, logger)
	require.Error(t, err, "defaultClientFactory invalid config")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var gotCfg kube.JobTemplateConfig
	captureFactory := func(cfg kube.JobTemplateConfig, l *slog.Logger) (kube.JobClient, error) {
		gotCfg = cfg
		return kube.NewK8sClient(fake.NewClientset(), cfg, l), nil
	}
	require.Equal(t, 0, runMain(ctx, []string{
		"--listen=127.0.0.1:0",
		"--runner-image=",
		"--runner-image-agy=ghcr.io/azylman/aerial-eval-runner-agy:latest",
		"--runner-image-claude=ghcr.io/azylman/aerial-eval-runner-claude:latest",
		"--runner-image-codex=ghcr.io/azylman/aerial-eval-runner-codex:latest",
		"--runner-image-muse=ghcr.io/azylman/aerial-eval-runner-muse:latest",
	}, captureFactory, logger), "runMain with per-engine flags")
	require.Empty(t, gotCfg.RunnerImage, "RunnerImage should be empty when cleared via flag")
	require.Equal(t, map[string]string{
		"agy":    "ghcr.io/azylman/aerial-eval-runner-agy:latest",
		"claude": "ghcr.io/azylman/aerial-eval-runner-claude:latest",
		"codex":  "ghcr.io/azylman/aerial-eval-runner-codex:latest",
		"muse":   "ghcr.io/azylman/aerial-eval-runner-muse:latest",
	}, gotCfg.RunnerImages, "RunnerImages should map each engine to its flag value")

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "listen")
	_ = ln.Close()
	require.Error(t, serve(context.Background(), ln, http.NewServeMux(), logger, "aerial"), "serve on closed listener")
}
