package env

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDefaultCanonicalHooksJSON keeps the built-in fallback hooks in sync with the shipped
// scripts/hooks/hooks.json, so runtimes provisioned without the scripts directory register the
// same guards.
func TestDefaultCanonicalHooksJSON(t *testing.T) {
	t.Parallel()
	var hooksPath string
	if srcdir := os.Getenv("TEST_SRCDIR"); srcdir != "" {
		workspace := os.Getenv("TEST_WORKSPACE")
		if workspace == "" {
			workspace = "_main"
		}
		hooksPath = filepath.Join(srcdir, workspace, "scripts", "hooks", "hooks.json")
	} else {
		hooksPath = filepath.Join("..", "..", "..", "..", "scripts", "hooks", "hooks.json")
	}
	repoHooks, err := os.ReadFile(hooksPath)
	require.NoError(t, err, "read scripts/hooks/hooks.json")
	var fallback, shipped map[string]any
	require.NoError(t, json.Unmarshal([]byte(defaultCanonicalHooksJSON), &fallback), "defaultCanonicalHooksJSON is not valid JSON")
	require.NoError(t, json.Unmarshal(repoHooks, &shipped), "scripts/hooks/hooks.json is not valid JSON")
	assert.Equal(t, shipped, fallback, "defaultCanonicalHooksJSON and scripts/hooks/hooks.json diverge")
}

type museHooksCase struct {
	name            string
	existingContent string
	blockDir        bool
	wantMCPServer   bool
}

func TestProvisionTargetMuseHooks(t *testing.T) {
	tests := []museHooksCase{
		{
			name: "creates settings.json with default hooks in empty directory",
		},
		{
			name:            "preserves existing mcpServers when updating hooks",
			existingContent: `{"schema_version":1,"mcpServers":{"my_server":{"type":"stdio"}}}`,
			wantMCPServer:   true,
		},
		{
			name:     "gracefully handles mkdir failure when path is blocked by file",
			blockDir: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			targetDir := filepath.Join(tmp, ".config", "muse")
			p := newDisabledProvisioner(t, tmp, tmp)

			if tc.blockDir {
				writeTestFile(t, targetDir, "blocker")
			} else if tc.existingContent != "" {
				writeTestFile(t, filepath.Join(targetDir, "settings.json"), tc.existingContent)
			}

			p.provisionTargetMuseHooks(targetDir)

			if tc.blockDir {
				return
			}

			data, err := os.ReadFile(filepath.Join(targetDir, "settings.json"))
			require.NoError(t, err, "expected settings.json")
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(data, &parsed), "settings.json is not valid json")
			assert.Contains(t, parsed, "hooks", "expected hooks in settings.json")
			if tc.wantMCPServer {
				servers, ok := parsed["mcpServers"].(map[string]any)
				assert.True(t, ok && servers["my_server"] != nil, "expected preserved mcpServers in settings.json: %v", parsed)
			}
		})
	}
}

func TestSyncHooks_CustomHooksOverlay(t *testing.T) {
	t.Parallel()
	tmpHome := t.TempDir()
	tmpData := t.TempDir()
	customSrc := t.TempDir()
	hooksSrc := t.TempDir()

	p := newDisabledProvisioner(t, tmpHome, tmpData)
	p.SetHooksDir(hooksSrc)
	p.SetCustomHooksDir(customSrc)

	// Empty custom source dir on fresh home should not create the custom dir.
	require.NoError(t, p.SyncHooks())
	_, err := os.Stat(filepath.Join(tmpHome, ".gemini", "config", "hooks", "custom"))
	assert.ErrorIs(t, err, os.ErrNotExist)

	// Seed executable hook, non-executable helper, skipped files, subdir, and broken symlink.
	execHook := filepath.Join(customSrc, "01-email-allowlist.sh")
	require.NoError(t, os.WriteFile(execHook, []byte("#!/bin/sh\necho '{\"decision\":\"allow\"}'\n"), 0o755))
	helperFile := filepath.Join(customSrc, "helper.py")
	require.NoError(t, os.WriteFile(helperFile, []byte("# helper module\n"), 0o644))
	writeTestFile(t, filepath.Join(customSrc, ".hidden.sh"), "#!/bin/sh\n")
	writeTestFile(t, filepath.Join(customSrc, "hooks.json"), `{}`)
	require.NoError(t, os.MkdirAll(filepath.Join(customSrc, "nested"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(customSrc, "missing.sh"), filepath.Join(customSrc, "broken.sh")))

	require.NoError(t, p.SyncHooks())

	checkHomes := append([]string{tmpHome}, func() []string {
		out := make([]string, 0, len(allRuntimeTargets))
		for _, target := range allRuntimeTargets {
			out = append(out, p.runtimeHomeDir(target))
		}
		return out
	}()...)
	for _, home := range checkHomes {
		customDst := filepath.Join(home, ".gemini", "config", "hooks", "custom")
		fi, sErr := os.Stat(filepath.Join(customDst, "01-email-allowlist.sh"))
		require.NoError(t, sErr, "expected executable custom hook in %s", customDst)
		assert.NotZero(t, fi.Mode().Perm()&0o111)

		helperInfo, hErr := os.Stat(filepath.Join(customDst, "helper.py"))
		require.NoError(t, hErr, "expected helper file in %s", customDst)
		assert.Zero(t, helperInfo.Mode().Perm()&0o111)

		for _, skipped := range []string{".hidden.sh", "hooks.json", "nested", "broken.sh"} {
			_, kErr := os.Stat(filepath.Join(customDst, skipped))
			assert.ErrorIs(t, kErr, os.ErrNotExist, "expected %s skipped in %s", skipped, customDst)
		}
	}

	// Deleting a custom hook removes it from every runtime on next sync.
	require.NoError(t, os.Remove(execHook))
	require.NoError(t, p.SyncHooks())
	for _, home := range checkHomes {
		_, rErr := os.Stat(filepath.Join(home, ".gemini", "config", "hooks", "custom", "01-email-allowlist.sh"))
		assert.ErrorIs(t, rErr, os.ErrNotExist)
	}

	// Clearing source dir prunes remaining stale files.
	p.SetCustomHooksDir("")
	require.NoError(t, p.SyncHooks())
	for _, home := range checkHomes {
		_, rErr := os.Stat(filepath.Join(home, ".gemini", "config", "hooks", "custom", "helper.py"))
		assert.ErrorIs(t, rErr, os.ErrNotExist)
	}

	t.Run("blocked destination and unreadable source are handled gracefully", func(t *testing.T) {
		t.Parallel()
		blockedHome := t.TempDir()
		srcDir := t.TempDir()
		writeTestFile(t, filepath.Join(srcDir, "01-hook.sh"), "#!/bin/sh\n")
		// Block destination directory creation with a plain file.
		writeTestFile(t, filepath.Join(blockedHome, ".gemini", "config", "hooks", "custom"), "file blocker")
		bp := newDisabledProvisioner(t, blockedHome, "")
		bp.SetHooksDir(t.TempDir())
		bp.SetCustomHooksDir(srcDir)
		assert.NoError(t, bp.SyncHooks())

		// Unreadable source file or write error into existing dir is skipped gracefully.
		dstHome := t.TempDir()
		dstFileDir := filepath.Join(dstHome, ".gemini", "config", "hooks", "custom")
		// Put a non-empty directory where the destination file would be written so writeAtomic fails.
		require.NoError(t, os.MkdirAll(filepath.Join(dstFileDir, "01-hook.sh", "sub"), 0o755))
		wp := newDisabledProvisioner(t, dstHome, "")
		wp.SetHooksDir(t.TempDir())
		wp.SetCustomHooksDir(srcDir)
		assert.NoError(t, wp.SyncHooks())
	})
}
