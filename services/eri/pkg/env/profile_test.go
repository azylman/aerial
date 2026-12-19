package env

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func TestLoadProfileMCPConfig_NilConfig(t *testing.T) {
	t.Parallel()
	p := newDisabledProvisioner(t, t.TempDir(), t.TempDir())
	assert.JSONEq(t, `{"mcpServers":{}}`, string(p.LoadProfileMCPConfig(nil, "readonly_social")))
	assert.NoError(t, p.syncProfileRuntimes(nil))
}

func TestProfileRuntimeHomes_EmptyOrMissing(t *testing.T) {
	t.Parallel()
	pEmpty := newDisabledProvisioner(t, t.TempDir(), "")
	assert.Nil(t, pEmpty.profileRuntimeHomes())

	pMissing := newDisabledProvisioner(t, t.TempDir(), t.TempDir())
	assert.Nil(t, pMissing.profileRuntimeHomes())
}

func TestSyncProfileRuntime_ConfigWriteFaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		blocker string
	}{
		{name: "gemini config blocker", blocker: ".gemini/config"},
		{name: "claude dir blocker", blocker: ".claude"},
		{name: "codex dir blocker", blocker: ".codex"},
		{name: "muse dir blocker", blocker: ".config/muse"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpData := t.TempDir()
			p := newDisabledProvisioner(t, t.TempDir(), tmpData)
			p.aerialRulesDir = t.TempDir()
			p.configRulesDir = t.TempDir()
			p.hooksDir = t.TempDir()

			data := config.DefaultConfigData()
			data.McpServers = config.TargetMcpConfig{
				Discord: map[string]json.RawMessage{
					"x-aerial": json.RawMessage(`{"serverUrl":"http://x-aerial.aerial/mcp","enabledTools":["get_users_mentions"]}`),
				},
			}
			data.ToolProfiles = map[string]config.ToolProfileConfig{
				"readonly_social": {AllowedTools: []string{"get_users_mentions"}},
			}
			cfg := config.NewFromData(data)

			profileHome := p.ProfileRuntimeHomeDir("readonly_social")
			writeTestFile(t, filepath.Join(profileHome, tc.blocker), "blocker")

			require.Error(t, p.SyncMCP(context.Background(), cfg))
		})
	}
}

func TestSyncProfileRules_FaultWarnings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		seedRule   bool
		blockerRel string
	}{
		{name: "missing common rules logs warning"},
		{name: "gemini rules blocker", seedRule: true, blockerRel: ".gemini/rules"},
		{name: "claude md blocker", seedRule: true, blockerRel: ".claude"},
		{name: "codex md blocker", seedRule: true, blockerRel: ".codex"},
		{name: "muse md blocker", seedRule: true, blockerRel: ".config/muse"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := newDisabledProvisioner(t, t.TempDir(), t.TempDir())
			rulesDir := t.TempDir()
			if tc.seedRule {
				writeTestFile(t, filepath.Join(rulesDir, "common", "01-base.md"), "base rule")
			}
			p.aerialRulesDir = rulesDir
			p.configRulesDir = t.TempDir()

			profileHome := p.ProfileRuntimeHomeDir("readonly_social")
			if tc.blockerRel != "" {
				writeTestFile(t, filepath.Join(profileHome, tc.blockerRel), "blocker")
			}

			// syncProfileRules is best-effort and must not panic or abort provisioning.
			p.syncProfileRules("readonly_social", profileHome)
		})
	}
}
