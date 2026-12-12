package k8sboot

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
)

func generateTestCAPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestNewClient_Validation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		baseURL string
		token   string
		wantErr string
	}{
		{name: "empty baseURL", baseURL: "", token: "sa-token-123456", wantErr: "baseURL is required"},
		{name: "invalid baseURL", baseURL: "://bad", token: "sa-token-123456", wantErr: "invalid baseURL"},
		{name: "empty token", baseURL: "https://kubernetes.default.svc", token: " ", wantErr: "token is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, err := NewClient(tc.baseURL, tc.token, nil)
			assert.Nil(t, c)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestNewInClusterClientFromDir(t *testing.T) {
	t.Parallel()

	t.Run("valid token and ca", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("k8s-sa-token-xyz\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), generateTestCAPEM(t), 0o600))

		c, err := NewInClusterClientFromDir("https://kubernetes.default.svc", dir)
		require.NoError(t, err)
		assert.Equal(t, "https://kubernetes.default.svc", c.baseURL)
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("k8s-sa-token-xyz"))
	})

	t.Run("missing token", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		_, err := NewInClusterClientFromDir("https://kubernetes.default.svc", dir)
		require.ErrorContains(t, err, "read serviceaccount token")
	})

	t.Run("missing ca", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("tok"), 0o600))
		_, err := NewInClusterClientFromDir("https://kubernetes.default.svc", dir)
		require.ErrorContains(t, err, "read serviceaccount ca.crt")
	})

	t.Run("invalid ca pem", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("tok"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), []byte("not-a-cert"), 0o600))
		_, err := NewInClusterClientFromDir("https://kubernetes.default.svc", dir)
		require.ErrorContains(t, err, "no valid certificates")
	})
}

func TestNewInClusterClient_Hermetic(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "token"), []byte("in-cluster-hermetic-tok\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), generateTestCAPEM(t), 0o600))

	origDir := defaultServiceAccDir
	defaultServiceAccDir = dir
	t.Cleanup(func() { defaultServiceAccDir = origDir })

	c, err := NewInClusterClient()
	require.NoError(t, err)
	assert.Equal(t, defaultInClusterURL, c.baseURL)
}

func TestDetectMode_Day2WithDynamicSlug(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer k8s-tok-day2", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/apis/external-secrets.io/v1/clustersecretstores/infisical":
			w.WriteHeader(http.StatusNotFound)
		case "/apis/external-secrets.io/v1/clustersecretstores/infisical-cluster":
			_, _ = w.Write([]byte(`{"spec":{"provider":{"infisical":{"secretsScope":{"projectSlug":"custom-homelab"}}}}}`))
		case "/apis/external-secrets.io/v1/namespaces/default/secretstores/infisical":
			_, _ = w.Write([]byte(`{"spec":{"provider":{"infisical":{"secretsScope":{"projectSlug":"fallback-slug"}}}}}`))
		case "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial-config":
			_, _ = w.Write([]byte(`{"metadata":{"name":"aerial-config"},"spec":{"url":"https://github.com/org/aerial-config.git"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-day2", srv.Client())
	require.NoError(t, err)

	info, err := c.DetectMode(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ModeDay2, info.Mode)
	assert.True(t, info.HasSecretStore)
	assert.True(t, info.HasGitRepository)
	assert.Equal(t, "custom-homelab", info.InfisicalProjectSlug)
	assert.Equal(t, "https://github.com/org/aerial-config.git", info.ConfigRepoURL)
}

func TestDetectMode_Day2WithFluxSystemFallback(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/external-secrets.io/v1/namespaces/default/secretstores/infisical":
			_, _ = w.Write([]byte(`{"spec":{"provider":{"infisical":{"secretsScope":{"projectSlug":"aerial"}}}}}`))
		case "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/flux-system":
			_, _ = w.Write([]byte(`{"metadata":{"name":"flux-system"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-flux-fallback", srv.Client())
	require.NoError(t, err)

	info, err := c.DetectMode(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ModeDay2, info.Mode)
	assert.True(t, info.HasSecretStore)
	assert.True(t, info.HasGitRepository)
	assert.Equal(t, "aerial", info.InfisicalProjectSlug)
}

func TestDetectMode_FirstBoot(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-firstboot", srv.Client())
	require.NoError(t, err)

	info, err := c.DetectMode(t.Context())
	require.NoError(t, err)
	assert.Equal(t, ModeFirstBoot, info.Mode)
	assert.False(t, info.HasSecretStore)
	assert.False(t, info.HasGitRepository)
	assert.Empty(t, info.InfisicalProjectSlug)
}

func TestDetectMode_Errors(t *testing.T) {
	t.Parallel()

	t.Run("secret store 500", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-err", srv.Client())
		require.NoError(t, err)
		_, err = c.DetectMode(t.Context())
		require.ErrorContains(t, err, "status 500")
	})

	t.Run("malformed secret store json", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/apis/external-secrets.io/v1/clustersecretstores/infisical" {
				_, _ = w.Write([]byte(`{bad`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-err2", srv.Client())
		require.NoError(t, err)
		_, err = c.DetectMode(t.Context())
		require.ErrorContains(t, err, "decode secret store")
	})

	t.Run("gitrepository 500", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial-config" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-err3", srv.Client())
		require.NoError(t, err)
		_, err = c.DetectMode(t.Context())
		require.ErrorContains(t, err, "inspect flux gitrepository")
	})
}

func TestApplyBootstrapSecrets_CreateAndPatch(t *testing.T) {
	t.Parallel()

	type callRecord struct {
		method      string
		path        string
		contentType string
		data        map[string]string
	}
	var calls []callRecord

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var obj struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Data map[string]string `json:"data"`
		}
		assert.NoError(t, json.Unmarshal(body, &obj))
		calls = append(calls, callRecord{
			method:      r.Method,
			path:        r.URL.Path,
			contentType: r.Header.Get("Content-Type"),
			data:        obj.Data,
		})
		// Simulate aerial-bootstrap-secrets already existing (409 -> PATCH), github-app-auth created (201).
		if r.Method == http.MethodPost && obj.Metadata.Name == "aerial-bootstrap-secrets" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-boot", srv.Client())
	require.NoError(t, err)

	err = c.ApplyBootstrapSecrets(t.Context(), map[string][]byte{
		"DISCORD_BOT_TOKEN":      []byte("discord-secret-9876"),
		"GITHUB_APP_ID":          []byte("123456"),
		"GITHUB_APP_PRIVATE_KEY": []byte("pem-key-material-xyz"),
	})
	require.NoError(t, err)
	require.Len(t, calls, 3)

	assert.Equal(t, http.MethodPost, calls[0].method)
	assert.Equal(t, "/api/v1/namespaces/default/secrets", calls[0].path)
	assert.Equal(t, http.MethodPatch, calls[1].method)
	assert.Equal(t, "/api/v1/namespaces/default/secrets/aerial-bootstrap-secrets", calls[1].path)
	assert.Equal(t, "application/merge-patch+json", calls[1].contentType)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("discord-secret-9876")), calls[1].data["DISCORD_BOT_TOKEN"])

	assert.Equal(t, http.MethodPost, calls[2].method)
	assert.Equal(t, "/api/v1/namespaces/flux-system/secrets", calls[2].path)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("123456")), calls[2].data["githubAppID"])
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("pem-key-material-xyz")), calls[2].data["githubAppPrivateKey"])
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("pem-key-material-xyz")), calls[1].data["GITHUB_APP_PRIVATE_KEY"])
	assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("discord-secret-9876"))
	assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("pem-key-material-xyz"))
}

func TestApplyBootstrapSecrets_Errors(t *testing.T) {
	t.Parallel()

	c, err := NewClient("http://k8s.local", "k8s-tok-boot-err", nil)
	require.NoError(t, err)

	require.ErrorContains(t, c.ApplyBootstrapSecrets(t.Context(), nil), "empty")
	require.ErrorContains(t, c.ApplyBootstrapSecrets(t.Context(), map[string][]byte{"  ": []byte("x")}), "no valid keys")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, c.ApplyBootstrapSecrets(ctx, map[string][]byte{"DISCORD_BOT_TOKEN": []byte("tok")}))
	require.Error(t, c.ApplyBootstrapSecrets(ctx, map[string][]byte{"GITHUB_APP_ID": []byte("123")}))
	_, err = c.DetectMode(ctx)
	require.Error(t, err)
}

func TestGetBootstrapSecrets(t *testing.T) {
	t.Parallel()

	t.Run("decodes secret data and registers sanitizer tokens", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "/api/v1/namespaces/default/secrets/aerial-bootstrap-secrets", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{` +
				`"GITHUB_APP_ID":"` + base64.StdEncoding.EncodeToString([]byte("12345")) + `",` +
				`"GITHUB_APP_INSTALLATION_ID":"` + base64.StdEncoding.EncodeToString([]byte("67890")) + `",` +
				`"GITHUB_APP_PRIVATE_KEY":"` + base64.StdEncoding.EncodeToString([]byte("bootstrap-pem-secret-val")) + `"` +
				`}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-get-boot", srv.Client())
		require.NoError(t, err)

		got, err := c.GetBootstrapSecrets(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "12345", got["GITHUB_APP_ID"])
		assert.Equal(t, "67890", got["GITHUB_APP_INSTALLATION_ID"])
		assert.Equal(t, "bootstrap-pem-secret-val", got["GITHUB_APP_PRIVATE_KEY"])
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("bootstrap-pem-secret-val"))
	})

	t.Run("not found returns nil map and nil error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-get-404", srv.Client())
		require.NoError(t, err)

		got, err := c.GetBootstrapSecrets(t.Context())
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("invalid base64 and server error return error", func(t *testing.T) {
		t.Parallel()
		srvBadB64 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"GITHUB_APP_ID":"!!!not-base64!!!"}}`))
		}))
		t.Cleanup(srvBadB64.Close)

		cBad, err := NewClient(srvBadB64.URL, "k8s-tok-bad-b64", srvBadB64.Client())
		require.NoError(t, err)
		_, err = cBad.GetBootstrapSecrets(t.Context())
		require.ErrorContains(t, err, "decode bootstrap secret value")

		srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srvErr.Close)

		cErr, err := NewClient(srvErr.URL, "k8s-tok-500", srvErr.Client())
		require.NoError(t, err)
		_, err = cErr.GetBootstrapSecrets(t.Context())
		require.ErrorContains(t, err, "read bootstrap secrets")
	})
}

func TestWizardStateSecret(t *testing.T) {
	t.Parallel()

	t.Run("apply and get operate strictly on setup-wizard-state", func(t *testing.T) {
		t.Parallel()
		var paths []string
		var stored map[string]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.Method+" "+r.URL.Path)
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/default/secrets":
				var manifest secretManifest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&manifest))
				assert.Equal(t, "setup-wizard-state", manifest.Metadata.Name)
				stored = manifest.Data
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/default/secrets/setup-wizard-state":
				require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"data": stored}))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-wizard-state", srv.Client())
		require.NoError(t, err)

		require.NoError(t, c.ApplyWizardState(t.Context(), map[string][]byte{
			"GITHUB_APP_HTML_URL": []byte("https://github.com/apps/aerial"),
			"  ":                  []byte("ignored"),
		}))
		got, err := c.GetWizardState(t.Context())
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"GITHUB_APP_HTML_URL": "https://github.com/apps/aerial"}, got)
		for _, p := range paths {
			assert.NotContains(t, p, "aerial-bootstrap-secrets")
			assert.NotContains(t, p, "github-app-auth")
		}
	})

	t.Run("mirrors github app ids to flux-system github-app-auth without touching bootstrap secrets", func(t *testing.T) {
		t.Parallel()
		var wizardData, fluxData map[string]string
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.Method+" "+r.URL.Path)
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/default/secrets":
				var manifest secretManifest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&manifest))
				assert.Equal(t, "setup-wizard-state", manifest.Metadata.Name)
				wizardData = manifest.Data
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/flux-system/secrets":
				var manifest secretManifest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&manifest))
				assert.Equal(t, "github-app-auth", manifest.Metadata.Name)
				fluxData = manifest.Data
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-wizard-flux", srv.Client())
		require.NoError(t, err)

		require.NoError(t, c.ApplyWizardState(t.Context(), map[string][]byte{
			"GITHUB_APP_ID":              []byte("123456"),
			"GITHUB_APP_INSTALLATION_ID": []byte("789012"),
			"DISCORD_DEFAULT_CHANNEL_ID": []byte("100000000000000001"),
		}))
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("123456")), wizardData["GITHUB_APP_ID"])
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("789012")), wizardData["GITHUB_APP_INSTALLATION_ID"])
		assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("100000000000000001")), wizardData["DISCORD_DEFAULT_CHANNEL_ID"])
		assert.Equal(t, map[string]string{
			"githubAppID":             base64.StdEncoding.EncodeToString([]byte("123456")),
			"githubAppInstallationID": base64.StdEncoding.EncodeToString([]byte("789012")),
		}, fluxData)
		for _, p := range paths {
			assert.NotContains(t, p, "aerial-bootstrap-secrets")
		}
	})

	t.Run("validation errors on empty data", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("https://k8s.local", "tok", nil)
		require.NoError(t, err)
		require.ErrorContains(t, c.ApplyWizardState(t.Context(), nil), "empty")
		require.ErrorContains(t, c.ApplyWizardState(t.Context(), map[string][]byte{"  ": []byte("x")}), "no valid keys")
	})
}

func TestClusterUID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		kubeSystemStatus int
		kubeSystemBody   string
		fallbackStatus   int
		fallbackBody     string
		wantUID          string
		wantErr          string
	}{
		{
			name:             "200 returns trimmed metadata.uid",
			kubeSystemStatus: http.StatusOK,
			kubeSystemBody:   `{"metadata":{"name":"kube-system","uid":"  uid-abc-123  "}}`,
			wantUID:          "uid-abc-123",
		},
		{
			name:             "404 returns empty uid and nil error",
			kubeSystemStatus: http.StatusNotFound,
			wantUID:          "",
		},
		{
			name:             "invalid json returns error",
			kubeSystemStatus: http.StatusOK,
			kubeSystemBody:   `{bad`,
			wantErr:          "decode kube-system namespace",
		},
		{
			name:             "500 returns error",
			kubeSystemStatus: http.StatusInternalServerError,
			wantErr:          "read kube-system namespace",
		},
		{
			name:             "403 falls back to setup-wizard deployment 200 and returns trimmed uid",
			kubeSystemStatus: http.StatusForbidden,
			fallbackStatus:   http.StatusOK,
			fallbackBody:     `{"metadata":{"name":"setup-wizard","uid":"  deploy-uid-456  "}}`,
			wantUID:          "deploy-uid-456",
		},
		{
			name:             "403 falls back to setup-wizard deployment 404 and returns empty uid",
			kubeSystemStatus: http.StatusForbidden,
			fallbackStatus:   http.StatusNotFound,
			wantUID:          "",
		},
		{
			name:             "403 falls back to setup-wizard deployment 500 and returns error",
			kubeSystemStatus: http.StatusForbidden,
			fallbackStatus:   http.StatusInternalServerError,
			wantErr:          "read setup-wizard deployment",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				switch r.URL.Path {
				case "/api/v1/namespaces/kube-system":
					w.WriteHeader(tc.kubeSystemStatus)
					_, _ = w.Write([]byte(tc.kubeSystemBody))
				case "/apis/apps/v1/namespaces/default/deployments/setup-wizard":
					assert.NotZero(t, tc.fallbackStatus, "unexpected fallback request")
					w.WriteHeader(tc.fallbackStatus)
					_, _ = w.Write([]byte(tc.fallbackBody))
				default:
					assert.Failf(t, "unexpected request path", "path=%s", r.URL.Path)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-uid", srv.Client())
			require.NoError(t, err)
			uid, err := c.ClusterUID(t.Context())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantUID, uid)
		})
	}
}

func TestGetInfisicalToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantToken  string
		wantErr    string
	}{
		{
			name:       "200 returns decoded trimmed token",
			statusCode: http.StatusOK,
			body:       `{"data":{"INFISICAL_TOKEN":"` + base64.StdEncoding.EncodeToString([]byte("  inf-universal-tok-999 \n")) + `"}}`,
			wantToken:  "inf-universal-tok-999",
		},
		{
			name:       "404 returns empty token and nil error",
			statusCode: http.StatusNotFound,
			body:       "",
			wantToken:  "",
		},
		{
			name:       "200 with missing key returns empty token and nil error",
			statusCode: http.StatusOK,
			body:       `{"data":{}}`,
			wantToken:  "",
		},
		{
			name:       "200 with invalid json returns error",
			statusCode: http.StatusOK,
			body:       `not-json`,
			wantErr:    "decode infisical universal auth secret",
		},
		{
			name:       "200 with invalid base64 returns error",
			statusCode: http.StatusOK,
			body:       `{"data":{"INFISICAL_TOKEN":"!!!not-base64!!!"}}`,
			wantErr:    "decode INFISICAL_TOKEN value",
		},
		{
			name:       "500 returns error",
			statusCode: http.StatusInternalServerError,
			body:       `{"message":"boom"}`,
			wantErr:    "read infisical universal auth secret",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v1/namespaces/default/secrets/infisical-universal-auth", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-inf", srv.Client())
			require.NoError(t, err)

			got, err := c.GetInfisicalToken(t.Context())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantToken, got)
			if tc.wantToken != "" {
				assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString(tc.wantToken))
			}
		})
	}
}

func TestApplyFluxGitRepository(t *testing.T) {
	t.Parallel()

	var paths []string
	var gitRepoBody gitRepoManifest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories" {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.NoError(t, json.Unmarshal(body, &gitRepoBody))
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-flux", srv.Client())
	require.NoError(t, err)

	err = c.ApplyFluxGitRepository(t.Context(), "https://github.com/example/aerial-config.git", "github-app-auth")
	require.NoError(t, err)
	assert.Equal(t, []string{
		"POST /apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories",
		"POST /apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations",
	}, paths)
	assert.Equal(t, "github", gitRepoBody.Spec.Provider)
	require.NotNil(t, gitRepoBody.Spec.SecretRef)
	assert.Equal(t, "github-app-auth", gitRepoBody.Spec.SecretRef.Name)
}

func TestApplyFluxGitRepository_Errors(t *testing.T) {
	t.Parallel()

	t.Run("empty repoURL", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("http://k8s.local", "k8s-tok-flux-err", nil)
		require.NoError(t, err)
		require.ErrorContains(t, c.ApplyFluxGitRepository(t.Context(), "  ", ""), "repoURL is required")
	})

	t.Run("create forbidden", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-flux-403", srv.Client())
		require.NoError(t, err)
		require.ErrorContains(t, c.ApplyFluxGitRepository(t.Context(), "https://github.com/example/aerial-config.git", ""), "status 403")
	})

	t.Run("patch failure after 409", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-flux-500", srv.Client())
		require.NoError(t, err)
		require.ErrorContains(t, c.ApplyFluxGitRepository(t.Context(), "https://github.com/example/aerial-config.git", ""), "status 500")
	})
}

func TestClusterStatus(t *testing.T) {
	t.Parallel()

	t.Run("all ready", func(t *testing.T) {
		t.Parallel()
		var seenRestate bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/apis/restate.dev/v1beta1/namespaces/default/restatedeployments/eri-restate" {
				seenRestate = true
				_, _ = w.Write([]byte(`{"spec":{"replicas":1},"status":{"readyReplicas":1,"conditions":[{"type":"Ready","status":"True"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"spec":{"replicas":1},"status":{"readyReplicas":1}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-status", srv.Client())
		require.NoError(t, err)

		summary, err := c.ClusterStatus(t.Context())
		require.NoError(t, err)
		assert.True(t, seenRestate)
		assert.True(t, summary.AllReady)
		require.Len(t, summary.Components, 5)
		assert.Equal(t, "eri", summary.Components[0].Name)
		assert.True(t, summary.Components[0].Present)
		assert.True(t, summary.Components[0].Ready)
		assert.Equal(t, "eri-restate", summary.Components[1].Name)
		assert.True(t, summary.Components[1].Ready)
	})

	t.Run("missing and unready components", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/apis/apps/v1/namespaces/default/deployments/infisical" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"spec":{"replicas":2},"status":{"readyReplicas":1}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-status2", srv.Client())
		require.NoError(t, err)

		summary, err := c.ClusterStatus(t.Context())
		require.NoError(t, err)
		assert.False(t, summary.AllReady)
		assert.False(t, summary.Components[3].Present)
		assert.False(t, summary.Components[0].Ready)
	})

	t.Run("api error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-status3", srv.Client())
		require.NoError(t, err)

		summary, err := c.ClusterStatus(t.Context())
		require.ErrorContains(t, err, "query deployment eri")
		assert.Empty(t, summary.Components)
	})

	t.Run("invalid json", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{invalid`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-status4", srv.Client())
		require.NoError(t, err)

		_, err = c.ClusterStatus(t.Context())
		require.ErrorContains(t, err, "decode deployment eri")
	})
}

func TestGetTailscaleFunnelFQDN(t *testing.T) {
	t.Parallel()

	encode := func(s string) string {
		return base64.StdEncoding.EncodeToString([]byte(s))
	}

	tests := []struct {
		name    string
		status  int
		body    string
		want    string
		wantErr string
	}{
		{
			name:   "valid fqdn with trailing dot",
			status: http.StatusOK,
			body:   `{"data":{"device_fqdn":"` + encode("aerial-funnel.tail1234.ts.net.") + `","auth_key":"` + encode("super-secret-tailscale-key") + `"}}`,
			want:   "aerial-funnel.tail1234.ts.net",
		},
		{
			name:   "valid fqdn without trailing dot",
			status: http.StatusOK,
			body:   `{"data":{"device_fqdn":"` + encode("aerial-funnel.tail1234.ts.net") + `"}}`,
			want:   "aerial-funnel.tail1234.ts.net",
		},
		{
			name:   "secret not found",
			status: http.StatusNotFound,
			want:   "",
		},
		{
			name:   "device_fqdn key absent",
			status: http.StatusOK,
			body:   `{"data":{"other_key":"` + encode("ignored") + `"}}`,
			want:   "",
		},
		{
			name:   "device_fqdn decodes to empty",
			status: http.StatusOK,
			body:   `{"data":{"device_fqdn":"` + encode("  . ") + `"}}`,
			want:   "",
		},
		{
			name:    "invalid fqdn rejected",
			status:  http.StatusOK,
			body:    `{"data":{"device_fqdn":"` + encode("evil.example.com") + `"}}`,
			wantErr: "not a valid .ts.net hostname",
		},
		{
			name:    "invalid base64",
			status:  http.StatusOK,
			body:    `{"data":{"device_fqdn":"!!!not-base64!!!"}}`,
			wantErr: "decode tailscale funnel device_fqdn",
		},
		{
			name:    "malformed secret json",
			status:  http.StatusOK,
			body:    `{bad`,
			wantErr: "decode tailscale funnel state secret",
		},
		{
			name:    "k8s api error",
			status:  http.StatusForbidden,
			wantErr: "read tailscale funnel state secret",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v1/namespaces/default/secrets/tailscale-funnel-state", r.URL.Path)
				w.WriteHeader(tc.status)
				if tc.body != "" {
					_, _ = w.Write([]byte(tc.body))
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-funnel", srv.Client())
			require.NoError(t, err)

			got, err := c.GetTailscaleFunnelFQDN(t.Context())
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				assert.NotContains(t, err.Error(), "super-secret-tailscale-key")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClassifyTailscaleFunnelLog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		logText  string
		wantCode string
	}{
		{name: "empty log", logText: "", wantCode: ""},
		{name: "normal startup log", logText: "boot: starting tailscaled\nserving funnel on 443", wantCode: ""},
		{name: "benign mention of authkey and magicdns", logText: "boot: loaded authkey from env, magicdns enabled, nodeAttrs synced", wantCode: ""},
		{name: "invalid key", logText: "backend error: invalid key: tskey-auth-secret", wantCode: FunnelErrorInvalidAuthKey},
		{name: "api key not valid", logText: "controlclient: API key not valid", wantCode: FunnelErrorInvalidAuthKey},
		{name: "key has expired", logText: "auth error: key has expired", wantCode: FunnelErrorInvalidAuthKey},
		{name: "already used", logText: "one-off authkey already used", wantCode: FunnelErrorInvalidAuthKey},
		{name: "unauthorized", logText: "401 Unauthorized from controlplane", wantCode: FunnelErrorInvalidAuthKey},
		{name: "funnel not available", logText: "Funnel not available on this tailnet", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "funnel is not enabled", logText: "error: funnel is not enabled", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "https is not enabled", logText: "HTTPS is not enabled for your tailnet", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "not able to issue tls certs", logText: "serve proxy: this node is not able to issue TLS certs, so this will likely not work", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "ensure that https is enabled", logText: "To make it work, ensure that HTTPS is enabled for your tailnet", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "magicdns disabled", logText: "MagicDNS must be enabled to use HTTPS", wantCode: FunnelErrorFunnelNotEnabled},
		{name: "nodeattrs missing", logText: "missing funnel nodeAttrs capability", wantCode: FunnelErrorFunnelNotEnabled},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, msg := ClassifyTailscaleFunnelLog(tc.logText)
			assert.Equal(t, tc.wantCode, code)
			if tc.wantCode != "" {
				assert.NotEmpty(t, msg)
			} else {
				assert.Empty(t, msg)
			}
		})
	}
}

func TestClassifyTailscaleFunnelProgress(t *testing.T) {
	t.Parallel()

	runningStatuses := []podContainerStatus{
		{Name: "tailscale", State: podContainerState{Running: &podContainerRunning{StartedAt: "2026-01-01T00:00:00Z"}}},
	}

	tests := []struct {
		name        string
		podPresent  bool
		statuses    []podContainerStatus
		logText     string
		certReady   bool
		wantStage   string
		wantMessage string
	}{
		{
			name:        "pod not present",
			podPresent:  false,
			wantStage:   FunnelStageDeploying,
			wantMessage: "Deploying Tailscale Funnel pod...",
		},
		{
			name:        "pod present with no container statuses",
			podPresent:  true,
			statuses:    nil,
			wantStage:   FunnelStageStarting,
			wantMessage: "Starting Tailscale Funnel container...",
		},
		{
			name:       "pod present with waiting container",
			podPresent: true,
			statuses: []podContainerStatus{
				{Name: "tailscale", State: podContainerState{Waiting: &podContainerWaiting{Reason: "ContainerCreating"}}},
			},
			wantStage:   FunnelStageStarting,
			wantMessage: "Starting Tailscale Funnel container...",
		},
		{
			name:       "pod present with empty container state",
			podPresent: true,
			statuses: []podContainerStatus{
				{Name: "tailscale"},
			},
			wantStage:   FunnelStageStarting,
			wantMessage: "Starting Tailscale Funnel container...",
		},
		{
			name:        "running container with empty logs is joining",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "",
			wantStage:   FunnelStageJoining,
			wantMessage: "Joining your tailnet...",
		},
		{
			name:        "running container with generic logs is joining",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "booting tailscaled\nconnecting to control plane",
			wantStage:   FunnelStageJoining,
			wantMessage: "Joining your tailnet...",
		},
		{
			name:        "tls-cert-pending after startup complete is provisioning cert",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "Startup complete\nhealth(warnable=tls-cert-pending): error: provisioning cert",
			wantStage:   FunnelStageProvisioningCert,
			wantMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
		},
		{
			name:        "acme SetDNS call is provisioning cert",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "starting SetDNS call for _acme-challenge.aerial.tail1234.ts.net",
			wantStage:   FunnelStageProvisioningCert,
			wantMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
		},
		{
			name:        "requesting cert is provisioning cert",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "cert: requesting cert...",
			wantStage:   FunnelStageProvisioningCert,
			wantMessage: "Provisioning Let's Encrypt TLS certificate (usually ~30–60s)...",
		},
		{
			name:        "got cert supersedes cert pending",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "requesting cert...\nstarting SetDNS call for _acme-challenge\ngot cert for aerial.tail1234.ts.net",
			wantStage:   FunnelStageOnline,
			wantMessage: "Tailscale Funnel is online — waiting for public hostname...",
		},
		{
			name:        "tls-cert-pending ok supersedes tls-cert-pending error",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "health(warnable=tls-cert-pending): error: still pending\nhealth(warnable=tls-cert-pending): ok",
			wantStage:   FunnelStageOnline,
			wantMessage: "Tailscale Funnel is online — waiting for public hostname...",
		},
		{
			name:        "startup complete without pending cert is online",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "Startup complete",
			wantStage:   FunnelStageOnline,
			wantMessage: "Tailscale Funnel is online — waiting for public hostname...",
		},
		{
			name:        "joining log with certReady promotes to online",
			podPresent:  true,
			statuses:    runningStatuses,
			logText:     "noisy proxy log line",
			certReady:   true,
			wantStage:   FunnelStageOnline,
			wantMessage: "Tailscale Funnel is online.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stage, msg := classifyTailscaleFunnelProgress(tc.podPresent, tc.statuses, tc.logText, tc.certReady)
			assert.Equal(t, tc.wantStage, stage)
			assert.Equal(t, tc.wantMessage, msg)
		})
	}
}

func TestInspectTailscaleFunnelHealth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		podsStatus  int
		podsBody    string
		logStatus   int
		logBody     string
		prevStatus  int
		prevBody    string
		wantPresent bool
		wantCode    string
		wantMsgPart string
		wantStage   string
		wantErr     string
	}{
		{name: "no pods present", podsStatus: http.StatusOK, podsBody: `{"items":[]}`, wantPresent: false, wantStage: FunnelStageDeploying},
		{name: "pods endpoint 404 returns not present", podsStatus: http.StatusNotFound, wantPresent: false, wantStage: FunnelStageDeploying},
		{name: "malformed pod list json", podsStatus: http.StatusOK, podsBody: `{bad`, wantErr: "decode tailscale-funnel pod list"},
		{
			name:        "crashloopbackoff with empty message",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"invalid-ts"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}]}`,
			logStatus:   http.StatusNotFound,
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "ImagePullBackOff",
		},
		{
			name:        "terminated non-zero exit with empty reason and message",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":2}}}]}}]}`,
			logStatus:   http.StatusNotFound,
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "Error",
		},
		{
			name:        "healthy pod with clean logs ignores stale previous log",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","restartCount":0}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "tailscaled running normally",
			prevStatus:  http.StatusOK,
			prevBody:    "login failed: invalid key",
			wantPresent: true,
		},
		{
			name:        "picks newest pod and classifies invalid auth key",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-old","creationTimestamp":"2026-01-01T00:00:00Z"}},{"metadata":{"name":"ts-new","creationTimestamp":"2026-01-02T00:00:00Z"}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "login failed: api key does not exist",
			wantPresent: true,
			wantCode:    FunnelErrorInvalidAuthKey,
			wantMsgPart: "Reusable auth key",
		},
		{
			name:        "falls back to previous log for funnel not enabled",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","restartCount":2}]}}]}`,
			logStatus:   http.StatusBadRequest,
			prevStatus:  http.StatusOK,
			prevBody:    "HTTPS is not enabled on tailnet",
			wantPresent: true,
			wantCode:    FunnelErrorFunnelNotEnabled,
			wantMsgPart: "MagicDNS",
		},
		{
			name:        "crashloopbackoff pod error when logs unclassified",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off 5m0s restarting failed container"}}}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "starting...",
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "CrashLoopBackOff",
		},
		{
			name:        "terminated non-zero exit pod error",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":1,"reason":"Error","message":"exited"}}}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "",
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "exited",
		},
		{
			name:       "k8s list pods forbidden",
			podsStatus: http.StatusForbidden,
			wantErr:    "list tailscale-funnel pods",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					assert.Equal(t, "app.kubernetes.io/name=tailscale-funnel", r.URL.Query().Get("labelSelector"))
					w.WriteHeader(tc.podsStatus)
					_, _ = w.Write([]byte(tc.podsBody))
				case "/api/v1/namespaces/default/pods/ts-1/log", "/api/v1/namespaces/default/pods/ts-new/log":
					if r.URL.Query().Get("previous") == "true" {
						w.WriteHeader(tc.prevStatus)
						_, _ = w.Write([]byte(tc.prevBody))
						return
					}
					w.WriteHeader(tc.logStatus)
					_, _ = w.Write([]byte(tc.logBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-health", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantPresent, got.PodPresent)
			assert.Equal(t, tc.wantCode, got.ErrorCode)
			if tc.wantMsgPart != "" {
				assert.Contains(t, got.ErrorMessage, tc.wantMsgPart)
			}
			if tc.wantStage != "" {
				assert.Equal(t, tc.wantStage, got.Stage)
				assert.NotEmpty(t, got.StageMessage)
			}
		})
	}
}

func TestInspectTailscaleFunnelHealth_Stages(t *testing.T) {
	t.Parallel()

	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	const runningPodBody = `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"running":{"startedAt":"2026-01-01T00:00:01Z"}}}]}}]}`
	const waitingPodBody = `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"ContainerCreating"}}}]}}]}`

	tests := []struct {
		name       string
		podBody    string
		secretBody string
		logBody    string
		wantStage  string
	}{
		{
			name:      "running pod provisioning tls cert reports provisioning_cert stage",
			logBody:   "Startup complete\nstarting SetDNS call for _acme-challenge.aerial.tail1234.ts.net",
			wantStage: FunnelStageProvisioningCert,
		},
		{
			name:      "running pod with cert ready reports online stage",
			logBody:   "health(warnable=tls-cert-pending): error: pending\nhealth(warnable=tls-cert-pending): ok",
			wantStage: FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and crt in secret reports online stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","aerial-edge.tail1234.ts.net.crt":"` + encode("CERTDATA") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and https_endpoint in secret reports online stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","https_endpoint":"` + encode("https://aerial-edge.tail1234.ts.net") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and only device_fqdn reports joining stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageJoining,
		},
		{
			name:       "waiting container with cert in secret reports starting stage",
			podBody:    waitingPodBody,
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","aerial-edge.tail1234.ts.net.crt":"` + encode("CERTDATA") + `"}}`,
			logBody:    "",
			wantStage:  FunnelStageStarting,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			podBody := tc.podBody
			if podBody == "" {
				podBody = runningPodBody
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(podBody))
				case "/api/v1/namespaces/default/secrets/tailscale-funnel-state":
					if tc.secretBody == "" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.secretBody))
				case "/api/v1/namespaces/default/pods/ts-1/log":
					assert.Contains(t, r.Header.Get("Accept"), "application/json")
					assert.NotEqual(t, "text/plain", r.Header.Get("Accept"))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.logBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-stage", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			require.NoError(t, err)
			assert.True(t, got.PodPresent)
			assert.Empty(t, got.ErrorCode)
			assert.Equal(t, tc.wantStage, got.Stage)
			assert.NotEmpty(t, got.StageMessage)
		})
	}
}

func TestInspectTailscaleFunnelHealth_DeviceID(t *testing.T) {
	t.Parallel()

	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	tests := []struct {
		name         string
		secretBody   string
		wantDeviceID string
	}{
		{
			name:         "extracts valid device_id from state secret",
			secretBody:   `{"data":{"device_id":"` + encode("nJDwxT9uQP11CNTRL") + `","device_fqdn":"` + encode("aerial-edge.tail1234.ts.net.") + `"}}`,
			wantDeviceID: "nJDwxT9uQP11CNTRL",
		},
		{
			name:         "ignores invalid device_id with unsafe characters",
			secretBody:   `{"data":{"device_id":"` + encode("../bad?x=1") + `"}}`,
			wantDeviceID: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"}}]}`))
				case "/api/v1/namespaces/default/secrets/tailscale-funnel-state":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.secretBody))
				case "/api/v1/namespaces/default/pods/ts-1/log":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("tailscaled running normally"))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-id", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			require.NoError(t, err)
			assert.True(t, got.PodPresent)
			assert.Equal(t, tc.wantDeviceID, got.DeviceID)
		})
	}
}

type capturedPatch struct {
	method      string
	path        string
	contentType string
	auth        string
	body        map[string]any
}

func newPatchCaptureServer(t *testing.T) (*httptest.Server, *capturedPatch) {
	t.Helper()
	got := &capturedPatch{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method = r.Method
		got.path = r.URL.Path
		got.contentType = r.Header.Get("Content-Type")
		got.auth = r.Header.Get("Authorization")
		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(bodyBytes, &got.body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestForceSyncExternalSecret_Success(t *testing.T) {
	t.Parallel()

	srv, got := newPatchCaptureServer(t)

	c, err := NewClient(srv.URL, "k8s-tok-sync", srv.Client())
	require.NoError(t, err)

	require.NoError(t, c.ForceSyncExternalSecret(t.Context(), "default", "tailscale-funnel-secret"))
	assert.Equal(t, http.MethodPatch, got.method)
	assert.Equal(t, "/apis/external-secrets.io/v1/namespaces/default/externalsecrets/tailscale-funnel-secret", got.path)
	assert.Equal(t, "application/merge-patch+json", got.contentType)
	assert.Equal(t, "Bearer k8s-tok-sync", got.auth)

	meta, ok := got.body["metadata"].(map[string]any)
	require.True(t, ok)
	annotations, ok := meta["annotations"].(map[string]any)
	require.True(t, ok)
	tsStr, ok := annotations["force-sync"].(string)
	require.True(t, ok)
	tsVal, err := strconv.ParseInt(tsStr, 10, 64)
	require.NoError(t, err)
	assert.Greater(t, tsVal, int64(0))
}

func TestForceSyncExternalSecret_Errors(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty namespace or name", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("https://kubernetes.default.svc", "k8s-tok", nil)
		require.NoError(t, err)
		require.ErrorContains(t, c.ForceSyncExternalSecret(t.Context(), " ", "tailscale-funnel-secret"), "namespace and name are required")
		require.ErrorContains(t, c.ForceSyncExternalSecret(t.Context(), "default", ""), "namespace and name are required")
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
			err = c.ForceSyncExternalSecret(t.Context(), "default", "tailscale-funnel-secret")
			require.ErrorContains(t, err, strconv.Itoa(status))
		}
	})
}

func TestReconcileFluxGitRepository_Success(t *testing.T) {
	t.Parallel()

	srv, got := newPatchCaptureServer(t)

	c, err := NewClient(srv.URL, "k8s-tok-flux", srv.Client())
	require.NoError(t, err)

	require.NoError(t, c.ReconcileFluxGitRepository(t.Context(), "aerial-config"))
	assert.Equal(t, http.MethodPatch, got.method)
	assert.Equal(t, "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial-config", got.path)
	assert.Equal(t, "application/merge-patch+json", got.contentType)
	assert.Equal(t, "Bearer k8s-tok-flux", got.auth)

	meta, ok := got.body["metadata"].(map[string]any)
	require.True(t, ok)
	annotations, ok := meta["annotations"].(map[string]any)
	require.True(t, ok)
	tsStr, ok := annotations["reconcile.fluxcd.io/requestedAt"].(string)
	require.True(t, ok)
	_, err = time.Parse(time.RFC3339Nano, tsStr)
	require.NoError(t, err)
}

func TestReconcileFluxGitRepository_Errors(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty name", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("https://kubernetes.default.svc", "k8s-tok", nil)
		require.NoError(t, err)
		require.ErrorContains(t, c.ReconcileFluxGitRepository(t.Context(), " "), "name is required")
		require.ErrorContains(t, c.ReconcileFluxGitRepository(t.Context(), ""), "name is required")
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
			err = c.ReconcileFluxGitRepository(t.Context(), "aerial-config")
			require.ErrorContains(t, err, strconv.Itoa(status))
		}
	})
}
