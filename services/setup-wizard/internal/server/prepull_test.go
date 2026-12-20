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

	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
)

func (f *fakeK8s) PrepullImage(_ context.Context, jobName, image string) error {
	f.prepullCalls = append(f.prepullCalls, [2]string{jobName, image})
	if f.prepullErr != nil {
		return f.prepullErr
	}
	return f.err
}

func TestServer_PrepullAddons(t *testing.T) {
	t.Parallel()

	t.Run("triggers allowlisted connector and tailscale-funnel prepulls and ignores connectors without images or unknown addons", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{K8s: k8s})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/prepull", map[string]any{
			"addons": []string{"google", "tailscale-funnel", "bluesky", "twilio", "x", "cloudflare", "homeassistant", "evil-image:latest", "google"},
		}))
		require.Equal(t, http.StatusOK, rec.Code)

		var body struct {
			Triggered []string `json:"triggered"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, []string{"google", "tailscale-funnel", "bluesky", "twilio"}, body.Triggered)
		assert.Equal(t, [][2]string{
			{"prepull-google-mcp", "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1"},
			{"prepull-tailscale-funnel", "ghcr.io/tailscale/tailscale:v1.106.4"},
			{"prepull-bsky-mcp", "ghcr.io/azylman/aerial-bsky-mcp:latest"},
			{"prepull-prospera", "ghcr.io/azylman/aerial-prospera:latest"},
		}, k8s.prepullCalls)
	})

	t.Run("returns 200 OK best-effort when K8s PrepullImage fails", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{prepullErr: errors.New("rbac forbidden")}
		s := NewServer(Deps{K8s: k8s})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/prepull", map[string]any{
			"addons": []string{"google"},
		}))
		require.Equal(t, http.StatusOK, rec.Code)

		var body struct {
			Triggered []string `json:"triggered"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, []string{"google"}, body.Triggered)
	})

	t.Run("returns 400 on invalid JSON body", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{K8s: &fakeK8s{}})
		req := httptest.NewRequest(http.MethodPost, "/api/addons/prepull", strings.NewReader("{bad"))
		req.Host = "setup.lan:8090"
		req.Header.Set("Origin", "http://setup.lan:8090")
		req.Header.Set(guard.SetupHeader, guard.SetupHeaderValue)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("respects configured ImageRegistry override for first-party addon images", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			K8s:           k8s,
			ImageRegistry: "  ghcr.io/myfork/  ",
		})

		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/prepull", map[string]any{
			"addons": []string{"google", "tailscale-funnel", "bluesky", "twilio"},
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, [][2]string{
			{"prepull-google-mcp", "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1"},
			{"prepull-tailscale-funnel", "ghcr.io/tailscale/tailscale:v1.106.4"},
			{"prepull-bsky-mcp", "ghcr.io/myfork/aerial-bsky-mcp:latest"},
			{"prepull-prospera", "ghcr.io/myfork/aerial-prospera:latest"},
		}, k8s.prepullCalls)
	})
}
