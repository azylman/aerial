package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

const (
	testPlaceholderAuthKey      = "tskey-auth-" + "EXAMPLE-PLACEHOLDER-NOT-A-REAL-KEY"
	testPlaceholderClientSecret = "tskey-client-" + "EXAMPLE-PLACEHOLDER-OAUTH-SECRET"
)

func TestServer_TailscaleFunnelAddon(t *testing.T) {
	t.Parallel()

	assert.Contains(t, statusSecretKeys(), "TAILSCALE_AUTHKEY")

	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/abc"},
	}
	s := NewServer(Deps{
		Infisical:               inf,
		InfisicalProjectID:      "proj-1",
		GitHubApp:               gh,
		GitHubAppID:             1,
		GitHubAppInstallationID: 2,
		GitHubAppPrivateKeyPEM:  "pem",
	})

	// tailscale-funnel must not appear in GET /api/addons catalog.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/addons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "tailscale-funnel")

	// Valid request succeeds, stores secret, commits manifest, and never echoes secret value.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
		"hostname":          "my-edge",
		"config_repo_owner": "acme",
		"config_repo_name":  "aerial-config",
		"secrets":           map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, testPlaceholderAuthKey, inf.stored["TAILSCALE_AUTHKEY"])
	assert.NotContains(t, rec.Body.String(), testPlaceholderAuthKey)
	assert.NotContains(t, rec.Body.String(), `"pr_skipped"`)

	// Validation errors return 400.
	badCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name:    "missing auth key",
			payload: map[string]any{"secrets": map[string]string{}},
		},
		{
			name:    "empty auth key",
			payload: map[string]any{"secrets": map[string]string{"TAILSCALE_AUTHKEY": "   "}},
		},
		{
			name:    "oauth client secret rejected",
			payload: map[string]any{"secrets": map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderClientSecret}},
		},
		{
			name: "invalid hostname rejected",
			payload: map[string]any{
				"hostname": "Bad_Host",
				"secrets":  map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRecorder()
			s.Handler().ServeHTTP(r, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", tc.payload))
			assert.Equal(t, http.StatusBadRequest, r.Code)
		})
	}

	// Infisical not ready (nil client or empty project ID) returns 503.
	notReadyCases := []struct {
		name string
		deps Deps
	}{
		{name: "nil infisical client", deps: Deps{}},
		{name: "empty project id", deps: Deps{Infisical: &fakeInfisical{projectID: ""}}},
	}
	for _, tc := range notReadyCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewServer(tc.deps)
			r := httptest.NewRecorder()
			srv.Handler().ServeHTTP(r, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
				"secrets": map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
			}))
			assert.Equal(t, http.StatusServiceUnavailable, r.Code)
			assert.Contains(t, strings.ToLower(r.Body.String()), "infisical")
		})
	}
}

func TestServer_Status_FunnelFQDN(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		funnelFQDN string
		funnelErr  error
		wantFQDN   string
		wantHasKey bool
	}{
		{
			name:       "includes funnel_fqdn when present",
			funnelFQDN: "aerial.tailnet.ts.net",
			wantFQDN:   "aerial.tailnet.ts.net",
			wantHasKey: true,
		},
		{
			name:       "omits funnel_fqdn when empty",
			funnelFQDN: "   ",
			wantHasKey: false,
		},
		{
			name:       "omits funnel_fqdn on k8s lookup error",
			funnelFQDN: "ignored.tailnet.ts.net",
			funnelErr:  errors.New("secret not found"),
			wantHasKey: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := NewServer(Deps{
				K8s: &fakeK8s{
					modeInfo:   k8sboot.ModeInfo{Mode: k8sboot.ModeDay2},
					funnelFQDN: tc.funnelFQDN,
					funnelErr:  tc.funnelErr,
				},
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
			require.Equal(t, http.StatusOK, rec.Code)

			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			if tc.wantHasKey {
				assert.Equal(t, tc.wantFQDN, body["funnel_fqdn"])
			} else {
				_, exists := body["funnel_fqdn"]
				assert.False(t, exists)
			}
		})
	}
}

func TestServer_TailscaleFunnelAddon_ForceSyncExternalSecret(t *testing.T) {
	t.Parallel()

	t.Run("triggers force-sync after saving tailscale authkey", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{
			modeInfo: k8sboot.ModeInfo{ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
			fluxGitHubAppSecret: map[string][]byte{
				"githubAppID":             []byte("11"),
				"githubAppInstallationID": []byte("22"),
				"githubAppPrivateKey":     []byte("pem-from-flux"),
			},
		}
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/abc"},
		}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
			GitHubApp:          gh,
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
			"hostname": "my-edge",
			"secrets":  map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, [][2]string{
			{"default", "tailscale-funnel-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})

	t.Run("ignores force-sync error as best effort", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{
			forceSyncErr: errors.New("externalsecrets.external-secrets.io \"tailscale-funnel-secret\" not found"),
			modeInfo:     k8sboot.ModeInfo{ConfigRepoURL: "https://github.com/acme/aerial-config.git"},
			fluxGitHubAppSecret: map[string][]byte{
				"githubAppID":             []byte("11"),
				"githubAppInstallationID": []byte("22"),
				"githubAppPrivateKey":     []byte("pem-from-flux"),
			},
		}
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/abc"},
		}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
			GitHubApp:          gh,
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
			"hostname": "my-edge",
			"secrets":  map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, [][2]string{
			{"default", "tailscale-funnel-secret"},
			{"default", "shared-secrets"},
		}, k8s.forceSyncCalls)
	})

	t.Run("does not force-sync for other addons", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			Infisical:          inf,
			InfisicalProjectID: "proj-1",
			K8s:                k8s,
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/homeassistant", map[string]any{}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Empty(t, k8s.forceSyncCalls)
	})
}

type fakeGitSyncRefresher struct {
	calls []string
	err   error
}

func (f *fakeGitSyncRefresher) RefreshGitSync(_ context.Context, repo string) error {
	f.calls = append(f.calls, repo)
	return f.err
}

func TestServer_ConfigureAddon_ReconcileFluxGitRepository(t *testing.T) {
	t.Parallel()

	t.Run("triggers flux reconcile and git-sync refresh after direct commit", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{}
		refresher := &fakeGitSyncRefresher{}
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/abc"},
		}
		s := NewServer(Deps{
			Infisical:               inf,
			InfisicalProjectID:      "proj-1",
			K8s:                     k8s,
			GitSyncRefresher:        refresher,
			GitHubApp:               gh,
			GitHubAppID:             1,
			GitHubAppInstallationID: 2,
			GitHubAppPrivateKeyPEM:  "pem",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
			"hostname":          "my-edge",
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
			"secrets":           map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, []string{"aerial-config"}, k8s.reconcileFluxCalls)
		assert.Equal(t, []string{"aerial-config"}, refresher.calls)
	})

	t.Run("ignores flux reconcile and git-sync refresh errors as best effort", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{reconcileFluxErr: errors.New("gitrepositories.source.toolkit.fluxcd.io \"aerial-config\" not found")}
		refresher := &fakeGitSyncRefresher{err: errors.New("nats unreachable")}
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/abc"},
		}
		s := NewServer(Deps{
			Infisical:               inf,
			InfisicalProjectID:      "proj-1",
			K8s:                     k8s,
			GitSyncRefresher:        refresher,
			GitHubApp:               gh,
			GitHubAppID:             1,
			GitHubAppInstallationID: 2,
			GitHubAppPrivateKeyPEM:  "pem",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
			"hostname":          "my-edge",
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
			"secrets":           map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, []string{"aerial-config"}, k8s.reconcileFluxCalls)
		assert.Equal(t, []string{"aerial-config"}, refresher.calls)
	})

	t.Run("skips flux reconcile and git-sync refresh when PR is not a direct commit", func(t *testing.T) {
		t.Parallel()
		inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
		k8s := &fakeK8s{}
		refresher := &fakeGitSyncRefresher{}
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{DirectCommit: false, Number: 42, HTMLURL: "https://github.com/acme/aerial-config/pull/42"},
		}
		s := NewServer(Deps{
			Infisical:               inf,
			InfisicalProjectID:      "proj-1",
			K8s:                     k8s,
			GitSyncRefresher:        refresher,
			GitHubApp:               gh,
			GitHubAppID:             1,
			GitHubAppInstallationID: 2,
			GitHubAppPrivateKeyPEM:  "pem",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
			"hostname":          "my-edge",
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
			"secrets":           map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Empty(t, k8s.reconcileFluxCalls)
		assert.Empty(t, refresher.calls)
	})
}

func TestServer_TailscaleFunnelAddon_RequiresRepositorySetup(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubAppID:        42,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
		"hostname": "my-edge",
		"secrets":  map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
	}))
	require.Equal(t, http.StatusPreconditionFailed, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "github_installation_id")
	assert.Contains(t, body, "github_private_key_pem")
	assert.Contains(t, body, "config_repo_owner")
	assert.Contains(t, body, "config_repo_name")
	assert.NotContains(t, body, "github_app_id")
	assert.NotContains(t, body, `"pr_skipped"`)
}

func TestServer_FluxGitHubAppFallback(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:          k8sboot.ModeDay2,
			ConfigRepoURL: "https://github.com/acme/aerial-config.git",
		},
		fluxGitHubAppSecret: map[string][]byte{
			"githubAppID":             []byte("777"),
			"githubAppInstallationID": []byte("888"),
			"githubAppPrivateKey":     []byte("PEM-FROM-FLUX-SECRET"),
		},
	}
	s := NewServer(Deps{K8s: k8s})

	resolved := s.resolvePRParams(t.Context(), configPRParams{})
	assert.Equal(t, int64(777), resolved.AppID)
	assert.Equal(t, int64(888), resolved.InstallationID)
	assert.Equal(t, "PEM-FROM-FLUX-SECRET", resolved.PrivateKeyPEM)
	assert.Equal(t, "acme", resolved.Owner)
	assert.Equal(t, "aerial-config", resolved.Repo)
	assert.True(t, resolved.isConfigured())

	fresh := NewServer(Deps{K8s: k8s})
	appID, pem := fresh.resolveStoredGitHubAppCreds(t.Context())
	assert.Equal(t, int64(777), appID)
	assert.Equal(t, "PEM-FROM-FLUX-SECRET", pem)
}
