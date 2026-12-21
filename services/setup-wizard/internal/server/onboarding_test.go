package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/oops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestServer_GitHubManifestDefaultSetupURL(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{
		"name":         "Test App",
		"url":          "http://setup.lan:8090",
		"redirect_url": "http://setup.lan:8090/api/github/callback",
	}))
	require.Equal(t, http.StatusOK, rec.Code)

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &manifest))
	assert.Equal(t, "http://setup.lan:8090/api/github/setup-callback", manifest["setup_url"])
}

func TestServer_GitHubCallbackIncludesInstallURL(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		K8s: &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}},
		GitHubApp: &fakeGitHubApp{
			creds: githubapp.AppCredentials{
				AppID:   42,
				Slug:    "my-app",
				HTMLURL: "https://github.com/apps/my-app/",
				PEM:     "dummy-pem-fixture",
			},
		},
	})
	state, err := s.issueManifestState(t.Context())
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=abc&state="+state, nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "https://github.com/apps/my-app/installations/new", resp["install_url"])
}

func TestServer_GitHubSetupCallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		query        string
		mode         k8sboot.Mode
		appID        int64
		appPEM       string
		installs     []githubapp.Installation
		discoverErr  error
		k8sErr       error
		infErr       error
		wantStatus   int
		wantLocation string
		wantStoredID int64
	}{
		{
			name:         "valid verified installation id redirects relatively and persists",
			query:        "?installation_id=98765",
			mode:         k8sboot.ModeFirstBoot,
			appID:        42,
			appPEM:       "pem-fixture",
			installs:     []githubapp.Installation{{ID: 98765}},
			wantStatus:   http.StatusFound,
			wantLocation: "../../?step=3&github_installed=1&installation_id=98765",
			wantStoredID: 98765,
		},
		{
			name:       "day2 mode rejects overwrite",
			query:      "?installation_id=98765",
			mode:       k8sboot.ModeDay2,
			appID:      42,
			appPEM:     "pem-fixture",
			installs:   []githubapp.Installation{{ID: 98765}},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "unconfigured app returns 409",
			query:      "?installation_id=98765",
			mode:       k8sboot.ModeFirstBoot,
			wantStatus: http.StatusConflict,
		},
		{
			name:       "unverified installation id returns 403",
			query:      "?installation_id=99999",
			mode:       k8sboot.ModeFirstBoot,
			appID:      42,
			appPEM:     "pem-fixture",
			installs:   []githubapp.Installation{{ID: 98765}},
			wantStatus: http.StatusForbidden,
		},
		{
			name:        "discovery error returns 502",
			query:       "?installation_id=98765",
			mode:        k8sboot.ModeFirstBoot,
			appID:       42,
			appPEM:      "pem-fixture",
			discoverErr: errors.New("github unavailable"),
			wantStatus:  http.StatusBadGateway,
		},
		{
			name:       "missing installation id returns 400",
			query:      "",
			mode:       k8sboot.ModeFirstBoot,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "non-positive installation id returns 400",
			query:      "?installation_id=0",
			mode:       k8sboot.ModeFirstBoot,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "non-numeric installation id returns 400",
			query:      "?installation_id=abc",
			mode:       k8sboot.ModeFirstBoot,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:         "k8s persistence failure returns 502",
			query:        "?installation_id=12345",
			mode:         k8sboot.ModeFirstBoot,
			appID:        42,
			appPEM:       "pem-fixture",
			installs:     []githubapp.Installation{{ID: 12345}},
			k8sErr:       errors.New("k8s down"),
			wantStatus:   http.StatusBadGateway,
			wantStoredID: 12345,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fk := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: tc.mode}, applyWizardStateErr: tc.k8sErr}
			fi := &fakeInfisical{err: tc.infErr}
			s := NewServer(Deps{
				K8s:                    fk,
				Infisical:              fi,
				InfisicalProjectID:     "proj-1",
				GitHubApp:              &fakeGitHubApp{installations: tc.installs, discoverErr: tc.discoverErr},
				GitHubAppID:            tc.appID,
				GitHubAppPrivateKeyPEM: tc.appPEM,
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/setup-callback"+tc.query, nil))
			assert.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantLocation != "" {
				assert.Equal(t, tc.wantLocation, rec.Header().Get("Location"))
				assert.Equal(t, "98765", string(fk.wizardState["GITHUB_APP_INSTALLATION_ID"]))
				assert.NotContains(t, fk.secrets, "GITHUB_APP_INSTALLATION_ID")
				assert.NotContains(t, fi.stored, "GITHUB_APP_INSTALLATION_ID")
			}
			assert.Equal(t, tc.wantStoredID, s.storedInstallationID)
		})
	}
}

func TestServer_GitHubInstallations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		appID          int64
		pem            string
		storedInstall  int64
		htmlURL        string
		query          string
		installations  []githubapp.Installation
		repos          []githubapp.RepoSummary
		discoverErr    error
		reposErr       error
		wantStatus     int
		wantConfigured bool
		wantInstallID  float64
		wantRepoCount  int
		wantInstallURL string
	}{
		{
			name:           "unconfigured returns configured false",
			wantStatus:     http.StatusOK,
			wantConfigured: false,
			wantRepoCount:  0,
		},
		{
			name:           "configured discovers installations and repos",
			appID:          101,
			pem:            "pem-data",
			htmlURL:        "https://github.com/apps/aerial-cluster",
			installations:  []githubapp.Installation{{ID: 555, AccountLogin: "user1", TargetType: "User"}},
			repos:          []githubapp.RepoSummary{{FullName: "user1/aerial-config", CloneURL: "https://github.com/user1/aerial-config.git", Private: true}},
			wantStatus:     http.StatusOK,
			wantConfigured: true,
			wantInstallID:  555,
			wantRepoCount:  1,
			wantInstallURL: "https://github.com/apps/aerial-cluster/installations/new",
		},
		{
			name:           "query installation_id overrides stored id",
			appID:          101,
			pem:            "pem-data",
			storedInstall:  555,
			query:          "?installation_id=777",
			installations:  []githubapp.Installation{{ID: 555}, {ID: 777}},
			repos:          []githubapp.RepoSummary{{FullName: "org/aerial-config"}},
			wantStatus:     http.StatusOK,
			wantConfigured: true,
			wantInstallID:  777,
			wantRepoCount:  1,
		},
		{
			name:        "discovery error returns 502",
			appID:       101,
			pem:         "pem-data",
			discoverErr: errors.New("github 500"),
			wantStatus:  http.StatusBadGateway,
		},
		{
			name:          "list repos error returns 502",
			appID:         101,
			pem:           "pem-data",
			installations: []githubapp.Installation{{ID: 555}},
			reposErr:      errors.New("repos 403"),
			wantStatus:    http.StatusBadGateway,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &fakeGitHubApp{
				installations: tc.installations,
				repos:         tc.repos,
				discoverErr:   tc.discoverErr,
				reposErr:      tc.reposErr,
			}
			s := NewServer(Deps{
				GitHubApp:               gh,
				GitHubAppID:             tc.appID,
				GitHubAppInstallationID: tc.storedInstall,
				GitHubAppPrivateKeyPEM:  tc.pem,
			})
			s.storedAppHTMLURL = tc.htmlURL

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/installations"+tc.query, nil))
			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus != http.StatusOK {
				return
			}
			var resp map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantConfigured, resp["configured"])
			assert.Equal(t, templateCreateURL, resp["template_create_url"])
			repos, ok := resp["repos"].([]any)
			require.True(t, ok)
			assert.Len(t, repos, tc.wantRepoCount)
			if tc.wantConfigured {
				assert.Equal(t, tc.wantInstallID, resp["installation_id"])
				assert.Equal(t, tc.wantInstallURL, resp["install_url"])
				assert.Equal(t, int64(tc.wantInstallID), gh.lastPROpts.InstallationID)
			}
		})
	}
}

func TestServer_TestTurn(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       any
		eriStatus  int
		eriBody    string
		noEriURL   bool
		wantStatus int
		wantMsgID  string
		wantStat   string
	}{
		{
			name:       "202 accepted from eri returns 200 enqueued",
			body:       map[string]any{"channel_id": "1234567890"},
			eriStatus:  http.StatusAccepted,
			eriBody:    `{"status":"queued","message_id":"msg-42"}`,
			wantStatus: http.StatusOK,
			wantMsgID:  "msg-42",
			wantStat:   "queued",
		},
		{
			name:       "200 empty body from eri falls back to status text",
			body:       map[string]any{"channel_id": "1234567890"},
			eriStatus:  http.StatusOK,
			eriBody:    `{}`,
			wantStatus: http.StatusOK,
			wantStat:   "ok",
		},
		{
			name:       "eri 503 returns 503",
			body:       map[string]any{"channel_id": "1234567890"},
			eriStatus:  http.StatusServiceUnavailable,
			eriBody:    `{"error":"busy"}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "empty eri url returns 503",
			body:       map[string]any{"channel_id": "1234567890"},
			noEriURL:   true,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "missing channel_id returns 400",
			body:       map[string]any{"channel_id": "  "},
			eriStatus:  http.StatusOK,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var eriURL string
			var hc *http.Client
			if !tc.noEriURL {
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, "/prompt", r.URL.Path)
					assert.Equal(t, http.MethodPost, r.Method)
					var gotReq map[string]any
					if assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq)) {
						_, hasEffort := gotReq["effort"]
						assert.False(t, hasEffort, "effort should be omitted")
						_, hasModel := gotReq["model"]
						assert.False(t, hasModel, "model should be omitted")
						assert.Equal(t, "1234567890", gotReq["channel_id"])
						promptText, _ := gotReq["prompt"].(string)
						assert.Contains(t, promptText, "just finished setting you up")
						assert.Contains(t, promptText, "mentioned in Discord")
						assert.Contains(t, promptText, "build an application")
						assert.Contains(t, promptText, "other Discord channels or servers")
						assert.Contains(t, promptText, "whimsical")
						assert.Contains(t, promptText, "pirate")
						assert.Contains(t, promptText, "rules/persona/01-persona.md")
						assert.Contains(t, promptText, "config.yaml")
						assert.NotContains(t, strings.ToLower(promptText), "unsolicited")
						assert.NotEmpty(t, gotReq["timestamp"])
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.eriStatus)
					_, _ = w.Write([]byte(tc.eriBody))
				}))
				t.Cleanup(ts.Close)
				eriURL = ts.URL
				hc = ts.Client()
			}

			s := NewServer(Deps{
				EriURL:     eriURL,
				HTTPClient: hc,
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/test-turn", tc.body))
			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK {
				var resp map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, true, resp["enqueued"])
				assert.Equal(t, "1234567890", resp["channel_id"])
				assert.Equal(t, tc.wantStat, resp["status"])
				assert.Equal(t, tc.wantMsgID, resp["message_id"])
			}
		})
	}
}

func TestBuildOnboardingKickoffPrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		connected      []string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:      "no connected optional addons",
			connected: nil,
			wantContains: []string{
				"`/help`",
				"`/ideas`",
				"check your actually connected MCP servers and tools",
				"Only core built-in tools are connected so far",
				"Google Workspace, Home Assistant, Cloudflare, Bluesky, X (Twitter), Twilio",
			},
			wantNotContain: []string{
				"Connected optional integrations:",
				"All standard optional integrations are already connected",
			},
		},
		{
			name:      "subset connected deduplicated and ordered canonically",
			connected: []string{"twilio", "Google Workspace", "  google  ", "Home Assistant", "", "  ", "Notion", "notion"},
			wantContains: []string{
				"check your actually connected MCP servers and tools",
				"Connected optional integrations: Google Workspace, Home Assistant, Twilio, Notion.",
				"unconnected optional integrations as optional extras: Cloudflare, Bluesky, X (Twitter).",
			},
			wantNotContain: []string{
				"Only core built-in tools are connected so far",
				"All standard optional integrations are already connected",
			},
		},
		{
			name:      "all optional addons connected",
			connected: []string{"Twilio", "X", "Bluesky", "Cloudflare", "homeassistant", "google"},
			wantContains: []string{
				"Connected optional integrations: Google Workspace, Home Assistant, Cloudflare, Bluesky, X (Twitter), Twilio.",
				"All standard optional integrations are already connected",
			},
			wantNotContain: []string{
				"unconnected optional integrations as optional extras:",
				"Only core built-in tools are connected so far",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := buildOnboardingKickoffPrompt(tc.connected)
			for _, sub := range tc.wantContains {
				assert.Contains(t, got, sub)
			}
			for _, forbidden := range tc.wantNotContain {
				assert.NotContains(t, got, forbidden)
			}
		})
	}
}

func TestServer_TestTurn_MCPAwarePrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		mode            k8sboot.Mode
		projectSlug     string
		detectErr       error
		infSecrets      map[string]string
		k8sSecrets      map[string][]byte
		googleConnected bool
		callerAddons    []string
		wantContains    []string
		wantNotContain  []string
	}{
		{
			name: "first boot merges infisical k8s googleOAuth and caller addons",
			mode: k8sboot.ModeFirstBoot,
			infSecrets: map[string]string{
				"HA_TOKEN":               "ha-tok",
				"TWILIO_AUTH_TOKEN":      "tw-tok",
				"BSKY_MAIN_APP_PASSWORD": "bsky-inf-pw",
			},
			k8sSecrets: map[string][]byte{
				"CLOUDFLARE_MCP_TOKEN": []byte("cf-tok"),
			},
			googleConnected: true,
			callerAddons:    []string{"X", "CustomApp"},
			wantContains: []string{
				"Connected optional integrations: Google Workspace, Home Assistant, Cloudflare, Bluesky, X (Twitter), Twilio, CustomApp.",
				"All standard optional integrations are already connected",
			},
			wantNotContain: []string{
				"unconnected optional integrations as optional extras:",
			},
		},
		{
			name:        "day2 detects bluesky in infisical and ignores stale k8s bootstrap secrets",
			mode:        k8sboot.ModeDay2,
			projectSlug: "aerial",
			infSecrets: map[string]string{
				"GOOGLE_OAUTH_CLIENT_SECRET": "g-sec",
				"BSKY_MAIN_APP_PASSWORD":     "bsky-day2-pw",
				"X_OAUTH_CLIENT_SECRET":      "x-sec",
			},
			k8sSecrets: map[string][]byte{
				"HA_TOKEN":              []byte("stale-ha"),
				"BSKY_OLD_APP_PASSWORD": []byte("stale-bsky"),
				"TWILIO_AUTH_TOKEN":     []byte("stale-tw"),
			},
			wantContains: []string{
				"Connected optional integrations: Google Workspace, Bluesky, X (Twitter).",
				"unconnected optional integrations as optional extras: Home Assistant, Cloudflare, Twilio.",
			},
			wantNotContain: []string{
				"All standard optional integrations are already connected",
			},
		},
		{
			name:       "detect mode error falls back cleanly to first boot secrets",
			detectErr:  errors.New("apiserver timeout"),
			k8sSecrets: map[string][]byte{"TWILIO_AUTH_TOKEN": []byte("tw-boot")},
			wantContains: []string{
				"Connected optional integrations: Twilio.",
				"unconnected optional integrations as optional extras: Google Workspace, Home Assistant, Cloudflare, Bluesky, X (Twitter).",
			},
		},
		{
			name:       "no secrets or blank bluesky password reports core only",
			mode:       k8sboot.ModeFirstBoot,
			k8sSecrets: map[string][]byte{"BSKY_EMPTY_APP_PASSWORD": []byte("   ")},
			wantContains: []string{
				"Only core built-in tools are connected so far",
				"Google Workspace, Home Assistant, Cloudflare, Bluesky, X (Twitter), Twilio",
			},
			wantNotContain: []string{"Connected optional integrations:"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotPrompt string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var gotReq map[string]any
				if assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq)) {
					gotPrompt, _ = gotReq["prompt"].(string)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"status":"queued","message_id":"msg-mcp"}`))
			}))
			t.Cleanup(ts.Close)

			var inf InfisicalClient
			if tc.infSecrets != nil {
				inf = &fakeInfisical{projectID: "proj-1", stored: tc.infSecrets}
			}
			k8s := &fakeK8s{
				modeInfo:  k8sboot.ModeInfo{Mode: tc.mode, InfisicalProjectSlug: tc.projectSlug},
				detectErr: tc.detectErr,
				secrets:   tc.k8sSecrets,
			}
			s := NewServer(Deps{
				EriURL:             ts.URL,
				HTTPClient:         ts.Client(),
				K8s:                k8s,
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
			})
			s.mu.Lock()
			s.googleOAuthConnected = tc.googleConnected
			s.mu.Unlock()

			body := map[string]any{"channel_id": "1234567890"}
			if len(tc.callerAddons) > 0 {
				body["connected_addons"] = tc.callerAddons
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/test-turn", body))
			require.Equal(t, http.StatusOK, rec.Code)

			for _, sub := range tc.wantContains {
				assert.Contains(t, gotPrompt, sub)
			}
			for _, forbidden := range tc.wantNotContain {
				assert.NotContains(t, gotPrompt, forbidden)
			}
		})
	}
}

func (f *fakeInfisical) ListSecretKeys(_ context.Context, _, _ string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	keys := make([]string, 0, len(f.stored))
	for k := range f.stored {
		keys = append(keys, k)
	}
	return keys, nil
}

type infisicalNoListClient struct {
	stored         map[string]string
	err            error
	sawDeadline    bool
	deadlineRemain time.Duration
}

func (f *infisicalNoListClient) ResolveProjectID(_ context.Context, _ string) (string, error) {
	return "proj-1", f.err
}

func (f *infisicalNoListClient) UpsertSecret(_ context.Context, _, _, _, _ string) error {
	return f.err
}

func (f *infisicalNoListClient) SecretExists(ctx context.Context, _, _, key string) (bool, error) {
	if dl, ok := ctx.Deadline(); ok {
		f.sawDeadline = true
		f.deadlineRemain = time.Until(dl)
	}
	if f.err != nil {
		return false, f.err
	}
	_, ok := f.stored[key]
	return ok, nil
}

func TestServer_TestTurn_InfisicalSecretExistsFallback(t *testing.T) {
	t.Parallel()

	var gotPrompt string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var gotReq map[string]any
		if assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq)) {
			gotPrompt, _ = gotReq["prompt"].(string)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"queued","message_id":"msg-fallback"}`))
	}))
	t.Cleanup(ts.Close)

	inf := &infisicalNoListClient{stored: map[string]string{"TWILIO_AUTH_TOKEN": "tw-tok"}}
	s := NewServer(Deps{
		EriURL:             ts.URL,
		HTTPClient:         ts.Client(),
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/test-turn", map[string]any{"channel_id": "1234567890"}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, gotPrompt, "Connected optional integrations: Twilio.")
}

func TestServer_TestTurn_AddonDetectionUsesSeparateTimeout(t *testing.T) {
	t.Parallel()

	var gotPrompt string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var gotReq map[string]any
		if assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq)) {
			gotPrompt, _ = gotReq["prompt"].(string)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"queued","message_id":"msg-timeout"}`))
	}))
	t.Cleanup(ts.Close)

	inf := &infisicalNoListClient{err: context.DeadlineExceeded}
	s := NewServer(Deps{
		EriURL:             ts.URL,
		HTTPClient:         ts.Client(),
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/test-turn", map[string]any{"channel_id": "1234567890"}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, inf.sawDeadline)
	assert.LessOrEqual(t, inf.deadlineRemain, addonDetectionTimeout)
	assert.Greater(t, inf.deadlineRemain, time.Duration(0))
	assert.Contains(t, gotPrompt, "Only core built-in tools are connected so far")
}

func TestServer_MorningBrief(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       any
		nilHaro    bool
		haroErr    error
		wantStatus int
		wantState  string
	}{
		{
			name:       "provisioned when haro succeeds",
			body:       map[string]any{"channel_id": "12345", "timezone": "America/Los_Angeles", "assistant_name": "Aerial"},
			wantStatus: http.StatusOK,
			wantState:  statusProvisioned,
		},
		{
			name:       "deferred when haro is nil",
			body:       map[string]any{"channel_id": "12345"},
			nilHaro:    true,
			wantStatus: http.StatusOK,
			wantState:  statusDeferred,
		},
		{
			name:       "deferred on transient haro dial error",
			body:       map[string]any{"channel_id": "12345"},
			haroErr:    &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no such host")},
			wantStatus: http.StatusOK,
			wantState:  statusDeferred,
		},
		{
			name:       "deferred on transient haro 5xx error",
			body:       map[string]any{"channel_id": "12345"},
			haroErr:    oops.In(errDomain).With("status_code", http.StatusServiceUnavailable).New("haro unavailable"),
			wantStatus: http.StatusOK,
			wantState:  statusDeferred,
		},
		{
			name:       "returns 502 on non-transient haro error",
			body:       map[string]any{"channel_id": "12345"},
			haroErr:    oops.In(errDomain).With("status_code", http.StatusForbidden).New("rbac denied"),
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "missing channel_id returns 400",
			body:       map[string]any{"channel_id": ""},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var haro HaroClient
			var fh *fakeHaro
			if !tc.nilHaro {
				fh = &fakeHaro{err: tc.haroErr}
				haro = fh
			}
			s := NewServer(Deps{Haro: haro})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/routines/morning-brief", tc.body))
			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK {
				var resp map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantState, resp["status"])
				if tc.wantState == statusProvisioned {
					require.NotNil(t, fh)
					assert.Equal(t, "12345", fh.lastMorningBrief.ChannelID)
					assert.Equal(t, "America/Los_Angeles", fh.lastMorningBrief.Timezone)
					assert.Equal(t, "Aerial", fh.lastMorningBrief.AssistantName)
				}
			}
		})
	}
}

func assertRoutineScheduleEndpoint(t *testing.T, path string, gotOpts func(*fakeHaro) (string, string)) {
	t.Helper()

	tests := []struct {
		name       string
		nilHaro    bool
		haroErr    error
		body       map[string]any
		wantStatus int
		wantState  string
	}{
		{
			name: "provisions when haro succeeds",
			body: map[string]any{
				"channel_id": "12345",
				"timezone":   "America/Los_Angeles",
			},
			wantStatus: http.StatusOK,
			wantState:  statusProvisioned,
		},
		{
			name:       "defers when haro client is nil",
			nilHaro:    true,
			body:       map[string]any{"channel_id": "12345"},
			wantStatus: http.StatusOK,
			wantState:  statusDeferred,
		},
		{
			name:       "defers on transient haro error",
			haroErr:    context.DeadlineExceeded,
			body:       map[string]any{"channel_id": "12345"},
			wantStatus: http.StatusOK,
			wantState:  statusDeferred,
		},
		{
			name:       "returns 502 on non-transient haro error",
			haroErr:    errors.New("haro rejected schedule"),
			body:       map[string]any{"channel_id": "12345"},
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "missing channel_id returns 400",
			body:       map[string]any{"channel_id": ""},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var haro HaroClient
			var fh *fakeHaro
			if !tc.nilHaro {
				fh = &fakeHaro{err: tc.haroErr}
				haro = fh
			}
			s := NewServer(Deps{Haro: haro})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, path, tc.body))
			require.Equal(t, tc.wantStatus, rec.Code)
			if tc.wantStatus == http.StatusOK {
				var resp map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantState, resp["status"])
				if tc.wantState == statusProvisioned {
					require.NotNil(t, fh)
					gotCh, gotTZ := gotOpts(fh)
					assert.Equal(t, "12345", gotCh)
					assert.Equal(t, "America/Los_Angeles", gotTZ)
				}
			}
		})
	}
}

func TestServer_WeekAhead(t *testing.T) {
	t.Parallel()
	assertRoutineScheduleEndpoint(t, "/api/routines/week-ahead", func(fh *fakeHaro) (string, string) {
		return fh.lastWeekAhead.ChannelID, fh.lastWeekAhead.Timezone
	})
}

func TestServer_LovedOnesOccasions(t *testing.T) {
	t.Parallel()
	assertRoutineScheduleEndpoint(t, "/api/routines/loved-ones", func(fh *fakeHaro) (string, string) {
		return fh.lastLovedOnes.ChannelID, fh.lastLovedOnes.Timezone
	})
}

func TestServer_HouseholdProjects(t *testing.T) {
	t.Parallel()
	assertRoutineScheduleEndpoint(t, "/api/routines/household-projects", func(fh *fakeHaro) (string, string) {
		return fh.lastHouseholdProjects.ChannelID, fh.lastHouseholdProjects.Timezone
	})
}

func TestServer_ProactiveRoutines(t *testing.T) {
	t.Parallel()
	assertRoutineScheduleEndpoint(t, "/api/routines/proactive", func(fh *fakeHaro) (string, string) {
		return fh.lastProactiveRoutines.ChannelID, fh.lastProactiveRoutines.Timezone
	})
}

func TestDefaultGitHubAppClient_DiscoveryWrappers(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keyPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/app/installations":
			_, _ = w.Write([]byte(`[{"id":555,"account":{"login":"alice"},"target_type":"User","html_url":"https://github.com/settings/installations/555"}]`))
		case "/app/installations/555/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case "/installation/repositories":
			_, _ = w.Write([]byte(`{"repositories":[{"full_name":"alice/aerial-config","clone_url":"https://github.com/alice/aerial-config.git","private":true,"default_branch":"main"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)

	c := defaultGitHubAppClient{apiBaseURL: ts.URL, httpClient: ts.Client()}
	installs, err := c.DiscoverInstallations(t.Context(), githubapp.DiscoveryOptions{AppID: 1, PrivateKeyPEM: keyPEM})
	require.NoError(t, err)
	require.Len(t, installs, 1)
	assert.Equal(t, int64(555), installs[0].ID)
	assert.Equal(t, "alice", installs[0].AccountLogin)

	repos, err := c.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{AppID: 1, InstallationID: 555, PrivateKeyPEM: keyPEM})
	require.NoError(t, err)
	require.Len(t, repos, 1)
	assert.Equal(t, "alice/aerial-config", repos[0].FullName)
	assert.True(t, repos[0].Private)
}

func TestServer_BadJSONHandlers(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{EriURL: "http://127.0.0.1:1"})
	for _, path := range []string{"/api/test-turn", "/api/routines/morning-brief", "/api/routines/week-ahead", "/api/routines/loved-ones", "/api/routines/household-projects"} {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString("{bad-json"))
		req.Host = "setup.lan:8090"
		req.Header.Set("Origin", "http://setup.lan:8090")
		req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.Contains(t, rec.Body.String(), "decode json request")
	}
}

func TestServer_GitHubSetupCallback_HydratesAcrossRestart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		k8sSecrets     map[string][]byte
		k8sWizardState map[string][]byte
		infSecrets     map[string]string
		wantStatus     int
	}{
		{
			name: "hydrates from k8s bootstrap secrets and wizard state",
			k8sSecrets: map[string][]byte{
				"GITHUB_APP_PRIVATE_KEY": []byte("pem-from-k8s"),
			},
			k8sWizardState: map[string][]byte{
				"GITHUB_APP_ID": []byte("42"),
			},
			wantStatus: http.StatusFound,
		},
		{
			name: "hydrates private key from infisical and app id from wizard state",
			k8sWizardState: map[string][]byte{
				"GITHUB_APP_ID": []byte("42"),
			},
			infSecrets: map[string]string{
				"GITHUB_APP_PRIVATE_KEY": "pem-from-infisical",
			},
			wantStatus: http.StatusFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{
				modeInfo:    k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
				secrets:     tc.k8sSecrets,
				wizardState: tc.k8sWizardState,
			}
			var inf InfisicalClient
			if tc.infSecrets != nil {
				inf = newFakeSecretInfisical("proj-1", tc.infSecrets)
			}
			s := NewServer(Deps{
				K8s:                k8s,
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
				GitHubApp: &fakeGitHubApp{
					installations: []githubapp.Installation{{ID: 777}},
				},
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/setup-callback?installation_id=777", nil))
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestServer_GitHubInstallations_HydratesAcrossRestart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		k8sSecrets     map[string][]byte
		k8sWizardState map[string][]byte
		infSecrets     map[string]string
		appInfo        githubapp.AppInfo
		wantInstallURL string
	}{
		{
			name: "hydrates app creds and html_url from k8s",
			k8sSecrets: map[string][]byte{
				"GITHUB_APP_PRIVATE_KEY": []byte("pem-k8s"),
			},
			k8sWizardState: map[string][]byte{
				"GITHUB_APP_ID":              []byte("42"),
				"GITHUB_APP_INSTALLATION_ID": []byte("777"),
				"GITHUB_APP_HTML_URL":        []byte("https://github.com/apps/aerial-k8s"),
			},
			wantInstallURL: "https://github.com/apps/aerial-k8s/installations/new",
		},
		{
			name: "hydrates from infisical and falls back to GetAppInfo for html_url",
			k8sWizardState: map[string][]byte{
				"GITHUB_APP_ID":              []byte("42"),
				"GITHUB_APP_INSTALLATION_ID": []byte("777"),
			},
			infSecrets: map[string]string{
				"GITHUB_APP_PRIVATE_KEY": "pem-inf",
			},
			appInfo:        githubapp.AppInfo{HTMLURL: "https://github.com/apps/aerial-api"},
			wantInstallURL: "https://github.com/apps/aerial-api/installations/new",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{secrets: tc.k8sSecrets, wizardState: tc.k8sWizardState}
			var inf InfisicalClient
			if tc.infSecrets != nil {
				inf = newFakeSecretInfisical("proj-1", tc.infSecrets)
			}
			s := NewServer(Deps{
				K8s:                k8s,
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
				GitHubApp: &fakeGitHubApp{
					installations: []githubapp.Installation{{ID: 777}},
					repos:         []githubapp.RepoSummary{{FullName: "owner/aerial-config"}},
					appInfo:       tc.appInfo,
				},
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/installations", nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var resp map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, true, resp["configured"])
			assert.Equal(t, tc.wantInstallURL, resp["install_url"])
		})
	}
}

func TestServer_ManifestStatePersistsAcrossRestart(t *testing.T) {
	t.Parallel()

	sharedK8s := &fakeK8s{
		wizardState: map[string][]byte{
			githubManifestStatesKey: []byte(`{"expired-state":1}`),
		},
	}
	pod1 := NewServer(Deps{K8s: sharedK8s})
	state, err := pod1.issueManifestState(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, state)

	// Expired entry should have been pruned and bootstrap secrets untouched.
	assert.Empty(t, sharedK8s.secrets)
	var stored map[string]int64
	require.NoError(t, json.Unmarshal(sharedK8s.wizardState[githubManifestStatesKey], &stored))
	assert.NotContains(t, stored, "expired-state")
	assert.Contains(t, stored, state)

	// A fresh Server instance (simulating pod restart) can consume the state once.
	pod2 := NewServer(Deps{K8s: sharedK8s})
	assert.True(t, pod2.consumeManifestState(t.Context(), state))
	assert.False(t, pod2.consumeManifestState(t.Context(), state))
}

func TestServer_ManifestStateMalformedK8sJSON(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			githubManifestStatesKey: []byte(`not-valid-json`),
		},
	}
	s := NewServer(Deps{K8s: k8s})
	state, err := s.issueManifestState(t.Context())
	require.NoError(t, err)
	assert.True(t, s.consumeManifestState(t.Context(), state))
}

func (f *fakeK8s) ClusterUID(_ context.Context) (string, error) {
	if f.clusterUIDErr != nil {
		return "", f.clusterUIDErr
	}
	return f.clusterUID, f.err
}

func (f *fakeK8s) ApplyWizardState(_ context.Context, data map[string][]byte) error {
	if f.applyWizardStateErr != nil {
		return f.applyWizardStateErr
	}
	if f.err != nil {
		return f.err
	}
	if f.wizardState == nil {
		f.wizardState = make(map[string][]byte, len(data))
	}
	maps.Copy(f.wizardState, data)
	return nil
}

func (f *fakeK8s) GetWizardState(_ context.Context) (map[string]string, error) {
	if f.getWizardStateErr != nil {
		return nil, f.getWizardStateErr
	}
	if f.err != nil {
		return nil, f.err
	}
	if len(f.wizardState) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(f.wizardState))
	for k, v := range f.wizardState {
		out[k] = string(v)
	}
	return out, nil
}

func (f *fakeK8s) GetFluxGitHubAppSecret(_ context.Context) (map[string]string, error) {
	if f.getFluxGitHubAppErr != nil {
		return nil, f.getFluxGitHubAppErr
	}
	if f.err != nil {
		return nil, f.err
	}
	if len(f.fluxGitHubAppSecret) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(f.fluxGitHubAppSecret))
	for k, v := range f.fluxGitHubAppSecret {
		out[k] = string(v)
	}
	return out, nil
}

func TestServer_StatusClusterIDInfisicalReadyAndDay2Authority(t *testing.T) {
	t.Parallel()

	t.Run("first_boot merges bootstrap secrets and reports cluster_id and infisical_ready=false", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			K8s: &fakeK8s{
				modeInfo:   k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
				clusterUID: "cluster-uid-first-boot",
				secrets: map[string][]byte{
					"DISCORD_BOT_TOKEN": []byte("tok-boot"),
				},
			},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		var got map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, "cluster-uid-first-boot", got["cluster_id"])
		assert.Equal(t, false, got["infisical_ready"])
		keys, ok := got["configured_keys"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, true, keys["DISCORD_BOT_TOKEN"])
	})

	t.Run("day2 uses infisical as sole authority and ignores stale bootstrap secrets", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			K8s: &fakeK8s{
				modeInfo:   k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"},
				clusterUID: "cluster-uid-day2",
				secrets: map[string][]byte{
					"TAILSCALE_AUTHKEY": []byte("stale-ts-key"),
				},
			},
			Infisical: &fakeInfisical{
				projectID: "proj-day2",
				stored: map[string]string{
					"DISCORD_BOT_TOKEN": "live-infisical-tok",
				},
			},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		var got map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, "cluster-uid-day2", got["cluster_id"])
		assert.Equal(t, true, got["infisical_ready"])
		keys, ok := got["configured_keys"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, true, keys["DISCORD_BOT_TOKEN"])
		assert.Equal(t, false, keys["TAILSCALE_AUTHKEY"])
	})
}

func TestServer_HydrateGitHubAppCreds_OutOfBandInfisicalRotation(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "pem-v1",
		},
	}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		K8s: &fakeK8s{
			wizardState: map[string][]byte{
				"GITHUB_APP_ID":              []byte("42"),
				"GITHUB_APP_INSTALLATION_ID": []byte("77"),
				"GITHUB_APP_HTML_URL":        []byte("https://github.com/apps/aerial"),
			},
		},
	})

	appID, installID, pem1, htmlURL := s.hydrateGitHubAppCreds(t.Context())
	assert.Equal(t, int64(42), appID)
	assert.Equal(t, int64(77), installID)
	assert.Equal(t, "pem-v1", pem1)
	assert.Equal(t, "https://github.com/apps/aerial", htmlURL)

	// Rotate GITHUB_APP_PRIVATE_KEY in Infisical without restarting Server.
	inf.stored["GITHUB_APP_PRIVATE_KEY"] = "pem-v2"
	appID, installID, pem2, htmlURL := s.hydrateGitHubAppCreds(t.Context())
	assert.Equal(t, int64(42), appID)
	assert.Equal(t, int64(77), installID)
	assert.Equal(t, "pem-v2", pem2)
	assert.Equal(t, "https://github.com/apps/aerial", htmlURL)
}

func TestServer_ResolvePRParams_OutOfBandInfisicalRotationAndRequestPrecedence(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{
		projectID: "proj-1",
		stored: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "pem-v1",
		},
	}
	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("100"),
			"GITHUB_APP_INSTALLATION_ID": []byte("200"),
		},
	}
	s := NewServer(Deps{Infisical: inf, InfisicalProjectID: "proj-1", K8s: k8s})

	p1 := s.resolvePRParams(t.Context(), configPRParams{})
	assert.Equal(t, int64(100), p1.AppID)
	assert.Equal(t, int64(200), p1.InstallationID)
	assert.Equal(t, "pem-v1", p1.PrivateKeyPEM)

	// Rotate GITHUB_APP_PRIVATE_KEY out-of-band in Infisical without restarting Server.
	inf.stored["GITHUB_APP_PRIVATE_KEY"] = "pem-v2"

	p2 := s.resolvePRParams(t.Context(), configPRParams{})
	assert.Equal(t, int64(100), p2.AppID)
	assert.Equal(t, int64(200), p2.InstallationID)
	assert.Equal(t, "pem-v2", p2.PrivateKeyPEM)
	assert.Equal(t, "pem-v2", s.storedAppPEM)

	// Explicit request-supplied fields still take precedence over Infisical.
	p3 := s.resolvePRParams(t.Context(), configPRParams{
		AppID:         999,
		PrivateKeyPEM: "pem-explicit",
	})
	assert.Equal(t, int64(999), p3.AppID)
	assert.Equal(t, int64(200), p3.InstallationID)
	assert.Equal(t, "pem-explicit", p3.PrivateKeyPEM)
}
