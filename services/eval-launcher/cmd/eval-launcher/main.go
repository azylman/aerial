package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
	"github.com/azylman/aerial/services/eval-launcher/internal/server"
)

const errDomain = "eval-launcher.eval-launcher"

type clientFactory func(kube.JobTemplateConfig, *slog.Logger) (kube.JobClient, error)

func main() {
	os.Exit(runCLI(os.Args[1:], defaultClientFactory, slog.New(slog.NewJSONHandler(os.Stdout, nil))))
}

func defaultClientFactory(cfg kube.JobTemplateConfig, logger *slog.Logger) (kube.JobClient, error) {
	return kube.NewInClusterClient(cfg, logger)
}

func runCLI(args []string, factory clientFactory, logger *slog.Logger) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runMain(ctx, args, factory, logger)
}

func runMain(ctx context.Context, args []string, factory clientFactory, logger *slog.Logger) int {
	if err := run(ctx, args, factory, logger, nil); err != nil {
		logger.Error("eval-launcher exited with error", "error", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, args []string, factory clientFactory, logger *slog.Logger, onListen func(net.Addr)) error {
	fs := flag.NewFlagSet("eval-launcher", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	listen := fs.String("listen", ":8080", "HTTP listen address")
	namespace := fs.String("namespace", "aerial", "Kubernetes namespace for eval Jobs")
	runnerImage := fs.String("runner-image", "ghcr.io/azylman/aerial-eval-runner:latest", "Fallback prebuilt eval-runner OCI image")
	runnerImageAgy := fs.String("runner-image-agy", "", "Prebuilt eval-runner OCI image for agy engine")
	runnerImageClaude := fs.String("runner-image-claude", "", "Prebuilt eval-runner OCI image for claude engine")
	runnerImageCodex := fs.String("runner-image-codex", "", "Prebuilt eval-runner OCI image for codex engine")
	runnerImageMuse := fs.String("runner-image-muse", "", "Prebuilt eval-runner OCI image for muse engine")
	aerialRepoURL := fs.String("aerial-repo-url", "https://github.com/azylman/aerial.git", "Aerial git repository URL")
	artifactsHostPath := fs.String("artifacts-host-path", "/var/lib/aerial/brain-data/eval-artifacts", "Host path for eval artifacts")
	codexHostPath := fs.String("codex-host-path", "/var/lib/aerial/codex-auth", "Host path for codex auth directory")
	authSecretName := fs.String("auth-secret-name", "eval-runner-auth", "Kubernetes Secret name for engine auth and git-sync")
	nodeHostname := fs.String("node-hostname", "", "Target node hostname for co-located eval Jobs")

	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse flags")
	}

	runnerImages := map[string]string{}
	for engine, img := range map[string]string{
		"agy":    *runnerImageAgy,
		"claude": *runnerImageClaude,
		"codex":  *runnerImageCodex,
		"muse":   *runnerImageMuse,
	} {
		if img != "" {
			runnerImages[engine] = img
		}
	}

	cfg := kube.JobTemplateConfig{
		Namespace:         *namespace,
		RunnerImage:       *runnerImage,
		RunnerImages:      runnerImages,
		AerialRepoURL:     *aerialRepoURL,
		ArtifactsHostPath: *artifactsHostPath,
		CodexHostPath:     *codexHostPath,
		AuthSecretName:    *authSecretName,
		NodeHostname:      *nodeHostname,
	}
	if err := cfg.Validate(); err != nil {
		return oops.In(errDomain).Wrapf(err, "invalid config")
	}

	client, err := factory(cfg, logger)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "init job client")
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", *listen)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "listen %s", *listen)
	}
	if onListen != nil {
		onListen(ln.Addr())
	}
	return serve(ctx, ln, server.New(client, logger).Handler(), logger, cfg.Namespace)
}

func serve(ctx context.Context, ln net.Listener, handler http.Handler, logger *slog.Logger, namespace string) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("eval-launcher listening", "addr", ln.Addr().String(), "namespace", namespace)
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
			return
		}
		errCh <- nil
	}()

	select {
	case serveErr := <-errCh:
		return serveErr
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return errors.Join(srv.Shutdown(shutdownCtx), <-errCh)
	}
}
