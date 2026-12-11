package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_ConfigureAddon_ForceSyncEgressProxyOAuthSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		addon        string
		payload      map[string]any
		forceSyncErr error
		wantCalls    [][2]string
	}{
		{
			name:  "x triggers force-sync for egress-proxy-oauth-secret",
			addon: "x",
			payload: map[string]any{
				"client_id":         "x-cid",
				"callback_base_url": "https://oauth.example.com",
				"accounts":          []map[string]any{{"alias": "main"}},
				"secrets":           map[string]string{"X_OAUTH_CLIENT_SECRET": "x-sec"},
			},
			wantCalls: [][2]string{{"default", "egress-proxy-oauth-secret"}},
		},
		{
			name:  "x ignores force-sync error as best effort",
			addon: "x",
			payload: map[string]any{
				"client_id":         "x-cid",
				"callback_base_url": "https://oauth.example.com",
				"accounts":          []map[string]any{{"alias": "main"}},
			},
			forceSyncErr: errors.New("externalsecret not found"),
			wantCalls:    [][2]string{{"default", "egress-proxy-oauth-secret"}},
		},
		{
			name:  "cloudflare triggers force-sync for egress-proxy-oauth-secret",
			addon: "cloudflare",
			payload: map[string]any{
				"secrets": map[string]string{"CLOUDFLARE_MCP_TOKEN": "cf-tok"},
			},
			wantCalls: [][2]string{{"default", "egress-proxy-oauth-secret"}},
		},
		{
			name:  "google does not force-sync egress-proxy-oauth-secret",
			addon: "google",
			payload: map[string]any{
				"client_id": "g-cid",
			},
			wantCalls: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
			k8s := &fakeK8s{forceSyncErr: tc.forceSyncErr}
			s := NewServer(Deps{
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
				K8s:                k8s,
			})

			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/"+tc.addon, tc.payload))
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tc.wantCalls, k8s.forceSyncCalls)
		})
	}
}
