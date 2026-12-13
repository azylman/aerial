package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func TestHandleGetBuildConcurrency_LiveResponse(t *testing.T) {
	t.Parallel()

	vrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/internal/config/build-concurrency", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"max_active_chunks":2,"configured":true,"min":1,"max":6,"default":6}`))
	}))
	t.Cleanup(vrSrv.Close)

	s := NewServer(Deps{
		VanadisRestateURL: vrSrv.URL,
		HTTPClient:        vrSrv.Client(),
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/settings/build-concurrency", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	var got buildConcurrencySettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, buildConcurrencySettingsResponse{
		MaxActiveChunks:  2,
		Configured:       true,
		Min:              1,
		Max:              6,
		BootstrapDefault: 1,
	}, got)
}

func TestHandleGetBuildConcurrency_Unreachable(t *testing.T) {
	t.Parallel()

	vrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(vrSrv.Close)

	s := NewServer(Deps{
		VanadisRestateURL: vrSrv.URL,
		HTTPClient:        vrSrv.Client(),
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/settings/build-concurrency", nil))
	assert.Equal(t, http.StatusBadGateway, rec.Code)
}

func TestHandlePutBuildConcurrency_Valid(t *testing.T) {
	t.Parallel()

	gh := &fakeGitHubApp{
		existingFiles: map[string]string{
			vanadisConfigPath: "vanadis_restate:\n  github_credential: app\n  github_owner: acme\n",
		},
		pr: githubapp.PRResult{
			DirectCommit: true,
			HTMLURL:      "https://github.com/acme/aerial-config/commit/abc",
		},
	}
	k8s := &fakeK8s{}
	s := NewServer(Deps{
		GitHubApp:               gh,
		K8s:                     k8s,
		GitHubAppID:             123,
		GitHubAppInstallationID: 456,
		GitHubAppPrivateKeyPEM:  "pem-data",
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPut, "/api/settings/build-concurrency", map[string]any{
		"max_active_chunks": 3,
		"config_repo_owner": "acme",
		"config_repo_name":  "aerial-config",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, gh.lastPROpts.DirectCommit)
	merged := gh.lastPROpts.Files[vanadisConfigPath]
	assert.Contains(t, merged, "max_active_chunks: 3")
	assert.Contains(t, merged, "github_owner: acme")
	assert.Contains(t, merged, "github_credential: app")
	assert.Equal(t, []string{"aerial-config"}, k8s.reconcileFluxCalls)
}

func TestHandlePutBuildConcurrency_OutOfRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
	}{
		{name: "zero", body: `{"max_active_chunks":0}`},
		{name: "negative", body: `{"max_active_chunks":-1}`},
		{name: "above max", body: `{"max_active_chunks":7}`},
		{name: "malformed json", body: `{`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{})
			req := httptest.NewRequest(http.MethodPut, "/api/settings/build-concurrency", bytes.NewBufferString(tc.body))
			req.Host = "setup.lan:8090"
			req.Header.Set("Origin", "http://setup.lan:8090")
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}

func TestHandlePutBuildConcurrency_MissingCSRF(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{})
	req := httptest.NewRequest(http.MethodPut, "/api/settings/build-concurrency", bytes.NewBufferString(`{"max_active_chunks":2}`))
	req.Host = "setup.lan:8090"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestMergeVanadisBootstrapYAML_DefaultMaxActiveChunks(t *testing.T) {
	t.Parallel()

	merged, changed, err := mergeVanadisBootstrapYAML("vanadis_restate:\n  github_credential: app\n", "acme", 10, 20)
	require.NoError(t, err)
	require.True(t, changed)
	assert.Contains(t, merged, "max_active_chunks: 1")
	assert.Contains(t, merged, "github_owner: acme")

	preserved, _, err := mergeVanadisBootstrapYAML("vanadis_restate:\n  github_credential: app\n  max_active_chunks: 4\n", "acme", 10, 20)
	require.NoError(t, err)
	assert.Contains(t, preserved, "max_active_chunks: 4")
	assert.NotContains(t, preserved, "max_active_chunks: 1")
}

func TestHandleGetBuildConcurrency_DecodeAndRangeErrors(t *testing.T) {
	t.Parallel()

	assert.Equal(t, defaultVanadisRestateURL, NewServer(Deps{}).vanadisRestateBaseURL())

	tests := []struct {
		name string
		body string
	}{
		{name: "invalid json", body: `{`},
		{name: "out of range zero", body: `{"max_active_chunks":0,"configured":true}`},
		{name: "out of range high", body: `{"max_active_chunks":9,"configured":true}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(vrSrv.Close)

			s := NewServer(Deps{VanadisRestateURL: vrSrv.URL, HTTPClient: vrSrv.Client()})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/settings/build-concurrency", nil))
			assert.Equal(t, http.StatusBadGateway, rec.Code)
		})
	}
}

func TestHandlePutBuildConcurrency_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("missing github config returns 412", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPut, "/api/settings/build-concurrency", map[string]any{
			"max_active_chunks": 2,
		}))
		assert.Equal(t, http.StatusPreconditionFailed, rec.Code)
	})

	t.Run("read file failure returns 502", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			GitHubApp:               &fakeGitHubApp{readErr: errors.New("gh read down")},
			GitHubAppID:             123,
			GitHubAppInstallationID: 456,
			GitHubAppPrivateKeyPEM:  "pem-data",
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPut, "/api/settings/build-concurrency", map[string]any{
			"max_active_chunks": 2,
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
		}))
		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})

	t.Run("invalid existing yaml returns 500", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			GitHubApp: &fakeGitHubApp{
				existingFiles: map[string]string{vanadisConfigPath: ":\tinvalid"},
			},
			GitHubAppID:             123,
			GitHubAppInstallationID: 456,
			GitHubAppPrivateKeyPEM:  "pem-data",
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPut, "/api/settings/build-concurrency", map[string]any{
			"max_active_chunks": 2,
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
		}))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})

	t.Run("create config pr failure returns 502", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{
			GitHubApp: &fakeGitHubApp{
				existingFiles: map[string]string{vanadisConfigPath: ""},
				prErr:         errors.New("commit failed"),
			},
			GitHubAppID:             123,
			GitHubAppInstallationID: 456,
			GitHubAppPrivateKeyPEM:  "pem-data",
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPut, "/api/settings/build-concurrency", map[string]any{
			"max_active_chunks": 2,
			"config_repo_owner": "acme",
			"config_repo_name":  "aerial-config",
		}))
		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})

	t.Run("merge unchanged returns false", func(t *testing.T) {
		t.Parallel()
		_, changed, err := mergeVanadisMaxActiveChunksYAML("vanadis_restate:\n  max_active_chunks: 3\n", 3)
		require.NoError(t, err)
		assert.False(t, changed)
	})
}
