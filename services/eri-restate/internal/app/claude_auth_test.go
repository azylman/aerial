package app

import (
	"bytes"
	"context"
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

	"github.com/azylman/aerial/services/eri/pkg/ambient"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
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

	pollRunner := newClaudeUsagePollRunner(
		credsPath,
		tokenFile,
		func(string) string { return "" },
		nil,
		func(credsFilePath, envToken string) metrics.UsageRunnerFunc {
			return metrics.NewClaudeUsageRunner(srv.Client(), srv.URL, credsFilePath, envToken)
		},
	)

	// No token yet (neither file nor env).
	_, err := pollRunner(t.Context())
	require.ErrorContains(t, err, "claude oauth token is unavailable")

	// Mount first token on disk without recreating the runner.
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-first\n"), 0o600))
	out, err := pollRunner(t.Context())
	require.NoError(t, err)
	assert.Contains(t, string(out), "five_hour")
	assert.Equal(t, "Bearer sk-ant-oat01-first", <-seenAuth)

	// Rotate token on disk (simulating kubelet /local/auth/..data update).
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-rotated\n"), 0o600))
	_, err = pollRunner(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "Bearer sk-ant-oat01-rotated", <-seenAuth)
}

func TestClaudeUsagePollRunner_GracefulHTTP403(t *testing.T) {
	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	var status atomic.Int32
	status.Store(http.StatusForbidden)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		code := int(status.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(`{"five_hour":{"utilization":5.0}}`))
		}
	}))
	t.Cleanup(srv.Close)

	pollRunner := newClaudeUsagePollRunner(
		filepath.Join(t.TempDir(), ".credentials.json"),
		filepath.Join(t.TempDir(), "missing"),
		func(string) string { return "sk-ant-oat01-setup" },
		nil,
		func(credsFilePath, envToken string) metrics.UsageRunnerFunc {
			return metrics.NewClaudeUsageRunner(srv.Client(), srv.URL, credsFilePath, envToken)
		},
	)

	// Repeated 403s return (nil, nil) and emit only one log line.
	out, err := pollRunner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	out, err = pollRunner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 1, strings.Count(logBuf.String(), "HTTP 403"))

	// A subsequent 200 succeeds and resets 403 suppression.
	status.Store(http.StatusOK)
	out, err = pollRunner(t.Context())
	require.NoError(t, err)
	assert.Contains(t, string(out), "five_hour")

	// Next 403 after a success logs once again.
	status.Store(http.StatusForbidden)
	out, err = pollRunner(t.Context())
	require.NoError(t, err)
	assert.Nil(t, out)
	assert.Equal(t, 2, strings.Count(logBuf.String(), "HTTP 403"))

	// Non-403 errors still propagate normally.
	status.Store(http.StatusInternalServerError)
	_, err = pollRunner(t.Context())
	require.ErrorContains(t, err, "HTTP 500")
}

func TestResolveClaudeBaseEnv(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	rawFile := filepath.Join(tmp, "raw-token")
	require.NoError(t, os.WriteFile(rawFile, []byte("sk-ant-oat01-file-raw\n"), 0o600))
	jsonFile := filepath.Join(tmp, "json-token")
	require.NoError(t, os.WriteFile(jsonFile, []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-json"}}`), 0o600))
	missingFile := filepath.Join(tmp, "missing-token")

	tests := []struct {
		name      string
		baseEnv   []string
		tokenPath string
		envVal    string
		wantHas   []string
		wantLack  []string
	}{
		{
			name:      "file raw token replaces stale inherited env token",
			baseEnv:   []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=stale-raw"},
			tokenPath: rawFile,
			envVal:    "stale-raw",
			wantHas:   []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-file-raw"},
			wantLack:  []string{"CLAUDE_CODE_OAUTH_TOKEN=stale-raw"},
		},
		{
			name:      "missing file falls back to raw env token",
			baseEnv:   []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=env-raw"},
			tokenPath: missingFile,
			envVal:    "env-raw",
			wantHas:   []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=env-raw"},
		},
		{
			name:      "file credentials json strips stale inherited raw token",
			baseEnv:   []string{"PATH=/usr/bin", "CLAUDE_CODE_OAUTH_TOKEN=stale-raw"},
			tokenPath: jsonFile,
			envVal:    "stale-raw",
			wantHas:   []string{"PATH=/usr/bin"},
			wantLack:  []string{"CLAUDE_CODE_OAUTH_TOKEN="},
		},
		{
			name:      "missing file and empty env leaves token unset",
			baseEnv:   []string{"PATH=/usr/bin"},
			tokenPath: missingFile,
			envVal:    "",
			wantHas:   []string{"PATH=/usr/bin"},
			wantLack:  []string{"CLAUDE_CODE_OAUTH_TOKEN="},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := resolveClaudeBaseEnv(tc.baseEnv, tc.tokenPath, func(k string) string {
				if k == "CLAUDE_CODE_OAUTH_TOKEN" {
					return tc.envVal
				}
				return ""
			})
			for _, want := range tc.wantHas {
				assert.Contains(t, got, want)
			}
			for _, lack := range tc.wantLack {
				for _, entry := range got {
					assert.False(t, strings.HasPrefix(entry, lack), "unexpected env entry %q", entry)
				}
			}
		})
	}
}

type claudeDirtyPool struct {
	dirty atomic.Bool
}

func (p *claudeDirtyPool) MarkDirty() { p.dirty.Store(true) }

func useFixtureRulesDir(t *testing.T) {
	t.Helper()
	rulesRoot := t.TempDir()
	commonDir := filepath.Join(rulesRoot, "rules", "common")
	require.NoError(t, os.MkdirAll(commonDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(commonDir, "00_test.md"), []byte("# test rule\n"), 0o600))
	t.Chdir(rulesRoot)
}

func TestClaudeAuthRefresh_ReloadsProvisionerAndMarksDirty(t *testing.T) {
	useFixtureRulesDir(t)
	tmp := t.TempDir()
	tokenFile := filepath.Join(tmp, "CLAUDE_CODE_OAUTH_TOKEN")
	firstJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-first","expiresAt":1893456000000}}`
	rotatedJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-rotated","expiresAt":1893456001000}}`
	require.NoError(t, os.WriteFile(tokenFile, []byte(firstJSON), 0o600))

	cfgPath := filepath.Join(tmp, "config.yaml")
	cfgYAML := "engine: claude\nmodel: claude-sonnet-4-6\ntimezone: America/Los_Angeles\nsystem_channel: test\nchannels:\n  default:\n    mode: ignore\ncredential_sources:\n  oauth:\n    disabled: true\n  codex:\n    disabled: true\n  muse:\n    disabled: true\n"
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))
	t.Setenv("CONFIG_PATH", cfgPath)
	t.Setenv("GEMINI_HOME_DIR", tmp)
	t.Setenv("DATA_DIR", tmp)

	cfg, err := config.LoadConfigFromPaths(cfgPath)
	require.NoError(t, err)
	cur := cfg.Current()
	cur.GeminiHomeDir = tmp
	cur.DataDir = tmp
	cfg.Update(cur)

	p, err := env.NewFromConfig(cfg)
	require.NoError(t, err)
	p.WithClaudeAuthJSON(firstJSON)
	require.NoError(t, p.Sync(t.Context(), cfg))

	var activeProv atomic.Pointer[env.Provisioner]
	activeProv.Store(p)
	dirtyPool := &claudeDirtyPool{}
	reload := bootstrap.CreateReloadConfigFunc(cfg,
		bootstrap.WithProvisionerFactory(t.Context(), p, func(*config.Config) (*env.Provisioner, error) {
			return p, nil
		}),
		bootstrap.WithBeforeSync(newClaudeAuthRefresh(&activeProv, tokenFile, func(string) string { return "" }, firstJSON)),
		bootstrap.WithDirtyPools(dirtyPool),
	)

	// Unchanged secret preserves daemon warmth.
	reload("unchanged")
	assert.False(t, dirtyPool.dirty.Load())

	// Rotate credentials JSON on disk and trigger reload: cached provisioner must
	// re-read, re-seed .credentials.json, and mark pools dirty.
	require.NoError(t, os.WriteFile(tokenFile, []byte(rotatedJSON), 0o600))
	reload("rotated")
	assert.True(t, dirtyPool.dirty.Load())

	credsPath := filepath.Join(tmp, "claude", ".credentials.json")
	seeded, err := os.ReadFile(credsPath)
	require.NoError(t, err)
	assert.JSONEq(t, rotatedJSON, string(seeded))

	// Unchanged secret after a CLI refresh must preserve the fresher file and keep pools clean.
	refreshedJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-cli-refresh","expiresAt":1893456009000}}`
	require.NoError(t, os.WriteFile(credsPath, []byte(refreshedJSON), 0o600))
	dirtyPool.dirty.Store(false)
	reload("after-cli-refresh")
	assert.False(t, dirtyPool.dirty.Load())

	after, err := os.ReadFile(credsPath)
	require.NoError(t, err)
	assert.JSONEq(t, refreshedJSON, string(after))
}

func TestClaudePool_SpawnsWithRotatedFileToken(t *testing.T) {
	tmp := t.TempDir()
	tokenFile := filepath.Join(tmp, "CLAUDE_CODE_OAUTH_TOKEN")
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-v1\n"), 0o600))

	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "sk-ant-oat01-boot")
	oldTokenPath := claudeOAuthTokenPath
	claudeOAuthTokenPath = tokenFile
	t.Cleanup(func() { claudeOAuthTokenPath = oldTokenPath })

	cur := &config.ConfigData{
		Engine:  config.EngineClaude,
		DataDir: filepath.Join(tmp, "data"),
		Model:   "claude-sonnet-4-6",
	}
	appCfg := config.NewFromData(cur)
	sessionMgr := session.New(filepath.Join(tmp, "home"), cur.DataDir)
	ambientResolver := ambient.NewResolver(appCfg)
	spawner := &recordingSpawner{}

	bundle := initializeAgentPools(appCfg, cur, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, spawner, ambientResolver)
	t.Cleanup(func() {
		for _, p := range bundle.allPools {
			_ = p.Close()
		}
	})

	pool, ok := bundle.discordPools[queue.PoolKey{Ephemeral: false, Effort: "high"}].(*runner.UnifiedProcessPool)
	require.True(t, ok)
	require.NotNil(t, pool)

	_, err := pool.GetOrCreate(t.Context(), "t1", "")
	require.Error(t, err)
	require.NoError(t, os.WriteFile(tokenFile, []byte("sk-ant-oat01-v2\n"), 0o600))
	_, err = pool.GetOrCreate(t.Context(), "t2", "")
	require.Error(t, err)

	spawner.mu.Lock()
	defer spawner.mu.Unlock()
	require.Len(t, spawner.calls, 2)
	assert.Contains(t, spawner.calls[0].Env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-v1")
	assert.NotContains(t, spawner.calls[0].Env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-boot")
	assert.Contains(t, spawner.calls[1].Env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-v2")
	assert.NotContains(t, spawner.calls[1].Env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-v1")
	assert.NotContains(t, spawner.calls[1].Env, "CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-boot")
}

func TestNewConfiguredProvisioner_ReadsClaudeOAuthFile(t *testing.T) {
	useFixtureRulesDir(t)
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
