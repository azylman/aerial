// Package server implements the setup-wizard HTTP API, guard middleware wiring,
// and static SPA serving.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/clilogin"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
	"github.com/azylman/aerial/services/setup-wizard/internal/twilioclient"
)

const (
	errDomain                  = "setup-wizard.server"
	defaultInfisicalEnv        = "default"
	maxJSONBodyBytes           = 1 << 20
	defaultHTTPTimeout         = 15 * time.Second
	identityRulePath           = "rules/common/01-identity.md"
	clusterOverridesPath       = "k8s/cluster-overrides.yaml"
	vanadisConfigPath          = "services/vanadis/vanadis.yaml"
	synapseConfigPath          = "services/synapse/synapse.yaml"
	configYAMLPath             = "config.yaml"
	templateOwnerToken         = "your-github-username"
	statusDeferred             = "deferred"
	statusProvisioned          = "provisioned"
	addonBluesky               = "bluesky"
	addonGoogle                = "google"
	addonHomeAssistant         = "homeassistant"
	addonX                     = "x"
	addonTwilio                = "twilio"
	addonCloudflare            = "cloudflare"
	addonTailscaleFunnel       = "tailscale-funnel"
	addonDisplayGoogle         = "Google Workspace"
	addonDisplayHomeAssistant  = "Home Assistant"
	addonDisplayCloudflare     = "Cloudflare"
	addonDisplayBluesky        = "Bluesky"
	addonDisplayX              = "X (Twitter)"
	addonDisplayTwilio         = "Twilio"
	kustomizationYAMLPath      = "k8s/kustomization.yaml"
	oauthYAMLPath              = "services/egress-proxy/oauth.yaml"
	manifestStateTTL           = 15 * time.Minute
	discordVerifyFailTTL       = 30 * time.Second
	templateCreateURL          = "https://github.com/azylman/aerial-config-example/generate"
	addonDetectionTimeout      = 2 * time.Second
	testTurnTimeout            = 10 * time.Second
	bootstrapHeartbeatTimeout  = 1500 * time.Millisecond
	discordBotTokenKey         = "DISCORD_BOT_TOKEN"
	discordDefaultChannelIDKey = "DISCORD_DEFAULT_CHANNEL_ID"
	githubManifestStatesKey    = "GITHUB_MANIFEST_STATES"
)

// InfisicalClient is the narrow Infisical interface required by Server.
type InfisicalClient interface {
	ResolveProjectID(ctx context.Context, projectSlug string) (string, error)
	UpsertSecret(ctx context.Context, projectID, env, key, value string) error
	SecretExists(ctx context.Context, projectID, env, key string) (bool, error)
	ListSecretKeys(ctx context.Context, projectID, env string) ([]string, error)
}

// secretGetter is an optional capability on infisical.Client to read back server-side secrets for internal verification.
type secretGetter interface {
	GetSecret(ctx context.Context, projectID, env, key string) (string, bool, error)
}

// K8sClient is the narrow Kubernetes bootstrap interface required by Server.
type K8sClient interface {
	DetectMode(ctx context.Context) (k8sboot.ModeInfo, error)
	ClusterStatus(ctx context.Context) (k8sboot.ClusterSummary, error)
	ClusterUID(ctx context.Context) (string, error)
	ApplyBootstrapSecrets(ctx context.Context, data map[string][]byte) error
	GetBootstrapSecrets(ctx context.Context) (map[string]string, error)
	DeleteBootstrapSecrets(ctx context.Context) error
	ApplyWizardState(ctx context.Context, data map[string][]byte) error
	GetWizardState(ctx context.Context) (map[string]string, error)
	GetFluxGitHubAppSecret(ctx context.Context) (map[string]string, error)
	GetInfisicalToken(ctx context.Context) (string, error)
	ApplyFluxGitRepository(ctx context.Context, repoURL, secretRef string) error
	GetTailscaleFunnelFQDN(ctx context.Context) (string, error)
	InspectTailscaleFunnelHealth(ctx context.Context) (k8sboot.TailscaleFunnelHealth, error)
	InspectGoogleMCPStatus(ctx context.Context) (k8sboot.GoogleMCPPodStatus, error)
	ForceSyncExternalSecret(ctx context.Context, namespace, name string) error
	ReconcileFluxGitRepository(ctx context.Context, name string) error
	PrepullImage(ctx context.Context, jobName, image string) error
}

// DiscordClient verifies Discord bot tokens and resolves channel metadata.
type DiscordClient interface {
	VerifyBotToken(ctx context.Context, token string) (discordbot.BotIdentity, error)
	ResolveChannel(ctx context.Context, token, channelID string) (discordbot.ChannelInfo, error)
	ListChannels(ctx context.Context, token string) ([]discordbot.ChannelInfo, error)
}

// HaroClient provisions heartbeats, routines, and social event watches in Haro.
type HaroClient interface {
	ProvisionInboxHeartbeat(ctx context.Context, opts haroclient.GoogleHeartbeatOptions) error
	ProvisionClusterTelemetryHeartbeat(ctx context.Context, opts haroclient.ClusterHeartbeatOptions) error
	ProvisionMorningBrief(ctx context.Context, opts haroclient.MorningBriefOptions) error
	ProvisionWeekAhead(ctx context.Context, opts haroclient.WeekAheadOptions) error
	ProvisionLovedOnesOccasions(ctx context.Context, opts haroclient.RoutineScheduleOptions) error
	ProvisionHouseholdProjects(ctx context.Context, opts haroclient.RoutineScheduleOptions) error
	ProvisionProactiveRoutines(ctx context.Context, opts haroclient.RoutineScheduleOptions) error
	SeedNewProactiveRoutines(ctx context.Context, opts haroclient.RoutineScheduleOptions, alreadySeeded map[string]bool) ([]string, error)
	ProvisionSocialEventWatches(ctx context.Context, opts haroclient.SocialWatchOptions) error
	DefaultChannelID(ctx context.Context) (string, error)
}

var (
	errGitHubAppAuth     = errors.New("github app authentication or repository access failed")
	errGitHubAppUpstream = errors.New("github upstream request failed")
)

// GitHubAppClient exchanges manifest codes, discovers installations/repos, verifies installation access, reads existing config files, and opens configuration Pull Requests.
type GitHubAppClient interface {
	ExchangeManifestCode(ctx context.Context, code string) (githubapp.AppCredentials, error)
	DiscoverInstallations(ctx context.Context, opts githubapp.DiscoveryOptions) ([]githubapp.Installation, error)
	ListInstallationRepos(ctx context.Context, opts githubapp.ConfigPROptions) ([]githubapp.RepoSummary, error)
	VerifyAppAccess(ctx context.Context, opts githubapp.ConfigPROptions) error
	CreateConfigPR(ctx context.Context, opts githubapp.ConfigPROptions) (githubapp.PRResult, error)
	ReadFile(ctx context.Context, opts githubapp.ConfigPROptions, filePath string) (string, bool, error)
	GetAppInfo(ctx context.Context, appID int64, pem string) (githubapp.AppInfo, error)
	GetWebhookConfig(ctx context.Context, appID int64, pem string) (githubapp.WebhookConfig, error)
	UpdateWebhookConfig(ctx context.Context, appID int64, pem, webhookURL, secret string) error
}

// CLILoginManager supervises hermetic CLI OAuth/device-code login sessions.
type CLILoginManager interface {
	Start(ctx context.Context, req clilogin.StartRequest) (clilogin.SessionView, error)
	Get(id string) (clilogin.SessionView, error)
	SubmitCode(id, code string) (clilogin.SessionView, error)
	Cancel(id string) (clilogin.SessionView, error)
}

// TwilioClient configures Twilio phone number voice, status, and SMS webhooks.
type TwilioClient interface {
	WirePhoneNumberWebhooks(ctx context.Context, accountSID, authToken, phoneNumber, webhookBaseURL string) (twilioclient.WebhookResult, error)
}

// GitSyncRefresher publishes best-effort git-sync refresh events after direct config commits.
type GitSyncRefresher interface {
	RefreshGitSync(ctx context.Context, repo string) error
}

// Deps holds all explicit dependencies for Server.
type Deps struct {
	GuardOptions            guard.Options
	Infisical               InfisicalClient
	NewInfisicalClient      func(token string) (InfisicalClient, error)
	K8s                     K8sClient
	GitSyncRefresher        GitSyncRefresher
	Discord                 DiscordClient
	Haro                    HaroClient
	GitHubApp               GitHubAppClient
	ModelDiscovery          ModelDiscoveryClient
	CLILogin                CLILoginManager
	Twilio                  TwilioClient
	CorePin                 CorePinFetcher
	StaticFS                fs.FS
	EriURL                  string
	EgressOAuthBaseURL      string
	GoogleMCPBaseURL        string
	VanadisRestateURL       string
	InfisicalProjectID      string
	InfisicalEnv            string
	GitHubAppID             int64
	GitHubAppInstallationID int64
	GitHubAppPrivateKeyPEM  string
	GatewayPort             string
	HTTPClient              *http.Client
	LookupFunnelHost        func(ctx context.Context, host string) ([]string, error)
	Now                     func() time.Time
	FunnelDNSGracePeriod    time.Duration
}

// Server serves the setup-wizard HTTP API and static UI.
type Server struct {
	deps                        Deps
	httpClient                  *http.Client
	guardMW                     func(http.Handler) http.Handler
	ghApp                       GitHubAppClient
	now                         func() time.Time
	funnelDNSGracePeriod        time.Duration
	mu, systemUpdateMu          sync.Mutex
	infisicalClient             InfisicalClient
	manifestStates              map[string]time.Time
	funnelDNSFirstMissing       map[string]time.Time
	storedAppID                 int64
	storedInstallationID        int64
	storedAppPEM                string
	storedAppHTMLURL            string
	storedDiscordBotToken       string
	storedDiscordChannelID      string
	googleOAuthConnected        bool
	cachedDiscordBot            *discordbot.BotIdentity
	cachedDiscordBotToken       string
	cachedDiscordBotFailedToken string
	cachedDiscordBotFailedUntil time.Time
	cachedDiscordChannels       map[string]discordbot.ChannelInfo
}

// NewServer constructs a Server with explicit dependency injection.
func NewServer(deps Deps) *Server {
	hc := deps.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Transport: &http.Transport{},
			Timeout:   defaultHTTPTimeout,
		}
	}
	gh := deps.GitHubApp
	if gh == nil {
		gh = newDefaultGitHubAppClient(hc)
	}
	env := strings.TrimSpace(deps.InfisicalEnv)
	if env == "" {
		env = defaultInfisicalEnv
	}
	deps.InfisicalEnv = env
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	gracePeriod := deps.FunnelDNSGracePeriod
	if gracePeriod <= 0 {
		gracePeriod = defaultFunnelDNSGracePeriod
	}
	return &Server{
		deps:                  deps,
		infisicalClient:       deps.Infisical,
		httpClient:            hc,
		guardMW:               guard.NewMiddleware(deps.GuardOptions),
		ghApp:                 gh,
		now:                   nowFn,
		funnelDNSGracePeriod:  gracePeriod,
		manifestStates:        make(map[string]time.Time),
		funnelDNSFirstMissing: make(map[string]time.Time),
		cachedDiscordChannels: make(map[string]discordbot.ChannelInfo),
		storedAppID:           deps.GitHubAppID,
		storedInstallationID:  deps.GitHubAppInstallationID,
		storedAppPEM:          deps.GitHubAppPrivateKeyPEM,
	}
}

// Handler returns the root http.Handler with /healthz, guarded /api/* routes, and SPA static serving.
func (s *Server) Handler() http.Handler {
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/status", s.handleStatus)
	apiMux.HandleFunc("POST /api/discord/verify", s.handleDiscordVerify)
	apiMux.HandleFunc("GET /api/discord/channels", s.handleDiscordChannels)
	apiMux.HandleFunc("GET /api/discord/channel/{id}", s.handleDiscordChannel)
	apiMux.HandleFunc("POST /api/discord/channel/{id}", s.handleSaveDiscordChannel)
	apiMux.HandleFunc("POST /api/github/manifest", s.handleGitHubManifest)
	apiMux.HandleFunc("GET /api/github/callback", s.handleGitHubCallback)
	apiMux.HandleFunc("GET /api/github/setup-callback", s.handleGitHubSetupCallback)
	apiMux.HandleFunc("GET /api/github/installations", s.handleGitHubInstallations)
	apiMux.HandleFunc("POST /api/bootstrap", s.handleBootstrap)
	apiMux.HandleFunc("POST /api/heartbeat/cluster", s.handleClusterHeartbeat)
	apiMux.HandleFunc("POST /api/bootstrap/cluster-heartbeat", s.handleClusterHeartbeat)
	apiMux.HandleFunc("POST /api/test-turn", s.handleTestTurn)
	apiMux.HandleFunc("POST /api/routines/morning-brief", s.handleMorningBrief)
	apiMux.HandleFunc("POST /api/routines/week-ahead", s.handleWeekAhead)
	apiMux.HandleFunc("POST /api/routines/loved-ones", s.handleLovedOnesOccasions)
	apiMux.HandleFunc("POST /api/routines/household-projects", s.handleHouseholdProjects)
	apiMux.HandleFunc("POST /api/routines/proactive", s.handleProactiveRoutines)
	apiMux.HandleFunc("POST /api/identity", s.handleIdentity)
	apiMux.HandleFunc("GET /api/engines", s.handleListEngines)
	apiMux.HandleFunc("POST /api/engines/auth", s.handleEnginesAuth)
	apiMux.HandleFunc("POST /api/engines/model", s.handleSaveEngineModel)
	apiMux.HandleFunc("POST /api/engines/login/start", s.handleCLILoginStart)
	apiMux.HandleFunc("GET /api/engines/login/{id}", s.handleCLILoginGet)
	apiMux.HandleFunc("POST /api/engines/login/{id}/code", s.handleCLILoginCode)
	apiMux.HandleFunc("DELETE /api/engines/login/{id}", s.handleCLILoginCancel)
	apiMux.HandleFunc("GET /api/addons", s.handleListAddons)
	apiMux.HandleFunc("POST /api/addons/prepull", s.handlePrepullAddons)
	apiMux.HandleFunc("POST /api/addons/google/auth-start", s.handleGoogleAuthStart)
	apiMux.HandleFunc("POST /api/addons/{name}", s.handleConfigureAddon)
	apiMux.HandleFunc("GET /api/webhooks/status", s.handleWebhookStatus)
	apiMux.HandleFunc("POST /api/webhooks/sync", s.handleWebhookSync)
	apiMux.HandleFunc("GET /api/settings/build-concurrency", s.handleGetBuildConcurrency)
	apiMux.HandleFunc("PUT /api/settings/build-concurrency", s.handlePutBuildConcurrency)
	apiMux.HandleFunc("GET /api/updates/core-pin", s.handleGetCorePinUpdate)
	apiMux.HandleFunc("POST /api/updates/core-pin", s.handleApplyCorePinUpdate)
	s.registerSystemUpdateRoutes(apiMux)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", s.handleHealthz)
	root.HandleFunc("GET /oauth2callback", s.handleGoogleOAuthCallback)
	root.Handle("/api/", s.guardMW(apiMux))
	root.Handle("/", s.staticHandler())
	return httpkit.WithCSPReportOnly(root, httpkit.DefaultReportOnlyCSP, httpkit.DefaultReportingEndpoints)
}

func (*Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp := map[string]any{
		"mode": k8sboot.ModeFirstBoot,
	}

	var projectSlug string
	mode := k8sboot.ModeFirstBoot
	if s.deps.K8s != nil {
		var err error
		projectSlug, mode, err = s.populateK8sStatus(ctx, resp)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
	}

	secretsPresence, projectID := s.hydrateStatusSecretsPresence(ctx, projectSlug, mode)
	resp["infisical_ready"] = projectID != ""
	if len(secretsPresence) > 0 {
		resp["configured_keys"] = secretsPresence
	}
	if secretsPresence["DISCORD_BOT_TOKEN"] && s.deps.Discord != nil {
		if identity, ok := s.resolveDiscordBotIdentity(ctx, projectID); ok {
			resp["discord_bot"] = identity
		}
	}
	if channelID := s.resolveDefaultDiscordChannelID(ctx, projectID); channelID != "" {
		resp["discord_channel"] = s.resolveDiscordChannelInfo(ctx, projectID, channelID)
	}
	if port := strings.TrimSpace(s.deps.GatewayPort); port != "" {
		resp["gateway_port"] = port
	}

	s.mu.Lock()
	googleOAuthConnected := s.googleOAuthConnected
	s.mu.Unlock()
	if googleOAuthConnected {
		resp["google_oauth_connected"] = true
	}

	if base := strings.TrimRight(strings.TrimSpace(s.deps.EgressOAuthBaseURL), "/"); base != "" {
		if oauthStatus, err := s.fetchOAuthStatus(ctx, base); err == nil {
			resp["oauth_status"] = oauthStatus
		} else {
			resp["oauth_status_error"] = "unreachable"
		}
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func (s *Server) fetchOAuthStatus(ctx context.Context, baseURL string) (any, error) {
	var out any
	if err := s.fetchJSON(ctx, baseURL+"/oauth/status", "oauth status", &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) handleGitHubManifest(w http.ResponseWriter, r *http.Request) {
	if !s.requireFirstBootMode(w, r, "github app manifest creation") {
		return
	}
	var req struct {
		Name        string `json:"name"`
		URL         string `json:"url"`
		RedirectURL string `json:"redirect_url"`
		SetupURL    string `json:"setup_url"`
		Public      bool   `json:"public"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	state, err := s.issueManifestState(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	redirectURL := strings.TrimSpace(req.RedirectURL)
	setupURL := strings.TrimSpace(req.SetupURL)
	if setupURL == "" {
		if parsed, parseErr := url.Parse(strings.TrimSpace(req.RedirectURL)); parseErr == nil && parsed.Scheme != "" && parsed.Host != "" {
			setupURL = parsed.Scheme + "://" + parsed.Host + "/api/github/setup-callback"
		}
	}
	manifest, err := githubapp.BuildManifest(githubapp.ManifestOptions{
		Name:        req.Name,
		URL:         req.URL,
		RedirectURL: redirectURL,
		SetupURL:    setupURL,
		Public:      req.Public,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("X-Aerial-Manifest-State", state)
	writeJSON(w, http.StatusOK, manifest)
}

func writeGitHubCallbackError(w http.ResponseWriter, r *http.Request, status int, err error) {
	if oauthpage.WantsHTML(r) {
		msg := sanitizeOAuthErrorMessage(err.Error())
		if msg == "" {
			msg = "GitHub authorization could not be completed. Return to the Aerial Setup Wizard to try again."
		} else {
			msg += " Return to the Aerial Setup Wizard to try again."
		}
		oauthpage.WriteError(w, status, oauthpage.ErrorData{
			Provider:    "github",
			Heading:     "GitHub setup failed",
			Message:     msg,
			TryAgainURL: "/?step=3",
		})
		return
	}
	writeError(w, status, err)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if status, err := s.checkFirstBootMode(r.Context(), "github app manifest callback"); err != nil {
		writeGitHubCallbackError(w, r, status, err)
		return
	}
	if !s.consumeManifestState(r.Context(), r.URL.Query().Get("state")) {
		writeGitHubCallbackError(w, r, http.StatusForbidden, oops.In(errDomain).New("invalid or expired manifest state"))
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeGitHubCallbackError(w, r, http.StatusBadRequest, oops.In(errDomain).New("code query parameter is required"))
		return
	}
	if !s.hasCredentialStore(r.Context()) {
		writeGitHubCallbackError(w, r, http.StatusServiceUnavailable, oops.In(errDomain).New("no credential store (kubernetes or infisical) is configured"))
		return
	}
	creds, err := s.ghApp.ExchangeManifestCode(r.Context(), code)
	if err != nil {
		writeGitHubCallbackError(w, r, http.StatusBadGateway, err)
		return
	}

	if err := s.storeGitHubAppCreds(r.Context(), creds); err != nil {
		writeGitHubCallbackError(w, r, http.StatusBadGateway, err)
		return
	}
	s.mu.Lock()
	s.storedAppID = creds.AppID
	s.storedAppPEM = creds.PEM
	s.storedAppHTMLURL = creds.HTMLURL
	s.mu.Unlock()

	htmlURL := strings.TrimRight(strings.TrimSpace(creds.HTMLURL), "/")
	installURL := ""
	if htmlURL != "" {
		installURL = htmlURL + "/installations/new"
	}
	if oauthpage.WantsHTML(r) {
		target := "../../?step=3&github_created=1"
		if installURL != "" {
			target = installURL
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	resp := map[string]any{
		"app_id":   creds.AppID,
		"slug":     creds.Slug,
		"html_url": creds.HTMLURL,
		"stored":   true,
	}
	if installURL != "" {
		resp["install_url"] = installURL
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func (s *Server) hasCredentialStore(ctx context.Context) bool {
	if s.deps.K8s != nil {
		return true
	}
	return s.resolveInfisicalClient(ctx) != nil && s.resolveProjectID(ctx, "") != ""
}

func (s *Server) resolvePRParams(ctx context.Context, p configPRParams) configPRParams {
	if p.AppID <= 0 || p.InstallationID <= 0 || strings.TrimSpace(p.PrivateKeyPEM) == "" {
		s.hydratePRCredsFromInfisical(ctx, &p)
	}

	s.mu.Lock()
	if p.AppID <= 0 {
		p.AppID = s.storedAppID
	}
	if p.InstallationID <= 0 {
		p.InstallationID = s.storedInstallationID
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		p.PrivateKeyPEM = s.storedAppPEM
	}
	s.mu.Unlock()

	if p.AppID <= 0 || p.InstallationID <= 0 || strings.TrimSpace(p.PrivateKeyPEM) == "" {
		s.hydratePRCredsFromK8s(ctx, &p)
	}

	if (strings.TrimSpace(p.Owner) == "" || strings.TrimSpace(p.Repo) == "") && s.deps.K8s != nil {
		if info, err := s.deps.K8s.DetectMode(ctx); err == nil && strings.TrimSpace(info.ConfigRepoURL) != "" {
			populateRepoFromURL(&p, info.ConfigRepoURL)
		}
	}
	return p
}

type configPRParams struct {
	AppID          int64  `json:"github_app_id,omitempty"`
	InstallationID int64  `json:"github_installation_id,omitempty"`
	PrivateKeyPEM  string `json:"github_private_key_pem,omitempty"`
	Owner          string `json:"config_repo_owner,omitempty"`
	Repo           string `json:"config_repo_name,omitempty"`
	BaseBranch     string `json:"base_branch,omitempty"`
}

func (p configPRParams) isConfigured() bool {
	return len(p.missingFields()) == 0
}

func (p configPRParams) missingFields() []string {
	var missing []string
	if p.AppID <= 0 {
		missing = append(missing, "github_app_id")
	}
	if p.InstallationID <= 0 {
		missing = append(missing, "github_installation_id")
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		missing = append(missing, "github_private_key_pem")
	}
	if strings.TrimSpace(p.Owner) == "" {
		missing = append(missing, "config_repo_owner")
	}
	if strings.TrimSpace(p.Repo) == "" {
		missing = append(missing, "config_repo_name")
	}
	return missing
}

func (s *Server) checkFirstBootMode(ctx context.Context, action string) (int, error) {
	if s.deps.K8s == nil {
		return http.StatusOK, nil
	}
	info, err := s.deps.K8s.DetectMode(ctx)
	if err != nil {
		return http.StatusBadGateway, err
	}
	if info.Mode == k8sboot.ModeDay2 {
		return http.StatusForbidden, oops.In(errDomain).Errorf("%s is disabled in day-2 mode", action)
	}
	return http.StatusOK, nil
}

func (s *Server) requireFirstBootMode(w http.ResponseWriter, r *http.Request, action string) bool {
	if status, err := s.checkFirstBootMode(r.Context(), action); err != nil {
		writeError(w, status, err)
		return false
	}
	return true
}

func parseGitHubRepoURL(rawURL string) (string, string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	var pathPart string
	switch {
	case strings.HasPrefix(trimmed, "git@github.com:"):
		pathPart = strings.TrimPrefix(trimmed, "git@github.com:")
	default:
		u, err := url.Parse(trimmed)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", false
		}
		pathPart = strings.TrimPrefix(u.Path, "/")
	}
	pathPart = strings.TrimSuffix(strings.TrimSuffix(pathPart, "/"), ".git")
	parts := strings.Split(pathPart, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func populateRepoFromURL(p *configPRParams, rawURL string) {
	if owner, repo, ok := parseGitHubRepoURL(rawURL); ok {
		p.Owner = owner
		p.Repo = repo
	}
}

func replaceTemplatePlaceholders(content, owner, repo string) string {
	updated := strings.ReplaceAll(
		content,
		"https://github.com/"+templateOwnerToken+"/aerial-config.git",
		"https://github.com/"+owner+"/"+repo+".git",
	)
	return strings.ReplaceAll(updated, templateOwnerToken, owner)
}

func validateBootstrapGitHubApp(p configPRParams) error {
	var missing []string
	if p.AppID <= 0 {
		missing = append(missing, "github_app_id")
	}
	if p.InstallationID <= 0 {
		missing = append(missing, "github_installation_id")
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		missing = append(missing, "github_private_key_pem")
	}
	if strings.TrimSpace(p.Owner) == "" {
		missing = append(missing, "config_repo_owner")
	}
	if strings.TrimSpace(p.Repo) == "" {
		missing = append(missing, "config_repo_name")
	}
	if len(missing) > 0 {
		return oops.In(errDomain).Errorf("missing required GitHub App credentials or config repo coordinates: %s", strings.Join(missing, ", "))
	}
	return nil
}

func buildBootstrapSecretData(discordBotToken string, prParams configPRParams) map[string][]byte {
	secretData := map[string][]byte{
		discordBotTokenKey: []byte(strings.TrimSpace(discordBotToken)),
	}
	if strings.TrimSpace(prParams.PrivateKeyPEM) != "" {
		secretData["GITHUB_APP_PRIVATE_KEY"] = []byte(prParams.PrivateKeyPEM)
	}
	return secretData
}

func buildBootstrapWizardState(prParams configPRParams) map[string][]byte {
	wizardState := map[string][]byte{}
	if prParams.AppID > 0 {
		wizardState["GITHUB_APP_ID"] = []byte(strconv.FormatInt(prParams.AppID, 10))
	}
	if prParams.InstallationID > 0 {
		wizardState["GITHUB_APP_INSTALLATION_ID"] = []byte(strconv.FormatInt(prParams.InstallationID, 10))
	}
	return wizardState
}

func (s *Server) persistBootstrapState(ctx context.Context, discordToken string, prParams configPRParams) error {
	secretData := buildBootstrapSecretData(discordToken, prParams)
	if err := s.deps.K8s.ApplyBootstrapSecrets(ctx, secretData); err != nil {
		return err
	}
	if wizardState := buildBootstrapWizardState(prParams); len(wizardState) > 0 {
		if err := s.deps.K8s.ApplyWizardState(ctx, wizardState); err != nil {
			return err
		}
	}
	if s.seedBootstrapSecretsInInfisical(ctx, secretData) {
		if err := s.deps.K8s.DeleteBootstrapSecrets(ctx); err != nil {
			slog.WarnContext(ctx, "best-effort delete aerial-bootstrap-secrets failed", "error", err)
		}
	}
	return nil
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if s.deps.K8s == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured"))
		return
	}
	if !s.requireFirstBootMode(w, r, "bootstrap") {
		return
	}
	var req struct {
		DiscordBotToken           string `json:"discord_bot_token"`
		AssistantName             string `json:"assistant_name,omitempty"`
		SystemChannelID           string `json:"system_channel_id,omitempty"`
		Timezone                  string `json:"timezone,omitempty"`
		AdminUser                 string `json:"admin_user,omitempty"`
		ProvisionClusterHeartbeat *bool  `json:"provision_cluster_heartbeat,omitempty"`
		GitHubAppID               int64  `json:"github_app_id"`
		GitHubInstallationID      int64  `json:"github_installation_id"`
		GitHubPrivateKeyPEM       string `json:"github_private_key_pem"`
		ConfigRepoURL             string `json:"config_repo_url"`
		ConfigRepoOwner           string `json:"config_repo_owner,omitempty"`
		ConfigRepoName            string `json:"config_repo_name,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	discordToken := strings.TrimSpace(req.DiscordBotToken)
	if discordToken == "" {
		discordToken = s.resolveStoredDiscordBotToken(r.Context(), "")
	}
	if discordToken == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("discord_bot_token is required"))
		return
	}
	if strings.TrimSpace(req.ConfigRepoURL) == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("config_repo_url is required"))
		return
	}

	var ruleContent string
	if strings.TrimSpace(req.AssistantName) != "" {
		var err error
		ruleContent, err = discordbot.RenderIdentityRule(req.AssistantName)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}

	prParams := s.resolvePRParams(r.Context(), configPRParams{
		AppID:          req.GitHubAppID,
		InstallationID: req.GitHubInstallationID,
		PrivateKeyPEM:  req.GitHubPrivateKeyPEM,
		Owner:          req.ConfigRepoOwner,
		Repo:           req.ConfigRepoName,
	})
	populateRepoFromURL(&prParams, req.ConfigRepoURL)
	if err := validateBootstrapGitHubApp(prParams); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.ghApp.VerifyAppAccess(r.Context(), githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
	}); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errGitHubAppUpstream) {
			status = http.StatusBadGateway
		}
		writeError(w, status, err)
		return
	}

	s.mu.Lock()
	s.storedAppID = prParams.AppID
	s.storedInstallationID = prParams.InstallationID
	s.storedAppPEM = prParams.PrivateKeyPEM
	s.mu.Unlock()

	provisionHB := true
	if req.ProvisionClusterHeartbeat != nil {
		provisionHB = *req.ProvisionClusterHeartbeat
	}
	prOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		Branch:         "setup/bootstrap",
		Title:          "Configure GitHub App git-sync auth and bootstrap settings",
		Body:           "Configure GITHUB_APP_ID / GITHUB_APP_INSTALLATION_ID in k8s/cluster-overrides.yaml via Setup Wizard.",
		DirectCommit:   true,
	}

	prefetched, err := s.prefetchBootstrapInputs(r.Context(), bootstrapPrefetchParams{
		discordToken:    discordToken,
		configRepoURL:   req.ConfigRepoURL,
		systemChannelID: req.SystemChannelID,
		timezone:        req.Timezone,
		adminUser:       req.AdminUser,
		provisionHB:     provisionHB,
		prConfigured:    prParams.isConfigured(),
		prParams:        prParams,
		prOpts:          prOpts,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	resp := map[string]any{
		"bootstrapped": true,
	}

	adminUser := strings.TrimSpace(req.AdminUser)
	if adminUser == "" {
		adminUser = prefetched.botOwnerID
	}
	cfgPatch := harness.BootstrapConfigPatch{
		GitHubAppID:              prParams.AppID,
		GitHubInstallationID:     prParams.InstallationID,
		Timezone:                 req.Timezone,
		AdminUser:                adminUser,
		SystemChannel:            prefetched.systemChannel,
		EnabledCredentialEngines: s.savedCredentialEngines(r.Context()),
	}
	pr, err := s.openBootstrapConfigPR(r.Context(), prParams, prOpts, ruleContent, cfgPatch, req.SystemChannelID, prefetched, resp)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := s.applyBootstrapClusterState(r.Context(), discordToken, req.ConfigRepoURL, req.SystemChannelID, prParams, pr); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	if provisionHB && strings.TrimSpace(req.SystemChannelID) != "" {
		if prefetched.heartbeatStatus != "" {
			resp["cluster_heartbeat_status"] = prefetched.heartbeatStatus
		} else {
			resp["cluster_heartbeat_status"] = statusDeferred
		}
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func (s *Server) resolveBootstrapBotOwnerID(ctx context.Context, discordToken string) string {
	s.mu.Lock()
	if s.cachedDiscordBot != nil && s.cachedDiscordBotToken == discordToken && s.cachedDiscordBot.OwnerID != "" {
		ownerID := s.cachedDiscordBot.OwnerID
		s.mu.Unlock()
		return ownerID
	}
	s.mu.Unlock()

	identity, err := s.deps.Discord.VerifyBotToken(ctx, discordToken)
	if err != nil {
		return ""
	}
	return identity.OwnerID
}

func (s *Server) resolveBootstrapSystemChannel(ctx context.Context, discordToken, channelID string) string {
	trimmed := strings.TrimSpace(channelID)
	if trimmed == "" || s.deps.Discord == nil {
		return trimmed
	}
	chInfo, err := s.deps.Discord.ResolveChannel(ctx, discordToken, trimmed)
	if err != nil {
		return trimmed
	}
	if resolvedName := strings.TrimSpace(chInfo.Name); resolvedName != "" {
		return resolvedName
	}
	return trimmed
}

func (s *Server) handleClusterHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SystemChannelID string `json:"system_channel_id"`
		Timezone        string `json:"timezone,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.SystemChannelID) == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("system_channel_id is required"))
		return
	}
	s.provisionHaroSchedule(w, r, "cluster_heartbeat_status", "cluster heartbeat provisioning", func(ctx context.Context) error {
		return s.deps.Haro.ProvisionClusterTelemetryHeartbeat(ctx, haroclient.ClusterHeartbeatOptions{
			ChannelID: req.SystemChannelID,
			Timezone:  req.Timezone,
		})
	})
}

func isTransientHaroError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return true
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	if oopsErr, ok := oops.AsOops(err); ok {
		if code, ok := oopsErr.Context()["status_code"].(int); ok && code >= http.StatusInternalServerError && code < 600 {
			return true
		}
	}
	return false
}

func (s *Server) handleIdentity(w http.ResponseWriter, r *http.Request) {
	var req struct {
		configPRParams

		AssistantName string `json:"assistant_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	ruleContent, err := discordbot.RenderIdentityRule(req.AssistantName)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	resp := map[string]any{
		"path":    identityRulePath,
		"content": ruleContent,
	}
	prParams := s.resolvePRParams(r.Context(), req.configPRParams)
	if prParams.isConfigured() {
		pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
			AppID:          prParams.AppID,
			InstallationID: prParams.InstallationID,
			PrivateKeyPEM:  prParams.PrivateKeyPEM,
			Owner:          prParams.Owner,
			Repo:           prParams.Repo,
			BaseBranch:     prParams.BaseBranch,
			Branch:         "setup/identity",
			Title:          "Update assistant identity rule",
			Body:           "Update rules/common/01-identity.md via Setup Wizard.",
			Files:          map[string]string{identityRulePath: ruleContent},
			DirectCommit:   true,
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
	} else {
		resp["pr_skipped"] = true
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

type addonCatalogEntry struct {
	Name         string `json:"name"`
	DisplayName  string `json:"display_name"`
	MultiAccount bool   `json:"multi_account"`
}

func (*Server) handleListAddons(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"addons": []addonCatalogEntry{
			{Name: addonGoogle, DisplayName: addonDisplayGoogle, MultiAccount: false},
			{Name: addonBluesky, DisplayName: addonDisplayBluesky, MultiAccount: true},
			{Name: addonX, DisplayName: addonDisplayX, MultiAccount: true},
			{Name: addonHomeAssistant, DisplayName: addonDisplayHomeAssistant, MultiAccount: false},
			{Name: addonCloudflare, DisplayName: addonDisplayCloudflare, MultiAccount: false},
			{Name: addonTwilio, DisplayName: addonDisplayTwilio, MultiAccount: false},
		},
	})
}

type socialAccountInput struct {
	Alias                   string   `json:"alias"`
	Handle                  string   `json:"handle,omitempty"`
	Scopes                  []string `json:"scopes,omitempty"`
	RequireApprovalOnWrites bool     `json:"require_approval_on_writes,omitempty"`
	WatchEvents             *bool    `json:"watch_events,omitempty"`
	ChannelID               string   `json:"channel_id,omitempty"`
}

type configureAddonRequest struct {
	configPRParams

	ProjectID             string               `json:"project_id,omitempty"`
	Secrets               map[string]string    `json:"secrets,omitempty"`
	Hostname              string               `json:"hostname,omitempty"`
	ClientID              string               `json:"client_id,omitempty"`
	CallbackBaseURL       string               `json:"callback_base_url,omitempty"`
	Accounts              []socialAccountInput `json:"accounts,omitempty"`
	ChannelID             string               `json:"channel_id,omitempty"`
	Timezone              string               `json:"timezone,omitempty"`
	PrimaryEmail          string               `json:"primary_email,omitempty"`
	AssistantEmail        string               `json:"assistant_email,omitempty"`
	EnableGmail           bool                 `json:"enable_gmail,omitempty"`
	EnableCalendar        bool                 `json:"enable_calendar,omitempty"`
	ProvisionHeartbeat    *bool                `json:"provision_heartbeat,omitempty"`
	TwilioAccountSID      string               `json:"twilio_account_sid,omitempty"`
	TwilioFromNumber      string               `json:"twilio_from_number,omitempty"`
	PublicWebhookBaseURL  string               `json:"public_webhook_base_url,omitempty"`
	DefaultDiscordChannel string               `json:"default_discord_channel,omitempty"`
	SMSReplyAllowlist     []string             `json:"sms_reply_allowlist,omitempty"`
}

func (s *Server) handleConfigureAddon(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	var req configureAddonRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	prParams := s.resolvePRParams(r.Context(), req.configPRParams)
	rendered, status, err := renderAddonPayload(name, req)
	if err != nil {
		writeError(w, status, err)
		return
	}

	if valErr := validateAddonSecretKeys(req.Secrets, rendered.SecretKeys); valErr != nil {
		writeError(w, http.StatusBadRequest, valErr)
		return
	}

	upserted, status, err := s.upsertAddonSecrets(r.Context(), req.ProjectID, req.Secrets)
	if err != nil {
		writeError(w, status, err)
		return
	}
	if upserted {
		s.forceSyncAddonExternalSecrets(r.Context(), name)
	}

	resp := map[string]any{
		"addon":                  name,
		"mcp_servers":            rendered.MCPServers,
		"callback_urls":          rendered.CallbackURLs,
		"require_approval_tools": rendered.RequireApprovalTools,
	}

	if status, err := s.applyAddonPR(r.Context(), name, prParams, rendered, resp); err != nil {
		writeError(w, status, err)
		return
	}

	if hbStatus := s.maybeProvisionGoogleHeartbeat(r.Context(), name, req); hbStatus != "" {
		resp["heartbeat_status"] = hbStatus
	}
	if watchStatus := s.maybeProvisionSocialWatches(r.Context(), name, req); watchStatus != "" {
		resp["watches_status"] = watchStatus
	}
	s.maybeWireTwilioWebhooks(r.Context(), name, req, resp)

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func (s *Server) applyAddonPR(ctx context.Context, name string, prParams configPRParams, rendered addons.RenderedAddon, resp map[string]any) (int, error) {
	hasPRChanges := len(rendered.Files) > 0 || len(rendered.MCPServers) > 0 || len(rendered.ConfigMapGenerators) > 0
	if !hasPRChanges {
		return http.StatusOK, nil
	}
	if prParams.isConfigured() {
		pr, status, err := s.createAddonPR(ctx, name, prParams, rendered)
		if err != nil {
			return status, err
		}
		resp["pr"] = pr
		s.maybeReconcileFluxConfig(ctx, pr)
		return http.StatusOK, nil
	}
	if name == addonTailscaleFunnel {
		missing := prParams.missingFields()
		return http.StatusPreconditionFailed, oops.In(errDomain).
			With("addon", name).
			With("missing_fields", missing).
			Errorf("cannot enable Tailscale Funnel because automatic repository setup is missing required GitHub configuration (%s); reconnect your GitHub repository and try again", strings.Join(missing, ", "))
	}
	resp["pr_skipped"] = true
	return http.StatusOK, nil
}

func (s *Server) maybeReconcileFluxConfig(ctx context.Context, pr githubapp.PRResult) {
	if !pr.DirectCommit {
		return
	}
	if s.deps.K8s != nil {
		if err := s.deps.K8s.ReconcileFluxGitRepository(ctx, "aerial-config"); err != nil {
			slog.WarnContext(ctx, "reconcile flux gitrepository aerial-config failed", "error", err)
		}
	}
	if s.deps.GitSyncRefresher != nil {
		if err := s.deps.GitSyncRefresher.RefreshGitSync(ctx, "aerial-config"); err != nil {
			slog.WarnContext(ctx, "refresh git-sync aerial-config failed", "error", err)
		}
	}
}

func renderAddonPayload(name string, req configureAddonRequest) (addons.RenderedAddon, int, error) {
	switch name {
	case addonGoogle:
		rendered, err := addons.RenderGoogleAddon(req.ClientID, req.CallbackBaseURL)
		return rendered, http.StatusBadRequest, err
	case addonBluesky:
		accts := make([]addons.BlueskyAccount, 0, len(req.Accounts))
		for _, a := range req.Accounts {
			accts = append(accts, addons.BlueskyAccount{
				Alias:                   a.Alias,
				Handle:                  a.Handle,
				RequireApprovalOnWrites: a.RequireApprovalOnWrites,
			})
		}
		rendered, err := addons.RenderBlueskyAddon(accts)
		return rendered, http.StatusBadRequest, err
	case addonX:
		accts := make([]addons.XAccount, 0, len(req.Accounts))
		for _, a := range req.Accounts {
			accts = append(accts, addons.XAccount{
				Alias:  a.Alias,
				Scopes: a.Scopes,
			})
		}
		rendered, err := addons.RenderXAddon(addons.XAddonConfig{
			ClientID:        req.ClientID,
			CallbackBaseURL: req.CallbackBaseURL,
			Accounts:        accts,
		})
		return rendered, http.StatusBadRequest, err
	case addonHomeAssistant:
		return addons.RenderHomeAssistantAddon(), http.StatusOK, nil
	case addonCloudflare:
		return addons.RenderCloudflareAddon(), http.StatusOK, nil
	case addonTwilio:
		cfg := addons.TwilioAddonConfig{
			AccountSID:            req.TwilioAccountSID,
			FromNumber:            req.TwilioFromNumber,
			PublicWebhookBaseURL:  req.PublicWebhookBaseURL,
			DefaultDiscordChannel: req.DefaultDiscordChannel,
			SMSReplyAllowlist:     req.SMSReplyAllowlist,
		}
		rendered, err := addons.RenderTwilioAddon(cfg)
		return rendered, http.StatusBadRequest, err
	case addonTailscaleFunnel:
		authKey := strings.TrimSpace(req.Secrets["TAILSCALE_AUTHKEY"])
		if authKey == "" {
			return addons.RenderedAddon{}, http.StatusBadRequest, oops.In(errDomain).New("TAILSCALE_AUTHKEY is required")
		}
		if !strings.HasPrefix(authKey, "tskey-auth-") {
			return addons.RenderedAddon{}, http.StatusBadRequest, oops.In(errDomain).New("TAILSCALE_AUTHKEY must start with tskey-auth- (use an auth key, not an OAuth client secret)")
		}
		rendered, err := addons.RenderTailscaleFunnelAddon(req.Hostname)
		return rendered, http.StatusBadRequest, err
	default:
		return addons.RenderedAddon{}, http.StatusNotFound, oops.In(errDomain).With("addon", name).Errorf("unknown addon %q", name)
	}
}

func (s *Server) createAddonPR(ctx context.Context, name string, prParams configPRParams, rendered addons.RenderedAddon) (githubapp.PRResult, int, error) {
	files := maps.Clone(rendered.Files)
	if files == nil {
		files = map[string]string{}
	}
	prOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
		Branch:         "setup/addon-" + name,
		Title:          "Enable " + name + " addon",
		Body:           "Configure " + name + " addon via Setup Wizard.",
		Files:          files,
		DirectCommit:   true,
	}
	if frag, hasOAuth := prOpts.Files[oauthYAMLPath]; hasOAuth {
		existingOAuth, _, err := s.ghApp.ReadFile(ctx, prOpts, oauthYAMLPath)
		if err != nil {
			return githubapp.PRResult{}, http.StatusBadGateway, err
		}
		mergedOAuth, err := addons.MergeOAuthYAML(existingOAuth, frag)
		if err != nil {
			return githubapp.PRResult{}, http.StatusBadRequest, err
		}
		prOpts.Files[oauthYAMLPath] = mergedOAuth
	}
	if len(rendered.MCPServers) > 0 {
		existingCfg, _, err := s.ghApp.ReadFile(ctx, prOpts, configYAMLPath)
		if err != nil {
			return githubapp.PRResult{}, http.StatusBadGateway, err
		}
		mergedCfg, changed, err := addons.MergeAddonMCPServers(existingCfg, rendered.MCPServers, rendered.RequireApprovalTools)
		if err != nil {
			return githubapp.PRResult{}, http.StatusBadRequest, err
		}
		if changed {
			prOpts.Files[configYAMLPath] = mergedCfg
		}
	}
	if status, err := s.mergeAddonKustomization(ctx, &prOpts, rendered.ConfigMapGenerators); err != nil {
		return githubapp.PRResult{}, status, err
	}
	pr, err := s.ghApp.CreateConfigPR(ctx, prOpts)
	if err != nil {
		return githubapp.PRResult{}, http.StatusBadGateway, err
	}
	return pr, http.StatusOK, nil
}

func validateAddonSecretKeys(submitted map[string]string, allowed []string) error {
	for k := range submitted {
		if !slices.Contains(allowed, k) {
			return oops.In(errDomain).With("secret_key", k).Errorf("secret key %q is not allowed for this addon", k)
		}
	}
	return nil
}

func (s *Server) upsertAddonSecrets(ctx context.Context, projectID string, secrets map[string]string) (bool, int, error) {
	if len(secrets) == 0 {
		return false, http.StatusOK, nil
	}
	ic := s.resolveInfisicalClient(ctx)
	if ic == nil {
		return false, http.StatusServiceUnavailable, oops.In(errDomain).New("Infisical is still starting; wait a moment and try again")
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = s.resolveProjectID(ctx, "")
	}
	if pid == "" {
		return false, http.StatusServiceUnavailable, oops.In(errDomain).New("Infisical is still starting (project not ready yet); wait a moment and try again")
	}
	upserted := false
	for k, v := range secrets {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			if err := ic.UpsertSecret(ctx, pid, s.deps.InfisicalEnv, k, trimmed); err != nil {
				return false, http.StatusBadGateway, err
			}
			upserted = true
		}
	}
	return upserted, http.StatusOK, nil
}

func (s *Server) maybeProvisionGoogleHeartbeat(ctx context.Context, name string, req configureAddonRequest) string {
	if name != addonGoogle || (!req.EnableGmail && !req.EnableCalendar) {
		return ""
	}
	if s.deps.Haro == nil {
		return statusDeferred
	}
	err := s.deps.Haro.ProvisionInboxHeartbeat(ctx, haroclient.GoogleHeartbeatOptions{
		ChannelID:      req.ChannelID,
		Timezone:       req.Timezone,
		PrimaryEmail:   req.PrimaryEmail,
		AssistantEmail: req.AssistantEmail,
		EnableGmail:    req.EnableGmail,
		EnableCalendar: req.EnableCalendar,
	})
	if err != nil {
		return statusDeferred
	}
	return statusProvisioned
}

func (s *Server) maybeProvisionSocialWatches(ctx context.Context, name string, req configureAddonRequest) string {
	if name != addonBluesky && name != addonX {
		return ""
	}
	source := addonX
	if name == addonBluesky {
		source = "bsky"
	}
	var provisionedAny, deferredAny bool
	for _, acct := range req.Accounts {
		if acct.WatchEvents != nil && !*acct.WatchEvents {
			continue
		}
		ch := strings.TrimSpace(acct.ChannelID)
		if ch == "" {
			ch = strings.TrimSpace(req.ChannelID)
		}
		if ch == "" {
			continue
		}
		if s.deps.Haro == nil {
			deferredAny = true
			continue
		}
		err := s.deps.Haro.ProvisionSocialEventWatches(ctx, haroclient.SocialWatchOptions{
			ChannelID: ch,
			Source:    source,
			Alias:     strings.ToLower(strings.TrimSpace(acct.Alias)),
			Handle:    acct.Handle,
		})
		if err != nil {
			deferredAny = true
		} else {
			provisionedAny = true
		}
	}
	if deferredAny {
		return statusDeferred
	}
	if provisionedAny {
		return statusProvisioned
	}
	return ""
}

func (s *Server) resolveInfisicalClient(ctx context.Context) InfisicalClient {
	s.mu.Lock()
	if s.infisicalClient != nil {
		ic := s.infisicalClient
		s.mu.Unlock()
		return ic
	}
	s.mu.Unlock()

	if s.deps.K8s == nil || s.deps.NewInfisicalClient == nil {
		return nil
	}
	tok, err := s.deps.K8s.GetInfisicalToken(ctx)
	if err != nil || strings.TrimSpace(tok) == "" {
		return nil
	}
	ic, err := s.deps.NewInfisicalClient(strings.TrimSpace(tok))
	if err != nil || ic == nil {
		return nil
	}
	s.mu.Lock()
	if s.infisicalClient == nil {
		s.infisicalClient = ic
	}
	cached := s.infisicalClient
	s.mu.Unlock()
	return cached
}

func (s *Server) seedBootstrapSecretsInInfisical(ctx context.Context, secretData map[string][]byte) bool {
	ic := s.resolveInfisicalClient(ctx)
	if ic == nil {
		return false
	}
	pid := s.resolveProjectID(ctx, "")
	if pid == "" {
		return false
	}
	var writtenKeys []string
	attempted := 0
	allSeeded := true
	for key, raw := range secretData {
		val := strings.TrimSpace(string(raw))
		if val == "" {
			continue
		}
		attempted++
		if err := ic.UpsertSecret(ctx, pid, s.deps.InfisicalEnv, key, val); err != nil {
			slog.WarnContext(ctx, "best-effort seed bootstrap secret in infisical failed", "key", key, "error", err)
			allSeeded = false
			continue
		}
		writtenKeys = append(writtenKeys, key)
	}
	slices.Sort(writtenKeys)
	s.forceSyncExternalSecretsForKeys(ctx, writtenKeys...)
	return attempted > 0 && allSeeded
}

func (s *Server) resolveProjectID(ctx context.Context, slug string) string {
	if id := strings.TrimSpace(s.deps.InfisicalProjectID); id != "" {
		return id
	}
	ic := s.resolveInfisicalClient(ctx)
	if ic == nil {
		return ""
	}
	if slug == "" && s.deps.K8s != nil {
		if info, err := s.deps.K8s.DetectMode(ctx); err == nil {
			slug = info.InfisicalProjectSlug
		}
	}
	if slug == "" {
		return ""
	}
	id, err := ic.ResolveProjectID(ctx, slug)
	if err != nil {
		return ""
	}
	return id
}

func (s *Server) staticHandler() http.Handler {
	if s.deps.StaticFS == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, nil)
		})
	}
	indexData, indexErr := fs.ReadFile(s.deps.StaticFS, "index.html")
	var indexETag string
	if indexErr == nil {
		sum := sha256.Sum256(indexData)
		indexETag = `"` + hex.EncodeToString(sum[:]) + `"`
	}
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		if indexErr != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", indexETag)
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && etagMatches(r.Header.Get("If-None-Match"), indexETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		if _, writeErr := w.Write(indexData); writeErr != nil {
			return
		}
	}

	fileServer := http.FileServer(http.FS(s.deps.StaticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "index.html" {
			serveIndex(w, r)
			return
		}
		if f, err := s.deps.StaticFS.Open(clean); err == nil {
			info, statErr := f.Stat()
			if closeErr := f.Close(); closeErr != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if statErr == nil && info.IsDir() {
				serveIndex(w, r)
				return
			}
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA fallback to index.html.
		serveIndex(w, r)
	})
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	for part := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" || candidate == etag || strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}

func decodeJSON(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read request body")
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return oops.In(errDomain).Wrapf(err, "decode json request")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		return
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{
		"error": err.Error(),
	})
}
