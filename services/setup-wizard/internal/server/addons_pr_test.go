package server

import (
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func TestServer_AddonPR_TwilioSubstitutionsAndMCPMerge(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath:        "timezone: America/Los_Angeles\n",
			kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
		},
		pr: githubapp.PRResult{Number: 101, HTMLURL: "https://github.com/acme/aerial-config/pull/101"},
	}
	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubApp:          gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"twilio_account_sid":      "AC1234567890",
		"twilio_from_number":      "+15551234567",
		"public_webhook_base_url": "https://voice.example.com",
		"secrets":                 map[string]string{"TWILIO_AUTH_TOKEN": "tw-tok"},
		"github_app_id":           42,
		"github_installation_id":  77,
		"github_private_key_pem":  "PEM",
		"config_repo_owner":       "acme",
		"config_repo_name":        "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)

	prosperaKust := gh.lastPROpts.Files["k8s/addons/prospera.yaml"]
	assert.Contains(t, prosperaKust, "kustomize.toolkit.fluxcd.io/substitute: disabled")
	assert.Contains(t, prosperaKust, "name: aerial-infra")
	assert.Contains(t, prosperaKust, "name: aerial-core")
	assert.NotContains(t, prosperaKust, "AERIAL_CONFIG_REPO_URL")
	assert.NotContains(t, prosperaKust, "GITHUB_APP_ID")
	assert.NotContains(t, prosperaKust, "GITHUB_APP_INSTALLATION_ID")

	cfgYAML := gh.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, cfgYAML, "prospera:")
	assert.Contains(t, cfgYAML, "http://prospera.aerial:8080/mcp")
	assert.Contains(t, gh.lastPROpts.Files[kustomizationYAMLPath], "addons/prospera.yaml")
}

func TestServer_AddonPR_BlueskyConfigMapGeneratorAndMCPMerge(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath:        "timezone: America/Los_Angeles\n",
			kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
		},
		pr: githubapp.PRResult{Number: 102, HTMLURL: "https://github.com/acme/aerial-config/pull/102"},
	}
	s := NewServer(Deps{
		Infisical:          &fakeInfisical{projectID: "proj-1", stored: map[string]string{}},
		InfisicalProjectID: "proj-1",
		GitHubApp:          gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/bluesky", map[string]any{
		"accounts": []map[string]any{
			{"alias": "aerial", "handle": "aerial.bsky.social", "require_approval_on_writes": true},
		},
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "acme",
		"config_repo_name":       "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)

	kust := gh.lastPROpts.Files[kustomizationYAMLPath]
	assert.Contains(t, kust, "addons/bsky-mcp.yaml")
	assert.Contains(t, kust, "configMapGenerator:")
	assert.Contains(t, kust, "name: bsky-mcp-config")
	assert.Contains(t, kust, "namespace: default")
	assert.Contains(t, kust, "disableNameSuffixHash: true")
	assert.Contains(t, kust, "config.yaml=../services/bsky-mcp/config.yaml")

	cfgYAML := gh.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, cfgYAML, "bsky-aerial:")
	assert.Contains(t, cfgYAML, "http://bsky-mcp.aerial:8080/mcp/aerial")
	assert.Contains(t, cfgYAML, "requireApprovalTools:")
	assert.Contains(t, cfgYAML, "bsky_create_post")
}

func TestServer_AddonPR_MCPServerMerges(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		addon      string
		payload    map[string]any
		wantServer string
		wantURL    string
	}{
		{
			name:       "google",
			addon:      "google",
			payload:    map[string]any{},
			wantServer: "google:",
			wantURL:    "http://google-mcp.aerial:8000/mcp",
		},
		{
			name:  "x",
			addon: "x",
			payload: map[string]any{
				"client_id":         "x-cid",
				"callback_base_url": "https://oauth.example.com",
				"accounts":          []map[string]any{{"alias": "main"}},
			},
			wantServer: "x-main:",
			wantURL:    "http://egress-proxy.aerial:4029/internal/oauth-mcp/x/@main/mcp",
		},
		{
			name:       "cloudflare",
			addon:      "cloudflare",
			payload:    map[string]any{},
			wantServer: "cloudflare:",
			wantURL:    "http://egress-proxy.aerial:4029/internal/oauth-mcp/cloudflare/",
		},
		{
			name:       "homeassistant",
			addon:      "homeassistant",
			payload:    map[string]any{},
			wantServer: "ha-mcp:",
			wantURL:    "${HA_TOKEN}",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gh := &fakeGitHubApp{
				existingFiles: map[string]string{
					configYAMLPath:        "timezone: America/Los_Angeles\n",
					kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
				},
				pr: githubapp.PRResult{Number: 103, HTMLURL: "https://github.com/acme/aerial-config/pull/103"},
			}
			s := NewServer(Deps{
				Infisical:          &fakeInfisical{projectID: "proj-1", stored: map[string]string{}},
				InfisicalProjectID: "proj-1",
				GitHubApp:          gh,
			})

			body := maps.Clone(tc.payload)
			body["github_app_id"] = 42
			body["github_installation_id"] = 77
			body["github_private_key_pem"] = "PEM"
			body["config_repo_owner"] = "acme"
			body["config_repo_name"] = "aerial-config"

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/"+tc.addon, body))
			require.Equal(t, http.StatusOK, rec.Code)

			cfgYAML := gh.lastPROpts.Files[configYAMLPath]
			assert.Contains(t, cfgYAML, tc.wantServer)
			assert.Contains(t, cfgYAML, tc.wantURL)
		})
	}
}

func TestServer_AddonPR_MergeErrors(t *testing.T) {
	t.Parallel()

	prParams := configPRParams{
		AppID: 1, InstallationID: 2, PrivateKeyPEM: "P", Owner: "o", Repo: "r",
	}

	// Malformed config.yaml -> 400.
	badCfgSrv := NewServer(Deps{
		GitHubApp: &fakeGitHubApp{
			existingFiles: map[string]string{configYAMLPath: ":\tinvalid"},
		},
	})
	_, status, err := badCfgSrv.createAddonPR(t.Context(), "homeassistant", prParams, addons.RenderedAddon{
		MCPServers: map[string]string{"ha-mcp": "${HA_TOKEN}"},
	})
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, status)

	// ReadFile error on config.yaml -> 502.
	readErrSrv := NewServer(Deps{
		GitHubApp: &fakeGitHubApp{readErr: errors.New("read failed")},
	})
	_, status, err = readErrSrv.createAddonPR(t.Context(), "homeassistant", prParams, addons.RenderedAddon{
		MCPServers: map[string]string{"ha-mcp": "${HA_TOKEN}"},
	})
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadGateway, status)

	// Malformed kustomization.yaml during configMapGenerator merge -> 400.
	badKustSrv := NewServer(Deps{
		GitHubApp: &fakeGitHubApp{
			existingFiles: map[string]string{kustomizationYAMLPath: "configMapGenerator: not-a-list\n"},
		},
	})
	_, status, err = badKustSrv.createAddonPR(t.Context(), "bluesky", prParams, addons.RenderedAddon{
		ConfigMapGenerators: []addons.ConfigMapGeneratorEntry{{Name: "bsky-mcp-config"}},
	})
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, status)
}

func TestServer_AddonPR_GoogleConfigMapGeneratorAndSecret(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath:        "timezone: America/Los_Angeles\n",
			kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
		},
		pr: githubapp.PRResult{Number: 104, HTMLURL: "https://github.com/acme/aerial-config/pull/104"},
	}
	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubApp:          gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
		"client_id":              "google-cid-123",
		"secrets":                map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "google-csec-456"},
		"github_app_id":          42,
		"github_installation_id": 77,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "acme",
		"config_repo_name":       "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)

	assert.Equal(t, "google-csec-456", inf.stored["GOOGLE_OAUTH_CLIENT_SECRET"])
	assert.NotContains(t, inf.stored, "GOOGLE_OAUTH_CLIENT_ID")

	kust := gh.lastPROpts.Files[kustomizationYAMLPath]
	assert.Contains(t, kust, "addons/google-mcp.yaml")
	assert.Contains(t, kust, "name: google-mcp-config")
	assert.Contains(t, kust, "namespace: default")
	assert.Contains(t, kust, "disableNameSuffixHash: true")
	assert.Contains(t, kust, "GOOGLE_OAUTH_CLIENT_ID=google-cid-123")
	assert.Contains(t, gh.lastPROpts.Files["k8s/addons/google-mcp.yaml"], `AERIAL_POSTBUILD_ENVSUBST: "1"`)
	assert.NotContains(t, gh.lastPROpts.Files["k8s/addons/google-mcp.yaml"], "GOOGLE_OAUTH_REDIRECT_URI")
}

func TestServer_AddonPR_GoogleCallbackBaseURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		callbackBaseURL string
		wantStatus      int
		wantRedirectURI string
	}{
		{
			name:            "funnel https callback base url",
			callbackBaseURL: "https://aerial.tailnet.ts.net/",
			wantStatus:      http.StatusOK,
			wantRedirectURI: `GOOGLE_OAUTH_REDIRECT_URI: "https://aerial.tailnet.ts.net/oauth2callback"`,
		},
		{
			name:            "local http origin fallback",
			callbackBaseURL: "http://localhost:30090",
			wantStatus:      http.StatusOK,
			wantRedirectURI: `GOOGLE_OAUTH_REDIRECT_URI: "http://localhost:30090/oauth2callback"`,
		},
		{
			name:            "invalid callback base url rejected",
			callbackBaseURL: "ftp://invalid.example.com",
			wantStatus:      http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gh := &fakeGitHubApp{
				existingFiles: map[string]string{
					configYAMLPath:        "timezone: America/Los_Angeles\n",
					kustomizationYAMLPath: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - cluster-overrides.yaml\n",
				},
				pr: githubapp.PRResult{Number: 105, HTMLURL: "https://github.com/acme/aerial-config/pull/105"},
			}
			inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
			s := NewServer(Deps{
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
				GitHubApp:          gh,
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/google", map[string]any{
				"client_id":              "google-cid-123",
				"callback_base_url":      tc.callbackBaseURL,
				"secrets":                map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "google-csec-456"},
				"github_app_id":          42,
				"github_installation_id": 77,
				"github_private_key_pem": "PEM",
				"config_repo_owner":      "acme",
				"config_repo_name":       "aerial-config",
			}))
			require.Equal(t, tc.wantStatus, rec.Code)

			if tc.wantStatus != http.StatusOK {
				assert.Empty(t, inf.stored)
				assert.Empty(t, gh.lastPROpts.Files)
				return
			}
			assert.Contains(t, gh.lastPROpts.Files["k8s/addons/google-mcp.yaml"], tc.wantRedirectURI)
		})
	}
}
