package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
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
	writeJSON(w, http.StatusOK, identity)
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
	cacheKey := token + ":" + channelID
	s.mu.Lock()
	cached, ok := s.cachedDiscordChannels[cacheKey]
	s.mu.Unlock()
	if ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}

	info, err := s.deps.Discord.ResolveChannel(r.Context(), token, channelID)
	if err != nil {
		writeError(w, discordChannelErrorStatus(err), err)
		return
	}
	s.mu.Lock()
	if s.cachedDiscordChannels == nil {
		s.cachedDiscordChannels = make(map[string]discordbot.ChannelInfo)
	}
	s.cachedDiscordChannels[cacheKey] = info
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, info)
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
