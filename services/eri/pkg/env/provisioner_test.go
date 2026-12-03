package env

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnsureEngineHome_Suite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		dataDir      string
		runtimeHome  string
		blockingFile string
		wantLink     bool
		wantErr      bool
	}{
		{
			name:        "normal discord runtime creates canonical dir and symlink",
			dataDir:     "data",
			runtimeHome: "runtimes/discord",
			wantLink:    true,
			wantErr:     false,
		},
		{
			name:        "empty dataDir is a no-op",
			dataDir:     "",
			runtimeHome: "runtimes/discord",
			wantLink:    false,
			wantErr:     false,
		},
		{
			name:        "empty runtimeHome is a no-op",
			dataDir:     "data",
			runtimeHome: "",
			wantLink:    false,
			wantErr:     false,
		},
		{
			name:        "runtime config matching canonical config returns nil without relinking",
			dataDir:     "data",
			runtimeHome: "data/brain/discord",
			wantLink:    false,
			wantErr:     false,
		},
		{
			name:         "uncreatable persistent canonical dir returns error",
			dataDir:      "data-blocked",
			runtimeHome:  "runtimes/discord",
			blockingFile: "data-blocked",
			wantLink:     false,
			wantErr:      true,
		},
		{
			name:         "uncreatable runtime home returns error",
			dataDir:      "data",
			runtimeHome:  "blocked-home",
			blockingFile: "blocked-home",
			wantLink:     false,
			wantErr:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()

			if tc.blockingFile != "" {
				require.NoError(t, os.WriteFile(filepath.Join(tmp, tc.blockingFile), []byte("blocker"), 0o644), "failed to create blocking file")
			}

			var resolvedDataDir string
			if tc.dataDir != "" {
				resolvedDataDir = filepath.Join(tmp, tc.dataDir)
			}
			var resolvedRuntimeHome string
			if tc.runtimeHome != "" {
				resolvedRuntimeHome = filepath.Join(tmp, tc.runtimeHome)
			}

			p := &Provisioner{
				dataDir: resolvedDataDir,
			}

			err := p.EnsureEngineHome(resolvedRuntimeHome)
			require.Equal(t, tc.wantErr, err != nil, "EnsureEngineHome() error = %v", err)

			if tc.wantLink {
				assertCanonicalConfigSymlink(t, p, resolvedDataDir, resolvedRuntimeHome)
			}
		})
	}
}

func assertCanonicalConfigSymlink(t *testing.T, p *Provisioner, dataDir, runtimeHome string) {
	t.Helper()
	rt := filepath.Base(runtimeHome)
	expectedCanonical := filepath.Join(dataDir, "brain", rt, ".config")
	require.DirExists(t, expectedCanonical, "expected canonical directory to exist and be dir")

	runtimeConfig := filepath.Join(runtimeHome, ".config")
	linkDest, err := os.Readlink(runtimeConfig)
	require.NoError(t, err, "expected %q to be a symlink", runtimeConfig)
	require.Equal(t, filepath.Clean(expectedCanonical), filepath.Clean(linkDest), "symlink target")

	// Calling it again should be idempotent
	require.NoError(t, p.EnsureEngineHome(runtimeHome), "idempotent EnsureEngineHome()")
}
