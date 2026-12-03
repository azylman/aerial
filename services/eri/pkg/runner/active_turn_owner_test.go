package runner

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func envValue(env []string, key string) string {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, key+"="); ok {
			return v
		}
	}
	return ""
}

// TestUnifiedProcessPool_LeaseActiveTurnMatchesDaemonEnv proves the key the worker registers
// (the lease's ActiveTurn) is the ERI_DAEMON_ID the daemon's MCP calls and hooks carry.
func TestUnifiedProcessPool_LeaseActiveTurnMatchesDaemonEnv(t *testing.T) {
	tests := []struct {
		name         string
		proxyPort    string
		interchanged bool
		wantHookEnv  string
	}{
		{name: "tracing enabled exports daemon id and hook endpoint", proxyPort: "8080", wantHookEnv: "http://127.0.0.1:8080/internal/mcp-proxy/announce"},
		{name: "interchangeable lease forwards the worker daemon", proxyPort: "9090", interchanged: true, wantHookEnv: "http://127.0.0.1:9090/internal/mcp-proxy/announce"},
		{name: "tracing disabled exports neither"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setTurnSATokenSrc(t, "token")
			var mu sync.Mutex
			var firstEnv []string
			home := filepath.Join(t.TempDir(), "runtimes", "discord")
			first := NewUnifiedProcessPool(PoolConfig{GeminiHomeDir: home, MCPProxyPort: tc.proxyPort}, newPipeMockSpawner(pipeMockSpawnerOpts{onSpawn: func(cfg DaemonConfig) {
				mu.Lock()
				defer mu.Unlock()
				firstEnv = cfg.Env
			}}))
			second := NewUnifiedProcessPool(PoolConfig{GeminiHomeDir: home, MCPProxyPort: tc.proxyPort}, newPipeMockSpawner(pipeMockSpawnerOpts{}))
			defer first.Close()
			defer second.Close()

			var pool AgentPool = first
			if tc.interchanged {
				pool = NewInterchangeablePool(first, InterchangeablePoolConfig{WorkerCount: 1, KeyPrefix: "discord:worker"})
			}
			lease, err := pool.AcquireLease(context.Background(), "discord-1")
			require.NoError(t, err, "AcquireLease")
			turn := requireType[ActiveTurnOwner](t, lease).ActiveTurn()
			require.NoError(t, lease.Release(), "lease.Release")
			other, err := second.AcquireLease(context.Background(), "discord-1")
			require.NoError(t, err, "AcquireLease second pool")
			otherTurn := requireType[ActiveTurnOwner](t, other).ActiveTurn()
			require.NoError(t, other.Release(), "other.Release")

			assert.Equal(t, "discord", turn.Target, "turns = %+v, %+v", turn, otherTurn)
			assert.NotEmpty(t, turn.DaemonID, "turns = %+v, %+v", turn, otherTurn)
			assert.NotEqual(t, otherTurn.DaemonID, turn.DaemonID, "want distinct daemon ids")
			mu.Lock()
			defer mu.Unlock()
			wantID := ""
			if tc.proxyPort != "" {
				wantID = turn.DaemonID
			}
			assert.Equal(t, wantID, envValue(firstEnv, "ERI_DAEMON_ID"), "ERI_DAEMON_ID")
			assert.Equal(t, tc.wantHookEnv, envValue(firstEnv, "ERI_HOOK_ENDPOINT"), "ERI_HOOK_ENDPOINT")
		})
	}
}
