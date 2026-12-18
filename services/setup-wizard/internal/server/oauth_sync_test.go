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
			name:  "x triggers force-sync for egress-proxy-oauth-secret and shared-secrets",
			addon: "x",
			payload: map[string]any{
				"client_id":         "x-cid",
				"callback_base_url": "https://oauth.example.com",
				"accounts":          []map[string]any{{"alias": "main"}},
				"secrets":           map[string]string{"X_OAUTH_CLIENT_SECRET": "x-sec"},
			},
			wantCalls: [][2]string{
				{"default", "egress-proxy-oauth-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "x ignores force-sync error as best effort",
			addon: "x",
			payload: map[string]any{
				"client_id":         "x-cid",
				"callback_base_url": "https://oauth.example.com",
				"accounts":          []map[string]any{{"alias": "main"}},
				"secrets":           map[string]string{"X_OAUTH_CLIENT_SECRET": "x-sec"},
			},
			forceSyncErr: errors.New("externalsecret not found"),
			wantCalls: [][2]string{
				{"default", "egress-proxy-oauth-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "cloudflare triggers force-sync for egress-proxy-oauth-secret and shared-secrets",
			addon: "cloudflare",
			payload: map[string]any{
				"secrets": map[string]string{"CLOUDFLARE_MCP_TOKEN": "cf-tok"},
			},
			wantCalls: [][2]string{
				{"default", "egress-proxy-oauth-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "google without secrets does not force-sync",
			addon: "google",
			payload: map[string]any{
				"client_id": "g-cid",
			},
			wantCalls: nil,
		},
		{
			name:  "google with secrets triggers google-mcp-secret and shared-secrets",
			addon: "google",
			payload: map[string]any{
				"client_id": "g-cid",
				"secrets":   map[string]string{"GOOGLE_OAUTH_CLIENT_SECRET": "g-sec"},
			},
			wantCalls: [][2]string{
				{"default", "google-mcp-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "bluesky with secrets triggers bsky-mcp-secret and shared-secrets",
			addon: "bluesky",
			payload: map[string]any{
				"accounts": []map[string]any{{"alias": "main", "handle": "bot.bsky.social"}},
				"secrets":  map[string]string{"BSKY_MAIN_APP_PASSWORD": "app-pw"},
			},
			wantCalls: [][2]string{
				{"default", "bsky-mcp-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "twilio with secrets triggers prospera-secret and shared-secrets",
			addon: "twilio",
			payload: map[string]any{
				"twilio_account_sid":      "AC123",
				"twilio_from_number":      "+15551234567",
				"public_webhook_base_url": "https://edge.example.ts.net",
				"secrets":                 map[string]string{"TWILIO_AUTH_TOKEN": "tw-tok"},
			},
			wantCalls: [][2]string{
				{"default", "prospera-secret"},
				{"default", "shared-secrets"},
			},
		},
		{
			name:  "homeassistant with secrets triggers shared-secrets only",
			addon: "homeassistant",
			payload: map[string]any{
				"secrets": map[string]string{"HA_TOKEN": "ha-tok"},
			},
			wantCalls: [][2]string{
				{"default", "shared-secrets"},
			},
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
