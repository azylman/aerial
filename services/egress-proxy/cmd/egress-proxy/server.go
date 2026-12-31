package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/gitsyncwatch"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/egress-proxy/internal/oauthbroker"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/egressscan"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

const (
	errDomain = "egress-proxy"

	// DefaultProxyPort is the default listening port for secret-bearing egress proxy routes.
	DefaultProxyPort = "4029"
	// DefaultAdminPort is the default listening port for health, metrics, coverage, and reload routes.
	DefaultAdminPort = "4031"
	// DefaultOAuthPort is the default listening port for LAN-only OAuth2 browser routes.
	DefaultOAuthPort = "4032"
	// RedactPath is the HTTP path for outbound text secret redaction.
	RedactPath = "/internal/guard/redact"

	maxRedactRequestBytes = 32 << 20
	readHeaderTimeout     = 10 * time.Second
	shutdownTimeout       = 5 * time.Second
)

// ServerConfig holds listening ports and runtime paths for the egress-proxy service.
type ServerConfig struct {
	ProxyPort       string
	AdminPort       string
	OAuthPort       string
	OAuthConfigPath string
	PostgresURL     string
	EriURL          string
}

// LoadServerConfig resolves egress-proxy configuration from getenv with defaults.
func LoadServerConfig(getenv func(string) string) ServerConfig {
	proxyPort := strings.TrimSpace(getenv("PROXY_PORT"))
	if proxyPort == "" {
		proxyPort = DefaultProxyPort
	}
	adminPort := strings.TrimSpace(getenv("ADMIN_PORT"))
	if adminPort == "" {
		adminPort = DefaultAdminPort
	}
	oauthPort := strings.TrimSpace(getenv("OAUTH_PORT"))
	if oauthPort == "" {
		oauthPort = DefaultOAuthPort
	}
	return ServerConfig{
		ProxyPort:       proxyPort,
		AdminPort:       adminPort,
		OAuthPort:       oauthPort,
		OAuthConfigPath: strings.TrimSpace(getenv("OAUTH_CONFIG_PATH")),
		PostgresURL:     strings.TrimSpace(getenv("POSTGRES_URL")),
		EriURL:          strings.TrimSpace(getenv("ERI_URL")),
	}
}

type redactRequest struct {
	Text string `json:"text"`
}

type redactResponse struct {
	Text string `json:"text"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{"error": msg})
}

// RedactHandler scrubs registered sensitive tokens from a JSON payload's text field.
// It fails closed with 503 Service Unavailable when no sensitive tokens are registered.
func RedactHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRedactRequestBytes))
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
				return
			}
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		var req redactRequest
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json payload")
			return
		}
		if sanitizer.SensitiveTokenCount() == 0 {
			writeError(w, http.StatusServiceUnavailable, "no registered secret values loaded")
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, redactResponse{
			Text: sanitizer.SanitizeString(req.Text),
		})
	})
}

var (
	githubRequestsBySource = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "github_requests_by_source_total",
		Help: "GitHub egress proxy requests sent, by credential source (app or pat).",
	}, []string{"source"})
	githubTokenMints = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "github_token_mint_total",
		Help: "GitHub App installation token mints, by result.",
	}, []string{"result"})
	githubCredentialConfigured = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "github_credential_configured",
		Help: "1 for the github_credential choice currently configured (app or pat), 0 otherwise.",
	}, []string{"credential"})
)

func init() {
	metrics.Registry.MustRegister(githubRequestsBySource, githubTokenMints, githubCredentialConfigured)
}

type promGitHubMetrics struct{}

func (promGitHubMetrics) IncRequest(source string) {
	githubRequestsBySource.WithLabelValues(source).Inc()
}

func (promGitHubMetrics) SetRateLimitRemaining(string, float64) {}

func (promGitHubMetrics) IncTokenMint(result string) {
	githubTokenMints.WithLabelValues(result).Inc()
}

func setGitHubCredentialConfigured(cred string) {
	active := githubauth.SourceApp
	if strings.EqualFold(strings.TrimSpace(cred), githubauth.SourcePAT) {
		active = githubauth.SourcePAT
	}
	for _, c := range []string{githubauth.SourceApp, githubauth.SourcePAT} {
		v := 0.0
		if c == active {
			v = 1
		}
		githubCredentialConfigured.WithLabelValues(c).Set(v)
	}
}

// reloadableTokenSource wraps a githubauth.TokenSource and rebuilds it whenever
// GitHub App IDs, PAT, or private key change on config reload.
type reloadableTokenSource struct {
	mu     sync.RWMutex
	src    githubauth.TokenSource
	appID  string
	instID string
	pat    string
	keyPEM string
	apiURL string
	client *http.Client
}

func resolveAppPrivateKey(cur *config.ConfigData, getenv func(string) string) string {
	if strings.TrimSpace(cur.GitHubAppPrivateKey) != "" {
		return cur.GitHubAppPrivateKey
	}
	return getenv("GITHUB_APP_PRIVATE_KEY")
}

func buildSelectingTokenSource(appCfg *config.Config, appID, instID, keyPEM, pat, apiURL string, mintClient *http.Client) githubauth.TokenSource {
	appSrc := githubauth.NewTokenSourceFromValues(appID, instID, keyPEM, pat, githubauth.FromValuesOptions{
		APIURL:  apiURL,
		Client:  mintClient,
		Metrics: promGitHubMetrics{},
	})
	choose := func() string {
		return appCfg.Current().GitHubCredential
	}
	return githubauth.NewSelectingTokenSource(appSrc, githubauth.NewStaticTokenSource(pat), choose)
}

func newReloadableTokenSource(appCfg *config.Config, getenv func(string) string, mintClient *http.Client) *reloadableTokenSource {
	cur := appCfg.Current()
	keyPEM := resolveAppPrivateKey(cur, getenv)
	if strings.TrimSpace(keyPEM) != "" {
		sanitizer.RegisterSensitiveTokens(keyPEM)
	}
	setGitHubCredentialConfigured(cur.GitHubCredential)
	apiURL := strings.TrimSpace(getenv("GITHUB_API_URL"))
	return &reloadableTokenSource{
		src:    buildSelectingTokenSource(appCfg, cur.GitHubAppID, cur.GitHubAppInstallationID, keyPEM, cur.GitHubPAT, apiURL, mintClient),
		appID:  cur.GitHubAppID,
		instID: cur.GitHubAppInstallationID,
		pat:    cur.GitHubPAT,
		keyPEM: keyPEM,
		apiURL: apiURL,
		client: mintClient,
	}
}

// Reload rebuilds the underlying TokenSource if App IDs, PAT, or private key changed.
func (r *reloadableTokenSource) Reload(appCfg *config.Config, getenv func(string) string) {
	cur := appCfg.Current()
	setGitHubCredentialConfigured(cur.GitHubCredential)
	keyPEM := resolveAppPrivateKey(cur, getenv)
	if strings.TrimSpace(keyPEM) != "" {
		sanitizer.RegisterSensitiveTokens(keyPEM)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur.GitHubAppID == r.appID && cur.GitHubAppInstallationID == r.instID && cur.GitHubPAT == r.pat && keyPEM == r.keyPEM {
		return
	}
	r.src = buildSelectingTokenSource(appCfg, cur.GitHubAppID, cur.GitHubAppInstallationID, keyPEM, cur.GitHubPAT, r.apiURL, r.client)
	r.appID = cur.GitHubAppID
	r.instID = cur.GitHubAppInstallationID
	r.pat = cur.GitHubPAT
	r.keyPEM = keyPEM
}

func (r *reloadableTokenSource) Token(ctx context.Context) (string, string, error) {
	r.mu.RLock()
	src := r.src
	r.mu.RUnlock()
	tok, source, err := src.Token(ctx)
	if err == nil && tok != "" {
		promGitHubMetrics{}.IncRequest(source)
	}
	return tok, source, err
}

func (r *reloadableTokenSource) Invalidate(value string) {
	r.mu.RLock()
	src := r.src
	r.mu.RUnlock()
	src.Invalidate(value)
}

// reloadableOAuth holds the active OAuth broker and config state so POST /-/reload
// can hot-enable the broker when oauth.yaml appears after startup or lazily
// initialize the OAuth2 Postgres store without restarting the pod.
type reloadableOAuth struct {
	mu           sync.RWMutex
	broker       *oauthbroker.Broker
	oauthHandler http.Handler
	proxyHandler http.Handler
	holder       *oauthbroker.ConfigHolder
	hasStore     bool
	initErr      error
	cleanup      func()
}

func newReloadableOAuth(broker *oauthbroker.Broker, holder *oauthbroker.ConfigHolder, hasStore bool, cleanup func(), initErr error) *reloadableOAuth {
	r := &reloadableOAuth{}
	r.swap(broker, holder, hasStore, cleanup, initErr)
	return r
}

func (r *reloadableOAuth) swap(broker *oauthbroker.Broker, holder *oauthbroker.ConfigHolder, hasStore bool, cleanup func(), initErr error) {
	if cleanup == nil {
		cleanup = func() {}
	}
	var oauthHandler, proxyHandler http.Handler
	if broker != nil {
		oauthHandler = oauthbroker.OAuthHandler(broker)
		proxyHandler = oauthbroker.ProxyHandler(broker)
	}
	r.mu.Lock()
	oldCleanup := r.cleanup
	r.broker = broker
	r.oauthHandler = oauthHandler
	r.proxyHandler = proxyHandler
	r.holder = holder
	r.hasStore = hasStore
	r.initErr = initErr
	r.cleanup = cleanup
	r.mu.Unlock()
	if oldCleanup != nil {
		oldCleanup()
	}
}

func (r *reloadableOAuth) Close() {
	r.mu.Lock()
	cleanup := r.cleanup
	r.cleanup = nil
	r.mu.Unlock()
	if cleanup != nil {
		cleanup()
	}
}

func (r *reloadableOAuth) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.RLock()
		h := r.proxyHandler
		r.mu.RUnlock()
		if h == nil {
			http.NotFound(w, req)
			return
		}
		h.ServeHTTP(w, req)
	})
}

func (r *reloadableOAuth) OAuthHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.RLock()
		h := r.oauthHandler
		initErr := r.initErr
		r.mu.RUnlock()
		if h != nil {
			h.ServeHTTP(w, req)
			return
		}
		if req.Method == http.MethodGet && req.URL.Path == "/oauth/status" {
			if initErr != nil {
				writeError(w, http.StatusServiceUnavailable, "oauth broker initialization failed")
				return
			}
			httpkit.WriteJSON(w, http.StatusOK, map[string]any{"providers": []oauthbroker.ProviderStatus{}})
			return
		}
		http.NotFound(w, req)
	})
}

func newProxyMuxWithOAuth(appCfg *config.Config, getenv func(string) string, oauthState *reloadableOAuth, tokenSrc githubauth.TokenSource) *http.ServeMux {
	if getenv == nil {
		getenv = os.Getenv
	}
	mux := http.NewServeMux()
	mux.Handle(githubproxy.APIPrefix, githubproxy.APIHandlerWithTokenSource(appCfg, tokenSrc))
	mux.Handle(githubproxy.GitPrefix, githubproxy.GitHandlerWithTokenSource(appCfg, tokenSrc))
	mux.Handle(githubproxy.GHCRTokenPrefix, githubproxy.GHCRTokenHandler(appCfg))
	mux.Handle(githubproxy.GHCRTokenPrefix+"/", githubproxy.GHCRTokenHandler(appCfg))
	mux.Handle(githubproxy.MCPPrefix, githubproxy.MCPHandlerWithTokenSource(appCfg, tokenSrc))
	mux.Handle(githubproxy.MCPPrefix+"/", githubproxy.MCPHandlerWithTokenSource(appCfg, tokenSrc))
	mux.Handle("POST "+githubproxy.ForkPath, githubproxy.ForkHandler(appCfg))
	mux.Handle("POST "+githubproxy.ForkPRPath, githubproxy.ForkPRHandler(appCfg))
	mux.Handle("POST "+egressscan.Path, egressscan.Handler(appCfg, getenv))
	mux.Handle("POST "+RedactPath, RedactHandler())
	if oauthState != nil {
		mux.Handle(oauthbroker.ProxyPrefix, oauthState.ProxyHandler())
	}
	return mux
}

// NewProxyMux builds the HTTP mux for the secret-bearing egress proxy listener.
func NewProxyMux(appCfg *config.Config, getenv func(string) string, broker *oauthbroker.Broker, tokenSrc githubauth.TokenSource) *http.ServeMux {
	var oauthState *reloadableOAuth
	if broker != nil {
		oauthState = newReloadableOAuth(broker, nil, false, nil, nil)
	}
	return newProxyMuxWithOAuth(appCfg, getenv, oauthState, tokenSrc)
}

func newOAuthMuxWithState(oauthState *reloadableOAuth) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/oauth/assets/", http.StripPrefix("/oauth/assets/", oauthpage.AssetHandler(os.Getenv("OAUTH_ASSETS_DIR"))))
	mux.Handle("/oauth/", oauthState.OAuthHandler())
	return mux
}

// NewOAuthMux builds the isolated HTTP mux for LAN-only OAuth2 browser routes on port 4032.
func NewOAuthMux(broker *oauthbroker.Broker, initErr error) *http.ServeMux {
	return newOAuthMuxWithState(newReloadableOAuth(broker, nil, false, nil, initErr))
}

// NewAdminMux builds the HTTP mux for health, metrics, coverage flush, and loopback-only reload.
func NewAdminMux(trigger *bootstrap.ReloadTrigger) *http.ServeMux {
	mux := http.NewServeMux()
	healthHandler := func(w http.ResponseWriter, _ *http.Request) {
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/healthz", healthHandler)
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("egress-proxy"))
	if trigger != nil {
		mux.Handle("POST /-/reload", httpkit.LoopbackOnly(bootstrap.GitSyncReloadHandler(trigger)))
	}
	return mux
}

func applyDefaultAlertURL(oauthCfg *oauthbroker.Config, eriURL string) {
	if strings.TrimSpace(oauthCfg.AlertURL) != "" {
		return
	}
	trimmed := strings.TrimRight(strings.TrimSpace(eriURL), "/")
	if trimmed != "" {
		oauthCfg.AlertURL = trimmed + "/discord/message"
	}
}

func registerOAuthConfigTokens(oauthCfg *oauthbroker.Config, getenv func(string) string) {
	var tokens []string
	for _, p := range oauthCfg.Providers {
		if p.StaticTokenEnv != "" {
			if v := strings.TrimSpace(getenv(p.StaticTokenEnv)); v != "" {
				tokens = append(tokens, v)
			}
		}
		if p.ClientSecretEnv != "" {
			if v := strings.TrimSpace(getenv(p.ClientSecretEnv)); v != "" {
				tokens = append(tokens, v)
			}
		}
	}
	if len(tokens) > 0 {
		sanitizer.RegisterSensitiveTokens(tokens...)
	}
}

func initOAuthStore(ctx context.Context, cfg ServerConfig, getenv func(string) string) (*oauthbroker.Store, func(), error) {
	noop := func() {}
	if cfg.PostgresURL == "" {
		return nil, noop, oops.In(errDomain).New("POSTGRES_URL is required when oauth2 providers are configured")
	}
	cipher, cipherErr := oauthbroker.NewCipherFromEnv(getenv)
	if cipherErr != nil {
		return nil, noop, oops.In(errDomain).Wrapf(cipherErr, "init oauth token cipher")
	}
	pool, poolErr := pgxpool.New(ctx, cfg.PostgresURL)
	if poolErr != nil {
		return nil, noop, oops.In(errDomain).Wrapf(poolErr, "connect postgres for oauth broker")
	}
	store, storeErr := oauthbroker.NewStore(pool, cipher)
	if storeErr != nil {
		pool.Close()
		return nil, noop, oops.In(errDomain).Wrapf(storeErr, "init oauth store")
	}
	return store, pool.Close, nil
}

func initOAuthBroker(ctx context.Context, cfg ServerConfig, getenv func(string) string) (*oauthbroker.Broker, *oauthbroker.ConfigHolder, bool, func(), error) {
	noop := func() {}
	if cfg.OAuthConfigPath == "" {
		return nil, nil, false, noop, nil
	}
	oauthCfg, err := oauthbroker.LoadConfig(cfg.OAuthConfigPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("[egress-proxy] oauth config %q not found; oauth broker disabled", cfg.OAuthConfigPath)
			return nil, nil, false, noop, nil
		}
		return nil, nil, false, noop, oops.In(errDomain).Wrapf(err, "load oauth config")
	}
	applyDefaultAlertURL(oauthCfg, cfg.EriURL)

	holder, err := oauthbroker.NewConfigHolder(oauthCfg)
	if err != nil {
		return nil, nil, false, noop, oops.In(errDomain).Wrapf(err, "init oauth config holder")
	}

	var (
		store        *oauthbroker.Store
		cleanup      = noop
		storeInitErr error
	)
	if oauthCfg.HasOAuth2Providers() {
		store, cleanup, storeInitErr = initOAuthStore(ctx, cfg, getenv)
	}

	broker, err := oauthbroker.NewBroker(holder, store, oauthbroker.WithGetenv(getenv))
	if err != nil {
		cleanup()
		return nil, nil, false, noop, oops.In(errDomain).Wrapf(err, "init oauth broker")
	}
	registerOAuthConfigTokens(oauthCfg, getenv)
	return broker, holder, store != nil, cleanup, storeInitErr
}

func closeListeners(lns ...net.Listener) {
	for _, ln := range lns {
		if err := ln.Close(); err != nil {
			log.Printf("[egress-proxy] close listener: %v", err)
		}
	}
}

func bindListeners(ctx context.Context, cfg ServerConfig, proxyLn, adminLn, oauthLn net.Listener) (net.Listener, net.Listener, net.Listener, error) {
	var lc net.ListenConfig
	var err error
	if proxyLn == nil {
		proxyLn, err = lc.Listen(ctx, "tcp", ":"+cfg.ProxyPort)
		if err != nil {
			return nil, nil, nil, oops.In(errDomain).Wrapf(err, "listen proxy :%s", cfg.ProxyPort)
		}
	}
	if adminLn == nil {
		adminLn, err = lc.Listen(ctx, "tcp", ":"+cfg.AdminPort)
		if err != nil {
			closeListeners(proxyLn)
			return nil, nil, nil, oops.In(errDomain).Wrapf(err, "listen admin :%s", cfg.AdminPort)
		}
	}
	if oauthLn == nil {
		oauthPort := cfg.OAuthPort
		if oauthPort == "" {
			oauthPort = DefaultOAuthPort
		}
		oauthLn, err = lc.Listen(ctx, "tcp", ":"+oauthPort)
		if err != nil {
			closeListeners(proxyLn, adminLn)
			return nil, nil, nil, oops.In(errDomain).Wrapf(err, "listen oauth :%s", oauthPort)
		}
	}
	return proxyLn, adminLn, oauthLn, nil
}

func hotEnableOAuthBroker(ctx context.Context, source string, state *reloadableOAuth, cfg ServerConfig, getenv func(string) string) {
	if _, err := os.Stat(cfg.OAuthConfigPath); err != nil {
		return
	}
	broker, holder, storeOK, cleanup, initErr := initOAuthBroker(ctx, cfg, getenv)
	switch {
	case initErr != nil && broker != nil:
		log.Printf("[egress-proxy] reload oauth config (%s): oauth2 store unavailable (static providers active; oauth2 providers will return 503): %v", source, initErr)
	case initErr != nil:
		log.Printf("[egress-proxy] reload oauth config (%s): %v", source, initErr)
	case broker != nil:
		log.Printf("[egress-proxy] reload oauth config (%s): hot-enabled oauth broker from %q", source, cfg.OAuthConfigPath)
	}
	state.swap(broker, holder, storeOK, cleanup, initErr)
}

func reloadOAuthConfig(ctx context.Context, source string, state *reloadableOAuth, cfg ServerConfig, getenv func(string) string) {
	if cfg.OAuthConfigPath == "" || state == nil {
		return
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	state.mu.RLock()
	oauthHolder := state.holder
	hasStore := state.hasStore
	state.mu.RUnlock()

	if oauthHolder == nil {
		hotEnableOAuthBroker(ctx, source, state, cfg, getenv)
		return
	}

	defer func() {
		registerOAuthConfigTokens(oauthHolder.Current(), getenv)
	}()
	reloaded, err := oauthbroker.LoadConfig(cfg.OAuthConfigPath)
	if err != nil {
		log.Printf("[egress-proxy] reload oauth config (%s): %v", source, err)
		return
	}
	applyDefaultAlertURL(reloaded, cfg.EriURL)
	if storeErr := oauthHolder.Store(reloaded); storeErr != nil {
		log.Printf("[egress-proxy] store reloaded oauth config (%s): %v", source, storeErr)
		return
	}
	if reloaded.HasOAuth2Providers() && !hasStore {
		store, cleanup, storeInitErr := initOAuthStore(ctx, cfg, getenv)
		if storeInitErr != nil {
			log.Printf("[egress-proxy] reload oauth config (%s): oauth2 store unavailable: %v", source, storeInitErr)
			return
		}
		broker, brokerErr := oauthbroker.NewBroker(oauthHolder, store, oauthbroker.WithGetenv(getenv))
		if brokerErr != nil {
			cleanup()
			log.Printf("[egress-proxy] reload oauth config (%s): init oauth broker: %v", source, brokerErr)
			return
		}
		state.swap(broker, oauthHolder, true, cleanup, nil)
		log.Printf("[egress-proxy] reload oauth config (%s): lazily initialized oauth2 store", source)
	}
}

func makeReloadFunc(ctx context.Context, appCfg *config.Config, oauthState *reloadableOAuth, cfg ServerConfig, getenv func(string) string, tokenSrc *reloadableTokenSource) func(string) {
	baseReloadFn := bootstrap.CreateReloadConfigFunc(appCfg)
	return func(source string) {
		baseReloadFn(source)
		config.RegisterConfigTokens(appCfg)
		tokenSrc.Reload(appCfg, getenv)
		reloadOAuthConfig(ctx, source, oauthState, cfg, getenv)
	}
}

// Run starts the proxy, admin, and OAuth HTTP servers and blocks until ctx is cancelled or a server fails.
// Callers may supply pre-bound listeners for testing; nil listeners bind to ServerConfig ports.
func Run(ctx context.Context, cfg ServerConfig, appCfg *config.Config, proxyLn, adminLn, oauthLn net.Listener) error {
	config.RegisterConfigTokens(appCfg)
	tokenSrc := newReloadableTokenSource(appCfg, os.Getenv, nil)

	runCtx, cancelRun := context.WithCancel(ctx)

	broker, oauthHolder, hasStore, cleanupBroker, oauthInitErr := initOAuthBroker(runCtx, cfg, os.Getenv)
	if oauthInitErr != nil {
		if broker != nil {
			log.Printf("[egress-proxy] oauth2 store unavailable (static providers remain active; oauth2 providers will return 503): %v", oauthInitErr)
		} else {
			log.Printf("[egress-proxy] oauth broker disabled after init error (proxy and admin routes remain active): %v", oauthInitErr)
		}
	}
	oauthState := newReloadableOAuth(broker, oauthHolder, hasStore, cleanupBroker, oauthInitErr)
	defer oauthState.Close()

	reloadFn := makeReloadFunc(runCtx, appCfg, oauthState, cfg, os.Getenv, tokenSrc)
	reloadTrigger := bootstrap.NewReloadTrigger(runCtx, reloadFn)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		gitsyncwatch.Watch(runCtx, []string{"/share/aerial-config"}, gitsyncwatch.DefaultInterval, func(string) {
			reloadTrigger.Trigger()
		})
	}()
	defer func() {
		<-reloadTrigger.Done()
		<-watchDone
	}()
	defer cancelRun()

	var err error
	proxyLn, adminLn, oauthLn, err = bindListeners(runCtx, cfg, proxyLn, adminLn, oauthLn)
	if err != nil {
		return err
	}

	proxySrv := &http.Server{
		Handler:           newProxyMuxWithOAuth(appCfg, os.Getenv, oauthState, tokenSrc),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	adminSrv := &http.Server{
		Handler:           NewAdminMux(reloadTrigger),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	oauthSrv := &http.Server{
		Handler:           newOAuthMuxWithState(oauthState),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	g, gCtx := errgroup.WithContext(runCtx)
	g.Go(func() error {
		log.Printf("[egress-proxy] proxy listening on %s", proxyLn.Addr())
		if err := proxySrv.Serve(proxyLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(err, "proxy server")
		}
		return nil
	})
	g.Go(func() error {
		log.Printf("[egress-proxy] admin listening on %s", adminLn.Addr())
		if err := adminSrv.Serve(adminLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(err, "admin server")
		}
		return nil
	})
	g.Go(func() error {
		log.Printf("[egress-proxy] oauth listening on %s", oauthLn.Addr())
		if err := oauthSrv.Serve(oauthLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(err, "oauth server")
		}
		return nil
	})
	g.Go(func() error {
		<-gCtx.Done()
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(gCtx), shutdownTimeout)
		defer cancel()
		return errors.Join(
			proxySrv.Shutdown(shutCtx),
			adminSrv.Shutdown(shutCtx),
			oauthSrv.Shutdown(shutCtx),
		)
	})

	return g.Wait()
}
