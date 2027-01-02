package bootstrap

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
)

// blockingReloader records each reload on started and then blocks until
// release is closed.
type blockingReloader struct {
	started chan string
	release chan struct{}
	calls   atomic.Int32
}

func (b *blockingReloader) reload(source string) {
	b.calls.Add(1)
	b.started <- source
	<-b.release
}

func TestNewReloadTrigger(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		burst              int
		cancelDuringReload bool
		wantReloads        int32
	}{
		{name: "single trigger reloads once", burst: 0, wantReloads: 1},
		{name: "trigger during reload runs one follow-up", burst: 1, wantReloads: 2},
		{name: "burst during reload coalesces into one follow-up", burst: 5, wantReloads: 2},
		{name: "cancel during reload drops pending follow-up", burst: 3, cancelDuringReload: true, wantReloads: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rec := &blockingReloader{started: make(chan string, 8), release: make(chan struct{})}
			trigger := NewReloadTrigger(ctx, rec.reload)

			trigger.Trigger()
			assert.Equal(t, "git-sync webhook", <-rec.started, "source")
			for range tc.burst {
				trigger.Trigger()
			}
			if tc.cancelDuringReload {
				cancel()
			}
			close(rec.release)
			for range tc.wantReloads - 1 {
				<-rec.started
			}
			cancel()
			<-trigger.Done()
			// With the worker stopped, Trigger must neither block nor reload.
			trigger.Trigger()

			assert.Equal(t, tc.wantReloads, rec.calls.Load(), "reloads")
		})
	}
}

func TestReloadTriggerTrigger(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		nilTrigger  bool
		prePending  bool
		wantPending int
	}{
		{name: "nil trigger is a no-op", nilTrigger: true},
		{name: "empty queue takes the request", wantPending: 1},
		{name: "pending request absorbs a second one", prePending: true, wantPending: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilTrigger {
				var trigger *ReloadTrigger
				trigger.Trigger()
				return
			}
			// No worker drains pending, so its length shows what was queued.
			trigger := &ReloadTrigger{pending: make(chan struct{}, 1)}
			if tc.prePending {
				trigger.pending <- struct{}{}
			}
			trigger.Trigger()
			assert.Equal(t, tc.wantPending, len(trigger.pending), "pending")
		})
	}
}

func TestGitSyncReloadHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		prePending bool
	}{
		{name: "queues a reload", prePending: false},
		{name: "answers queued when a reload is already pending", prePending: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			trigger := &ReloadTrigger{pending: make(chan struct{}, 1)}
			if tc.prePending {
				trigger.pending <- struct{}{}
			}
			w := httptest.NewRecorder()
			GitSyncReloadHandler(trigger).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/-/reload", http.NoBody))
			assert.Equal(t, http.StatusOK, w.Code, "code = %d, want 200", w.Code)
			assert.Equal(t, "{\"status\":\"queued\"}", w.Body.String(), "body")
			assert.Equal(t, 1, len(trigger.pending), "pending")
		})
	}
}

type fakeDirtyPool struct{ dirty atomic.Bool }

func (p *fakeDirtyPool) MarkDirty() { p.dirty.Store(true) }

// discordRecorder answers every Discord REST call with a stub message and
// keeps the request bodies.
type discordRecorder struct {
	mu     sync.Mutex
	bodies []string
}

func (d *discordRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.bodies = append(d.bodies, string(body))
	d.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"1","channel_id":"123456789012345678"}`)),
		Request:    req,
	}, nil
}

func (d *discordRecorder) sent() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.bodies, "\n")
}

func withSupplier(fn func(candidate *config.Config) error) ReloadOption {
	return func(o *reloadConfigOptions) { o.reloadSupplier = fn }
}

var disabledCreds = config.CredentialSources{
	OAuth: config.CredentialSource{Disabled: true},
	Codex: config.CredentialSource{Disabled: true},
	Muse:  config.CredentialSource{Disabled: true},
}

func cfgData(model, channel string, creds config.CredentialSources) *config.ConfigData {
	return &config.ConfigData{Model: model, SystemChannel: channel, CredentialSources: creds}
}

func newProvisioner(t *testing.T, home string) *env.Provisioner {
	t.Helper()
	p, err := env.New(home, t.TempDir(), disabledCreds)
	require.NoError(t, err, "env.New")
	return p
}

func TestCreateReloadConfigFunc(t *testing.T) {
	t.Parallel()

	const channel = "123456789012345678"
	// OAuth path on a disabled source fails credential validation, so Sync
	// errors before it provisions anything.
	invalidCreds := disabledCreds
	invalidCreds.OAuth.Path = "/fake/oauth"

	tests := []struct {
		name        string
		candidate   *config.ConfigData // nil = supplier rejects the candidate
		channel     string
		withSession bool
		prov        *env.Provisioner
		wantModel   string
		wantDirty   bool
		wantAlert   bool
	}{
		{name: "rejected candidate keeps lkgc and alerts", channel: channel, withSession: true, wantModel: "old-model", wantAlert: true},
		{name: "rejected candidate without session stays silent", channel: channel, wantModel: "old-model"},
		{name: "rejected candidate with unresolvable channel", withSession: true, wantModel: "old-model"},
		{name: "changed model marks pools dirty", candidate: cfgData("new-model", channel, disabledCreds), channel: channel, withSession: true, wantModel: "new-model", wantDirty: true},
		{name: "unchanged fingerprint preserves pools", candidate: cfgData("old-model", channel, disabledCreds), channel: channel, wantModel: "old-model"},
		{name: "idle provisioner syncs cleanly", candidate: cfgData("new-model", channel, disabledCreds), channel: channel, prov: newProvisioner(t, ""), wantModel: "new-model", wantDirty: true},
		{name: "provisioner sync error still publishes", candidate: cfgData("new-model", channel, invalidCreds), channel: channel, prov: newProvisioner(t, t.TempDir()), wantModel: "new-model", wantDirty: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := config.NewFromData(cfgData("old-model", tc.channel, disabledCreds))
			pool := &fakeDirtyPool{}
			rec := &discordRecorder{}
			var session *discordgo.Session
			if tc.withSession {
				s, err := discordgo.New("Bot test-token")
				require.NoError(t, err)
				s.Client = &http.Client{Transport: rec}
				session = s
			}
			var reloads atomic.Int32
			reload := CreateReloadConfigFunc(cfg,
				nil,
				WithDiscordSession(session),
				WithProvisionerFactory(t.Context(), tc.prov, nil),
				WithDirtyPools(pool, nil),
				WithOnReload(func(string) { reloads.Add(1) }),
				withSupplier(func(candidate *config.Config) error {
					if tc.candidate == nil {
						return errors.New("simulated invalid YAML")
					}
					next := *tc.candidate
					candidate.Update(&next)
					return nil
				}),
			)

			reload("test")
			assert.Equal(t, tc.wantModel, cfg.Current().Model, "model")
			assert.Equal(t, tc.wantDirty, pool.dirty.Load(), "dirty")
			assert.Equal(t, tc.wantAlert, strings.Contains(rec.sent(), "Invalid Configuration File"), "alert sent")

			pool.dirty.Store(false)
			reload("test-repeat")
			assert.False(t, pool.dirty.Load(), "repeat reload with an unchanged fingerprint marked pools dirty")
			assert.Equal(t, int32(2), reloads.Load(), "onReload calls")
		})
	}
}

// Clears HOME, so it cannot run in parallel.
func TestEnsureConfigDefaults(t *testing.T) {
	testHome := filepath.Join(os.TempDir(), "aerial-test-gemini")
	testData := filepath.Join(os.TempDir(), "aerial-test-data")
	tests := []struct {
		name     string
		cfg      *config.Config
		wantHome string
		wantData string
	}{
		{name: "nil config is ignored", cfg: nil},
		{name: "empty dirs get defaults", cfg: config.NewFromData(&config.ConfigData{}), wantHome: testHome, wantData: testData},
		{name: "set dirs are kept", cfg: config.NewFromData(&config.ConfigData{GeminiHomeDir: "/h", DataDir: "/d"}), wantHome: "/h", wantData: "/d"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", "")
			ensureConfigDefaults(tc.cfg)
			if tc.cfg == nil {
				return
			}
			assert.Equal(t, tc.wantHome, tc.cfg.Current().GeminiHomeDir, "home")
			assert.Equal(t, tc.wantData, tc.cfg.Current().DataDir, "data")
		})
	}
}

func fingerprintCfg(model, engine string) *config.Config {
	return config.NewFromData(&config.ConfigData{Model: model, LowEffortModel: "gemini-3.8-flash-low", Engine: engine, CredentialSources: disabledCreds})
}

func TestComputeDaemonReloadFingerprint(t *testing.T) {
	t.Parallel()

	baseFP := computeDaemonReloadFingerprint(fingerprintCfg("gemini-3.8-flash-low", "gemini"))
	require.NotEqual(t, "", baseFP, "expected non-empty base fingerprint")

	tests := []struct {
		name      string
		cfg       *config.Config
		wantSame  bool
		wantEmpty bool
	}{
		{name: "nil config produces empty fingerprint", cfg: nil, wantEmpty: true},
		{name: "identical config produces identical fingerprint", cfg: fingerprintCfg("gemini-3.8-flash-low", "gemini"), wantSame: true},
		{name: "changed model produces different fingerprint", cfg: fingerprintCfg("gemini-2.5-pro", "gemini")},
		{name: "changed engine produces different fingerprint", cfg: fingerprintCfg("gemini-3.8-flash-low", "claude")},
		{name: "voice ambient context changes fingerprint", cfg: config.NewFromData(&config.ConfigData{Model: "gemini-3.8-flash-low", LowEffortModel: "gemini-3.8-flash-low", Engine: "gemini", CredentialSources: disabledCreds, Voice: config.VoiceConfig{AmbientContext: &config.AmbientContextConfig{Template: "hi"}}})},
		{name: "explicit default voice thinking level matches base", cfg: config.NewFromData(&config.ConfigData{Model: "gemini-3.8-flash-low", LowEffortModel: "gemini-3.8-flash-low", Engine: "gemini", CredentialSources: disabledCreds, Voice: config.VoiceConfig{ThinkingLevel: "minimal"}}), wantSame: true},
		{name: "voice thinking level changes fingerprint", cfg: config.NewFromData(&config.ConfigData{Model: "gemini-3.8-flash-low", LowEffortModel: "gemini-3.8-flash-low", Engine: "gemini", CredentialSources: disabledCreds, Voice: config.VoiceConfig{ThinkingLevel: "low"}})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fp := computeDaemonReloadFingerprint(tc.cfg)
			if tc.wantEmpty {
				require.Equal(t, "", fp, "expected empty fingerprint, got %q", fp)
				return
			}
			require.Equal(t, tc.wantSame, fp == baseFP, "same as base")
		})
	}
}

// Sets CONFIG_PATH, so it cannot run in parallel.
func TestDefaultReloadSupplier(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		wantModel string
	}{
		{name: "valid file loads the candidate", yaml: "model: new-model\nchannels:\n  default: {mode: disabled}\n", wantModel: "new-model"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			err := os.WriteFile(path, []byte(tc.yaml), 0o600)
			require.NoError(t, err)
			t.Setenv("CONFIG_PATH", path)
			candidate := config.NewFromData(cfgData("old-model", "", disabledCreds))
			require.NoError(t, defaultReloadSupplier(candidate), "defaultReloadSupplier")
			assert.Equal(t, tc.wantModel, candidate.Current().Model, "model")
		})
	}
}

func TestWithProvisionerFactory_LazyInitAfterMissingCredential(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	oauthPath := filepath.Join(tmp, "oauth-token")
	creds := config.CredentialSources{
		OAuth: config.CredentialSource{Path: oauthPath},
		Codex: config.CredentialSource{Disabled: true},
		Muse:  config.CredentialSource{Disabled: true},
	}

	homeDir := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	cfg := config.NewFromData(&config.ConfigData{
		Model:             "gemini-2.5-pro",
		GeminiHomeDir:     homeDir,
		DataDir:           dataDir,
		CredentialSources: creds,
	})
	pool := &fakeDirtyPool{}

	var factoryCalls atomic.Int32
	reload := CreateReloadConfigFunc(cfg,
		WithProvisionerFactory(t.Context(), nil, func(c *config.Config) (*env.Provisioner, error) {
			factoryCalls.Add(1)
			return env.New("", dataDir, c.Current().CredentialSources)
		}),
		WithDirtyPools(pool),
		withSupplier(func(candidate *config.Config) error {
			next := *cfg.Current()
			candidate.Update(&next)
			return nil
		}),
	)

	// Reload 1: credential still missing -> factory fails, pools stay clean.
	reload("before-secret")
	assert.Equal(t, int32(1), factoryCalls.Load())
	assert.False(t, pool.dirty.Load())

	// Credential arrives -> Reload 2 constructs provisioner, syncs, marks dirty.
	require.NoError(t, os.WriteFile(oauthPath, []byte("fresh-oauth-token"), 0o600))
	reload("secret-arrived")
	assert.Equal(t, int32(2), factoryCalls.Load())
	assert.True(t, pool.dirty.Load())

	// Reload 3: unchanged -> cached provisioner reused, pools preserved.
	pool.dirty.Store(false)
	reload("unchanged")
	assert.Equal(t, int32(2), factoryCalls.Load())
	assert.False(t, pool.dirty.Load())
}

func TestWithProvisionerFactory_StartupToWatchRaceForcesDirty(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	oauthPath := filepath.Join(tmp, "oauth-token")
	// Simulate kubelet projecting the credential AFTER env.NewFromConfig failed
	// at startup (so initial == nil), but BEFORE CreateReloadConfigFunc computed
	// its baseline lastDaemonFingerprint.
	require.NoError(t, os.WriteFile(oauthPath, []byte("raced-oauth-token"), 0o600))

	creds := config.CredentialSources{
		OAuth: config.CredentialSource{Path: oauthPath},
		Codex: config.CredentialSource{Disabled: true},
		Muse:  config.CredentialSource{Disabled: true},
	}
	cfg := config.NewFromData(&config.ConfigData{
		Model:             "gemini-2.5-pro",
		GeminiHomeDir:     filepath.Join(tmp, "home"),
		DataDir:           filepath.Join(tmp, "data"),
		CredentialSources: creds,
	})
	pool := &fakeDirtyPool{}

	reload := CreateReloadConfigFunc(cfg,
		WithProvisionerFactory(t.Context(), nil, func(c *config.Config) (*env.Provisioner, error) {
			return env.New("", filepath.Join(tmp, "data"), c.Current().CredentialSources)
		}),
		WithDirtyPools(pool),
		withSupplier(func(candidate *config.Config) error {
			next := *cfg.Current()
			candidate.Update(&next)
			return nil
		}),
	)

	// First reload transitions unprovisioned -> provisioned and must mark dirty
	// even though the fingerprint already observed the file.
	reload("startup-race")
	assert.True(t, pool.dirty.Load())

	// Subsequent unchanged reload must not mark dirty again.
	pool.dirty.Store(false)
	reload("steady-state")
	assert.False(t, pool.dirty.Load())
}

func TestComputeDaemonReloadFingerprint_CredentialFileTransitions(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	oauthPath := filepath.Join(tmp, "oauth-token")
	cfg := config.NewFromData(&config.ConfigData{
		Model:          "gemini-2.5-pro",
		LowEffortModel: "gemini-3.8-flash-low",
		Engine:         "agy",
		CredentialSources: config.CredentialSources{
			OAuth: config.CredentialSource{Path: oauthPath},
			Codex: config.CredentialSource{Disabled: true},
			Muse:  config.CredentialSource{Disabled: true},
		},
	})

	fpMissing := computeDaemonReloadFingerprint(cfg)
	require.NotEmpty(t, fpMissing)

	require.NoError(t, os.WriteFile(oauthPath, []byte("token-v1"), 0o600))
	fpV1 := computeDaemonReloadFingerprint(cfg)
	assert.NotEqual(t, fpMissing, fpV1, "missing -> present must change fingerprint")
	assert.Equal(t, fpV1, computeDaemonReloadFingerprint(cfg), "unchanged bytes must match")

	require.NoError(t, os.WriteFile(oauthPath, []byte("token-v2"), 0o600))
	fpV2 := computeDaemonReloadFingerprint(cfg)
	assert.NotEqual(t, fpV1, fpV2, "token rotation must change fingerprint")
}

func TestWithBeforeSync_ForcesDirtyOnlyWhenChanged(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := config.NewFromData(&config.ConfigData{
		Model:         "claude-sonnet-4-6",
		Engine:        "claude",
		GeminiHomeDir: filepath.Join(tmp, "home"),
		DataDir:       filepath.Join(tmp, "data"),
		CredentialSources: config.CredentialSources{
			OAuth: config.CredentialSource{Disabled: true},
			Codex: config.CredentialSource{Disabled: true},
			Muse:  config.CredentialSource{Disabled: true},
		},
	})
	pool := &fakeDirtyPool{}
	var calls []string
	var shouldChange bool

	reload := CreateReloadConfigFunc(cfg,
		WithBeforeSync(func() bool {
			calls = append(calls, "before")
			return shouldChange
		}),
		WithDirtyPools(pool),
		withSupplier(func(candidate *config.Config) error {
			next := *cfg.Current()
			candidate.Update(&next)
			return nil
		}),
	)

	reload("unchanged")
	assert.Equal(t, []string{"before"}, calls)
	assert.False(t, pool.dirty.Load())

	shouldChange = true
	reload("rotated")
	assert.Equal(t, []string{"before", "before"}, calls)
	assert.True(t, pool.dirty.Load())

	pool.dirty.Store(false)
	shouldChange = false
	reload("steady")
	assert.Equal(t, []string{"before", "before", "before"}, calls)
	assert.False(t, pool.dirty.Load())
}
