package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

const (
	webhookStatusWaitingForFunnel       = "waiting_for_funnel"
	webhookStatusWired                  = "wired"
	webhookStatusCustomURLConfigured    = "custom_url_configured"
	webhookStatusGitHubAppNotConfigured = "github_app_not_configured"
	webhookStatusFunnelError            = "funnel_error"
)

var requiredSynapseWebhookEvents = []string{
	"push",
	"pull_request",
	"pull_request_review",
	"check_run",
	"workflow_run",
}

type webhookSyncRequest struct {
	Force bool `json:"force"`
}

type webhookSyncResponse struct {
	Status                 string `json:"status"`
	FunnelReady            bool   `json:"funnel_ready"`
	FunnelFQDN             string `json:"funnel_fqdn,omitempty"`
	WebhookURL             string `json:"webhook_url,omitempty"`
	CurrentURL             string `json:"current_url,omitempty"`
	GitHubWired            bool   `json:"github_wired"`
	GitHubEventsConfigured bool   `json:"github_events_configured"`
	GitHubAppSettingsURL   string `json:"github_app_settings_url,omitempty"`
	SynapseSyncPending     bool   `json:"synapse_sync_pending,omitempty"`
	FunnelErrorCode        string `json:"funnel_error_code,omitempty"`
	FunnelError            string `json:"funnel_error,omitempty"`
}

func hasAllSynapseEvents(events []string) bool {
	for _, req := range requiredSynapseWebhookEvents {
		if !slices.Contains(events, req) {
			return false
		}
	}
	return true
}

func isCustomWebhookURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.EqualFold(trimmed, githubapp.DefaultWebhookPlaceholderURL) {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return true
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return !strings.HasSuffix(host, ".ts.net")
}

func (s *Server) resolveWebhookProjectID(ctx context.Context) string {
	var slug string
	if s.deps.K8s != nil {
		if info, err := s.deps.K8s.DetectMode(ctx); err == nil {
			slug = info.InfisicalProjectSlug
		}
	}
	return s.resolveProjectID(ctx, slug)
}

func (s *Server) resolveStoredGitHubAppCreds(ctx context.Context) (int64, string) {
	s.mu.Lock()
	appID := s.storedAppID
	pem := strings.TrimSpace(s.storedAppPEM)
	s.mu.Unlock()
	if appID > 0 && pem != "" {
		return appID, pem
	}

	getter, ok := s.deps.Infisical.(secretGetter)
	if !ok || getter == nil {
		return appID, pem
	}
	pid := s.resolveWebhookProjectID(ctx)
	if pid == "" {
		return appID, pem
	}

	if appID <= 0 {
		if val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, "GITHUB_APP_ID"); err == nil && found {
			if parsed, parseErr := strconv.ParseInt(strings.TrimSpace(val), 10, 64); parseErr == nil && parsed > 0 {
				appID = parsed
			}
		}
	}
	if pem == "" {
		if val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY"); err == nil && found {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				sanitizer.RegisterSensitiveTokens(trimmed)
				pem = trimmed
			}
		}
	}

	s.mu.Lock()
	if s.storedAppID <= 0 && appID > 0 {
		s.storedAppID = appID
	}
	if strings.TrimSpace(s.storedAppPEM) == "" && pem != "" {
		s.storedAppPEM = pem
	}
	s.mu.Unlock()
	return appID, pem
}

func (s *Server) waitingOrFunnelErrorResponse(ctx context.Context) webhookSyncResponse {
	if s.deps.K8s != nil {
		if health, err := s.deps.K8s.InspectTailscaleFunnelHealth(ctx); err == nil && health.ErrorCode != "" {
			return webhookSyncResponse{
				Status:          webhookStatusFunnelError,
				FunnelReady:     false,
				FunnelErrorCode: health.ErrorCode,
				FunnelError:     health.ErrorMessage,
			}
		}
	}
	return webhookSyncResponse{
		Status:      webhookStatusWaitingForFunnel,
		FunnelReady: false,
	}
}

func (s *Server) handleWebhookStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	appID, pem := s.resolveStoredGitHubAppCreds(ctx)
	if appID <= 0 || pem == "" {
		writeJSON(w, http.StatusOK, webhookSyncResponse{
			Status:      webhookStatusGitHubAppNotConfigured,
			FunnelReady: false,
		})
		return
	}

	if s.deps.K8s == nil {
		writeJSON(w, http.StatusOK, webhookSyncResponse{
			Status:      webhookStatusWaitingForFunnel,
			FunnelReady: false,
		})
		return
	}
	fqdn, err := s.deps.K8s.GetTailscaleFunnelFQDN(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if fqdn == "" {
		writeJSON(w, http.StatusOK, s.waitingOrFunnelErrorResponse(ctx))
		return
	}

	targetURL := "https://" + fqdn + "/webhooks/github"
	hookCfg, err := s.ghApp.GetWebhookConfig(ctx, appID, pem)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	appInfo, err := s.ghApp.GetAppInfo(ctx, appID, pem)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	currentURL := strings.TrimSpace(hookCfg.URL)
	eventsOK := hasAllSynapseEvents(appInfo.Events)
	settingsURL := githubapp.AppSettingsURL(appInfo)

	resp := webhookSyncResponse{
		Status:                 webhookStatusWaitingForFunnel,
		FunnelReady:            true,
		FunnelFQDN:             fqdn,
		WebhookURL:             targetURL,
		CurrentURL:             currentURL,
		GitHubWired:            false,
		GitHubEventsConfigured: eventsOK,
		GitHubAppSettingsURL:   settingsURL,
	}
	switch {
	case isCustomWebhookURL(currentURL):
		resp.Status = webhookStatusCustomURLConfigured
	case strings.EqualFold(currentURL, targetURL):
		resp.Status = webhookStatusWired
		resp.GitHubWired = true
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWebhookSync(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req webhookSyncRequest
	if r.Body != nil {
		dec := json.NewDecoder(io.LimitReader(r.Body, maxJSONBodyBytes))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, oops.In(errDomain).Wrapf(err, "decode webhook sync request"))
			return
		}
	}

	appID, pem := s.resolveStoredGitHubAppCreds(ctx)
	if appID <= 0 || pem == "" {
		writeJSON(w, http.StatusOK, webhookSyncResponse{
			Status:      webhookStatusGitHubAppNotConfigured,
			FunnelReady: false,
		})
		return
	}

	if s.deps.K8s == nil {
		writeJSON(w, http.StatusOK, webhookSyncResponse{
			Status:      webhookStatusWaitingForFunnel,
			FunnelReady: false,
		})
		return
	}
	fqdn, err := s.deps.K8s.GetTailscaleFunnelFQDN(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if fqdn == "" {
		writeJSON(w, http.StatusOK, s.waitingOrFunnelErrorResponse(ctx))
		return
	}

	targetURL := "https://" + fqdn + "/webhooks/github"
	hookCfg, err := s.ghApp.GetWebhookConfig(ctx, appID, pem)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	existingURL := strings.TrimSpace(hookCfg.URL)
	if isCustomWebhookURL(existingURL) && !req.Force {
		appInfo, appErr := s.ghApp.GetAppInfo(ctx, appID, pem)
		if appErr != nil {
			writeError(w, http.StatusBadGateway, appErr)
			return
		}
		writeJSON(w, http.StatusOK, webhookSyncResponse{
			Status:                 webhookStatusCustomURLConfigured,
			FunnelReady:            true,
			FunnelFQDN:             fqdn,
			WebhookURL:             targetURL,
			CurrentURL:             existingURL,
			GitHubWired:            false,
			GitHubEventsConfigured: hasAllSynapseEvents(appInfo.Events),
			GitHubAppSettingsURL:   githubapp.AppSettingsURL(appInfo),
		})
		return
	}

	secret, synapseSyncPending, statusCode, err := s.resolveOrCreateWebhookSecret(ctx)
	if err != nil {
		writeError(w, statusCode, err)
		return
	}

	if updateErr := s.ghApp.UpdateWebhookConfig(ctx, appID, pem, targetURL, secret); updateErr != nil {
		writeError(w, http.StatusBadGateway, updateErr)
		return
	}

	appInfo, err := s.ghApp.GetAppInfo(ctx, appID, pem)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}

	writeJSON(w, http.StatusOK, webhookSyncResponse{
		Status:                 webhookStatusWired,
		FunnelReady:            true,
		FunnelFQDN:             fqdn,
		WebhookURL:             targetURL,
		CurrentURL:             targetURL,
		GitHubWired:            true,
		GitHubEventsConfigured: hasAllSynapseEvents(appInfo.Events),
		GitHubAppSettingsURL:   githubapp.AppSettingsURL(appInfo),
		SynapseSyncPending:     synapseSyncPending,
	})
}

func (s *Server) resolveOrCreateWebhookSecret(ctx context.Context) (string, bool, int, error) {
	getter, ok := s.deps.Infisical.(secretGetter)
	if !ok || getter == nil {
		return "", false, http.StatusServiceUnavailable, oops.In(errDomain).New("infisical secret reader is not configured")
	}
	projectID := s.resolveWebhookProjectID(ctx)
	if projectID == "" {
		return "", false, http.StatusServiceUnavailable, oops.In(errDomain).New("infisical project id is not configured")
	}

	secret, found, err := getter.GetSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET")
	if err != nil {
		return "", false, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "read GITHUB_WEBHOOK_SECRET from infisical")
	}
	if found {
		trimmed := strings.TrimSpace(secret)
		if trimmed != "" {
			sanitizer.RegisterSensitiveTokens(trimmed)
		}
		return trimmed, false, http.StatusOK, nil
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", false, http.StatusInternalServerError, oops.In(errDomain).Wrapf(err, "generate GITHUB_WEBHOOK_SECRET")
	}
	generated := hex.EncodeToString(buf)
	sanitizer.RegisterSensitiveTokens(generated)
	if err := s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET", generated); err != nil {
		return "", false, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "store generated GITHUB_WEBHOOK_SECRET in infisical")
	}
	return generated, true, http.StatusOK, nil
}

func (s *Server) storeGitHubAppCreds(ctx context.Context, creds githubapp.AppCredentials) error {
	appIDStr := strconv.FormatInt(creds.AppID, 10)
	webhookSecret := strings.TrimSpace(creds.WebhookSecret)
	if webhookSecret != "" {
		sanitizer.RegisterSensitiveTokens(webhookSecret)
	}

	var projectID string
	if s.deps.Infisical != nil {
		projectID = s.resolveProjectID(ctx, "")
	}

	// Keep one canonical GITHUB_WEBHOOK_SECRET across Infisical and K8s bootstrap secrets.
	infisicalHasWebhookSecret := false
	if projectID != "" && webhookSecret != "" {
		existing, found, err := s.lookupExistingWebhookSecret(ctx, projectID)
		if err != nil {
			return err
		}
		if found {
			infisicalHasWebhookSecret = true
			if existing != "" {
				sanitizer.RegisterSensitiveTokens(existing)
				webhookSecret = existing
			}
		}
	}

	var stored bool
	if s.deps.K8s != nil {
		secretData := map[string][]byte{
			"GITHUB_APP_ID":          []byte(appIDStr),
			"GITHUB_APP_PRIVATE_KEY": []byte(creds.PEM),
		}
		if webhookSecret != "" {
			secretData["GITHUB_WEBHOOK_SECRET"] = []byte(webhookSecret)
		}
		if err := s.deps.K8s.ApplyBootstrapSecrets(ctx, secretData); err != nil {
			return err
		}
		stored = true
	}
	if projectID != "" {
		if err := s.storeGitHubAppCredsInInfisical(ctx, projectID, appIDStr, creds.PEM, webhookSecret, infisicalHasWebhookSecret); err != nil {
			return err
		}
		stored = true
	}
	if !stored {
		return oops.In(errDomain).New("no credential store accepted github app credentials")
	}
	return nil
}

func (s *Server) lookupExistingWebhookSecret(ctx context.Context, projectID string) (string, bool, error) {
	if getter, ok := s.deps.Infisical.(secretGetter); ok && getter != nil {
		val, found, err := getter.GetSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET")
		if err != nil {
			return "", false, err
		}
		return strings.TrimSpace(val), found, nil
	}
	exists, err := s.deps.Infisical.SecretExists(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET")
	return "", exists, err
}

func (s *Server) storeGitHubAppCredsInInfisical(ctx context.Context, projectID, appIDStr, pem, webhookSecret string, alreadyExists bool) error {
	if err := s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_APP_ID", appIDStr); err != nil {
		return err
	}
	if err := s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY", pem); err != nil {
		return err
	}
	if webhookSecret == "" || alreadyExists {
		return nil
	}
	return s.deps.Infisical.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET", webhookSecret)
}

func (s *Server) hydratePRCredsFromInfisical(ctx context.Context, p *configPRParams) {
	getter, ok := s.deps.Infisical.(secretGetter)
	if !ok || getter == nil {
		return
	}
	pid := s.resolveWebhookProjectID(ctx)
	if pid == "" {
		return
	}
	if p.AppID <= 0 {
		p.AppID = getPositiveInt64Secret(ctx, getter, pid, s.deps.InfisicalEnv, "GITHUB_APP_ID")
	}
	if p.InstallationID <= 0 {
		p.InstallationID = getPositiveInt64Secret(ctx, getter, pid, s.deps.InfisicalEnv, "GITHUB_APP_INSTALLATION_ID")
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		if val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY"); err == nil && found {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				sanitizer.RegisterSensitiveTokens(trimmed)
				p.PrivateKeyPEM = trimmed
			}
		}
	}
	s.cachePRCreds(p)
}

func getPositiveInt64Secret(ctx context.Context, getter secretGetter, pid, env, key string) int64 {
	val, found, err := getter.GetSecret(ctx, pid, env, key)
	if err != nil || !found {
		return 0
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
	if err != nil || parsed <= 0 {
		return 0
	}
	return parsed
}

func (s *Server) cachePRCreds(p *configPRParams) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.storedAppID <= 0 && p.AppID > 0 {
		s.storedAppID = p.AppID
	}
	if s.storedInstallationID <= 0 && p.InstallationID > 0 {
		s.storedInstallationID = p.InstallationID
	}
	if strings.TrimSpace(s.storedAppPEM) == "" && strings.TrimSpace(p.PrivateKeyPEM) != "" {
		s.storedAppPEM = p.PrivateKeyPEM
	}
}

func (s *Server) mergeAddonKustomization(ctx context.Context, prOpts *githubapp.ConfigPROptions) (int, error) {
	k8sResources := collectK8sResourcePaths(prOpts.Files)
	if len(k8sResources) == 0 {
		return http.StatusOK, nil
	}
	existingKust, found, err := s.ghApp.ReadFile(ctx, *prOpts, kustomizationYAMLPath)
	if err != nil {
		return http.StatusBadGateway, err
	}
	if !found {
		return http.StatusOK, nil
	}
	mergedKust, changed, err := addons.MergeKustomizationResources(existingKust, k8sResources)
	if err != nil {
		return http.StatusBadRequest, err
	}
	if changed {
		prOpts.Files[kustomizationYAMLPath] = mergedKust
	}
	return http.StatusOK, nil
}

func collectK8sResourcePaths(files map[string]string) []string {
	var paths []string
	for p := range files {
		if p == kustomizationYAMLPath || !strings.HasPrefix(p, "k8s/") {
			continue
		}
		rel := strings.TrimPrefix(p, "k8s/")
		if rel != "" {
			paths = append(paths, rel)
		}
	}
	slices.Sort(paths)
	return paths
}
