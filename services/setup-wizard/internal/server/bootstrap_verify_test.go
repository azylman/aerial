package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestHandleBootstrap_VerifyAppAccess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		verifyErr      error
		wantStatus     int
		wantK8sWritten bool
	}{
		{
			name:           "invalid credentials returns 400 with zero k8s writes",
			verifyErr:      errGitHubAppAuth,
			wantStatus:     http.StatusBadRequest,
			wantK8sWritten: false,
		},
		{
			name:           "upstream failure returns 502 with zero k8s writes",
			verifyErr:      errGitHubAppUpstream,
			wantStatus:     http.StatusBadGateway,
			wantK8sWritten: false,
		},
		{
			name:           "valid credentials proceeds to write secrets and flux",
			verifyErr:      nil,
			wantStatus:     http.StatusOK,
			wantK8sWritten: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{}
			srv := NewServer(Deps{
				K8s:       k8s,
				GitHubApp: &fakeGitHubApp{verifyErr: tc.verifyErr},
			})

			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
				"discord_bot_token":      "secret-discord-token",
				"config_repo_url":        "https://github.com/org/aerial-config.git",
				"github_app_id":          11,
				"github_installation_id": 22,
				"github_private_key_pem": "SECRET-PEM-KEY",
			}))

			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.NotContains(t, rec.Body.String(), "SECRET-PEM-KEY")
			assert.NotContains(t, rec.Body.String(), "secret-discord-token")
			if tc.wantK8sWritten {
				assert.NotNil(t, k8s.secrets)
				assert.Equal(t, "https://github.com/org/aerial-config.git", k8s.fluxRepo)
			} else {
				assert.Nil(t, k8s.secrets)
				assert.Empty(t, k8s.fluxRepo)
			}
		})
	}
}

func closeHijackedConn(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

func newVerifyAppStub(t *testing.T, mintStatus, repoStatus int, closeMint, closeRepo, rateLimitRepo bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/22/access_tokens":
			if closeMint {
				closeHijackedConn(w)
				return
			}
			w.WriteHeader(mintStatus)
			if mintStatus == http.StatusCreated {
				_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`))
			}
		case "/repos/org/aerial-config":
			if closeRepo {
				closeHijackedConn(w)
				return
			}
			if rateLimitRepo {
				w.Header().Set("X-Ratelimit-Remaining", "0")
			}
			w.WriteHeader(repoStatus)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDefaultGitHubAppClient_VerifyAppAccess(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	validPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))

	tests := []struct {
		name          string
		pem           string
		mintStatus    int
		repoStatus    int
		closeMint     bool
		closeRepo     bool
		rateLimitRepo bool
		wantErr       error
	}{
		{
			name:    "invalid pem fails with auth error",
			pem:     "not-a-pem",
			wantErr: errGitHubAppAuth,
		},
		{
			name:       "mint 401 fails with auth error",
			pem:        validPEM,
			mintStatus: http.StatusUnauthorized,
			wantErr:    errGitHubAppAuth,
		},
		{
			name:       "mint 429 fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusTooManyRequests,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:       "mint 503 fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusServiceUnavailable,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:      "unreachable mint endpoint fails with upstream error",
			pem:       validPEM,
			closeMint: true,
			wantErr:   errGitHubAppUpstream,
		},
		{
			name:       "repo 404 fails with auth error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusNotFound,
			wantErr:    errGitHubAppAuth,
		},
		{
			name:       "repo 429 fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusTooManyRequests,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:          "repo 403 rate limit fails with upstream error",
			pem:           validPEM,
			mintStatus:    http.StatusCreated,
			repoStatus:    http.StatusForbidden,
			rateLimitRepo: true,
			wantErr:       errGitHubAppUpstream,
		},
		{
			name:       "repo 503 fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusServiceUnavailable,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:       "closed repo check fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			closeRepo:  true,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:       "valid token and 200 repo check succeeds",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			wantErr:    nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ghStub := newVerifyAppStub(t, tc.mintStatus, tc.repoStatus, tc.closeMint, tc.closeRepo, tc.rateLimitRepo)
			client := defaultGitHubAppClient{
				apiBaseURL: ghStub.URL,
				httpClient: ghStub.Client(),
			}
			gotErr := client.VerifyAppAccess(t.Context(), githubapp.ConfigPROptions{
				AppID:          11,
				InstallationID: 22,
				PrivateKeyPEM:  tc.pem,
				Owner:          "org",
				Repo:           "aerial-config",
			})
			if tc.wantErr == nil {
				assert.NoError(t, gotErr)
				return
			}
			require.Error(t, gotErr)
			assert.ErrorIs(t, gotErr, tc.wantErr)
			assert.NotContains(t, gotErr.Error(), tc.pem)
		})
	}
}

func TestServer_VerifiedDiscordTokenPersistsAcrossStatusAndBootstrap(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
	}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 12, HTMLURL: "https://github.com/o/r/pull/12"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
		Discord: &fakeDiscord{
			id: discordbot.BotIdentity{
				ID:            "123",
				Username:      "aerial_bot",
				SuggestedName: "Aerial",
				InviteURL:     discordbot.BuildInviteURL("123"),
			},
		},
	})
	h := s.Handler()

	// Verify Discord bot token first.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "  verified-tok-123  "}))
	require.Equal(t, http.StatusOK, rec.Code)

	// GET /api/status in First-Boot mode (Infisical == nil) must report DISCORD_BOT_TOKEN: true.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var statusResp struct {
		Mode           k8sboot.Mode    `json:"mode"`
		ConfiguredKeys map[string]bool `json:"configured_keys"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &statusResp))
	assert.Equal(t, k8sboot.ModeFirstBoot, statusResp.Mode)
	assert.True(t, statusResp.ConfiguredKeys["DISCORD_BOT_TOKEN"])

	// POST /api/bootstrap with empty discord_bot_token falls back to the verified token.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "",
		"config_repo_url":        "https://github.com/o/r.git",
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []byte("verified-tok-123"), k8s.secrets["DISCORD_BOT_TOKEN"])
}

type fakeInfisicalWithRead struct {
	fakeInfisical

	values map[string]string
	getErr error
}

func (f *fakeInfisicalWithRead) GetSecret(_ context.Context, _, _, key string) (string, bool, error) {
	if f.getErr != nil {
		return "", false, f.getErr
	}
	v, ok := f.values[key]
	return v, ok, nil
}

type fakeHaro struct {
	inboxCalls            int
	clusterCalls          int
	lastMorningBrief      haroclient.MorningBriefOptions
	lastWeekAhead         haroclient.WeekAheadOptions
	lastLovedOnes         haroclient.RoutineScheduleOptions
	lastHouseholdProjects haroclient.RoutineScheduleOptions
	lastProactiveRoutines haroclient.RoutineScheduleOptions
	seedCalls             int
	lastSeedOpts          haroclient.RoutineScheduleOptions
	lastAlreadySeeded     map[string]bool
	seedErr               error
	socialCalls           int
	lastSocialOpts        haroclient.SocialWatchOptions
	defaultChannelID      string
	defaultChannelErr     error
	err                   error
}

func (f *fakeHaro) ProvisionInboxHeartbeat(_ context.Context, _ haroclient.GoogleHeartbeatOptions) error {
	f.inboxCalls++
	return f.err
}

func (f *fakeHaro) ProvisionClusterTelemetryHeartbeat(_ context.Context, _ haroclient.ClusterHeartbeatOptions) error {
	f.clusterCalls++
	return f.err
}

func (f *fakeHaro) ProvisionMorningBrief(_ context.Context, opts haroclient.MorningBriefOptions) error {
	f.lastMorningBrief = opts
	return f.err
}

func (f *fakeHaro) ProvisionWeekAhead(_ context.Context, opts haroclient.WeekAheadOptions) error {
	f.lastWeekAhead = opts
	return f.err
}

func (f *fakeHaro) ProvisionLovedOnesOccasions(_ context.Context, opts haroclient.RoutineScheduleOptions) error {
	f.lastLovedOnes = opts
	return f.err
}

func (f *fakeHaro) ProvisionHouseholdProjects(_ context.Context, opts haroclient.RoutineScheduleOptions) error {
	f.lastHouseholdProjects = opts
	return f.err
}

func (f *fakeHaro) ProvisionProactiveRoutines(_ context.Context, opts haroclient.RoutineScheduleOptions) error {
	f.lastProactiveRoutines = opts
	return f.err
}

func (f *fakeHaro) SeedNewProactiveRoutines(_ context.Context, opts haroclient.RoutineScheduleOptions, alreadySeeded map[string]bool) ([]string, error) {
	f.seedCalls++
	f.lastSeedOpts = opts
	f.lastAlreadySeeded = maps.Clone(alreadySeeded)
	if f.seedErr != nil {
		return nil, f.seedErr
	}
	if f.err != nil {
		return nil, f.err
	}
	var seeded []string
	for _, key := range haroclient.BuiltinProactiveRoutineKeys() {
		if !alreadySeeded[key] {
			seeded = append(seeded, key)
		}
	}
	return seeded, nil
}

func (f *fakeHaro) ProvisionSocialEventWatches(_ context.Context, opts haroclient.SocialWatchOptions) error {
	f.socialCalls++
	f.lastSocialOpts = opts
	return f.err
}

func (f *fakeHaro) DefaultChannelID(_ context.Context) (string, error) {
	if f.defaultChannelErr != nil {
		return "", f.defaultChannelErr
	}
	return f.defaultChannelID, f.err
}

func TestServer_Day2StatusHydratesDiscordBotAndRepo(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisicalWithRead{
		values: map[string]string{"DISCORD_BOT_TOKEN": "day2-stored-discord-token-xyz"},
	}
	inf.projectID = "proj-1"
	inf.stored = map[string]string{"DISCORD_BOT_TOKEN": "day2-stored-discord-token-xyz"}
	intentEnabled := true
	disc := &fakeDiscord{
		id: discordbot.BotIdentity{
			ID:                   "999",
			Username:             "Suletta",
			AvatarURL:            "https://cdn.discordapp.com/avatars/999/abc.png",
			SuggestedName:        "Suletta",
			InviteURL:            discordbot.BuildInviteURL("999"),
			MessageContentIntent: &intentEnabled,
		},
	}
	s := NewServer(Deps{
		K8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{
				Mode:                 k8sboot.ModeDay2,
				HasSecretStore:       true,
				HasGitRepository:     true,
				InfisicalProjectSlug: "aerial",
				ConfigRepoURL:        "https://github.com/org/aerial-config.git",
			},
		},
		Infisical: inf,
		Discord:   disc,
	})
	h := s.Handler()

	// First status call hydrates discord_bot from Infisical and caches it.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "day2-stored-discord-token-xyz")

	var statusResp struct {
		Mode       k8sboot.Mode            `json:"mode"`
		ModeInfo   k8sboot.ModeInfo        `json:"mode_info"`
		DiscordBot *discordbot.BotIdentity `json:"discord_bot"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &statusResp))
	assert.Equal(t, k8sboot.ModeDay2, statusResp.Mode)
	assert.Equal(t, "https://github.com/org/aerial-config.git", statusResp.ModeInfo.ConfigRepoURL)
	require.NotNil(t, statusResp.DiscordBot)
	assert.Equal(t, "Suletta", statusResp.DiscordBot.Username)
	assert.Equal(t, "https://cdn.discordapp.com/avatars/999/abc.png", statusResp.DiscordBot.AvatarURL)
	assert.Equal(t, "day2-stored-discord-token-xyz", disc.lastToken)

	// Second status call serves cached bot identity without re-calling VerifyBotToken.
	disc.err = errors.New("should not re-verify cached identity")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	var statusResp2 struct {
		DiscordBot *discordbot.BotIdentity `json:"discord_bot"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &statusResp2))
	require.NotNil(t, statusResp2.DiscordBot)
	assert.Equal(t, "Suletta", statusResp2.DiscordBot.Username)

	// POST /api/discord/verify with empty bot_token re-verifies the stored token.
	disc.err = nil
	disc.lastToken = ""
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": ""}))
	require.Equal(t, http.StatusOK, rec3.Code)
	assert.Contains(t, rec3.Body.String(), `"username":"Suletta"`)
	assert.Equal(t, "day2-stored-discord-token-xyz", disc.lastToken)
}

func TestServer_Day2StatusDiscordIntentCachePolicy(t *testing.T) {
	t.Parallel()

	boolPtr := func(v bool) *bool { return &v }

	tests := []struct {
		name          string
		initialIntent *bool
	}{
		{
			name:          "bypasses cache when message content intent is false",
			initialIntent: boolPtr(false),
		},
		{
			name:          "bypasses cache when message content intent is nil",
			initialIntent: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inf := &fakeInfisicalWithRead{
				values: map[string]string{"DISCORD_BOT_TOKEN": "day2-intent-token"},
			}
			inf.projectID = "proj-1"
			inf.stored = map[string]string{"DISCORD_BOT_TOKEN": "day2-intent-token"}
			disc := &fakeDiscord{
				id: discordbot.BotIdentity{
					ID:                   "999",
					Username:             "Suletta",
					MessageContentIntent: tc.initialIntent,
				},
			}
			s := NewServer(Deps{
				K8s: &fakeK8s{
					modeInfo: k8sboot.ModeInfo{
						Mode:                 k8sboot.ModeDay2,
						HasSecretStore:       true,
						InfisicalProjectSlug: "aerial",
					},
				},
				Infisical: inf,
				Discord:   disc,
			})
			h := s.Handler()

			rec1 := httptest.NewRecorder()
			h.ServeHTTP(rec1, newLocalReq(http.MethodGet, "/api/status", nil))
			require.Equal(t, http.StatusOK, rec1.Code)
			require.Equal(t, "day2-intent-token", disc.lastToken)

			// Flip intent to true on the upstream mock; cache must be bypassed.
			disc.lastToken = ""
			disc.id.MessageContentIntent = boolPtr(true)
			rec2 := httptest.NewRecorder()
			h.ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/status", nil))
			require.Equal(t, http.StatusOK, rec2.Code)

			var resp2 struct {
				DiscordBot *discordbot.BotIdentity `json:"discord_bot"`
			}
			require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp2))
			require.NotNil(t, resp2.DiscordBot)
			require.NotNil(t, resp2.DiscordBot.MessageContentIntent)
			assert.True(t, *resp2.DiscordBot.MessageContentIntent)
			assert.Equal(t, "day2-intent-token", disc.lastToken)

			// Now that intent is true, a third call must serve from cache without hitting VerifyBotToken.
			disc.lastToken = ""
			disc.err = errors.New("should serve enabled intent from cache")
			rec3 := httptest.NewRecorder()
			h.ServeHTTP(rec3, newLocalReq(http.MethodGet, "/api/status", nil))
			require.Equal(t, http.StatusOK, rec3.Code)
			assert.Empty(t, disc.lastToken)
		})
	}
}

func TestServer_Day2StatusOmitsDiscordBotOnVerifyError(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisicalWithRead{
		values: map[string]string{"DISCORD_BOT_TOKEN": "bad-token"},
	}
	inf.projectID = "proj-1"
	inf.stored = map[string]string{"DISCORD_BOT_TOKEN": "bad-token"}
	disc := &fakeDiscord{err: errors.New("discord unreachable")}
	s := NewServer(Deps{
		K8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"},
		},
		Infisical: inf,
		Discord:   disc,
	})
	h := s.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"discord_bot"`)
	assert.Equal(t, "bad-token", disc.lastToken)

	// Subsequent status poll within the failure cache TTL skips VerifyBotToken and still omits discord_bot.
	disc.err = nil
	disc.id = discordbot.BotIdentity{ID: "999", Username: "Suletta"}
	disc.lastToken = ""
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.NotContains(t, rec2.Body.String(), `"discord_bot"`)
	assert.Empty(t, disc.lastToken)
}

func TestServer_DiscordVerifyFallsBackToInfisicalToken(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisicalWithRead{
		values: map[string]string{"DISCORD_BOT_TOKEN": "stored-in-infisical-only"},
	}
	inf.projectID = "proj-1"
	inf.stored = map[string]string{"DISCORD_BOT_TOKEN": "stored-in-infisical-only"}

	disc := &fakeDiscord{
		id: discordbot.BotIdentity{ID: "777", Username: "Suletta"},
	}
	s := NewServer(Deps{
		K8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"},
		},
		Infisical: inf,
		Discord:   disc,
	})

	// Calling POST /api/discord/verify with empty bot_token before /api/status resolves the token from Infisical.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": ""}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"username":"Suletta"`)
	assert.Equal(t, "stored-in-infisical-only", disc.lastToken)

	// Missing Infisical secret passes an empty token to VerifyBotToken.
	infEmpty := &fakeInfisicalWithRead{values: map[string]string{}}
	infEmpty.projectID = "proj-1"
	discEmpty := &fakeDiscord{err: errors.New("bot token is required"), lastToken: "sentinel"}
	sEmpty := NewServer(Deps{
		K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"}},
		Infisical: infEmpty,
		Discord:   discEmpty,
	})
	recEmpty := httptest.NewRecorder()
	sEmpty.Handler().ServeHTTP(recEmpty, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": ""}))
	require.Equal(t, http.StatusBadRequest, recEmpty.Code)
	assert.Empty(t, discEmpty.lastToken)

	// Infisical client without GetSecret passes an empty token cleanly.
	discNoRead := &fakeDiscord{err: errors.New("bot token is required"), lastToken: "sentinel"}
	sNoRead := NewServer(Deps{
		Infisical: &fakeInfisical{projectID: "proj-1"},
		Discord:   discNoRead,
	})
	recNoRead := httptest.NewRecorder()
	sNoRead.Handler().ServeHTTP(recNoRead, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": ""}))
	require.Equal(t, http.StatusBadRequest, recNoRead.Code)
	assert.Empty(t, discNoRead.lastToken)
}

func TestHandleDiscordChannel_Statuses(t *testing.T) {
	t.Parallel()

	const secretToken = "secret-discord-bot-token-xyz"
	const validChannelID = "123456789012345678"

	tests := []struct {
		name           string
		nilDiscord     bool
		verifyToken    string
		channelID      string
		channelErr     error
		wantStatus     int
		wantErrContain string
	}{
		{
			name:           "503 when discord client not configured",
			nilDiscord:     true,
			channelID:      validChannelID,
			wantStatus:     http.StatusServiceUnavailable,
			wantErrContain: "discord client not configured",
		},
		{
			name:           "400 when channel id invalid",
			verifyToken:    secretToken,
			channelID:      "not-a-snowflake",
			wantStatus:     http.StatusBadRequest,
			wantErrContain: "17-20 digits",
		},
		{
			name:           "409 when bot token not configured",
			channelID:      validChannelID,
			wantStatus:     http.StatusConflict,
			wantErrContain: "verified before resolving channels",
		},
		{
			name:           "403 when bot lacks access",
			verifyToken:    secretToken,
			channelID:      validChannelID,
			channelErr:     discordbot.ErrChannelForbidden,
			wantStatus:     http.StatusForbidden,
			wantErrContain: "lacks access",
		},
		{
			name:           "404 when channel not found",
			verifyToken:    secretToken,
			channelID:      validChannelID,
			channelErr:     discordbot.ErrChannelNotFound,
			wantStatus:     http.StatusNotFound,
			wantErrContain: "not found",
		},
		{
			name:           "502 on upstream discord error",
			verifyToken:    secretToken,
			channelID:      validChannelID,
			channelErr:     errors.New("discord upstream timeout"),
			wantStatus:     http.StatusBadGateway,
			wantErrContain: "upstream timeout",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var disc DiscordClient
			if !tc.nilDiscord {
				disc = &fakeDiscord{
					id:         discordbot.BotIdentity{ID: "999", Username: "Aerial"},
					channelErr: tc.channelErr,
				}
			}
			s := NewServer(Deps{Discord: disc})
			h := s.Handler()

			if tc.verifyToken != "" {
				vrec := httptest.NewRecorder()
				h.ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": tc.verifyToken}))
				require.Equal(t, http.StatusOK, vrec.Code)
			}

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/discord/channel/"+tc.channelID, nil))
			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.Contains(t, rec.Body.String(), tc.wantErrContain)
			assert.NotContains(t, rec.Body.String(), secretToken)
		})
	}
}

func TestHandleDiscordChannel_CacheAndInvalidationOnTokenChange(t *testing.T) {
	t.Parallel()

	const channelID = "123456789012345678"
	disc := &fakeDiscord{
		id: discordbot.BotIdentity{ID: "999", Username: "Aerial"},
		channel: discordbot.ChannelInfo{
			ID:        channelID,
			Name:      "suletta-dev",
			GuildID:   "987654321098765432",
			GuildName: "My Server",
		},
	}
	s := NewServer(Deps{Discord: disc})
	h := s.Handler()

	// Verify initial token A.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "token-a"}))
	require.Equal(t, http.StatusOK, rec.Code)

	// First lookup calls DiscordClient and caches result.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, newLocalReq(http.MethodGet, "/api/discord/channel/"+channelID, nil))
	require.Equal(t, http.StatusOK, rec1.Code)
	assert.Equal(t, 1, disc.channelCalls)
	assert.JSONEq(t, `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432","guild_name":"My Server"}`, rec1.Body.String())

	// Second lookup serves cached ChannelInfo without calling DiscordClient again.
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/discord/channel/"+channelID, nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Equal(t, 1, disc.channelCalls)
	assert.JSONEq(t, `{"id":"123456789012345678","name":"suletta-dev","guild_id":"987654321098765432","guild_name":"My Server"}`, rec2.Body.String())

	// Verify new token B; cache must be invalidated.
	disc.channel = discordbot.ChannelInfo{
		ID:   channelID,
		Name: "renamed-channel",
	}
	recVerifyB := httptest.NewRecorder()
	h.ServeHTTP(recVerifyB, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "token-b"}))
	require.Equal(t, http.StatusOK, recVerifyB.Code)

	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, newLocalReq(http.MethodGet, "/api/discord/channel/"+channelID, nil))
	require.Equal(t, http.StatusOK, rec3.Code)
	assert.Equal(t, 2, disc.channelCalls)
	assert.Equal(t, "token-b", disc.lastToken)
	assert.JSONEq(t, `{"id":"123456789012345678","name":"renamed-channel"}`, rec3.Body.String())
}

func TestServer_BootstrapConfigChannels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		systemChannelID string
		discordInfo     discordbot.ChannelInfo
		discordErr      error
		wantChannelKey  string
	}{
		{
			name:            "resolves channel name and writes default-deny config",
			systemChannelID: "123456789012345678",
			discordInfo:     discordbot.ChannelInfo{ID: "123456789012345678", Name: "aerial-dev"},
			wantChannelKey:  "aerial-dev",
		},
		{
			name:            "falls back to raw channel ID when ResolveChannel fails",
			systemChannelID: "123456789012345678",
			discordErr:      errors.New("discord unavailable"),
			wantChannelKey:  "123456789012345678",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &fakeGitHubApp{
				pr: githubapp.PRResult{Number: 88, HTMLURL: "https://github.com/o/r/pull/88"},
			}
			s := NewServer(Deps{
				K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}},
				GitHubApp: gh,
				Discord: &fakeDiscord{
					channel:    tc.discordInfo,
					channelErr: tc.discordErr,
				},
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
				"discord_bot_token":      "bot-tok",
				"system_channel_id":      tc.systemChannelID,
				"config_repo_url":        "https://github.com/o/r",
				"github_app_id":          101,
				"github_installation_id": 202,
				"github_private_key_pem": "PEM",
			}))
			require.Equal(t, http.StatusOK, rec.Code)

			patchedCfg := gh.lastPROpts.Files[configYAMLPath]
			var parsed struct {
				SystemChannel string                    `yaml:"system_channel"`
				Channels      map[string]map[string]any `yaml:"channels"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(patchedCfg), &parsed))
			assert.Equal(t, tc.wantChannelKey, parsed.SystemChannel)
			assert.Equal(t, map[string]any{"mode": "ignore"}, parsed.Channels["default"])
			assert.Equal(t, map[string]any{
				"mode":        "channel",
				"wake_mode":   "mention",
				"ignore_bots": true,
			}, parsed.Channels[tc.wantChannelKey])
		})
	}
}

func TestServer_StatusHydratesDiscordChannelFromLookupAndBootstrap(t *testing.T) {
	t.Parallel()

	const channelID = "123456789012345678"

	// 1. Channel lookup persists to memory + K8s wizard state (not Infisical) and hydrates /api/status from cache.
	inf := &fakeInfisicalWithRead{values: map[string]string{}}
	inf.projectID = "proj-1"
	lookupK8s := &fakeK8s{}
	disc := &fakeDiscord{
		id: discordbot.BotIdentity{ID: "999", Username: "Aerial"},
		channel: discordbot.ChannelInfo{
			ID:        channelID,
			Name:      "aerial-dev",
			GuildID:   "987654321098765432",
			GuildName: "Homelab",
		},
	}
	s := NewServer(Deps{
		K8s:                lookupK8s,
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		Discord:            disc,
	})
	h := s.Handler()

	vrec := httptest.NewRecorder()
	h.ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-1"}))
	require.Equal(t, http.StatusOK, vrec.Code)

	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, newLocalReq(http.MethodGet, "/api/discord/channel/"+channelID, nil))
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Empty(t, lookupK8s.wizardState)

	crec := httptest.NewRecorder()
	h.ServeHTTP(crec, newLocalReq(http.MethodPost, "/api/discord/channel/"+channelID, nil))
	require.Equal(t, http.StatusOK, crec.Code)
	assert.Equal(t, []byte(channelID), lookupK8s.wizardState[discordDefaultChannelIDKey])
	assert.NotContains(t, inf.stored, discordDefaultChannelIDKey)

	disc.channelErr = errors.New("should serve cached channel")
	srec := httptest.NewRecorder()
	h.ServeHTTP(srec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, srec.Code)
	var statusResp struct {
		DiscordChannel *discordbot.ChannelInfo `json:"discord_channel"`
	}
	require.NoError(t, json.Unmarshal(srec.Body.Bytes(), &statusResp))
	require.NotNil(t, statusResp.DiscordChannel)
	assert.Equal(t, channelID, statusResp.DiscordChannel.ID)
	assert.Equal(t, "aerial-dev", statusResp.DiscordChannel.Name)
	assert.Equal(t, "Homelab", statusResp.DiscordChannel.GuildName)
	assert.Equal(t, 1, disc.channelCalls)

	// 2. Bootstrap with valid snowflake system_channel_id persists to K8s wizard state + memory (not Infisical).
	bootInf := &fakeInfisicalWithRead{values: map[string]string{}}
	bootInf.projectID = "proj-1"
	bootK8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
	bootSrv := NewServer(Deps{
		K8s:                bootK8s,
		Infisical:          bootInf,
		InfisicalProjectID: "proj-1",
		GitHubApp:          &fakeGitHubApp{pr: githubapp.PRResult{Number: 10}},
		Discord: &fakeDiscord{
			channel: discordbot.ChannelInfo{ID: channelID, Name: "aerial-dev"},
		},
	})
	brec := httptest.NewRecorder()
	bootSrv.Handler().ServeHTTP(brec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "bot-tok",
		"system_channel_id":      channelID,
		"config_repo_url":        "https://github.com/o/r",
		"github_app_id":          11,
		"github_installation_id": 22,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, brec.Code)
	assert.Equal(t, []byte(channelID), bootK8s.wizardState[discordDefaultChannelIDKey])
	assert.NotContains(t, bootInf.stored, discordDefaultChannelIDKey)
}

func TestServer_StatusHydratesDiscordChannelFallbacks(t *testing.T) {
	t.Parallel()

	const infChannelID = "111111111111111111"
	const haroChannelID = "222222222222222222"

	// 1. Hydrates from Infisical DISCORD_DEFAULT_CHANNEL_ID and resolves via Discord.
	inf := &fakeInfisicalWithRead{
		values: map[string]string{
			"DISCORD_BOT_TOKEN":        "tok-inf",
			discordDefaultChannelIDKey: infChannelID,
		},
	}
	inf.projectID = "proj-1"
	inf.stored = map[string]string{"DISCORD_BOT_TOKEN": "tok-inf"}
	disc := &fakeDiscord{
		id:      discordbot.BotIdentity{ID: "999", Username: "Aerial"},
		channel: discordbot.ChannelInfo{ID: infChannelID, Name: "ops-alerts"},
	}
	s := NewServer(Deps{
		K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"}},
		Infisical: inf,
		Discord:   disc,
		Haro:      &fakeHaro{defaultChannelID: haroChannelID},
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var resp1 struct {
		DiscordChannel *discordbot.ChannelInfo `json:"discord_channel"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp1))
	require.NotNil(t, resp1.DiscordChannel)
	assert.Equal(t, infChannelID, resp1.DiscordChannel.ID)
	assert.Equal(t, "ops-alerts", resp1.DiscordChannel.Name)

	// 2. Falls back to Haro.DefaultChannelID when Infisical lacks DISCORD_DEFAULT_CHANNEL_ID,
	// and falls back to ChannelInfo{ID} if Discord.ResolveChannel fails.
	infNoChannel := &fakeInfisicalWithRead{
		values: map[string]string{"DISCORD_BOT_TOKEN": "tok-haro"},
	}
	infNoChannel.projectID = "proj-1"
	infNoChannel.stored = map[string]string{"DISCORD_BOT_TOKEN": "tok-haro"}
	s2 := NewServer(Deps{
		K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"}},
		Infisical: infNoChannel,
		Discord: &fakeDiscord{
			id:         discordbot.BotIdentity{ID: "999", Username: "Aerial"},
			channelErr: errors.New("discord timeout"),
		},
		Haro: &fakeHaro{defaultChannelID: haroChannelID},
	})
	rec2 := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec2, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec2.Code)
	var resp2 struct {
		DiscordChannel *discordbot.ChannelInfo `json:"discord_channel"`
	}
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &resp2))
	require.NotNil(t, resp2.DiscordChannel)
	assert.Equal(t, haroChannelID, resp2.DiscordChannel.ID)
	assert.Empty(t, resp2.DiscordChannel.Name)

	// 3. Falls back to ChannelInfo{ID} when no Discord token or client is available.
	s3 := NewServer(Deps{
		Haro: &fakeHaro{defaultChannelID: haroChannelID},
	})
	rec3 := httptest.NewRecorder()
	s3.Handler().ServeHTTP(rec3, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec3.Code)
	var resp3 struct {
		DiscordChannel *discordbot.ChannelInfo `json:"discord_channel"`
	}
	require.NoError(t, json.Unmarshal(rec3.Body.Bytes(), &resp3))
	require.NotNil(t, resp3.DiscordChannel)
	assert.Equal(t, haroChannelID, resp3.DiscordChannel.ID)
}

func TestHandleDiscordVerify_SeedsInfisicalToken(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisicalWithRead{values: map[string]string{}}
	inf.projectID = "proj-1"
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		Discord: &fakeDiscord{
			id: discordbot.BotIdentity{ID: "123", Username: "Aerial"},
		},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{
		"bot_token": "  verified-discord-token-abc  ",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "verified-discord-token-abc", inf.stored["DISCORD_BOT_TOKEN"])
}

func TestHandleBootstrap_HydratesDiscordTokenFromInfisical(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisicalWithRead{
		values: map[string]string{"DISCORD_BOT_TOKEN": "infisical-persisted-token-xyz"},
	}
	inf.projectID = "proj-1"
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeFirstBoot,
			InfisicalProjectSlug: "aerial",
		},
	}
	s := NewServer(Deps{
		K8s:                k8s,
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubApp:          &fakeGitHubApp{pr: githubapp.PRResult{Number: 15, HTMLURL: "https://github.com/o/r/pull/15"}},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "",
		"config_repo_url":        "https://github.com/o/r.git",
		"github_app_id":          11,
		"github_installation_id": 22,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1, k8s.deleteBootstrapCalls)
	assert.Empty(t, k8s.secrets)
	assert.Equal(t, "infisical-persisted-token-xyz", inf.stored["DISCORD_BOT_TOKEN"])
}

func TestDefaultGitHubAppClient_CachesInstallationToken(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	var mintCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/22/access_tokens":
			mintCalls.Add(1)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_cached_token","expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config":
			assert.Equal(t, "Bearer ghs_cached_token", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config/contents/config.yaml":
			assert.Equal(t, "Bearer ghs_cached_token", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			encoded := base64.StdEncoding.EncodeToString([]byte("timezone: UTC\n"))
			_, _ = w.Write([]byte(`{"content":"` + encoded + `","encoding":"base64"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config/contents/k8s/cluster-overrides.yaml":
			assert.Equal(t, "Bearer ghs_cached_token", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config/git/ref/heads/main":
			assert.Equal(t, "Bearer ghs_cached_token", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config/git/commits/base-sha-1":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"tree":{"sha":"tree-sha-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/aerial-config/git/trees":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sha":"tree-sha-2"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/aerial-config/git/commits":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sha":"commit-sha-2"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/org/aerial-config/git/refs/heads/main":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"commit-sha-2"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newDefaultGitHubAppClient(srv.Client())
	client.apiBaseURL = srv.URL

	opts := githubapp.ConfigPROptions{
		AppID:          11,
		InstallationID: 22,
		PrivateKeyPEM:  string(pemBytes),
		Owner:          "org",
		Repo:           "aerial-config",
		BaseBranch:     "main",
		Branch:         "setup/bootstrap",
		Title:          "Bootstrap config",
		DirectCommit:   true,
		Files:          map[string]string{"config.yaml": "timezone: America/Los_Angeles\n"},
	}

	require.NoError(t, client.VerifyAppAccess(t.Context(), opts))

	content, exists, err := client.ReadFile(t.Context(), opts, "config.yaml")
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, "timezone: UTC\n", content)

	_, exists, err = client.ReadFile(t.Context(), opts, "k8s/cluster-overrides.yaml")
	require.NoError(t, err)
	assert.False(t, exists)

	pr, err := client.CreateConfigPR(t.Context(), opts)
	require.NoError(t, err)
	assert.True(t, pr.DirectCommit)

	assert.Equal(t, int32(1), mintCalls.Load())
}

func TestHandleBootstrap_AdminUserAutoPopulation(t *testing.T) {
	t.Parallel()

	const botOwnerID = "111222333444555666"
	const explicitAdminID = "999888777666555444"

	tests := []struct {
		name           string
		reqAdminUser   string
		preVerifyBot   bool
		discordErr     error
		wantAdminUsers []string
		wantVerifyCall bool
	}{
		{
			name:           "omitted admin_user auto-populates from bot owner",
			wantAdminUsers: []string{botOwnerID},
			wantVerifyCall: true,
		},
		{
			name:           "explicit admin_user takes precedence over bot owner",
			reqAdminUser:   explicitAdminID,
			wantAdminUsers: []string{explicitAdminID},
			wantVerifyCall: false,
		},
		{
			name:           "reuses cached bot identity without re-verifying",
			preVerifyBot:   true,
			wantAdminUsers: []string{botOwnerID},
			wantVerifyCall: false,
		},
		{
			name:           "lookup failure does not fail bootstrap",
			discordErr:     errors.New("discord unavailable"),
			wantAdminUsers: nil,
			wantVerifyCall: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gh := &fakeGitHubApp{
				pr: githubapp.PRResult{Number: 91, HTMLURL: "https://github.com/o/r/pull/91"},
			}
			disc := &fakeDiscord{
				id: discordbot.BotIdentity{
					ID:       "123",
					Username: "aerial_bot",
					OwnerID:  botOwnerID,
				},
				err: tc.discordErr,
			}
			s := NewServer(Deps{
				K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}},
				GitHubApp: gh,
				Discord:   disc,
			})
			h := s.Handler()

			if tc.preVerifyBot {
				vrec := httptest.NewRecorder()
				h.ServeHTTP(vrec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{
					"bot_token": "bot-tok",
				}))
				require.Equal(t, http.StatusOK, vrec.Code)
				assert.NotContains(t, vrec.Body.String(), botOwnerID)
				disc.err = errors.New("should reuse cached bot identity")
				disc.lastToken = ""
			}

			body := map[string]any{
				"discord_bot_token":      "bot-tok",
				"config_repo_url":        "https://github.com/o/r",
				"github_app_id":          101,
				"github_installation_id": 202,
				"github_private_key_pem": "PEM",
			}
			if tc.reqAdminUser != "" {
				body["admin_user"] = tc.reqAdminUser
			}

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", body))
			require.Equal(t, http.StatusOK, rec.Code)

			patchedCfg := gh.lastPROpts.Files[configYAMLPath]
			var parsed struct {
				AdminUsers []string `yaml:"admin_users"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(patchedCfg), &parsed))
			assert.Equal(t, tc.wantAdminUsers, parsed.AdminUsers)
			if tc.wantVerifyCall {
				assert.Equal(t, "bot-tok", disc.lastToken)
			} else {
				assert.Empty(t, disc.lastToken)
			}
		})
	}
}

func TestHandleBootstrap_EmptyRepoRetrySucceeds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		readErr   error
		prErr     error
		wantError string
	}{
		{
			name:      "read file 409 leaves cluster in first boot for retry",
			readErr:   errors.New("repository is empty while reading k8s/cluster-overrides.yaml (status 409); initialize the repository with an initial commit and retry"),
			wantError: "status 409",
		},
		{
			name:      "create config pr 409 leaves cluster in first boot for retry",
			prErr:     errors.New("repository is empty or branch \"main\" has no commits yet (status 409)"),
			wantError: "status 409",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
			gh := &fakeGitHubApp{
				readErr: tc.readErr,
				prErr:   tc.prErr,
				pr:      githubapp.PRResult{Number: 12, HTMLURL: "https://github.com/org/aerial-config/pull/12"},
				existingFiles: map[string]string{
					clusterOverridesPath: "metadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/org/aerial-config.git\n",
				},
			}
			srv := NewServer(Deps{K8s: k8s, GitHubApp: gh})
			h := srv.Handler()

			payload := map[string]any{
				"discord_bot_token":      "secret-discord-token",
				"config_repo_url":        "https://github.com/org/aerial-config.git",
				"github_app_id":          11,
				"github_installation_id": 22,
				"github_private_key_pem": "SECRET-PEM-KEY",
			}

			// First attempt fails with empty-repo 409 and must NOT create GitRepository/aerial-config or flip mode.
			rec1 := httptest.NewRecorder()
			h.ServeHTTP(rec1, newLocalReq(http.MethodPost, "/api/bootstrap", payload))
			require.Equal(t, http.StatusBadGateway, rec1.Code)
			assert.Contains(t, rec1.Body.String(), tc.wantError)
			assert.Empty(t, k8s.fluxRepo)
			assert.Nil(t, k8s.secrets)

			// Simulate user initializing the repo and retrying Step 3.
			gh.readErr = nil
			gh.prErr = nil
			rec2 := httptest.NewRecorder()
			h.ServeHTTP(rec2, newLocalReq(http.MethodPost, "/api/bootstrap", payload))
			require.Equal(t, http.StatusOK, rec2.Code)
			assert.NotContains(t, rec2.Body.String(), "day-2 mode")
			assert.Equal(t, "https://github.com/org/aerial-config.git", k8s.fluxRepo)
			assert.NotNil(t, k8s.secrets)

			// Once ApplyFluxGitRepository ran, mode flips to day-2 on subsequent bootstrap attempts.
			k8s.modeInfo.Mode = k8sboot.ModeDay2
			rec3 := httptest.NewRecorder()
			h.ServeHTTP(rec3, newLocalReq(http.MethodPost, "/api/bootstrap", payload))
			assert.Equal(t, http.StatusForbidden, rec3.Code)
			assert.Contains(t, rec3.Body.String(), "bootstrap is disabled in day-2 mode")
		})
	}
}

func TestDefaultGitHubAppClient_ReadFileEmptyRepoConflict(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/22/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/aerial-config/contents/k8s/cluster-overrides.yaml":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"This repository is empty."}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newDefaultGitHubAppClient(srv.Client())
	client.apiBaseURL = srv.URL
	_, exists, err := client.ReadFile(t.Context(), githubapp.ConfigPROptions{
		AppID:          11,
		InstallationID: 22,
		PrivateKeyPEM:  string(pemBytes),
		Owner:          "org",
		Repo:           "aerial-config",
	}, clusterOverridesPath)
	require.Error(t, err)
	assert.False(t, exists)
	assert.ErrorContains(t, err, "repository is empty")
	assert.ErrorContains(t, err, "status 409")
}

func TestHandleBootstrap_MissingClusterOverridesWarning(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 13, HTMLURL: "https://github.com/org/aerial-config/pull/13"},
	}
	srv := NewServer(Deps{K8s: k8s, GitHubApp: gh})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "secret-discord-token",
		"config_repo_url":        "https://github.com/org/aerial-config.git",
		"github_app_id":          11,
		"github_installation_id": 22,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["overrides_patched"])
	assert.Contains(t, resp["overrides_warning"], "k8s/cluster-overrides.yaml was not found")
}
