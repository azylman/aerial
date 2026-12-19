package env

import (
	"context"
	"encoding/json"
	"os"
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
		wantGemini bool
		wantClaude bool
		wantCodex  bool
		wantMuse   bool
	}{
		{name: "missing common rules logs warning"},
		{name: "gemini rules blocker", seedRule: true, blockerRel: ".gemini/rules", wantClaude: true, wantCodex: true, wantMuse: true},
		{name: "claude md blocker", seedRule: true, blockerRel: ".claude", wantGemini: true, wantCodex: true, wantMuse: true},
		{name: "codex md blocker", seedRule: true, blockerRel: ".codex", wantGemini: true, wantClaude: true, wantMuse: true},
		{name: "muse md blocker", seedRule: true, blockerRel: ".config/muse", wantGemini: true, wantClaude: true, wantCodex: true},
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

			// syncProfileRules is best-effort: a fault in one sink must not prevent others from syncing.
			p.syncProfileRules("readonly_social", profileHome)

			if !tc.seedRule {
				assert.NoDirExists(t, profileHome)
				return
			}

			if tc.blockerRel != "" {
				got, err := os.ReadFile(filepath.Join(profileHome, tc.blockerRel))
				require.NoError(t, err)
				assert.Equal(t, "blocker", string(got))
			}

			sinks := []struct {
				path string
				want bool
			}{
				{path: filepath.Join(profileHome, ".gemini", "rules", "00_aerial_common_01-base.md"), want: tc.wantGemini},
				{path: filepath.Join(profileHome, ".claude", "CLAUDE.md"), want: tc.wantClaude},
				{path: filepath.Join(profileHome, ".codex", "AGENTS.md"), want: tc.wantCodex},
				{path: filepath.Join(profileHome, ".config", "muse", "AGENTS.md"), want: tc.wantMuse},
			}
			for _, sink := range sinks {
				if sink.want {
					got, err := os.ReadFile(sink.path)
					require.NoError(t, err)
					assert.Contains(t, string(got), "base rule")
				}
			}
		})
	}
}
