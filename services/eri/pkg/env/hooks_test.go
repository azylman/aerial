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

func TestDefaultHooks_PostThoughtRegistered(t *testing.T) {
	t.Parallel()
	var agy map[string]any
	require.NoError(t, json.Unmarshal([]byte(defaultCanonicalHooksJSON), &agy))
	thought, ok := agy["hindsight-thought"].(map[string]any)
	require.True(t, ok, "agy hooks missing hindsight-thought")
	agyPost, ok := thought["PostToolUse"].([]any)
	require.True(t, ok && len(agyPost) == 1)
	assert.Contains(t, defaultCanonicalHooksJSON, `"command":"hook-guard post-thought"`)

	var claude map[string]map[string][]map[string]any
	require.NoError(t, json.Unmarshal([]byte(defaultCanonicalClaudeSettingsJSON), &claude))
	var foundClaude bool
	for _, entry := range claude["hooks"]["PostToolUse"] {
		if entry["matcher"] == ".*" {
			raw, err := json.Marshal(entry["hooks"])
			require.NoError(t, err)
			foundClaude = string(raw) == `[{"command":"hook-guard post-thought","type":"command"}]`
		}
	}
	assert.True(t, foundClaude, "claude settings missing PostToolUse post-thought hook")

	var codex map[string]map[string][]map[string]any
	require.NoError(t, json.Unmarshal([]byte(defaultCanonicalCodexHooksJSON), &codex))
	codexPost := codex["hooks"]["PostToolUse"]
	require.Len(t, codexPost, 1)
	assert.Equal(t, ".*", codexPost[0]["matcher"])
	assert.Equal(t, "/usr/local/bin/hook-guard post-thought", codexPost[0]["command"])
	codexNested, ok := codexPost[0]["hooks"].([]any)
	require.True(t, ok && len(codexNested) == 1)
	nestedEntry, ok := codexNested[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "/usr/local/bin/hook-guard post-thought", nestedEntry["command"])

	muse := defaultMuseHooks()
	musePost, ok := muse["PostToolUse"].([]any)
	require.True(t, ok)
	var foundMuse bool
	for _, item := range musePost {
		entry, ok := item.(map[string]any)
		if !ok || entry["matcher"] != ".*" {
			continue
		}
		if entry["command"] != "/usr/local/bin/hook-guard post-thought" {
			continue
		}
		nested, ok := entry["hooks"].([]any)
		if !ok || len(nested) != 1 {
			continue
		}
		nestedMap, ok := nested[0].(map[string]any)
		foundMuse = ok && nestedMap["command"] == "/usr/local/bin/hook-guard post-thought"
	}
	assert.True(t, foundMuse, "muse hooks missing dual PostToolUse post-thought hook")
}
