// Package server implements the setup-wizard HTTP API, guard middleware wiring,
// and static SPA serving.
package server

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

const (
	errDomain           = "setup-wizard.server"
	defaultInfisicalEnv = "prod"
	maxJSONBodyBytes    = 1 << 20
	defaultHTTPTimeout  = 15 * time.Second
	identityRulePath    = "rules/common/01-identity.md"
	statusDeferred      = "deferred"
	statusProvisioned   = "provisioned"
	addonBluesky        = "bluesky"
	addonGoogle         = "google"
	addonX              = "x"
)

// InfisicalClient is the narrow write-only Infisical interface required by Server.
type InfisicalClient interface {
	ResolveProjectID(ctx context.Context, projectSlug string) (string, error)
	UpsertSecret(ctx context.Context, projectID, env, key, value string) error
	SecretExists(ctx context.Context, projectID, env, key string) (bool, error)
}

// K8sClient is the narrow Kubernetes bootstrap interface required by Server.
type K8sClient interface {
	DetectMode(ctx context.Context) (k8sboot.ModeInfo, error)
	ClusterStatus(ctx context.Context) (k8sboot.ClusterSummary, error)
	ApplyBootstrapSecrets(ctx context.Context, data map[string][]byte) error
	ApplyFluxGitRepository(ctx context.Context, repoURL, secretRef string) error
}

// DiscordClient verifies Discord bot tokens.
type DiscordClient interface {
	VerifyBotToken(ctx context.Context, token string) (discordbot.BotIdentity, error)
}

// HaroClient provisions heartbeats and social event watches in Haro.
type HaroClient interface {
	ProvisionInboxHeartbeat(ctx context.Context, opts haroclient.GoogleHeartbeatOptions) error
	ProvisionClusterTelemetryHeartbeat(ctx context.Context, opts haroclient.ClusterHeartbeatOptions) error
	ProvisionSocialEventWatches(ctx context.Context, opts haroclient.SocialWatchOptions) error
}

// GitHubAppClient exchanges manifest codes and opens configuration Pull Requests.
type GitHubAppClient interface {
	ExchangeManifestCode(ctx context.Context, code string) (githubapp.AppCredentials, error)
	CreateConfigPR(ctx context.Context, opts githubapp.ConfigPROptions) (githubapp.PRResult, error)
}

type defaultGitHubAppClient struct {
	apiBaseURL string
	httpClient *http.Client
}

func (d defaultGitHubAppClient) ExchangeManifestCode(ctx context.Context, code string) (githubapp.AppCredentials, error) {
	return githubapp.ExchangeManifestCode(ctx, d.httpClient, d.apiBaseURL, code)
}

func (d defaultGitHubAppClient) CreateConfigPR(ctx context.Context, opts githubapp.ConfigPROptions) (githubapp.PRResult, error) {
	if opts.APIBaseURL == "" {
		opts.APIBaseURL = d.apiBaseURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = d.httpClient
	}
	return githubapp.CreateConfigPR(ctx, opts)
}

// Deps holds all explicit dependencies for Server.
type Deps struct {
	GuardOptions       guard.Options
	Infisical          InfisicalClient
	K8s                K8sClient
	Discord            DiscordClient
	Haro               HaroClient
	GitHubApp          GitHubAppClient
	StaticFS           fs.FS
	EgressOAuthBaseURL string
	InfisicalProjectID string
	InfisicalEnv       string
	HTTPClient         *http.Client
}

// Server serves the setup-wizard HTTP API and static UI.
type Server struct {
	deps       Deps
	httpClient *http.Client
	guardMW    func(http.Handler) http.Handler
	ghApp      GitHubAppClient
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
		gh = defaultGitHubAppClient{httpClient: hc}
	}
	env := strings.TrimSpace(deps.InfisicalEnv)
	if env == "" {
		env = defaultInfisicalEnv
	}
	deps.InfisicalEnv = env
	return &Server{
		deps:       deps,
		httpClient: hc,
		guardMW:    guard.NewMiddleware(deps.GuardOptions),
		ghApp:      gh,
	}
}

// Handler returns the root http.Handler with /healthz, guarded /api/* routes, and SPA static serving.
func (s *Server) Handler() http.Handler {
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/status", s.handleStatus)
	apiMux.HandleFunc("POST /api/discord/verify", s.handleDiscordVerify)
	apiMux.HandleFunc("POST /api/github/manifest", s.handleGitHubManifest)
	apiMux.HandleFunc("GET /api/github/callback", s.handleGitHubCallback)
	apiMux.HandleFunc("POST /api/bootstrap", s.handleBootstrap)
	apiMux.HandleFunc("POST /api/identity", s.handleIdentity)
	apiMux.HandleFunc("GET /api/engines", s.handleListEngines)
	apiMux.HandleFunc("POST /api/engines/auth", s.handleEnginesAuth)
	apiMux.HandleFunc("GET /api/addons", s.handleListAddons)
	apiMux.HandleFunc("POST /api/addons/{name}", s.handleConfigureAddon)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", s.handleHealthz)
	root.Handle("/api/", s.guardMW(apiMux))
	root.Handle("/", s.staticHandler())
	return root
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
	if s.deps.K8s != nil {
		modeInfo, err := s.deps.K8s.DetectMode(ctx)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["mode"] = modeInfo.Mode
		resp["mode_info"] = modeInfo
		projectSlug = modeInfo.InfisicalProjectSlug

		clusterStatus, err := s.deps.K8s.ClusterStatus(ctx)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["cluster"] = clusterStatus
	}

	if s.deps.Infisical != nil {
		projectID := s.resolveProjectID(ctx, projectSlug)
		if projectID != "" {
			secretsPresence := map[string]bool{}
			for _, key := range []string{
				"DISCORD_BOT_TOKEN",
				"GITHUB_APP_PRIVATE_KEY",
				"GEMINI_HARNESS_API_KEY",
				"CLAUDE_CODE_OAUTH_TOKEN",
				"CODEX_AUTH_JSON",
				"MUSE_AUTH_JSON",
				"GOOGLE_OAUTH_CLIENT_ID",
				"X_OAUTH_CLIENT_SECRET",
				"HA_TOKEN",
				"CLOUDFLARE_MCP_TOKEN",
			} {
				if exists, err := s.deps.Infisical.SecretExists(ctx, projectID, s.deps.InfisicalEnv, key); err == nil {
					secretsPresence[key] = exists
				}
			}
			resp["configured_keys"] = secretsPresence
		}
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/oauth/status", http.NoBody)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build oauth status request")
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "fetch oauth status")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("oauth status returned %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read oauth status")
	}
	var out any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode oauth status")
	}
	return out, nil
}

func (s *Server) handleDiscordVerify(w http.ResponseWriter, r *http.Request) {
	if s.deps.Discord == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("discord client not configured"))
		return
	}
	var req struct {
		BotToken string `json:"bot_token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	identity, err := s.deps.Discord.VerifyBotToken(r.Context(), req.BotToken)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, identity)
}

func (*Server) handleGitHubManifest(w http.ResponseWriter, r *http.Request) {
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
	manifest, err := githubapp.BuildManifest(githubapp.ManifestOptions{
		Name:        req.Name,
		URL:         req.URL,
		RedirectURL: req.RedirectURL,
		SetupURL:    req.SetupURL,
		Public:      req.Public,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, manifest)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("code query parameter is required"))
		return
	}
	creds, err := s.ghApp.ExchangeManifestCode(r.Context(), code)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	if err := s.storeGitHubAppCreds(r.Context(), creds); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(map[string]any{
		"app_id":   creds.AppID,
		"slug":     creds.Slug,
		"html_url": creds.HTMLURL,
		"stored":   true,
	}))
}

func (s *Server) storeGitHubAppCreds(ctx context.Context, creds githubapp.AppCredentials) error {
	appIDStr := strconv.FormatInt(creds.AppID, 10)
	if s.deps.K8s != nil {
		secretData := map[string][]byte{
			"GITHUB_APP_ID":          []byte(appIDStr),
			"GITHUB_APP_PRIVATE_KEY": []byte(creds.PEM),
		}
		if err := s.deps.K8s.ApplyBootstrapSecrets(ctx, secretData); err != nil {
			return err
		}
	}
	if s.deps.Infisical == nil {
		return nil
	}
	projectID := s.resolveProjectID(ctx, "")
	if projectID == "" {
		return nil
	}
	if err := s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_APP_ID", appIDStr); err != nil {
		return err
	}
	return s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY", creds.PEM)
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
	return p.AppID > 0 && p.InstallationID > 0 && strings.TrimSpace(p.PrivateKeyPEM) != "" &&
		strings.TrimSpace(p.Owner) != "" && strings.TrimSpace(p.Repo) != ""
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if s.deps.K8s == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured"))
		return
	}
	var req struct {
		DiscordBotToken           string `json:"discord_bot_token"`
		AssistantName             string `json:"assistant_name,omitempty"`
		SystemChannelID           string `json:"system_channel_id,omitempty"`
		Timezone                  string `json:"timezone,omitempty"`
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
	if strings.TrimSpace(req.DiscordBotToken) == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("discord_bot_token is required"))
		return
	}
	if strings.TrimSpace(req.ConfigRepoURL) == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("config_repo_url is required"))
		return
	}

	secretData := map[string][]byte{
		"DISCORD_BOT_TOKEN": []byte(strings.TrimSpace(req.DiscordBotToken)),
	}
	if req.GitHubAppID > 0 {
		secretData["GITHUB_APP_ID"] = []byte(strconv.FormatInt(req.GitHubAppID, 10))
	}
	if req.GitHubInstallationID > 0 {
		secretData["GITHUB_APP_INSTALLATION_ID"] = []byte(strconv.FormatInt(req.GitHubInstallationID, 10))
	}
	if strings.TrimSpace(req.GitHubPrivateKeyPEM) != "" {
		secretData["GITHUB_APP_PRIVATE_KEY"] = []byte(req.GitHubPrivateKeyPEM)
	}

	if err := s.deps.K8s.ApplyBootstrapSecrets(r.Context(), secretData); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := s.deps.K8s.ApplyFluxGitRepository(r.Context(), req.ConfigRepoURL, "github-app-auth"); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	resp := map[string]any{
		"bootstrapped": true,
	}

	if strings.TrimSpace(req.AssistantName) != "" {
		ruleContent, err := discordbot.RenderIdentityRule(req.AssistantName)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		prParams := configPRParams{
			AppID:          req.GitHubAppID,
			InstallationID: req.GitHubInstallationID,
			PrivateKeyPEM:  req.GitHubPrivateKeyPEM,
			Owner:          req.ConfigRepoOwner,
			Repo:           req.ConfigRepoName,
		}
		if prParams.isConfigured() {
			pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
				AppID:          prParams.AppID,
				InstallationID: prParams.InstallationID,
				PrivateKeyPEM:  prParams.PrivateKeyPEM,
				Owner:          prParams.Owner,
				Repo:           prParams.Repo,
				Branch:         "setup/identity",
				Title:          "Set assistant identity rule",
				Body:           "Configure rules/common/01-identity.md via Setup Wizard.",
				Files:          map[string]string{identityRulePath: ruleContent},
			})
			if err != nil {
				writeError(w, http.StatusBadGateway, err)
				return
			}
			resp["identity_pr"] = pr
		}
		resp["identity_rule_rendered"] = true
	}

	provisionHB := true
	if req.ProvisionClusterHeartbeat != nil {
		provisionHB = *req.ProvisionClusterHeartbeat
	}
	if provisionHB && strings.TrimSpace(req.SystemChannelID) != "" {
		if s.deps.Haro == nil {
			resp["cluster_heartbeat_status"] = statusDeferred
		} else if err := s.deps.Haro.ProvisionClusterTelemetryHeartbeat(r.Context(), haroclient.ClusterHeartbeatOptions{
			ChannelID: req.SystemChannelID,
			Timezone:  req.Timezone,
		}); err != nil {
			resp["cluster_heartbeat_status"] = statusDeferred
		} else {
			resp["cluster_heartbeat_status"] = statusProvisioned
		}
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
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
	if req.isConfigured() {
		pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
			AppID:          req.AppID,
			InstallationID: req.InstallationID,
			PrivateKeyPEM:  req.PrivateKeyPEM,
			Owner:          req.Owner,
			Repo:           req.Repo,
			BaseBranch:     req.BaseBranch,
			Branch:         "setup/identity",
			Title:          "Update assistant identity rule",
			Body:           "Update rules/common/01-identity.md via Setup Wizard.",
			Files:          map[string]string{identityRulePath: ruleContent},
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func (*Server) handleListEngines(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": harness.SupportedEngines(),
	})
}

func (s *Server) handleEnginesAuth(w http.ResponseWriter, r *http.Request) {
	if s.deps.Infisical == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("infisical client not configured"))
		return
	}
	var req struct {
		harness.SaveCredentialsRequest
		configPRParams

		ProjectID string `json:"project_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if projectID == "" {
		projectID = s.resolveProjectID(r.Context(), "")
	}
	result, err := harness.SaveEngineCredentials(r.Context(), s.deps.Infisical, projectID, req.SaveCredentialsRequest)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	resp := map[string]any{
		"engine":       result.Engine,
		"model":        result.Model,
		"stored_keys":  result.StoredKeys,
		"patch_needed": result.PatchNeeded,
	}
	if result.PatchNeeded && req.isConfigured() {
		pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
			AppID:          req.AppID,
			InstallationID: req.InstallationID,
			PrivateKeyPEM:  req.PrivateKeyPEM,
			Owner:          req.Owner,
			Repo:           req.Repo,
			BaseBranch:     req.BaseBranch,
			Branch:         "setup/engine-" + result.Engine,
			Title:          "Set default LLM engine to " + result.Engine,
			Body:           "Update default engine/model in config.yaml via Setup Wizard.",
			Files:          result.ConfigPatch,
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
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
			{Name: addonGoogle, DisplayName: "Google Workspace", MultiAccount: false},
			{Name: addonBluesky, DisplayName: "Bluesky", MultiAccount: true},
			{Name: addonX, DisplayName: "X (Twitter)", MultiAccount: true},
			{Name: "homeassistant", DisplayName: "Home Assistant", MultiAccount: false},
			{Name: "cloudflare", DisplayName: "Cloudflare", MultiAccount: false},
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

	ProjectID          string               `json:"project_id,omitempty"`
	Secrets            map[string]string    `json:"secrets,omitempty"`
	ClientID           string               `json:"client_id,omitempty"`
	CallbackBaseURL    string               `json:"callback_base_url,omitempty"`
	Accounts           []socialAccountInput `json:"accounts,omitempty"`
	ChannelID          string               `json:"channel_id,omitempty"`
	Timezone           string               `json:"timezone,omitempty"`
	PrimaryEmail       string               `json:"primary_email,omitempty"`
	AssistantEmail     string               `json:"assistant_email,omitempty"`
	EnableGmail        bool                 `json:"enable_gmail,omitempty"`
	EnableCalendar     bool                 `json:"enable_calendar,omitempty"`
	ProvisionHeartbeat *bool                `json:"provision_heartbeat,omitempty"`
}

func (s *Server) handleConfigureAddon(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PathValue("name")))
	var req configureAddonRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	rendered, status, err := renderAddonPayload(name, req)
	if err != nil {
		writeError(w, status, err)
		return
	}

	if err := s.upsertAddonSecrets(r.Context(), req.ProjectID, req.Secrets); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	resp := map[string]any{
		"addon":                  name,
		"mcp_servers":            rendered.MCPServers,
		"callback_urls":          rendered.CallbackURLs,
		"require_approval_tools": rendered.RequireApprovalTools,
	}

	if req.isConfigured() && len(rendered.Files) > 0 {
		pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
			AppID:          req.AppID,
			InstallationID: req.InstallationID,
			PrivateKeyPEM:  req.PrivateKeyPEM,
			Owner:          req.Owner,
			Repo:           req.Repo,
			BaseBranch:     req.BaseBranch,
			Branch:         "setup/addon-" + name,
			Title:          "Enable " + name + " addon",
			Body:           "Configure " + name + " addon via Setup Wizard.",
			Files:          rendered.Files,
		})
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
	}

	if hbStatus := s.maybeProvisionGoogleHeartbeat(r.Context(), name, req); hbStatus != "" {
		resp["heartbeat_status"] = hbStatus
	}
	if watchStatus := s.maybeProvisionSocialWatches(r.Context(), name, req); watchStatus != "" {
		resp["watches_status"] = watchStatus
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

func renderAddonPayload(name string, req configureAddonRequest) (addons.RenderedAddon, int, error) {
	switch name {
	case addonGoogle:
		return addons.RenderGoogleAddon(), http.StatusOK, nil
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
	case "homeassistant":
		return addons.RenderHomeAssistantAddon(), http.StatusOK, nil
	case "cloudflare":
		return addons.RenderCloudflareAddon(), http.StatusOK, nil
	default:
		return addons.RenderedAddon{}, http.StatusNotFound, oops.In(errDomain).With("addon", name).Errorf("unknown addon %q", name)
	}
}

func (s *Server) upsertAddonSecrets(ctx context.Context, projectID string, secrets map[string]string) error {
	if len(secrets) == 0 || s.deps.Infisical == nil {
		return nil
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = s.resolveProjectID(ctx, "")
	}
	for k, v := range secrets {
		if strings.TrimSpace(v) == "" {
			continue
		}
		if err := s.deps.Infisical.UpsertSecret(ctx, pid, s.deps.InfisicalEnv, k, strings.TrimSpace(v)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) maybeProvisionGoogleHeartbeat(ctx context.Context, name string, req configureAddonRequest) string {
	if name != addonGoogle || (!req.EnableGmail && !req.EnableCalendar) {
		return ""
	}
	if req.ProvisionHeartbeat != nil && !*req.ProvisionHeartbeat {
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
			Alias:     acct.Alias,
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

func (s *Server) resolveProjectID(ctx context.Context, slug string) string {
	if id := strings.TrimSpace(s.deps.InfisicalProjectID); id != "" {
		return id
	}
	if s.deps.Infisical == nil {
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
	id, err := s.deps.Infisical.ResolveProjectID(ctx, slug)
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
	fileServer := http.FileServer(http.FS(s.deps.StaticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := s.deps.StaticFS.Open(clean); err == nil {
			if closeErr := f.Close(); closeErr != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// SPA fallback to index.html.
		data, err := fs.ReadFile(s.deps.StaticFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if _, writeErr := w.Write(data); writeErr != nil {
			return
		}
	})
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
