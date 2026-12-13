package discordbot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildInviteURL(t *testing.T) {
	t.Parallel()

	got := BuildInviteURL("123456789012345678")
	assert.Equal(t,
		"https://discord.com/oauth2/authorize?client_id=123456789012345678&permissions=377957239872&scope=bot%20applications.commands",
		got,
	)
}

func TestBuildAvatarURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		botID      string
		avatarHash string
		want       string
	}{
		{
			name:       "png avatar",
			botID:      "9988776655",
			avatarHash: "8342729096ea3675442027381ff50dfe",
			want:       "https://cdn.discordapp.com/avatars/9988776655/8342729096ea3675442027381ff50dfe.png?size=128",
		},
		{
			name:       "animated gif avatar",
			botID:      " 9988776655 ",
			avatarHash: " a_1234567890abcdef ",
			want:       "https://cdn.discordapp.com/avatars/9988776655/a_1234567890abcdef.gif?size=128",
		},
		{
			name:       "empty avatar hash",
			botID:      "9988776655",
			avatarHash: "   ",
			want:       "",
		},
		{
			name:       "empty bot id",
			botID:      "",
			avatarHash: "8342729096ea3675442027381ff50dfe",
			want:       "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, BuildAvatarURL(tc.botID, tc.avatarHash))
		})
	}
}

func TestRenderIdentityRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		wantName string
		wantErr  string
	}{
		{
			name:     "custom name",
			input:    "  Nova  ",
			wantName: "Nova",
		},
		{
			name:     "empty falls back to Aerial",
			input:    "   ",
			wantName: "Aerial",
		},
		{
			name:    "rejects newline",
			input:   "Nova\nInjected",
			wantErr: "control characters",
		},
		{
			name:    "rejects carriage return",
			input:   "Nova\r",
			wantErr: "control characters",
		},
		{
			name:    "rejects overly long name",
			input:   strings.Repeat("a", 65),
			wantErr: "64 characters or fewer",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := RenderIdentityRule(tc.input)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, "# "+tc.wantName+" AI Personal Assistant")
			assert.Contains(t, got, "I am **"+tc.wantName+"**")
		})
	}
}

func TestVerifyBotToken_Success(t *testing.T) {
	t.Parallel()

	const secretToken = "super-secret-bot-token-xyz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "Bot "+secretToken, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/users/@me":
			_, _ = w.Write([]byte(`{"id":"9988776655","username":"nova_bot","global_name":"  Nova  ","avatar":"abc123def456"}`))
		case "/applications/@me":
			_, _ = w.Write([]byte(`{"id":"9988776655","flags":524288}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, srv.Client())
	id, err := client.VerifyBotToken(t.Context(), secretToken)
	require.NoError(t, err)
	assert.Equal(t, "9988776655", id.ID)
	assert.Equal(t, "nova_bot", id.Username)
	assert.Equal(t, "Nova", id.GlobalName)
	assert.Equal(t, "Nova", id.SuggestedName)
	assert.Equal(t, "https://cdn.discordapp.com/avatars/9988776655/abc123def456.png?size=128", id.AvatarURL)
	assert.Equal(t, BuildInviteURL("9988776655"), id.InviteURL)
}

func TestVerifyBotToken_MessageContentIntent(t *testing.T) {
	t.Parallel()

	boolPtr := func(v bool) *bool { return &v }

	tests := []struct {
		name      string
		appStatus int
		appBody   string
		want      *bool
	}{
		{
			name:      "enabled via verified bit 1<<18",
			appStatus: http.StatusOK,
			appBody:   `{"flags":262144}`,
			want:      boolPtr(true),
		},
		{
			name:      "enabled via limited bit 1<<19",
			appStatus: http.StatusOK,
			appBody:   `{"flags":524288}`,
			want:      boolPtr(true),
		},
		{
			name:      "disabled when flags zero",
			appStatus: http.StatusOK,
			appBody:   `{"flags":0}`,
			want:      boolPtr(false),
		},
		{
			name:      "graceful fallback on 404",
			appStatus: http.StatusNotFound,
			appBody:   `{"message":"404: Not Found"}`,
			want:      nil,
		},
		{
			name:      "graceful fallback when flags omitted",
			appStatus: http.StatusOK,
			appBody:   `{"id":"9988776655"}`,
			want:      nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/users/@me":
					_, _ = w.Write([]byte(`{"id":"9988776655","username":"nova_bot"}`))
				case "/applications/@me":
					w.WriteHeader(tc.appStatus)
					_, _ = w.Write([]byte(tc.appBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			id, err := client.VerifyBotToken(t.Context(), "tok-123")
			require.NoError(t, err)
			assert.Equal(t, tc.want, id.MessageContentIntent)
		})
	}
}

func TestVerifyBotToken_OwnerID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		appStatus   int
		appBody     string
		wantOwnerID string
	}{
		{
			name:        "individual owner id",
			appStatus:   http.StatusOK,
			appBody:     `{"flags":524288,"owner":{"id":"111222333444555666"}}`,
			wantOwnerID: "111222333444555666",
		},
		{
			name:        "team owner_user_id overrides synthetic owner.id",
			appStatus:   http.StatusOK,
			appBody:     `{"flags":524288,"owner":{"id":"999888777666555444"},"team":{"owner_user_id":"123456789012345678"}}`,
			wantOwnerID: "123456789012345678",
		},
		{
			name:        "invalid team owner falls back to valid owner.id",
			appStatus:   http.StatusOK,
			appBody:     `{"owner":{"id":"111222333444555666"},"team":{"owner_user_id":"not-a-snowflake"}}`,
			wantOwnerID: "111222333444555666",
		},
		{
			name:        "invalid non-snowflake owner.id ignored",
			appStatus:   http.StatusOK,
			appBody:     `{"owner":{"id":"abc123"}}`,
			wantOwnerID: "",
		},
		{
			name:        "applications me failure leaves owner empty",
			appStatus:   http.StatusInternalServerError,
			appBody:     `{"message":"boom"}`,
			wantOwnerID: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/users/@me":
					_, _ = w.Write([]byte(`{"id":"9988776655","username":"nova_bot"}`))
				case "/applications/@me":
					w.WriteHeader(tc.appStatus)
					_, _ = w.Write([]byte(tc.appBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			id, err := client.VerifyBotToken(t.Context(), "tok-123")
			require.NoError(t, err)
			assert.Equal(t, tc.wantOwnerID, id.OwnerID)

			encoded, err := json.Marshal(id)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), "owner_id")
			assert.NotContains(t, string(encoded), "OwnerID")
			if tc.wantOwnerID != "" {
				assert.NotContains(t, string(encoded), tc.wantOwnerID)
			}
		})
	}
}

func TestVerifyBotToken_SuggestedNameFallbacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		body          string
		wantSuggested string
	}{
		{
			name:          "falls back to username when global_name empty",
			body:          `{"id":"111","username":"helper_bot","global_name":""}`,
			wantSuggested: "helper_bot",
		},
		{
			name:          "falls back to Aerial when both empty",
			body:          `{"id":"222","username":"","global_name":""}`,
			wantSuggested: "Aerial",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			id, err := client.VerifyBotToken(t.Context(), "tok-123")
			require.NoError(t, err)
			assert.Equal(t, tc.wantSuggested, id.SuggestedName)
		})
	}
}

func TestVerifyBotToken_ErrorsAndNoTokenEcho(t *testing.T) {
	t.Parallel()

	const secretToken = "never-echo-this-bot-token-999"

	tests := []struct {
		name    string
		status  int
		body    string
		token   string
		wantErr string
	}{
		{
			name:    "empty token",
			token:   "  ",
			wantErr: "bot token is required",
		},
		{
			name:    "unauthorized",
			status:  http.StatusUnauthorized,
			body:    `{"message":"401: Unauthorized"}`,
			token:   secretToken,
			wantErr: "invalid discord bot token",
		},
		{
			name:    "server error",
			status:  http.StatusBadGateway,
			body:    `bad gateway`,
			token:   secretToken,
			wantErr: "status 502",
		},
		{
			name:    "invalid json",
			status:  http.StatusOK,
			body:    `{not json`,
			token:   secretToken,
			wantErr: "decode discord user response",
		},
		{
			name:    "missing id",
			status:  http.StatusOK,
			body:    `{"username":"bot"}`,
			token:   secretToken,
			wantErr: "missing bot id",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			_, err := client.VerifyBotToken(t.Context(), tc.token)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
			assert.NotContains(t, err.Error(), secretToken)
		})
	}
}

func TestNewClient_NilHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"555","username":"bot"}`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, nil)
	id, err := c.VerifyBotToken(t.Context(), "tok-123")
	require.NoError(t, err)
	assert.Equal(t, "555", id.ID)
}

func TestVerifyBotToken_MessageContentIntentTransportError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/@me" {
			_, _ = w.Write([]byte(`{"id":"555","username":"bot"}`))
			return
		}
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	id, err := c.VerifyBotToken(t.Context(), "tok-123")
	require.NoError(t, err)
	assert.Equal(t, "555", id.ID)
	assert.Nil(t, id.MessageContentIntent)
}

func TestVerifyBotToken_TransportError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.VerifyBotToken(t.Context(), "tok-123")
	require.Error(t, err)
	assert.ErrorContains(t, err, "verify discord bot token")
}

func TestVerifyBotToken_InvalidBaseURL(t *testing.T) {
	t.Parallel()

	c := NewClient("http://\x7f", nil)
	_, err := c.VerifyBotToken(t.Context(), "tok-123")
	require.Error(t, err)
	assert.ErrorContains(t, err, "build discord verify request")
}

func TestIsSnowflake(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "17 digits", in: "12345678901234567", want: true},
		{name: "18 digits", in: "123456789012345678", want: true},
		{name: "20 digits", in: "12345678901234567890", want: true},
		{name: "16 digits too short", in: "1234567890123456", want: false},
		{name: "21 digits too long", in: "123456789012345678901", want: false},
		{name: "non-digit", in: "12345678901234567a", want: false},
		{name: "empty", in: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsSnowflake(tc.in))
		})
	}
}

func TestResolveChannel_SuccessAndGuildFallback(t *testing.T) {
	t.Parallel()

	const secretToken = "super-secret-bot-token-channel"
	tests := []struct {
		name        string
		channelBody string
		guildStatus int
		guildBody   string
		closeGuild  bool
		want        ChannelInfo
	}{
		{
			name:        "channel with guild name",
			channelBody: `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432"}`,
			guildStatus: http.StatusOK,
			guildBody:   `{"id":"987654321098765432","name":"  My Server  "}`,
			want: ChannelInfo{
				ID:        "123456789012345678",
				Name:      "suletta-dev",
				GuildID:   "987654321098765432",
				GuildName: "My Server",
			},
		},
		{
			name:        "channel without guild id",
			channelBody: `{"id":"123456789012345678","name":"dm-channel"}`,
			want: ChannelInfo{
				ID:   "123456789012345678",
				Name: "dm-channel",
			},
		},
		{
			name:        "guild lookup 403 still returns channel",
			channelBody: `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432"}`,
			guildStatus: http.StatusForbidden,
			guildBody:   `{"message":"403: Forbidden"}`,
			want: ChannelInfo{
				ID:      "123456789012345678",
				Name:    "suletta-dev",
				GuildID: "987654321098765432",
			},
		},
		{
			name:        "guild lookup invalid json still returns channel",
			channelBody: `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432"}`,
			guildStatus: http.StatusOK,
			guildBody:   `{bad json`,
			want: ChannelInfo{
				ID:      "123456789012345678",
				Name:    "suletta-dev",
				GuildID: "987654321098765432",
			},
		},
		{
			name:        "guild lookup transport error still returns channel",
			channelBody: `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432"}`,
			closeGuild:  true,
			want: ChannelInfo{
				ID:      "123456789012345678",
				Name:    "suletta-dev",
				GuildID: "987654321098765432",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "Bot "+secretToken, r.Header.Get("Authorization"))
				switch r.URL.Path {
				case "/channels/123456789012345678":
					_, _ = w.Write([]byte(tc.channelBody))
				case "/guilds/987654321098765432":
					if tc.closeGuild {
						closeTestConn(w)
						return
					}
					w.WriteHeader(tc.guildStatus)
					_, _ = w.Write([]byte(tc.guildBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, srv.Client())
			got, err := c.ResolveChannel(t.Context(), secretToken, " 123456789012345678 ")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func closeTestConn(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

func TestResolveChannel_ErrorsAndNoTokenEcho(t *testing.T) {
	t.Parallel()

	const secretToken = "never-echo-channel-token-888"

	tests := []struct {
		name         string
		token        string
		channelID    string
		status       int
		body         string
		wantSentinel error
		wantErr      string
	}{
		{
			name:         "invalid snowflake",
			token:        secretToken,
			channelID:    "not-a-snowflake",
			wantSentinel: ErrInvalidChannelID,
		},
		{
			name:      "empty token",
			token:     "   ",
			channelID: "123456789012345678",
			wantErr:   "bot token is required",
		},
		{
			name:         "unauthorized 401",
			token:        secretToken,
			channelID:    "123456789012345678",
			status:       http.StatusUnauthorized,
			body:         `{"message":"401: Unauthorized"}`,
			wantSentinel: ErrChannelForbidden,
		},
		{
			name:         "forbidden 403",
			token:        secretToken,
			channelID:    "123456789012345678",
			status:       http.StatusForbidden,
			body:         `{"message":"403: Forbidden"}`,
			wantSentinel: ErrChannelForbidden,
		},
		{
			name:         "not found 404",
			token:        secretToken,
			channelID:    "123456789012345678",
			status:       http.StatusNotFound,
			body:         `{"message":"Unknown Channel"}`,
			wantSentinel: ErrChannelNotFound,
		},
		{
			name:      "upstream 500",
			token:     secretToken,
			channelID: "123456789012345678",
			status:    http.StatusInternalServerError,
			body:      `internal error`,
			wantErr:   "status 500",
		},
		{
			name:      "invalid json",
			token:     secretToken,
			channelID: "123456789012345678",
			status:    http.StatusOK,
			body:      `{not json`,
			wantErr:   "decode discord channel response",
		},
		{
			name:      "missing name",
			token:     secretToken,
			channelID: "123456789012345678",
			status:    http.StatusOK,
			body:      `{"id":"123456789012345678"}`,
			wantErr:   "missing id or name",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, srv.Client())
			_, err := c.ResolveChannel(t.Context(), tc.token, tc.channelID)
			require.Error(t, err)
			if tc.wantSentinel != nil {
				assert.ErrorIs(t, err, tc.wantSentinel)
			}
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
			}
			assert.NotContains(t, err.Error(), secretToken)
		})
	}
}

func TestResolveChannel_TransportAndBaseURLErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.ResolveChannel(t.Context(), "tok-123", "123456789012345678")
	require.Error(t, err)
	assert.ErrorContains(t, err, "resolve discord channel")

	badClient := NewClient("http://\x7f", nil)
	_, err = badClient.ResolveChannel(t.Context(), "tok-123", "123456789012345678")
	require.Error(t, err)
	assert.ErrorContains(t, err, "build discord channel request")
}

func TestListChannels(t *testing.T) {
	t.Parallel()

	const secretToken = "super-secret-list-channels-token"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "Bot "+secretToken, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/users/@me/guilds":
			_, _ = w.Write([]byte(`[
				{"id":"g2","name":"beta guild"},
				{"id":"","name":"empty-id-guild"},
				{"id":"g1","name":"Alpha Guild"},
				{"id":"g3","name":"Failing Guild"}
			]`))
		case "/guilds/g1/channels":
			_, _ = w.Write([]byte(`[
				{"id":"100000000000000002","name":"general","type":0},
				{"id":"100000000000000001","name":"General","type":0},
				{"id":"100000000000000003","name":"announcements","type":5},
				{"id":"100000000000000004","name":"voice-room","type":2},
				{"id":"100000000000000005","name":"","type":0},
				{"id":"","name":"no-id","type":0}
			]`))
		case "/guilds/g2/channels":
			_, _ = w.Write([]byte(`[
				{"id":"200000000000000001","name":"alerts","type":0}
			]`))
		case "/guilds/g3/channels":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"403: Forbidden"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	got, err := c.ListChannels(t.Context(), " "+secretToken+" ")
	require.NoError(t, err)
	assert.Equal(t, []ChannelInfo{
		{ID: "100000000000000003", Name: "announcements", GuildID: "g1", GuildName: "Alpha Guild"},
		{ID: "100000000000000001", Name: "General", GuildID: "g1", GuildName: "Alpha Guild"},
		{ID: "100000000000000002", Name: "general", GuildID: "g1", GuildName: "Alpha Guild"},
		{ID: "200000000000000001", Name: "alerts", GuildID: "g2", GuildName: "beta guild"},
	}, got)
}

func TestListChannels_GuildCap(t *testing.T) {
	t.Parallel()

	guilds := make([]string, 0, 25)
	for i := range 25 {
		guilds = append(guilds, fmt.Sprintf(`{"id":"g%02d","name":"Guild %02d"}`, i, i))
	}
	guildsJSON := "[" + strings.Join(guilds, ",") + "]"

	var fetched int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/@me/guilds" {
			_, _ = w.Write([]byte(guildsJSON))
			return
		}
		fetched++
		_, _ = w.Write([]byte(`[{"id":"100000000000000001","name":"general","type":0}]`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, srv.Client())
	got, err := c.ListChannels(t.Context(), "tok-cap")
	require.NoError(t, err)
	assert.Len(t, got, 20)
	assert.Equal(t, 20, fetched)
}

func TestListChannels_ErrorsAndNoTokenEcho(t *testing.T) {
	t.Parallel()

	const secretToken = "never-echo-list-token-999"

	tests := []struct {
		name         string
		token        string
		status       int
		body         string
		wantSentinel error
		wantErr      string
	}{
		{
			name:    "empty token",
			token:   "   ",
			wantErr: "bot token is required",
		},
		{
			name:         "unauthorized 401",
			token:        secretToken,
			status:       http.StatusUnauthorized,
			body:         `{"message":"401: Unauthorized"}`,
			wantSentinel: ErrChannelForbidden,
		},
		{
			name:         "forbidden 403",
			token:        secretToken,
			status:       http.StatusForbidden,
			body:         `{"message":"403: Forbidden"}`,
			wantSentinel: ErrChannelForbidden,
		},
		{
			name:    "upstream 500",
			token:   secretToken,
			status:  http.StatusInternalServerError,
			body:    `internal error`,
			wantErr: "status 500",
		},
		{
			name:    "invalid json",
			token:   secretToken,
			status:  http.StatusOK,
			body:    `{not json`,
			wantErr: "decode discord guild list response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, srv.Client())
			_, err := c.ListChannels(t.Context(), tc.token)
			require.Error(t, err)
			if tc.wantSentinel != nil {
				assert.ErrorIs(t, err, tc.wantSentinel)
			}
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
			}
			assert.NotContains(t, err.Error(), secretToken)
		})
	}
}

func TestListChannels_TransportAndBaseURLErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.ListChannels(t.Context(), "tok-123")
	require.Error(t, err)
	assert.ErrorContains(t, err, "list discord guilds")

	badClient := NewClient("http://\x7f", nil)
	_, err = badClient.ListChannels(t.Context(), "tok-123")
	require.Error(t, err)
	assert.ErrorContains(t, err, "build discord guild list request")
}
