package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type fakeSecretReaderInfisical struct {
	fakeInfisical

	getErr     error
	upsertErr  error
	upsertKeys []string
}

func newFakeSecretInfisical(projectID string, stored map[string]string) *fakeSecretReaderInfisical {
	f := &fakeSecretReaderInfisical{}
	f.projectID = projectID
	f.stored = stored
	return f
}

func (f *fakeK8s) GetTailscaleFunnelFQDN(_ context.Context) (string, error) {
	if f.funnelErr != nil {
		return "", f.funnelErr
	}
	return f.funnelFQDN, f.err
}

func (f *fakeK8s) InspectTailscaleFunnelHealth(_ context.Context) (k8sboot.TailscaleFunnelHealth, error) {
	if f.funnelHealthErr != nil {
		return k8sboot.TailscaleFunnelHealth{}, f.funnelHealthErr
	}
	return f.funnelHealth, f.err
}

func (f *fakeK8s) InspectGoogleMCPStatus(_ context.Context) (k8sboot.GoogleMCPPodStatus, error) {
	if f.googleMCPStatusErr != nil {
		return k8sboot.GoogleMCPPodStatus{}, f.googleMCPStatusErr
	}
	return f.googleMCPStatus, f.err
}

func (f *fakeK8s) ReconcileFluxGitRepository(_ context.Context, name string) error {
	f.reconcileFluxCalls = append(f.reconcileFluxCalls, name)
	if f.reconcileFluxErr != nil {
		return f.reconcileFluxErr
	}
	return f.err
}

func (f *fakeGitHubApp) GetAppInfo(_ context.Context, _ int64, _ string) (githubapp.AppInfo, error) {
	if f.appInfoErr != nil {
		return githubapp.AppInfo{}, f.appInfoErr
	}
	return f.appInfo, f.err
}

func (f *fakeGitHubApp) GetWebhookConfig(_ context.Context, _ int64, _ string) (githubapp.WebhookConfig, error) {
	if f.getWebhookErr != nil {
		return githubapp.WebhookConfig{}, f.getWebhookErr
	}
	return f.webhookCfg, f.err
}

func (f *fakeGitHubApp) UpdateWebhookConfig(_ context.Context, _ int64, _, webhookURL, secret string) error {
	f.updateWebhookCalls++
	f.updatedWebhookURL = webhookURL
	f.updatedWebhookSec = secret
	if f.updateWebhookErr != nil {
		return f.updateWebhookErr
	}
	return f.err
}

func (f *fakeSecretReaderInfisical) GetSecret(_ context.Context, _, _, key string) (string, bool, error) {
	if f.getErr != nil {
		return "", false, f.getErr
	}
	if f.err != nil {
		return "", false, f.err
	}
	v, ok := f.stored[key]
	return v, ok, nil
}

func (f *fakeSecretReaderInfisical) UpsertSecret(ctx context.Context, projectID, env, key, value string) error {
	f.upsertKeys = append(f.upsertKeys, key)
	if f.upsertErr != nil {
		return f.upsertErr
	}
	return f.fakeInfisical.UpsertSecret(ctx, projectID, env, key, value)
}

func TestServer_StoreGitHubAppCreds_WebhookSecret(t *testing.T) {
	t.Parallel()

	t.Run("persists new webhook secret to k8s and infisical", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		inf := newFakeSecretInfisical("proj-1", map[string]string{})
		s := NewServer(Deps{K8s: k8s, Infisical: inf, InfisicalProjectID: "proj-1"})
		err := s.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{
			AppID:         42,
			PEM:           "pem-body",
			WebhookSecret: "whsec-initial",
		})
		require.NoError(t, err)
		assert.Equal(t, []byte("whsec-initial"), k8s.secrets["GITHUB_WEBHOOK_SECRET"])
		assert.Equal(t, "whsec-initial", inf.stored["GITHUB_WEBHOOK_SECRET"])
	})

	t.Run("does not overwrite existing infisical webhook secret", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		inf := newFakeSecretInfisical("proj-1", map[string]string{
			"GITHUB_WEBHOOK_SECRET": "whsec-existing",
		})
		s := NewServer(Deps{K8s: k8s, Infisical: inf, InfisicalProjectID: "proj-1"})
		err := s.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{
			AppID:         42,
			PEM:           "pem-body",
			WebhookSecret: "whsec-new-ignored",
		})
		require.NoError(t, err)
		assert.Equal(t, []byte("whsec-existing"), k8s.secrets["GITHUB_WEBHOOK_SECRET"])
		assert.Equal(t, "whsec-existing", inf.stored["GITHUB_WEBHOOK_SECRET"])
		assert.NotContains(t, inf.upsertKeys, "GITHUB_WEBHOOK_SECRET")
	})
}

func TestServer_WebhookStatus(t *testing.T) {
	t.Parallel()

	allEvents := []string{"push", "pull_request", "pull_request_review", "check_run", "workflow_run"}

	tests := []struct {
		name           string
		appID          int64
		appPEM         string
		infisicalCreds map[string]string
		funnelFQDN     string
		hookURL        string
		events         []string
		ownerType      string
		wantStatus     string
		wantFunnel     bool
		wantWired      bool
		wantEventsOK   bool
		wantSettings   string
	}{
		{
			name:       "github app not configured",
			wantStatus: webhookStatusGitHubAppNotConfigured,
		},
		{
			name:       "waiting for funnel",
			appID:      42,
			appPEM:     "pem-key",
			wantStatus: webhookStatusWaitingForFunnel,
		},
		{
			name: "wired via infisical fallback creds",
			infisicalCreds: map[string]string{
				"GITHUB_APP_PRIVATE_KEY": "pem-from-infisical",
			},
			funnelFQDN:   "aerial.tail1234.ts.net",
			hookURL:      "https://aerial.tail1234.ts.net/webhooks/github",
			events:       allEvents,
			ownerType:    "User",
			wantStatus:   webhookStatusWired,
			wantFunnel:   true,
			wantWired:    true,
			wantEventsOK: true,
			wantSettings: "https://github.com/settings/apps/aerial-bot",
		},
		{
			name:         "different existing url reports funnel ready and unwired",
			appID:        42,
			appPEM:       "pem-key",
			funnelFQDN:   "aerial.tail1234.ts.net",
			hookURL:      "https://webhooks.example.org/github",
			events:       []string{"push"},
			ownerType:    "Organization",
			wantStatus:   webhookStatusWaitingForFunnel,
			wantFunnel:   true,
			wantWired:    false,
			wantEventsOK: false,
			wantSettings: "https://github.com/organizations/acme/settings/apps/aerial-bot",
		},
		{
			name:         "funnel ready but placeholder url still set",
			appID:        42,
			appPEM:       "pem-key",
			funnelFQDN:   "aerial.tail1234.ts.net",
			hookURL:      githubapp.DefaultWebhookPlaceholderURL,
			events:       allEvents,
			ownerType:    "User",
			wantStatus:   webhookStatusWaitingForFunnel,
			wantFunnel:   true,
			wantWired:    false,
			wantEventsOK: true,
			wantSettings: "https://github.com/settings/apps/aerial-bot",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inf := newFakeSecretInfisical("proj-1", tc.infisicalCreds)
			gh := &fakeGitHubApp{
				webhookCfg: githubapp.WebhookConfig{URL: tc.hookURL},
				appInfo: githubapp.AppInfo{
					Slug:       "aerial-bot",
					OwnerLogin: "acme",
					OwnerType:  tc.ownerType,
					Events:     tc.events,
				},
			}
			fk := &fakeK8s{funnelFQDN: tc.funnelFQDN}
			if tc.appID == 0 && len(tc.infisicalCreds) > 0 {
				fk.wizardState = map[string][]byte{"GITHUB_APP_ID": []byte("42")}
			}
			s := NewServer(Deps{
				K8s:                    fk,
				Infisical:              inf,
				InfisicalProjectID:     "proj-1",
				GitHubApp:              gh,
				GitHubAppID:            tc.appID,
				GitHubAppPrivateKeyPEM: tc.appPEM,
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/webhooks/status", nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var got webhookSyncResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantFunnel, got.FunnelReady)
			assert.Equal(t, tc.wantWired, got.GitHubWired)
			assert.Equal(t, tc.wantEventsOK, got.GitHubEventsConfigured)
			assert.Equal(t, tc.wantSettings, got.GitHubAppSettingsURL)
			assert.Zero(t, gh.updateWebhookCalls)
			assert.Empty(t, inf.upsertKeys)
		})
	}
}

func TestServer_WebhookSync(t *testing.T) {
	t.Parallel()

	allEvents := []string{"push", "pull_request", "pull_request_review", "check_run", "workflow_run"}

	t.Run("wires placeholder url using existing infisical secret", func(t *testing.T) {
		t.Parallel()
		inf := newFakeSecretInfisical("proj-1", map[string]string{
			"GITHUB_WEBHOOK_SECRET": "existing-secret-hex",
		})
		gh := &fakeGitHubApp{
			webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL},
			appInfo:    githubapp.AppInfo{Slug: "aerial-bot", OwnerType: "User", Events: allEvents},
		}
		s := NewServer(Deps{
			K8s:                    &fakeK8s{funnelFQDN: "aerial.tail1234.ts.net"},
			Infisical:              inf,
			InfisicalProjectID:     "proj-1",
			GitHubApp:              gh,
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-key",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", map[string]any{}))
		require.Equal(t, http.StatusOK, rec.Code)

		var got webhookSyncResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, webhookStatusWired, got.Status)
		assert.True(t, got.FunnelReady)
		assert.True(t, got.GitHubWired)
		assert.True(t, got.GitHubEventsConfigured)
		assert.False(t, got.SynapseSyncPending)
		assert.Equal(t, "https://aerial.tail1234.ts.net/webhooks/github", gh.updatedWebhookURL)
		assert.Equal(t, "existing-secret-hex", gh.updatedWebhookSec)
		assert.Empty(t, inf.upsertKeys)
	})

	t.Run("generates secret when missing in infisical and marks synapse sync pending", func(t *testing.T) {
		t.Parallel()
		inf := newFakeSecretInfisical("proj-1", map[string]string{})
		gh := &fakeGitHubApp{
			webhookCfg: githubapp.WebhookConfig{URL: "https://old.tail1234.ts.net/webhooks/github"},
			appInfo:    githubapp.AppInfo{Slug: "aerial-bot", OwnerType: "User", Events: allEvents},
		}
		s := NewServer(Deps{
			K8s:                    &fakeK8s{funnelFQDN: "new.tail1234.ts.net"},
			Infisical:              inf,
			InfisicalProjectID:     "proj-1",
			GitHubApp:              gh,
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-key",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		var got webhookSyncResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, webhookStatusWired, got.Status)
		assert.True(t, got.SynapseSyncPending)
		assert.Len(t, inf.stored["GITHUB_WEBHOOK_SECRET"], 64)
		assert.Equal(t, inf.stored["GITHUB_WEBHOOK_SECRET"], gh.updatedWebhookSec)
	})

	t.Run("overwrites existing non-funnel url with funnel url", func(t *testing.T) {
		t.Parallel()
		inf := newFakeSecretInfisical("proj-1", map[string]string{"GITHUB_WEBHOOK_SECRET": "sec"})
		gh := &fakeGitHubApp{
			webhookCfg: githubapp.WebhookConfig{URL: "https://custom.domain.dev/webhooks/github"},
			appInfo:    githubapp.AppInfo{Slug: "aerial-bot", OwnerType: "User", Events: allEvents},
		}
		s := NewServer(Deps{
			K8s:                    &fakeK8s{funnelFQDN: "aerial.tail1234.ts.net"},
			Infisical:              inf,
			InfisicalProjectID:     "proj-1",
			GitHubApp:              gh,
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-key",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", map[string]any{}))
		require.Equal(t, http.StatusOK, rec.Code)

		var got webhookSyncResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		assert.Equal(t, webhookStatusWired, got.Status)
		assert.Equal(t, "https://aerial.tail1234.ts.net/webhooks/github", got.CurrentURL)
		assert.Equal(t, "https://aerial.tail1234.ts.net/webhooks/github", got.WebhookURL)
		assert.Equal(t, 1, gh.updateWebhookCalls)
	})

	t.Run("transient infisical GetSecret error returns 502 without clobbering", func(t *testing.T) {
		t.Parallel()
		inf := newFakeSecretInfisical("proj-1", nil)
		inf.getErr = errors.New("infisical timeout")
		gh := &fakeGitHubApp{
			webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL},
		}
		s := NewServer(Deps{
			K8s:                    &fakeK8s{funnelFQDN: "aerial.tail1234.ts.net"},
			Infisical:              inf,
			InfisicalProjectID:     "proj-1",
			GitHubApp:              gh,
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-key",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
		require.Equal(t, http.StatusBadGateway, rec.Code)
		assert.Empty(t, inf.upsertKeys)
		assert.Zero(t, gh.updateWebhookCalls)
	})
}

func TestServer_WebhookHandlers_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("sync nil k8s waits for funnel", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{GitHubAppID: 42, GitHubAppPrivateKeyPEM: "pem"})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("status and sync upstream errors return 502 or 503", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			method     string
			path       string
			k8s        K8sClient
			inf        InfisicalClient
			projectID  string
			gh         GitHubAppClient
			wantStatus int
		}{
			{
				name:       "status nil k8s waits for funnel",
				method:     http.MethodGet,
				path:       "/api/webhooks/status",
				wantStatus: http.StatusOK,
			},
			{
				name:       "status k8s error",
				method:     http.MethodGet,
				path:       "/api/webhooks/status",
				k8s:        &fakeK8s{funnelErr: errors.New("k8s down")},
				wantStatus: http.StatusBadGateway,
			},
			{
				name:       "status get webhook config error",
				method:     http.MethodGet,
				path:       "/api/webhooks/status",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				gh:         &fakeGitHubApp{getWebhookErr: errors.New("gh down")},
				wantStatus: http.StatusBadGateway,
			},
			{
				name:       "status get app info error",
				method:     http.MethodGet,
				path:       "/api/webhooks/status",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				gh:         &fakeGitHubApp{appInfoErr: errors.New("gh app down")},
				wantStatus: http.StatusBadGateway,
			},
			{
				name:       "sync k8s error",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{funnelErr: errors.New("k8s down")},
				wantStatus: http.StatusBadGateway,
			},
			{
				name:       "sync waiting for funnel",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{},
				wantStatus: http.StatusOK,
			},
			{
				name:       "sync missing infisical returns 503",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				gh:         &fakeGitHubApp{webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL}},
				wantStatus: http.StatusServiceUnavailable,
			},
			{
				name:       "sync missing project id returns 503",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				inf:        newFakeSecretInfisical("", nil),
				gh:         &fakeGitHubApp{webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL}},
				wantStatus: http.StatusServiceUnavailable,
			},
			{
				name:       "sync update webhook error",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				inf:        newFakeSecretInfisical("proj-1", map[string]string{"GITHUB_WEBHOOK_SECRET": "sec"}),
				projectID:  "proj-1",
				gh:         &fakeGitHubApp{webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL}, updateWebhookErr: errors.New("patch fail")},
				wantStatus: http.StatusBadGateway,
			},
			{
				name:       "sync get app info error after patch",
				method:     http.MethodPost,
				path:       "/api/webhooks/sync",
				k8s:        &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
				inf:        newFakeSecretInfisical("proj-1", map[string]string{"GITHUB_WEBHOOK_SECRET": "sec"}),
				projectID:  "proj-1",
				gh:         &fakeGitHubApp{webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL}, appInfoErr: errors.New("info fail")},
				wantStatus: http.StatusBadGateway,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				s := NewServer(Deps{
					K8s:                    tc.k8s,
					Infisical:              tc.inf,
					InfisicalProjectID:     tc.projectID,
					GitHubApp:              tc.gh,
					GitHubAppID:            42,
					GitHubAppPrivateKeyPEM: "pem-key",
				})
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, newLocalReq(tc.method, tc.path, nil))
				assert.Equal(t, tc.wantStatus, rec.Code)
			})
		}
	})
}

func TestServer_WebhookSync_UnconfiguredAndUpsertFailure(t *testing.T) {
	t.Parallel()

	t.Run("sync github app not configured and upsert error", func(t *testing.T) {
		t.Parallel()
		sUnconfigured := NewServer(Deps{})
		rec := httptest.NewRecorder()
		sUnconfigured.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), webhookStatusGitHubAppNotConfigured)

		inf := newFakeSecretInfisical("proj-1", map[string]string{})
		inf.upsertErr = errors.New("infisical write failed")
		sUpsertErr := NewServer(Deps{
			K8s:                    &fakeK8s{funnelFQDN: "a.tail1.ts.net"},
			Infisical:              inf,
			InfisicalProjectID:     "proj-1",
			GitHubApp:              &fakeGitHubApp{webhookCfg: githubapp.WebhookConfig{URL: githubapp.DefaultWebhookPlaceholderURL}},
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-key",
		})
		recErr := httptest.NewRecorder()
		sUpsertErr.Handler().ServeHTTP(recErr, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
		assert.Equal(t, http.StatusBadGateway, recErr.Code)
	})

	t.Run("defaultGitHubAppClient webhook methods delegate", func(t *testing.T) {
		t.Parallel()
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

		var gotPatchURL string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/app":
				_, _ = w.Write([]byte(`{"slug":"aerial-bot","owner":{"login":"acme","type":"User"},"events":["push"]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/app/hook/config":
				_, _ = w.Write([]byte(`{"url":"https://a.tail1.ts.net/webhooks/github","content_type":"json","insecure_ssl":"0"}`))
			case r.Method == http.MethodPatch && r.URL.Path == "/app/hook/config":
				var payload map[string]string
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				gotPatchURL = payload["url"]
				w.WriteHeader(http.StatusOK)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c := defaultGitHubAppClient{apiBaseURL: srv.URL, httpClient: srv.Client()}
		info, err := c.GetAppInfo(t.Context(), 42, string(pemBytes))
		require.NoError(t, err)
		assert.Equal(t, "aerial-bot", info.Slug)

		cfg, err := c.GetWebhookConfig(t.Context(), 42, string(pemBytes))
		require.NoError(t, err)
		assert.Equal(t, "https://a.tail1.ts.net/webhooks/github", cfg.URL)

		err = c.UpdateWebhookConfig(t.Context(), 42, string(pemBytes), "https://b.tail1.ts.net/webhooks/github", "sec")
		require.NoError(t, err)
		assert.Equal(t, "https://b.tail1.ts.net/webhooks/github", gotPatchURL)
	})
}

func TestServer_Webhooks_FunnelError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		method          string
		path            string
		funnelFQDN      string
		health          k8sboot.TailscaleFunnelHealth
		healthErr       error
		wantStatus      string
		wantErrorCode   string
		wantErrorSubstr string
	}{
		{
			name:   "status surfaces invalid_auth_key",
			method: http.MethodGet,
			path:   "/api/webhooks/status",
			health: k8sboot.TailscaleFunnelHealth{
				PodPresent:   true,
				ErrorCode:    k8sboot.FunnelErrorInvalidAuthKey,
				ErrorMessage: "Tailscale rejected the auth key",
			},
			wantStatus:      webhookStatusFunnelError,
			wantErrorCode:   k8sboot.FunnelErrorInvalidAuthKey,
			wantErrorSubstr: "Tailscale rejected",
		},
		{
			name:   "sync surfaces funnel_not_enabled",
			method: http.MethodPost,
			path:   "/api/webhooks/sync",
			health: k8sboot.TailscaleFunnelHealth{
				PodPresent:   true,
				ErrorCode:    k8sboot.FunnelErrorFunnelNotEnabled,
				ErrorMessage: "Tailscale Funnel is not enabled",
			},
			wantStatus:      webhookStatusFunnelError,
			wantErrorCode:   k8sboot.FunnelErrorFunnelNotEnabled,
			wantErrorSubstr: "Funnel is not enabled",
		},
		{
			name:       "status surfaces funnel_not_enabled even when fqdn is present",
			method:     http.MethodGet,
			path:       "/api/webhooks/status",
			funnelFQDN: "aerial-edge.tail1234.ts.net",
			health: k8sboot.TailscaleFunnelHealth{
				PodPresent:   true,
				ErrorCode:    k8sboot.FunnelErrorFunnelNotEnabled,
				ErrorMessage: "Tailscale Funnel is not enabled",
			},
			wantStatus:      webhookStatusFunnelError,
			wantErrorCode:   k8sboot.FunnelErrorFunnelNotEnabled,
			wantErrorSubstr: "Funnel is not enabled",
		},
		{
			name:       "sync surfaces funnel_not_enabled even when fqdn is present",
			method:     http.MethodPost,
			path:       "/api/webhooks/sync",
			funnelFQDN: "aerial-edge.tail1234.ts.net",
			health: k8sboot.TailscaleFunnelHealth{
				PodPresent:   true,
				ErrorCode:    k8sboot.FunnelErrorFunnelNotEnabled,
				ErrorMessage: "Tailscale Funnel is not enabled",
			},
			wantStatus:      webhookStatusFunnelError,
			wantErrorCode:   k8sboot.FunnelErrorFunnelNotEnabled,
			wantErrorSubstr: "Funnel is not enabled",
		},
		{
			name:       "transient pod inspection error falls back to waiting_for_funnel",
			method:     http.MethodGet,
			path:       "/api/webhooks/status",
			healthErr:  errors.New("k8s api timeout"),
			wantStatus: webhookStatusWaitingForFunnel,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				K8s: &fakeK8s{
					funnelFQDN:      tc.funnelFQDN,
					funnelHealth:    tc.health,
					funnelHealthErr: tc.healthErr,
				},
				GitHubAppID:            42,
				GitHubAppPrivateKeyPEM: "pem-key",
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(tc.method, tc.path, nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var resp webhookSyncResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantStatus, resp.Status)
			assert.False(t, resp.FunnelReady)
			assert.Equal(t, tc.wantErrorCode, resp.FunnelErrorCode)
			if tc.wantErrorSubstr != "" {
				assert.Contains(t, resp.FunnelError, tc.wantErrorSubstr)
			}
		})
	}
}

func TestServer_Webhooks_FunnelPolicyRequired(t *testing.T) {
	t.Parallel()

	allEvents := []string{"push", "pull_request", "pull_request_review", "check_run", "workflow_run"}

	tests := []struct {
		name           string
		method         string
		path           string
		deviceID       string
		lookupAddrs    []string
		lookupErr      error
		wantStatus     string
		wantErrorCode  string
		wantEnableURL  string
		wantFunnelFlag bool
	}{
		{
			name:          "dns not found surfaces funnel_policy_required with node approval link",
			method:        http.MethodGet,
			path:          "/api/webhooks/status",
			deviceID:      "nJDwxT9uQP11CNTRL",
			lookupErr:     &net.DNSError{Err: "no such host", Name: "aerial-edge.tail1234.ts.net", IsNotFound: true},
			wantStatus:    webhookStatusFunnelError,
			wantErrorCode: k8sboot.FunnelErrorPolicyRequired,
			wantEnableURL: "https://login.tailscale.com/f/funnel?node=nJDwxT9uQP11CNTRL",
		},
		{
			name:          "sync dns not found without device id falls back to acls json editor",
			method:        http.MethodPost,
			path:          "/api/webhooks/sync",
			lookupErr:     &net.DNSError{Err: "no such host", Name: "aerial-edge.tail1234.ts.net", IsNotFound: true},
			wantStatus:    webhookStatusFunnelError,
			wantErrorCode: k8sboot.FunnelErrorPolicyRequired,
			wantEnableURL: "https://login.tailscale.com/admin/acls/file",
		},
		{
			name:          "tailscale cgnat and ula only ips treated as not publicly reachable",
			method:        http.MethodGet,
			path:          "/api/webhooks/status",
			deviceID:      "nNode1234",
			lookupAddrs:   []string{"100.116.54.78", "fd7a:115c:a1e0::f74e:364f"},
			wantStatus:    webhookStatusFunnelError,
			wantErrorCode: k8sboot.FunnelErrorPolicyRequired,
			wantEnableURL: "https://login.tailscale.com/f/funnel?node=nNode1234",
		},
		{
			name:           "public ip proceeds to wire webhook",
			method:         http.MethodPost,
			path:           "/api/webhooks/sync",
			deviceID:       "nNode1234",
			lookupAddrs:    []string{"199.247.155.53"},
			wantStatus:     webhookStatusWired,
			wantFunnelFlag: true,
		},
		{
			name:           "transient dns timeout does not block webhook sync",
			method:         http.MethodPost,
			path:           "/api/webhooks/sync",
			lookupErr:      &net.DNSError{Err: "i/o timeout", IsTimeout: true},
			wantStatus:     webhookStatusWired,
			wantFunnelFlag: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inf := newFakeSecretInfisical("proj-1", map[string]string{"GITHUB_WEBHOOK_SECRET": "sec"})
			gh := &fakeGitHubApp{
				webhookCfg: githubapp.WebhookConfig{URL: "https://aerial-edge.tail1234.ts.net/webhooks/github"},
				appInfo:    githubapp.AppInfo{Slug: "aerial-bot", OwnerType: "User", Events: allEvents},
			}
			baseTime := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
			s := NewServer(Deps{
				K8s: &fakeK8s{
					funnelFQDN:   "aerial-edge.tail1234.ts.net",
					funnelHealth: k8sboot.TailscaleFunnelHealth{PodPresent: true, DeviceID: tc.deviceID},
				},
				Infisical:              inf,
				InfisicalProjectID:     "proj-1",
				GitHubApp:              gh,
				GitHubAppID:            42,
				GitHubAppPrivateKeyPEM: "pem-key",
				Now:                    func() time.Time { return baseTime },
				FunnelDNSGracePeriod:   25 * time.Second,
				LookupFunnelHost: func(_ context.Context, _ string) ([]string, error) {
					return tc.lookupAddrs, tc.lookupErr
				},
			})
			s.funnelDNSFirstMissing["aerial-edge.tail1234.ts.net"] = baseTime.Add(-30 * time.Second)

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(tc.method, tc.path, nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var got webhookSyncResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, tc.wantStatus, got.Status)
			assert.Equal(t, tc.wantFunnelFlag, got.FunnelReady)
			assert.Equal(t, tc.wantErrorCode, got.FunnelErrorCode)
			assert.Equal(t, tc.wantEnableURL, got.FunnelEnableURL)
		})
	}
}

func TestServer_Webhooks_FunnelStageSkipsDNSCheck(t *testing.T) {
	t.Parallel()

	lookupCalled := false
	s := NewServer(Deps{
		K8s: &fakeK8s{
			funnelFQDN: "aerial-edge.tail1234.ts.net",
			funnelHealth: k8sboot.TailscaleFunnelHealth{
				PodPresent:   true,
				Stage:        k8sboot.FunnelStageProvisioningCert,
				StageMessage: "Provisioning Let's Encrypt TLS certificate...",
			},
		},
		GitHubAppID:            42,
		GitHubAppPrivateKeyPEM: "pem-key",
		LookupFunnelHost: func(_ context.Context, _ string) ([]string, error) {
			lookupCalled = true
			return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
		},
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/webhooks/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var got webhookSyncResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.False(t, lookupCalled)
	assert.Equal(t, webhookStatusWaitingForFunnel, got.Status)
	assert.False(t, got.FunnelReady)
	assert.Equal(t, k8sboot.FunnelStageProvisioningCert, got.FunnelStage)
	assert.Equal(t, "Provisioning Let's Encrypt TLS certificate...", got.FunnelStageMessage)
}

func TestServer_Webhooks_FunnelDNSGracePeriod(t *testing.T) {
	t.Parallel()

	allEvents := []string{"push", "pull_request", "pull_request_review", "check_run", "workflow_run"}
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	dnsMissing := true

	inf := newFakeSecretInfisical("proj-1", map[string]string{"GITHUB_WEBHOOK_SECRET": "sec"})
	gh := &fakeGitHubApp{
		webhookCfg: githubapp.WebhookConfig{URL: "https://aerial-edge.tail1234.ts.net/webhooks/github"},
		appInfo:    githubapp.AppInfo{Slug: "aerial-bot", OwnerType: "User", Events: allEvents},
	}
	s := NewServer(Deps{
		K8s: &fakeK8s{
			funnelFQDN: "aerial-edge.tail1234.ts.net",
			funnelHealth: k8sboot.TailscaleFunnelHealth{
				PodPresent: true,
				DeviceID:   "nNodeGrace",
				Stage:      k8sboot.FunnelStageOnline,
			},
		},
		Infisical:              inf,
		InfisicalProjectID:     "proj-1",
		GitHubApp:              gh,
		GitHubAppID:            42,
		GitHubAppPrivateKeyPEM: "pem-key",
		Now:                    func() time.Time { return now },
		FunnelDNSGracePeriod:   25 * time.Second,
		LookupFunnelHost: func(_ context.Context, _ string) ([]string, error) {
			if dnsMissing {
				return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
			}
			return []string{"199.247.155.53"}, nil
		},
	})

	// First check starts grace period -> propagating_dns
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var got webhookSyncResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, webhookStatusWaitingForFunnel, got.Status)
	assert.False(t, got.FunnelReady)
	assert.Equal(t, FunnelStagePropagatingDNS, got.FunnelStage)
	assert.Equal(t, "Waiting for public Funnel DNS to propagate...", got.FunnelStageMessage)

	// Still within grace window at +24s -> still propagating_dns
	now = now.Add(24 * time.Second)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got = webhookSyncResponse{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, webhookStatusWaitingForFunnel, got.Status)
	assert.Equal(t, FunnelStagePropagatingDNS, got.FunnelStage)

	// DNS resolves -> clears grace tracker and wires webhook
	dnsMissing = false
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got = webhookSyncResponse{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, webhookStatusWired, got.Status)
	assert.True(t, got.FunnelReady)

	// DNS disappears again -> fresh grace window starts
	dnsMissing = true
	now = now.Add(10 * time.Second)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got = webhookSyncResponse{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, webhookStatusWaitingForFunnel, got.Status)
	assert.Equal(t, FunnelStagePropagatingDNS, got.FunnelStage)

	// Past grace window at +25s -> surfaces funnel_policy_required
	now = now.Add(25 * time.Second)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/webhooks/sync", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got = webhookSyncResponse{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, webhookStatusFunnelError, got.Status)
	assert.Equal(t, k8sboot.FunnelErrorPolicyRequired, got.FunnelErrorCode)
	assert.Equal(t, "https://login.tailscale.com/f/funnel?node=nNodeGrace", got.FunnelEnableURL)
}

func TestServer_ResolvePRParams_Hydration(t *testing.T) {
	t.Parallel()

	inf := newFakeSecretInfisical("proj-1", map[string]string{
		"GITHUB_APP_PRIVATE_KEY": "pem-from-infisical",
	})
	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeDay2,
			InfisicalProjectSlug: "aerial",
			ConfigRepoURL:        "https://github.com/acme/aerial-config.git",
		},
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("12345"),
			"GITHUB_APP_INSTALLATION_ID": []byte("67890"),
		},
	}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		K8s:                k8s,
	})

	resolved := s.resolvePRParams(t.Context(), configPRParams{})
	assert.Equal(t, int64(12345), resolved.AppID)
	assert.Equal(t, int64(67890), resolved.InstallationID)
	assert.Equal(t, "pem-from-infisical", resolved.PrivateKeyPEM)
	assert.Equal(t, "acme", resolved.Owner)
	assert.Equal(t, "aerial-config", resolved.Repo)
	assert.True(t, resolved.isConfigured())
}

func TestServer_CreateAddonPR_UpdatesKustomization(t *testing.T) {
	t.Parallel()

	existingKust := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n"
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			kustomizationYAMLPath: existingKust,
		},
		pr: githubapp.PRResult{Number: 9, HTMLURL: "https://github.com/acme/aerial-config/pull/9"},
	}
	s := NewServer(Deps{
		GitHubApp: gh,
		K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}},
	})

	pr, status, err := s.createAddonPR(t.Context(), addonTailscaleFunnel, configPRParams{
		AppID:          1,
		InstallationID: 2,
		PrivateKeyPEM:  "pem",
		Owner:          "acme",
		Repo:           "aerial-config",
	}, addons.RenderedAddon{
		Files: map[string]string{
			"k8s/addons/tailscale-funnel.yaml": "kind: Kustomization\n",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, 9, pr.Number)
	assert.Contains(t, gh.lastPROpts.Files, kustomizationYAMLPath)
	assert.Contains(t, gh.lastPROpts.Files[kustomizationYAMLPath], "addons/tailscale-funnel.yaml")
}

func TestServer_WebhookWaitingEmitsFunnelStage(t *testing.T) {
	t.Parallel()

	endpoints := []struct {
		name   string
		method string
		path   string
	}{
		{name: "status", method: http.MethodGet, path: "/api/webhooks/status"},
		{name: "sync", method: http.MethodPost, path: "/api/webhooks/sync"},
	}

	for _, ep := range endpoints {
		t.Run(ep.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				K8s: &fakeK8s{
					funnelFQDN: "",
					funnelHealth: k8sboot.TailscaleFunnelHealth{
						PodPresent:   true,
						Stage:        k8sboot.FunnelStageProvisioningCert,
						StageMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
					},
				},
				GitHubAppID:            42,
				GitHubAppPrivateKeyPEM: "pem-key",
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(ep.method, ep.path, nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var got webhookSyncResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			assert.Equal(t, webhookStatusWaitingForFunnel, got.Status)
			assert.False(t, got.FunnelReady)
			assert.Equal(t, k8sboot.FunnelStageProvisioningCert, got.FunnelStage)
			assert.Equal(t, "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...", got.FunnelStageMessage)
		})
	}
}

func TestServer_StoreAndHydrateGitHubAppHTMLURL(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{}
	pod1 := NewServer(Deps{K8s: k8s})
	err := pod1.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{
		AppID:   42,
		PEM:     "pem-body",
		HTMLURL: "https://github.com/apps/aerial-test",
	})
	require.NoError(t, err)
	assert.Equal(t, []byte("https://github.com/apps/aerial-test"), k8s.wizardState["GITHUB_APP_HTML_URL"])
	assert.NotContains(t, k8s.secrets, "GITHUB_APP_HTML_URL")

	pod2 := NewServer(Deps{K8s: k8s})
	var p configPRParams
	pod2.hydratePRCredsFromK8s(t.Context(), &p)
	assert.Equal(t, int64(42), p.AppID)
	assert.Equal(t, "pem-body", p.PrivateKeyPEM)
	assert.Equal(t, "https://github.com/apps/aerial-test", pod2.storedAppHTMLURL)
}

func TestServer_Webhooks_ForceSyncExternalSecrets(t *testing.T) {
	t.Parallel()

	t.Run("resolveOrCreateWebhookSecret force-syncs when generating new secret", func(t *testing.T) {
		t.Parallel()
		inf := &fakeSecretReaderInfisical{}
		inf.projectID = "proj-1"
		inf.stored = map[string]string{}
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
		})

		sec, created, status, err := s.resolveOrCreateWebhookSecret(t.Context())
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, status)
		assert.True(t, created)
		assert.NotEmpty(t, sec)
		assert.Equal(t, [][2]string{
			{"default", "synapse-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})

	t.Run("storeGitHubAppCreds force-syncs deduplicated github app and webhook secrets", func(t *testing.T) {
		t.Parallel()
		inf := &fakeSecretReaderInfisical{}
		inf.projectID = "proj-1"
		inf.stored = map[string]string{}
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
		})

		err := s.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{
			AppID:         42,
			PEM:           "pem-body",
			WebhookSecret: "wh-sec",
		})
		require.NoError(t, err)
		assert.Equal(t, [][2]string{
			{"default", "git-sync-secret"},
			{"default", "coven-secret"},
			{"default", "vanadis-secret"},
			{"default", "synapse-secret"},
			{"default", "setup-wizard-github-app"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})

	t.Run("storeGitHubAppCreds tolerates force-sync error", func(t *testing.T) {
		t.Parallel()
		inf := &fakeSecretReaderInfisical{}
		inf.projectID = "proj-1"
		inf.stored = map[string]string{}
		k8s := &fakeK8s{forceSyncErr: errors.New("not found")}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
		})

		err := s.storeGitHubAppCreds(t.Context(), githubapp.AppCredentials{
			AppID: 42,
			PEM:   "pem-body",
		})
		require.NoError(t, err)
		assert.Equal(t, [][2]string{
			{"default", "git-sync-secret"},
			{"default", "coven-secret"},
			{"default", "vanadis-secret"},
			{"default", "synapse-secret"},
			{"default", "setup-wizard-github-app"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})
}
