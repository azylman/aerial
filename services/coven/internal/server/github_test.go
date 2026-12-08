package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/services/coven/internal/config"
)

func assertAutoMergeGraphQLRequest(t *testing.T, r *http.Request, wantNodeID string) {
	t.Helper()
	assert.Equal(t, http.MethodPost, r.Method, "request method")
	assert.Equal(t, "/graphql", r.URL.Path, "request path")
	assert.Equal(t, "Bearer test-pat", r.Header.Get("Authorization"))
	assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
	var payload struct {
		Variables struct {
			Input struct {
				PullRequestID string `json:"pullRequestId"`
			} `json:"input"`
		} `json:"variables"`
	}
	if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload), "decode GraphQL payload") {
		return
	}
	assert.Equal(t, wantNodeID, payload.Variables.Input.PullRequestID, "pullRequestId")
}

func TestGitHubSkillPublisher_enableAutoMerge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		nodeID    string
		body      string
		wantErr   bool
		errSubstr string
	}{
		{
			name:   "success",
			nodeID: "PR_kwDO123",
			body:   `{"data":{"enablePullRequestAutoMerge":{"pullRequest":{"autoMergeRequest":{"enabledAt":"2026-11-30T00:00:00Z","mergeMethod":"SQUASH"}}}}}`,
		},
		{
			name:      "graphql errors on HTTP 200 surface as error",
			nodeID:    "PR_kwDO123",
			body:      `{"data":null,"errors":[{"message":"Pull request auto merge is not allowed for this repository"}]}`,
			wantErr:   true,
			errSubstr: "Pull request auto merge is not allowed for this repository",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				assertAutoMergeGraphQLRequest(t, r, tc.nodeID)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			pub := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
				Token:      "test-pat",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			err := pub.enableAutoMerge(context.Background(), tc.nodeID)
			if tc.wantErr {
				require.Error(t, err, "enableAutoMerge()")
			} else {
				require.NoError(t, err, "enableAutoMerge()")
			}
			if tc.wantErr && tc.errSubstr != "" {
				assert.ErrorContains(t, err, tc.errSubstr, "enableAutoMerge()")
			}
			assert.Equal(t, 1, calls, "server calls")
		})
	}
}

func generateTestRSAPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

type stubTokenSource struct {
	mu          sync.Mutex
	token       string
	source      string
	err         error
	invalidated []string
}

func (s *stubTokenSource) Token(context.Context) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token, s.source, s.err
}

func (s *stubTokenSource) Invalidate(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidated = append(s.invalidated, value)
}

func (s *stubTokenSource) invalidatedTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.invalidated))
	copy(out, s.invalidated)
	return out
}

func TestGitHubSkillPublisher_UnauthorizedInvalidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		source         string
		wantInvalidate bool
	}{
		{name: "app source invalidated on 401", source: githubauth.SourceApp, wantInvalidate: true},
		{name: "pat source not invalidated on 401", source: githubauth.SourcePAT, wantInvalidate: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			}))
			defer srv.Close()

			src := &stubTokenSource{token: "tok-401", source: tc.source}
			pub := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
				TokenSource: src,
				BaseURL:     srv.URL,
				HTTPClient:  srv.Client(),
			})

			_, err := pub.doRequest(t.Context(), http.MethodGet, "/repos/o/r/pulls", nil)
			require.Error(t, err)
			if tc.wantInvalidate {
				assert.Equal(t, []string{"tok-401"}, src.invalidatedTokens())
			} else {
				assert.Empty(t, src.invalidatedTokens())
			}

			src2 := &stubTokenSource{token: "tok-gql-401", source: tc.source}
			pub2 := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
				TokenSource: src2,
				BaseURL:     srv.URL,
				HTTPClient:  srv.Client(),
			})
			err = pub2.enableAutoMerge(t.Context(), "PR_kwDO123")
			require.Error(t, err)
			if tc.wantInvalidate {
				assert.Equal(t, []string{"tok-gql-401"}, src2.invalidatedTokens())
			} else {
				assert.Empty(t, src2.invalidatedTokens())
			}
		})
	}
}

func TestGitHubSkillPublisher_MissingCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		src       githubauth.TokenSource
		errSubstr string
	}{
		{name: "empty static token", src: githubauth.NewStaticTokenSource(""), errSubstr: "missing GitHub credentials"},
		{name: "token source error", src: &stubTokenSource{err: errors.New("mint boom")}, errSubstr: "failed to resolve token"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pub := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
				TokenSource: tc.src,
				Repo:        "aerial-config",
			})
			_, err := pub.PublishSkillChanges(t.Context(), []SkillFileChange{{RelPath: "custom-skills/discord/ha/SKILL.md", Content: "x"}})
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.errSubstr)
		})
	}
}

func TestReloadableGitHubTokenSource_AppMintAndFallback(t *testing.T) {
	t.Parallel()

	pemKey := generateTestRSAPEM(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		appID      string
		instID     string
		cred       string
		mintStatus int
		wantToken  string
		wantSource string
	}{
		{
			name:       "app mint succeeds",
			appID:      "101",
			instID:     "202",
			cred:       "app",
			mintStatus: http.StatusCreated,
			wantToken:  "ghs_minted_token",
			wantSource: githubauth.SourceApp,
		},
		{
			name:       "mint failure falls back to pat",
			appID:      "101",
			instID:     "202",
			cred:       "app",
			mintStatus: http.StatusInternalServerError,
			wantToken:  "pat-fallback",
			wantSource: githubauth.SourcePAT,
		},
		{
			name:       "pat credential bypasses app",
			appID:      "101",
			instID:     "202",
			cred:       "pat",
			mintStatus: http.StatusCreated,
			wantToken:  "pat-fallback",
			wantSource: githubauth.SourcePAT,
		},
		{
			name:       "unset app ids uses pat",
			appID:      "",
			instID:     "",
			cred:       "app",
			mintStatus: http.StatusCreated,
			wantToken:  "pat-fallback",
			wantSource: githubauth.SourcePAT,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.mintStatus != http.StatusCreated {
					http.Error(w, "mint failed", tc.mintStatus)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"token":      "ghs_minted_token",
					"expires_at": now.Add(time.Hour).Format(time.RFC3339),
				})
			}))
			defer srv.Close()

			cfg := &config.Config{
				GitHubPAT:               "pat-fallback",
				GitHubAppID:             tc.appID,
				GitHubAppInstallationID: tc.instID,
				GitHubAppPrivateKey:     pemKey,
				GitHubCredential:        tc.cred,
			}
			src := newReloadableGitHubTokenSource(cfg, reloadableGitHubTokenSourceOptions{
				APIURL:     srv.URL,
				MintClient: srv.Client(),
				Now:        func() time.Time { return now },
			})

			tok, source, err := src.Token(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantToken, tok)
			assert.Equal(t, tc.wantSource, source)
		})
	}
}

func TestReloadableGitHubTokenSource_HotReloadAndErrorRetention(t *testing.T) {
	t.Parallel()

	pemKey := generateTestRSAPEM(t)
	curTime := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	nowFn := func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		timeMu.Lock()
		defer timeMu.Unlock()
		curTime = curTime.Add(d)
	}

	var mintCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mintCount++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      "ghs_reloaded_token",
			"expires_at": nowFn().Add(time.Hour).Format(time.RFC3339),
		})
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "coven.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_credential: app\n"), 0o644))

	cfg := &config.Config{
		ConfigPath:          cfgPath,
		GitHubPAT:           "pat-initial",
		GitHubAppPrivateKey: pemKey,
		GitHubCredential:    "app",
	}
	src := newReloadableGitHubTokenSource(cfg, reloadableGitHubTokenSourceOptions{
		APIURL:     srv.URL,
		MintClient: srv.Client(),
		Now:        nowFn,
	})

	// 1. Initially no App IDs in YAML -> PAT.
	tok, source, err := src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 2. Write App IDs to YAML; within 30s reload interval, still cached as PAT.
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_app_id: '101'\ngithub_app_installation_id: '202'\ngithub_credential: app\n"), 0o644))
	advance(10 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 3. Advance past 30s -> reloads App IDs and mints App token.
	advance(25 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_reloaded_token", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Equal(t, 1, mintCount)

	// 4. Invalidate forces a fresh mint on next call.
	src.Invalidate("ghs_reloaded_token")
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_reloaded_token", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Equal(t, 2, mintCount)

	// 5. Switch github_credential to pat -> uses PAT after 30s.
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_app_id: '101'\ngithub_app_installation_id: '202'\ngithub_credential: pat\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 6. Malformed YAML keeps last good config (pat).
	require.NoError(t, os.WriteFile(cfgPath, []byte(":::invalid-yaml\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 7. Invalid github_credential value keeps last good credential (pat).
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_app_id: '101'\ngithub_app_installation_id: '202'\ngithub_credential: bogus\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 8. Missing file keeps last good config (pat).
	require.NoError(t, os.Remove(cfgPath))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)
}
