package k8sboot

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInspectGoogleMCPStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		statusCode  int
		podBody     string
		wantPresent bool
		wantStage   string
		wantMsgSub  string
	}{
		{
			name:        "404 returns deploying",
			statusCode:  http.StatusNotFound,
			wantPresent: false,
			wantStage:   GoogleMCPStageDeploying,
			wantMsgSub:  "Starting the Google connector…",
		},
		{
			name:        "empty pod list returns deploying",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[]}`,
			wantPresent: false,
			wantStage:   GoogleMCPStageDeploying,
			wantMsgSub:  "Starting the Google connector…",
		},
		{
			name:        "pod without container statuses returns scheduling",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStageScheduling,
			wantMsgSub:  "Starting the Google connector…",
		},
		{
			name:        "empty container state returns scheduling",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStageScheduling,
			wantMsgSub:  "Starting the Google connector…",
		},
		{
			name:        "ContainerCreating returns pulling_image",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"waiting":{"reason":"ContainerCreating"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStagePullingImage,
			wantMsgSub:  "Downloading the Google connector…",
		},
		{
			name:        "PodInitializing returns pulling_image",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"other","state":{"waiting":{"reason":"PodInitializing"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStagePullingImage,
			wantMsgSub:  "Downloading the Google connector…",
		},
		{
			name:        "ImagePullBackOff returns pod_error",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStagePodError,
			wantMsgSub:  "The Google connector failed to start (ImagePullBackOff).",
		},
		{
			name:        "CrashLoopBackOff returns pod_error",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStagePodError,
			wantMsgSub:  "The Google connector failed to start (CrashLoopBackOff).",
		},
		{
			name:        "running google-mcp container selected over sidecar returns starting",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-old","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"terminated":{"exitCode":1}}}]}},{"metadata":{"name":"google-mcp-new","creationTimestamp":"2026-01-02T00:00:00Z"},"status":{"containerStatuses":[{"name":"sidecar","state":{"waiting":{"reason":"ContainerCreating"}}},{"name":"google-mcp","state":{"running":{"startedAt":"2026-01-02T00:00:01Z"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStageStarting,
			wantMsgSub:  "Almost ready…",
		},
		{
			name:        "terminated container returns restarting",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}]}`,
			wantPresent: true,
			wantStage:   GoogleMCPStageRestarting,
			wantMsgSub:  "Restarting the Google connector…",
		},
		{
			name:        "terminating pod during rollout returns deploying",
			statusCode:  http.StatusOK,
			podBody:     `{"items":[{"metadata":{"name":"google-mcp-1","creationTimestamp":"2026-01-01T00:00:00Z","deletionTimestamp":"2026-01-01T00:00:05Z"},"status":{"containerStatuses":[{"name":"google-mcp","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}]}`,
			wantPresent: false,
			wantStage:   GoogleMCPStageDeploying,
			wantMsgSub:  "Starting the Google connector…",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v1/namespaces/default/pods", r.URL.Path)
				assert.Equal(t, "app.kubernetes.io/name=google-mcp", r.URL.Query().Get("labelSelector"))
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.podBody))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-gmcp", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectGoogleMCPStatus(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantPresent, got.PodPresent)
			assert.Equal(t, tc.wantStage, got.Stage)
			assert.Contains(t, got.Message, tc.wantMsgSub)
		})
	}
}

func TestInspectGoogleMCPStatus_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
	}{
		{
			name:       "http 500 error",
			statusCode: http.StatusInternalServerError,
			body:       `{"message":"internal error"}`,
		},
		{
			name:       "malformed json body",
			statusCode: http.StatusOK,
			body:       `{not-json`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-gmcp-err", srv.Client())
			require.NoError(t, err)

			_, err = c.InspectGoogleMCPStatus(t.Context())
			require.Error(t, err)
		})
	}
}
