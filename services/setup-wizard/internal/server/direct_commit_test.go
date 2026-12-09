package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestServer_DirectCommitByMode(t *testing.T) {
	t.Parallel()

	t.Run("bootstrap sets DirectCommit true and omits overrides_pr_included on direct commit", func(t *testing.T) {
		t.Parallel()
		gh := &fakeGitHubApp{
			pr: githubapp.PRResult{Branch: "main", DirectCommit: true},
			existingFiles: map[string]string{
				clusterOverridesPath: "metadata:\n  name: aerial-core\nspec:\n  postBuild:\n    substitute:\n      CONFIG_REPO_OWNER: YOUR_GITHUB_USERNAME\n      GITHUB_APP_ID: \"\"\n      GITHUB_APP_INSTALLATION_ID: \"\"\n",
			},
		}
		s := NewServer(Deps{
			K8s: &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}},
		})
		s.ghApp = gh

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
			"discord_bot_token":      "tok",
			"config_repo_url":        "https://github.com/acme/aerial-config.git",
			"github_app_id":          12,
			"github_installation_id": 99,
			"github_private_key_pem": "pem",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, gh.lastPROpts.DirectCommit)

		var resp map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, true, resp["direct_commit"])
		_, hasOverridesPR := resp["overrides_pr_included"]
		assert.False(t, hasOverridesPR)
	})

	t.Run("identity and addons and engines use DirectCommit true in first_boot and false in day2", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name       string
			mode       k8sboot.Mode
			wantDirect bool
		}{
			{name: "first_boot", mode: k8sboot.ModeFirstBoot, wantDirect: true},
			{name: "day2", mode: k8sboot.ModeDay2, wantDirect: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				gh := &fakeGitHubApp{pr: githubapp.PRResult{Number: 1, HTMLURL: "https://github.com/acme/aerial-config/pull/1", Branch: "setup/test"}}
				inf := &fakeInfisical{}
				s := NewServer(Deps{
					K8s:       &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: tc.mode}},
					Infisical: inf,
				})
				s.ghApp = gh

				// Identity
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/identity", map[string]any{
					"assistant_name":         "Aerial",
					"github_app_id":          12,
					"github_installation_id": 99,
					"github_private_key_pem": "pem",
					"config_repo_owner":      "acme",
					"config_repo_name":       "aerial-config",
				}))
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, tc.wantDirect, gh.lastPROpts.DirectCommit)

				// Addon
				rec = httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflare", map[string]any{
					"github_app_id":          12,
					"github_installation_id": 99,
					"github_private_key_pem": "pem",
					"config_repo_owner":      "acme",
					"config_repo_name":       "aerial-config",
				}))
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, tc.wantDirect, gh.lastPROpts.DirectCommit)

				// Engine auth
				rec = httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/auth", map[string]any{
					"project_id":             "proj-1",
					"engine":                 "claude",
					"set_default":            true,
					"secrets":                map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "tok"},
					"github_app_id":          12,
					"github_installation_id": 99,
					"github_private_key_pem": "pem",
					"config_repo_owner":      "acme",
					"config_repo_name":       "aerial-config",
				}))
				require.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, tc.wantDirect, gh.lastPROpts.DirectCommit)
			})
		}
	})
}
