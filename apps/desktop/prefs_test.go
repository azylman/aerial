package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilePrefsStore_RoundTripAndDefaults(t *testing.T) {
	t.Parallel()

	prefsPath := filepath.Join(t.TempDir(), "nested", "prefs.json")
	store := NewFilePrefsStore(prefsPath)

	// Missing file returns zero defaults.
	got, err := store.Load()
	require.NoError(t, err)
	assert.Equal(t, DesktopPrefs{}, got)

	want := DesktopPrefs{
		LaunchAtLogin: true,
		AutoStartVM:   true,
	}
	require.NoError(t, store.Save(want))

	got, err = store.Load()
	require.NoError(t, err)
	assert.Equal(t, want, got)

	// Overwrite with updated values.
	updated := DesktopPrefs{
		LaunchAtLogin: false,
		AutoStartVM:   true,
	}
	require.NoError(t, store.Save(updated))

	got, err = store.Load()
	require.NoError(t, err)
	assert.Equal(t, updated, got)
}

func TestFilePrefsStore_Errors(t *testing.T) {
	t.Parallel()

	emptyStore := NewFilePrefsStore("")
	_, err := emptyStore.Load()
	require.ErrorContains(t, err, "preferences path is required")
	require.ErrorContains(t, emptyStore.Save(DesktopPrefs{}), "preferences path is required")

	badJSONPath := filepath.Join(t.TempDir(), "prefs.json")
	require.NoError(t, os.WriteFile(badJSONPath, []byte("{not-json"), 0o600))
	_, err = NewFilePrefsStore(badJSONPath).Load()
	require.ErrorContains(t, err, "parse preferences JSON")
}

func TestDarwinLaunchAgentManager_Lifecycle(t *testing.T) {
	t.Parallel()

	plistPath := filepath.Join(t.TempDir(), "Library", "LaunchAgents", "io.aerial.desktop.plist")
	execPath := "/Applications/Aerial.app/Contents/MacOS/Aerial"
	mgr := NewDarwinLaunchAgentManager(plistPath, execPath)

	// Disabling when absent is a no-op.
	require.NoError(t, mgr.SetEnabled(false))

	// Enabling writes a valid plist pointing to execPath.
	require.NoError(t, mgr.SetEnabled(true))
	raw, err := os.ReadFile(plistPath)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "<string>io.aerial.desktop</string>")
	assert.Contains(t, string(raw), "<string>/Applications/Aerial.app/Contents/MacOS/Aerial</string>")
	assert.Contains(t, string(raw), "<key>RunAtLoad</key>")
	assert.Contains(t, string(raw), "<true/>")

	// Disabling removes the plist.
	require.NoError(t, mgr.SetEnabled(false))
	_, err = os.Stat(plistPath)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestDarwinLaunchAgentManager_DefaultsAndValidation(t *testing.T) {
	t.Parallel()

	got := DefaultLaunchAgentPlistPath("/Users/tester")
	assert.Equal(t, filepath.Join("/Users/tester", "Library", "LaunchAgents", "io.aerial.desktop.plist"), got)

	emptyMgr := NewDarwinLaunchAgentManager("", "/Applications/Aerial.app/Contents/MacOS/Aerial")
	require.ErrorContains(t, emptyMgr.SetEnabled(true), "launch agent plist path is required")

	// Empty execPath falls back to os.Executable().
	plistPath := filepath.Join(t.TempDir(), "io.aerial.desktop.plist")
	fallbackMgr := NewDarwinLaunchAgentManager(plistPath, "")
	require.NoError(t, fallbackMgr.SetEnabled(true))
	raw, err := os.ReadFile(plistPath)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "<key>ProgramArguments</key>")
}
