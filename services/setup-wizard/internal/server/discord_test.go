package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
)

type fakeDiscord struct {
	id            discordbot.BotIdentity
	err           error
	lastToken     string
	channel       discordbot.ChannelInfo
	channelErr    error
	channelCalls  int
	lastChannelID string
	channels      []discordbot.ChannelInfo
	channelsErr   error
}

func (f *fakeDiscord) VerifyBotToken(_ context.Context, token string) (discordbot.BotIdentity, error) {
	f.lastToken = token
	return f.id, f.err
}

func (f *fakeDiscord) ResolveChannel(_ context.Context, token, channelID string) (discordbot.ChannelInfo, error) {
	f.channelCalls++
	f.lastToken = token
	f.lastChannelID = channelID
	return f.channel, f.channelErr
}

func (f *fakeDiscord) ListChannels(_ context.Context, token string) ([]discordbot.ChannelInfo, error) {
	f.lastToken = token
	return f.channels, f.channelsErr
}

func TestServer_DiscordChannels(t *testing.T) {
	t.Parallel()

	t.Run("503 when discord client nil", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("409 when bot token not verified", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{Discord: &fakeDiscord{}})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		assert.Equal(t, http.StatusConflict, rec.Code)
	})

	t.Run("200 with channels and never null on empty", func(t *testing.T) {
		t.Parallel()
		fd := &fakeDiscord{
			id: discordbot.BotIdentity{ID: "1", Username: "bot"},
			channels: []discordbot.ChannelInfo{
				{ID: "100000000000000001", Name: "general", GuildID: "g1", GuildName: "Asticassia"},
			},
		}
		s := NewServer(Deps{Discord: fd})
		vrec := httptest.NewRecorder()
		s.Handler().ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-list"}))
		require.Equal(t, http.StatusOK, vrec.Code)

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"channels":[{"id":"100000000000000001","name":"general","guild_id":"g1","guild_name":"Asticassia"}]}`, rec.Body.String())

		fd.channels = nil
		rec2 := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		require.Equal(t, http.StatusOK, rec2.Code)
		assert.JSONEq(t, `{"channels":[]}`, rec2.Body.String())
	})

	t.Run("maps forbidden to 403 and other errors to 502", func(t *testing.T) {
		t.Parallel()
		fd := &fakeDiscord{
			id:          discordbot.BotIdentity{ID: "1", Username: "bot"},
			channelsErr: discordbot.ErrChannelForbidden,
		}
		s := NewServer(Deps{Discord: fd})
		vrec := httptest.NewRecorder()
		s.Handler().ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-err"}))
		require.Equal(t, http.StatusOK, vrec.Code)

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		assert.Equal(t, http.StatusForbidden, rec.Code)

		fd.channelsErr = errors.New("upstream boom")
		rec2 := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/discord/channels", nil))
		assert.Equal(t, http.StatusBadGateway, rec2.Code)
	})
}
