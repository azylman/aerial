package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func (s *Server) resolveDiscordBotIdentity(ctx context.Context, projectID string) (discordbot.BotIdentity, bool) {
	tok := s.resolveStoredDiscordBotToken(ctx, projectID)
	if tok == "" {
		return discordbot.BotIdentity{}, false
	}
	s.mu.Lock()
	if s.cachedDiscordBot != nil && s.cachedDiscordBotToken == tok &&
		s.cachedDiscordBot.MessageContentIntent != nil && *s.cachedDiscordBot.MessageContentIntent {
		id := *s.cachedDiscordBot
		s.mu.Unlock()
		return id, true
	}
	if s.cachedDiscordBotFailedToken == tok && time.Now().Before(s.cachedDiscordBotFailedUntil) {
		s.mu.Unlock()
		return discordbot.BotIdentity{}, false
	}
	s.mu.Unlock()

	identity, err := s.deps.Discord.VerifyBotToken(ctx, tok)
	if err != nil {
		s.mu.Lock()
		s.cachedDiscordBotFailedToken = tok
		s.cachedDiscordBotFailedUntil = time.Now().Add(discordVerifyFailTTL)
		s.mu.Unlock()
		return discordbot.BotIdentity{}, false
	}
	s.mu.Lock()
	copied := identity
	s.cachedDiscordBot = &copied
	s.cachedDiscordBotToken = tok
	s.cachedDiscordBotFailedToken = ""
	s.cachedDiscordBotFailedUntil = time.Time{}
	s.mu.Unlock()
	return identity, true
}

func (s *Server) handleDiscordVerify(w http.ResponseWriter, r *http.Request) {
	if s.deps.Discord == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("discord client not configured"))
		return
	}
	var req struct {
		BotToken       string `json:"bot_token"`
		ConfirmReplace bool   `json:"confirm_replace"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	token := strings.TrimSpace(req.BotToken)
	explicitToken := token != ""
	if !explicitToken {
		token = s.resolveStoredDiscordBotToken(r.Context(), "")
	}
	verifyOnly := explicitToken && !req.ConfirmReplace && s.isDay2Mode(r.Context()) && s.hasExistingDiscordBotToken(r.Context())
	identity, err := s.deps.Discord.VerifyBotToken(r.Context(), token)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	sanitizer.RegisterSensitiveTokens(token)
	if verifyOnly {
		writeJSON(w, http.StatusOK, identity)
		return
	}
	s.mu.Lock()
	if explicitToken {
		if s.storedDiscordBotToken != token {
			clear(s.cachedDiscordChannels)
		}
		s.storedDiscordBotToken = token
	}
	if explicitToken || s.storedDiscordBotToken == "" || s.storedDiscordBotToken == token {
		copied := identity
		s.cachedDiscordBot = &copied
		s.cachedDiscordBotToken = token
		s.cachedDiscordBotFailedToken = ""
		s.cachedDiscordBotFailedUntil = time.Time{}
	}
	s.mu.Unlock()
	if explicitToken {
		if s.deps.K8s != nil {
			if applyErr := s.deps.K8s.ApplyBootstrapSecrets(r.Context(), map[string][]byte{
				discordBotTokenKey: []byte(token),
			}); applyErr != nil {
				slog.Warn("best-effort persist discord bot token in k8s failed", "error", applyErr)
			}
		}
		s.seedBootstrapSecretsInInfisical(r.Context(), map[string][]byte{discordBotTokenKey: []byte(token)})
	}
	writeJSON(w, http.StatusOK, identity)
}

func (s *Server) handleDiscordChannels(w http.ResponseWriter, r *http.Request) {
	if s.deps.Discord == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("discord client not configured"))
		return
	}
	token := s.resolveStoredDiscordBotToken(r.Context(), "")
	if token == "" {
		writeError(w, http.StatusConflict, oops.In(errDomain).New("discord bot token must be verified before listing channels"))
		return
	}
	channels, err := s.deps.Discord.ListChannels(r.Context(), token)
	if err != nil {
		writeError(w, discordChannelErrorStatus(err), err)
		return
	}
	if channels == nil {
		channels = []discordbot.ChannelInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

func (s *Server) resolveDiscordChannelRequest(w http.ResponseWriter, r *http.Request) (string, discordbot.ChannelInfo, bool) {
	if s.deps.Discord == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("discord client not configured"))
		return "", discordbot.ChannelInfo{}, false
	}
	channelID := strings.TrimSpace(r.PathValue("id"))
	if !discordbot.IsSnowflake(channelID) {
		writeError(w, http.StatusBadRequest, discordbot.ErrInvalidChannelID)
		return "", discordbot.ChannelInfo{}, false
	}
	token := s.resolveStoredDiscordBotToken(r.Context(), "")
	if token == "" {
		writeError(w, http.StatusConflict, oops.In(errDomain).New("discord bot token must be verified before resolving channels"))
		return "", discordbot.ChannelInfo{}, false
	}
	info, err := s.lookupOrFetchDiscordChannel(r.Context(), token, channelID)
	if err != nil {
		writeError(w, discordChannelErrorStatus(err), err)
		return "", discordbot.ChannelInfo{}, false
	}
	return channelID, info, true
}

func (s *Server) handleDiscordChannel(w http.ResponseWriter, r *http.Request) {
	_, info, ok := s.resolveDiscordChannelRequest(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleSaveDiscordChannel(w http.ResponseWriter, r *http.Request) {
	channelID, info, ok := s.resolveDiscordChannelRequest(w, r)
	if !ok {
		return
	}
	if err := s.persistDiscordDefaultChannelID(r.Context(), channelID, info.Name); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) lookupOrFetchDiscordChannel(ctx context.Context, token, channelID string) (discordbot.ChannelInfo, error) {
	cacheKey := token + ":" + channelID
	s.mu.Lock()
	cached, ok := s.cachedDiscordChannels[cacheKey]
	s.mu.Unlock()
	if ok {
		return cached, nil
	}

	info, err := s.deps.Discord.ResolveChannel(ctx, token, channelID)
	if err != nil {
		return discordbot.ChannelInfo{}, err
	}
	s.mu.Lock()
	if s.cachedDiscordChannels == nil {
		s.cachedDiscordChannels = make(map[string]discordbot.ChannelInfo)
	}
	s.cachedDiscordChannels[cacheKey] = info
	s.mu.Unlock()
	return info, nil
}

func (s *Server) persistDiscordDefaultChannelID(ctx context.Context, channelID, channelName string) error {
	trimmed := strings.TrimSpace(channelID)
	if !discordbot.IsSnowflake(trimmed) {
		return nil
	}
	if err := s.syncDiscordDefaultChannelToConfigRepo(ctx, trimmed, strings.TrimSpace(channelName)); err != nil {
		return err
	}
	s.mu.Lock()
	s.storedDiscordChannelID = trimmed
	s.mu.Unlock()
	if s.deps.K8s != nil {
		if err := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
			discordDefaultChannelIDKey: []byte(trimmed),
		}); err != nil {
			slog.Warn("best-effort persist default discord channel in k8s failed", "error", err)
		}
	}
	return nil
}

func (s *Server) persistDiscordDefaultChannelIDBestEffort(ctx context.Context, channelID string) {
	if err := s.persistDiscordDefaultChannelID(ctx, channelID, ""); err != nil {
		slog.WarnContext(ctx, "best-effort persist default discord channel after bootstrap failed", "error", err)
	}
}

func (s *Server) syncDiscordDefaultChannelToConfigRepo(ctx context.Context, channelID, channelName string) error {
	if s.ghApp == nil {
		return nil
	}
	prParams := s.resolvePRParams(ctx, configPRParams{})
	if !prParams.isConfigured() {
		return nil
	}
	prOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		Branch:         "setup/discord-channel",
		Title:          "Update default Discord system channel",
		Body:           "Update default Discord system channel via Setup Wizard.",
		DirectCommit:   true,
	}
	directCommit := true
	isDay2 := s.isDay2Mode(ctx)
	files := map[string]string{}
	existingSynapse, exists, err := s.ghApp.ReadFile(ctx, prOpts, synapseConfigPath)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read %s from config repo", synapseConfigPath)
	}
	if exists {
		mergedSynapse, changed, dc, mergeErr := mergeSynapseChannelID(existingSynapse, channelID, isDay2)
		if mergeErr != nil {
			return mergeErr
		}
		directCommit = dc
		if changed {
			files[synapseConfigPath] = mergedSynapse
		}
	}
	if channelName != "" {
		existingCfg, _, cfgReadErr := s.ghApp.ReadFile(ctx, prOpts, configYAMLPath)
		if cfgReadErr != nil {
			return oops.In(errDomain).Wrapf(cfgReadErr, "read %s from config repo", configYAMLPath)
		}
		mergedCfg, changed, mergeErr := harness.MergeBootstrapConfigYAML(existingCfg, harness.BootstrapConfigPatch{
			SystemChannel: channelName,
		})
		if mergeErr != nil {
			return mergeErr
		}
		if changed {
			files[configYAMLPath] = mergedCfg
		}
	}
	if len(files) == 0 {
		return nil
	}
	prOpts.DirectCommit = directCommit
	prOpts.Files = files
	if _, err := s.ghApp.CreateConfigPR(ctx, prOpts); err != nil {
		return oops.In(errDomain).Wrapf(err, "commit default discord channel to config repo")
	}
	return nil
}

func mergeSynapseChannelID(existingSynapse, channelID string, isDay2 bool) (string, bool, bool, error) {
	directCommit := true
	merged, changed, err := mergeBootstrapYAMLDoc(existingSynapse, synapseConfigPath, func(doc map[string]any) bool {
		var trimmedExisting string
		if existing, ok := doc["system_channel_id"].(string); ok {
			trimmedExisting = strings.TrimSpace(existing)
		}
		if trimmedExisting == channelID {
			return false
		}
		if isDay2 && discordbot.IsSnowflake(trimmedExisting) {
			directCommit = false
		}
		doc["system_channel_id"] = channelID
		return true
	})
	if err != nil {
		return "", false, true, err
	}
	return merged, changed, directCommit, nil
}

func (s *Server) resolveConfigRepoDefaultChannelID(ctx context.Context) string {
	if s.ghApp == nil {
		return ""
	}
	prParams := s.resolvePRParams(ctx, configPRParams{})
	if !prParams.isConfigured() {
		return ""
	}
	prOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
	}
	raw, exists, err := s.ghApp.ReadFile(ctx, prOpts, synapseConfigPath)
	if err != nil || !exists || strings.TrimSpace(raw) == "" {
		return ""
	}
	var doc struct {
		SystemChannelID string `yaml:"system_channel_id"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(doc.SystemChannelID)
	if !discordbot.IsSnowflake(trimmed) {
		return ""
	}
	s.mu.Lock()
	s.storedDiscordChannelID = trimmed
	s.mu.Unlock()
	return trimmed
}

func (s *Server) resolveK8sDefaultChannelID(ctx context.Context) string {
	if s.deps.K8s == nil {
		return ""
	}
	state, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(state[discordDefaultChannelIDKey])
	if !discordbot.IsSnowflake(trimmed) {
		return ""
	}
	s.mu.Lock()
	if s.storedDiscordChannelID == "" {
		s.storedDiscordChannelID = trimmed
	}
	s.mu.Unlock()
	return trimmed
}

func (s *Server) isDay2Mode(ctx context.Context) bool {
	if s.deps.K8s == nil {
		return false
	}
	info, err := s.deps.K8s.DetectMode(ctx)
	return err == nil && info.Mode == k8sboot.ModeDay2
}

func (s *Server) resolveDefaultDiscordChannelID(ctx context.Context, _ string) string {
	if ch := s.resolveConfigRepoDefaultChannelID(ctx); ch != "" {
		return ch
	}

	if !s.isDay2Mode(ctx) {
		if ch := s.resolveK8sDefaultChannelID(ctx); ch != "" {
			return ch
		}
	}

	if s.deps.Haro != nil {
		if chID, err := s.deps.Haro.DefaultChannelID(ctx); err == nil {
			if trimmed := strings.TrimSpace(chID); discordbot.IsSnowflake(trimmed) {
				return trimmed
			}
		}
	}

	s.mu.Lock()
	ch := s.storedDiscordChannelID
	s.mu.Unlock()
	if discordbot.IsSnowflake(ch) {
		return ch
	}
	return ""
}

func (s *Server) resolveDiscordChannelInfo(ctx context.Context, projectID, channelID string) discordbot.ChannelInfo {
	if s.deps.Discord == nil {
		return discordbot.ChannelInfo{ID: channelID}
	}
	token := s.resolveStoredDiscordBotToken(ctx, projectID)
	if token == "" {
		return discordbot.ChannelInfo{ID: channelID}
	}
	info, err := s.lookupOrFetchDiscordChannel(ctx, token, channelID)
	if err != nil {
		return discordbot.ChannelInfo{ID: channelID}
	}
	return info
}

func discordChannelErrorStatus(err error) int {
	switch {
	case errors.Is(err, discordbot.ErrInvalidChannelID):
		return http.StatusBadRequest
	case errors.Is(err, discordbot.ErrChannelForbidden):
		return http.StatusForbidden
	case errors.Is(err, discordbot.ErrChannelNotFound):
		return http.StatusNotFound
	default:
		return http.StatusBadGateway
	}
}

func (s *Server) hydrateStatusSecretsPresence(ctx context.Context, projectSlug string, mode k8sboot.Mode) (map[string]bool, string) {
	secretsPresence := map[string]bool{}
	var projectID string
	if ic := s.resolveInfisicalClient(ctx); ic != nil {
		projectID = s.resolveProjectID(ctx, projectSlug)
		if projectID != "" {
			for _, key := range statusSecretKeys() {
				if exists, err := ic.SecretExists(ctx, projectID, s.deps.InfisicalEnv, key); err == nil {
					secretsPresence[key] = exists
				}
			}
		}
	}
	if s.deps.K8s != nil && mode != k8sboot.ModeDay2 {
		if k8sSecrets, err := s.deps.K8s.GetBootstrapSecrets(ctx); err == nil {
			for _, key := range statusSecretKeys() {
				if strings.TrimSpace(k8sSecrets[key]) != "" {
					secretsPresence[key] = true
				}
			}
		}
	}
	s.mu.Lock()
	hasDiscordToken := s.storedDiscordBotToken != ""
	hasGitHubPEM := s.storedAppPEM != ""
	s.mu.Unlock()
	if hasDiscordToken {
		secretsPresence[discordBotTokenKey] = true
	}
	if hasGitHubPEM {
		secretsPresence["GITHUB_APP_PRIVATE_KEY"] = true
	}
	return secretsPresence, projectID
}

func (s *Server) hasExistingDiscordBotToken(ctx context.Context) bool {
	s.mu.Lock()
	hasCached := strings.TrimSpace(s.storedDiscordBotToken) != ""
	s.mu.Unlock()
	if hasCached {
		return true
	}
	if ic := s.resolveInfisicalClient(ctx); ic != nil {
		if pid := s.resolveProjectID(ctx, ""); pid != "" {
			if exists, err := ic.SecretExists(ctx, pid, s.deps.InfisicalEnv, discordBotTokenKey); err == nil && exists {
				return true
			}
		}
	}
	if s.deps.K8s != nil {
		if secrets, err := s.deps.K8s.GetBootstrapSecrets(ctx); err == nil && strings.TrimSpace(secrets[discordBotTokenKey]) != "" {
			return true
		}
	}
	return false
}

func (s *Server) resolveStoredDiscordBotToken(ctx context.Context, projectID string) string {
	if tok := s.resolveInfisicalDiscordBotToken(ctx, projectID); tok != "" {
		return tok
	}
	s.mu.Lock()
	tok := s.storedDiscordBotToken
	s.mu.Unlock()
	if tok != "" {
		return tok
	}
	return s.resolveK8sDiscordBotToken(ctx)
}

func (s *Server) resolveInfisicalDiscordBotToken(ctx context.Context, projectID string) string {
	getter, ok := s.resolveInfisicalClient(ctx).(secretGetter)
	if !ok || getter == nil {
		return ""
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		var slug string
		if s.deps.K8s != nil {
			if info, err := s.deps.K8s.DetectMode(ctx); err == nil {
				slug = info.InfisicalProjectSlug
			}
		}
		pid = s.resolveProjectID(ctx, slug)
	}
	if pid == "" {
		return ""
	}
	val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, discordBotTokenKey)
	if err != nil || !found {
		return ""
	}
	return s.updateCachedDiscordBotToken(val)
}

func (s *Server) updateCachedDiscordBotToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	sanitizer.RegisterSensitiveTokens(trimmed)
	s.mu.Lock()
	if s.storedDiscordBotToken != trimmed {
		s.storedDiscordBotToken = trimmed
		clear(s.cachedDiscordChannels)
		s.cachedDiscordBot = nil
		s.cachedDiscordBotToken = ""
		s.cachedDiscordBotFailedToken = ""
		s.cachedDiscordBotFailedUntil = time.Time{}
	}
	s.mu.Unlock()
	return trimmed
}

func (s *Server) resolveK8sDiscordBotToken(ctx context.Context) string {
	if s.deps.K8s == nil {
		return ""
	}
	secrets, err := s.deps.K8s.GetBootstrapSecrets(ctx)
	if err != nil {
		return ""
	}
	return s.cacheDiscordBotToken(secrets[discordBotTokenKey])
}

func (s *Server) cacheDiscordBotToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	sanitizer.RegisterSensitiveTokens(trimmed)
	s.mu.Lock()
	if s.storedDiscordBotToken == "" {
		s.storedDiscordBotToken = trimmed
	}
	s.mu.Unlock()
	return trimmed
}
