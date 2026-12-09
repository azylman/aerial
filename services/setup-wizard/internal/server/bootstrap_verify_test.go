package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func TestHandleBootstrap_VerifyAppAccess(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		verifyErr      error
		wantStatus     int
		wantK8sWritten bool
	}{
		{
			name:           "invalid credentials returns 400 with zero k8s writes",
			verifyErr:      errGitHubAppAuth,
			wantStatus:     http.StatusBadRequest,
			wantK8sWritten: false,
		},
		{
			name:           "generic verification failure returns 400 with zero k8s writes",
			verifyErr:      errors.New("bad installation"),
			wantStatus:     http.StatusBadRequest,
			wantK8sWritten: false,
		},
		{
			name:           "upstream failure returns 502 with zero k8s writes",
			verifyErr:      errGitHubAppUpstream,
			wantStatus:     http.StatusBadGateway,
			wantK8sWritten: false,
		},
		{
			name:           "valid credentials proceeds to write secrets and flux",
			verifyErr:      nil,
			wantStatus:     http.StatusOK,
			wantK8sWritten: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			k8s := &fakeK8s{}
			srv := NewServer(Deps{
				K8s:       k8s,
				GitHubApp: &fakeGitHubApp{verifyErr: tc.verifyErr},
			})

			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/bootstrap", map[string]any{
				"discord_bot_token":      "secret-discord-token",
				"config_repo_url":        "https://github.com/org/aerial-config.git",
				"github_app_id":          11,
				"github_installation_id": 22,
				"github_private_key_pem": "SECRET-PEM-KEY",
			}))

			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.NotContains(t, rec.Body.String(), "SECRET-PEM-KEY")
			assert.NotContains(t, rec.Body.String(), "secret-discord-token")
			if tc.wantK8sWritten {
				assert.NotNil(t, k8s.secrets)
				assert.Equal(t, "https://github.com/org/aerial-config.git", k8s.fluxRepo)
			} else {
				assert.Nil(t, k8s.secrets)
				assert.Empty(t, k8s.fluxRepo)
			}
		})
	}
}

func newVerifyAppStub(t *testing.T, mintStatus, repoStatus int, closeSrv bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/22/access_tokens":
			w.WriteHeader(mintStatus)
			if mintStatus == http.StatusCreated {
				_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`))
			}
		case "/repos/org/aerial-config":
			if closeSrv {
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			w.WriteHeader(repoStatus)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDefaultGitHubAppClient_VerifyAppAccess(t *testing.T) {
	t.Parallel()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	validPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))

	tests := []struct {
		name       string
		pem        string
		mintStatus int
		repoStatus int
		closeSrv   bool
		wantErr    error
	}{
		{
			name:    "invalid pem fails with auth error",
			pem:     "not-a-pem",
			wantErr: errGitHubAppAuth,
		},
		{
			name:       "mint 401 fails with auth error",
			pem:        validPEM,
			mintStatus: http.StatusUnauthorized,
			wantErr:    errGitHubAppAuth,
		},
		{
			name:       "repo 404 fails with auth error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusNotFound,
			wantErr:    errGitHubAppAuth,
		},
		{
			name:       "repo 503 fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusServiceUnavailable,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:       "closed server fails with upstream error",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			closeSrv:   true,
			wantErr:    errGitHubAppUpstream,
		},
		{
			name:       "valid token and 200 repo check succeeds",
			pem:        validPEM,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			wantErr:    nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ghStub := newVerifyAppStub(t, tc.mintStatus, tc.repoStatus, tc.closeSrv)
			client := defaultGitHubAppClient{
				apiBaseURL: ghStub.URL,
				httpClient: ghStub.Client(),
			}
			gotErr := client.VerifyAppAccess(t.Context(), githubapp.ConfigPROptions{
				AppID:          11,
				InstallationID: 22,
				PrivateKeyPEM:  tc.pem,
				Owner:          "org",
				Repo:           "aerial-config",
			})
			if tc.wantErr == nil {
				assert.NoError(t, gotErr)
				return
			}
			require.Error(t, gotErr)
			assert.ErrorIs(t, gotErr, tc.wantErr)
			assert.NotContains(t, gotErr.Error(), tc.pem)
		})
	}
}
