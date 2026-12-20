package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestServer_DynamicInfisicalDiscovery(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeFirstBoot,
			InfisicalProjectSlug: "aerial",
			ConfigRepoURL:        "https://github.com/acme/aerial-config.git",
		},
		fluxGitHubAppSecret: map[string][]byte{
			"githubAppID":             []byte("11"),
			"githubAppInstallationID": []byte("22"),
			"githubAppPrivateKey":     []byte("pem-dynamic"),
		},
	}
	inf := &fakeInfisical{projectID: "proj-dynamic"}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/dyn"},
	}
	var gotToken string
	srv := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
		NewInfisicalClient: func(token string) (InfisicalClient, error) {
			gotToken = token
			return inf, nil
		},
	})
	h := srv.Handler()

	// While Secret/infisical-universal-auth does not exist yet, Tailscale Funnel returns 503.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
		"secrets": map[string]string{"TAILSCALE_AUTHKEY": "tskey-auth-abc"},
	}))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)

	// Once pre-booted Infisical creates Secret/infisical-universal-auth, the next request succeeds without restart.
	k8s.infisicalToken = "inf-dynamic-tok-123"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
		"secrets": map[string]string{"TAILSCALE_AUTHKEY": "tskey-auth-abc"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "inf-dynamic-tok-123", gotToken)
	assert.Equal(t, "tskey-auth-abc", inf.stored["TAILSCALE_AUTHKEY"])
}

func TestServer_BootstrapSeedsInfisicalWhenReady(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:                 k8sboot.ModeFirstBoot,
			InfisicalProjectSlug: "aerial",
		},
		infisicalToken: "inf-ready-tok",
	}
	inf := &fakeInfisical{projectID: "proj-bootstrap"}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{Number: 99, HTMLURL: "https://github.com/o/r/pull/99"},
	}
	srv := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
		NewInfisicalClient: func(_ string) (InfisicalClient, error) {
			return inf, nil
		},
	})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "bot-tok-seed",
		"config_repo_url":        "https://github.com/o/r.git",
		"github_app_id":          101,
		"github_installation_id": 202,
		"github_private_key_pem": "PEM-SEED",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "bot-tok-seed", inf.stored["DISCORD_BOT_TOKEN"])
	assert.NotContains(t, inf.stored, "GITHUB_APP_ID")
	assert.NotContains(t, inf.stored, "GITHUB_APP_INSTALLATION_ID")
	assert.Equal(t, "PEM-SEED", inf.stored["GITHUB_APP_PRIVATE_KEY"])
	assert.Equal(t, []byte("101"), k8s.wizardState["GITHUB_APP_ID"])
	assert.Equal(t, []byte("202"), k8s.wizardState["GITHUB_APP_INSTALLATION_ID"])
}

func TestServer_ResolveInfisicalClient_ErrorAndBestEffortSeed(t *testing.T) {
	t.Parallel()

	// NewInfisicalClient returning an error leaves client unresolved (nil).
	k8sErr := &fakeK8s{infisicalToken: "tok"}
	srvErr := NewServer(Deps{
		K8s: k8sErr,
		NewInfisicalClient: func(_ string) (InfisicalClient, error) {
			return nil, errors.New("bad url")
		},
	})
	assert.Nil(t, srvErr.resolveInfisicalClient(t.Context()))

	// seedBootstrapSecretsInInfisical tolerates missing projectID, empty values, and UpsertSecret errors.
	infNoProj := &fakeInfisical{projectID: ""}
	srvNoProj := NewServer(Deps{
		K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{InfisicalProjectSlug: "aerial"}},
		Infisical: infNoProj,
	})
	srvNoProj.seedBootstrapSecretsInInfisical(t.Context(), map[string][]byte{"DISCORD_BOT_TOKEN": []byte("tok")})
	assert.Empty(t, infNoProj.stored)

	infFail := &fakeInfisical{projectID: "proj-1", err: errors.New("infisical down")}
	srvFail := NewServer(Deps{
		Infisical:          infFail,
		InfisicalProjectID: "proj-1",
	})
	srvFail.seedBootstrapSecretsInInfisical(t.Context(), map[string][]byte{
		"EMPTY_KEY":         []byte("   "),
		"DISCORD_BOT_TOKEN": []byte("tok"),
	})
	assert.Empty(t, infFail.stored)
}

func (f *fakeK8s) DeleteBootstrapSecrets(_ context.Context) error {
	f.deleteBootstrapCalls++
	if f.deleteBootstrapErr != nil {
		return f.deleteBootstrapErr
	}
	if f.err != nil {
		return f.err
	}
	f.secrets = nil
	return nil
}

func TestServer_PersistBootstrapState_SecretCleanup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		hasInfisical       bool
		infisicalProjectID string
		infisicalErr       error
		deleteErr          error
		wantDeleteCalls    int
		wantBootstrapLeft  bool
		wantInfisicalKeys  []string
	}{
		{
			name:               "preboot ready seeds infisical and deletes bootstrap secret",
			hasInfisical:       true,
			infisicalProjectID: "proj-1",
			wantDeleteCalls:    1,
			wantBootstrapLeft:  false,
			wantInfisicalKeys:  []string{"DISCORD_BOT_TOKEN", "GITHUB_APP_PRIVATE_KEY"},
		},
		{
			name:               "preboot ready tolerates delete error best effort",
			hasInfisical:       true,
			infisicalProjectID: "proj-1",
			deleteErr:          errors.New("rbac forbidden"),
			wantDeleteCalls:    1,
			wantBootstrapLeft:  true,
			wantInfisicalKeys:  []string{"DISCORD_BOT_TOKEN", "GITHUB_APP_PRIVATE_KEY"},
		},
		{
			name:              "pre-infisical fallback retains bootstrap secret",
			hasInfisical:      false,
			wantDeleteCalls:   0,
			wantBootstrapLeft: true,
		},
		{
			name:               "missing infisical project retains bootstrap secret",
			hasInfisical:       true,
			infisicalProjectID: "",
			wantDeleteCalls:    0,
			wantBootstrapLeft:  true,
		},
		{
			name:               "infisical upsert error retains bootstrap secret",
			hasInfisical:       true,
			infisicalProjectID: "proj-1",
			infisicalErr:       errors.New("infisical unavailable"),
			wantDeleteCalls:    0,
			wantBootstrapLeft:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{deleteBootstrapErr: tc.deleteErr}
			var inf *fakeInfisical
			deps := Deps{K8s: k8s}
			if tc.hasInfisical {
				inf = &fakeInfisical{
					projectID: tc.infisicalProjectID,
					err:       tc.infisicalErr,
				}
				deps.Infisical = inf
				deps.InfisicalProjectID = tc.infisicalProjectID
			}
			srv := NewServer(deps)

			err := srv.persistBootstrapState(t.Context(), "bot-tok", configPRParams{
				AppID:          42,
				InstallationID: 77,
				PrivateKeyPEM:  "PEM-DATA",
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantDeleteCalls, k8s.deleteBootstrapCalls)
			if tc.wantBootstrapLeft {
				assert.NotEmpty(t, k8s.secrets)
			} else {
				assert.Empty(t, k8s.secrets)
			}
			for _, key := range tc.wantInfisicalKeys {
				require.NotNil(t, inf)
				assert.Contains(t, inf.stored, key)
			}
			assert.Equal(t, []byte("42"), k8s.wizardState["GITHUB_APP_ID"])
			assert.Equal(t, []byte("77"), k8s.wizardState["GITHUB_APP_INSTALLATION_ID"])
		})
	}
}
