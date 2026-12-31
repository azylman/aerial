package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func TestServer_GitHubCallbackAcceptNegotiation(t *testing.T) {
	t.Parallel()

	issueState := func(t *testing.T, s *Server) string {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/github/manifest", map[string]any{
			"name":         "aerial-setup",
			"redirect_url": "http://127.0.0.1:8090/api/github/callback",
		}))
		require.Equal(t, http.StatusOK, rec.Code)
		var manifest struct {
			RedirectURL string `json:"redirect_url"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &manifest))
		u, err := url.Parse(manifest.RedirectURL)
		require.NoError(t, err)
		assert.Empty(t, u.Query().Get("state"))
		st := rec.Header().Get("X-Aerial-Manifest-State")
		require.NotEmpty(t, st)
		return st
	}

	t.Run("html redirect to install_url", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			K8s: k8s,
			GitHubApp: &fakeGitHubApp{
				creds: githubapp.AppCredentials{
					AppID:   42,
					PEM:     "PRIVATE-KEY-PEM-SECRET",
					Slug:    "aerial-setup",
					HTMLURL: "https://github.com/apps/aerial-setup/",
				},
			},
		})
		st := issueState(t, s)
		req := newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code&state="+url.QueryEscape(st), nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "https://github.com/apps/aerial-setup/installations/new", rec.Header().Get("Location"))
		assert.Equal(t, []byte("PRIVATE-KEY-PEM-SECRET"), k8s.secrets["GITHUB_APP_PRIVATE_KEY"])
	})

	t.Run("html fallback when html_url empty", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			K8s: k8s,
			GitHubApp: &fakeGitHubApp{
				creds: githubapp.AppCredentials{
					AppID: 42,
					PEM:   "PRIVATE-KEY-PEM-SECRET",
					Slug:  "aerial-setup",
				},
			},
		})
		st := issueState(t, s)
		req := newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code&state="+url.QueryEscape(st), nil)
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "/?step=3&github_created=1", rec.Header().Get("Location"))
	})

	t.Run("json response when Accept is application/json", func(t *testing.T) {
		t.Parallel()
		k8s := &fakeK8s{}
		s := NewServer(Deps{
			K8s: k8s,
			GitHubApp: &fakeGitHubApp{
				creds: githubapp.AppCredentials{
					AppID:   42,
					PEM:     "PRIVATE-KEY-PEM-SECRET",
					Slug:    "aerial-setup",
					HTMLURL: "https://github.com/apps/aerial-setup",
				},
			},
		})
		st := issueState(t, s)
		req := newLocalReq(http.MethodGet, "/api/github/callback?code=temp-code&state="+url.QueryEscape(st), nil)
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `"install_url":"https://github.com/apps/aerial-setup/installations/new"`)
		assert.NotContains(t, rec.Body.String(), "PRIVATE-KEY-PEM-SECRET")
	})
}

func TestServer_GitHubCallbacksErrorHTMLVsJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		path            string
		accept          string
		wantStatus      int
		wantContentType string
		wantHTML        bool
	}{
		{
			name:            "manifest callback invalid state html",
			path:            "/api/github/callback?code=temp-code&state=invalid-state",
			accept:          "text/html,application/xhtml+xml",
			wantStatus:      http.StatusForbidden,
			wantContentType: "text/html; charset=utf-8",
			wantHTML:        true,
		},
		{
			name:            "manifest callback invalid state json",
			path:            "/api/github/callback?code=temp-code&state=invalid-state",
			accept:          "application/json",
			wantStatus:      http.StatusForbidden,
			wantContentType: "application/json",
			wantHTML:        false,
		},
		{
			name:            "setup callback invalid installation_id html",
			path:            "/api/github/setup-callback?installation_id=bad",
			accept:          "text/html",
			wantStatus:      http.StatusBadRequest,
			wantContentType: "text/html; charset=utf-8",
			wantHTML:        true,
		},
		{
			name:            "setup callback invalid installation_id json",
			path:            "/api/github/setup-callback?installation_id=bad",
			accept:          "application/json",
			wantStatus:      http.StatusBadRequest,
			wantContentType: "application/json",
			wantHTML:        false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{K8s: &fakeK8s{}})
			req := newLocalReq(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept", tc.accept)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantContentType, rec.Header().Get("Content-Type"))
			if tc.wantHTML {
				assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))
				assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' 'nonce-")
				assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "style-src 'self'")
				assert.Contains(t, rec.Body.String(), `<link rel="stylesheet" href="/setup/oauth/assets/oauth.css">`)
				assert.Contains(t, rec.Body.String(), `<script type="module" src="/setup/oauth/assets/oauth.js" defer></script>`)
				assert.Contains(t, rec.Body.String(), "GitHub setup failed")
				assert.Contains(t, rec.Body.String(), `"try_again_url":"/?step=3"`)
			} else {
				assert.Contains(t, rec.Body.String(), `"error":`)
			}
		})
	}
}

func TestServer_GitHubSetupCallback_PopupHTMLVsRedirect(t *testing.T) {
	t.Parallel()

	t.Run("popup=1 with HTML accept renders close-window success page", func(t *testing.T) {
		t.Parallel()
		fk := &fakeK8s{}
		s := NewServer(Deps{
			K8s: fk,
			GitHubApp: &fakeGitHubApp{
				installations: []githubapp.Installation{{ID: 98765}},
			},
			GitHubAppID:            42,
			GitHubAppPrivateKeyPEM: "pem-fixture",
		})
		req := newLocalReq(http.MethodGet, "/api/github/setup-callback?installation_id=98765&popup=1", nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.Contains(t, rec.Body.String(), "GitHub Connected")
		assert.Contains(t, rec.Body.String(), "you can close this window and return to Setup Wizard.")
		assert.Contains(t, rec.Body.String(), `"return_url":"../../?step=3\u0026github_installed=1\u0026installation_id=98765"`)
		assert.Contains(t, rec.Body.String(), "Return to Setup Wizard")
		assert.Equal(t, "98765", string(fk.wizardState["GITHUB_APP_INSTALLATION_ID"]))
	})

	redirectCases := []struct {
		name   string
		path   string
		accept string
	}{
		{
			name:   "popup=1 without HTML accept preserves 302 redirect",
			path:   "/api/github/setup-callback?installation_id=98765&popup=1",
			accept: "application/json",
		},
		{
			name:   "without popup=1 HTML accept preserves 302 redirect",
			path:   "/api/github/setup-callback?installation_id=98765",
			accept: "text/html",
		},
	}

	for _, tc := range redirectCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewServer(Deps{
				K8s: &fakeK8s{},
				GitHubApp: &fakeGitHubApp{
					installations: []githubapp.Installation{{ID: 98765}},
				},
				GitHubAppID:            42,
				GitHubAppPrivateKeyPEM: "pem-fixture",
			})
			req := newLocalReq(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept", tc.accept)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, "../../?step=3&github_installed=1&installation_id=98765", rec.Header().Get("Location"))
		})
	}
}
