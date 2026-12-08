package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/discordbot"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type fakeInfisical struct {
	projectID string
	stored    map[string]string
	err       error
}

func (f *fakeInfisical) ResolveProjectID(_ context.Context, _ string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.projectID, nil
}

func (f *fakeInfisical) UpsertSecret(_ context.Context, _, _, key, value string) error {
	if f.err != nil {
		return f.err
	}
	if f.stored == nil {
		f.stored = make(map[string]string)
	}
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

type fakeK8s struct {
	modeInfo k8sboot.ModeInfo
	cluster  k8sboot.ClusterSummary
	secrets  map[string][]byte
	fluxRepo string
	err      error
}

func (f *fakeK8s) DetectMode(_ context.Context) (k8sboot.ModeInfo, error) {
	return f.modeInfo, f.err
}

func (f *fakeK8s) ClusterStatus(_ context.Context) (k8sboot.ClusterSummary, error) {
	return f.cluster, f.err
}

func (f *fakeK8s) ApplyBootstrapSecrets(_ context.Context, data map[string][]byte) error {
	if f.err != nil {
		return f.err
	}
	f.secrets = data
	return nil
}

func (f *fakeK8s) ApplyFluxGitRepository(_ context.Context, repoURL, _ string) error {
	if f.err != nil {
		return f.err
	}
	f.fluxRepo = repoURL
	return nil
}

type fakeDiscord struct {
	id  discordbot.BotIdentity
	err error
}

func (f *fakeDiscord) VerifyBotToken(_ context.Context, _ string) (discordbot.BotIdentity, error) {
	return f.id, f.err
}

type fakeHaro struct {
	inboxCalls   int
	clusterCalls int
	socialCalls  int
	err          error
}

func (f *fakeHaro) ProvisionInboxHeartbeat(_ context.Context, _ haroclient.GoogleHeartbeatOptions) error {
	f.inboxCalls++
	return f.err
}

func (f *fakeHaro) ProvisionClusterTelemetryHeartbeat(_ context.Context, _ haroclient.ClusterHeartbeatOptions) error {
	f.clusterCalls++
	return f.err
}

func (f *fakeHaro) ProvisionSocialEventWatches(_ context.Context, _ haroclient.SocialWatchOptions) error {
	f.socialCalls++
	return f.err
}

type fakeGitHubApp struct {
	creds githubapp.AppCredentials
	pr    githubapp.PRResult
	err   error
}

func (f *fakeGitHubApp) ExchangeManifestCode(_ context.Context, _ string) (githubapp.AppCredentials, error) {
	return f.creds, f.err
}

func (f *fakeGitHubApp) CreateConfigPR(_ context.Context, _ githubapp.ConfigPROptions) (githubapp.PRResult, error) {
	return f.pr, f.err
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
		Infisical: &fakeInfisical{
			projectID: "proj-1",
			stored:    map[string]string{"DISCORD_BOT_TOKEN": "raw-bot-value-xyz"},
		},
		EgressOAuthBaseURL: oauthSrv.URL,
		HTTPClient:         oauthSrv.Client(),
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"day2"`)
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
	assert.Contains(t, rec.Body.String(), `"aerial-setup"`)

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"app_id":42`)
	assert.NotContains(t, rec.Body.String(), "PRIVATE-KEY-PEM-SECRET")
	assert.Equal(t, []byte("PRIVATE-KEY-PEM-SECRET"), k8s.secrets["GITHUB_APP_PRIVATE_KEY"])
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
	assert.NotContains(t, rec.Body.String(), "gem-secret")

	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/addons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"google"`)

	// Google addon with heartbeat provisioning.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"channel_id":      "123456789012345678",
		"primary_email":   "user@example.com",
		"enable_gmail":    true,
		"enable_calendar": true,
		"secrets":         map[string]string{"GOOGLE_OAUTH_CLIENT_ID": "cid"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"heartbeat_status":"provisioned"`)
	assert.Equal(t, 1, haro.inboxCalls)

	// Bluesky addon with social watches.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"channel_id": "123456789012345678",
		"accounts": []map[string]any{
			{"alias": "main", "handle": "example.bsky.social", "require_approval_on_writes": true},
		},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"watches_status":"provisioned"`)
	assert.Equal(t, 1, haro.socialCalls)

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
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", http.NoBody))
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Bad JSON & validation errors.
	s := NewServer(Deps{
		K8s:       &fakeK8s{},
		Infisical: &fakeInfisical{projectID: "p1"},
		Discord:   &fakeDiscord{err: errors.New("invalid")},
		GitHubApp: &fakeGitHubApp{pr: githubapp.PRResult{Number: 9, HTMLURL: "https://github.com/o/r/pull/9"}},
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

	addonPayload := map[string]any{}
	maps.Copy(addonPayload, prFields)
	rec = httptest.NewRecorder()
	sh.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", addonPayload))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"number":9`)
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

	rec = httptest.NewRecorder()
	fh.ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/github/callback?code=c", nil))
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
		"secrets": map[string]string{"GOOGLE_OAUTH_CLIENT_ID": "cid"},
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)

	// Deferred heartbeat and watches when Haro is nil.
	noHaro := NewServer(Deps{K8s: &fakeK8s{}})
	rec = httptest.NewRecorder()
	noHaro.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token": "tok",
		"config_repo_url":   "https://github.com/o/r",
		"system_channel_id": "123",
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

	// Default GitHubApp client error paths (no network).
	defGH := defaultGitHubAppClient{}
	_, err := defGH.ExchangeManifestCode(t.Context(), "")
	assert.Error(t, err)
	_, err = defGH.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{})
	assert.Error(t, err)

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

	// Bad JSON across POST handlers.
	for _, ep := range []string{"/api/discord/verify", "/api/github/manifest", "/api/bootstrap", "/api/engines/auth", "/api/addons/google"} {
		badReq := httptest.NewRequest(http.MethodPost, ep, bytes.NewBufferString("{bad"))
		badReq.Host = "setup.lan:8090"
		badReq.Header.Set("Origin", "http://setup.lan:8090")
		badReq.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		r := httptest.NewRecorder()
		failSrv.Handler().ServeHTTP(r, badReq)
		assert.GreaterOrEqual(t, r.Code, http.StatusBadRequest)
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
			err:   errors.New("pr fail"),
		},
	})
	err := infErrSrv.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{AppID: 1, PEM: "PEM"})
	assert.Error(t, err)

	rec := httptest.NewRecorder()
	infErrSrv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token": "tok",
		"config_repo_url":   "https://github.com/o/r",
		"system_channel_id": "123",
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
		GitHubApp:          &fakeGitHubApp{err: errors.New("pr fail")},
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

	// Opt-out heartbeat & watches.
	falseVal := false
	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"enable_gmail":        true,
		"provision_heartbeat": &falseVal,
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "heartbeat_status")

	rec = httptest.NewRecorder()
	okInfFailPR.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"accounts": []map[string]any{
			{"alias": "a", "handle": "a.bsky.social", "watch_events": false},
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
