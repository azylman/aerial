package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"testing"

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
		errCh <- run(ctx, []string{"--listen=127.0.0.1:0", "--namespace=aerial"}, factory, logger, func(addr net.Addr) {
			addrCh <- addr.String()
		})
	}()

	addr := <-addrCh
	resp, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", resp.StatusCode)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("run() returned error on shutdown: %v", err)
	}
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

	if err := run(context.Background(), []string{"--unknown-flag"}, okFactory, logger, nil); err == nil {
		t.Fatalf("expected error for unknown flag")
	}
	if err := run(context.Background(), []string{"--namespace="}, okFactory, logger, nil); err == nil {
		t.Fatalf("expected error for empty namespace")
	}
	if err := run(context.Background(), []string{"--listen=127.0.0.1:0"}, failFactory, logger, nil); err == nil {
		t.Fatalf("expected error for failing factory")
	}
	if err := run(context.Background(), []string{"--listen=invalid:addr:99999"}, okFactory, logger, nil); err == nil {
		t.Fatalf("expected error for invalid listen address")
	}
	if code := runCLI([]string{"--unknown-flag"}, okFactory, logger); code != 1 {
		t.Fatalf("runCLI invalid flag code = %d, want 1", code)
	}
	if _, err := defaultClientFactory(kube.JobTemplateConfig{}, logger); err == nil {
		t.Fatalf("defaultClientFactory invalid config = nil, want error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := runMain(ctx, []string{"--listen=127.0.0.1:0"}, okFactory, logger); code != 0 {
		t.Fatalf("runMain canceled code = %d, want 0", code)
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_ = ln.Close()
	if err := serve(context.Background(), ln, http.NewServeMux(), logger, "aerial"); err == nil {
		t.Fatalf("serve on closed listener = nil, want error")
	}
}
