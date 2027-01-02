package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/ambient"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/directvoice"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestResolvePoolEffortModels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cur        *config.ConfigData
		wantLow    string
		wantMedium string
	}{
		{
			name:       "nil falls back to agy defaults",
			cur:        nil,
			wantLow:    "gemini-3.8-flash-low",
			wantMedium: "gemini-3.8-flash-medium",
		},
		{
			name:       "agy empty effort models fall back to gemini defaults",
			cur:        &config.ConfigData{Engine: config.EngineAgy, Model: "gemini-4-neon-medium"},
			wantLow:    "gemini-3.8-flash-low",
			wantMedium: "gemini-3.8-flash-medium",
		},
		{
			name:       "codex empty effort models fall back to primary model",
			cur:        &config.ConfigData{Engine: config.EngineCodex, Model: "gpt-6-luna"},
			wantLow:    "gpt-6-luna",
			wantMedium: "gpt-6-luna",
		},
		{
			name:       "explicit effort models are preserved for non-agy engines",
			cur:        &config.ConfigData{Engine: config.EngineCodex, Model: "gpt-6-luna", LowEffortModel: "gpt-5.6-luna", MediumEffortModel: "gpt-6-luna"},
			wantLow:    "gpt-5.6-luna",
			wantMedium: "gpt-6-luna",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotLow, gotMedium := resolvePoolEffortModels(tc.cur)
			assert.Equal(t, tc.wantLow, gotLow)
			assert.Equal(t, tc.wantMedium, gotMedium)
		})
	}
}

func TestUsagePollerControllerAndReloadAdapter(t *testing.T) {
	orig := startUsagePollerFn
	t.Cleanup(func() { startUsagePollerFn = orig })

	var calls []string
	var ctxs []context.Context
	startUsagePollerFn = func(ctx context.Context, _ time.Duration, _ metrics.UsageRunnerFunc, _ func([]byte) error) {
		ctxs = append(ctxs, ctx)
		calls = append(calls, "started")
	}

	ctrl := newUsagePollerController(t.TempDir(), t.TempDir(), nil)
	t.Cleanup(ctrl.Stop)

	ctrl.Sync(t.Context(), nil)
	assert.Empty(t, calls)

	ctrl.Sync(t.Context(), &config.ConfigData{Engine: config.EngineAgy, Model: "gemini-4-neon-medium"})
	require.Len(t, calls, 1)
	assert.NoError(t, ctxs[0].Err())

	// Same engine is a no-op.
	ctrl.Sync(t.Context(), &config.ConfigData{Engine: config.EngineAgy, Model: "gemini-4-neon-high"})
	require.Len(t, calls, 1)
	assert.NoError(t, ctxs[0].Err())

	// Switching engine cancels the previous poller and starts the new one.
	ephem := runner.NewInterchangeablePool(runner.NewUnifiedProcessPool(runner.PoolConfig{
		Engine:        config.EngineAgy,
		Model:         "gemini-4-hydrogen-medium",
		GeminiHomeDir: t.TempDir(),
		Cwd:           t.TempDir(),
	}, nil), runner.InterchangeablePoolConfig{KeyPrefix: "ephemeral:worker"})
	t.Cleanup(func() { _ = ephem.Close() })

	appCfg := config.NewFromData(&config.ConfigData{Engine: config.EngineCodex, Model: "gpt-6-luna"})
	adapter := poolReloadAdapter{appCfg: appCfg, ephemeral: ephem, syncUsageFn: func(cur *config.ConfigData) {
		ctrl.Sync(t.Context(), cur)
	}}
	adapter.MarkDirty()

	require.Len(t, calls, 2)
	assert.ErrorIs(t, ctxs[0].Err(), context.Canceled)
	assert.NoError(t, ctxs[1].Err())
	assert.Equal(t, config.EngineCodex, ephem.Underlying().Engine())
	assert.Equal(t, "gpt-6-luna", ephem.Model())

	var nilCtrl *usagePollerController
	nilCtrl.Sync(t.Context(), &config.ConfigData{Engine: config.EngineCodex})
	nilCtrl.Stop()

	ctrl.Stop()
	assert.ErrorIs(t, ctxs[1].Err(), context.Canceled)

	syncFn, stopFn := startManagedUsagePoller(t.Context(), &config.ConfigData{Engine: config.EngineCodex}, agentPoolsBundle{
		ephemeralHome: t.TempDir(),
		discordHome:   t.TempDir(),
	})
	require.Len(t, calls, 3)
	syncFn(&config.ConfigData{Engine: config.EngineAgy})
	require.Len(t, calls, 4)
	assert.ErrorIs(t, ctxs[2].Err(), context.Canceled)
	stopFn()
	assert.ErrorIs(t, ctxs[3].Err(), context.Canceled)
}

func TestStartUsagePoller_ResolvesHarnessBin(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mock-muse.sh")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\necho '{\"allowance\":{\"window\":{\"resetsAtMs\":1795037083000,\"usedPercent\":10}}}'\n"), 0o755))

	var resolvedInputs []string
	oldResolve := resolveHarnessBinFn
	resolveHarnessBinFn = func(bin string) string {
		resolvedInputs = append(resolvedInputs, bin)
		return script
	}
	t.Cleanup(func() { resolveHarnessBinFn = oldResolve })

	var gotRunner metrics.UsageRunnerFunc
	oldStarter := startUsagePollerFn
	startUsagePollerFn = func(_ context.Context, _ time.Duration, run metrics.UsageRunnerFunc, _ func([]byte) error) {
		gotRunner = run
	}
	t.Cleanup(func() { startUsagePollerFn = oldStarter })

	tests := []struct {
		name      string
		cur       *config.ConfigData
		wantInput string
	}{
		{name: "muse empty bin defaults before resolve", cur: &config.ConfigData{Engine: config.EngineMuse}, wantInput: "muse"},
		{name: "muse whitespace bin defaults before resolve", cur: &config.ConfigData{Engine: config.EngineMuse, MuseBin: "  "}, wantInput: "muse"},
		{name: "muse bare bin resolves", cur: &config.ConfigData{Engine: config.EngineMuse, MuseBin: "muse"}, wantInput: "muse"},
		{name: "agy empty bin defaults before resolve", cur: &config.ConfigData{Engine: config.EngineAgy}, wantInput: "agy"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolvedInputs = nil
			gotRunner = nil
			startUsagePollerWithSync(context.Background(), tc.cur, t.TempDir(), t.TempDir(), nil, nil)
			assert.Equal(t, []string{tc.wantInput}, resolvedInputs)
			require.NotNil(t, gotRunner)
			out, err := gotRunner(context.Background())
			require.NoError(t, err)
			assert.Contains(t, string(out), "allowance")
		})
	}
}

func TestDynamicVoicePool_HotReloadBetweenCLIAndDirect(t *testing.T) {
	t.Parallel()

	subTmp := t.TempDir()
	initial := &config.ConfigData{
		Engine:         config.EngineAgy,
		DataDir:        subTmp + "/data",
		Model:          "gemini-4-neon-medium",
		LowEffortModel: "gemini-3.8-flash-low",
		Voice: config.VoiceConfig{
			Engine: config.EngineAgy,
		},
	}
	appCfg := config.NewFromData(initial)
	sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
	ambientResolver := ambient.NewResolver(appCfg)
	spawner := &recordingSpawner{}

	bundle := initializeAgentPools(appCfg, initial, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, spawner, ambientResolver)
	require.NotNil(t, bundle.voicePool)
	t.Cleanup(func() {
		for _, p := range bundle.allPools {
			_ = p.Close()
		}
	})

	require.NotNil(t, bundle.voicePool.Underlying())
	assert.Equal(t, config.EngineAgy, bundle.voicePool.Underlying().Engine())
	assert.Equal(t, "gemini-3.8-flash-low", bundle.voicePool.Model())

	// Reload to direct without an API key retains the LKGP CLI pool untouched.
	noKey := &config.ConfigData{
		Engine:         config.EngineAgy,
		DataDir:        subTmp + "/data",
		Model:          "gemini-4-neon-medium",
		LowEffortModel: "gemini-3.8-flash-low",
		Voice: config.VoiceConfig{
			Engine: config.EngineDirect,
		},
	}
	appCfg.Update(noKey)
	bundle.voicePool.MarkDirty()
	require.NotNil(t, bundle.voicePool.Underlying())
	assert.Equal(t, config.EngineAgy, bundle.voicePool.Underlying().Engine())

	// Reload to direct with an API key hot-swaps to directvoice.Pool.
	directCfg := &config.ConfigData{
		Engine:         config.EngineAgy,
		DataDir:        subTmp + "/data",
		Model:          "gemini-4-neon-medium",
		LowEffortModel: "gemini-3.8-flash-low",
		HarnessAPIKey:  "test-hot-reload-key",
		Voice: config.VoiceConfig{
			Engine: config.EngineDirect,
		},
	}
	appCfg.Update(directCfg)
	bundle.voicePool.MarkDirty()
	assert.Nil(t, bundle.voicePool.Underlying())
	assert.Equal(t, "gemini-3.5-flash-lite", bundle.voicePool.Model())
	lease, err := bundle.voicePool.AcquireLease(t.Context(), "kiosk-reload")
	require.NoError(t, err)
	assert.Equal(t, "direct-kiosk-reload", lease.SessionID())
	assert.NoError(t, lease.Release())

	// Reload back to CLI hot-swaps back to UnifiedProcessPool.
	cliCfg := &config.ConfigData{
		Engine:         config.EngineAgy,
		DataDir:        subTmp + "/data",
		Model:          "gemini-4-neon-medium",
		LowEffortModel: "gemini-3.8-flash-low",
		Voice: config.VoiceConfig{
			Engine: config.EngineAgy,
			Model:  "gemini-3.8-flash-voice",
		},
	}
	appCfg.Update(cliCfg)
	bundle.voicePool.MarkDirty()
	require.NotNil(t, bundle.voicePool.Underlying())
	assert.Equal(t, config.EngineAgy, bundle.voicePool.Underlying().Engine())
	assert.Equal(t, "gemini-3.8-flash-voice", bundle.voicePool.Model())
}

func TestInitializeAgentPools_DirectVoiceConfiguration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		harnessAPIKey string
		apiKey        string
		voiceModel    string
		thinkingLevel string
		allowedTools  []string
		wantModel     string
		wantTarget    string
	}{
		{
			name:          "uses harness api key and default model when unspecified",
			harnessAPIKey: "test-harness-key",
			wantModel:     "gemini-3.5-flash-lite",
			wantTarget:    "kiosk-kitchen",
		},
		{
			name:          "falls back to api key and preserves explicit model and thinking level",
			apiKey:        "test-fallback-key",
			voiceModel:    "gemini-3.5-flash-lite-custom",
			thinkingLevel: "low",
			allowedTools:  []string{"get_time"},
			wantModel:     "gemini-3.5-flash-lite-custom",
			wantTarget:    "kiosk-office",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subTmp := t.TempDir()
			cur := &config.ConfigData{
				Engine:         config.EngineAgy,
				DataDir:        subTmp + "/data",
				Model:          "gemini-4-neon-medium",
				LowEffortModel: "gemini-3.8-flash-low",
				HarnessAPIKey:  tc.harnessAPIKey,
				APIKey:         tc.apiKey,
				Voice: config.VoiceConfig{
					Engine:        config.EngineDirect,
					Model:         tc.voiceModel,
					ThinkingLevel: tc.thinkingLevel,
					AllowedTools:  tc.allowedTools,
				},
			}
			appCfg := config.NewFromData(cur)
			sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
			ambientResolver := ambient.NewResolver(appCfg)
			cfg := Config{HealthPort: "4028", AgentName: "aerial"}

			bundle := initializeAgentPools(appCfg, cur, cfg, sessionMgr, &recordingSpawner{}, ambientResolver)
			require.NotNil(t, bundle.voicePool)
			t.Cleanup(func() { _ = bundle.voicePool.Close() })

			assert.Nil(t, bundle.voicePool.Underlying())
			assert.Equal(t, tc.wantModel, bundle.voicePool.Model())

			lease, err := bundle.voicePool.AcquireLease(t.Context(), tc.wantTarget)
			require.NoError(t, err)
			assert.Equal(t, "direct-"+tc.wantTarget, lease.SessionID())
			assert.NoError(t, lease.Release())
		})
	}
}

func TestMakeVoicePoolFactory_DirectTypeAndMissingKeyError(t *testing.T) {
	t.Parallel()

	basePoolCfg := func(src *config.ConfigData, home, model string, prewarmed []string) runner.PoolConfig {
		return runner.PoolConfig{Engine: src.GetEngine(), GeminiHomeDir: home, Model: model, PrewarmedTargets: prewarmed}
	}

	okCfg := &config.ConfigData{
		HarnessAPIKey: "test-secret-key-value",
		Voice: config.VoiceConfig{
			Engine: config.EngineDirect,
		},
	}
	factory := makeVoicePoolFactory(config.NewFromData(okCfg), okCfg, t.TempDir(), basePoolCfg, &recordingSpawner{}, nil)
	pool, fp, err := factory()
	require.NoError(t, err)
	require.IsType(t, (*directvoice.Pool)(nil), pool)
	assert.Contains(t, fp, "direct|model=gemini-3.5-flash-lite|")
	assert.NotContains(t, fp, "test-secret-key-value")
	assert.Equal(t, []string{"/share/aerial", "/share/aerial-config"}, defaultDirectVoiceRuleDirs)
	require.NoError(t, pool.Close())

	missingKeyCfg := &config.ConfigData{
		Voice: config.VoiceConfig{
			Engine: config.EngineDirect,
		},
	}
	missingKeyFactory := makeVoicePoolFactory(config.NewFromData(missingKeyCfg), missingKeyCfg, t.TempDir(), basePoolCfg, &recordingSpawner{}, nil)
	pool, fp, err = missingKeyFactory()
	assert.Nil(t, pool)
	assert.Empty(t, fp)
	require.Error(t, err)

	nilCfgFactory := makeVoicePoolFactory(nil, nil, t.TempDir(), basePoolCfg, &recordingSpawner{}, nil)
	pool, fp, err = nilCfgFactory()
	assert.Nil(t, pool)
	assert.Empty(t, fp)
	require.Error(t, err)
}

func TestExtractVoiceMCPServersAndFingerprints(t *testing.T) {
	t.Parallel()

	assert.Nil(t, extractVoiceMCPServers(nil))

	cur := &config.ConfigData{
		McpServers: config.TargetMcpConfig{
			Common: map[string]json.RawMessage{
				"zebra":   json.RawMessage(`{"serverUrl":"http://zebra.local/mcp"}`),
				"alpha":   json.RawMessage(`{"serverUrl":"http://common-alpha.local/mcp","headers":{"X-Env":"common"}}`),
				"invalid": json.RawMessage(`{not-json`),
				"blank":   json.RawMessage(`{"serverUrl":"   "}`),
			},
			Discord: map[string]json.RawMessage{
				"discord-only": json.RawMessage(`{"serverUrl":"http://discord.local/mcp"}`),
			},
			Voice: map[string]json.RawMessage{
				"alpha": json.RawMessage(`{"serverUrl":" http://voice-alpha.local/mcp ","headers":{"X-Env":"voice"}}`),
				"beta":  json.RawMessage(`{"serverUrl":"http://beta.local/mcp"}`),
			},
		},
	}

	got := extractVoiceMCPServers(cur)
	require.Len(t, got, 3)
	assert.Equal(t, "alpha", got[0].Name)
	assert.Equal(t, "http://voice-alpha.local/mcp", got[0].ServerURL)
	assert.Equal(t, map[string]string{"X-Env": "voice"}, got[0].Headers)
	assert.Equal(t, "beta", got[1].Name)
	assert.Equal(t, "zebra", got[2].Name)

	var tracker credentialRevisionTracker
	rev1 := tracker.revision("test-key-1")
	assert.Equal(t, uint64(1), rev1)
	assert.Equal(t, rev1, tracker.revision("test-key-1"))
	rev2 := tracker.revision("test-key-2")
	assert.Equal(t, uint64(2), rev2)
	assert.Equal(t, uint64(3), tracker.revision("test-key-1"))

	fpAll := directVoiceFingerprint("gemini-3.5-flash-lite", "minimal", rev1, nil, got)
	fpEmpty := directVoiceFingerprint("gemini-3.5-flash-lite", "minimal", rev1, []string{}, got)
	fpSortedA := directVoiceFingerprint("gemini-3.5-flash-lite", "minimal", rev1, []string{"b", "a"}, got)
	fpSortedB := directVoiceFingerprint("gemini-3.5-flash-lite", "minimal", rev1, []string{"a", "b"}, got)
	fpDiffKey := directVoiceFingerprint("gemini-3.5-flash-lite", "minimal", rev2, nil, got)

	assert.NotEqual(t, fpAll, fpEmpty)
	assert.Equal(t, fpSortedA, fpSortedB)
	assert.NotEqual(t, fpAll, fpDiffKey)
	assert.Contains(t, fpAll, "key_rev=1")
	assert.NotContains(t, fpAll, "test-key-1")

	cliFP := cliVoiceFingerprint("agy", "gemini-3.8-flash-low", "/data/runtimes/voice", []string{"kiosk-1", "kiosk-2"})
	assert.Equal(t, "cli|engine=agy|model=gemini-3.8-flash-low|home=/data/runtimes/voice|prewarmed=kiosk-1,kiosk-2", cliFP)
}

func TestPoolReloadAdapter_ResizesEphemeralPool(t *testing.T) {
	t.Parallel()

	growTests := []struct {
		name           string
		initialWorkers int
		nextWorkers    int
		wantWorkers    []string
	}{
		{
			name:           "grow from 1 to 3 on reload",
			initialWorkers: 1,
			nextWorkers:    3,
			wantWorkers:    []string{"ephemeral:worker-0", "ephemeral:worker-1", "ephemeral:worker-2"},
		},
		{
			name:           "grow from 0 to 2 on reload",
			initialWorkers: 0,
			nextWorkers:    2,
			wantWorkers:    []string{"ephemeral:worker-0", "ephemeral:worker-1"},
		},
	}

	for _, tc := range growTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subTmp := t.TempDir()
			cur := &config.ConfigData{
				Engine:           config.EngineAgy,
				DataDir:          subTmp + "/data",
				Model:            "gemini-3.6-flash-low",
				LowEffortModel:   "gemini-3.8-flash-low",
				EphemeralWorkers: tc.initialWorkers,
			}
			appCfg := config.NewFromData(cur)
			sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
			ambientResolver := ambient.NewResolver(appCfg)
			spawner := &recordingSpawner{}

			bundle := initializeAgentPools(appCfg, cur, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, spawner, ambientResolver)
			require.NotNil(t, bundle.ephemeralPool)
			t.Cleanup(func() { _ = bundle.ephemeralPool.Close() })

			next := *cur
			next.EphemeralWorkers = tc.nextWorkers
			appCfg.Update(&next)

			adapter := poolReloadAdapter{appCfg: appCfg, ephemeral: bundle.ephemeralPool}
			adapter.MarkDirty()

			require.Eventually(t, func() bool {
				spawner.mu.Lock()
				defer spawner.mu.Unlock()
				return len(spawner.calls) >= len(tc.wantWorkers)
			}, 5*time.Second, 10*time.Millisecond, "expected reloaded pool to prewarm %v", tc.wantWorkers)
			require.NoError(t, bundle.ephemeralPool.Close())

			spawner.mu.Lock()
			gotIDs := make([]string, 0, len(spawner.calls))
			for _, call := range spawner.calls {
				gotIDs = append(gotIDs, call.ThreadID)
			}
			spawner.mu.Unlock()
			assert.ElementsMatch(t, tc.wantWorkers, gotIDs)
		})
	}
}

type gatedErrorSpawner struct {
	mu          sync.Mutex
	calls       []string
	arrived     chan struct{}
	release     chan struct{}
	releaseOnce sync.Once
}

func (s *gatedErrorSpawner) Spawn(_ context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	s.mu.Lock()
	s.calls = append(s.calls, cfg.ThreadID)
	s.mu.Unlock()
	if s.arrived != nil {
		s.arrived <- struct{}{}
	}
	if s.release != nil {
		<-s.release
	}
	return nil, nil, nil, nil, errors.New("gated spawner stop")
}

func TestPoolReloadAdapter_ShrinksEphemeralPool(t *testing.T) {
	t.Parallel()

	t.Run("shrink from 2 to 0 routes acquire to on-demand", func(t *testing.T) {
		t.Parallel()
		subTmp := t.TempDir()
		cur := &config.ConfigData{
			Engine:           config.EngineAgy,
			DataDir:          subTmp + "/data",
			Model:            "gemini-3.6-flash-low",
			LowEffortModel:   "gemini-3.8-flash-low",
			EphemeralWorkers: 2,
		}
		appCfg := config.NewFromData(cur)
		sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
		ambientResolver := ambient.NewResolver(appCfg)
		spawner := &recordingSpawner{}

		bundle := initializeAgentPools(appCfg, cur, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, spawner, ambientResolver)
		require.NotNil(t, bundle.ephemeralPool)
		t.Cleanup(func() { _ = bundle.ephemeralPool.Close() })

		next := *cur
		next.EphemeralWorkers = 0
		appCfg.Update(&next)

		adapter := poolReloadAdapter{appCfg: appCfg, ephemeral: bundle.ephemeralPool}
		adapter.MarkDirty()

		_, err := bundle.ephemeralPool.AcquireLease(context.Background(), "probe")
		require.Error(t, err)
		require.NoError(t, bundle.ephemeralPool.Close())

		spawner.mu.Lock()
		gotIDs := make([]string, 0, len(spawner.calls))
		for _, call := range spawner.calls {
			gotIDs = append(gotIDs, call.ThreadID)
		}
		spawner.mu.Unlock()
		assert.Contains(t, gotIDs, "ephemeral:worker-ondemand-1")
		assert.NotContains(t, gotIDs, "ephemeral:worker-0")
		assert.NotContains(t, gotIDs, "ephemeral:worker-1")
	})

	t.Run("shrink from 3 to 1 overflows second concurrent acquire", func(t *testing.T) {
		t.Parallel()
		subTmp := t.TempDir()
		cur := &config.ConfigData{
			Engine:           config.EngineAgy,
			DataDir:          subTmp + "/data",
			Model:            "gemini-3.6-flash-low",
			LowEffortModel:   "gemini-3.8-flash-low",
			EphemeralWorkers: 3,
		}
		appCfg := config.NewFromData(cur)
		sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
		ambientResolver := ambient.NewResolver(appCfg)
		spawner := &gatedErrorSpawner{
			arrived: make(chan struct{}, 4),
			release: make(chan struct{}),
		}
		t.Cleanup(func() { spawner.releaseOnce.Do(func() { close(spawner.release) }) })

		bundle := initializeAgentPools(appCfg, cur, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, spawner, ambientResolver)
		require.NotNil(t, bundle.ephemeralPool)
		t.Cleanup(func() { _ = bundle.ephemeralPool.Close() })

		next := *cur
		next.EphemeralWorkers = 1
		appCfg.Update(&next)

		adapter := poolReloadAdapter{appCfg: appCfg, ephemeral: bundle.ephemeralPool}
		adapter.MarkDirty()

		// Wait for MarkDirty's rewarm of worker-0 to block in Spawn, then issue two
		// concurrent acquires: on a 1-worker pool probe-1 takes worker-0 (waiting on
		// its target lock) and probe-2 overflows to ondemand-1; without resizing,
		// probe-2 would take worker-1 instead.
		select {
		case <-spawner.arrived:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "timed out waiting for worker-0 rewarm to start")
		}

		errCh := make(chan error, 2)
		for _, target := range []string{"probe-1", "probe-2"} {
			go func(tgt string) {
				_, acqErr := bundle.ephemeralPool.AcquireLease(context.Background(), tgt)
				errCh <- acqErr
			}(target)
		}
		select {
		case <-spawner.arrived:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "timed out waiting for overflow acquire to reach spawner")
		}

		// Release all blocked spawns and wait for both acquires to return errors.
		spawner.releaseOnce.Do(func() { close(spawner.release) })
		for range 2 {
			select {
			case err := <-errCh:
				require.Error(t, err)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "timed out waiting for concurrent acquire to return")
			}
		}
		require.NoError(t, bundle.ephemeralPool.Close())

		spawner.mu.Lock()
		gotIDs := append([]string(nil), spawner.calls...)
		spawner.mu.Unlock()
		assert.Contains(t, gotIDs, "ephemeral:worker-0")
		assert.Contains(t, gotIDs, "ephemeral:worker-ondemand-1")
		assert.NotContains(t, gotIDs, "ephemeral:worker-1")
		assert.NotContains(t, gotIDs, "ephemeral:worker-2")
	})
}
