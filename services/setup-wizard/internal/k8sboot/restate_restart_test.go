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

func TestGetExternalSecretStatus_Success(t *testing.T) {
	t.Parallel()

	t.Run("decodes ready status refreshTime and syncedResourceVersion", func(t *testing.T) {
		t.Parallel()
		var gotMethod, gotPath, gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":{"conditions":[{"type":"Ready","status":"True","reason":"SecretSynced"}],"refreshTime":"2026-12-22T06:05:12Z","syncedResourceVersion":"1-abc123"}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-es", srv.Client())
		require.NoError(t, err)

		got, found, err := c.GetExternalSecretStatus(t.Context(), "default", "eri-secret")
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, http.MethodGet, gotMethod)
		assert.Equal(t, "/apis/external-secrets.io/v1/namespaces/default/externalsecrets/eri-secret", gotPath)
		assert.Equal(t, "Bearer k8s-tok-es", gotAuth)
		assert.True(t, got.Ready)
		assert.Equal(t, time.Date(2026, 12, 22, 6, 5, 12, 0, time.UTC), got.RefreshTime)
		assert.Equal(t, "1-abc123", got.SyncedResourceVersion)
	})

	t.Run("returns not found on 404", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-es", srv.Client())
		require.NoError(t, err)

		got, found, err := c.GetExternalSecretStatus(t.Context(), "default", "eri-secret")
		require.NoError(t, err)
		assert.False(t, found)
		assert.Equal(t, ExternalSecretStatus{}, got)
	})

	t.Run("handles missing refreshTime and non-ready condition", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":{"conditions":[{"type":"Ready","status":"False","reason":"SecretSyncedError"}]}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-es", srv.Client())
		require.NoError(t, err)

		got, found, err := c.GetExternalSecretStatus(t.Context(), "default", "eri-secret")
		require.NoError(t, err)
		assert.True(t, found)
		assert.False(t, got.Ready)
		assert.True(t, got.RefreshTime.IsZero())
		assert.Empty(t, got.SyncedResourceVersion)
	})
}

func TestGetExternalSecretStatus_Errors(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty namespace or name", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("https://kubernetes.default.svc", "k8s-tok", nil)
		require.NoError(t, err)
		_, _, err = c.GetExternalSecretStatus(t.Context(), " ", "eri-secret")
		require.ErrorContains(t, err, "namespace and name are required")
		_, _, err = c.GetExternalSecretStatus(t.Context(), "default", "")
		require.ErrorContains(t, err, "namespace and name are required")
	})

	t.Run("returns error on non-2xx status", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok", srv.Client())
		require.NoError(t, err)
		_, _, err = c.GetExternalSecretStatus(t.Context(), "default", "eri-secret")
		require.ErrorContains(t, err, "403")
	})

	t.Run("returns error on invalid json or refreshTime", func(t *testing.T) {
		t.Parallel()
		for _, body := range []string{`{bad json`, `{"status":{"refreshTime":"not-a-timestamp"}}`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok", srv.Client())
			require.NoError(t, err)
			_, _, err = c.GetExternalSecretStatus(t.Context(), "default", "eri-secret")
			require.Error(t, err)
		}
	})
}
