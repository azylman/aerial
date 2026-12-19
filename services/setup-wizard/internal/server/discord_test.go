package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type fakeDiscord struct {
	mu            sync.Mutex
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
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastToken = token
	return f.id, f.err
}

func (f *fakeDiscord) ResolveChannel(_ context.Context, token, channelID string) (discordbot.ChannelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channelCalls++
	f.lastToken = token
	f.lastChannelID = channelID
	return f.channel, f.channelErr
}

func (f *fakeDiscord) ListChannels(_ context.Context, token string) ([]discordbot.ChannelInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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

func TestServer_DiscordPersistenceAcrossRestart(t *testing.T) {
	t.Parallel()

	sharedK8s := &fakeK8s{}
	fd := &fakeDiscord{
		id:      discordbot.BotIdentity{ID: "1", Username: "Aerial"},
		channel: discordbot.ChannelInfo{ID: "100000000000000001", Name: "general"},
	}

	pod1 := NewServer(Deps{K8s: sharedK8s, Discord: fd})
	vrec := httptest.NewRecorder()
	pod1.Handler().ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-persisted"}))
	require.Equal(t, http.StatusOK, vrec.Code)
	assert.Equal(t, []byte("tok-persisted"), sharedK8s.secrets[discordBotTokenKey])

	getRec := httptest.NewRecorder()
	pod1.Handler().ServeHTTP(getRec, newLocalReq(http.MethodGet, "/api/discord/channel/100000000000000001", nil))
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Empty(t, sharedK8s.wizardState)

	crec := httptest.NewRecorder()
	pod1.Handler().ServeHTTP(crec, newLocalReq(http.MethodPost, "/api/discord/channel/100000000000000001", nil))
	require.Equal(t, http.StatusOK, crec.Code)
	assert.Equal(t, []byte("100000000000000001"), sharedK8s.wizardState[discordDefaultChannelIDKey])
	assert.NotContains(t, sharedK8s.secrets, discordDefaultChannelIDKey)

	// Fresh Server instance (simulating pod restart) resolves both token and default channel from K8s.
	pod2 := NewServer(Deps{K8s: sharedK8s, Discord: fd})
	assert.Equal(t, "tok-persisted", pod2.resolveStoredDiscordBotToken(t.Context(), ""))
	assert.Equal(t, "100000000000000001", pod2.resolveDefaultDiscordChannelID(t.Context(), ""))
}

func TestServer_HandleStatusHydratesFromK8sBootstrapSecrets(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
		secrets: map[string][]byte{
			"GITHUB_APP_PRIVATE_KEY": []byte("pem-from-k8s"),
			"DISCORD_BOT_TOKEN":      []byte("bot-tok-from-k8s"),
		},
	}
	s := NewServer(Deps{
		K8s:     k8s,
		Discord: &fakeDiscord{id: discordbot.BotIdentity{ID: "123", Username: "Aerial"}},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	configuredKeys, ok := resp["configured_keys"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, configuredKeys["GITHUB_APP_PRIVATE_KEY"])
	assert.Equal(t, true, configuredKeys["DISCORD_BOT_TOKEN"])
	bot, ok := resp["discord_bot"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Aerial", bot["username"])
}

func TestServer_ResolveStoredDiscordBotToken_FallbackToK8s(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		secrets: map[string][]byte{
			discordBotTokenKey: []byte("k8s-discord-token"),
		},
	}
	s := NewServer(Deps{K8s: k8s})
	assert.Equal(t, "k8s-discord-token", s.resolveStoredDiscordBotToken(t.Context(), ""))
}

func TestServer_DiscordPersistenceK8sErrorPaths(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		applyErr:      errors.New("apply failed"),
		getSecretsErr: errors.New("get failed"),
	}
	fd := &fakeDiscord{
		id:      discordbot.BotIdentity{ID: "1", Username: "Aerial"},
		channel: discordbot.ChannelInfo{ID: "100000000000000001", Name: "general"},
	}
	s := NewServer(Deps{K8s: k8s, Discord: fd})
	assert.Empty(t, s.resolveK8sDiscordBotToken(t.Context()))
	assert.Empty(t, s.resolveK8sDefaultChannelID(t.Context()))

	vrec := httptest.NewRecorder()
	s.Handler().ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-best-effort"}))
	require.Equal(t, http.StatusOK, vrec.Code)

	crec := httptest.NewRecorder()
	s.Handler().ServeHTTP(crec, newLocalReq(http.MethodPost, "/api/discord/channel/100000000000000001", nil))
	require.Equal(t, http.StatusOK, crec.Code)
}

func TestServer_ResolveDefaultDiscordChannelID_PrefersConfigRepoOverWizardStateAndCache(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			synapseConfigPath: "github_owner: myorg\nsystem_channel_id: \"200000000000000002\"\n",
		},
	}
	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "pem-live",
		},
	}
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeDay2,
			InfisicalProjectSlug: "aerial",
			ConfigRepoURL:        "https://github.com/myorg/aerial-config.git",
		},
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("42"),
			"GITHUB_APP_INSTALLATION_ID": []byte("77"),
			discordDefaultChannelIDKey:   []byte("300000000000000003"),
		},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		Infisical: inf,
		GitHubApp: gh,
	})
	s.storedDiscordChannelID = "400000000000000004"

	// Config repo synapse.yaml wins over K8s wizard state and in-memory cache.
	assert.Equal(t, "200000000000000002", s.resolveDefaultDiscordChannelID(t.Context(), "proj-1"))

	// In day-2 mode, when config repo has no system_channel_id, K8s wizard state is skipped;
	// in-memory fallback is still used only as last resort.
	gh.existingFiles[synapseConfigPath] = "github_owner: myorg\n"
	s.storedDiscordChannelID = ""
	assert.Empty(t, s.resolveDefaultDiscordChannelID(t.Context(), "proj-1"))
}

func TestServer_HandleSaveDiscordChannel_SyncsConfigRepoInDay2(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			synapseConfigPath: "github_owner: myorg\nsystem_channel_id: \"100000000000000001\"\n",
			configYAMLPath:    "system_channel: old-channel\ntimezone: America/Los_Angeles\n",
		},
	}
	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "pem-live",
			discordBotTokenKey:       "tok-live",
		},
	}
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeDay2,
			InfisicalProjectSlug: "aerial",
			ConfigRepoURL:        "https://github.com/myorg/aerial-config.git",
		},
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("42"),
			"GITHUB_APP_INSTALLATION_ID": []byte("77"),
		},
	}
	fd := &fakeDiscord{
		channel: discordbot.ChannelInfo{ID: "200000000000000002", Name: "aerial-ops"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		Infisical: inf,
		GitHubApp: gh,
		Discord:   fd,
	})

	// GET lookup must remain strictly read-only.
	getRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(getRec, newLocalReq(http.MethodGet, "/api/discord/channel/200000000000000002", nil))
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Empty(t, gh.lastPROpts.Files)
	assert.NotContains(t, k8s.wizardState, discordDefaultChannelIDKey)
	assert.Empty(t, s.storedDiscordChannelID)

	// POST opens a PR (DirectCommit: false) when replacing an existing Day-2 channel.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/channel/200000000000000002", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	assert.False(t, gh.lastPROpts.DirectCommit)
	assert.Contains(t, gh.lastPROpts.Files[synapseConfigPath], `system_channel_id: "200000000000000002"`)
	assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "system_channel: aerial-ops")
	assert.Equal(t, []byte("200000000000000002"), k8s.wizardState[discordDefaultChannelIDKey])
	assert.NotContains(t, inf.stored, discordDefaultChannelIDKey)
}

func TestServer_HandleSaveDiscordChannel_CSRFAndDirectCommitPolicy(t *testing.T) {
	t.Parallel()

	t.Run("rejects missing CSRF header without writes", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
		gh := &fakeGitHubApp{}
		fd := &fakeDiscord{channel: discordbot.ChannelInfo{ID: "200000000000000002", Name: "aerial-ops"}}
		s := NewServer(Deps{K8s: k8s, GitHubApp: gh, Discord: fd})
		s.storedDiscordBotToken = "tok-live"

		req := httptest.NewRequest(http.MethodPost, "/api/discord/channel/200000000000000002", http.NoBody)
		req.Host = "setup.lan:8090"
		req.Header.Set("Origin", "http://setup.lan:8090")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)

		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Empty(t, k8s.wizardState)
		assert.Empty(t, gh.lastPROpts.Files)
		assert.Empty(t, s.storedDiscordChannelID)
	})

	t.Run("rejects origin mismatch without writes", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
		gh := &fakeGitHubApp{}
		fd := &fakeDiscord{channel: discordbot.ChannelInfo{ID: "200000000000000002", Name: "aerial-ops"}}
		s := NewServer(Deps{K8s: k8s, GitHubApp: gh, Discord: fd})
		s.storedDiscordBotToken = "tok-live"

		req := newLocalReq(http.MethodPost, "/api/discord/channel/200000000000000002", nil)
		req.Header.Set("Origin", "https://evil.example.com")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)

		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Empty(t, k8s.wizardState)
		assert.Empty(t, gh.lastPROpts.Files)
		assert.Empty(t, s.storedDiscordChannelID)
	})

	t.Run("direct commit policy across modes and existing synapse config", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name            string
			mode            k8sboot.Mode
			existingSynapse string
			wantDirect      bool
		}{
			{
				name:            "first boot replaces existing channel with direct commit",
				mode:            k8sboot.ModeFirstBoot,
				existingSynapse: "github_owner: myorg\nsystem_channel_id: \"100000000000000001\"\n",
				wantDirect:      true,
			},
			{
				name:            "day2 sets unconfigured channel with direct commit",
				mode:            k8sboot.ModeDay2,
				existingSynapse: "github_owner: myorg\n",
				wantDirect:      true,
			},
			{
				name:            "day2 replaces invalid existing channel with direct commit",
				mode:            k8sboot.ModeDay2,
				existingSynapse: "github_owner: myorg\nsystem_channel_id: \"not-a-snowflake\"\n",
				wantDirect:      true,
			},
			{
				name:            "day2 replaces existing valid channel via PR",
				mode:            k8sboot.ModeDay2,
				existingSynapse: "github_owner: myorg\nsystem_channel_id: \"100000000000000001\"\n",
				wantDirect:      false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				gh := &fakeGitHubApp{
					existingFiles: map[string]string{
						synapseConfigPath: tc.existingSynapse,
						configYAMLPath:    "system_channel: old-channel\n",
					},
				}
				inf := &fakeInfisical{
					projectID: "proj-1",
					stored: map[string]string{
						"GITHUB_APP_PRIVATE_KEY": "pem-live",
						discordBotTokenKey:       "tok-live",
					},
				}
				k8s := &fakeK8s{
					modeInfo: k8sboot.ModeInfo{
						Mode:                 tc.mode,
						InfisicalProjectSlug: "aerial",
						ConfigRepoURL:        "https://github.com/myorg/aerial-config.git",
					},
					wizardState: map[string][]byte{
						"GITHUB_APP_ID":              []byte("42"),
						"GITHUB_APP_INSTALLATION_ID": []byte("77"),
					},
				}
				fd := &fakeDiscord{
					channel: discordbot.ChannelInfo{ID: "200000000000000002", Name: "aerial-ops"},
				}
				s := NewServer(Deps{K8s: k8s, Infisical: inf, GitHubApp: gh, Discord: fd})

				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/channel/200000000000000002", nil))
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, tc.wantDirect, gh.lastPROpts.DirectCommit)
				assert.Equal(t, []byte("200000000000000002"), k8s.wizardState[discordDefaultChannelIDKey])
			})
		}
	})

	t.Run("invalid channel id returns 400", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{Discord: &fakeDiscord{}})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/channel/bad", nil))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

func TestServer_HandleDiscordChannel_ConfigRepoSyncFailureSurfacesError(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			synapseConfigPath: "github_owner: myorg\nsystem_channel_id: \"100000000000000001\"\n",
			configYAMLPath:    "system_channel: old-channel\n",
		},
		prErr: errors.New("branch protection rejected direct commit"),
	}
	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "pem-live",
			discordBotTokenKey:       "tok-live",
		},
	}
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeDay2,
			InfisicalProjectSlug: "aerial",
			ConfigRepoURL:        "https://github.com/myorg/aerial-config.git",
		},
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("42"),
			"GITHUB_APP_INSTALLATION_ID": []byte("77"),
			discordDefaultChannelIDKey:   []byte("100000000000000001"),
		},
	}
	fd := &fakeDiscord{
		channel: discordbot.ChannelInfo{ID: "200000000000000002", Name: "aerial-ops"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		Infisical: inf,
		GitHubApp: gh,
		Discord:   fd,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/channel/200000000000000002", nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Equal(t, []byte("100000000000000001"), k8s.wizardState[discordDefaultChannelIDKey])
	assert.Empty(t, s.storedDiscordChannelID)
}

func TestServer_HandleDiscordVerify_Day2VerifyOnlyPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		mode           k8sboot.Mode
		infToken       string
		k8sToken       string
		cachedToken    string
		confirmReplace *bool
		wantPersist    bool
	}{
		{
			name:        "day2 with infisical token and omitted confirm_replace is verify-only",
			mode:        k8sboot.ModeDay2,
			infToken:    "tok-existing-inf",
			wantPersist: false,
		},
		{
			name:           "day2 with infisical token and confirm_replace false is verify-only",
			mode:           k8sboot.ModeDay2,
			infToken:       "tok-existing-inf",
			confirmReplace: new(false),
			wantPersist:    false,
		},
		{
			name:           "day2 with infisical token and confirm_replace true persists",
			mode:           k8sboot.ModeDay2,
			infToken:       "tok-existing-inf",
			confirmReplace: new(true),
			wantPersist:    true,
		},
		{
			name:        "day2 with k8s token only and omitted confirm_replace is verify-only",
			mode:        k8sboot.ModeDay2,
			k8sToken:    "tok-existing-k8s",
			wantPersist: false,
		},
		{
			name:        "day2 with cached token only and omitted confirm_replace is verify-only",
			mode:        k8sboot.ModeDay2,
			cachedToken: "tok-existing-mem",
			wantPersist: false,
		},
		{
			name:        "day2 with no existing token persists normally",
			mode:        k8sboot.ModeDay2,
			wantPersist: true,
		},
		{
			name:        "first boot with existing token persists normally",
			mode:        k8sboot.ModeFirstBoot,
			infToken:    "tok-existing-inf",
			k8sToken:    "tok-existing-k8s",
			cachedToken: "tok-existing-mem",
			wantPersist: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inf := &fakeInfisical{
				projectID: "proj-1",
				stored:    map[string]string{},
			}
			if tc.infToken != "" {
				inf.stored[discordBotTokenKey] = tc.infToken
			}
			k8s := &fakeK8s{
				modeInfo: k8sboot.ModeInfo{
					Mode:                 tc.mode,
					InfisicalProjectSlug: "aerial",
				},
			}
			if tc.k8sToken != "" {
				k8s.secrets = map[string][]byte{
					discordBotTokenKey: []byte(tc.k8sToken),
				}
			}
			fd := &fakeDiscord{
				id: discordbot.BotIdentity{ID: "999", Username: "CandidateBot"},
			}
			s := NewServer(Deps{
				K8s:       k8s,
				Infisical: inf,
				Discord:   fd,
			})
			existingBot := discordbot.BotIdentity{ID: "111", Username: "ExistingBot"}
			s.cachedDiscordBot = &existingBot
			s.cachedDiscordBotToken = tc.cachedToken
			s.storedDiscordBotToken = tc.cachedToken
			s.cachedDiscordChannels["cached-key"] = discordbot.ChannelInfo{ID: "100000000000000001", Name: "general"}

			body := map[string]any{"bot_token": "tok-candidate"}
			if tc.confirmReplace != nil {
				body["confirm_replace"] = *tc.confirmReplace
			}

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", body))
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), `"username":"CandidateBot"`)
			assert.Equal(t, "tok-candidate", fd.lastToken)

			if tc.wantPersist {
				assert.Equal(t, "tok-candidate", s.storedDiscordBotToken)
				assert.Equal(t, "CandidateBot", s.cachedDiscordBot.Username)
				assert.Equal(t, "tok-candidate", s.cachedDiscordBotToken)
				assert.Empty(t, s.cachedDiscordChannels)
				assert.Equal(t, []byte("tok-candidate"), k8s.secrets[discordBotTokenKey])
				assert.Equal(t, "tok-candidate", inf.stored[discordBotTokenKey])
				assert.NotEmpty(t, k8s.forceSyncCalls)
				return
			}
			assert.Equal(t, tc.cachedToken, s.storedDiscordBotToken)
			assert.Equal(t, "ExistingBot", s.cachedDiscordBot.Username)
			assert.Equal(t, tc.cachedToken, s.cachedDiscordBotToken)
			assert.Contains(t, s.cachedDiscordChannels, "cached-key")
			assert.Equal(t, tc.k8sToken, string(k8s.secrets[discordBotTokenKey]))
			assert.Equal(t, tc.infToken, inf.stored[discordBotTokenKey])
			assert.Empty(t, k8s.forceSyncCalls)
		})
	}
}

func TestServer_DiscordBotToken_OutOfBandInfisicalRotation(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			discordBotTokenKey: "tok-v1",
		},
	}
	fd := &fakeDiscord{
		id:      discordbot.BotIdentity{ID: "1", Username: "Aerial-v1"},
		channel: discordbot.ChannelInfo{ID: "100000000000000001", Name: "general"},
	}
	s := NewServer(Deps{
		Infisical: inf,
		Discord:   fd,
	})

	// Prime bot identity and channel caches with tok-v1.
	id1, ok := s.resolveDiscordBotIdentity(t.Context(), "proj-1")
	require.True(t, ok)
	assert.Equal(t, "Aerial-v1", id1.Username)
	_, err := s.lookupOrFetchDiscordChannel(t.Context(), "tok-v1", "100000000000000001")
	require.NoError(t, err)
	require.NotEmpty(t, s.cachedDiscordChannels)

	// Rotate DISCORD_BOT_TOKEN out-of-band in Infisical without restarting Server.
	inf.stored[discordBotTokenKey] = "tok-v2"
	fd.id = discordbot.BotIdentity{ID: "2", Username: "Aerial-v2"}

	tok := s.resolveStoredDiscordBotToken(t.Context(), "proj-1")
	assert.Equal(t, "tok-v2", tok)
	assert.Empty(t, s.cachedDiscordChannels)
	assert.Nil(t, s.cachedDiscordBot)

	id2, ok := s.resolveDiscordBotIdentity(t.Context(), "proj-1")
	require.True(t, ok)
	assert.Equal(t, "Aerial-v2", id2.Username)
}
