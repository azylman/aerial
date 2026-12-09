package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPlaceholderAuthKey      = "tskey-auth-" + "EXAMPLE-PLACEHOLDER-NOT-A-REAL-KEY"
	testPlaceholderClientSecret = "tskey-client-" + "EXAMPLE-PLACEHOLDER-OAUTH-SECRET"
)

func TestServer_TailscaleFunnelAddon(t *testing.T) {
	t.Parallel()

	assert.Contains(t, statusSecretKeys(), "TAILSCALE_AUTHKEY")

	inf := &fakeInfisical{projectID: "proj-1", stored: map[string]string{}}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
	})

	// tailscale-funnel must not appear in GET /api/addons catalog.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/addons", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "tailscale-funnel")

	// Valid request succeeds, stores secret, and never echoes secret value.
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/tailscale-funnel", map[string]any{
		"hostname": "my-edge",
		"secrets":  map[string]string{"TAILSCALE_AUTHKEY": testPlaceholderAuthKey},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, testPlaceholderAuthKey, inf.stored["TAILSCALE_AUTHKEY"])
	assert.NotContains(t, rec.Body.String(), testPlaceholderAuthKey)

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
