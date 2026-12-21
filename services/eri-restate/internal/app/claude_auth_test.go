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
)

func TestClaudeCredentialsSyncAndPrePollHook(t *testing.T) {
	// Nil / non-positive interval returns safe no-op stop func.
	startClaudeCredentialsSync(t.Context(), nil, time.Second)()
	startClaudeCredentialsSync(t.Context(), func() {}, 0)()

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
	oldStarter := startUsagePollerFn
	startUsagePollerFn = func(_ context.Context, _ time.Duration, run metrics.UsageRunnerFunc, _ func([]byte) error) {
		gotRunner = run
	}
	defer func() { startUsagePollerFn = oldStarter }()

	dataDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "claude", ".credentials.json"), 0o755))
	synced := false
	startUsagePollerWithSync(t.Context(), &config.ConfigData{Engine: config.EngineClaude, DataDir: dataDir}, t.TempDir(), t.TempDir(), nil, func() {
		synced = true
	})
	require.NotNil(t, gotRunner)
	_, err := gotRunner(t.Context())
	require.Error(t, err)
	assert.True(t, synced)
}
