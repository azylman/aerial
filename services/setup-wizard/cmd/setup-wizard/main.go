package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/setup-wizard/internal/clilogin"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/infisical"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
	"github.com/azylman/aerial/services/setup-wizard/internal/server"
	"github.com/azylman/aerial/services/setup-wizard/internal/twilioclient"
)

const (
	errDomain                  = "setup-wizard.main"
	defaultPort                = "8090"
	defaultHaroURL             = "http://haro.default.svc.cluster.local:4005"
	defaultDiscordURL          = "https://discord.com/api/v10"
	defaultEgressOAuth         = "http://egress-proxy.default.svc.cluster.local:4032"
	defaultInfisicalURL        = "http://infisical.default.svc.cluster.local:8080"
	defaultEriRestateHealthURL = "http://eri-restate-health.default.svc.cluster.local:4028"
	defaultEriURL              = "http://eri.aerial"
	defaultGoogleMCPURL        = "http://google-mcp.default.svc.cluster.local:8000"
	defaultCorePinURL          = "https://raw.githubusercontent.com/azylman/aerial/image-tags/core-images.json"
	natsRefreshTimeout         = 2 * time.Second
)

type natsGitSyncRefresher struct {
	natsURL string
}

func (r natsGitSyncRefresher) RefreshGitSync(ctx context.Context, repo string) error {
	if r.natsURL == "" {
		return nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, natsRefreshTimeout)
	defer cancel()

	nc, err := nats.Connect(r.natsURL,
		nats.Name("setup-wizard"),
		nats.Timeout(natsRefreshTimeout),
		nats.NoReconnect(),
	)
	if err != nil {
		return oops.In(errDomain).With("repo", repo).Wrapf(err, "connect to nats")
	}
	defer nc.Close()

	return publishGitSyncRefresh(reqCtx, nc, repo)
}

func publishGitSyncRefresh(ctx context.Context, nc *nats.Conn, repo string) error {
	subject := pubsub.SubjectGitSyncRefreshPrefix + pubsub.SanitizeSubjectToken(repo)
	payload, err := json.Marshal(struct {
		Repo string `json:"repo"`
	}{Repo: repo})
	if err != nil {
		return oops.In(errDomain).With("repo", repo).Wrapf(err, "marshal git-sync refresh payload")
	}
	if err := nc.Publish(subject, payload); err != nil {
		return oops.In(errDomain).With("repo", repo).With("subject", subject).Wrapf(err, "publish git-sync refresh")
	}
	if err := nc.FlushWithContext(ctx); err != nil {
		return oops.In(errDomain).With("repo", repo).With("subject", subject).Wrapf(err, "flush git-sync refresh")
	}
	return nil
}

func resolveNATSURL(getenv func(string) string) string {
	raw := strings.TrimSpace(getenv("NATS_URL"))
	if raw == "" || strings.Contains(raw, "$(") {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		if pw, hasPW := u.User.Password(); hasPW && pw == "" {
			return ""
		}
	}
	return raw
}

func exitOnErr(err error, exit func(int)) {
	if err != nil {
		slog.Error("setup-wizard exited with error", "error", err)
		exit(1)
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Getenv, nil, func() (server.K8sClient, error) { return k8sboot.NewInClusterClient() })
	stop()
	exitOnErr(err, os.Exit)
}

func envOrDefault(getenv func(string) string, key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
}

func resolveK8sAuthConfig(getenv func(string) string) (k8sauth.Config, error) {
	var cfg k8sauth.Config
	if err := k8sauth.ApplyEnvOverride(&cfg, getenv); err != nil {
		return k8sauth.Config{}, oops.In(errDomain).Wrapf(err, "parse k8s auth config")
	}
	return cfg, nil
}

func buildDeps(getenv func(string) string, staticFS fs.FS, newK8s func() (server.K8sClient, error)) server.Deps {
	var k8sClient server.K8sClient
	if newK8s != nil {
		if kc, err := newK8s(); err == nil {
			k8sClient = kc
		}
	}

	infURL := envOrDefault(getenv, "INFISICAL_URL", defaultInfisicalURL)
	var infClient server.InfisicalClient
	if tok := strings.TrimSpace(getenv("INFISICAL_TOKEN")); tok != "" {
		if ic, err := infisical.NewClient(infURL, tok, nil); err == nil {
			infClient = ic
		}
	}

	var allowedHosts []string
	if raw := strings.TrimSpace(getenv("ALLOWED_HOSTS")); raw != "" {
		for h := range strings.SplitSeq(raw, ",") {
			if trimmed := strings.TrimSpace(h); trimmed != "" {
				allowedHosts = append(allowedHosts, trimmed)
			}
		}
	}

	if staticFS == nil {
		if dir := strings.TrimSpace(getenv("STATIC_DIR")); dir != "" {
			staticFS = os.DirFS(dir)
		}
	}

	var appID, installID int64
	if raw := strings.TrimSpace(getenv("GITHUB_APP_ID")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			appID = v
		}
	}
	if raw := strings.TrimSpace(getenv("GITHUB_APP_INSTALLATION_ID")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			installID = v
		}
	}

	var gitSyncRefresher server.GitSyncRefresher
	if natsURL := resolveNATSURL(getenv); natsURL != "" {
		gitSyncRefresher = natsGitSyncRefresher{natsURL: natsURL}
	}

	authCfg, err := resolveK8sAuthConfig(getenv)
	if err != nil {
		slog.Error("invalid K8S_AUTH_ENABLED value", "error", err)
	}

	return server.Deps{
		Auth: authCfg,
		GuardOptions: guard.Options{
			AllowedHosts: allowedHosts,
		},
		Infisical: infClient,
		NewInfisicalClient: func(tok string) (server.InfisicalClient, error) {
			return infisical.NewClient(infURL, tok, nil)
		},
		K8s:                     k8sClient,
		GitSyncRefresher:        gitSyncRefresher,
		Discord:                 discordbot.NewClient(envOrDefault(getenv, "DISCORD_API_URL", defaultDiscordURL), nil),
		Haro:                    haroclient.NewClient(envOrDefault(getenv, "HARO_URL", defaultHaroURL), "", nil),
		ModelDiscovery:          server.NewModelDiscoveryClient(envOrDefault(getenv, "ERI_RESTATE_HEALTH_URL", defaultEriRestateHealthURL), nil),
		CLILogin:                clilogin.NewManager(nil),
		Twilio:                  twilioclient.NewClient("", nil),
		CorePin:                 server.NewHTTPCorePinFetcher(defaultCorePinURL, nil),
		StaticFS:                staticFS,
		OAuthAssetsDir:          strings.TrimSpace(getenv("OAUTH_ASSETS_DIR")),
		EriURL:                  envOrDefault(getenv, "ERI_URL", defaultEriURL),
		EgressOAuthBaseURL:      envOrDefault(getenv, "EGRESS_OAUTH_URL", defaultEgressOAuth),
		GoogleMCPBaseURL:        envOrDefault(getenv, "GOOGLE_MCP_URL", defaultGoogleMCPURL),
		InfisicalProjectID:      strings.TrimSpace(getenv("INFISICAL_PROJECT_ID")),
		InfisicalEnv:            strings.TrimSpace(getenv("INFISICAL_ENV")),
		GitHubAppID:             appID,
		GitHubAppInstallationID: installID,
		GitHubAppPrivateKeyPEM:  strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY")),
		GatewayPort:             strings.TrimSpace(getenv("GATEWAY_PORT")),
		LookupFunnelHost:        server.NewPublicFunnelLookup(nil),
	}
}

func resolveAddr(getenv func(string) string) string {
	port := envOrDefault(getenv, "PORT", defaultPort)
	if strings.Contains(port, ":") {
		return port
	}
	return ":" + port
}

func filterServeErr(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return oops.In(errDomain).Wrapf(err, "serve http")
}

func serveUntilDone(ctx context.Context, ln net.Listener, handler http.Handler) error {
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		shutErr := httpSrv.Shutdown(shutdownCtx)
		return errors.Join(shutErr, filterServeErr(<-errCh))
	case serveErr := <-errCh:
		return filterServeErr(serveErr)
	}
}

func run(ctx context.Context, getenv func(string) string, staticFS fs.FS, newK8s func() (server.K8sClient, error)) error {
	if _, err := resolveK8sAuthConfig(getenv); err != nil {
		return err
	}
	addr := resolveAddr(getenv)
	deps := buildDeps(getenv, staticFS, newK8s)
	if closer, ok := deps.CLILogin.(interface{ Close() error }); ok {
		defer func() {
			if closeErr := closer.Close(); closeErr != nil {
				slog.Warn("failed to close cli login manager", "error", closeErr)
			}
		}()
	}
	srv := server.NewServer(deps)

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return oops.In(errDomain).With("addr", addr).Wrapf(err, "listen on %s", addr)
	}
	srv.StartRoutineAutoSeeder(ctx)
	return serveUntilDone(ctx, ln, srv.Handler())
}
