package env

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
