package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func TestServer_CloudflaredAddon(t *testing.T) {
	t.Parallel()

	const testTunnelToken = "cf-tunnel-token-EXAMPLE-PLACEHOLDER-NOT-REAL"
	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	k8s := &fakeK8s{}
	gh := &fakeGitHubApp{
		pr: githubapp.PRResult{DirectCommit: true, HTMLURL: "https://github.com/acme/aerial-config/commit/cf1"},
	}
	s := NewServer(Deps{
		Infisical:               inf,
		InfisicalProjectID:      "proj-1",
		K8s:                     k8s,
		GitHubApp:               gh,
		GitHubAppID:             1,
		GitHubAppInstallationID: 2,
		GitHubAppPrivateKeyPEM:  "pem",
	})

	// cloudflared must stay distinct from cloudflare (MCP) and must not appear in GET /api/addons catalog.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/addons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"cloudflare"`)
	assert.NotContains(t, rec.Body.String(), `"cloudflared"`)

	// Happy path: stores token, force-syncs cloudflared-secret, commits k8s/addons/cloudflared.yaml, never echoes token.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflared", map[string]any{
		"hostname":          "webhooks.example.com",
		"config_repo_owner": "acme",
		"config_repo_name":  "aerial-config",
		"secrets":           map[string]string{"CLOUDFLARED_TUNNEL_TOKEN": testTunnelToken},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, testTunnelToken, inf.stored["CLOUDFLARED_TUNNEL_TOKEN"])
	assert.NotContains(t, rec.Body.String(), testTunnelToken)
	assert.NotContains(t, rec.Body.String(), `"pr_skipped"`)
	assert.Equal(t, [][2]string{
		{"default", "cloudflared-secret"},
		{"default", "shared-secrets"},
	}, k8s.forceSyncCalls)
	assert.Contains(t, gh.lastPROpts.Files["k8s/addons/cloudflared.yaml"], `CLOUDFLARED_HOSTNAME: "webhooks.example.com"`)

	// Status endpoint must report CLOUDFLARED_TUNNEL_TOKEN as configured.
	statusRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(statusRec, newLocalReq(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, statusRec.Code)
	var statusBody struct {
		ConfiguredKeys map[string]bool `json:"configured_keys"`
	}
	require.NoError(t, json.Unmarshal(statusRec.Body.Bytes(), &statusBody))
	assert.True(t, statusBody.ConfiguredKeys["CLOUDFLARED_TUNNEL_TOKEN"])

	// Validation errors return 400.
	badCases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "missing token",
			payload: map[string]any{
				"hostname": "webhooks.example.com",
				"secrets":  map[string]string{},
			},
		},
		{
			name: "whitespace token",
			payload: map[string]any{
				"hostname": "webhooks.example.com",
				"secrets":  map[string]string{"CLOUDFLARED_TUNNEL_TOKEN": "   "},
			},
		},
		{
			name: "invalid hostname bare label",
			payload: map[string]any{
				"hostname": "webhooks",
				"secrets":  map[string]string{"CLOUDFLARED_TUNNEL_TOKEN": testTunnelToken},
			},
		},
		{
			name: "unexpected secret key rejected",
			payload: map[string]any{
				"hostname": "webhooks.example.com",
				"secrets": map[string]string{
					"CLOUDFLARED_TUNNEL_TOKEN": testTunnelToken,
					"CLOUDFLARE_MCP_TOKEN":     "wrong",
				},
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRecorder()
			s.Handler().ServeHTTP(r, newLocalReq(http.MethodPost, "/api/addons/cloudflared", tc.payload))
			assert.Equal(t, http.StatusBadRequest, r.Code)
		})
	}
}

func TestServer_CloudflaredAddon_RequiresRepositorySetup(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		GitHubAppID:        42,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/cloudflared", map[string]any{
		"hostname": "webhooks.example.com",
		"secrets":  map[string]string{"CLOUDFLARED_TUNNEL_TOKEN": "cf-tunnel-token-EXAMPLE"},
	}))
	require.Equal(t, http.StatusPreconditionFailed, rec.Code)
	assert.Contains(t, rec.Body.String(), "Cloudflare Tunnel")
}
