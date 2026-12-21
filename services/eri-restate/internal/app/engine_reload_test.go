package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/runner"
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
			startUsagePoller(context.Background(), tc.cur, t.TempDir(), t.TempDir(), nil)
			assert.Equal(t, []string{tc.wantInput}, resolvedInputs)
			require.NotNil(t, gotRunner)
			out, err := gotRunner(context.Background())
			require.NoError(t, err)
			assert.Contains(t, string(out), "allowance")
		})
	}
}
