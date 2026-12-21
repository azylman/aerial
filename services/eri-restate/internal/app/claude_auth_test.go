package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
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
	oldStarter := startUsagePollerFn
	startUsagePollerFn = func(_ context.Context, _ time.Duration, run metrics.UsageRunnerFunc, _ func([]byte) error) {
		gotRunner = run
	}
	defer func() { startUsagePollerFn = oldStarter }()

	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	dataDir := t.TempDir()
	credsPath := filepath.Join(dataDir, "claude", ".credentials.json")
	startUsagePollerWithSync(t.Context(), &config.ConfigData{Engine: config.EngineClaude, DataDir: dataDir}, t.TempDir(), t.TempDir(), nil, func() {
		require.NoError(t, os.MkdirAll(credsPath, 0o755))
	})
	require.NotNil(t, gotRunner)
	// If the hook ran after reading credentials, this would fail with "claude oauth token is unavailable".
	_, err := gotRunner(t.Context())
	require.ErrorContains(t, err, "read claude credentials file")
}
