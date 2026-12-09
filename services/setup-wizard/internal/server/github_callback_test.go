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
