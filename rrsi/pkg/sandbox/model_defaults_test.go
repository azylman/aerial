package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

func TestResolveEngineModel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		engine string
		model  string
		want   string
	}{
		{
			name:   "muse defaults to spark contributor",
			engine: "muse",
			model:  "",
			want:   "muse-spark-1.3-contributor",
		},
		{
			name:   "muse trims whitespace and ignores case",
			engine: " MUSE ",
			model:  "   ",
			want:   "muse-spark-1.3-contributor",
		},
		{
			name:   "muse respects explicit model override",
			engine: "muse",
			model:  " muse-wonder-1.0-contributor ",
			want:   "muse-wonder-1.0-contributor",
		},
		{
			name:   "non-muse engines keep empty default",
			engine: "claude",
			model:  "",
			want:   "",
		},
		{
			name:   "non-muse engines keep explicit override",
			engine: "codex",
			model:  "gpt-6.2-sol",
			want:   "gpt-6.2-sol",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, resolveEngineModel(tc.engine, tc.model))
		})
	}
}

func TestRunInner_MuseDefaultModel(t *testing.T) {
	t.Parallel()

	ws, homeDir, dataDir := t.TempDir(), t.TempDir(), t.TempDir()
	var gotPoolCfg runner.PoolConfig
	res, err := RunInner(t.Context(), InnerConfig{
		Engine:       "muse",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		OutputDir:    ws,
		ShareDir:     t.TempDir(),
		HomeDir:      homeDir,
		DataDir:      dataDir,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) { return &fakeSyncer{}, nil },
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			gotPoolCfg = cfg
			return &fakePoolRunner{res: &runner.TurnResult{Response: "ok"}}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	require.NoError(t, err)
	assert.Equal(t, 0, res.ExitCode)
	assert.Equal(t, "muse-spark-1.3-contributor", res.Model)
	assert.Equal(t, "muse-spark-1.3-contributor", gotPoolCfg.Model)
	assert.Equal(t, "muse-spark-1.3-contributor", gotPoolCfg.DefaultModel)
}

func TestRunTrial_MuseDefaultModel(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "requirements.md")
	require.NoError(t, os.WriteFile(specFile, []byte("# Spec"), 0o644))

	outDir := filepath.Join(t.TempDir(), "trial-out")
	var capturedBwrap []string
	res, err := RunTrial(t.Context(), TrialConfig{
		Engine:          "muse",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, args []string) (int, error) {
			capturedBwrap = args
			return 0, nil
		},
		Now: func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) },
	})
	require.NoError(t, err)
	assert.Contains(t, strings.Join(capturedBwrap, " "), "--model muse-spark-1.3-contributor")
	assert.Equal(t, "muse-spark-1.3-contributor", res.Model)
}
