package k8sboot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepullImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		jobName    string
		image      string
		statusCode int
		wantErr    string
	}{
		{
			name:       "creates prepull job on 201",
			jobName:    "prepull-google-mcp",
			image:      "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1",
			statusCode: http.StatusCreated,
		},
		{
			name:       "treats 409 conflict as idempotent nil",
			jobName:    "prepull-tailscale-funnel",
			image:      "ghcr.io/tailscale/tailscale:v1.106.4",
			statusCode: http.StatusConflict,
		},
		{
			name:    "rejects empty job name",
			jobName: " ",
			image:   "ghcr.io/tailscale/tailscale:v1.106.4",
			wantErr: "jobName must be a valid lowercase RFC-1123 DNS label",
		},
		{
			name:    "rejects invalid uppercase job name",
			jobName: "Prepull_Invalid",
			image:   "ghcr.io/tailscale/tailscale:v1.106.4",
			wantErr: "jobName must be a valid lowercase RFC-1123 DNS label",
		},
		{
			name:    "rejects empty image",
			jobName: "prepull-google-mcp",
			image:   "   ",
			wantErr: "image is required",
		},
		{
			name:       "propagates 500 server error",
			jobName:    "prepull-google-mcp",
			image:      "ghcr.io/taylorwilsdon/google_workspace_mcp:2.2.1",
			statusCode: http.StatusInternalServerError,
			wantErr:    "status 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var gotMethod, gotPath, gotContentType string
			var gotBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				gotContentType = r.Header.Get("Content-Type")
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
				w.WriteHeader(tc.statusCode)
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-prepull", srv.Client())
			require.NoError(t, err)

			err = c.PrepullImage(t.Context(), tc.jobName, tc.image)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, http.MethodPost, gotMethod)
			assert.Equal(t, "/apis/batch/v1/namespaces/default/jobs", gotPath)
			assert.Equal(t, "application/json", gotContentType)
			assert.Equal(t, "batch/v1", gotBody["apiVersion"])
			assert.Equal(t, "Job", gotBody["kind"])

			meta, ok := gotBody["metadata"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tc.jobName, meta["name"])
			assert.Equal(t, "default", meta["namespace"])

			spec, ok := gotBody["spec"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, float64(60), spec["ttlSecondsAfterFinished"])
			assert.Equal(t, float64(0), spec["backoffLimit"])
			assert.Equal(t, float64(120), spec["activeDeadlineSeconds"])
		})
	}
}
