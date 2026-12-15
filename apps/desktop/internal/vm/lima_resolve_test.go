package vm

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveLimaCtlPath_LinuxBundles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		execRelPath string
		limaRelPath string
	}{
		{
			name:        "sibling ../lima/bin/limactl",
			execRelPath: filepath.Join("aerial", "bin", "aerial"),
			limaRelPath: filepath.Join("aerial", "lima", "bin", "limactl"),
		},
		{
			name:        "local ./lima/bin/limactl",
			execRelPath: filepath.Join("aerial", "aerial"),
			limaRelPath: filepath.Join("aerial", "lima", "bin", "limactl"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			execPath := filepath.Join(root, tc.execRelPath)
			bundledLima := filepath.Join(root, tc.limaRelPath)
			require.NoError(t, os.MkdirAll(filepath.Dir(execPath), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Dir(bundledLima), 0o755))
			require.NoError(t, os.WriteFile(bundledLima, []byte("stub"), 0o755))

			got, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
				ExecPath: execPath,
				Getenv:   func(string) string { return "" },
				LookPath: func(string) (string, error) {
					return "/should/not/be/called/limactl", nil
				},
				CanExec: func(path string) bool {
					return path == bundledLima
				},
			})
			require.NoError(t, err)
			assert.Equal(t, bundledLima, got)
		})
	}
}

func TestResolveLimaCtlPath_BundledApp(t *testing.T) {
	t.Parallel()

	appRoot := filepath.Join(t.TempDir(), "Aerial.app", "Contents")
	execPath := filepath.Join(appRoot, "MacOS", "Aerial")
	bundledLima := filepath.Join(appRoot, "Resources", "lima", "bin", "limactl")
	require.NoError(t, os.MkdirAll(filepath.Dir(execPath), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(bundledLima), 0o755))
	require.NoError(t, os.WriteFile(bundledLima, []byte("stub"), 0o755))

	got, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) {
			return "/should/not/be/called/limactl", nil
		},
		CanExec: func(path string) bool {
			return path == bundledLima
		},
	})
	require.NoError(t, err)
	assert.Equal(t, bundledLima, got)
}

func TestResolveLimaCtlPath_FallbackToLookPath(t *testing.T) {
	t.Parallel()

	got, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: filepath.Join(t.TempDir(), "Aerial"),
		Getenv:   func(string) string { return "" },
		LookPath: func(name string) (string, error) {
			assert.Equal(t, "limactl", name)
			return "/opt/homebrew/bin/limactl", nil
		},
		CanExec: func(string) bool { return true },
	})
	require.NoError(t, err)
	assert.Equal(t, "/opt/homebrew/bin/limactl", got)
}

func TestResolveLimaCtlPath_NotFound(t *testing.T) {
	t.Parallel()

	_, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: filepath.Join(t.TempDir(), "Aerial"),
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) {
			return "", errors.New("not found")
		},
		CanExec: func(string) bool { return true },
	})
	require.ErrorContains(t, err, "bundled limactl not found")
}

func TestResolveLimaCtlPathWithOptions_EnvOverride(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	execPath := filepath.Join(root, "aerial", "bin", "aerial")
	bundledLima := filepath.Join(root, "aerial", "lima", "bin", "limactl")
	overrideLima := filepath.Join(root, "custom", "limactl")
	require.NoError(t, os.MkdirAll(filepath.Dir(bundledLima), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(overrideLima), 0o755))
	require.NoError(t, os.WriteFile(bundledLima, []byte("bundled"), 0o755))
	require.NoError(t, os.WriteFile(overrideLima, []byte("override"), 0o755))

	// Valid runnable override wins over bundled and PATH.
	got, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv: func(k string) string {
			if k == "AERIAL_LIMACTL" {
				return overrideLima
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "/usr/bin/limactl", nil },
		CanExec:  func(path string) bool { return path == overrideLima },
	})
	require.NoError(t, err)
	assert.Equal(t, overrideLima, got)

	// Missing override fails with AERIAL_LIMACTL error rather than falling through.
	_, err = ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv: func(k string) string {
			if k == "AERIAL_LIMACTL" {
				return filepath.Join(root, "missing", "limactl")
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "/usr/bin/limactl", nil },
		CanExec:  func(string) bool { return true },
	})
	require.ErrorContains(t, err, "AERIAL_LIMACTL")

	// Unrunnable override fails with AERIAL_LIMACTL error rather than falling through.
	_, err = ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv: func(k string) string {
			if k == "AERIAL_LIMACTL" {
				return overrideLima
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "/usr/bin/limactl", nil },
		CanExec:  func(string) bool { return false },
	})
	require.ErrorContains(t, err, "AERIAL_LIMACTL")
	require.ErrorContains(t, err, "not runnable")
}

func TestResolveLimaCtlPathWithOptions_UnrunnableBundledFallback(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	execPath := filepath.Join(root, "aerial", "bin", "aerial")
	bundledLima := filepath.Join(root, "aerial", "lima", "bin", "limactl")
	require.NoError(t, os.MkdirAll(filepath.Dir(bundledLima), 0o755))
	require.NoError(t, os.WriteFile(bundledLima, []byte("glibc-binary"), 0o755))

	// Unrunnable bundled binary falls back to PATH.
	got, err := ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv:   func(string) string { return "" },
		LookPath: func(name string) (string, error) {
			assert.Equal(t, "limactl", name)
			return "/run/current-system/sw/bin/limactl", nil
		},
		CanExec: func(string) bool { return false },
	})
	require.NoError(t, err)
	assert.Equal(t, "/run/current-system/sw/bin/limactl", got)

	// Unrunnable bundled binary with no PATH fallback returns actionable error.
	_, err = ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", errors.New("not found") },
		CanExec:  func(string) bool { return false },
	})
	require.ErrorContains(t, err, "not runnable on this host")
	require.ErrorContains(t, err, "AERIAL_LIMACTL")
}
