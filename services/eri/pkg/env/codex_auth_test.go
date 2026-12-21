package env

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func TestParseCodexAuthRefreshInvalidInputs(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`not-json`,
		`{}`,
		`{"last_refresh":"   "}`,
		`{"last_refresh":"not-a-timestamp"}`,
	} {
		_, ok := parseCodexAuthRefresh([]byte(raw))
		require.False(t, ok, "parseCodexAuthRefresh(%q) = ok, want false", raw)
	}
}

func TestPromoteNewerCodexAuthSelectsNewestAndHandlesWriteErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	canonicalAuth := filepath.Join(dir, "canonical", "auth.json")
	badJSON := writeTestFile(t, filepath.Join(dir, "bad.json"), `not-json`)
	midPath := writeTestFile(t, filepath.Join(dir, "mid.json"), `{"last_refresh":"2026-12-01T11:00:00Z","rev":"mid"}`)
	newestPayload := `{"last_refresh":"2026-12-01T13:00:00Z","rev":"newest"}`
	newestPath := writeTestFile(t, filepath.Join(dir, "newest.json"), newestPayload)

	// Missing canonical file: skips empty, self, and unparseable candidates; picks newest.
	require.NoError(t, PromoteNewerCodexAuth(canonicalAuth, "", canonicalAuth, badJSON, midPath, newestPath), "PromoteNewerCodexAuth()")
	got, err := os.ReadFile(canonicalAuth)
	require.NoError(t, err, "read canonical auth.json")
	require.Equal(t, newestPayload, string(got), "canonical auth.json")

	// Blocked parent directory returns an error from writeCodexAuthAtomic.
	blocker := writeTestFile(t, filepath.Join(dir, "blocker"), "file")
	require.Error(t, PromoteNewerCodexAuth(filepath.Join(blocker, "auth.json"), newestPath), "expected error when canonical dir is blocked by a file")

	// Read-only canonical directory returns an error from CreateTemp.
	roDir := filepath.Join(dir, "ro")
	require.NoError(t, os.MkdirAll(roDir, 0o500), "mkdir roDir")
	t.Cleanup(func() {
		assert.NoError(t, os.Chmod(roDir, 0o700), "restore roDir perms")
	})
	require.Error(t, PromoteNewerCodexAuth(filepath.Join(roDir, "auth.json"), newestPath), "expected error when canonical dir is read-only")

	// Non-empty directory at canonical auth.json returns an error from os.Rename.
	dirTarget := filepath.Join(dir, "rename-fail", "auth.json")
	require.NoError(t, os.MkdirAll(filepath.Join(dirTarget, "nested"), 0o755), "mkdir nested dirTarget")
	require.Error(t, PromoteNewerCodexAuth(dirTarget, newestPath), "expected error when canonical auth.json is a non-empty directory")

	// provisionCodexAuthState propagates promoteNewerCodexAuth errors.
	homeDir, dataDir := t.TempDir(), t.TempDir()
	sharedDir := filepath.Join(dataDir, "codex-auth")
	require.NoError(t, os.MkdirAll(filepath.Join(sharedDir, "auth.json", "nested"), 0o755), "mkdir blocked shared auth.json")
	writeTestFile(t, filepath.Join(homeDir, ".codex", "auth.json"), newestPayload)
	p := newDisabledProvisioner(t, homeDir, dataDir)
	require.Error(t, p.provisionCodexAuthState(), "expected provisionCodexAuthState error when promoteNewerCodexAuth fails")
}

func TestProvisionClaudeAuthState(t *testing.T) {
	t.Parallel()
	seedJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-seed","refreshToken":"sk-ant-ort01-seed","expiresAt":1000}}`
	refreshedJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-refreshed","refreshToken":"sk-ant-ort01-refreshed","expiresAt":2000}}`

	// Nil receiver is safe.
	var nilProv *Provisioner
	assert.Nil(t, nilProv.WithClaudeAuthJSON(seedJSON))
	require.NoError(t, nilProv.provisionClaudeAuthState())

	homeDir, dataDir := t.TempDir(), t.TempDir()
	p := newDisabledProvisioner(t, homeDir, dataDir)

	// Legacy raw bearer token or invalid JSON is a safe no-op.
	p.WithClaudeAuthJSON("sk-ant-oat01-raw")
	require.NoError(t, p.provisionClaudeAuthState())
	_, err := os.Stat(filepath.Join(dataDir, "claude", ".credentials.json"))
	assert.True(t, os.IsNotExist(err))

	p.WithClaudeAuthJSON(`{"claudeAiOauth":{}}`)
	require.NoError(t, p.provisionClaudeAuthState())
	_, err = os.Stat(filepath.Join(dataDir, "claude", ".credentials.json"))
	assert.True(t, os.IsNotExist(err))

	// Full credentials JSON seeds canonical file and symlinks to primary + all runtimes.
	p.WithClaudeAuthJSON(seedJSON)
	require.NoError(t, p.provisionClaudeAuthState())
	canonical := filepath.Join(dataDir, "claude", ".credentials.json")
	got, err := os.ReadFile(canonical)
	require.NoError(t, err)
	assert.Equal(t, seedJSON, string(got))
	for _, target := range allRuntimeTargets {
		rtCreds := filepath.Join(p.runtimeHomeDir(target), ".claude", ".credentials.json")
		gotRT, readErr := os.ReadFile(rtCreds)
		require.NoError(t, readErr)
		assert.Equal(t, seedJSON, string(gotRT))
	}

	// Simulate Claude replacing the discord runtime symlink with a refreshed regular file,
	// and an even newer regular file in ephemeral to verify newest-expiry selection.
	newerJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-newest","refreshToken":"sk-ant-ort01-newest","expiresAt":3000}}`
	discordCreds := filepath.Join(p.runtimeHomeDir(TargetDiscord), ".claude", ".credentials.json")
	require.NoError(t, os.Remove(discordCreds))
	writeTestFile(t, discordCreds, refreshedJSON)
	ephemCreds := filepath.Join(p.runtimeHomeDir(TargetEphemeral), ".claude", ".credentials.json")
	require.NoError(t, os.Remove(ephemCreds))
	writeTestFile(t, ephemCreds, newerJSON)
	// Also place an older invalid candidate in voice to exercise skip branches.
	voiceCreds := filepath.Join(p.runtimeHomeDir(TargetVoice), ".claude", ".credentials.json")
	require.NoError(t, os.Remove(voiceCreds))
	writeTestFile(t, voiceCreds, `not-json`)

	require.NoError(t, p.SyncRefreshedClaudeCredentials())
	gotAfter, err := os.ReadFile(canonical)
	require.NoError(t, err)
	assert.Equal(t, newerJSON, string(gotAfter))
	// All runtimes are re-symlinked to the persistent canonical file immediately.
	for _, target := range allRuntimeTargets {
		rtCreds := filepath.Join(p.runtimeHomeDir(target), ".claude", ".credentials.json")
		targetPath, linkErr := os.Readlink(rtCreds)
		require.NoError(t, linkErr)
		assert.Equal(t, canonical, targetPath)
	}

	// Wipe /data/runtimes and re-run Sync: the refreshed token must persist
	// when the seed secret has not changed, and a new seed secret must override it.
	require.NoError(t, os.RemoveAll(filepath.Join(dataDir, "runtimes")))
	require.NoError(t, p.provisionClaudeAuthState())
	gotAfterWipe, err := os.ReadFile(canonical)
	require.NoError(t, err)
	assert.Equal(t, newerJSON, string(gotAfterWipe))

	resigninJSON := `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-resignin","refreshToken":"sk-ant-ort01-resignin","expiresAt":4000}}`
	p.WithClaudeAuthJSON(resigninJSON)
	require.NoError(t, p.provisionClaudeAuthState())
	gotResignin, err := os.ReadFile(canonical)
	require.NoError(t, err)
	assert.Equal(t, resigninJSON, string(gotResignin))

	// A stale regular file in a runtime is re-linked to canonical without overwriting it.
	staleDiscord := filepath.Join(p.runtimeHomeDir(TargetDiscord), ".claude", ".credentials.json")
	require.NoError(t, os.Remove(staleDiscord))
	writeTestFile(t, staleDiscord, seedJSON)
	require.NoError(t, p.SyncRefreshedClaudeCredentials())
	linkAfter, err := os.Readlink(staleDiscord)
	require.NoError(t, err)
	assert.Equal(t, canonical, linkAfter)
	gotStillFresh, err := os.ReadFile(canonical)
	require.NoError(t, err)
	assert.Equal(t, resigninJSON, string(gotStillFresh))

	// Seed error when canonical directory is blocked by a nested directory.
	badDir, badHome := t.TempDir(), t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(badDir, "claude", ".credentials.json", "nested"), 0o755))
	writeTestFile(t, filepath.Join(badHome, ".claude", ".credentials.json"), refreshedJSON)
	badP := newDisabledProvisioner(t, badHome, badDir).WithClaudeAuthJSON(seedJSON)
	require.Error(t, badP.provisionClaudeAuthState())
	require.Error(t, badP.SyncRefreshedClaudeCredentials())

	// Sync error propagation when claude auth state fails.
	syncErr := badP.Sync(t.Context(), newTestConfig(func(d *config.ConfigData) {
		d.GeminiHomeDir = badHome
		d.DataDir = badDir
	}))
	require.ErrorContains(t, syncErr, "provision claude auth state")
}
