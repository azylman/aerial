package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

const (
	webhookStatusWaitingForFunnel       = "waiting_for_funnel"
	webhookStatusWired                  = "wired"
	webhookStatusGitHubAppNotConfigured = "github_app_not_configured"
	webhookStatusFunnelError            = "funnel_error"
	FunnelStagePropagatingDNS           = "propagating_dns"
	defaultFunnelDNSGracePeriod         = 25 * time.Second
	funnelDNSLookupTimeout              = 3 * time.Second
	tailscaleACLsFileURL                = "https://login.tailscale.com/admin/acls/file"
	tailscaleFunnelApprovalBaseURL      = "https://login.tailscale.com/f/funnel?node="
)

var (
	tailscaleCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleULAPrefix   = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

var requiredSynapseWebhookEvents = []string{
	"push",
	"pull_request",
	"pull_request_review",
	"check_run",
	"workflow_run",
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
	FunnelEnableURL        string `json:"funnel_enable_url,omitempty"`
	FunnelStage            string `json:"funnel_stage,omitempty"`
	FunnelStageMessage     string `json:"funnel_stage_message,omitempty"`
}

func hasAllSynapseEvents(events []string) bool {
	for _, req := range requiredSynapseWebhookEvents {
		if !slices.Contains(events, req) {
			return false
		}
	}
	return true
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

func parsePositiveInt64(raw string) int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || parsed <= 0 {
		return 0
	}
	return parsed
}

func (s *Server) readWizardStateAppID(ctx context.Context) int64 {
	if s.deps.K8s == nil {
		return 0
	}
	state, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return 0
	}
	return parsePositiveInt64(state["GITHUB_APP_ID"])
}

func (s *Server) readFluxGitHubAppCreds(ctx context.Context) (int64, string) {
	if s.deps.K8s == nil {
		return 0, ""
	}
	fluxSecrets, err := s.deps.K8s.GetFluxGitHubAppSecret(ctx)
	if err != nil || len(fluxSecrets) == 0 {
		return 0, ""
	}
	appID := parsePositiveInt64(fluxSecrets["githubAppID"])
	pem := strings.TrimSpace(fluxSecrets["githubAppPrivateKey"])
	if pem != "" {
		sanitizer.RegisterSensitiveTokens(pem)
	}
	return appID, pem
}

func (s *Server) readInfisicalPrivateKey(ctx context.Context) string {
	getter, ok := s.resolveInfisicalClient(ctx).(secretGetter)
	if !ok || getter == nil {
		return ""
	}
	pid := s.resolveWebhookProjectID(ctx)
	if pid == "" {
		return ""
	}
	val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY")
	if err != nil || !found {
		return ""
	}
	trimmed := strings.TrimSpace(val)
	if trimmed != "" {
		sanitizer.RegisterSensitiveTokens(trimmed)
	}
	return trimmed
}

func (s *Server) resolveStoredGitHubAppCreds(ctx context.Context) (int64, string) {
	s.mu.Lock()
	appID := s.storedAppID
	pem := strings.TrimSpace(s.storedAppPEM)
	s.mu.Unlock()
	if appID > 0 && pem != "" {
		return appID, pem
	}

	if appID <= 0 {
		appID = s.readWizardStateAppID(ctx)
	}
	if pem == "" {
		pem = s.readInfisicalPrivateKey(ctx)
	}
	if appID <= 0 || pem == "" {
		fluxAppID, fluxPEM := s.readFluxGitHubAppCreds(ctx)
		if appID <= 0 {
			appID = fluxAppID
		}
		if pem == "" {
			pem = fluxPEM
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

func tailscaleFunnelEnableURL(deviceID string) string {
	trimmed := strings.TrimSpace(deviceID)
	if trimmed == "" {
		return tailscaleACLsFileURL
	}
	return tailscaleFunnelApprovalBaseURL + url.QueryEscape(trimmed)
}

func isPublicFunnelIP(addr netip.Addr) bool {
	if !addr.IsValid() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	if tailscaleCGNATPrefix.Contains(addr) || tailscaleULAPrefix.Contains(addr) {
		return false
	}
	return true
}

func isFunnelPublicDNSMissing(ctx context.Context, lookup func(context.Context, string) ([]string, error), fqdn string) bool {
	if lookup == nil || strings.TrimSpace(fqdn) == "" {
		return false
	}
	dnsCtx, cancel := context.WithTimeout(ctx, funnelDNSLookupTimeout)
	defer cancel()
	addrs, err := lookup(dnsCtx, fqdn)
	if err != nil {
		var dnsErr *net.DNSError
		return errors.As(err, &dnsErr) && dnsErr.IsNotFound
	}
	for _, raw := range addrs {
		if ip, parseErr := netip.ParseAddr(strings.TrimSpace(raw)); parseErr == nil && isPublicFunnelIP(ip) {
			return false
		}
	}
	return true
}

func (s *Server) inspectFunnelHealth(ctx context.Context) (k8sboot.TailscaleFunnelHealth, webhookSyncResponse, bool) {
	if s.deps.K8s == nil {
		return k8sboot.TailscaleFunnelHealth{}, webhookSyncResponse{}, false
	}
	health, err := s.deps.K8s.InspectTailscaleFunnelHealth(ctx)
	if err != nil {
		return k8sboot.TailscaleFunnelHealth{}, webhookSyncResponse{}, false
	}
	if health.ErrorCode == "" {
		return health, webhookSyncResponse{}, false
	}
	return health, webhookSyncResponse{
		Status:          webhookStatusFunnelError,
		FunnelReady:     false,
		FunnelErrorCode: health.ErrorCode,
		FunnelError:     health.ErrorMessage,
	}, true
}

func (s *Server) funnelReadyCheck(ctx context.Context, fqdn string) (webhookSyncResponse, bool) {
	health, resp, hasErr := s.inspectFunnelHealth(ctx)
	if hasErr {
		return resp, true
	}
	if health.Stage != "" && health.Stage != k8sboot.FunnelStageOnline {
		return webhookSyncResponse{
			Status:             webhookStatusWaitingForFunnel,
			FunnelReady:        false,
			FunnelStage:        health.Stage,
			FunnelStageMessage: health.StageMessage,
		}, true
	}
	if !isFunnelPublicDNSMissing(ctx, s.deps.LookupFunnelHost, fqdn) {
		s.mu.Lock()
		delete(s.funnelDNSFirstMissing, fqdn)
		s.mu.Unlock()
		return webhookSyncResponse{}, false
	}
	now := s.now()
	s.mu.Lock()
	firstMissing, seen := s.funnelDNSFirstMissing[fqdn]
	if !seen {
		firstMissing = now
		s.funnelDNSFirstMissing[fqdn] = firstMissing
	}
	s.mu.Unlock()
	if now.Sub(firstMissing) < s.funnelDNSGracePeriod {
		return webhookSyncResponse{
			Status:             webhookStatusWaitingForFunnel,
			FunnelReady:        false,
			FunnelStage:        FunnelStagePropagatingDNS,
			FunnelStageMessage: "Waiting for public Funnel DNS to propagate...",
		}, true
	}
	return webhookSyncResponse{
		Status:          webhookStatusFunnelError,
		FunnelReady:     false,
		FunnelFQDN:      fqdn,
		FunnelErrorCode: k8sboot.FunnelErrorPolicyRequired,
		FunnelError:     "Tailscale Funnel is not enabled for this node in your tailnet policy yet, so " + fqdn + " is not publicly reachable. Open the Tailscale Funnel approval link below to enable it (or add the \"funnel\" attribute under nodeAttrs in the Tailscale Access Controls JSON editor), then click Check again.",
		FunnelEnableURL: tailscaleFunnelEnableURL(health.DeviceID),
	}, true
}

func (s *Server) waitingOrFunnelErrorResponse(ctx context.Context) webhookSyncResponse {
	health, resp, ok := s.inspectFunnelHealth(ctx)
	if ok {
		return resp
	}
	return webhookSyncResponse{
		Status:             webhookStatusWaitingForFunnel,
		FunnelReady:        false,
		FunnelStage:        health.Stage,
		FunnelStageMessage: health.StageMessage,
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
	if resp, hasErr := s.funnelReadyCheck(ctx, fqdn); hasErr {
		writeJSON(w, http.StatusOK, resp)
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
	if strings.EqualFold(currentURL, targetURL) {
		resp.Status = webhookStatusWired
		resp.GitHubWired = true
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWebhookSync(w http.ResponseWriter, r *http.Request) {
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
	if resp, hasErr := s.funnelReadyCheck(ctx, fqdn); hasErr {
		writeJSON(w, http.StatusOK, resp)
		return
	}

	targetURL := "https://" + fqdn + "/webhooks/github"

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
	ic := s.resolveInfisicalClient(ctx)
	getter, ok := ic.(secretGetter)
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
	if err := ic.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET", generated); err != nil {
		return "", false, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "store generated GITHUB_WEBHOOK_SECRET in infisical")
	}
	s.forceSyncExternalSecretsForKeys(ctx, "GITHUB_WEBHOOK_SECRET")
	return generated, true, http.StatusOK, nil
}

func (s *Server) storeGitHubAppCreds(ctx context.Context, creds githubapp.AppCredentials) error {
	appIDStr := strconv.FormatInt(creds.AppID, 10)
	webhookSecret := strings.TrimSpace(creds.WebhookSecret)
	if webhookSecret != "" {
		sanitizer.RegisterSensitiveTokens(webhookSecret)
	}

	var projectID string
	if s.resolveInfisicalClient(ctx) != nil {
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
		if err := s.storeGitHubAppCredsInK8s(ctx, appIDStr, creds.PEM, webhookSecret, creds.HTMLURL); err != nil {
			return err
		}
		stored = true
	}
	if projectID != "" {
		if err := s.storeGitHubAppCredsInInfisical(ctx, projectID, creds.PEM, webhookSecret, infisicalHasWebhookSecret); err != nil {
			return err
		}
		stored = true
	}
	if !stored {
		return oops.In(errDomain).New("no credential store accepted github app credentials")
	}
	return nil
}

func (s *Server) storeGitHubAppCredsInK8s(ctx context.Context, appIDStr, pem, webhookSecret, rawHTMLURL string) error {
	secretData := map[string][]byte{
		githubAppPrivateKeyKey: []byte(pem),
	}
	if webhookSecret != "" {
		secretData["GITHUB_WEBHOOK_SECRET"] = []byte(webhookSecret)
	}
	if err := s.deps.K8s.ApplyBootstrapSecrets(ctx, secretData); err != nil {
		return err
	}
	wizardState := map[string][]byte{
		"GITHUB_APP_ID": []byte(appIDStr),
	}
	if htmlURL := strings.TrimSpace(rawHTMLURL); htmlURL != "" {
		wizardState["GITHUB_APP_HTML_URL"] = []byte(htmlURL)
	}
	return s.deps.K8s.ApplyWizardState(ctx, wizardState)
}

func (s *Server) lookupExistingWebhookSecret(ctx context.Context, projectID string) (string, bool, error) {
	ic := s.resolveInfisicalClient(ctx)
	if getter, ok := ic.(secretGetter); ok && getter != nil {
		val, found, err := getter.GetSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET")
		if err != nil {
			return "", false, err
		}
		return strings.TrimSpace(val), found, nil
	}
	exists, err := ic.SecretExists(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET")
	return "", exists, err
}

func (s *Server) storeGitHubAppCredsInInfisical(ctx context.Context, projectID, pem, webhookSecret string, alreadyExists bool) error {
	ic := s.resolveInfisicalClient(ctx)
	if err := ic.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, githubAppPrivateKeyKey, pem); err != nil {
		return err
	}
	writtenKeys := []string{githubAppPrivateKeyKey}
	if webhookSecret != "" && !alreadyExists {
		if err := ic.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, "GITHUB_WEBHOOK_SECRET", webhookSecret); err != nil {
			s.forceSyncExternalSecretsForKeys(ctx, writtenKeys...)
			return err
		}
		writtenKeys = append(writtenKeys, "GITHUB_WEBHOOK_SECRET")
	}
	s.forceSyncExternalSecretsForKeys(ctx, writtenKeys...)
	return nil
}

func (s *Server) hydratePRCredsFromInfisical(ctx context.Context, p *configPRParams) {
	if strings.TrimSpace(p.PrivateKeyPEM) != "" {
		return
	}
	getter, ok := s.resolveInfisicalClient(ctx).(secretGetter)
	if !ok || getter == nil {
		return
	}
	pid := s.resolveWebhookProjectID(ctx)
	if pid == "" {
		return
	}
	if val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, "GITHUB_APP_PRIVATE_KEY"); err == nil && found {
		if trimmed := strings.TrimSpace(val); trimmed != "" {
			sanitizer.RegisterSensitiveTokens(trimmed)
			p.PrivateKeyPEM = trimmed
			s.mu.Lock()
			s.storedAppPEM = trimmed
			s.mu.Unlock()
		}
	}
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

func (s *Server) hydratePRCredsFromK8s(ctx context.Context, p *configPRParams) {
	if s.deps.K8s == nil {
		return
	}
	s.hydrateWizardStatePRCreds(ctx, p)
	if secrets, err := s.deps.K8s.GetBootstrapSecrets(ctx); err == nil && len(secrets) > 0 && strings.TrimSpace(p.PrivateKeyPEM) == "" {
		if trimmed := strings.TrimSpace(secrets["GITHUB_APP_PRIVATE_KEY"]); trimmed != "" {
			sanitizer.RegisterSensitiveTokens(trimmed)
			p.PrivateKeyPEM = trimmed
		}
	}
	if p.AppID <= 0 || p.InstallationID <= 0 || strings.TrimSpace(p.PrivateKeyPEM) == "" {
		s.hydrateFluxGitHubAppPRCreds(ctx, p)
	}
	s.cachePRCreds(p)
}

func (s *Server) hydrateFluxGitHubAppPRCreds(ctx context.Context, p *configPRParams) {
	fluxSecrets, err := s.deps.K8s.GetFluxGitHubAppSecret(ctx)
	if err != nil || len(fluxSecrets) == 0 {
		return
	}
	if p.AppID <= 0 {
		p.AppID = parsePositiveInt64(fluxSecrets["githubAppID"])
	}
	if p.InstallationID <= 0 {
		p.InstallationID = parsePositiveInt64(fluxSecrets["githubAppInstallationID"])
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		if trimmed := strings.TrimSpace(fluxSecrets["githubAppPrivateKey"]); trimmed != "" {
			sanitizer.RegisterSensitiveTokens(trimmed)
			p.PrivateKeyPEM = trimmed
		}
	}
}

func (s *Server) hydrateWizardStatePRCreds(ctx context.Context, p *configPRParams) {
	state, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil || len(state) == 0 {
		return
	}
	if p.AppID <= 0 {
		p.AppID = parsePositiveInt64(state["GITHUB_APP_ID"])
	}
	if p.InstallationID <= 0 {
		p.InstallationID = parsePositiveInt64(state["GITHUB_APP_INSTALLATION_ID"])
	}
	if trimmed := strings.TrimSpace(state["GITHUB_APP_HTML_URL"]); trimmed != "" {
		s.mu.Lock()
		if strings.TrimSpace(s.storedAppHTMLURL) == "" {
			s.storedAppHTMLURL = trimmed
		}
		s.mu.Unlock()
	}
}

func (*Server) patchBootstrapServiceConfigs(prParams configPRParams, systemChannelID string, prefetched bootstrapPrefetch, files map[string]string) error {
	if prefetched.vanadisExists {
		mergedVanadis, vanadisChanged, mergeErr := mergeVanadisBootstrapYAML(
			prefetched.existingVanadis,
			prParams.Owner,
			prParams.AppID,
			prParams.InstallationID,
		)
		if mergeErr != nil {
			return mergeErr
		}
		if vanadisChanged {
			files[vanadisConfigPath] = mergedVanadis
		}
	}
	if prefetched.synapseExists {
		mergedSynapse, synapseChanged, mergeErr := mergeSynapseBootstrapYAML(
			prefetched.existingSynapse,
			prParams.Owner,
			prParams.AppID,
			prParams.InstallationID,
			systemChannelID,
		)
		if mergeErr != nil {
			return mergeErr
		}
		if synapseChanged {
			files[synapseConfigPath] = mergedSynapse
		}
	}
	if prefetched.covenExists {
		mergedCoven, covenChanged, mergeErr := mergeCovenBootstrapYAML(prefetched.existingCoven, prParams.Owner, prParams.Repo)
		if mergeErr != nil {
			return mergeErr
		}
		if covenChanged {
			files[covenConfigPath] = mergedCoven
		}
	}
	return nil
}

func mergeBootstrapYAMLDoc(existingYAML, fileLabel string, mutate func(doc map[string]any) bool) (string, bool, error) {
	doc := map[string]any{}
	if strings.TrimSpace(existingYAML) != "" {
		if err := yaml.Unmarshal([]byte(existingYAML), &doc); err != nil {
			return "", false, oops.In(errDomain).Wrapf(err, "unmarshal existing %s", fileLabel)
		}
	}
	if doc == nil {
		doc = map[string]any{}
	}
	if !mutate(doc) {
		return existingYAML, false, nil
	}
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "marshal merged %s", fileLabel)
	}
	return string(raw), true, nil
}

func setGitHubAppYAMLFields(target map[string]any, owner string, appID, installationID int64) bool {
	changed := false
	if o := strings.TrimSpace(owner); o != "" && target["github_owner"] != o {
		target["github_owner"] = o
		changed = true
	}
	if appID > 0 {
		appIDStr := strconv.FormatInt(appID, 10)
		if target["github_app_id"] != appIDStr {
			target["github_app_id"] = appIDStr
			changed = true
		}
	}
	if installationID > 0 {
		installIDStr := strconv.FormatInt(installationID, 10)
		if target["github_app_installation_id"] != installIDStr {
			target["github_app_installation_id"] = installIDStr
			changed = true
		}
	}
	return changed
}

func mergeVanadisBootstrapYAML(existingYAML, owner string, appID, installationID int64) (string, bool, error) {
	return mergeBootstrapYAMLDoc(existingYAML, "vanadis.yaml", func(doc map[string]any) bool {
		vr, ok := doc["vanadis_restate"].(map[string]any)
		if !ok || vr == nil {
			vr = map[string]any{}
			doc["vanadis_restate"] = vr
		}
		changed := false
		if vr["github_credential"] != "app" {
			vr["github_credential"] = "app"
			changed = true
		}
		if _, exists := vr["max_active_chunks"]; !exists {
			vr["max_active_chunks"] = defaultBootstrapMaxActiveChunks
			changed = true
		}
		if setGitHubAppYAMLFields(vr, owner, appID, installationID) {
			changed = true
		}
		return changed
	})
}

func mergeSynapseBootstrapYAML(existingYAML, owner string, appID, installationID int64, systemChannelID string) (string, bool, error) {
	return mergeBootstrapYAMLDoc(existingYAML, "synapse.yaml", func(doc map[string]any) bool {
		changed := setGitHubAppYAMLFields(doc, owner, appID, installationID)
		if chID := strings.TrimSpace(systemChannelID); chID != "" && doc["system_channel_id"] != chID {
			doc["system_channel_id"] = chID
			changed = true
		}
		return changed
	})
}

func mergeCovenBootstrapYAML(existingYAML, owner, repo string) (string, bool, error) {
	return mergeBootstrapYAMLDoc(existingYAML, "coven.yaml", func(doc map[string]any) bool {
		changed := false
		if o := strings.TrimSpace(owner); o != "" && doc["config_repo_owner"] != o {
			doc["config_repo_owner"] = o
			changed = true
		}
		if r := strings.TrimSpace(repo); r != "" && doc["config_repo_name"] != r {
			doc["config_repo_name"] = r
			changed = true
		}
		return changed
	})
}

func patchOverridesDocLines(docLines []string, appLine, installLine string) ([]string, bool) {
	anchorIdx := -1
	subIdx := -1
	isAerialCore := false
	var hasAppID, hasInstallID bool

	for i, line := range docLines {
		trimmed := strings.TrimSpace(line)
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		switch {
		case strings.HasPrefix(trimmed, "AERIAL_CONFIG_REPO_URL:"):
			anchorIdx = i
			isAerialCore = true
		case trimmed == "name: aerial-core":
			isAerialCore = true
		case trimmed == "substitute:" && subIdx < 0:
			subIdx = i
		}
		if strings.HasPrefix(trimmed, "GITHUB_APP_ID:") {
			docLines[i] = indent + appLine
			hasAppID = true
		} else if strings.HasPrefix(trimmed, "GITHUB_APP_INSTALLATION_ID:") {
			docLines[i] = indent + installLine
			hasInstallID = true
		}
	}

	if !isAerialCore {
		return docLines, false
	}
	if hasAppID && hasInstallID {
		return docLines, true
	}

	var insertAfter int
	var indent string
	switch {
	case anchorIdx >= 0:
		insertAfter = anchorIdx
		line := docLines[anchorIdx]
		indent = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	case subIdx >= 0:
		insertAfter = subIdx
		line := docLines[subIdx]
		indent = line[:len(line)-len(strings.TrimLeft(line, " \t"))] + "  "
	default:
		return docLines, false
	}

	var inserts []string
	if !hasAppID {
		inserts = append(inserts, indent+appLine)
	}
	if !hasInstallID {
		inserts = append(inserts, indent+installLine)
	}
	return slices.Insert(docLines, insertAfter+1, inserts...), true
}

func patchClusterOverridesGitHubApp(existingYAML string, appID, installationID int64) (string, bool, bool) {
	appLine := `GITHUB_APP_ID: "` + strconv.FormatInt(appID, 10) + `"`
	installLine := `GITHUB_APP_INSTALLATION_ID: "` + strconv.FormatInt(installationID, 10) + `"`
	lines := strings.Split(existingYAML, "\n")

	var out []string
	var doc []string
	placed := false
	flushDoc := func() {
		if len(doc) == 0 {
			return
		}
		if !placed {
			patchedDoc, ok := patchOverridesDocLines(doc, appLine, installLine)
			if ok {
				placed = true
				out = append(out, patchedDoc...)
				doc = nil
				return
			}
		}
		out = append(out, doc...)
		doc = nil
	}

	for _, line := range lines {
		if strings.TrimSpace(line) == "---" {
			flushDoc()
			out = append(out, line)
			continue
		}
		doc = append(doc, line)
	}
	flushDoc()

	result := strings.Join(out, "\n")
	return result, result != existingYAML, placed
}

func (s *Server) mergeAddonKustomization(ctx context.Context, prOpts *githubapp.ConfigPROptions, generators []addons.ConfigMapGeneratorEntry) (int, error) {
	k8sResources := collectK8sResourcePaths(prOpts.Files)
	if len(k8sResources) == 0 && len(generators) == 0 {
		return http.StatusOK, nil
	}
	existingKust, found, err := s.ghApp.ReadFile(ctx, *prOpts, kustomizationYAMLPath)
	if err != nil {
		return http.StatusBadGateway, err
	}
	if !found {
		return http.StatusOK, nil
	}
	mergedKust := existingKust
	changed := false
	if len(k8sResources) > 0 {
		next, resChanged, mergeErr := addons.MergeKustomizationResources(mergedKust, k8sResources)
		if mergeErr != nil {
			return http.StatusBadRequest, mergeErr
		}
		if resChanged {
			mergedKust = next
			changed = true
		}
	}
	if len(generators) > 0 {
		next, genChanged, mergeErr := addons.MergeKustomizationConfigMapGenerators(mergedKust, generators)
		if mergeErr != nil {
			return http.StatusBadRequest, mergeErr
		}
		if genChanged {
			mergedKust = next
			changed = true
		}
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

func (s *Server) populateK8sStatus(ctx context.Context, resp map[string]any) (string, k8sboot.Mode, error) {
	modeInfo, err := s.deps.K8s.DetectMode(ctx)
	if err != nil {
		return "", k8sboot.ModeFirstBoot, oops.In(errDomain).Wrapf(err, "detect wizard mode")
	}
	resp["mode"] = modeInfo.Mode
	resp["mode_info"] = modeInfo

	clusterStatus, err := s.deps.K8s.ClusterStatus(ctx)
	if err != nil {
		return "", modeInfo.Mode, oops.In(errDomain).Wrapf(err, "read cluster status")
	}
	resp["cluster"] = clusterStatus

	if uid, err := s.deps.K8s.ClusterUID(ctx); err == nil {
		if trimmed := strings.TrimSpace(uid); trimmed != "" {
			resp["cluster_id"] = trimmed
		}
	}

	if fqdn, err := s.deps.K8s.GetTailscaleFunnelFQDN(ctx); err == nil {
		if trimmed := strings.TrimSpace(fqdn); trimmed != "" {
			resp["funnel_fqdn"] = trimmed
		}
	}
	return modeInfo.InfisicalProjectSlug, modeInfo.Mode, nil
}
