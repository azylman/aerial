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
