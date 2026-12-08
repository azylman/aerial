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
	"strings"
	"syscall"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/server"
)

const errDomain = "rrsi-evaluator.rrsi-evaluator"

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
		logger.Error("rrsi-evaluator exited with error", "error", err)
		return 1
	}
	return 0
}

func parseFlags(args []string) (string, kube.JobTemplateConfig, error) {
	fs := flag.NewFlagSet("rrsi-evaluator", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	listen := fs.String("listen", ":8080", "HTTP listen address")
	namespace := fs.String("namespace", "aerial", "Kubernetes namespace for RRSI trial Jobs")
	trialHarnessImage := fs.String("trial-harness-image", "ghcr.io/azylman/aerial-rrsi-trial:latest", "Core aerial-rrsi-trial OCI image used for init-artifacts-dir and init-rrsi-bin")
	runnerImage := fs.String("runner-image", "", "Fallback OCI image for the trial runner container when no per-engine runner image is set")
	runnerImageAgy := fs.String("runner-image-agy", "", "Prebuilt aerial-rrsi-trial OCI image for agy engine")
	runnerImageClaude := fs.String("runner-image-claude", "", "Prebuilt aerial-rrsi-trial OCI image for claude engine")
	runnerImageCodex := fs.String("runner-image-codex", "", "Prebuilt aerial-rrsi-trial OCI image for codex engine")
	runnerImageMuse := fs.String("runner-image-muse", "", "Prebuilt aerial-rrsi-trial OCI image for muse engine")
	allowedRunnerImages := fs.String("allowed-runner-images", "", "Optional comma-separated list of additional operator-authorized OCI image references for POST /runs runner_image overrides")
	harnessImagePrefix := fs.String("harness-image-prefix", "ghcr.io/azylman/aerial-harness-", "OCI image repository prefix for per-engine harness ImageVolumes (e.g. ghcr.io/azylman/aerial-harness-)")
	rustToolchainImage := fs.String("rust-toolchain-image", "ghcr.io/azylman/aerial-toolchain-rust:latest", "OCI image reference for the Rust toolchain ImageVolume mounted on writing-rust/* trials")
	domainImagePrefix := fs.String("domain-image-prefix", "ghcr.io/azylman/rrsi-domain-", "OCI image repository prefix for per-domain verifier images")
	domainImageTag := fs.String("domain-image-tag", "latest", "Default OCI image tag for per-domain verifier images")
	allowedDomainImages := fs.String("allowed-domain-images", "", "Optional comma-separated list of additional operator-authorized OCI image references for POST /runs domain_image overrides")
	aerialRepoURL := fs.String("aerial-repo-url", "https://github.com/azylman/aerial.git", "Aerial git repository URL")
	domainsRepoURL := fs.String("domains-repo-url", "https://github.com/azylman/aerial-rrsi-domains.git", "Domains git repository URL")
	artifactsHostPath := fs.String("artifacts-host-path", "/var/lib/aerial/brain-data/eval-artifacts", "Host path for RRSI trial artifacts")
	codexHostPath := fs.String("codex-host-path", "/var/lib/aerial/codex-auth", "Host path for codex auth directory")
	authSecretName := fs.String("auth-secret-name", "rrsi-trial-auth", "Kubernetes Secret name for engine auth and git-sync")
	imagePullSecret := fs.String("image-pull-secret", "ghcr-creds", "Optional Kubernetes imagePullSecret name (empty omits ImagePullSecrets)")
	nodeHostname := fs.String("node-hostname", "", "Target node hostname for co-located RRSI trial Jobs")

	if err := fs.Parse(args); err != nil {
		return "", kube.JobTemplateConfig{}, oops.In(errDomain).Wrapf(err, "parse flags")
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
		Namespace:           *namespace,
		TrialHarnessImage:   *trialHarnessImage,
		RunnerImage:         *runnerImage,
		RunnerImages:        runnerImages,
		AllowedRunnerImages: parseCSV(*allowedRunnerImages),
		HarnessImagePrefix:  *harnessImagePrefix,
		RustToolchainImage:  *rustToolchainImage,
		DomainImagePrefix:   *domainImagePrefix,
		DomainImageTag:      *domainImageTag,
		AllowedDomainImages: parseCSV(*allowedDomainImages),
		AerialRepoURL:       *aerialRepoURL,
		DomainsRepoURL:      *domainsRepoURL,
		ArtifactsHostPath:   *artifactsHostPath,
		CodexHostPath:       *codexHostPath,
		AuthSecretName:      *authSecretName,
		ImagePullSecret:     *imagePullSecret,
		NodeHostname:        *nodeHostname,
	}
	if err := cfg.Validate(); err != nil {
		return "", kube.JobTemplateConfig{}, oops.In(errDomain).Wrapf(err, "invalid config")
	}
	return *listen, cfg, nil
}

func run(ctx context.Context, args []string, factory clientFactory, logger *slog.Logger, onListen func(net.Addr)) error {
	listenAddr, cfg, err := parseFlags(args)
	if err != nil {
		return err
	}

	client, err := factory(cfg, logger)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "init job client")
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", listenAddr)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "listen %s", listenAddr)
	}
	if onListen != nil {
		onListen(ln.Addr())
	}
	return serveHTTP(ctx, ln, server.New(client, logger).Handler(), logger, cfg.Namespace)
}

func serveHTTP(ctx context.Context, ln net.Listener, handler http.Handler, logger *slog.Logger, namespace string) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	done := make(chan error, 1)
	go func() {
		logger.Info("rrsi-evaluator listening", "addr", ln.Addr().String(), "namespace", namespace)
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return shutdownServer(ctx, srv, done)
	}
}

func parseCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func shutdownServer(ctx context.Context, srv *http.Server, done <-chan error) error {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(srv.Shutdown(shutdownCtx), <-done)
}
