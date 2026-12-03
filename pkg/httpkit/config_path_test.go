package httpkit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveConfigPathWithLocal_TableDriven(t *testing.T) {
	// Not t.Parallel() because it modifies environment variables
	tempDir := t.TempDir()
	validLocal := filepath.Join(tempDir, "local_valid.yaml")
	require.NoError(t, os.WriteFile(validLocal, []byte("key: val\n"), 0o644))

	emptyLocal := filepath.Join(tempDir, "local_empty.yaml")
	require.NoError(t, os.WriteFile(emptyLocal, []byte(""), 0o644))

	fallback1 := filepath.Join(tempDir, "fallback1.yaml")
	require.NoError(t, os.WriteFile(fallback1, []byte("fb1"), 0o644))

	nonExistent := filepath.Join(tempDir, "does_not_exist.yaml")

	tests := []struct {
		name          string
		envKey        string
		envVal        string
		localPath     string
		fallbackPaths []string
		wantResult    string
	}{
		{name: "env variable explicit key set", envKey: "MY_CONFIG", envVal: "/etc/config/my_app.yaml", wantResult: "/etc/config/my_app.yaml"},
		{name: "default env key CONFIG_PATH set", envVal: "/etc/default/config.yaml", wantResult: "/etc/default/config.yaml"},
		{name: "local path exists with positive size", envKey: "UNSET_ENV", localPath: validLocal, wantResult: validLocal},
		{
			name: "local path empty size falls back to existing fallback", envKey: "UNSET_ENV", localPath: emptyLocal, fallbackPaths: []string{fallback1},
			wantResult: fallback1,
		},
		{name: "none exist returns fallbackPaths[0]", envKey: "UNSET_ENV", localPath: nonExistent, fallbackPaths: []string{nonExistent}, wantResult: nonExistent},
		{name: "none exist and fallbackPaths empty returns empty string", envKey: "UNSET_ENV", localPath: nonExistent, wantResult: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envKey != "" {
				t.Setenv(tc.envKey, tc.envVal)
			} else if tc.envVal != "" {
				t.Setenv("CONFIG_PATH", tc.envVal)
			}

			got := ResolveConfigPathWithLocal(tc.envKey, tc.localPath, tc.fallbackPaths...)
			assert.Equal(t, tc.wantResult, got, "ResolveConfigPathWithLocal()")
		})
	}
}
