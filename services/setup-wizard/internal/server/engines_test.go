package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestServer_EnginesAuth_FirstBootFallbackAndPR(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath: "timezone: America/Los_Angeles\n",
		},
		pr: githubapp.PRResult{Number: 55, HTMLURL: "https://github.com/o/r/pull/55"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":                 "agy",
		"model":                  "gemini-4-neon-medium",
		"set_default":            true,
		"secrets":                map[string]string{"GEMINI_HARNESS_API_KEY": "test-gemini-key"},
		"github_app_id":          11,
		"github_installation_id": 22,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"storage":"bootstrap_secret"`)
	assert.Contains(t, rec.Body.String(), `"engine":"agy"`)
	assert.Contains(t, rec.Body.String(), `"https://github.com/o/r/pull/55"`)
	assert.Equal(t, []byte("test-gemini-key"), k8s.secrets["GEMINI_HARNESS_API_KEY"])
	assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "engine: agy")
	assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "timezone: America/Los_Angeles")
}

func TestServer_EnginesAuth_Day2WithoutInfisicalReturns503(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		K8s: &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}},
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":  "agy",
		"secrets": map[string]string{"GEMINI_HARNESS_API_KEY": "test-key"},
	}))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "infisical client not configured")
}

func TestServer_EnginesAuth_DetectModeErrorReturns502(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		K8s: &fakeK8s{detectErr: errors.New("apiserver down")},
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":  "agy",
		"secrets": map[string]string{"GEMINI_HARNESS_API_KEY": "test-key"},
	}))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
}

func TestServer_Bootstrap_PatchesConfigYAMLInPR(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath: "system_channel: aerial-dev\n",
		},
		pr: githubapp.PRResult{Number: 77, HTMLURL: "https://github.com/o/r/pull/77"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "bot-tok",
		"config_repo_url":        "https://github.com/o/r",
		"timezone":               "America/Los_Angeles",
		"admin_user":             "987654321",
		"github_app_id":          101,
		"github_installation_id": 202,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "setup/bootstrap", gh.lastPROpts.Branch)
	patchedCfg := gh.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, patchedCfg, "system_channel: aerial-dev")
	assert.Contains(t, patchedCfg, `github_app_id: "101"`)
	assert.Contains(t, patchedCfg, `github_app_installation_id: "202"`)
	assert.Contains(t, patchedCfg, "github_credential: app")
	assert.Contains(t, patchedCfg, "timezone: America/Los_Angeles")
	assert.Contains(t, patchedCfg, `"987654321"`)
}

func TestHTTPModelDiscoveryClient(t *testing.T) {
	t.Parallel()

	t.Run("200 OK parses engine and models", func(t *testing.T) {
		t.Parallel()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/internal/models", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"engine":"agy","models":[{"id":"gemini-4-neon-medium","display_name":"Gemini 4 Neon (Medium)"}]}`))
		}))
		t.Cleanup(ts.Close)

		client := NewModelDiscoveryClient(ts.URL, ts.Client())
		eng, models, err := client.DiscoverModels(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "agy", eng)
		assert.Equal(t, []harness.ModelOption{{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"}}, models)
	})

	t.Run("non-200 and invalid JSON return errors", func(t *testing.T) {
		t.Parallel()
		tsErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"engine":"agy","models":[{"id":"m","display_name":"M"}]}`))
		}))
		t.Cleanup(tsErr.Close)

		_, _, err := NewModelDiscoveryClient(tsErr.URL, tsErr.Client()).DiscoverModels(t.Context())
		require.Error(t, err)

		tsBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		t.Cleanup(tsBad.Close)

		_, _, err = NewModelDiscoveryClient(tsBad.URL, tsBad.Client()).DiscoverModels(t.Context())
		require.Error(t, err)
	})
}

func TestServer_StatusChecksAllSupportedEngineKeys(t *testing.T) {
	t.Parallel()

	stored := map[string]string{
		"ANTIGRAVITY_OAUTH_TOKEN": "oauth-json",
		"CLAUDE_CODE_OAUTH_TOKEN": "claude-tok",
		"CODEX_AUTH_JSON":         "codex-json",
		"MUSE_AUTH_JSON":          "muse-json",
	}
	s := NewServer(Deps{
		Infisical: &fakeInfisical{
			projectID: "proj-1",
			stored:    stored,
		},
		InfisicalProjectID: "proj-1",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	for _, eng := range harness.SupportedEngines() {
		for _, key := range eng.SecretKeys {
			if _, ok := stored[key]; ok {
				assert.Contains(t, rec.Body.String(), `"`+key+`":true`)
			} else {
				assert.Contains(t, rec.Body.String(), `"`+key+`":false`)
			}
		}
	}
}
