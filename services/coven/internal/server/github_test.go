package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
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
		Getenv:     func(string) string { return "" },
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

	// 5. Malformed YAML keeps last good config (app with App IDs 101/202).
	require.NoError(t, os.WriteFile(cfgPath, []byte(":::invalid-yaml\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_reloaded_token", tok)
	assert.Equal(t, githubauth.SourceApp, source)

	// 6. Missing file keeps last good config (app with App IDs 101/202).
	require.NoError(t, os.Remove(cfgPath))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_reloaded_token", tok)
	assert.Equal(t, githubauth.SourceApp, source)

	// 7. Rewrite file to switch github_credential to pat -> uses PAT after 30s.
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_app_id: '101'\ngithub_app_installation_id: '202'\ngithub_credential: pat\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)

	// 8. Invalid github_credential value keeps last good credential (pat).
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_app_id: '101'\ngithub_app_installation_id: '202'\ngithub_credential: bogus\n"), 0o644))
	advance(31 * time.Second)
	tok, source, err = src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "pat-initial", tok)
	assert.Equal(t, githubauth.SourcePAT, source)
}

func TestReloadableGitHubTokenSource_EnvFallbackAcrossRefresh(t *testing.T) {
	t.Parallel()

	pemKey := generateTestRSAPEM(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      "ghs_env_token",
			"expires_at": now.Add(time.Hour).Format(time.RFC3339),
		})
	}))
	t.Cleanup(srv.Close)

	cfgPath := filepath.Join(t.TempDir(), "coven.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("github_credential: app\n"), 0o644))

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelError}))
	env := map[string]string{
		"GITHUB_APP_ID":              "101",
		"GITHUB_APP_INSTALLATION_ID": "202",
	}
	cfg := &config.Config{
		ConfigPath:          cfgPath,
		GitHubAppPrivateKey: pemKey,
		GitHubCredential:    "app",
	}
	src := newReloadableGitHubTokenSource(cfg, reloadableGitHubTokenSourceOptions{
		APIURL:     srv.URL,
		MintClient: srv.Client(),
		Getenv:     func(k string) string { return env[k] },
		Now:        func() time.Time { return now },
		Logger:     logger,
	})

	tok, source, err := src.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "ghs_env_token", tok)
	assert.Equal(t, githubauth.SourceApp, source)
	assert.Empty(t, logBuf.String())
}
