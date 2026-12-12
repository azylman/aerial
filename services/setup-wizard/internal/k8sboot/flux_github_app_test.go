package k8sboot

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFluxGitHubAppSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		status int
		data   map[string]string
		want   map[string]string
	}{
		{
			name:   "reads decoded github-app-auth from flux-system",
			status: http.StatusOK,
			data: map[string]string{
				"githubAppID":             base64.StdEncoding.EncodeToString([]byte("111")),
				"githubAppInstallationID": base64.StdEncoding.EncodeToString([]byte("222")),
				"githubAppPrivateKey":     base64.StdEncoding.EncodeToString([]byte("PEM-FLUX")),
			},
			want: map[string]string{
				"githubAppID":             "111",
				"githubAppInstallationID": "222",
				"githubAppPrivateKey":     "PEM-FLUX",
			},
		},
		{
			name:   "returns nil when secret does not exist",
			status: http.StatusNotFound,
			want:   nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v1/namespaces/flux-system/secrets/github-app-auth", r.URL.Path)
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK {
					require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"data": tc.data}))
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok", srv.Client())
			require.NoError(t, err)
			got, err := c.GetFluxGitHubAppSecret(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
