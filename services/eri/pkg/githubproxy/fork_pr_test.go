package githubproxy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

func gzipBytes(t *testing.T, data string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write([]byte(data))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestValidateGitHubSlug(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple org", input: "upstream-org", want: "upstream-org"},
		{name: "repo with dot and underscore", input: "target_repo.go", want: "target_repo.go"},
		{name: "trimmed", input: "  fork-owner  ", want: "fork-owner"},
		{name: "empty", input: "", wantErr: true},
		{name: "whitespace only", input: "   ", wantErr: true},
		{name: "single dot", input: ".", wantErr: true},
		{name: "double dot", input: "..", wantErr: true},
		{name: "contains slash", input: "org/repo", wantErr: true},
		{name: "contains space", input: "org repo", wantErr: true},
		{name: "contains colon", input: "org:repo", wantErr: true},
		{name: "contains query char", input: "org?foo=1", wantErr: true},
		{name: "contains control char", input: "org\nname", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := validateGitHubSlug("owner", tc.input)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateBranchName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       string
		rejectColon bool
		want        string
		wantErr     bool
	}{
		{name: "slash branch", input: "feat/fix-bug", rejectColon: true, want: "feat/fix-bug"},
		{name: "trimmed main", input: "  main  ", rejectColon: false, want: "main"},
		{name: "empty", input: "", rejectColon: true, wantErr: true},
		{name: "whitespace only", input: "   ", rejectColon: true, wantErr: true},
		{name: "double dot", input: "feat/a..b", rejectColon: true, wantErr: true},
		{name: "internal space", input: "feat/a b", rejectColon: true, wantErr: true},
		{name: "control char", input: "feat/\x00bad", rejectColon: true, wantErr: true},
		{name: "colon rejected in head", input: "other-org:feat", rejectColon: true, wantErr: true},
		{name: "colon allowed when flag false", input: "release:1", rejectColon: false, want: "release:1"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := validateBranchName("branch", tc.input, tc.rejectColon)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

type forkValidationCase struct {
	name       string
	cfg        *config.Config
	method     string
	body       string
	encoding   string
	wantStatus int
	wantSubstr string
}

func runForkValidationCases(t *testing.T, path string, makeHandler func(*config.Config) http.HandlerFunc, tests []forkValidationCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, path, strings.NewReader(tc.body))
			if tc.encoding != "" {
				req.Header.Set("Content-Encoding", tc.encoding)
			}
			rec := httptest.NewRecorder()
			makeHandler(tc.cfg).ServeHTTP(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantSubstr)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		})
	}
}

func TestForkHandler_ValidationAndGuards(t *testing.T) {
	t.Parallel()

	tests := []forkValidationCase{
		{
			name: "get rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodGet,
			wantStatus: http.StatusMethodNotAllowed, wantSubstr: "method not allowed",
		},
		{
			name: "malformed json", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{bad`, wantStatus: http.StatusBadRequest, wantSubstr: "invalid JSON",
		},
		{
			name: "json array rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `[{"owner":"upstream-org","repo":"target-repo"}]`, wantStatus: http.StatusBadRequest,
		},
		{
			name: "duplicate case-variant key rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{"owner":"upstream-org","Owner":"other","repo":"target-repo"}`, wantStatus: http.StatusBadRequest,
		},
		{
			name: "trailing token rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{"owner":"upstream-org","repo":"target-repo"}{}`, wantStatus: http.StatusBadRequest,
		},
		{
			name: "invalid gzip body", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `not-gzip`, encoding: "gzip", wantStatus: http.StatusBadRequest,
		},
		{
			name: "invalid owner slash", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{"owner":"upstream/evil","repo":"target-repo"}`, wantStatus: http.StatusBadRequest, wantSubstr: "invalid owner",
		},
		{
			name: "invalid repo dotdot", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{"owner":"upstream-org","repo":".."}`, wantStatus: http.StatusBadRequest, wantSubstr: "invalid repo",
		},
		{
			name: "missing pat returns 503", cfg: cfgWithPAT(""), method: http.MethodPost,
			body: `{"owner":"upstream-org","repo":"target-repo"}`, wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
		{
			name: "nil config returns 503", cfg: nil, method: http.MethodPost,
			body: `{"owner":"upstream-org","repo":"target-repo"}`, wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
	}

	runForkValidationCases(t, ForkPath, ForkHandler, tests)
}

func TestForkPRHandler_ValidationAndGuards(t *testing.T) {
	t.Parallel()

	tests := []forkValidationCase{
		{
			name: "get rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodGet,
			wantStatus: http.StatusMethodNotAllowed, wantSubstr: "method not allowed",
		},
		{
			name: "malformed json", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `{bad`, wantStatus: http.StatusBadRequest, wantSubstr: "invalid JSON",
		},
		{
			name: "invalid gzip body", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body: `not-gzip`, encoding: "gzip", wantStatus: http.StatusBadRequest,
		},
		{
			name: "invalid owner", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"../org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix"}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "invalid owner",
		},
		{
			name: "invalid repo", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"a/b","head_branch":"fix","base":"main","title":"Fix"}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "invalid repo",
		},
		{
			name: "head branch with colon rejected", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"other-org:fix","base":"main","title":"Fix"}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "must not contain ':'",
		},
		{
			name: "head branch empty", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"  ","base":"main","title":"Fix"}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "head_branch is required",
		},
		{
			name: "base branch dotdot", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main..dev","title":"Fix"}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "invalid base",
		},
		{
			name: "missing title", cfg: cfgWithPAT("pat-1"), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"   "}`,
			wantStatus: http.StatusBadRequest, wantSubstr: "title is required",
		},
		{
			name: "missing pat returns 503", cfg: cfgWithPAT(""), method: http.MethodPost,
			body:       `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix"}`,
			wantStatus: http.StatusServiceUnavailable, wantSubstr: "GitHub PAT not configured",
		},
	}

	runForkValidationCases(t, ForkPRPath, ForkPRHandler, tests)
}

func TestForkPRHandler_SecretScanBlocksBeforeUpstream(t *testing.T) {
	sanitizer.ResetSensitiveTokensForTest()
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)
	const registeredSecret = "super-secret-fork-pr-token-xyz"
	sanitizer.RegisterSensitiveTokens(registeredSecret)

	// Build a fake GitHub classic PAT pattern dynamically so no literal triggers static scanners.
	regexSecret := "ghp_" + strings.Repeat("aB12", 9)

	var mu sync.Mutex
	var upstreamCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		upstreamCalls++
		mu.Unlock()
		http.Error(w, "unexpected upstream call", http.StatusInternalServerError)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("GITHUB_API_URL", upstream.URL)

	tests := []struct {
		name string
		body string
		gz   bool
	}{
		{
			name: "registered secret in title",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"leak ` + registeredSecret + `","body":"ok"}`,
		},
		{
			name: "registered secret in body",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"token=` + registeredSecret + `"}`,
		},
		{
			name: "registered secret in head_branch",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"` + registeredSecret + `","base":"main","title":"Fix","body":"ok"}`,
		},
		{
			name: "registered secret in gzip body",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"` + registeredSecret + `"}`,
			gz:   true,
		},
		{
			name: "json-escaped registered secret in body",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"\u0073uper-secret-fork-pr-token-xyz"}`,
		},
		{
			name: "raw malformed json containing secret",
			body: `{"broken": "` + registeredSecret,
		},
		{
			name: "regex secret in body",
			body: `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"` + regexSecret + `"}`,
		},
	}

	cfg := cfgWithPAT("pat-fork-pr-test")
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var payload io.Reader = strings.NewReader(tc.body)
			if tc.gz {
				payload = bytes.NewReader(gzipBytes(t, tc.body))
			}
			req := httptest.NewRequest(http.MethodPost, ForkPRPath, payload)
			if tc.gz {
				req.Header.Set("Content-Encoding", "gzip")
			}
			rec := httptest.NewRecorder()
			ForkPRHandler(cfg).ServeHTTP(rec, req)

			require.Equal(t, http.StatusForbidden, rec.Code, "body: %s", rec.Body.String())
			assert.NotContains(t, rec.Body.String(), registeredSecret)
			assert.NotContains(t, rec.Body.String(), regexSecret)
			assert.Contains(t, rec.Body.String(), "secret scan blocked request")
		})
	}

	mu.Lock()
	defer mu.Unlock()
	assert.Zero(t, upstreamCalls, "secret-blocked requests must never hit upstream GitHub")
}

func TestForkHandler_ExistingFork(t *testing.T) {
	var authHeaders []string
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/upstream-org/target-repo":
			_, _ = io.WriteString(w, `{"private":false}`)
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/fork-owner/target-repo":
			_, _ = io.WriteString(w, `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":true,"parent":{"full_name":"upstream-org/target-repo"}}`)
		default:
			http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("GITHUB_API_URL", upstream.URL)

	req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
	rec := httptest.NewRecorder()
	ForkHandler(cfgWithPAT("pat-fork-test")).ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	assert.JSONEq(t, `{"status":"exists","fork_owner":"fork-owner","repo":"target-repo","html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo"}`, rec.Body.String())

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"token pat-fork-test", "token pat-fork-test", "token pat-fork-test"}, authHeaders)
}

func TestForkHandler_ExistingRepoValidation(t *testing.T) {
	tests := []struct {
		name         string
		existingBody string
		wantStatus   int
		wantSubstr   string
	}{
		{
			name:         "matches parent case-insensitively",
			existingBody: `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":true,"parent":{"full_name":"Upstream-Org/Target-Repo"}}`,
			wantStatus:   http.StatusOK,
			wantSubstr:   `"status":"exists"`,
		},
		{
			name:         "matches source case-insensitively",
			existingBody: `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":true,"parent":{"full_name":"mid-org/target-repo"},"source":{"full_name":"UPSTREAM-ORG/target-repo"}}`,
			wantStatus:   http.StatusOK,
			wantSubstr:   `"status":"exists"`,
		},
		{
			name:         "unrelated non-fork repo returns 409",
			existingBody: `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":false}`,
			wantStatus:   http.StatusConflict,
			wantSubstr:   "is not a fork of upstream-org/target-repo",
		},
		{
			name:         "fork of different upstream returns 409",
			existingBody: `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":true,"parent":{"full_name":"other-org/target-repo"},"source":{"full_name":"other-org/target-repo"}}`,
			wantStatus:   http.StatusConflict,
			wantSubstr:   "is not a fork of upstream-org/target-repo",
		},
		{
			name:         "fork missing parent and source returns 409",
			existingBody: `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo","fork":true}`,
			wantStatus:   http.StatusConflict,
			wantSubstr:   "is not a fork of upstream-org/target-repo",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/repos/upstream-org/target-repo":
					_, _ = io.WriteString(w, `{"private":false}`)
				case "/user":
					_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
				case "/repos/fork-owner/target-repo":
					_, _ = io.WriteString(w, tc.existingBody)
				default:
					http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
				}
			}))
			t.Cleanup(upstream.Close)
			t.Setenv("GITHUB_API_URL", upstream.URL)

			req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
			rec := httptest.NewRecorder()
			ForkHandler(cfgWithPAT("pat-fork-check")).ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantSubstr)
		})
	}
}

func TestForkHandler_CreatesForkOn404(t *testing.T) {
	tests := []struct {
		name           string
		forkPostStatus int
		forkPostBody   string
		wantStatus     int
		wantBodyJSON   string
		wantSubstr     string
	}{
		{
			name:           "created 202",
			forkPostStatus: http.StatusAccepted,
			forkPostBody:   `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo"}`,
			wantStatus:     http.StatusAccepted,
			wantBodyJSON:   `{"status":"created","fork_owner":"fork-owner","repo":"target-repo","html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo"}`,
		},
		{
			name:           "created 200",
			forkPostStatus: http.StatusOK,
			forkPostBody:   `{"html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo"}`,
			wantStatus:     http.StatusOK,
			wantBodyJSON:   `{"status":"created","fork_owner":"fork-owner","repo":"target-repo","html_url":"https://github.com/fork-owner/target-repo","full_name":"fork-owner/target-repo"}`,
		},
		{
			name:           "upstream error propagated",
			forkPostStatus: http.StatusUnprocessableEntity,
			forkPostBody:   `{"message":"fork disabled"}`,
			wantStatus:     http.StatusUnprocessableEntity,
			wantBodyJSON:   `{"message":"fork disabled"}`,
		},
		{
			name:           "bad json on 202 returns 502",
			forkPostStatus: http.StatusAccepted,
			forkPostBody:   `{invalid`,
			wantStatus:     http.StatusBadGateway,
			wantSubstr:     "failed to decode fork response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotForkBody string
			var gotForkAuth string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/upstream-org/target-repo":
					_, _ = io.WriteString(w, `{"private":false}`)
				case r.Method == http.MethodGet && r.URL.Path == "/user":
					_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork-owner/target-repo":
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"message":"Not Found"}`)
				case r.Method == http.MethodPost && r.URL.Path == "/repos/upstream-org/target-repo/forks":
					body, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					gotForkBody = string(body)
					gotForkAuth = r.Header.Get("Authorization")
					w.WriteHeader(tc.forkPostStatus)
					_, _ = io.WriteString(w, tc.forkPostBody)
				default:
					http.Error(w, "unexpected request", http.StatusInternalServerError)
				}
			}))
			t.Cleanup(upstream.Close)
			t.Setenv("GITHUB_API_URL", upstream.URL)

			req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
			rec := httptest.NewRecorder()
			ForkHandler(cfgWithPAT("pat-create-test")).ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
			assert.JSONEq(t, `{"default_branch_only":false}`, gotForkBody)
			assert.Equal(t, "token pat-create-test", gotForkAuth)
			if tc.wantBodyJSON != "" {
				assert.JSONEq(t, tc.wantBodyJSON, rec.Body.String())
			}
			if tc.wantSubstr != "" {
				assert.Contains(t, rec.Body.String(), tc.wantSubstr)
			}
		})
	}
}

func TestForkHandler_PublicAndUserGuards(t *testing.T) {
	tests := []struct {
		name       string
		repoStatus int
		repoBody   string
		userStatus int
		userBody   string
		forkStatus int
		wantStatus int
		wantSubstr string
	}{
		{
			name:       "private repo blocked 403",
			repoStatus: http.StatusOK, repoBody: `{"private":true}`,
			wantStatus: http.StatusForbidden, wantSubstr: "only permit public upstream repositories",
		},
		{
			name:       "missing private field blocked fail-closed 403",
			repoStatus: http.StatusOK, repoBody: `{}`,
			wantStatus: http.StatusForbidden, wantSubstr: "only permit public upstream repositories",
		},
		{
			name:       "upstream repo 404 propagated",
			repoStatus: http.StatusNotFound, repoBody: `{"message":"Not Found"}`,
			wantStatus: http.StatusNotFound, wantSubstr: "GitHub API returned 404",
		},
		{
			name:       "user endpoint 401 propagated",
			repoStatus: http.StatusOK, repoBody: `{"private":false}`,
			userStatus: http.StatusUnauthorized, userBody: `{"message":"Bad credentials"}`,
			wantStatus: http.StatusUnauthorized, wantSubstr: "GitHub API returned 401",
		},
		{
			name:       "empty user login returns 502",
			repoStatus: http.StatusOK, repoBody: `{"private":false}`,
			userStatus: http.StatusOK, userBody: `{"login":""}`,
			wantStatus: http.StatusBadGateway, wantSubstr: "empty or invalid",
		},
		{
			name:       "invalid user login returns 502",
			repoStatus: http.StatusOK, repoBody: `{"private":false}`,
			userStatus: http.StatusOK, userBody: `{"login":"bad/login"}`,
			wantStatus: http.StatusBadGateway, wantSubstr: "empty or invalid",
		},
		{
			name:       "fork existence check 500 propagated",
			repoStatus: http.StatusOK, repoBody: `{"private":false}`,
			userStatus: http.StatusOK, userBody: `{"login":"fork-owner"}`,
			forkStatus: http.StatusInternalServerError,
			wantStatus: http.StatusInternalServerError, wantSubstr: "GitHub API returned 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/repos/upstream-org/target-repo":
					w.WriteHeader(tc.repoStatus)
					_, _ = io.WriteString(w, tc.repoBody)
				case "/user":
					w.WriteHeader(tc.userStatus)
					_, _ = io.WriteString(w, tc.userBody)
				case "/repos/fork-owner/target-repo":
					w.WriteHeader(tc.forkStatus)
					_, _ = io.WriteString(w, `{"message":"boom"}`)
				default:
					http.Error(w, "unexpected request", http.StatusInternalServerError)
				}
			}))
			t.Cleanup(upstream.Close)
			t.Setenv("GITHUB_API_URL", upstream.URL)

			req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
			rec := httptest.NewRecorder()
			ForkHandler(cfgWithPAT("pat-guard-test")).ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantSubstr)
		})
	}
}

func TestForkHandler_IgnoresVisibilityCache(t *testing.T) {
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = io.WriteString(w, `{"private":false}`)
			return
		}
		_, _ = io.WriteString(w, `{"private":true}`)
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("GITHUB_API_URL", upstream.URL)

	// Populate the shared visibility cache with public=true.
	assert.True(t, repoVisibility.isPublic(t.Context(), upstream.URL, "upstream-org", "flipped-repo", "pat-cache"))
	assert.Equal(t, 1, calls)

	// ForkHandler must perform a live GET and reject the now-private repo with 403.
	req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"flipped-repo"}`))
	rec := httptest.NewRecorder()
	ForkHandler(cfgWithPAT("pat-cache")).ServeHTTP(rec, req)

	assert.Equal(t, 2, calls)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestForkPRHandler_LocksHeadAndStreamsResponse(t *testing.T) {
	var gotPRPayload map[string]string
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/upstream-org/target-repo":
			_, _ = io.WriteString(w, `{"private":false}`)
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/upstream-org/target-repo/pulls":
			gotAuth = r.Header.Get("Authorization")
			require.NoError(t, json.NewDecoder(r.Body).Decode(&gotPRPayload))
			w.Header().Set("X-Github-Request-Id", "req-123")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"number":42,"html_url":"https://github.com/upstream-org/target-repo/pull/42"}`)
		default:
			http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusInternalServerError)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("GITHUB_API_URL", upstream.URL)

	reqBody := `{"owner":"upstream-org","repo":"target-repo","head_branch":"feat/my-fix","base":"main","title":"  Fix widget bug  ","body":"Details here"}`
	req := httptest.NewRequest(http.MethodPost, ForkPRPath, strings.NewReader(reqBody))
	rec := httptest.NewRecorder()
	ForkPRHandler(cfgWithPAT("pat-pr-test")).ServeHTTP(rec, req)

	require.Equal(t, http.StatusCreated, rec.Code, "body: %s", rec.Body.String())
	assert.Equal(t, "req-123", rec.Header().Get("X-Github-Request-Id"))
	assert.JSONEq(t, `{"number":42,"html_url":"https://github.com/upstream-org/target-repo/pull/42"}`, rec.Body.String())
	assert.Equal(t, "token pat-pr-test", gotAuth)
	assert.Equal(t, map[string]string{
		"title": "Fix widget bug",
		"head":  "fork-owner:feat/my-fix",
		"base":  "main",
		"body":  "Details here",
	}, gotPRPayload)
}

func TestForkPRHandler_PrivateAndUpstreamErrors(t *testing.T) {
	tests := []struct {
		name       string
		repoBody   string
		prStatus   int
		prBody     string
		wantStatus int
		wantSubstr string
	}{
		{
			name:     "private upstream blocked",
			repoBody: `{"private":true}`, wantStatus: http.StatusForbidden, wantSubstr: "only permit public",
		},
		{
			name:     "missing private field blocked",
			repoBody: `{}`, wantStatus: http.StatusForbidden, wantSubstr: "only permit public",
		},
		{
			name:     "upstream pull error propagated",
			repoBody: `{"private":false}`, prStatus: http.StatusUnprocessableEntity, prBody: `{"message":"Validation Failed"}`,
			wantStatus: http.StatusUnprocessableEntity, wantSubstr: "Validation Failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var prCalled bool
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/repos/upstream-org/target-repo":
					_, _ = io.WriteString(w, tc.repoBody)
				case "/user":
					_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
				case "/repos/upstream-org/target-repo/pulls":
					prCalled = true
					w.WriteHeader(tc.prStatus)
					_, _ = io.WriteString(w, tc.prBody)
				default:
					http.Error(w, "unexpected request", http.StatusInternalServerError)
				}
			}))
			t.Cleanup(upstream.Close)
			t.Setenv("GITHUB_API_URL", upstream.URL)

			reqBody := `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"Body"}`
			req := httptest.NewRequest(http.MethodPost, ForkPRPath, strings.NewReader(reqBody))
			rec := httptest.NewRecorder()
			ForkPRHandler(cfgWithPAT("pat-pr-err")).ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
			assert.Contains(t, rec.Body.String(), tc.wantSubstr)
			if tc.wantStatus == http.StatusForbidden {
				assert.False(t, prCalled, "private/unknown upstream must not receive POST /pulls")
			}
		})
	}
}

func hijackClose(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

func TestForkHandler_TransportErrors(t *testing.T) {
	t.Run("fork upstream repo unreachable", func(t *testing.T) {
		t.Setenv("GITHUB_API_URL", "http://127.0.0.1:0")
		req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
		rec := httptest.NewRecorder()
		ForkHandler(cfgWithPAT("pat-net")).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})

	t.Run("fork post fails after repo checks", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/repos/upstream-org/target-repo":
				_, _ = io.WriteString(w, `{"private":false}`)
			case "/user":
				_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
			case "/repos/fork-owner/target-repo":
				w.WriteHeader(http.StatusNotFound)
			case "/repos/upstream-org/target-repo/forks":
				hijackClose(w)
			}
		}))
		t.Cleanup(srv.Close)
		t.Setenv("GITHUB_API_URL", srv.URL)

		req := httptest.NewRequest(http.MethodPost, ForkPath, strings.NewReader(`{"owner":"upstream-org","repo":"target-repo"}`))
		rec := httptest.NewRecorder()
		ForkHandler(cfgWithPAT("pat-net")).ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})
}

func TestForkPRHandler_TransportErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/upstream-org/target-repo":
			_, _ = io.WriteString(w, `{"private":false}`)
		case "/user":
			_, _ = io.WriteString(w, `{"login":"fork-owner"}`)
		case "/repos/upstream-org/target-repo/pulls":
			hijackClose(w)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_API_URL", srv.URL)

	reqBody := `{"owner":"upstream-org","repo":"target-repo","head_branch":"fix","base":"main","title":"Fix","body":"Body"}`
	req := httptest.NewRequest(http.MethodPost, ForkPRPath, strings.NewReader(reqBody))
	rec := httptest.NewRecorder()
	ForkPRHandler(cfgWithPAT("pat-net")).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
}

func TestForkHandlers_ReadBodyError(t *testing.T) {
	t.Parallel()
	// Sanity-check readScanBody error path for invalid body reader returning 400.
	badBody := errForkReader{}
	req := httptest.NewRequest(http.MethodPost, ForkPath, badBody)
	rec := httptest.NewRecorder()
	ForkHandler(cfgWithPAT("pat-1")).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	reqPR := httptest.NewRequest(http.MethodPost, ForkPRPath, badBody)
	recPR := httptest.NewRecorder()
	ForkPRHandler(cfgWithPAT("pat-1")).ServeHTTP(recPR, reqPR)
	assert.Equal(t, http.StatusBadRequest, recPR.Code)
}

type errForkReader struct{}

func (errForkReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}
