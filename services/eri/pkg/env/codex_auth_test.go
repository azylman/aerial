package env

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCodexAuthRefreshInvalidInputs(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`not-json`,
		`{}`,
		`{"last_refresh":"   "}`,
		`{"last_refresh":"not-a-timestamp"}`,
	} {
		if _, ok := parseCodexAuthRefresh([]byte(raw)); ok {
			t.Fatalf("parseCodexAuthRefresh(%q) = ok, want false", raw)
		}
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
	if err := PromoteNewerCodexAuth(canonicalAuth, "", canonicalAuth, badJSON, midPath, newestPath); err != nil {
		t.Fatalf("PromoteNewerCodexAuth() error = %v", err)
	}
	if got, err := os.ReadFile(canonicalAuth); err != nil || string(got) != newestPayload {
		t.Fatalf("canonical auth.json = %q, %v; want %q", string(got), err, newestPayload)
	}

	// Blocked parent directory returns an error from writeCodexAuthAtomic.
	blocker := writeTestFile(t, filepath.Join(dir, "blocker"), "file")
	if err := PromoteNewerCodexAuth(filepath.Join(blocker, "auth.json"), newestPath); err == nil {
		t.Fatal("expected error when canonical dir is blocked by a file")
	}

	// Read-only canonical directory returns an error from CreateTemp.
	roDir := filepath.Join(dir, "ro")
	if err := os.MkdirAll(roDir, 0o500); err != nil {
		t.Fatalf("mkdir roDir: %v", err)
	}
	t.Cleanup(func() {
		if chErr := os.Chmod(roDir, 0o700); chErr != nil {
			t.Errorf("restore roDir perms: %v", chErr)
		}
	})
	if err := PromoteNewerCodexAuth(filepath.Join(roDir, "auth.json"), newestPath); err == nil {
		t.Fatal("expected error when canonical dir is read-only")
	}

	// Non-empty directory at canonical auth.json returns an error from os.Rename.
	dirTarget := filepath.Join(dir, "rename-fail", "auth.json")
	if err := os.MkdirAll(filepath.Join(dirTarget, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir nested dirTarget: %v", err)
	}
	if err := PromoteNewerCodexAuth(dirTarget, newestPath); err == nil {
		t.Fatal("expected error when canonical auth.json is a non-empty directory")
	}

	// provisionCodexAuthState propagates promoteNewerCodexAuth errors.
	homeDir, dataDir := t.TempDir(), t.TempDir()
	sharedDir := filepath.Join(dataDir, "codex-auth")
	if err := os.MkdirAll(filepath.Join(sharedDir, "auth.json", "nested"), 0o755); err != nil {
		t.Fatalf("mkdir blocked shared auth.json: %v", err)
	}
	writeTestFile(t, filepath.Join(homeDir, ".codex", "auth.json"), newestPayload)
	p := newDisabledProvisioner(t, homeDir, dataDir)
	if err := p.provisionCodexAuthState(); err == nil {
		t.Fatal("expected provisionCodexAuthState error when promoteNewerCodexAuth fails")
	}
}
