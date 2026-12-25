package app

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

func TestClaudeCredentialsSyncAndPrePollHook(t *testing.T) {
	called := make(chan struct{}, 2)
	stop := startClaudeCredentialsSync(t.Context(), func() {
		select {
		case called <- struct{}{}:
		default:
		}
	}, 5*time.Millisecond)
	<-called
	stop()

	var gotRunner metrics.UsageRunnerFunc
	var gotRecord func([]byte) error
	oldStarter := startUsagePollerFn
	startUsagePollerFn = func(_ context.Context, _ time.Duration, run metrics.UsageRunnerFunc, record func([]byte) error) {
		gotRunner = run
		gotRecord = record
	}
	defer func() { startUsagePollerFn = oldStarter }()

	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	oldTokenPath := claudeOAuthTokenPath
	claudeOAuthTokenPath = filepath.Join(t.TempDir(), "missing-token")
	t.Cleanup(func() { claudeOAuthTokenPath = oldTokenPath })

	dataDir := t.TempDir()
	credsPath := filepath.Join(dataDir, "claude", ".credentials.json")
	startUsagePollerWithSync(t.Context(), &config.ConfigData{Engine: config.EngineClaude, DataDir: dataDir}, t.TempDir(), t.TempDir(), nil, func() {
		require.NoError(t, os.MkdirAll(credsPath, 0o755))
	})
	require.NotNil(t, gotRunner)
	require.NotNil(t, gotRecord)
	// Empty payloads (returned when HTTP 403 is suppressed) must not emit JSON parse errors.
	require.NoError(t, gotRecord(nil))
	require.NoError(t, gotRecord([]byte{}))
	// Invalid non-empty payloads still surface parse errors.
	require.Error(t, gotRecord([]byte("{bad")))
	// If the hook ran after reading credentials, this would fail with "claude oauth token is unavailable".
	_, err := gotRunner(t.Context())
	require.ErrorContains(t, err, "read claude credentials file")
}

func TestReadClaudeOAuthToken(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tokenFile := filepath.Join(tmp, "CLAUDE_CODE_OAUTH_TOKEN")
	require.NoError(t, os.WriteFile(tokenFile, []byte("  file-token-1  \n"), 0o600))
	emptyFile := filepath.Join(tmp, "EMPTY_TOKEN")
	require.NoError(t, os.WriteFile(emptyFile, []byte("  \n\t "), 0o600))
	missingFile := filepath.Join(tmp, "MISSING_TOKEN")

	tests := []struct {
		name      string
		tokenPath string
		envVal    string
		want      string
	}{
		{name: "file token wins over env fallback", tokenPath: tokenFile, envVal: "env-token", want: "file-token-1"},
		{name: "whitespace file falls back to env", tokenPath: emptyFile, envVal: "  env-token  ", want: "env-token"},
		{name: "missing file falls back to env", tokenPath: missingFile, envVal: "env-token", want: "env-token"},
		{name: "missing file and empty env returns empty", tokenPath: missingFile, envVal: "", want: ""},
		{name: "blank path falls back to env", tokenPath: "  ", envVal: "env-token", want: "env-token"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := readClaudeOAuthToken(tc.tokenPath, func(k string) string {
				if k == "CLAUDE_CODE_OAUTH_TOKEN" {
					return tc.envVal
				}
				return ""
			})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClaudeUsagePollRunner_LiveFileReload(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	tokenFile := filepath.Join(tmp, "CLAUDE_CODE_OAUTH_TOKEN")
	credsPath := filepath.Join(tmp, "missing-creds.json")

	seenAuth := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"five_hour":{"utilization":10.0,"resets_at":"2026-12-26T00:00:00Z"}}`))
	}))
	t.Cleanup(srv.Close)

	runner := newClaudeUsagePollRunner(
		credsPath,
		tokenFile,
		func(string) string { return "" },
		nil,
		func(credsFilePath, envToken string) metrics.UsageRunnerFunc {
			return metrics.NewClaudeUsageRunner(srv.Client(), srv.URL, credsFilePath, envToken)
		},
	)

	// No token yet (neither file nor env).
	_, err := runner(t.Context())
	require.ErrorContains(t, err, "claude oauth token is unavailable")

	// Mount first token on disk without recreating the runner.
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-first\n"), 0o600))
	out, err := runner(t.Context())
	require.NoError(t, err)
	assert.Contains(t, string(out), "five_hour")
	assert.Equal(t, "Bearer sk-ant-oat01-first", <-seenAuth)

	// Rotate token on disk (simulating kubelet /local/auth/..data update).
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-rotated\n"), 0o600))
	_, err = runner(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "Bearer sk-ant-oat01-rotated", <-seenAuth)
}

func TestClaudeUsagePollRunner_GracefulHTTP403(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	var mode atomic.Int32 // 0=403, 1=200, 2=500
	runner := newClaudeUsagePollRunner(
		filepath.Join(t.TempDir(), ".credentials.json"),
		filepath.Join(t.TempDir(), "missing"),
		func(string) string { return "sk-ant-oat01-setup" },
		nil,
		func(_, _ string) metrics.UsageRunnerFunc {
			return func(context.Context) ([]byte, error) {
				switch mode.Load() {
				case 0:
					return nil, errors.New("claude usage endpoint returned HTTP 403")
				case 1:
					return []byte(`{"five_hour":{"utilization":5.0}}`), nil
				default:
					return nil, errors.New("claude usage endpoint returned HTTP 500")
				}
			}
		},
	)

	// Repeated 403s return (nil, nil) and emit only one log line.
	out, err := runner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	out, err = runner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 1, strings.Count(logBuf.String(), "HTTP 403"))

	// A subsequent 200 succeeds and resets 403 suppression.
	mode.Store(1)
	out, err = runner(t.Context())
	require.NoError(t, err)
	assert.Contains(t, string(out), "five_hour")

	// Next 403 after a success logs once again.
	mode.Store(0)
	out, err = runner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 2, strings.Count(logBuf.String(), "HTTP 403"))

	// Non-403 errors still propagate normally.
	mode.Store(2)
	_, err = runner(t.Context())
	require.ErrorContains(t, err, "HTTP 500")
}

func TestNewConfiguredProvisioner_ReadsClaudeOAuthFile(t *testing.T) {
	tmp := t.TempDir()
	tokenFile := filepath.Join(tmp, "CLAUDE_CODE_OAUTH_TOKEN")
	credsJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-live-json","expiresAt":1893456000000}}`
	require.NoError(t, os.WriteFile(tokenFile, []byte(credsJSON), 0o600))

	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	oldTokenPath := claudeOAuthTokenPath
	claudeOAuthTokenPath = tokenFile
	t.Cleanup(func() { claudeOAuthTokenPath = oldTokenPath })

	cfg := config.NewFromData(&config.ConfigData{
		GeminiHomeDir: tmp,
		DataDir:       tmp,
		CredentialSources: config.CredentialSources{
			OAuth: config.CredentialSource{Disabled: true},
			Codex: config.CredentialSource{Disabled: true},
			Muse:  config.CredentialSource{Disabled: true},
		},
	})
	p, err := newConfiguredProvisioner(cfg, env.NewMCPProxyRoutes("4028"), "http://eri.aerial")
	require.NoError(t, err)
	require.NotNil(t, p)
	require.NoError(t, p.Sync(t.Context(), cfg))

	seeded, err := os.ReadFile(filepath.Join(tmp, "claude", ".credentials.json"))
	require.NoError(t, err)
	assert.JSONEq(t, credsJSON, string(seeded))
}
