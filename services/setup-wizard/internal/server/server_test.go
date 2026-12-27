package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samber/oops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type fakeInfisical struct {
	projectID string
	stored    map[string]string
	lastEnv   string
	err       error
}

func (f *fakeInfisical) ResolveProjectID(_ context.Context, _ string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.projectID, nil
}

func (f *fakeInfisical) UpsertSecret(_ context.Context, _, environment, key, value string) error {
	if f.err != nil {
		return f.err
	}
	if f.stored == nil {
		f.stored = make(map[string]string)
	}
	f.lastEnv = environment
	f.stored[key] = value
	return nil
}

func (f *fakeInfisical) SecretExists(_ context.Context, _, _, key string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	_, ok := f.stored[key]
	return ok, nil
}

func (f *fakeInfisical) GetSecret(_ context.Context, _, _, key string) (string, bool, error) {
	if f.err != nil {
		return "", false, f.err
	}
	v, ok := f.stored[key]
	return v, ok, nil
}

type fakeK8s struct {
	modeInfo                                                                   k8sboot.ModeInfo
	cluster                                                                    k8sboot.ClusterSummary
	clusterUID                                                                 string
	secrets, wizardState, fluxGitHubAppSecret                                  map[string][]byte
	fluxRepo                                                                   string
	funnelFQDN                                                                 string
	funnelHealth                                                               k8sboot.TailscaleFunnelHealth
	googleMCPStatus                                                            k8sboot.GoogleMCPPodStatus
	infisicalToken                                                             string
	err                                                                        error
	detectErr                                                                  error
	clusterErr                                                                 error
	clusterUIDErr                                                              error
	applyErr                                                                   error
	deleteBootstrapErr                                                         error
	deleteBootstrapCalls                                                       int
	getSecretsErr, applyWizardStateErr, getWizardStateErr, getFluxGitHubAppErr error
	infisicalTokenErr                                                          error
	fluxErr                                                                    error
	funnelErr                                                                  error
	funnelHealthErr                                                            error
	googleMCPStatusErr                                                         error
	forceSyncErr, restartRestateErr, esStatusErr                               error
	esStatusMissing                                                            bool
	esStatuses                                                                 []k8sboot.ExternalSecretStatus
	esStatusCalls                                                              int
	forceSyncCalls, restartRestateCalls                                        [][2]string
	forceSyncEvents                                                            []string
	reconcileFluxErr                                                           error
	reconcileFluxCalls                                                         []string
	prepullErr                                                                 error
	prepullCalls                                                               [][2]string
}

func (f *fakeK8s) DetectMode(_ context.Context) (k8sboot.ModeInfo, error) {
	if f.detectErr != nil {
		return k8sboot.ModeInfo{}, f.detectErr
	}
	return f.modeInfo, f.err
}

func (f *fakeK8s) ClusterStatus(_ context.Context) (k8sboot.ClusterSummary, error) {
	if f.clusterErr != nil {
		return k8sboot.ClusterSummary{}, f.clusterErr
	}
	return f.cluster, f.err
}

func (f *fakeK8s) ApplyBootstrapSecrets(_ context.Context, data map[string][]byte) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	if f.err != nil {
		return f.err
	}
	if f.secrets == nil {
		f.secrets = make(map[string][]byte, len(data))
	}
	maps.Copy(f.secrets, data)
	return nil
}

func (f *fakeK8s) GetInfisicalToken(_ context.Context) (string, error) {
	if f.infisicalTokenErr != nil {
		return "", f.infisicalTokenErr
	}
	return f.infisicalToken, nil
}

func (f *fakeK8s) ApplyFluxGitRepository(_ context.Context, repoURL, _ string) error {
	if f.fluxErr != nil {
		return f.fluxErr
	}
	if f.err != nil {
		return f.err
	}
	f.fluxRepo = repoURL
	return nil
}

type fakeGitHubApp struct {
	creds              githubapp.AppCredentials
	installations      []githubapp.Installation
	repos              []githubapp.RepoSummary
	pr                 githubapp.PRResult
	existingFiles      map[string]string
	lastPROpts         githubapp.ConfigPROptions
	appInfo            githubapp.AppInfo
	webhookCfg         githubapp.WebhookConfig
	updatedWebhookURL  string
	updatedWebhookSec  string
	updateWebhookCalls int
	err                error
	discoverErr        error
	reposErr           error
	verifyErr          error
	readErr            error
	prErr              error
	appInfoErr         error
	getWebhookErr      error
	updateWebhookErr   error
}

func (f *fakeGitHubApp) ExchangeManifestCode(_ context.Context, _ string) (githubapp.AppCredentials, error) {
	return f.creds, f.err
}

func (f *fakeGitHubApp) DiscoverInstallations(_ context.Context, _ githubapp.DiscoveryOptions) ([]githubapp.Installation, error) {
	if f.discoverErr != nil {
		return nil, f.discoverErr
	}
	return f.installations, f.err
}

func (f *fakeGitHubApp) ListInstallationRepos(_ context.Context, opts githubapp.ConfigPROptions) ([]githubapp.RepoSummary, error) {
	f.lastPROpts = opts
	if f.reposErr != nil {
		return nil, f.reposErr
	}
	return f.repos, f.err
}

func (f *fakeGitHubApp) VerifyAppAccess(_ context.Context, _ githubapp.ConfigPROptions) error {
	return f.verifyErr
}

func (f *fakeGitHubApp) CreateConfigPR(_ context.Context, opts githubapp.ConfigPROptions) (githubapp.PRResult, error) {
	f.lastPROpts = opts
	if f.prErr != nil {
		return githubapp.PRResult{}, f.prErr
	}
	return f.pr, f.err
}

func (f *fakeGitHubApp) ReadFile(_ context.Context, _ githubapp.ConfigPROptions, filePath string) (string, bool, error) {
	if f.readErr != nil {
		return "", false, f.readErr
	}
	if f.err != nil {
		return "", false, f.err
	}
	content, ok := f.existingFiles[filePath]
	return content, ok, nil
}

func newLocalReq(method, target string, body any) *http.Request {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Host = "setup.lan:8090"
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://setup.lan:8090")
		req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestServer_HealthzAndSPA(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		StaticFS: fstest.MapFS{
			"index.html": {Data: []byte("<html>setup</html>")},
			"app.js":     {Data: []byte("console.log('ok')")},
		},
	})
	h := s.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"ok"`)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/setup/step-2", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "<html>setup</html>")
	assert.Equal(t, httpkit.DefaultReportOnlyCSP, rec.Header().Get("Content-Security-Policy-Report-Only"))
	assert.Equal(t, httpkit.DefaultReportingEndpoints, rec.Header().Get("Reporting-Endpoints"))
	assert.Empty(t, rec.Header().Get("Content-Security-Policy"))
}

func TestServer_GuardRejectsMissingHeader(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{})
	req := httptest.NewRequest(http.MethodPost, "/api/discord/verify", bytes.NewBufferString(`{"bot_token":"abc"}`))
	req.Host = "setup.lan:8090"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestServer_Status(t *testing.T) {
	t.Parallel()

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/oauth/status", r.URL.Path)
		_, _ = w.Write([]byte(`[{"provider":"x","account":"main","connected":true}]`))
	}))
	t.Cleanup(oauthSrv.Close)

	s := NewServer(Deps{
		K8s: &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2, InfisicalProjectSlug: "aerial"},
			cluster:  k8sboot.ClusterSummary{AllReady: true},
		},
		Infisical:          &fakeInfisical{projectID: "proj-1", stored: map[string]string{"DISCORD_BOT_TOKEN": "raw-bot-value-xyz"}},
		EgressOAuthBaseURL: oauthSrv.URL,
		GatewayPort:        "30080",
		HTTPClient:         oauthSrv.Client(),
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"day2"`)
	assert.Contains(t, rec.Body.String(), `"gateway_port":"30080"`)
	assert.Contains(t, rec.Body.String(), `"DISCORD_BOT_TOKEN":true`)
	assert.NotContains(t, rec.Body.String(), "raw-bot-value-xyz")
}

func TestServer_DiscordVerify(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		Discord: &fakeDiscord{
			id: discordbot.BotIdentity{
				ID:            "123",
				Username:      "aerial_bot",
				SuggestedName: "Aerial",
				InviteURL:     discordbot.BuildInviteURL("123"),
			},
		},
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "tok-secret"}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"suggested_name":"Aerial"`)
	assert.NotContains(t, rec.Body.String(), "tok-secret")
}

func TestServer_GitHubManifestAndCallback(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{}
	inf := &fakeInfisical{projectID: "proj-1"}
	s := NewServer(Deps{
		K8s:       k8s,
		Infisical: inf,
		GitHubApp: &fakeGitHubApp{
			creds: githubapp.AppCredentials{
				AppID:   42,
				PEM:     "PRIVATE-KEY-PEM-SECRET",
				Slug:    "aerial-setup",
				HTMLURL: "https://github.com/apps/aerial-setup",
			},
		},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{
		"name":         "aerial-setup",
		"redirect_url": "http://setup.lan:8090/api/github/callback",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	var manifest struct {
		Name        string `json:"name"`
		RedirectURL string `json:"redirect_url"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &manifest))
	assert.Equal(t, "aerial-setup", manifest.Name)
	assert.Equal(t, "http://setup.lan:8090/api/github/callback", manifest.RedirectURL)
	u, err := url.Parse(manifest.RedirectURL)
	require.NoError(t, err)
	assert.Empty(t, u.Query().Get("state"))
	state := rec.Header().Get("X-Aerial-Manifest-State")
	require.NotEmpty(t, state)

	// Missing or invalid state must be rejected with 403.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code", nil))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Valid state succeeds and stores credentials without echoing PEM.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code&state="+url.QueryEscape(state), nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"app_id":42`)
	assert.NotContains(t, rec.Body.String(), "PRIVATE-KEY-PEM-SECRET")
	assert.Equal(t, []byte("PRIVATE-KEY-PEM-SECRET"), k8s.secrets["GITHUB_APP_PRIVATE_KEY"])

	// Replay of the same state must be rejected.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code&state="+url.QueryEscape(state), nil))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Subsequent identity PR reuses stored AppID + PEM without passing private key in request.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{
		"assistant_name":         "Nova",
		"github_installation_id": 99,
		"config_repo_owner":      "org",
		"config_repo_name":       "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"pr"`)
}

func TestServer_BootstrapAndIdentity(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{}
	haro := &fakeHaro{err: errors.New("haro not up yet")}
	s := NewServer(Deps{
		K8s:  k8s,
		Haro: haro,
		GitHubApp: &fakeGitHubApp{
			pr: githubapp.PRResult{Number: 7, HTMLURL: "https://github.com/org/aerial-config/pull/7"},
		},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "bot-tok",
		"assistant_name":         "Nova",
		"system_channel_id":      "123456789012345678",
		"github_app_id":          10,
		"github_installation_id": 20,
		"github_private_key_pem": "PEM",
		"config_repo_url":        "https://github.com/org/aerial-config",
		"config_repo_owner":      "org",
		"config_repo_name":       "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"bootstrapped":true`)
	assert.Contains(t, rec.Body.String(), `"cluster_heartbeat_status":"deferred"`)
	assert.Equal(t, "https://github.com/org/aerial-config", k8s.fluxRepo)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{
		"assistant_name": "Nova",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "I am **Nova**")
}

func TestServer_EnginesAndAddons(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{projectID: "proj-1"}
	haro := &fakeHaro{}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		InfisicalEnv:       "staging",
		Haro:               haro,
		GitHubApp: &fakeGitHubApp{
			pr: githubapp.PRResult{Number: 12},
		},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"agy"`)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":      "agy",
		"set_default": true,
		"secrets":     map[string]string{"GEMINI_HARNESS_API_KEY": "gem-secret"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "gem-secret", inf.stored["GEMINI_HARNESS_API_KEY"])
	assert.Equal(t, "staging", inf.lastEnv)
	assert.NotContains(t, rec.Body.String(), "gem-secret")

	// Explicit environment in request overrides InfisicalEnv.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":      "agy",
		"environment": "dev",
		"secrets":     map[string]string{"GEMINI_HARNESS_API_KEY": "gem-dev"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "dev", inf.lastEnv)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/addons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"google"`)
	assert.Contains(t, rec.Body.String(), `"twilio"`)

	// Google addon with heartbeat provisioning.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"channel_id":      "123456789012345678",
		"primary_email":   "user@example.com",
		"enable_gmail":    true,
		"enable_calendar": true,
		"client_id":       "cid",
		"secrets":         map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "csec"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"heartbeat_status":"provisioned"`)
	assert.Equal(t, 1, haro.inboxCalls)

	// Bluesky addon with social watches (mixed-case alias normalized to lowercase).
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"channel_id": "123456789012345678",
		"accounts": []map[string]any{
			{"alias": "AerialAgent", "handle": "example.bsky.social", "require_approval_on_writes": true},
		},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"watches_status":"provisioned"`)
	assert.Equal(t, 1, haro.socialCalls)
	assert.Equal(t, "aerialagent", haro.lastSocialOpts.Alias)

	// X addon with deferred watches when Haro fails.
	haro.err = errors.New("haro down")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/x", map[string]any{
		"client_id":         "x-cid",
		"callback_base_url": "https://oauth.example.com",
		"channel_id":        "123456789012345678",
		"accounts":          []map[string]any{{"alias": "main"}},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"watches_status":"deferred"`)
	assert.Contains(t, rec.Body.String(), "https://oauth.example.com/oauth/x/callback")

	// Home Assistant & Cloudflare & unknown addon.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/homeassistant", map[string]any{}))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", map[string]any{}))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Twilio addon happy path & validation error.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"twilio_account_sid": "AC1234567890", "twilio_from_number": "+15551234567",
		"public_webhook_base_url": "https://voice.example.com", "default_discord_channel": "calls",
		"sms_reply_allowlist": []string{"+15559876543"},
		"secrets":             map[string]string{"TWILIO_AUTH_TOKEN": "tw-tok", "GEMINI_HARNESS_API_KEY": "gem-key"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "tw-tok", inf.stored["TWILIO_AUTH_TOKEN"])

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"twilio_account_sid": "AC1234567890", "twilio_from_number": "not-e164", "public_webhook_base_url": "https://voice.example.com",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/unknown", map[string]any{}))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestServer_ErrorPathsAndPRCreation(t *testing.T) {
	t.Parallel()

	// Unconfigured clients return 503 / 404.
	empty := NewServer(Deps{})
	h := empty.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "x"}))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]string{}))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]string{}))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback", nil))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Bad JSON & validation errors.
	ghFake := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 9, HTMLURL: "https://github.com/o/r/pull/9"},
		existingFiles: map[string]string{
			"config.yaml": "timezone: America/Los_Angeles\nengine: claude\nmodel: old\n",
			oauthYAMLPath: "alert_url: http://alert\nproviders:\n  x:\n    auth_type: oauth2\n",
		},
	}
	s := NewServer(Deps{
		K8s:       &fakeK8s{},
		Infisical: &fakeInfisical{projectID: "p1"},
		Discord:   &fakeDiscord{err: errors.New("invalid")},
		GitHubApp: ghFake,
	})
	sh := s.Handler()

	badReq := httptest.NewRequest(http.MethodPost, "/api/identity", bytes.NewBufferString("{bad"))
	badReq.Host = "setup.lan:8090"
	badReq.Header.Set("Origin", "http://setup.lan:8090")
	badReq.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, badReq)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/discord/verify", map[string]string{"bot_token": "bad"}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]string{"discord_bot_token": ""}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]string{"discord_bot_token": "tok"}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// PR creation on identity, engines, and addons.
	prFields := map[string]any{
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "org",
		"config_repo_name":       "aerial-config",
	}

	idPayload := map[string]any{"assistant_name": "Nova"}
	maps.Copy(idPayload, prFields)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", idPayload))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"number":9`)

	engPayload := map[string]any{
		"engine":      "agy",
		"project_id":  "p1",
		"set_default": true,
		"secrets":     map[string]string{"GEMINI_HARNESS_API_KEY": "k"},
	}
	maps.Copy(engPayload, prFields)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", engPayload))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"number":9`)
	assert.Contains(t, ghFake.lastPROpts.Files["config.yaml"], "timezone: America/Los_Angeles")
	assert.Contains(t, ghFake.lastPROpts.Files["config.yaml"], "engine: agy")

	addonPayload := map[string]any{}
	maps.Copy(addonPayload, prFields)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", addonPayload))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"number":9`)
	assert.Contains(t, ghFake.lastPROpts.Files[oauthYAMLPath], "alert_url: http://alert")
	assert.Contains(t, ghFake.lastPROpts.Files[oauthYAMLPath], "cloudflare:")
	assert.Contains(t, ghFake.lastPROpts.Files[oauthYAMLPath], "x:")

	// Disallowed secret key on addon must return 400 without writing.
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", map[string]any{
		"secrets": map[string]string{"DISCORD_BOT_TOKEN": "hijack"},
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestServer_UpstreamFailuresAndStaticFiles(t *testing.T) {
	t.Parallel()

	// Static file direct hit + missing index.html fallback.
	staticSrv := NewServer(Deps{
		StaticFS: fstest.MapFS{
			"app.js": {Data: []byte("console.log(1)")},
		},
	})
	rec := httptest.NewRecorder()
	staticSrv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app.js", http.NoBody))
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = httptest.NewRecorder()
	staticSrv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Upstream error responses across endpoints.
	failSrv := NewServer(Deps{
		K8s:                &fakeK8s{err: errors.New("k8s down")},
		Infisical:          &fakeInfisical{projectID: "p1", err: errors.New("inf down")},
		InfisicalProjectID: "p1",
		GitHubApp:          &fakeGitHubApp{err: errors.New("gh down")},
		EgressOAuthBaseURL: "http://127.0.0.1:1",
	})
	fh := failSrv.Handler()

	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	cbState, err := failSrv.issueManifestState(t.Context())
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=c&state="+cbState, nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token": "tok",
		"config_repo_url":   "https://github.com/o/r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{
		"assistant_name":         "Nova",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"secrets": map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "csec"},
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	// Deferred heartbeat and watches when Haro is nil.
	noHaro := NewServer(Deps{K8s: &fakeK8s{}, GitHubApp: &fakeGitHubApp{}})
	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"system_channel_id":      "123",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"cluster_heartbeat_status":"deferred"`)

	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"enable_gmail": true,
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"heartbeat_status":"deferred"`)

	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"channel_id": "123",
		"accounts":   []map[string]any{{"alias": "main", "handle": "h.bsky.social"}},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"watches_status":"deferred"`)

	// Invalid manifest & invalid identity name.
	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{"assistant_name": "bad\nname"}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Default GitHubApp client forwards requests to the configured apiBaseURL.
	var hitExchange bool
	ghStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/app-manifests/my-code/conversions" {
			hitExchange = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":7,"pem":"PEM-VAL","slug":"s"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(ghStub.Close)
	defGH := defaultGitHubAppClient{apiBaseURL: ghStub.URL, httpClient: ghStub.Client()}
	creds, err := defGH.ExchangeManifestCode(t.Context(), "my-code")
	require.NoError(t, err)
	assert.True(t, hitExchange)
	assert.Equal(t, int64(7), creds.AppID)

	// fetchOAuthStatus non-200 and invalid JSON.
	badOAuth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/status" {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(badOAuth.Close)
	_, err = noHaro.fetchOAuthStatus(t.Context(), badOAuth.URL)
	assert.Error(t, err)

	badJSONOAuth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{bad"))
	}))
	t.Cleanup(badJSONOAuth.Close)
	_, err = noHaro.fetchOAuthStatus(t.Context(), badJSONOAuth.URL)
	assert.Error(t, err)

	// Bad JSON across POST handlers against a fully configured healthy server.
	healthySrv := NewServer(Deps{
		K8s:                &fakeK8s{},
		Infisical:          &fakeInfisical{projectID: "p1"},
		InfisicalProjectID: "p1",
		Discord:            &fakeDiscord{},
		Haro:               &fakeHaro{},
	})
	for _, ep := range []string{"/api/discord/verify", "/api/github/manifest", "/api/bootstrap", "/api/engines/auth", "/api/addons/google"} {
		badReq := httptest.NewRequest(http.MethodPost, ep, bytes.NewBufferString("{bad"))
		badReq.Host = "setup.lan:8090"
		badReq.Header.Set("Origin", "http://setup.lan:8090")
		badReq.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		r := httptest.NewRecorder()
		healthySrv.Handler().ServeHTTP(r, badReq)
		assert.Equal(t, http.StatusBadRequest, r.Code, "endpoint %s", ep)
		assert.Contains(t, r.Body.String(), "decode json request", "endpoint %s", ep)
	}
}

func TestServer_PRFailuresAndOptOut(t *testing.T) {
	t.Parallel()

	// storeGitHubAppCreds Infisical error path & bootstrap provisioned heartbeat.
	infErrSrv := NewServer(Deps{
		K8s:                &fakeK8s{},
		Infisical:          &fakeInfisical{err: errors.New("inf fail")},
		InfisicalProjectID: "p1",
		Haro:               &fakeHaro{},
		GitHubApp: &fakeGitHubApp{
			creds: githubapp.AppCredentials{AppID: 1, PEM: "PEM"},
			prErr: errors.New("pr fail"),
		},
	})
	err := infErrSrv.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{AppID: 1, PEM: "PEM"})
	assert.Error(t, err)

	rec := httptest.NewRecorder()
	hbSrv := NewServer(Deps{K8s: &fakeK8s{}, Haro: &fakeHaro{}, GitHubApp: &fakeGitHubApp{}})
	hbSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"system_channel_id":      "123",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"cluster_heartbeat_status":"provisioned"`)

	// PR failure on engines/auth and addons.
	rec = httptest.NewRecorder()
	infErrSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", map[string]any{
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	okInfFailPR := NewServer(Deps{
		K8s:                &fakeK8s{},
		Infisical:          &fakeInfisical{projectID: "p1"},
		InfisicalProjectID: "p1",
		GitHubApp:          &fakeGitHubApp{prErr: errors.New("pr fail")},
	})
	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":                 "agy",
		"set_default":            true,
		"secrets":                map[string]string{"GEMINI_HARNESS_API_KEY": "k"},
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine": "unknown",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"assistant_name":         "Nova",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token": "tok",
		"config_repo_url":   "https://github.com/o/r",
		"assistant_name":    "bad\nname",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Google addon ignores provision_heartbeat=false and still provisions (deferred when Haro is nil).
	falseVal := false
	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"enable_gmail":        true,
		"provision_heartbeat": &falseVal,
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"heartbeat_status":"deferred"`)

	// Opt-out watch_events=false WITH channel_id must NOT trigger deferred watch.
	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"channel_id": "123456789012345678",
		"accounts": []map[string]any{
			{"alias": "a", "handle": "a.bsky.social", "watch_events": false},
		},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "watches_status")

	// Missing channel_id separately skips watch provisioning.
	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"accounts": []map[string]any{
			{"alias": "b", "handle": "b.bsky.social"},
		},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "watches_status")

	// ResolveProjectID fallback when K8s returns slug and Infisical resolves it.
	slugSrv := NewServer(Deps{
		K8s:                &fakeK8s{modeInfo: k8sboot.ModeInfo{InfisicalProjectSlug: "aerial"}},
		Infisical:          &fakeInfisical{projectID: "resolved-id"},
		EgressOAuthBaseURL: "http://127.0.0.1:1",
	})
	assert.Equal(t, "resolved-id", slugSrv.resolveProjectID(t.Context(), ""))
	assert.Empty(t, NewServer(Deps{}).resolveProjectID(t.Context(), ""))

	rec = httptest.NewRecorder()
	slugSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"oauth_status_error":"unreachable"`)
}

func TestDefaultGitHubAppClient_ReadFile(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	var stubHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stubHits.Add(1)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/2/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"inst-tok","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/cfg/contents/config.yaml":
			encoded := base64.StdEncoding.EncodeToString([]byte("timezone: UTC\n"))
			_ = json.NewEncoder(w).Encode(map[string]string{"content": encoded, "encoding": "base64"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/cfg/contents/err.yaml":
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/cfg/contents/badjson.yaml":
			_, _ = w.Write([]byte("{bad"))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/cfg/contents/badb64.yaml":
			_ = json.NewEncoder(w).Encode(map[string]string{"content": "!!!not-base64!!!", "encoding": "base64"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	stubURL, err := url.Parse(srv.URL)
	require.NoError(t, err)
	localOnlyClient := &http.Client{
		Transport: hostRestrictedTransport{
			allowedHost: stubURL.Host,
			base:        srv.Client().Transport,
		},
	}
	client := defaultGitHubAppClient{apiBaseURL: srv.URL, httpClient: localOnlyClient}
	opts := githubapp.ConfigPROptions{
		AppID:          1,
		InstallationID: 2,
		PrivateKeyPEM:  string(pemBytes),
		Owner:          "org",
		Repo:           "cfg",
	}

	got, found, err := client.ReadFile(t.Context(), opts, "config.yaml")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "timezone: UTC\n", got)

	_, found, err = client.ReadFile(t.Context(), opts, "missing.yaml")
	require.NoError(t, err)
	assert.False(t, found)

	_, _, err = client.ReadFile(t.Context(), opts, "err.yaml")
	assert.Error(t, err)
	_, _, err = client.ReadFile(t.Context(), opts, "badjson.yaml")
	assert.Error(t, err)
	_, _, err = client.ReadFile(t.Context(), opts, "badb64.yaml")
	assert.Error(t, err)

	// CreateConfigPR forwards apiBaseURL and httpClient to the stub server.
	stubHits.Store(0)
	opts.Branch = "setup/test"
	opts.Title = "test"
	opts.Files = map[string]string{"a.txt": "hi"}
	_, err = client.CreateConfigPR(t.Context(), opts)
	assert.Error(t, err)
	assert.Positive(t, stubHits.Load())
}

type hostRestrictedTransport struct {
	allowedHost string
	base        http.RoundTripper
}

func (h hostRestrictedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != h.allowedHost {
		return nil, errors.New("unexpected external host: " + req.URL.Host)
	}
	return h.base.RoundTrip(req)
}

func TestServer_CallbackAndStorageEdgeGuards(t *testing.T) {
	t.Parallel()

	// Callback with valid state but missing code -> 400.
	empty := NewServer(Deps{})
	st, err := empty.issueManifestState(t.Context())
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	empty.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?state="+st, nil))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Callback with valid state and code but no credential store -> 503.
	st, err = empty.issueManifestState(t.Context())
	require.NoError(t, err)
	rec = httptest.NewRecorder()
	empty.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=c&state="+st, nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// storeGitHubAppCreds returns error when no store is configured.
	assert.Error(t, empty.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{AppID: 1, PEM: "P"}))

	// Addon secrets submitted without Infisical configured -> 503.
	rec = httptest.NewRecorder()
	empty.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", map[string]any{
		"secrets": map[string]string{"CLOUDFLARE_MCP_TOKEN": "tok"},
	}))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// Addon PR with conflicting oauth2 callback_base_url -> 400.
	conflictSrv := NewServer(Deps{
		GitHubApp: &fakeGitHubApp{
			existingFiles: map[string]string{
				oauthYAMLPath: "callback_base_url: https://old.example.com\nproviders:\n  other:\n    auth_type: oauth2\n",
			},
		},
	})
	rec = httptest.NewRecorder()
	conflictSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/x", map[string]any{
		"client_id":              "cid",
		"callback_base_url":      "https://new.example.com",
		"accounts":               []map[string]any{{"alias": "main"}},
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Expired manifest state is rejected on direct consumption.
	empty.mu.Lock()
	empty.manifestStates["expired-consume"] = time.Now().Add(-time.Minute)
	empty.mu.Unlock()
	assert.False(t, empty.consumeManifestState(t.Context(), "expired-consume"))
	assert.False(t, empty.consumeManifestState(t.Context(), ""))

	// Expired manifest state is pruned when issuing a new state.
	empty.mu.Lock()
	empty.manifestStates["expired-prune"] = time.Now().Add(-time.Minute)
	empty.mu.Unlock()
	_, err = empty.issueManifestState(t.Context())
	require.NoError(t, err)
	empty.mu.Lock()
	_, stillPresent := empty.manifestStates["expired-prune"]
	empty.mu.Unlock()
	assert.False(t, stillPresent)

	// handleEnginesAuth returns 502 when existing config.yaml is malformed.
	badCfgSrv := NewServer(Deps{
		Infisical:          &fakeInfisical{projectID: "p1"},
		InfisicalProjectID: "p1",
		GitHubApp: &fakeGitHubApp{
			existingFiles: map[string]string{"config.yaml": ":\tinvalid"},
		},
	})
	rec = httptest.NewRecorder()
	badCfgSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":                 "agy",
		"set_default":            true,
		"secrets":                map[string]string{"GEMINI_HARNESS_API_KEY": "k"},
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	// createAddonPR returns 502 when ReadFile fails without calling CreateConfigPR.
	readFailGH := &fakeGitHubApp{readErr: errors.New("read fail")}
	readFailSrv := NewServer(Deps{
		GitHubApp: readFailGH,
	})
	_, status, err := readFailSrv.createAddonPR(t.Context(), "cloudflare", configPRParams{
		AppID: 1, InstallationID: 2, PrivateKeyPEM: "P", Owner: "o", Repo: "r",
	}, addons.RenderedAddon{
		Files: map[string]string{oauthYAMLPath: "providers:\n  cloudflare:\n    auth_type: static\n"},
	})
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadGateway, status)
	assert.Empty(t, readFailGH.lastPROpts.Branch)

	// Infisical-only hasCredentialStore returns true when project resolves.
	infOnly := NewServer(Deps{Infisical: &fakeInfisical{projectID: "p1"}, InfisicalProjectID: "p1"})
	assert.True(t, infOnly.hasCredentialStore(t.Context()))

	// ClusterStatus error -> 502; ApplyFluxGitRepository error -> 502.
	k8sPartialErr := NewServer(Deps{
		K8s:       &fakeK8s{clusterErr: errors.New("cluster fail"), fluxErr: errors.New("flux fail")},
		GitHubApp: &fakeGitHubApp{},
	})
	rec = httptest.NewRecorder()
	k8sPartialErr.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	rec = httptest.NewRecorder()
	k8sPartialErr.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	// defaultGitHubAppClient.ReadFile rejects invalid PEM.
	_, _, err = (defaultGitHubAppClient{}).ReadFile(t.Context(), githubapp.ConfigPROptions{PrivateKeyPEM: "bad"}, "config.yaml")
	assert.Error(t, err)
}

func TestServer_Day2Refusals(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}}
	inf := &fakeInfisical{projectID: "proj-1"}
	s := NewServer(Deps{
		K8s:                k8s,
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubApp: &fakeGitHubApp{
			creds: githubapp.AppCredentials{AppID: 99, PEM: "PEM"},
		},
	})
	h := s.Handler()

	// POST /api/bootstrap -> 403, no secret or Flux writes (valid payload so Day-2 guard is what stops execution).
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, k8s.fluxRepo)

	// POST /api/github/manifest -> 403.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{
		"name":         "aerial-setup",
		"redirect_url": "http://setup.lan:8090/api/github/callback",
	}))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// GET /api/github/callback -> 403, no secret or Infisical writes.
	state, err := s.issueManifestState(t.Context())
	require.NoError(t, err)
	k8s.secrets = nil
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=abc&state="+state, nil))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, inf.stored)
}

func TestServer_DetectModeErrorFailsClosed(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{detectErr: errors.New("apiserver unreachable")}
	inf := &fakeInfisical{projectID: "proj-1"}
	s := NewServer(Deps{
		K8s:                k8s,
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubApp: &fakeGitHubApp{
			creds: githubapp.AppCredentials{AppID: 99, PEM: "PEM"},
		},
	})
	h := s.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/o/r",
		"github_app_id":          1,
		"github_installation_id": 2,
		"github_private_key_pem": "PEM",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, k8s.fluxRepo)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{
		"name":         "aerial-setup",
		"redirect_url": "http://setup.lan:8090/api/github/callback",
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	state, err := s.issueManifestState(t.Context())
	require.NoError(t, err)
	k8s.secrets = nil
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=abc&state="+state, nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, inf.stored)
}

func TestServer_DurableGitHubAppCredsInDay2(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 12, HTMLURL: "https://github.com/o/r/pull/12"},
	}
	s := NewServer(Deps{
		K8s:                     &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}},
		GitHubApp:               gh,
		GitHubAppID:             42,
		GitHubAppInstallationID: 77,
		GitHubAppPrivateKeyPEM:  "DURABLE-PEM",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{
		"assistant_name":    "Nova",
		"config_repo_owner": "o",
		"config_repo_name":  "r",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"https://github.com/o/r/pull/12"`)
	assert.NotContains(t, rec.Body.String(), `"pr_skipped"`)
	assert.Equal(t, int64(42), gh.lastPROpts.AppID)
	assert.Equal(t, int64(77), gh.lastPROpts.InstallationID)
	assert.Equal(t, "DURABLE-PEM", gh.lastPROpts.PrivateKeyPEM)
}

func TestServer_ClusterHeartbeatDay2(t *testing.T) {
	t.Parallel()

	haro := &fakeHaro{}
	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}}
	s := NewServer(Deps{K8s: k8s, Haro: haro})
	h := s.Handler()

	// Day-2 safe provisioning succeeds without touching secrets or Flux.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{
		"system_channel_id": "1234567890",
		"timezone":          "America/Los_Angeles",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"provisioned"`)
	assert.Equal(t, 1, haro.clusterCalls)
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, k8s.fluxRepo)

	// Missing channel ID -> 400.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Malformed JSON -> 400.
	badReq := httptest.NewRequest(http.MethodPost, "/api/heartbeat/cluster", bytes.NewBufferString("{"))
	badReq.Host = "setup.lan:8090"
	badReq.Header.Set("Origin", "http://setup.lan:8090")
	badReq.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, badReq)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Transient Haro dial/DNS error -> 200 OK deferred (no raw DNS/dial error leak on first boot).
	haroDialErrSrv := NewServer(Deps{Haro: &fakeHaro{err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no such host")}}})
	rec = httptest.NewRecorder()
	haroDialErrSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{
		"system_channel_id": "1234567890",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"deferred"`)

	// Transient Haro 5xx error -> 200 OK deferred.
	haro503Srv := NewServer(Deps{Haro: &fakeHaro{err: oops.In(errDomain).With("status_code", http.StatusServiceUnavailable).New("haro unavailable")}})
	rec = httptest.NewRecorder()
	haro503Srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{
		"system_channel_id": "1234567890",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"deferred"`)

	// Permanent Haro error -> 502 Bad Gateway with sanitized error (not deferred).
	haroPermErrSrv := NewServer(Deps{Haro: &fakeHaro{err: errors.New("invalid channel_id")}})
	rec = httptest.NewRecorder()
	haroPermErrSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{
		"system_channel_id": "1234567890",
	}))
	require.Equal(t, http.StatusBadGateway, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"deferred"`)
	assert.NotContains(t, rec.Body.String(), "invalid channel_id")

	// Nil Haro -> 200 OK deferred.
	noHaroSrv := NewServer(Deps{})
	rec = httptest.NewRecorder()
	noHaroSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/heartbeat/cluster", map[string]any{
		"system_channel_id": "1234567890",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"deferred"`)
}

func TestServer_BootstrapRequiresGitHubAppAndPatchesOverrides(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 55, HTMLURL: "https://github.com/o/r/pull/55"},
		existingFiles: map[string]string{
			clusterOverridesPath: "spec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/o/r.git\n",
		},
	}
	s := NewServer(Deps{K8s: k8s, GitHubApp: gh})
	h := s.Handler()

	// Missing GitHub App credentials -> 400 with field names, no secret/Flux writes.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token": "tok",
		"config_repo_url":   "https://github.com/o/r.git",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "github_app_id")
	assert.Contains(t, rec.Body.String(), "github_installation_id")
	assert.Contains(t, rec.Body.String(), "github_private_key_pem")
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, k8s.fluxRepo)

	// Non-GitHub config_repo_url with omitted owner/repo -> 400 before any secret/Flux writes.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://git.example.com/custom/repo.git",
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
	}))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "config_repo_owner")
	assert.Contains(t, rec.Body.String(), "config_repo_name")
	assert.Empty(t, k8s.secrets)
	assert.Empty(t, k8s.fluxRepo)

	// Complete credentials with omitted owner/repo -> derived from config_repo_url and patches k8s/cluster-overrides.yaml in PR.
	// Complete credentials with custom repo URL override pre-filled repo name and replace template placeholders.
	ghWithPlaceholders := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 55, HTMLURL: "https://github.com/myorg/my-config/pull/55"},
		existingFiles: map[string]string{
			clusterOverridesPath: "spec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/your-github-username/aerial-config.git\n",
			vanadisConfigPath:    "port: 4025\nvanadis_restate:\n  github_owner: your-github-username\n  github_credential: pat\n",
			synapseConfigPath:    "github_owner: your-github-username\n",
		},
	}
	placeholderSrv := NewServer(Deps{K8s: &fakeK8s{}, GitHubApp: ghWithPlaceholders})
	rec = httptest.NewRecorder()
	placeholderSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "https://github.com/myorg/my-config.git",
		"config_repo_name":       "aerial-config",
		"system_channel_id":      "123456789012345678",
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "myorg", ghWithPlaceholders.lastPROpts.Owner)
	assert.Equal(t, "my-config", ghWithPlaceholders.lastPROpts.Repo)
	assert.Contains(t, ghWithPlaceholders.lastPROpts.Files[clusterOverridesPath], "AERIAL_CONFIG_REPO_URL: https://github.com/myorg/my-config.git")
	assert.Contains(t, ghWithPlaceholders.lastPROpts.Files[clusterOverridesPath], `GITHUB_APP_ID: "42"`)
	assert.Contains(t, ghWithPlaceholders.lastPROpts.Files[clusterOverridesPath], `GITHUB_APP_INSTALLATION_ID: "77"`)
	vanadisPatched := ghWithPlaceholders.lastPROpts.Files[vanadisConfigPath]
	assert.Contains(t, vanadisPatched, "port: 4025")
	assert.Contains(t, vanadisPatched, "github_credential: app")
	assert.NotContains(t, vanadisPatched, "github_app_id")
	synapsePatched := ghWithPlaceholders.lastPROpts.Files[synapseConfigPath]
	assert.NotContains(t, synapsePatched, "github_app_id")
	cfgPatched := ghWithPlaceholders.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, cfgPatched, "config_repo:")
	assert.Contains(t, cfgPatched, "owner: myorg")
	assert.Contains(t, cfgPatched, "name: my-config")
	assert.Contains(t, cfgPatched, `github_app_id: "42"`)
	assert.Contains(t, synapsePatched, `system_channel_id: "123456789012345678"`)
	assert.Contains(t, rec.Body.String(), `"overrides_pr_included":true`)
	assert.Contains(t, rec.Body.String(), `"overrides_patched":true`)

	// Missing cluster-overrides.yaml reports overrides_patched=false and overrides_warning.
	missingOverridesSrv := NewServer(Deps{
		K8s:       &fakeK8s{},
		GitHubApp: &fakeGitHubApp{pr: githubapp.PRResult{Number: 56, HTMLURL: "https://github.com/o/r/pull/56"}},
	})
	rec = httptest.NewRecorder()
	missingOverridesSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "tok",
		"config_repo_url":        "git@github.com:o/r.git",
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"overrides_patched":false`)
	assert.Contains(t, rec.Body.String(), `"overrides_warning"`)
	// Multi-document YAML: keys are inserted into aerial-core, NOT an unrelated earlier substitute block.
	multiDoc := "apiVersion: kustomize.toolkit.fluxcd.io/v1\nmetadata:\n  name: other-app\nspec:\n  postBuild:\n    substitute:\n      FOO: bar\n---\napiVersion: kustomize.toolkit.fluxcd.io/v1\nmetadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      AERIAL_CONFIG_REPO_URL: https://github.com/o/r.git\n"
	updated, changed, placed := patchClusterOverridesGitHubApp(multiDoc, 42, 77)
	assert.True(t, changed)
	assert.True(t, placed)
	parts := strings.Split(updated, "\n---\n")
	require.Len(t, parts, 2)
	assert.NotContains(t, parts[0], "GITHUB_APP_ID")
	assert.Contains(t, parts[1], `GITHUB_APP_ID: "42"`)
	assert.Contains(t, parts[1], `GITHUB_APP_INSTALLATION_ID: "77"`)
	// Existing keys in aerial-core are updated in place; unrelated doc without anchor returns placed=false.
	updated, changed, placed = patchClusterOverridesGitHubApp(
		"metadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      GITHUB_APP_ID: \"1\"\n      GITHUB_APP_INSTALLATION_ID: \"2\"\n",
		42, 77,
	)
	assert.True(t, changed)
	assert.True(t, placed)
	assert.Contains(t, updated, `GITHUB_APP_ID: "42"`)
	assert.Contains(t, updated, `GITHUB_APP_INSTALLATION_ID: "77"`)
	// Missing substitute block in aerial-core or unrelated document -> placed=false.
	_, changed, placed = patchClusterOverridesGitHubApp("metadata:\n  name: other\nspec:\n  postBuild:\n    substitute:\n      FOO: bar\n", 42, 77)
	assert.False(t, changed)
	assert.False(t, placed)
	_, changed, placed = patchClusterOverridesGitHubApp("metadata:\n  name: aerial-core\nspec:\n  prune: true\n", 42, 77)
	assert.False(t, changed)
	assert.False(t, placed)
	// parseGitHubRepoURL edge cases.
	o, r, ok := parseGitHubRepoURL("https://github.com/org/aerial-config.git")
	assert.True(t, ok)
	assert.Equal(t, "org", o)
	assert.Equal(t, "aerial-config", r)
	o, r, ok = parseGitHubRepoURL("git@github.com:org/aerial-config.git")
	assert.True(t, ok)
	assert.Equal(t, "org", o)
	assert.Equal(t, "aerial-config", r)
	_, _, ok = parseGitHubRepoURL("https://gitlab.com/org/repo")
	assert.False(t, ok)
	_, _, ok = parseGitHubRepoURL("https://github.com/only-owner")
	assert.False(t, ok)
}
