package githubapp_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

func generateTestPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	block := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}
	return string(pem.EncodeToMemory(block))
}

func TestBuildManifest_Success(t *testing.T) {
	t.Parallel()

	m, err := githubapp.BuildManifest(githubapp.ManifestOptions{
		RedirectURL: "https://aerial.lan/setup/github/callback",
		SetupURL:    "https://aerial.lan/setup/github/installed",
	})
	require.NoError(t, err)
	assert.Equal(t, "aerial-setup", m.Name)
	assert.Equal(t, "https://aerial.lan", m.URL)
	assert.Equal(t, "https://aerial.lan/setup/github/callback", m.RedirectURL)
	assert.Equal(t, "https://aerial.lan/setup/github/installed", m.SetupURL)
	assert.False(t, m.Public)
	assert.Equal(t, map[string]string{
		"contents":      "write",
		"pull_requests": "write",
		"metadata":      "read",
		"checks":        "write",
		"actions":       "read",
		"statuses":      "read",
	}, m.DefaultPermissions)
	assert.Equal(t, []string{
		"push",
		"pull_request",
		"pull_request_review",
		"check_run",
		"workflow_run",
	}, m.DefaultEvents)
	assert.Equal(t, map[string]any{
		"url":    "https://example.com/webhooks/github",
		"active": true,
	}, m.HookAttributes)
}

func TestBuildManifest_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		opts githubapp.ManifestOptions
	}{
		{
			name: "missing redirect url",
			opts: githubapp.ManifestOptions{},
		},
		{
			name: "invalid redirect url scheme",
			opts: githubapp.ManifestOptions{RedirectURL: "ftp://aerial.lan/cb"},
		},
		{
			name: "invalid app url",
			opts: githubapp.ManifestOptions{
				RedirectURL: "https://aerial.lan/cb",
				URL:         "not-a-url",
			},
		},
		{
			name: "invalid setup url",
			opts: githubapp.ManifestOptions{
				RedirectURL: "https://aerial.lan/cb",
				SetupURL:    "://bad",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := githubapp.BuildManifest(tc.opts)
			assert.Error(t, err)
		})
	}
}

func TestExchangeManifestCode_Success(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/app-manifests/code-123/conversions", r.URL.Path)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(githubapp.AppCredentials{
			AppID:         42,
			PEM:           "pem-fixture-body",
			ClientID:      "Iv1.abc",
			WebhookSecret: "whsec",
			Slug:          "aerial-setup",
			HTMLURL:       "https://github.com/apps/aerial-setup",
		})
	}))
	t.Cleanup(srv.Close)

	creds, err := githubapp.ExchangeManifestCode(t.Context(), srv.Client(), srv.URL, "code-123")
	require.NoError(t, err)
	assert.Equal(t, int64(42), creds.AppID)
	assert.Equal(t, "Iv1.abc", creds.ClientID)
	assert.Equal(t, "aerial-setup", creds.Slug)
	assert.Equal(t, "https://github.com/apps/aerial-setup", creds.HTMLURL)
}

func TestExchangeManifestCode_Errors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app-manifests/bad-status/conversions":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"id":42,"pem":"pem-fixture-body"}`))
		case "/app-manifests/bad-json/conversions":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("{invalid"))
		case "/app-manifests/missing-fields/conversions":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":0}`))
		}
	}))
	t.Cleanup(srv.Close)

	_, err := githubapp.ExchangeManifestCode(t.Context(), srv.Client(), srv.URL, "")
	assert.ErrorContains(t, err, "manifest code is required")

	_, err = githubapp.ExchangeManifestCode(t.Context(), srv.Client(), srv.URL, "bad-status")
	assert.ErrorContains(t, err, "status 404")
	_, err = githubapp.ExchangeManifestCode(t.Context(), srv.Client(), srv.URL, "bad-json")
	assert.ErrorContains(t, err, "decode manifest conversion response")
	_, err = githubapp.ExchangeManifestCode(t.Context(), srv.Client(), srv.URL, "missing-fields")
	assert.ErrorContains(t, err, "missing app id or private key")

	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedSrv.Close()
	_, err = githubapp.ExchangeManifestCode(t.Context(), closedSrv.Client(), closedSrv.URL, "unreachable")
	assert.ErrorContains(t, err, "exchange manifest code")
}

func TestCreateConfigPR_NewBranchAndNewPR(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	written := map[string]string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/refs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/setup/addons"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/contents/k8s/addon.yaml":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut && r.URL.Path == "/repos/acme/aerial-config/contents/k8s/addon.yaml":
			var body struct {
				Content string `json:"content"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			decoded, err := base64.StdEncoding.DecodeString(body.Content)
			require.NoError(t, err)
			mu.Lock()
			written["k8s/addon.yaml"] = string(decoded)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"content":{"sha":"file-sha"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/pulls":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"number":7,"html_url":"https://github.com/acme/aerial-config/pull/7"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	res, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  generateTestPEM(t),
		Owner:          "acme",
		Repo:           "aerial-config",
		Branch:         "setup/addons",
		Title:          "feat: enable addons",
		Body:           "Configured by Setup Wizard",
		Files: map[string]string{
			"k8s/addon.yaml": "apiVersion: v1\n",
		},
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	})
	require.NoError(t, err)
	assert.Equal(t, 7, res.Number)
	assert.Equal(t, "https://github.com/acme/aerial-config/pull/7", res.HTMLURL)
	assert.Equal(t, "setup/addons", res.Branch)
	assert.Equal(t, "apiVersion: v1\n", written["k8s/addon.yaml"])
}

func TestCreateConfigPR_ExistingBranchFileAndPR(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/refs":
			w.WriteHeader(http.StatusUnprocessableEntity)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/aerial-config/git/refs/heads/setup/addons":
			assert.Fail(t, "expected existing branch with open PR not to be force-reset")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/contents/config.yaml":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"sha":"old-file-sha"}`))
		case r.Method == http.MethodPut && r.URL.Path == "/repos/acme/aerial-config/contents/config.yaml":
			var body struct {
				SHA string `json:"sha"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "old-file-sha", body.SHA)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/pulls":
			w.WriteHeader(http.StatusUnprocessableEntity)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/pulls":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[{"number":11,"html_url":"https://github.com/acme/aerial-config/pull/11"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	res, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  generateTestPEM(t),
		Owner:          "acme",
		Repo:           "aerial-config",
		Branch:         "setup/addons",
		Title:          "feat: update config",
		Files:          map[string]string{"config.yaml": "timezone: UTC\n"},
		APIBaseURL:     srv.URL,
		HTTPClient:     srv.Client(),
	})
	require.NoError(t, err)
	assert.Equal(t, 11, res.Number)
	assert.Equal(t, "https://github.com/acme/aerial-config/pull/11", res.HTMLURL)
}

func TestCreateConfigPR_ValidationErrors(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name    string
		opts    githubapp.ConfigPROptions
		wantErr string
	}{
		{
			name:    "missing owner",
			opts:    githubapp.ConfigPROptions{AppID: 12, InstallationID: 99, PrivateKeyPEM: pemKey, APIBaseURL: srv.URL, HTTPClient: srv.Client(), Repo: "r", Branch: "b", Title: "t", Files: map[string]string{"a": "b"}},
			wantErr: "owner is required",
		},
		{
			name:    "missing repo",
			opts:    githubapp.ConfigPROptions{AppID: 12, InstallationID: 99, PrivateKeyPEM: pemKey, APIBaseURL: srv.URL, HTTPClient: srv.Client(), Owner: "o", Branch: "b", Title: "t", Files: map[string]string{"a": "b"}},
			wantErr: "repo is required",
		},
		{
			name:    "missing branch",
			opts:    githubapp.ConfigPROptions{AppID: 12, InstallationID: 99, PrivateKeyPEM: pemKey, APIBaseURL: srv.URL, HTTPClient: srv.Client(), Owner: "o", Repo: "r", Title: "t", Files: map[string]string{"a": "b"}},
			wantErr: "branch is required",
		},
		{
			name:    "missing title",
			opts:    githubapp.ConfigPROptions{AppID: 12, InstallationID: 99, PrivateKeyPEM: pemKey, APIBaseURL: srv.URL, HTTPClient: srv.Client(), Owner: "o", Repo: "r", Branch: "b", Files: map[string]string{"a": "b"}},
			wantErr: "title is required",
		},
		{
			name:    "missing files",
			opts:    githubapp.ConfigPROptions{AppID: 12, InstallationID: 99, PrivateKeyPEM: pemKey, APIBaseURL: srv.URL, HTTPClient: srv.Client(), Owner: "o", Repo: "r", Branch: "b", Title: "t"},
			wantErr: "at least one file is required",
		},
		{
			name:    "invalid app config",
			opts:    githubapp.ConfigPROptions{Owner: "o", Repo: "r", Branch: "b", Title: "t", Files: map[string]string{"a": "b"}},
			wantErr: "init github app token source",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := githubapp.CreateConfigPR(t.Context(), tc.opts)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func newFailureTestServer(t *testing.T, failStep string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleFailureStep(w, r, failStep)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func handleFailureStep(w http.ResponseWriter, r *http.Request, failStep string) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
		if failStep == "mint" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
		handleBaseRefFailure(w, failStep)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/refs":
		handleCreateBranchFailure(w, failStep)
	case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/aerial-config/git/refs/heads/setup/addons":
		w.WriteHeader(http.StatusInternalServerError)
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/contents/a.yaml":
		handleGetFileFailure(w, failStep)
	case r.Method == http.MethodPut && r.URL.Path == "/repos/acme/aerial-config/contents/a.yaml":
		handlePutFileFailure(w, failStep)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/pulls":
		handleCreatePRFailure(w, failStep)
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/pulls":
		handleListPRFailure(w, failStep)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func closeConn(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			if closeErr := conn.Close(); closeErr != nil {
				return
			}
		}
	}
}

func handleCreateBranchFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "create_branch_eof":
		closeConn(w)
	case "create_branch":
		w.WriteHeader(http.StatusInternalServerError)
	case "update_branch":
		w.WriteHeader(http.StatusUnprocessableEntity)
	default:
		w.WriteHeader(http.StatusCreated)
	}
}

func handlePutFileFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "put_file_eof":
		closeConn(w)
	case "put_file":
		w.WriteHeader(http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusCreated)
	}
}

func handleListPRFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "list_pr_eof":
		closeConn(w)
	case "list_pr":
		w.WriteHeader(http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}
}

func handleBaseRefFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "base_ref_eof":
		closeConn(w)
	case "base_ref_conflict":
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"Git Repository is empty."}`))
	case "base_ref":
		w.WriteHeader(http.StatusInternalServerError)
	case "base_ref_json":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
	}
}

func handleGetFileFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "get_file_eof":
		closeConn(w)
	case "get_file":
		w.WriteHeader(http.StatusInternalServerError)
	case "get_file_json":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{invalid`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func handleCreatePRFailure(w http.ResponseWriter, failStep string) {
	switch failStep {
	case "create_pr_eof":
		closeConn(w)
	case "create_pr":
		w.WriteHeader(http.StatusInternalServerError)
	case "create_pr_json":
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case "list_pr_eof", "list_pr", "list_pr_empty":
		w.WriteHeader(http.StatusUnprocessableEntity)
	default:
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"number":7,"html_url":"https://github.com/acme/aerial-config/pull/7"}`))
	}
}

func TestCreateConfigPR_APIFailures(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name     string
		failStep string
		wantErr  string
	}{
		{name: "mint token fails", failStep: "mint", wantErr: "mint installation token"},
		{name: "get base ref transport error", failStep: "base_ref_eof", wantErr: "git/ref/heads/main"},
		{name: "get base ref empty repo conflict", failStep: "base_ref_conflict", wantErr: "repository is empty"},
		{name: "get base ref fails", failStep: "base_ref", wantErr: "get base branch ref failed with status 500"},
		{name: "get base ref bad json", failStep: "base_ref_json", wantErr: "invalid git ref response"},
		{name: "create branch transport error", failStep: "create_branch_eof", wantErr: "git/refs"},
		{name: "create branch fails", failStep: "create_branch", wantErr: "create branch failed with status 500"},
		{name: "update branch fails", failStep: "update_branch", wantErr: "update branch failed with status 500"},
		{name: "get file transport error", failStep: "get_file_eof", wantErr: "contents/a.yaml"},
		{name: "get file fails", failStep: "get_file", wantErr: "get file metadata failed with status 500"},
		{name: "get file bad json", failStep: "get_file_json", wantErr: "decode existing file metadata"},
		{name: "put file transport error", failStep: "put_file_eof", wantErr: "contents/a.yaml"},
		{name: "put file fails", failStep: "put_file", wantErr: "put file failed with status 500"},
		{name: "create pr transport error", failStep: "create_pr_eof", wantErr: "pulls"},
		{name: "create pr fails", failStep: "create_pr", wantErr: "create pull request failed with status 500"},
		{name: "create pr bad json", failStep: "create_pr_json", wantErr: "invalid pull request response"},
		{name: "list pr transport error", failStep: "list_pr_eof", wantErr: "pulls"},
		{name: "list pr fails", failStep: "list_pr", wantErr: "list pull requests failed with status 500"},
		{name: "list pr empty", failStep: "list_pr_empty", wantErr: "could not be located"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newFailureTestServer(t, tc.failStep)
			_, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
				AppID:          12,
				InstallationID: 99,
				PrivateKeyPEM:  pemKey,
				Owner:          "acme",
				Repo:           "aerial-config",
				Branch:         "setup/addons",
				Title:          "feat: test",
				Files:          map[string]string{"a.yaml": "k: v\n"},
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
			})
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestCreateConfigPR_ExistingBranchListPRFailureDoesNotForceReset(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/refs":
			w.WriteHeader(http.StatusUnprocessableEntity)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/pulls":
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/aerial-config/git/refs/heads/setup/addons":
			assert.Fail(t, "must not force-reset branch when open PR lookup fails")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	_, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  generateTestPEM(t),
		Owner:          "acme",
		Repo:           "aerial-config",
		Branch:         "setup/addons",
		Title:          "feat: enable addons",
		Files:          map[string]string{"config.yaml": "ok: true\n"},
		APIBaseURL:     srv.URL,
		HTTPClient:     srv.Client(),
	})
	assert.ErrorContains(t, err, "list pull requests failed with status 500")
}

func TestDiscoverInstallations(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name    string
		appID   int64
		pem     string
		status  int
		body    string
		want    []githubapp.Installation
		wantErr string
	}{
		{
			name:   "success",
			appID:  12,
			pem:    pemKey,
			status: http.StatusOK,
			body: `[
				{"id":101,"target_type":"User","html_url":"https://github.com/settings/installations/101","account":{"login":"alice"}},
				{"id":202,"target_type":"Organization","html_url":"https://github.com/organizations/acme/settings/installations/202","account":{"login":"acme"}}
			]`,
			want: []githubapp.Installation{
				{ID: 101, AccountLogin: "alice", TargetType: "User", HTMLURL: "https://github.com/settings/installations/101"},
				{ID: 202, AccountLogin: "acme", TargetType: "Organization", HTMLURL: "https://github.com/organizations/acme/settings/installations/202"},
			},
		},
		{
			name:   "empty list",
			appID:  12,
			pem:    pemKey,
			status: http.StatusOK,
			body:   `[]`,
			want:   []githubapp.Installation{},
		},
		{
			name:    "invalid app credentials",
			appID:   0,
			pem:     pemKey,
			wantErr: "sign github app jwt",
		},
		{
			name:    "auth failure 401",
			appID:   12,
			pem:     pemKey,
			status:  http.StatusUnauthorized,
			body:    `{"message":"Bad credentials"}`,
			wantErr: "list app installations failed with status 401",
		},
		{
			name:    "invalid json",
			appID:   12,
			pem:     pemKey,
			status:  http.StatusOK,
			body:    `{bad`,
			wantErr: "decode app installations response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/app/installations", r.URL.Path)
				assert.Contains(t, r.Header.Get("Authorization"), "Bearer ")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			got, err := githubapp.DiscoverInstallations(t.Context(), githubapp.DiscoveryOptions{
				AppID:         tc.appID,
				PrivateKeyPEM: tc.pem,
				APIBaseURL:    srv.URL,
				HTTPClient:    srv.Client(),
			})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestListInstallationRepos(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name       string
		appID      int64
		installID  int64
		pem        string
		mintStatus int
		repoStatus int
		repoBody   string
		want       []githubapp.RepoSummary
		wantErr    string
	}{
		{
			name:       "success sorted",
			appID:      12,
			installID:  99,
			pem:        pemKey,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			repoBody: `{"total_count":2,"repositories":[
				{"full_name":"acme/z-repo","clone_url":"https://github.com/acme/z-repo.git","private":false,"default_branch":"main","created_at":"2026-01-15T12:30:00Z"},
				{"full_name":"acme/aerial-config","clone_url":"https://github.com/acme/aerial-config.git","private":true,"default_branch":"main","created_at":"2026-02-20T08:00:00Z"}
			]}`,
			want: []githubapp.RepoSummary{
				{FullName: "acme/aerial-config", CloneURL: "https://github.com/acme/aerial-config.git", Private: true, DefaultBranch: "main", CreatedAt: "2026-02-20T08:00:00Z"},
				{FullName: "acme/z-repo", CloneURL: "https://github.com/acme/z-repo.git", Private: false, DefaultBranch: "main", CreatedAt: "2026-01-15T12:30:00Z"},
			},
		},
		{
			name:    "invalid app config",
			appID:   0,
			wantErr: "init github app token source",
		},
		{
			name:       "mint auth failure",
			appID:      12,
			installID:  99,
			pem:        pemKey,
			mintStatus: http.StatusUnauthorized,
			wantErr:    "mint installation token",
		},
		{
			name:       "non-2xx repo response",
			appID:      12,
			installID:  99,
			pem:        pemKey,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusForbidden,
			repoBody:   `{"message":"Forbidden"}`,
			wantErr:    "list installation repositories failed with status 403",
		},
		{
			name:       "invalid repo json",
			appID:      12,
			installID:  99,
			pem:        pemKey,
			mintStatus: http.StatusCreated,
			repoStatus: http.StatusOK,
			repoBody:   `{bad`,
			wantErr:    "decode installation repositories response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
					w.WriteHeader(tc.mintStatus)
					if tc.mintStatus == http.StatusCreated {
						_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
					}
				case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
					assert.Equal(t, "100", r.URL.Query().Get("per_page"))
					assert.Equal(t, "Bearer ghs_test_token", r.Header.Get("Authorization"))
					w.WriteHeader(tc.repoStatus)
					_, _ = w.Write([]byte(tc.repoBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			got, err := githubapp.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{
				AppID:          tc.appID,
				InstallationID: tc.installID,
				PrivateKeyPEM:  tc.pem,
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
			})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestListInstallationRepos_PreferenceOrdering(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name     string
		repoBody string
		want     []githubapp.RepoSummary
	}{
		{
			name:     "single aerial config beats newer non-matching repos",
			repoBody: `{"repositories":[{"full_name":"acme/brand-new-app","created_at":"2026-06-01T12:00:00Z"},{"full_name":"acme/aerial-config","created_at":"2025-01-01T00:00:00Z"},{"full_name":"acme/older-app","created_at":"2024-01-01T00:00:00Z"}]}`,
			want: []githubapp.RepoSummary{
				{FullName: "acme/aerial-config", CreatedAt: "2025-01-01T00:00:00Z"},
				{FullName: "acme/brand-new-app", CreatedAt: "2026-06-01T12:00:00Z"},
				{FullName: "acme/older-app", CreatedAt: "2024-01-01T00:00:00Z"},
			},
		},
		{
			name:     "multiple aerial config matches mixed case and middle segment newest first",
			repoBody: `{"repositories":[{"full_name":"acme/aerial-config","created_at":"2026-01-01T00:00:00Z"},{"full_name":"acme/Aerial-Mac-Config","created_at":"2026-03-15T10:30:00.123456Z"},{"full_name":"aerialconfig","created_at":"2026-02-01T00:00:00Z"},{"full_name":"acme/not-aerial-config","created_at":"2026-05-01T00:00:00Z"}]}`,
			want: []githubapp.RepoSummary{
				{FullName: "acme/Aerial-Mac-Config", CreatedAt: "2026-03-15T10:30:00.123456Z"},
				{FullName: "aerialconfig", CreatedAt: "2026-02-01T00:00:00Z"},
				{FullName: "acme/aerial-config", CreatedAt: "2026-01-01T00:00:00Z"},
				{FullName: "acme/not-aerial-config", CreatedAt: "2026-05-01T00:00:00Z"},
			},
		},
		{
			name:     "no aerial config matches ordered newest first",
			repoBody: `{"repositories":[{"full_name":"acme/alpha","created_at":"2025-01-01T00:00:00Z"},{"full_name":"acme/charlie","created_at":"2026-04-01T00:00:00Z"},{"full_name":"acme/bravo","created_at":"2026-02-01T00:00:00Z"}]}`,
			want: []githubapp.RepoSummary{
				{FullName: "acme/charlie", CreatedAt: "2026-04-01T00:00:00Z"},
				{FullName: "acme/bravo", CreatedAt: "2026-02-01T00:00:00Z"},
				{FullName: "acme/alpha", CreatedAt: "2025-01-01T00:00:00Z"},
			},
		},
		{
			name:     "missing and invalid timestamps sort after valid and tie-break by full name",
			repoBody: `{"repositories":[{"full_name":"acme/zeta","created_at":""},{"full_name":"acme/alpha","created_at":"not-a-timestamp"},{"full_name":"acme/beta","created_at":"2026-01-01T00:00:00Z"},{"full_name":"acme/aardvark","created_at":"2026-01-01T00:00:00Z"}]}`,
			want: []githubapp.RepoSummary{
				{FullName: "acme/aardvark", CreatedAt: "2026-01-01T00:00:00Z"},
				{FullName: "acme/beta", CreatedAt: "2026-01-01T00:00:00Z"},
				{FullName: "acme/alpha", CreatedAt: "not-a-timestamp"},
				{FullName: "acme/zeta", CreatedAt: ""},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
				case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.repoBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			got, err := githubapp.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{
				AppID:          12,
				InstallationID: 99,
				PrivateKeyPEM:  pemKey,
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestDiscoverInstallations_TransportErrorAndNilClient(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedSrv.Close()

	_, err := githubapp.DiscoverInstallations(t.Context(), githubapp.DiscoveryOptions{
		AppID:         12,
		PrivateKeyPEM: pemKey,
		APIBaseURL:    closedSrv.URL,
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "/app/installations")
}

func TestListInstallationRepos_TransportErrorAndNilRepos(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	got, err := githubapp.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  pemKey,
		APIBaseURL:     srv.URL,
	})
	require.NoError(t, err)
	assert.Equal(t, []githubapp.RepoSummary{}, got)

	eofSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
			return
		}
		closeConn(w)
	}))
	t.Cleanup(eofSrv.Close)

	_, err = githubapp.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  pemKey,
		APIBaseURL:     eofSrv.URL,
		HTTPClient:     eofSrv.Client(),
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "/installation/repositories")
}

func TestDiscoverInstallations_Pagination(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/app/installations", r.URL.Path)
		if r.URL.Query().Get("page") == "2" {
			_, _ = w.Write([]byte(`[{"id":202,"target_type":"Organization","html_url":"https://github.com/organizations/acme/settings/installations/202","account":{"login":"acme"}}]`))
			return
		}
		w.Header().Set("Link", `<`+srv.URL+`/app/installations?per_page=100&page=2>; rel="next", <`+srv.URL+`/app/installations?per_page=100&page=2>; rel="last"`)
		_, _ = w.Write([]byte(`[{"id":101,"target_type":"User","html_url":"https://github.com/settings/installations/101","account":{"login":"alice"}}]`))
	}))
	t.Cleanup(srv.Close)

	got, err := githubapp.DiscoverInstallations(t.Context(), githubapp.DiscoveryOptions{
		AppID:         12,
		PrivateKeyPEM: pemKey,
		APIBaseURL:    srv.URL,
		HTTPClient:    srv.Client(),
	})
	require.NoError(t, err)
	assert.Equal(t, []githubapp.Installation{
		{ID: 101, AccountLogin: "alice", TargetType: "User", HTMLURL: "https://github.com/settings/installations/101"},
		{ID: 202, AccountLogin: "acme", TargetType: "Organization", HTMLURL: "https://github.com/organizations/acme/settings/installations/202"},
	}, got)
}

func TestListInstallationRepos_Pagination(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.Write([]byte(`{"repositories":[{"full_name":"acme/aerial-config","clone_url":"https://github.com/acme/aerial-config.git","private":true,"default_branch":"main"}]}`))
				return
			}
			w.Header().Set("Link", `<`+srv.URL+`/installation/repositories?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`{"repositories":[{"full_name":"acme/z-repo","clone_url":"https://github.com/acme/z-repo.git","private":false,"default_branch":"main"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	got, err := githubapp.ListInstallationRepos(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  pemKey,
		APIBaseURL:     srv.URL,
		HTTPClient:     srv.Client(),
	})
	require.NoError(t, err)
	assert.Equal(t, []githubapp.RepoSummary{
		{FullName: "acme/aerial-config", CloneURL: "https://github.com/acme/aerial-config.git", Private: true, DefaultBranch: "main"},
		{FullName: "acme/z-repo", CloneURL: "https://github.com/acme/z-repo.git", Private: false, DefaultBranch: "main"},
	}, got)
}

func TestCreateConfigPR_DirectCommitSuccess(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	treeEntries := map[string]string{}
	patchedSHA := ""
	prCreated := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/commits/base-sha-123":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"tree":{"sha":"base-tree-123"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/trees":
			var body struct {
				BaseTree string `json:"base_tree"`
				Tree     []struct {
					Path    string `json:"path"`
					Content string `json:"content"`
				} `json:"tree"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "base-tree-123", body.BaseTree)
			mu.Lock()
			for _, e := range body.Tree {
				treeEntries[e.Path] = e.Content
			}
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sha":"new-tree-456"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/commits":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"sha":"new-commit-789"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/aerial-config/git/refs/heads/main":
			var body struct {
				SHA string `json:"sha"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			mu.Lock()
			patchedSHA = body.SHA
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ref":"refs/heads/main"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/pulls":
			mu.Lock()
			prCreated = true
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	res, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
		AppID:          12,
		InstallationID: 99,
		PrivateKeyPEM:  generateTestPEM(t),
		Owner:          "acme",
		Repo:           "aerial-config",
		Branch:         "setup/bootstrap",
		Title:          "feat: bootstrap config",
		DirectCommit:   true,
		Files: map[string]string{
			"config.yaml":                "timezone: UTC\n",
			"k8s/cluster-overrides.yaml": "kind: Kustomization\n",
		},
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	})
	require.NoError(t, err)
	assert.True(t, res.DirectCommit)
	assert.Equal(t, "main", res.Branch)
	assert.Empty(t, res.HTMLURL)
	assert.Equal(t, 0, res.Number)
	assert.Equal(t, "new-commit-789", patchedSHA)
	assert.False(t, prCreated)
	assert.Equal(t, map[string]string{
		"config.yaml":                "timezone: UTC\n",
		"k8s/cluster-overrides.yaml": "kind: Kustomization\n",
	}, treeEntries)
}

func TestCreateConfigPR_DirectCommitFallsBackToPR(t *testing.T) {
	t.Parallel()

	for _, rejectStatus := range []int{http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(rejectStatus), func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case http.MethodPost + " /app/installations/99/access_tokens":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
				case http.MethodGet + " /repos/acme/aerial-config/git/ref/heads/main":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
				case http.MethodGet + " /repos/acme/aerial-config/git/commits/base-sha-123":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"tree":{"sha":"base-tree-123"}}`))
				case http.MethodPost + " /repos/acme/aerial-config/git/trees":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"sha":"new-tree-456"}`))
				case http.MethodPost + " /repos/acme/aerial-config/git/commits":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"sha":"new-commit-789"}`))
				case http.MethodPatch + " /repos/acme/aerial-config/git/refs/heads/main":
					w.WriteHeader(rejectStatus)
					_, _ = w.Write([]byte(`{"message":"branch protection"}`))
				case http.MethodPost + " /repos/acme/aerial-config/git/refs":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"ref":"refs/heads/setup/bootstrap"}`))
				case http.MethodGet + " /repos/acme/aerial-config/contents/config.yaml":
					w.WriteHeader(http.StatusNotFound)
				case http.MethodPut + " /repos/acme/aerial-config/contents/config.yaml":
					var body struct {
						Branch string `json:"branch"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					assert.Equal(t, "setup/bootstrap", body.Branch)
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"content":{"sha":"file-sha"}}`))
				case http.MethodPost + " /repos/acme/aerial-config/pulls":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"number":42,"html_url":"https://github.com/acme/aerial-config/pull/42"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			res, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
				AppID:          12,
				InstallationID: 99,
				PrivateKeyPEM:  generateTestPEM(t),
				Owner:          "acme",
				Repo:           "aerial-config",
				Branch:         "setup/bootstrap",
				Title:          "feat: bootstrap config",
				DirectCommit:   true,
				Files:          map[string]string{"config.yaml": "timezone: UTC\n"},
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
			})
			require.NoError(t, err)
			assert.False(t, res.DirectCommit)
			assert.Equal(t, 42, res.Number)
			assert.Equal(t, "https://github.com/acme/aerial-config/pull/42", res.HTMLURL)
			assert.Equal(t, "setup/bootstrap", res.Branch)
		})
	}
}

func TestCreateConfigPR_DirectCommitErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		failPath   string
		failStatus int
		failBody   string
		wantErr    string
	}{
		{
			name:       "get base commit 500",
			failPath:   "/repos/acme/aerial-config/git/commits/base-sha-123",
			failStatus: http.StatusInternalServerError,
			wantErr:    "get base commit failed with status 500",
		},
		{
			name:       "invalid base commit response",
			failPath:   "/repos/acme/aerial-config/git/commits/base-sha-123",
			failStatus: http.StatusOK,
			failBody:   `{"tree":{}}`,
			wantErr:    "invalid git commit response",
		},
		{
			name:       "create tree 500",
			failPath:   "/repos/acme/aerial-config/git/trees",
			failStatus: http.StatusInternalServerError,
			wantErr:    "create git tree failed with status 500",
		},
		{
			name:       "invalid created tree response",
			failPath:   "/repos/acme/aerial-config/git/trees",
			failStatus: http.StatusCreated,
			failBody:   `{}`,
			wantErr:    "invalid created git tree response",
		},
		{
			name:       "create commit 500",
			failPath:   "/repos/acme/aerial-config/git/commits",
			failStatus: http.StatusInternalServerError,
			wantErr:    "create git commit failed with status 500",
		},
		{
			name:       "update base ref 500",
			failPath:   "/repos/acme/aerial-config/git/refs/heads/main",
			failStatus: http.StatusInternalServerError,
			wantErr:    "update base branch ref failed with status 500",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.failPath {
					w.WriteHeader(tc.failStatus)
					if tc.failBody != "" {
						_, _ = w.Write([]byte(tc.failBody))
					}
					return
				}
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/app/installations/99/access_tokens":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"token":"ghs_test_token","expires_at":"2099-01-01T00:00:00Z"}`))
				case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/ref/heads/main":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"object":{"sha":"base-sha-123"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/aerial-config/git/commits/base-sha-123":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"tree":{"sha":"base-tree-123"}}`))
				case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/trees":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"sha":"new-tree-456"}`))
				case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/aerial-config/git/commits":
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"sha":"new-commit-789"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			_, err := githubapp.CreateConfigPR(t.Context(), githubapp.ConfigPROptions{
				AppID:          12,
				InstallationID: 99,
				PrivateKeyPEM:  generateTestPEM(t),
				Owner:          "acme",
				Repo:           "aerial-config",
				Branch:         "setup/bootstrap",
				Title:          "feat: bootstrap config",
				DirectCommit:   true,
				Files:          map[string]string{"config.yaml": "timezone: UTC\n"},
				APIBaseURL:     srv.URL,
				HTTPClient:     srv.Client(),
			})
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestAppSettingsURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		info githubapp.AppInfo
		want string
	}{
		{
			name: "personal user app",
			info: githubapp.AppInfo{Slug: "aerial-setup", OwnerLogin: "alice", OwnerType: "User"},
			want: "https://github.com/settings/apps/aerial-setup",
		},
		{
			name: "organization app",
			info: githubapp.AppInfo{Slug: "aerial-setup", OwnerLogin: "acme-org", OwnerType: "Organization"},
			want: "https://github.com/organizations/acme-org/settings/apps/aerial-setup",
		},
		{
			name: "empty slug",
			info: githubapp.AppInfo{OwnerLogin: "acme-org", OwnerType: "Organization"},
			want: "",
		},
		{
			name: "org with empty owner falls back to personal url",
			info: githubapp.AppInfo{Slug: "aerial-setup", OwnerType: "Organization"},
			want: "https://github.com/settings/apps/aerial-setup",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, githubapp.AppSettingsURL(tc.info))
		})
	}
}

func newAppJWTTestServer(t *testing.T, wantPath string, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, wantPath, r.URL.Path)
		assert.Contains(t, r.Header.Get("Authorization"), "Bearer ")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func assertResult[T any](t *testing.T, got, want T, err error, wantErr string) {
	t.Helper()
	if wantErr != "" {
		require.Error(t, err)
		assert.ErrorContains(t, err, wantErr)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestGetAppInfo(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name    string
		appID   int64
		status  int
		body    string
		want    githubapp.AppInfo
		wantErr string
	}{
		{
			name:   "success",
			appID:  12,
			status: http.StatusOK,
			body:   `{"slug":"aerial-bot","html_url":"https://github.com/apps/aerial-bot","owner":{"login":"acme","type":"Organization"},"events":["push","pull_request","pull_request_review","check_run","workflow_run"]}`,
			want: githubapp.AppInfo{
				Slug:       "aerial-bot",
				HTMLURL:    "https://github.com/apps/aerial-bot",
				OwnerLogin: "acme",
				OwnerType:  "Organization",
				Events:     []string{"push", "pull_request", "pull_request_review", "check_run", "workflow_run"},
			},
		},
		{
			name:    "invalid app id",
			appID:   0,
			wantErr: "sign github app jwt",
		},
		{
			name:    "upstream error",
			appID:   12,
			status:  http.StatusUnauthorized,
			body:    `{"message":"Bad credentials"}`,
			wantErr: "get app info failed with status 401",
		},
		{
			name:    "invalid json",
			appID:   12,
			status:  http.StatusOK,
			body:    `{bad`,
			wantErr: "decode app info response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newAppJWTTestServer(t, "/app", tc.status, tc.body)
			got, err := githubapp.GetAppInfo(t.Context(), srv.Client(), srv.URL, tc.appID, pemKey)
			assertResult(t, got, tc.want, err, tc.wantErr)
		})
	}
}

func TestGetWebhookConfig(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name    string
		appID   int64
		status  int
		body    string
		want    githubapp.WebhookConfig
		wantErr string
	}{
		{
			name:   "success",
			appID:  12,
			status: http.StatusOK,
			body:   `{"url":"https://aerial.tail1234.ts.net/webhooks/github","content_type":"json","insecure_ssl":"0"}`,
			want: githubapp.WebhookConfig{
				URL:         "https://aerial.tail1234.ts.net/webhooks/github",
				ContentType: "json",
				InsecureSSL: "0",
			},
		},
		{
			name:    "invalid app id",
			appID:   0,
			wantErr: "sign github app jwt",
		},
		{
			name:    "upstream error",
			appID:   12,
			status:  http.StatusForbidden,
			body:    `{"message":"Forbidden"}`,
			wantErr: "get webhook config failed with status 403",
		},
		{
			name:    "invalid json",
			appID:   12,
			status:  http.StatusOK,
			body:    `{bad`,
			wantErr: "decode webhook config response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newAppJWTTestServer(t, "/app/hook/config", tc.status, tc.body)
			got, err := githubapp.GetWebhookConfig(t.Context(), srv.Client(), srv.URL, tc.appID, pemKey)
			assertResult(t, got, tc.want, err, tc.wantErr)
		})
	}
}

func TestUpdateWebhookConfig(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)

	tests := []struct {
		name       string
		appID      int64
		webhookURL string
		secret     string
		status     int
		wantErr    string
	}{
		{
			name:       "success",
			appID:      12,
			webhookURL: "https://aerial.tail1234.ts.net/webhooks/github",
			secret:     "deadbeefsecret",
			status:     http.StatusOK,
		},
		{
			name:       "invalid webhook url",
			appID:      12,
			webhookURL: "not-a-url",
			secret:     "deadbeefsecret",
			wantErr:    "webhook_url must be a valid http or https URL",
		},
		{
			name:       "invalid app id",
			appID:      0,
			webhookURL: "https://aerial.tail1234.ts.net/webhooks/github",
			secret:     "deadbeefsecret",
			wantErr:    "sign github app jwt",
		},
		{
			name:       "upstream 422",
			appID:      12,
			webhookURL: "https://aerial.tail1234.ts.net/webhooks/github",
			secret:     "deadbeefsecret",
			status:     http.StatusUnprocessableEntity,
			wantErr:    "update webhook config failed with status 422",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotBody map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPatch, r.Method)
				assert.Equal(t, "/app/hook/config", r.URL.Path)
				assert.Contains(t, r.Header.Get("Authorization"), "Bearer ")
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
				w.WriteHeader(tc.status)
			}))
			t.Cleanup(srv.Close)

			err := githubapp.UpdateWebhookConfig(t.Context(), srv.Client(), srv.URL, tc.appID, pemKey, tc.webhookURL, tc.secret)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, map[string]string{
				"url":          tc.webhookURL,
				"content_type": "json",
				"insecure_ssl": "0",
				"secret":       tc.secret,
			}, gotBody)
		})
	}
}

func TestWebhookAPIs_TransportErrors(t *testing.T) {
	t.Parallel()

	pemKey := generateTestPEM(t)
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedSrv.Close()

	_, err := githubapp.GetAppInfo(t.Context(), nil, closedSrv.URL, 12, pemKey)
	require.ErrorContains(t, err, "github api GET /app")

	_, err = githubapp.GetWebhookConfig(t.Context(), closedSrv.Client(), closedSrv.URL, 12, pemKey)
	require.ErrorContains(t, err, "github api GET /app/hook/config")

	err = githubapp.UpdateWebhookConfig(t.Context(), closedSrv.Client(), closedSrv.URL, 12, pemKey, "https://a.tail1.ts.net/webhooks/github", "sec")
	require.ErrorContains(t, err, "github api PATCH /app/hook/config")
}
