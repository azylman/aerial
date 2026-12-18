package server

import (
	"context"
	"encoding/json"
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

func (f *fakeK8s) GetBootstrapSecrets(_ context.Context) (map[string]string, error) {
	if f.getSecretsErr != nil {
		return nil, f.getSecretsErr
	}
	if f.err != nil {
		return nil, f.err
	}
	if len(f.secrets) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(f.secrets))
	for k, v := range f.secrets {
		out[k] = string(v)
	}
	return out, nil
}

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

func TestServer_EnginesAuth_BootstrapCachesCredsForNonDefaultFileEngine(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:          k8sboot.ModeFirstBoot,
			ConfigRepoURL: "https://github.com/o/r.git",
		},
	}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath: "engine: claude\nmodel: claude-sonnet-4-6\n",
		},
		pr: githubapp.PRResult{Number: 56, HTMLURL: "https://github.com/o/r/pull/56"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
	})
	h := s.Handler()

	// Step 3: bootstrap caches GitHub App credentials in memory.
	bootRec := httptest.NewRecorder()
	h.ServeHTTP(bootRec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
		"discord_bot_token":      "bot-tok",
		"config_repo_url":        "https://github.com/o/r.git",
		"github_app_id":          101,
		"github_installation_id": 202,
		"github_private_key_pem": "PEM",
	}))
	require.Equal(t, http.StatusOK, bootRec.Code)

	// Step 4: authenticate codex without repeating GitHub App creds and with set_default=false.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":      "codex",
		"set_default": false,
		"secrets":     map[string]string{"CODEX_AUTH_JSON": `{"token":"abc"}`},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"pr_skipped":true`)
	assert.Contains(t, rec.Body.String(), `"https://github.com/o/r/pull/56"`)
	patchedCfg := gh.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, patchedCfg, "engine: claude")
	assert.Contains(t, patchedCfg, "model: claude-sonnet-4-6")
	assert.Contains(t, patchedCfg, "/local/auth/codex-auth.json")
}

func TestServer_EnginesAuth_HydratesCredsFromK8sBootstrapSecretsAfterRestart(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{
			Mode:          k8sboot.ModeFirstBoot,
			ConfigRepoURL: "https://github.com/o/r.git",
		},
		secrets: map[string][]byte{
			"GITHUB_APP_PRIVATE_KEY": []byte("PEM-FROM-K8S"),
		},
		wizardState: map[string][]byte{
			"GITHUB_APP_ID":              []byte("303"),
			"GITHUB_APP_INSTALLATION_ID": []byte("404"),
		},
	}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			configYAMLPath: "engine: agy\nmodel: gemini-4-neon-medium\ncredential_sources:\n  oauth:\n    path: /local/auth/antigravity-oauth-token\n",
		},
		pr: githubapp.PRResult{Number: 57, HTMLURL: "https://github.com/o/r/pull/57"},
	}
	// Fresh server with empty in-memory cache and no Infisical client.
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":      "muse",
		"set_default": false,
		"secrets":     map[string]string{"MUSE_AUTH_JSON": `{"token":"muse"}`},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"pr_skipped":true`)
	assert.Equal(t, int64(303), gh.lastPROpts.AppID)
	assert.Equal(t, int64(404), gh.lastPROpts.InstallationID)
	assert.Equal(t, "PEM-FROM-K8S", gh.lastPROpts.PrivateKeyPEM)
	patchedCfg := gh.lastPROpts.Files[configYAMLPath]
	assert.Contains(t, patchedCfg, "engine: agy")
	assert.Contains(t, patchedCfg, "/local/auth/antigravity-oauth-token")
	assert.Contains(t, patchedCfg, "/local/auth/muse-auth.json")
}

func TestMergeVanadisBootstrapYAML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		existing       string
		owner          string
		appID          int64
		installationID int64
		wantChanged    bool
		wantErr        bool
		wantContains   []string
	}{
		{
			name: "fresh template replaces pat and owner token while preserving top-level keys",
			existing: "port: 4025\neri_url: http://eri.aerial\nnats_url: nats://nats.aerial:4222\n" +
				"restate_ingress_url: http://restate.aerial:8080\n" +
				"vanadis_restate:\n  github_credential: pat\n  github_owner: YOUR_GITHUB_USERNAME\n",
			owner:          "myorg",
			appID:          42,
			installationID: 77,
			wantChanged:    true,
			wantContains: []string{
				"port: 4025",
				"eri_url: http://eri.aerial",
				"nats_url: nats://nats.aerial:4222",
				"restate_ingress_url: http://restate.aerial:8080",
				"github_credential: app",
				"github_owner: myorg",
				`github_app_id: "42"`,
				`github_app_installation_id: "77"`,
			},
		},
		{
			name:           "empty document creates vanadis_restate section",
			existing:       "",
			owner:          "myorg",
			appID:          42,
			installationID: 77,
			wantChanged:    true,
			wantContains: []string{
				"vanadis_restate:",
				"github_credential: app",
				"github_owner: myorg",
				`github_app_id: "42"`,
				`github_app_installation_id: "77"`,
			},
		},
		{
			name: "already up to date returns changed false",
			existing: "port: 4025\nvanadis_restate:\n  github_credential: app\n  max_active_chunks: 1\n" +
				"  github_owner: myorg\n  github_app_id: \"42\"\n  github_app_installation_id: \"77\"\n",
			owner:          "myorg",
			appID:          42,
			installationID: 77,
			wantChanged:    false,
		},
		{
			name:     "invalid yaml returns error",
			existing: ":\tinvalid",
			owner:    "myorg",
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed, err := mergeVanadisBootstrapYAML(tc.existing, tc.owner, tc.appID, tc.installationID)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)
			for _, sub := range tc.wantContains {
				assert.Contains(t, got, sub)
			}
		})
	}
}

func TestMergeSynapseBootstrapYAML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		existing        string
		owner           string
		appID           int64
		installationID  int64
		systemChannelID string
		wantChanged     bool
		wantErr         bool
		wantContains    []string
	}{
		{
			name:            "empty document populates all fields",
			existing:        "",
			owner:           "myorg",
			appID:           42,
			installationID:  77,
			systemChannelID: "123456789012345678",
			wantChanged:     true,
			wantContains: []string{
				"github_owner: myorg",
				`github_app_id: "42"`,
				`github_app_installation_id: "77"`,
				`system_channel_id: "123456789012345678"`,
			},
		},
		{
			name:            "already up to date returns changed false",
			existing:        "github_owner: myorg\ngithub_app_id: \"42\"\ngithub_app_installation_id: \"77\"\nsystem_channel_id: \"123\"\n",
			owner:           "myorg",
			appID:           42,
			installationID:  77,
			systemChannelID: "123",
			wantChanged:     false,
		},
		{
			name:     "invalid yaml returns error",
			existing: ":\tinvalid",
			owner:    "myorg",
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed, err := mergeSynapseBootstrapYAML(tc.existing, tc.owner, tc.appID, tc.installationID, tc.systemChannelID)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)
			for _, sub := range tc.wantContains {
				assert.Contains(t, got, sub)
			}
		})
	}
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
	assert.Contains(t, rec.Body.String(), "Secret storage (Infisical) is still starting up")
}

func TestServer_EnginesAuth_Day2WithActiveBootstrapSecretsStagesFallback(t *testing.T) {
	t.Parallel()

	k8s := &fakeK8s{
		modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2},
		secrets: map[string][]byte{
			"DISCORD_BOT_TOKEN": []byte("staged-tok"),
		},
	}
	s := NewServer(Deps{K8s: k8s})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
		"engine":  "agy",
		"secrets": map[string]string{"GEMINI_HARNESS_API_KEY": "test-key"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"storage":"bootstrap_secret"`)
	assert.Equal(t, []byte("test-key"), k8s.secrets["GEMINI_HARNESS_API_KEY"])

	modelRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(modelRec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
		"engine": "agy",
		"model":  "gemini-4-neon-medium",
	}))
	require.Equal(t, http.StatusOK, modelRec.Code)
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

type fakeModelDiscovery struct {
	engine string
	models []harness.ModelOption
	err    error
}

func (f *fakeModelDiscovery) DiscoverModels(_ context.Context) (string, []harness.ModelOption, error) {
	if f.err != nil {
		return "", nil, f.err
	}
	return f.engine, f.models, nil
}

func TestServer_ListEngines_LiveAndFallback(t *testing.T) {
	t.Parallel()

	t.Run("merges live discovered models", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			ModelDiscovery: &fakeModelDiscovery{
				engine: "agy",
				models: []harness.ModelOption{
					{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"},
					{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"},
				},
			},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		var resp struct {
			Engines []harness.EngineSpec `json:"engines"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.NotEmpty(t, resp.Engines)
		assert.Equal(t, "agy", resp.Engines[0].ID)
		assert.Equal(t, "gemini-4-neon-medium", resp.Engines[0].DefaultModel)
		assert.Equal(t, []harness.ModelOption{
			{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"},
			{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"},
		}, resp.Engines[0].Models)
	})

	t.Run("silently falls back to curated defaults on discovery failure", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			ModelDiscovery: &fakeModelDiscovery{err: errors.New("eri-restate unreachable")},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines", nil))
		require.Equal(t, http.StatusOK, rec.Code)

		var resp struct {
			Engines []harness.EngineSpec `json:"engines"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, harness.SupportedEngines(), resp.Engines)
	})
}

func TestServer_SaveEngineModel_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body map[string]any
	}{
		{
			name: "unsupported engine",
			body: map[string]any{"engine": "unknown", "model": "gpt-5.4"},
		},
		{
			name: "empty model",
			body: map[string]any{"engine": "agy", "model": "   "},
		},
		{
			name: "model with whitespace",
			body: map[string]any{"engine": "agy", "model": "gemini 4"},
		},
		{
			name: "model with newline control char",
			body: map[string]any{"engine": "agy", "model": "gemini-4\ninjected: true"},
		},
		{
			name: "model with yaml-unsafe chars",
			body: map[string]any{"engine": "agy", "model": "gemini-4#comment"},
		},
		{
			name: "model with leading dash",
			body: map[string]any{"engine": "agy", "model": "-gemini-4"},
		},
	}

	s := NewServer(Deps{
		Infisical: &fakeInfisical{
			projectID: "proj-1",
			stored:    map[string]string{"GEMINI_HARNESS_API_KEY": "secret"},
		},
		InfisicalProjectID: "proj-1",
	})
	h := s.Handler()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", tc.body))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

func TestServer_SaveEngineModel_CredentialChecks(t *testing.T) {
	t.Parallel()

	t.Run("returns 409 when engine has no credentials in infisical", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			Infisical: &fakeInfisical{
				projectID: "proj-1",
				stored:    map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "tok"},
			},
			InfisicalProjectID: "proj-1",
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
			"engine": "agy",
			"model":  "gemini-4-neon-high",
		}))
		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), "not configured")
	})

	t.Run("returns 503 in day2 without infisical", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			K8s: &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
			"engine": "agy",
			"model":  "gemini-4-neon-high",
		}))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})

	t.Run("returns 502 when detect mode fails", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			K8s: &fakeK8s{detectErr: errors.New("apiserver down")},
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
			"engine": "agy",
			"model":  "gemini-4-neon-high",
		}))
		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})
}

func TestServer_SaveEngineModel_CommitsConfigPR(t *testing.T) {
	t.Parallel()

	t.Run("infisical credentials commit merged config.yaml", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHubApp{
			existingFiles: map[string]string{
				configYAMLPath: "timezone: America/Los_Angeles\nengine: agy\nmodel: gemini-4-neon-medium\n",
			},
			pr: githubapp.PRResult{Number: 88, HTMLURL: "https://github.com/o/r/pull/88"},
		}
		s := NewServer(Deps{
			Infisical: &fakeInfisical{
				projectID: "proj-1",
				stored:    map[string]string{"GEMINI_HARNESS_API_KEY": "secret-val"},
			},
			InfisicalProjectID: "proj-1",
			GitHubApp:          gh,
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
			"engine":                 "agy",
			"model":                  "gemini-4-neon-high",
			"github_app_id":          11,
			"github_installation_id": 22,
			"github_private_key_pem": "PEM",
			"config_repo_owner":      "o",
			"config_repo_name":       "r",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"engine":"agy"`)
		assert.Contains(t, rec.Body.String(), `"model":"gemini-4-neon-high"`)
		assert.Contains(t, rec.Body.String(), `"https://github.com/o/r/pull/88"`)
		assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "model: gemini-4-neon-high")
		assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "timezone: America/Los_Angeles")
	})

	t.Run("first-boot bootstrap secret credentials without github app sets pr_skipped", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{
			modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
			secrets:  map[string][]byte{"CLAUDE_CODE_OAUTH_TOKEN": []byte("tok")},
		}
		s := NewServer(Deps{K8s: k8s})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/model", map[string]any{
			"engine": "claude",
			"model":  "claude-opus-4-6",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"engine":"claude"`)
		assert.Contains(t, rec.Body.String(), `"model":"claude-opus-4-6"`)
		assert.Contains(t, rec.Body.String(), `"pr_skipped":true`)
	})
}

func TestServer_EnginesAuth_ForceSyncExternalSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		useInfisical   bool
		forceSyncErr   error
		wantStorage    string
		wantForceSyncs [][2]string
	}{
		{
			name:         "infisical storage triggers eri-secret and shared-secrets force-sync",
			useInfisical: true,
			wantStorage:  "infisical",
			wantForceSyncs: [][2]string{
				{"default", "eri-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:         "infisical force-sync error still returns 200 OK",
			useInfisical: true,
			forceSyncErr: errors.New("externalsecrets.external-secrets.io \"eri-secret\" not found"),
			wantStorage:  "infisical",
			wantForceSyncs: [][2]string{
				{"default", "eri-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:         "bootstrap_secret storage does not force-sync",
			useInfisical: false,
			wantStorage:  "bootstrap_secret",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{
				modeInfo:     k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot},
				forceSyncErr: tc.forceSyncErr,
			}
			deps := Deps{K8s: k8s}
			if tc.useInfisical {
				deps.Infisical = &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
				deps.InfisicalProjectID = "proj-1"
			}
			s := NewServer(deps)

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
				"engine":      "codex",
				"set_default": false,
				"secrets":     map[string]string{"CODEX_AUTH_JSON": `{"token":"abc"}`},
			}))
			require.Equal(t, http.StatusOK, rec.Code)

			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, tc.wantStorage, body["storage"])
			assert.Equal(t, tc.wantForceSyncs, k8s.forceSyncCalls)
		})
	}
}
