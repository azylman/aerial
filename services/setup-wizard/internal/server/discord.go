package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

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
	token := strings.TrimSpace(req.BotToken)
	if token == "" {
		token = s.resolveStoredDiscordBotToken(r.Context(), "")
	}
	identity, err := s.deps.Discord.VerifyBotToken(r.Context(), token)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	sanitizer.RegisterSensitiveTokens(token)
	s.mu.Lock()
	if s.storedDiscordBotToken != token {
		clear(s.cachedDiscordChannels)
	}
	s.storedDiscordBotToken = token
	copied := identity
	s.cachedDiscordBot = &copied
	s.cachedDiscordBotToken = token
	s.cachedDiscordBotFailedToken = ""
	s.cachedDiscordBotFailedUntil = time.Time{}
	s.mu.Unlock()
	if s.deps.K8s != nil {
		if applyErr := s.deps.K8s.ApplyBootstrapSecrets(r.Context(), map[string][]byte{
			discordBotTokenKey: []byte(token),
		}); applyErr != nil {
			slog.Warn("best-effort persist discord bot token in k8s failed", "error", applyErr)
		}
	}
	s.seedBootstrapSecretsInInfisical(r.Context(), map[string][]byte{discordBotTokenKey: []byte(token)})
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

func (s *Server) handleDiscordChannel(w http.ResponseWriter, r *http.Request) {
	if s.deps.Discord == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("discord client not configured"))
		return
	}
	channelID := strings.TrimSpace(r.PathValue("id"))
	if !discordbot.IsSnowflake(channelID) {
		writeError(w, http.StatusBadRequest, discordbot.ErrInvalidChannelID)
		return
	}
	token := s.resolveStoredDiscordBotToken(r.Context(), "")
	if token == "" {
		writeError(w, http.StatusConflict, oops.In(errDomain).New("discord bot token must be verified before resolving channels"))
		return
	}
	info, err := s.lookupOrFetchDiscordChannel(r.Context(), token, channelID)
	if err != nil {
		writeError(w, discordChannelErrorStatus(err), err)
		return
	}
	s.persistDiscordDefaultChannelID(r.Context(), channelID)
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

func (s *Server) persistDiscordDefaultChannelID(ctx context.Context, channelID string) {
	trimmed := strings.TrimSpace(channelID)
	if !discordbot.IsSnowflake(trimmed) {
		return
	}
	s.mu.Lock()
	s.storedDiscordChannelID = trimmed
	s.mu.Unlock()
	if s.deps.K8s != nil {
		if err := s.deps.K8s.ApplyBootstrapSecrets(ctx, map[string][]byte{
			discordDefaultChannelIDKey: []byte(trimmed),
		}); err != nil {
			slog.Warn("best-effort persist default discord channel in k8s failed", "error", err)
		}
	}
	ic := s.resolveInfisicalClient(ctx)
	if ic == nil {
		return
	}
	projectID := s.resolveProjectID(ctx, "")
	if projectID == "" {
		return
	}
	if err := ic.UpsertSecret(ctx, projectID, s.deps.InfisicalEnv, discordDefaultChannelIDKey, trimmed); err != nil {
		slog.Warn("best-effort persist default discord channel failed", "error", err)
	}
}

func (s *Server) resolveInfisicalDefaultChannelID(ctx context.Context, projectID string) string {
	getter, ok := s.resolveInfisicalClient(ctx).(secretGetter)
	if !ok || getter == nil {
		return ""
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = s.resolveProjectID(ctx, "")
	}
	if pid == "" {
		return ""
	}
	val, found, err := getter.GetSecret(ctx, pid, s.deps.InfisicalEnv, discordDefaultChannelIDKey)
	if err != nil || !found {
		return ""
	}
	trimmed := strings.TrimSpace(val)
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

func (s *Server) resolveK8sDefaultChannelID(ctx context.Context) string {
	if s.deps.K8s == nil {
		return ""
	}
	secrets, err := s.deps.K8s.GetBootstrapSecrets(ctx)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(secrets[discordDefaultChannelIDKey])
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

func (s *Server) resolveDefaultDiscordChannelID(ctx context.Context, projectID string) string {
	s.mu.Lock()
	ch := s.storedDiscordChannelID
	s.mu.Unlock()
	if discordbot.IsSnowflake(ch) {
		return ch
	}

	if ch := s.resolveK8sDefaultChannelID(ctx); ch != "" {
		return ch
	}

	if ch := s.resolveInfisicalDefaultChannelID(ctx, projectID); ch != "" {
		return ch
	}

	if s.deps.Haro == nil {
		return ""
	}
	chID, err := s.deps.Haro.DefaultChannelID(ctx)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(chID)
	if !discordbot.IsSnowflake(trimmed) {
		return ""
	}
	return trimmed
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

func (s *Server) resolveStoredDiscordBotToken(ctx context.Context, projectID string) string {
	s.mu.Lock()
	tok := s.storedDiscordBotToken
	s.mu.Unlock()
	if tok != "" {
		return tok
	}
	if tok := s.resolveInfisicalDiscordBotToken(ctx, projectID); tok != "" {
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
	return s.cacheDiscordBotToken(val)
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
