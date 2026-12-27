package app

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/server"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/vanadis-restate/internal/build"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/prstate"
	"github.com/azylman/aerial/services/vanadis-restate/internal/router"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
	"github.com/azylman/aerial/services/vanadis-restate/internal/widget"
)

const errDomain = "vanadis-restate.app"

var (
	newBusFn = func(ctx context.Context, url string) (pubsub.Bus, error) {
		return pubsub.NewJetStreamBus(ctx, url, nats.RetryOnFailedConnect(false), nats.Timeout(5*time.Second))
	}
	newDiscordWidgetDelivererFn = widget.NewDiscordWidgetDeliverer
)

// DefaultConfigPath is the agent config.yaml used when CONFIG_PATH is unset.
const DefaultConfigPath = "/share/aerial-config/config.yaml"

// Config holds runtime configuration for the vanadis-restate worker service.
type Config struct {
	RestatePort       string
	HealthPort        string
	VanadisURL        string
	PostgresURL       string
	EriURL            string
	RestateIngressURL string
	NATSURL           string
	GitHubToken       string
	// GitHubAppID, GitHubAppInstallationID and GitHubAppPrivateKey are the
	// GitHub App inputs; all empty keeps every GitHub REST call on
	// GitHubToken exactly as before. The private key is env; the IDs are
	// read from ServiceConfigPath (vanadis_restate.github_app_id /
	// github_app_installation_id) at startup, with config.yaml's config_repo block
	// and env vars as fallbacks (see ReadServiceSettingsWithFallback).
	GitHubAppID             string
	GitHubAppInstallationID string
	GitHubAppPrivateKey     string
	// ServiceConfigPath is the non-secret YAML whose
	// vanadis_restate.github_credential (app|pat, default app) picks the
	// GitHub REST credential, re-read JIT.
	ServiceConfigPath string
	// GitHubOwner qualifies bare repo names for every GitHub and PR lookup;
	// main reads it once at startup from ServiceConfigPath
	// (vanadis_restate.github_owner, via ReadServiceSettingsWithFallback). Empty fails RunApp.
	GitHubOwner  string
	DiscordToken string
	ShareRoot    string
	AgentName    string
	// ConfigPath is the agent config.yaml read for widget channel policy (shared CONFIG_PATH convention).
	ConfigPath string
	// Environ is the process environment (os.Environ form) the widget deliverer scans for
	// DISCORD_TOKEN_<AGENT> bot tokens; main fills it, tests pass literals.
	Environ []string
	// KubeAPIServer is the in-cluster API server restate-owned Flux and
	// image effects write to; empty outside a cluster.
	KubeAPIServer string
	// FluxReceiverURL is the tokenized Flux receiver webhook (a secret);
	// empty disables receiver forwards exactly like synapse.
	FluxReceiverURL string
}

// LoadConfig loads configuration through getenv (getenv in main) with defaults. Environ is
// left for main to fill from os.Environ.
func LoadConfig(getenv func(string) string) (Config, error) {
	restatePort := strings.TrimSpace(getenv("RESTATE_PORT"))
	if restatePort == "" {
		restatePort = "9080"
	}

	healthPort := strings.TrimSpace(getenv("HEALTH_PORT"))
	if healthPort == "" {
		healthPort = "4026"
	}

	vanadisURL := strings.TrimRight(strings.TrimSpace(getenv("VANADIS_URL")), "/")
	if vanadisURL == "" {
		vanadisURL = "http://vanadis.aerial:4025"
	}

	dsn, err := pgutil.BuildPostgresDSN(getenv, "aerial")
	if err != nil {
		return Config{}, oops.In(errDomain).Wrapf(err, "config")
	}
	pgURL := strings.TrimSpace(strutil.FirstNonEmpty(getenv("DATABASE_URL"), getenv("POSTGRES_URL"), dsn))
	eriURL := strings.TrimRight(strings.TrimSpace(strutil.FirstNonEmpty(getenv("ERI_URL"), "http://eri.aerial")), "/")
	restateIngressURL := strings.TrimRight(strings.TrimSpace(strutil.FirstNonEmpty(getenv("RESTATE_INGRESS_URL"), "http://restate.aerial:8080")), "/")
	natsURL := strings.TrimSpace(strutil.FirstNonEmpty(getenv("NATS_URL"), "nats://nats.aerial:4222"))
	ghToken := strings.TrimSpace(strutil.FirstNonEmpty(getenv("GITHUB_TOKEN"), getenv("GITHUB_PAT")))
	discordToken := strings.TrimSpace(getenv("DISCORD_TOKEN"))
	agentName := strings.TrimSpace(strutil.FirstNonEmpty(getenv("AGENT_NAME"), "aerial"))
	configPath := strings.TrimSpace(strutil.FirstNonEmpty(getenv("CONFIG_PATH"), DefaultConfigPath))

	return Config{
		RestatePort:         restatePort,
		HealthPort:          healthPort,
		VanadisURL:          vanadisURL,
		PostgresURL:         pgURL,
		EriURL:              eriURL,
		RestateIngressURL:   restateIngressURL,
		NATSURL:             natsURL,
		GitHubToken:         ghToken,
		GitHubAppPrivateKey: strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY")),
		ServiceConfigPath:   DefaultServiceConfigPath,
		DiscordToken:        discordToken,
		ShareRoot:           executor.DefaultShareRoot,
		AgentName:           agentName,
		ConfigPath:          configPath,
		KubeAPIServer:       prstate.InClusterAPIServer(getenv("KUBERNETES_SERVICE_HOST"), getenv("KUBERNETES_SERVICE_PORT")),
		FluxReceiverURL:     strings.TrimSpace(getenv("FLUX_RECEIVER_URL")),
	}, nil
}

// bindRestateServices assembles the Restate worker server with Build and
// BuildRouter for agent, plus PRObject/RepoObject only on the default-agent
// runner.
//
// Build and BuildRouter stay agent-scoped (their names come from restateObj
// and routerSvc). PRObject/RepoObject are single cluster-wide objects owned by
// the default-agent runner ("" or "aerial", the BuildServiceName rule): a
// sibling runner registering them would steal PR lifecycle traffic from
// whichever deployment registered last.
//
// The default-agent runner requires every prstate boundary and fails to
// start when one is nil: eri is the boundary for eri wakes and DMs, facts the aerial.pr.>
// lifecycle fact publisher, gh the GitHub client for GitHub effects
// (auto-update, update-branch, conflict checks, workflow reruns), and kube
// the Kubernetes/Flux client for Flux and image effects (git-push dispatch,
// image promotion, reconcile requests). A sibling runner binds no prstate
// services and ignores them.
func bindRestateServices(agentName string, restateObj *build.BuildObject, routerSvc *router.BuildRouterService, eri prstate.EriEffector, facts prstate.FactPublisher, gh *prstate.GitHubClient, kube *prstate.KubeClient, trustedBotLoginFn func(context.Context) string) (*server.Restate, error) {
	srv := server.NewRestate().
		Bind(restate.Reflect(restateObj,
			restate.WithInactivityTimeout(45*time.Second),
			restate.WithAbortTimeout(15*time.Second),
		)).
		Bind(restate.Reflect(routerSvc,
			restate.WithInactivityTimeout(45*time.Second),
			restate.WithAbortTimeout(15*time.Second),
		))
	if ownsPRState(agentName) {
		pr, repo, err := newPRStateServices(eri, facts, gh, kube, trustedBotLoginFn)
		if err != nil {
			return nil, err
		}
		prstate.RegisterPRStateServices(srv, pr, repo)
	}
	return srv, nil
}

// errMissingPRStateDependency is the startup error for a nil prstate
// boundary on the default-agent runner.
var errMissingPRStateDependency = errors.New("vanadis-restate: prstate dependency is nil")

// newPRStateServices wires the PRObject and RepoObject services with every
// boundary passed explicitly; a nil boundary is a wiring error.
func newPRStateServices(eri prstate.EriEffector, facts prstate.FactPublisher, gh *prstate.GitHubClient, kube *prstate.KubeClient, trustedBotLoginFn func(context.Context) string) (*prstate.PRObjectService, *prstate.RepoObjectService, error) {
	switch {
	case eri == nil:
		return nil, nil, oops.In(errDomain).Errorf("%w: eri effector", errMissingPRStateDependency)
	case facts == nil:
		return nil, nil, oops.In(errDomain).Errorf("%w: fact publisher", errMissingPRStateDependency)
	case gh == nil:
		return nil, nil, oops.In(errDomain).Errorf("%w: GitHub client", errMissingPRStateDependency)
	case kube == nil:
		return nil, nil, oops.In(errDomain).Errorf("%w: Kubernetes client", errMissingPRStateDependency)
	}
	pr := prstate.NewPRObjectService().WithEriEffector(eri).WithFactPublisher(facts).WithGitHub(gh).WithKube(kube).WithTrustedBotLoginResolver(trustedBotLoginFn)
	repo := prstate.NewRepoObjectService().WithGitHub(gh).WithKube(kube)
	return pr, repo, nil
}

func newTrustedBotLoginResolver(ctx context.Context, appIDRaw, privateKeyPEM, apiURL string, client *http.Client, logger *slog.Logger) func(context.Context) string {
	appID, err := strconv.ParseInt(strings.TrimSpace(appIDRaw), 10, 64)
	if err != nil || appID <= 0 || strings.TrimSpace(privateKeyPEM) == "" {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	resolver := githubauth.NewAppBotLoginResolver(githubauth.AppConfig{
		AppID:         appID,
		PrivateKeyPEM: privateKeyPEM,
		APIURL:        apiURL,
		Logger:        logger,
	}, client, nil)
	warmCtx, warmCancel := context.WithTimeout(ctx, 5*time.Second)
	defer warmCancel()
	if login, err := resolver.Resolve(warmCtx); err != nil {
		logger.Warn("[vanadis-restate] initial github app bot login lookup failed; will retry lazily", "error", err)
	} else {
		logger.Info("[vanadis-restate] resolved configured github app bot login", "login", login)
	}
	return func(callCtx context.Context) string {
		login, err := resolver.Resolve(callCtx)
		if err != nil {
			logger.WarnContext(callCtx, "[vanadis-restate] github app bot login lookup failed", "error", err)
			return ""
		}
		return login
	}
}

// ownsPRState reports whether agent is the default agent that owns prstate.
func ownsPRState(a string) bool {
	clean := agent.Clean(a)
	return clean == "" || clean == agent.Default
}

// SetupHealthMux creates the ServeMux for health, metrics, and coverage flush.
func SetupHealthMux() *http.ServeMux {
	return httpkit.SetupHealthMux("vanadis-restate", promhttp.Handler())
}

type buildConcurrencyResponse struct {
	MaxActiveChunks int  `json:"max_active_chunks"`
	Configured      bool `json:"configured"`
	Min             int  `json:"min"`
	Max             int  `json:"max"`
	Default         int  `json:"default"`
}

func buildConcurrencyHandler(read func() (int, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		limit, configured := read()
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(buildConcurrencyResponse{
			MaxActiveChunks: limit,
			Configured:      configured,
			Min:             MinMaxActiveChunks,
			Max:             MaxMaxActiveChunks,
			Default:         DefaultMaxActiveChunks,
		}); err != nil {
			slog.Warn("[vanadis-restate] encode build concurrency response failed", "error", err)
		}
	}
}

// requireStartupConfig rejects a config missing the settings RunApp needs
// before it connects to anything.
func requireStartupConfig(cfg Config) error {
	if strings.TrimSpace(cfg.PostgresURL) == "" {
		return oops.In(errDomain).New("postgres_url is required")
	}
	if strings.TrimSpace(cfg.GitHubOwner) == "" {
		return oops.In(errDomain).New("github_owner is required (vanadis_restate.github_owner in the vanadis service config)")
	}
	return nil
}

// RunApp runs both the health server and the Restate worker server.
func RunApp(ctx context.Context, cfg Config) error {
	if err := requireStartupConfig(cfg); err != nil {
		return err
	}
	pgStore, closeStore, pErr := initPostgres(ctx, cfg.PostgresURL, cfg.GitHubOwner)
	if pErr != nil {
		return oops.In(errDomain).Wrapf(pErr, "connect to postgres")
	}
	defer closeStore(context.WithoutCancel(ctx))

	if strings.TrimSpace(cfg.NATSURL) == "" {
		return oops.In(errDomain).New("nats_url is required")
	}
	bus, bErr := newBusFn(ctx, cfg.NATSURL)
	if bErr != nil {
		return oops.In(errDomain).Wrapf(bErr, "connect to nats")
	}
	defer func() {
		if cErr := bus.Close(); cErr != nil {
			log.Printf("[vanadis-restate] warning closing nats: %v", cErr)
		}
	}()
	natsCtx, natsCancel := context.WithTimeout(ctx, 5*time.Second)
	defer natsCancel()
	if sErr := bus.EnsureCoreStreams(natsCtx); sErr != nil {
		return oops.In(errDomain).Wrapf(sErr, "verify nats jetstream")
	}

	concurrencySetting := newMaxActiveChunksSetting(cfg.ServiceConfigPath, os.ReadFile, time.Now, slog.Default())

	healthMux := SetupHealthMux()
	healthMux.HandleFunc("GET /internal/config/build-concurrency", buildConcurrencyHandler(concurrencySetting.Current))
	healthServer := &http.Server{
		Handler:      healthMux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	var lc net.ListenConfig
	healthLn, err := lc.Listen(ctx, "tcp", ":"+cfg.HealthPort)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "listening on health port %s", cfg.HealthPort)
	}

	errChan := make(chan error, 2)
	go func() {
		log.Printf("[vanadis-restate] Health server listening on :%s", cfg.HealthPort)
		if sErr := healthServer.Serve(healthLn); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
			errChan <- sErr
		}
	}()

	// Internal clients propagate traceparent; GitHub calls record spans without leaking headers.
	var widgetDeliverer ericlient.StatusWidgetDeliverer
	if deliverer, dErr := newDiscordWidgetDelivererFn(cfg.AgentName, cfg.DiscordToken, cfg.Environ, cfg.ConfigPath); dErr != nil {
		log.Printf("[vanadis-restate] warning: failed to construct discord widget deliverer: %v", dErr)
	} else {
		widgetDeliverer = deliverer
	}

	eriHTTPClient := tracing.Client(&http.Client{Timeout: 30 * time.Second})
	eriClient := ericlient.NewRestateEriClient(cfg.RestateIngressURL, cfg.EriURL, cfg.AgentName, eriHTTPClient, bus, widgetDeliverer)
	if strings.TrimSpace(cfg.DiscordToken) != "" {
		eriClient.SetDiscordAuth(true)
	}
	// Every GitHub REST client shares one credential source; the transport
	// injects the token, so the clients get no token of their own.
	ghSource := newGitHubTokenSource(gitHubAuthValues{
		AppID:          cfg.GitHubAppID,
		InstallationID: cfg.GitHubAppInstallationID,
		PrivateKeyPEM:  cfg.GitHubAppPrivateKey,
		PAT:            cfg.GitHubToken,
	}, newCredentialSetting(cfg.ServiceConfigPath, os.ReadFile, time.Now, slog.Default()).Current,
		tracing.ExternalClient(&http.Client{Timeout: 10 * time.Second}), slog.Default())
	trustedBotLoginFn := newTrustedBotLoginResolver(ctx, cfg.GitHubAppID, cfg.GitHubAppPrivateKey, "", tracing.ExternalClient(&http.Client{Timeout: 5 * time.Second}), slog.Default())
	exec := executor.NewExecutor(cfg.ShareRoot, eriClient, bus, "", cfg.GitHubOwner, newGitHubHTTPClient(ghSource, nil, 30*time.Second)).
		WithTrustedBotLoginResolver(trustedBotLoginFn)

	restateObj := build.NewBuildObjectWithAgent(cfg.VanadisURL, cfg.AgentName, tracing.Client(&http.Client{Timeout: 30 * time.Second})).WithAuthority(pgStore, exec)
	restateObj.MaxActiveChunksFn = concurrencySetting.CurrentLimit
	routerSvc := router.NewBuildRouterServiceWithAgent(pgStore, cfg.AgentName)
	restateServer, bindErr := bindRestateServices(cfg.AgentName, restateObj, routerSvc, prstate.NewSessionEriEffector(eriClient), prstate.NewBusFactPublisher(bus),
		prstate.NewGitHubClient(newGitHubHTTPClient(ghSource, nil, 30*time.Second), "", ""),
		prstate.NewKubeClient(tracing.ExternalClient(&http.Client{Timeout: 15 * time.Second}), cfg.KubeAPIServer, prstate.DefaultKubeTokenPath, prstate.DefaultKubeCAPath, cfg.FluxReceiverURL),
		trustedBotLoginFn)
	if bindErr != nil {
		return errors.Join(oops.In(errDomain).Wrapf(bindErr, "bind restate services"), healthServer.Close())
	}

	go func() {
		log.Printf("[vanadis-restate] Restate HTTP/2 server listening on :%s (VanadisURL: %s)", cfg.RestatePort, cfg.VanadisURL)
		if sErr := restateServer.Start(ctx, ":"+cfg.RestatePort); sErr != nil && !errors.Is(sErr, context.Canceled) {
			errChan <- sErr
		}
	}()

	select {
	case <-ctx.Done():
	case rErr := <-errChan:
		err = rErr
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer shutdownCancel()
	if sErr := healthServer.Shutdown(shutdownCtx); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) && err == nil {
		err = sErr
	}

	log.Println("[vanadis-restate] Server stopped")
	return err
}

var newPoolFn = pgutil.NewPool

var initPostgres = func(ctx context.Context, pgURL, gitHubOwner string) (*store.Store, func(context.Context), error) {
	pool, err := newPoolFn(ctx, pgURL, pgutil.PoolOptions{MaxConns: 10, MinConns: 2, Ping: true})
	if err != nil {
		return nil, nil, err
	}
	st := store.New(pool, gitHubOwner)
	return st, func(context.Context) {
		pool.Close()
	}, nil
}
