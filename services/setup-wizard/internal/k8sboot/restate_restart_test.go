package k8sboot

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRestartRestateDeployment_Success(t *testing.T) {
	t.Parallel()

	srv, got := newPatchCaptureServer(t)

	c, err := NewClient(srv.URL, "k8s-tok-rd", srv.Client())
	require.NoError(t, err)

	require.NoError(t, c.RestartRestateDeployment(t.Context(), "default", "eri-restate"))
	assert.Equal(t, http.MethodPatch, got.method)
	assert.Equal(t, "/apis/restate.dev/v1beta1/namespaces/default/restatedeployments/eri-restate", got.path)
	assert.Equal(t, "application/merge-patch+json", got.contentType)
	assert.Equal(t, "Bearer k8s-tok-rd", got.auth)

	spec, ok := got.body["spec"].(map[string]any)
	require.True(t, ok)
	tpl, ok := spec["template"].(map[string]any)
	require.True(t, ok)
	meta, ok := tpl["metadata"].(map[string]any)
	require.True(t, ok)
	annotations, ok := meta["annotations"].(map[string]any)
	require.True(t, ok)
	tsStr, ok := annotations["kubectl.kubernetes.io/restartedAt"].(string)
	require.True(t, ok)
	_, err = time.Parse(time.RFC3339Nano, tsStr)
	require.NoError(t, err)
}

func TestRestartRestateDeployment_Errors(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty namespace or name", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("https://kubernetes.default.svc", "k8s-tok", nil)
		require.NoError(t, err)
		require.ErrorContains(t, c.RestartRestateDeployment(t.Context(), " ", "eri-restate"), "namespace and name are required")
		require.ErrorContains(t, c.RestartRestateDeployment(t.Context(), "default", ""), "namespace and name are required")
	})

	t.Run("returns error on non-2xx status", func(t *testing.T) {
		t.Parallel()
		for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok", srv.Client())
			require.NoError(t, err)
			err = c.RestartRestateDeployment(t.Context(), "default", "eri-restate")
			require.ErrorContains(t, err, strconv.Itoa(status))
		}
	})

	t.Run("returns error on transport failure", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		srvURL := srv.URL
		client := srv.Client()
		srv.Close()

		c, err := NewClient(srvURL, "k8s-tok", client)
		require.NoError(t, err)
		err = c.RestartRestateDeployment(t.Context(), "default", "eri-restate")
		require.ErrorContains(t, err, "patch restatedeployment")
	})
}
