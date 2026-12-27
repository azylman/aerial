package env

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

type sharedAssetsCase struct {
	name              string
	fallbackCopy      bool
	existingSymlink   bool
	existingDirFiles  bool
	destinationExists bool
	existingPlainFile bool
	emptyDataDir      bool
}

func setupPreexistingSessionSymlinks(t *testing.T, homeDir, tmpData string) (string, string) {
	t.Helper()
	cliBrain := filepath.Join(homeDir, ".gemini", "antigravity-cli", "brain")
	require.NoError(t, os.MkdirAll(filepath.Dir(cliBrain), 0o755), "MkdirAll")
	require.NoError(t, os.Symlink(filepath.Join(tmpData, "brain"), cliBrain), "Symlink")
	codexSessions := filepath.Join(homeDir, ".codex", "sessions")
	require.NoError(t, os.MkdirAll(filepath.Dir(codexSessions), 0o755), "MkdirAll")
	require.NoError(t, os.Symlink(filepath.Join(tmpData, "codex", "sessions"), codexSessions), "Symlink")
	return cliBrain, codexSessions
}

func assertEphemeralStorageIsolated(t *testing.T, p *Provisioner, tmpData string) {
	t.Helper()
	ephHome := p.runtimeHomeDir(TargetEphemeral)
	ephCliBrain, ephCodexSessions := setupPreexistingSessionSymlinks(t, ephHome, tmpData)
	p.provisionRuntimeSharedAssets(ephHome)
	for _, dir := range []struct {
		path  string
		label string
	}{
		{ephCliBrain, "brain"},
		{ephCodexSessions, "codex sessions"},
	} {
		fi, err := os.Lstat(dir.path)
		require.NoError(t, err, "expected %s %s to be isolated directory", TargetEphemeral, dir.label)
		require.True(t, fi.Mode()&os.ModeSymlink == 0 && fi.IsDir(), "expected %s %s to be isolated directory, got fi=%v", TargetEphemeral, dir.label, fi)
	}
}

func assertVoiceStorageIsolated(t *testing.T, p *Provisioner, tmpData string) {
	t.Helper()
	voiceHome := p.runtimeHomeDir(TargetVoice)
	voiceCliBrain, voiceCodexSessions := setupPreexistingSessionSymlinks(t, voiceHome, tmpData)
	p.provisionRuntimeSharedAssets(voiceHome)

	wantVoiceData := filepath.Join(tmpData, "voice-sessions")
	targets := []struct {
		symlinkPath string
		wantDst     string
		label       string
	}{
		{voiceCliBrain, filepath.Join(wantVoiceData, ".gemini", "antigravity-cli", "brain"), "brain"},
		{voiceCodexSessions, filepath.Join(wantVoiceData, "codex", "sessions"), "codex sessions"},
	}
	for _, tc := range targets {
		fi, err := os.Lstat(tc.symlinkPath)
		require.NoError(t, err, "expected %s %s to be symlink", TargetVoice, tc.label)
		require.NotZero(t, fi.Mode()&os.ModeSymlink, "expected %s %s to be symlink, got fi=%v", TargetVoice, tc.label, fi)
		linkTarget, err := os.Readlink(tc.symlinkPath)
		require.NoError(t, err, "expected %s %s to link to %s", TargetVoice, tc.label, tc.wantDst)
		require.Equal(t, filepath.Clean(tc.wantDst), filepath.Clean(linkTarget), "expected %s %s link target", TargetVoice, tc.label)
	}
}

func assertIsolatedEphemeralStorage(t *testing.T, p *Provisioner, tmpData string) {
	t.Helper()
	origSymlink := symlinkRuntimeAsset
	symlinkRuntimeAsset = os.Symlink
	defer func() { symlinkRuntimeAsset = origSymlink }()

	assertEphemeralStorageIsolated(t, p, tmpData)
	assertVoiceStorageIsolated(t, p, tmpData)
}

func runProvisionRuntimeSharedAssetsCase(t *testing.T, tc sharedAssetsCase) {
	t.Helper()
	origSymlink := symlinkRuntimeAsset
	defer func() { symlinkRuntimeAsset = origSymlink }()

	if tc.fallbackCopy {
		symlinkRuntimeAsset = func(oldname, newname string) error {
			return errors.New("simulated symlink failure")
		}
	}

	tmpHome := t.TempDir()
	var tmpData string
	if !tc.emptyDataDir {
		tmpData = t.TempDir()
	}
	p := newDisabledProvisioner(t, tmpHome, tmpData)

	primaryGemini := filepath.Join(tmpHome, ".gemini")
	primaryCli := filepath.Join(primaryGemini, "antigravity-cli")
	writeTestFile(t, filepath.Join(primaryCli, "settings.json"), `{"apiKey":"test"}`)
	writeTestFile(t, filepath.Join(primaryCli, "antigravity-oauth-token"), "tok-123")
	writeTestFile(t, filepath.Join(primaryCli, "installation_id"), "inst-456")
	writeTestFile(t, filepath.Join(primaryGemini, "mcp_oauth_tokens.json"), `{"oauth":"data"}`)

	runtimeHome := filepath.Join(t.TempDir(), "runtime")
	runtimeGemini := filepath.Join(runtimeHome, ".gemini")

	if tc.destinationExists && !tc.emptyDataDir {
		writeTestFile(t, filepath.Join(tmpData, "brain", "migrated_turn.jsonl"), "canon copy")
	}
	if tc.existingDirFiles {
		writeTestFile(t, filepath.Join(runtimeGemini, "brain", "migrated_turn.jsonl"), "transcript content")
	}
	if tc.existingPlainFile {
		writeTestFile(t, filepath.Join(runtimeGemini, "conversations"), "plain file blocker")
	}
	if tc.existingSymlink {
		targetCliBrain := filepath.Join(runtimeGemini, "antigravity-cli", "brain")
		require.NoError(t, os.MkdirAll(filepath.Dir(targetCliBrain), 0o755), "MkdirAll")
		require.NoError(t, os.Symlink(t.TempDir(), targetCliBrain), "Symlink")
	}

	p.provisionRuntimeSharedAssets(runtimeHome)

	// Idempotent second call exercises already-valid symlinks
	p.provisionRuntimeSharedAssets(runtimeHome)

	if !tc.emptyDataDir {
		assertIsolatedEphemeralStorage(t, p, tmpData)
	}

	settingsDst := filepath.Join(runtimeGemini, "antigravity-cli", "settings.json")
	settingsData, err := os.ReadFile(settingsDst)
	require.NoError(t, err, "settings.json missing or incorrect in runtime")
	require.Contains(t, string(settingsData), "test", "settings.json missing or incorrect in runtime")

	tokenDst := filepath.Join(runtimeGemini, "antigravity-cli", "antigravity-oauth-token")
	_, err = os.Lstat(tokenDst)
	require.NoError(t, err, "shared token asset missing")

	if tc.existingDirFiles && !tc.emptyDataDir {
		migratedFile := filepath.Join(tmpData, "brain", "migrated_turn.jsonl")
		data, err := os.ReadFile(migratedFile)
		require.NoError(t, err, "failed migrating directory contents to canonical brain")
		if tc.destinationExists {
			require.Equal(t, "canon copy", string(data), "expected canon copy preserved")
		}
	}
}

func TestProvisionRuntimeSharedAssetsAndStorage(t *testing.T) {
	tests := []sharedAssetsCase{
		{name: "standard symlinks and shared storage"},
		{name: "fallback copy when symlink fails", fallbackCopy: true},
		{name: "migrate existing directory contents to canonical storage", existingDirFiles: true},
		{name: "migrate skips file when destination already exists", existingDirFiles: true, destinationExists: true},
		{name: "replace outdated symlinks and regular files", existingSymlink: true, existingPlainFile: true},
		{name: "empty dataDir falls back to primary gemini", emptyDataDir: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runProvisionRuntimeSharedAssetsCase(t, tc)
		})
	}
}

func TestLinkOrCopyAsset(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string]string // written under the temp root; src is always src.txt
		dst        string
		symlinkErr error
	}{
		{name: "non-empty destination dir defeats remove, link and copy", files: map[string]string{"dst_dir/c": "c"}, dst: "dst_dir"},
		{
			name:       "symlink failure falls back to copy that fails under a file blocker",
			files:      map[string]string{"file_blocker": "f"},
			dst:        "file_blocker/target.txt",
			symlinkErr: errors.New("symlink fail"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origSymlink := symlinkRuntimeAsset
			t.Cleanup(func() { symlinkRuntimeAsset = origSymlink })
			if tc.symlinkErr != nil {
				symlinkRuntimeAsset = func(string, string) error { return tc.symlinkErr }
			}
			tmpHome := t.TempDir()
			src := writeTestFile(t, filepath.Join(tmpHome, "src.txt"), "src-data")
			for rel, content := range tc.files {
				writeTestFile(t, filepath.Join(tmpHome, rel), content)
			}
			dst := filepath.Join(tmpHome, tc.dst)
			newDisabledProvisioner(t, tmpHome, "").linkOrCopyAsset(src, dst)
			if fi, err := os.Lstat(dst); err == nil {
				assert.Zero(t, fi.Mode()&os.ModeSymlink, "linkOrCopyAsset() linked %s despite the blocked destination", dst)
			}
		})
	}
}

type mcpProvisioningCase struct {
	name          string
	target        RuleTarget
	withPAT       bool
	servers       config.TargetMcpConfig // merged over the defaults
	voiceTools    []string               // voice.allowed_tools
	wantScheduler bool
	wantDiscord   bool
	wantGitHub    bool
	wantPresent   []string
	wantAbsent    []string
	wantURL       map[string]string
	wantHeaders   map[string]map[string]any
}

type mcpFallbacksAndErrorsCase struct {
	name          string
	target        RuleTarget
	nilCfg        bool
	noDefaults    bool
	servers       config.TargetMcpConfig
	blocker       string
	wantSyncErr   bool
	wantEmpty     bool
	wantScheduler bool
	wantDiscord   bool
	wantGitHub    bool
	wantPresent   []string
}

// mcpRaw builds a server map from name, raw-JSON pairs.
func mcpRaw(kv ...string) map[string]json.RawMessage {
	m := make(map[string]json.RawMessage, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = json.RawMessage(kv[i+1])
	}
	return m
}

func newMCPTestConfig(withPAT, noDefaults bool, extra config.TargetMcpConfig, voiceTools []string) *config.Config {
	return newTestConfig(func(c *config.ConfigData) {
		if !noDefaults {
			c.McpServers.Common = mcpRaw("scheduler", `{"serverUrl":"http://haro.aerial/mcp"}`, "memory", `{"serverUrl":"http://coven.aerial/mcp"}`,
				"github", `{"serverUrl":"http://github-mcp:4003/mcp"}`)
			c.McpServers.Discord = mcpRaw("discord", `{"serverUrl":"http://discord-mcp:4001/mcp"}`, "vanadis", `{"serverUrl":"http://vanadis.aerial/mcp"}`)
		}
		for _, sec := range []struct {
			dst *map[string]json.RawMessage
			src map[string]json.RawMessage
		}{
			{&c.McpServers.Common, extra.Common},
			{&c.McpServers.Discord, extra.Discord},
			{&c.McpServers.Voice, extra.Voice},
			{&c.McpServers.Ephemeral, extra.Ephemeral},
		} {
			for k, v := range sec.src {
				if *sec.dst == nil {
					*sec.dst = make(map[string]json.RawMessage)
				}
				(*sec.dst)[k] = v
			}
		}
		if withPAT {
			c.GitHubPAT = "ghp_" + "12345678901234567890"
		}
		c.Voice.AllowedTools = voiceTools
	})
}

func TestEnsureTargetMcpConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nilProv     bool
		emptyDir    bool
		raw         string
		wantWritten string // substring of config/mcp_config.json; "" = no file written
	}{
		{name: "nil receiver is a no-op", nilProv: true, raw: `{}`},
		{name: "empty target dir is a no-op", emptyDir: true, raw: `{}`},
		{name: "empty raw config is a no-op", raw: ``},
		{name: "empty quoted raw config is a no-op", raw: `""`},
		{name: "json string payload is unwrapped and written", raw: `"{\"mcpServers\":{\"str_srv\":{}}}"`, wantWritten: `"str_srv"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpHome := t.TempDir()
			var p *Provisioner
			if !tc.nilProv {
				p = newDisabledProvisioner(t, tmpHome, t.TempDir())
			}
			targetDir := tmpHome
			if tc.emptyDir {
				targetDir = ""
			}
			require.NoError(t, p.EnsureTargetMcpConfig(targetDir, json.RawMessage(tc.raw)), "EnsureTargetMcpConfig()")
			data, err := os.ReadFile(filepath.Join(tmpHome, "config", "mcp_config.json"))
			if tc.wantWritten == "" {
				assert.True(t, os.IsNotExist(err), "expected no mcp_config.json, got %q, err=%v", string(data), err)
				return
			}
			assert.Contains(t, string(data), tc.wantWritten, "mcp_config.json (read err=%v)", err)
		})
	}
}

func assertTargetStandardServers(t *testing.T, tc mcpProvisioningCase, servers map[string]any) {
	t.Helper()
	assert.Equal(t, tc.wantScheduler, servers["scheduler"] != nil, "scheduler presence")
	if tc.wantScheduler && servers["scheduler"] != nil {
		if sMap, ok := servers["scheduler"].(map[string]any); ok {
			assert.Equal(t, "http://haro.aerial/mcp", sMap["serverUrl"], "scheduler serverUrl")
		}
	}
	assert.Equal(t, tc.wantScheduler, servers["memory"] != nil, "memory presence")
	assert.Equal(t, tc.wantDiscord, servers["discord"] != nil, "discord presence")
	assert.Equal(t, tc.wantDiscord, servers["vanadis"] != nil, "vanadis presence")
	if tc.wantDiscord && servers["vanadis"] != nil {
		if vMap, ok := servers["vanadis"].(map[string]any); assert.True(t, ok, "expected servers[\"vanadis\"] to be map[string]interface{}, got %T", servers["vanadis"]) {
			assert.Equal(t, "http://vanadis.aerial/mcp", vMap["serverUrl"], "vanadis serverUrl")
		}
	}
	assert.Equal(t, tc.wantGitHub, servers["github"] != nil, "github presence")
}

func assertTargetCustomServers(t *testing.T, tc mcpProvisioningCase, servers map[string]any) {
	t.Helper()
	for name, want := range tc.wantURL {
		srv, _ := servers[name].(map[string]any)
		assert.Equal(t, want, srv["serverUrl"], "%s serverUrl", name)
		assertMCPHeaders(t, name, srv, tc.wantHeaders[name])
	}
	for _, name := range tc.wantPresent {
		assert.NotNil(t, servers[name], "expected server %q in %s config: %+v", name, tc.target, servers)
	}
	for _, name := range tc.wantAbsent {
		assert.Nil(t, servers[name], "expected server %q to be absent in %s config: %+v", name, tc.target, servers)
	}
}

func assertTargetMCPServers(t *testing.T, tc mcpProvisioningCase, servers map[string]any) {
	t.Helper()
	assertTargetStandardServers(t, tc, servers)
	assertTargetCustomServers(t, tc, servers)
}

func assertClaudeMCPServers(t *testing.T, tc mcpProvisioningCase, p *Provisioner, cfg *config.Config) {
	t.Helper()
	require.NoError(t, p.SyncMCP(context.Background(), cfg), "SyncMCP failed")
	cData, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(tc.target), ".claude", "mcp_config.json"))
	require.NoError(t, err, "reading claude mcp config")
	var cParsed map[string]map[string]any
	require.NoError(t, json.Unmarshal(cData, &cParsed), "parsing claude mcp config")
	cServers := cParsed["mcpServers"]
	if tc.wantScheduler {
		sMap, _ := cServers["scheduler"].(map[string]any)
		assert.Equal(t, "http", sMap["type"], "claude scheduler config mismatch: %+v", sMap)
		assert.Equal(t, "http://haro.aerial/mcp", sMap["url"], "claude scheduler config mismatch: %+v", sMap)
	}
	for name, want := range tc.wantURL {
		srv, _ := cServers[name].(map[string]any)
		assert.Equal(t, "http", srv["type"], "claude %s type", name)
		assert.Equal(t, want, srv["url"], "claude %s url", name)
		assert.NotContains(t, srv, "serverUrl", "claude %s retains serverUrl", name)
		assertMCPHeaders(t, "claude "+name, srv, tc.wantHeaders[name])
	}
	for _, name := range tc.wantAbsent {
		assert.Nil(t, cServers[name], "expected server %q to be absent in claude %s config: %+v", name, tc.target, cServers)
	}
}

func runMCPProvisioningCase(t *testing.T, tc mcpProvisioningCase) {
	t.Helper()
	tmpHome := t.TempDir()
	tmpData := t.TempDir()
	p := newDisabledProvisioner(t, tmpHome, tmpData)

	cfg := newMCPTestConfig(tc.withPAT, false, tc.servers, tc.voiceTools)

	raw := p.LoadTargetMCPConfig(cfg, tc.target)
	var parsed map[string]map[string]any
	require.NoError(t, json.Unmarshal(raw, &parsed), "failed parsing MCP config")
	assertTargetMCPServers(t, tc, parsed["mcpServers"])
	assertClaudeMCPServers(t, tc, p, cfg)
}

func runMCPFallbacksAndErrorsCase(t *testing.T, tc mcpFallbacksAndErrorsCase) {
	t.Helper()
	tmpHome := t.TempDir()
	tmpData := t.TempDir()
	p := newDisabledProvisioner(t, tmpHome, tmpData)

	var cfg *config.Config
	if !tc.nilCfg {
		cfg = newMCPTestConfig(false, tc.noDefaults, tc.servers, nil)
	}
	if rel, ok := strings.CutPrefix(tc.blocker, "home/"); ok {
		writeTestFile(t, filepath.Join(tmpHome, rel), "blocker")
	}
	if rel, ok := strings.CutPrefix(tc.blocker, "data/"); ok {
		writeTestFile(t, filepath.Join(tmpData, rel), "blocker")
	}
	if tc.wantSyncErr {
		require.Error(t, p.SyncMCP(context.Background(), cfg), "expected SyncMCP error with blocker %s", tc.blocker)
		return
	}

	raw := p.LoadTargetMCPConfig(cfg, tc.target)
	var parsed map[string]map[string]any
	require.NoError(t, json.Unmarshal(raw, &parsed), "failed parsing MCP config")
	servers := parsed["mcpServers"]
	provCase := mcpProvisioningCase{
		target:        tc.target,
		wantScheduler: tc.wantScheduler,
		wantDiscord:   tc.wantDiscord,
		wantGitHub:    tc.wantGitHub,
	}
	assertTargetStandardServers(t, provCase, servers)
	for _, name := range tc.wantPresent {
		assert.NotNil(t, servers[name], "expected server %q in %s config: %+v", name, tc.target, servers)
	}
	if tc.wantEmpty {
		assert.Empty(t, servers, "expected empty servers when marshal fails on invalid raw JSON")
	}
	assertClaudeMCPServers(t, provCase, p, cfg)
}

func TestLoadProfileMCPConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		profileName string
		profiles    map[string]config.ToolProfileConfig
		withProxy   bool
		wantPresent []string
		wantAbsent  []string
		wantTools   map[string][]string
	}{
		{
			name:        "unknown profile fails closed with no servers",
			profileName: "missing",
			profiles:    map[string]config.ToolProfileConfig{"readonly_social": {AllowedTools: []string{"get_users_mentions"}}},
			withProxy:   true,
			wantAbsent:  []string{"x-aerial", "escalate", "stdio", "sse", "disabled_srv", "updates"},
		},
		{
			name:        "omitted allowed_tools fails closed with no servers",
			profileName: "empty_profile",
			profiles:    map[string]config.ToolProfileConfig{"empty_profile": {}},
			withProxy:   true,
			wantAbsent:  []string{"x-aerial", "escalate", "stdio", "sse", "disabled_srv", "updates"},
		},
		{
			name:        "overlays common and discord, injects escalate, intersects tools, drops disabled/non-http/disjoint, strips policy",
			profileName: "readonly_social",
			profiles: map[string]config.ToolProfileConfig{
				"readonly_social": {
					AllowedTools: []string{"get_users_mentions", "escalate_to_discord"},
				},
			},
			withProxy:   true,
			wantPresent: []string{"x-aerial", "escalate"},
			wantAbsent:  []string{"github", "stdio", "sse", "disabled_srv", "updates"},
			wantTools: map[string][]string{
				"x-aerial": {"get_users_mentions"},
				"escalate": {"escalate_to_discord", "get_users_mentions"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := newDisabledProvisioner(t, t.TempDir(), t.TempDir())
			var routes *MCPProxyRoutes
			if tc.withProxy {
				routes = NewMCPProxyRoutes("8099")
				p.WithMCPProxy(routes)
			}
			data := config.DefaultConfigData()
			data.McpServers = config.TargetMcpConfig{
				Common: map[string]json.RawMessage{
					"stdio":        json.RawMessage(`{"command":"npx","args":["foo"]}`),
					"sse":          json.RawMessage(`{"type":"sse","url":"http://sse.local/events"}`),
					"disabled_srv": json.RawMessage(`{"serverUrl":"http://disabled.aerial/mcp","disabled":true}`),
				},
				Discord: map[string]json.RawMessage{
					"x-aerial": json.RawMessage(`{"serverUrl":"http://x-aerial.aerial/mcp","enabledTools":["get_users_mentions","create_posts"],"disabledTools":["delete_post"]}`),
					"github":   json.RawMessage(`{"serverUrl":"http://github.aerial/mcp","enabledTools":["add_issue_comment"]}`),
				},
			}
			data.ToolProfiles = tc.profiles
			cfg := config.NewFromData(data)

			raw := p.LoadProfileMCPConfig(cfg, tc.profileName)
			var parsed map[string]map[string]any
			require.NoError(t, json.Unmarshal(raw, &parsed))
			servers := parsed["mcpServers"]

			for _, name := range tc.wantPresent {
				entry, ok := servers[name].(map[string]any)
				require.True(t, ok, "expected server %q in %+v", name, servers)
				assert.NotContains(t, entry, "enabledTools")
				assert.NotContains(t, entry, "enabled_tools")
				assert.NotContains(t, entry, "disabledTools")
				if tc.withProxy {
					assert.Contains(t, fmt.Sprint(entry["serverUrl"])+fmt.Sprint(entry["url"]), "/internal/mcp-proxy/profile-"+tc.profileName+"/"+name)
					pol, hasPol := routes.Policy(string(ProfileRuntimeTarget(tc.profileName)), name)
					require.True(t, hasPol, "expected proxy policy for %s", name)
					for _, tool := range tc.wantTools[name] {
						assert.True(t, pol.EnabledTools[tool], "server %s missing enabled tool %s", name, tool)
					}
					assert.Len(t, pol.EnabledTools, len(tc.wantTools[name]), "server %s enabledTools=%+v", name, pol.EnabledTools)
				}
			}
			for _, name := range tc.wantAbsent {
				assert.NotContains(t, servers, name)
				if tc.withProxy {
					_, hasRoute := routes.Upstream(string(ProfileRuntimeTarget(tc.profileName)), name)
					assert.False(t, hasRoute, "unexpected proxy route for absent server %q", name)
				}
			}
			if tc.profileName == "readonly_social" && tc.withProxy {
				escUpstream, ok := routes.Upstream(string(ProfileRuntimeTarget(tc.profileName)), "escalate")
				require.True(t, ok)
				assert.Equal(t, "http://127.0.0.1:8099/internal/escalate/mcp", escUpstream)
			}
		})
	}
}

func TestSyncMCP_ProvisionsProfileRuntimes(t *testing.T) {
	t.Parallel()
	tmpHome := t.TempDir()
	tmpData := t.TempDir()
	p := newDisabledProvisioner(t, tmpHome, tmpData)
	p.WithMCPProxy(NewMCPProxyRoutes("8099"))

	// Seed auth sources and aerial common rule so profile runtime gets auth symlink + rules + hooks + mcp.
	writeTestFile(t, filepath.Join(tmpData, "codex", "auth.json"), `{"token":"codex-auth"}`)
	writeTestFile(t, filepath.Join(tmpData, "muse", "auth.json"), `{"token":"muse-auth"}`)
	rulesDir := t.TempDir()
	writeTestFile(t, filepath.Join(rulesDir, "common", "01-base.md"), "base rule")
	p.aerialRulesDir = rulesDir
	p.configRulesDir = t.TempDir()
	p.hooksDir = t.TempDir()

	data := config.DefaultConfigData()
	data.McpServers = config.TargetMcpConfig{
		Discord: map[string]json.RawMessage{
			"x-aerial": json.RawMessage(`{"serverUrl":"http://x-aerial.aerial/mcp","enabledTools":["get_users_mentions","create_posts"]}`),
		},
	}
	data.ToolProfiles = map[string]config.ToolProfileConfig{
		"readonly_social": {AllowedTools: []string{"get_users_mentions", "escalate_to_discord"}},
	}
	cfg := config.NewFromData(data)

	require.NoError(t, p.SyncMCP(context.Background(), cfg))

	profileHome := filepath.Join(tmpData, "runtimes", "profile-readonly_social")
	assert.FileExists(t, filepath.Join(profileHome, ".gemini", "config", "mcp_config.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".claude", "mcp_config.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".codex", "config.toml"))
	assert.FileExists(t, filepath.Join(profileHome, ".config", "muse", "settings.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".gemini", "config", "hooks.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".claude", "settings.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".codex", "hooks.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".claude", "CLAUDE.md"))
	assert.FileExists(t, filepath.Join(profileHome, ".codex", "AGENTS.md"))
	assert.FileExists(t, filepath.Join(profileHome, ".codex", "auth.json"))
	assert.FileExists(t, filepath.Join(profileHome, ".config", "muse", "auth.json"))

	// Session storage must stay isolated (real directory, never symlinked to shared /data/brain).
	fi, err := os.Lstat(filepath.Join(profileHome, ".gemini", "antigravity-cli", "brain"))
	require.NoError(t, err)
	assert.True(t, fi.IsDir())
	assert.Zero(t, fi.Mode()&os.ModeSymlink)

	hooksBytes, err := os.ReadFile(filepath.Join(profileHome, ".gemini", "config", "hooks.json"))
	require.NoError(t, err)
	assert.Contains(t, string(hooksBytes), "tool-profile-guard")
	assert.Contains(t, string(hooksBytes), "hook-guard tool-profile")

	// SyncHooks must also keep existing profile runtime hooks updated.
	require.NoError(t, p.SyncHooks())
	assert.FileExists(t, filepath.Join(profileHome, ".gemini", "config", "hooks.json"))
}

func TestMCPProvisioning(t *testing.T) {
	tests := []mcpProvisioningCase{
		{
			name: "discord target with github", target: TargetDiscord, withPAT: true, wantScheduler: true, wantDiscord: true, wantGitHub: true,
			wantURL:     map[string]string{"github": "http://github-mcp:4003/mcp"},
			wantHeaders: map[string]map[string]any{"github": nil},
		},
		{
			name: "config server headers pass through verbatim", target: TargetVoice, wantScheduler: true, wantGitHub: true,
			servers: config.TargetMcpConfig{Common: mcpRaw("ubereats",
				`{"serverUrl":"https://mcp.example.com/mcp?key=abc","headers":{"Authorization":"Bearer tok-123","X-Tenant":"home"}}`)},
			wantURL:     map[string]string{"ubereats": "https://mcp.example.com/mcp?key=abc"},
			wantHeaders: map[string]map[string]any{"ubereats": {"Authorization": "Bearer tok-123", "X-Tenant": "home"}},
		},
		{
			name: "voice target isolates scheduler and excludes discord services", target: TargetVoice, withPAT: true, wantScheduler: true,
			wantGitHub: true,
		},
		{name: "ephemeral target excludes scheduler and discord services", target: TargetEphemeral},
		{
			name: "ephemeral target includes ephemeral servers", target: TargetEphemeral,
			servers:     config.TargetMcpConfig{Ephemeral: mcpRaw("custom_eph", `{"serverUrl":"http://eph:8080"}`)},
			wantPresent: []string{"custom_eph"},
		},
		{
			name: "overlay custom mcp servers across targets", target: TargetVoice, wantScheduler: true, wantGitHub: true,
			servers: config.TargetMcpConfig{
				Common:    mcpRaw("custom_common", `{"serverUrl":"http://common:8080"}`),
				Voice:     mcpRaw("custom_voice", `{"serverUrl":"http://voice:8080"}`),
				Ephemeral: mcpRaw("custom_eph", `{"serverUrl":"http://eph:8080"}`),
			},
			wantPresent: []string{"custom_common", "custom_voice"},
		},
		{
			name: "overlay custom mcp server with raw non-obj value", target: TargetDiscord, wantScheduler: true, wantDiscord: true, wantGitHub: true,
			servers: config.TargetMcpConfig{Discord: mcpRaw("raw_srv", `"string_only_value"`)},
		},
		{
			name: "voice target with allowed tools filters and prunes servers", target: TargetVoice, withPAT: true,
			voiceTools: []string{"read_tool", "WRITE_TOOL"},
			servers: config.TargetMcpConfig{
				Common: mcpRaw(
					"keep_server", `{"serverUrl":"http://keep:8080","enabled_tools":["read_tool","other_tool"]}`,
					"prune_server", `{"serverUrl":"http://prune:8080","enabledTools":["other_tool"]}`,
					"stdio_server", `{"command":"npx","args":["-y","stdio"]}`,
					"sse_server", `{"url":"http://sse:8080","type":"sse"}`,
				),
				Voice: mcpRaw(
					"unconstrained_server", `{"serverUrl":"http://unconstrained:8080"}`,
				),
			},
			wantScheduler: true, wantGitHub: true,
			wantPresent: []string{"keep_server", "unconstrained_server"},
			wantAbsent:  []string{"prune_server", "stdio_server", "sse_server"},
		},
		{
			name: "voice target with empty allowed tools clears all servers", target: TargetVoice, withPAT: true,
			voiceTools:    []string{},
			wantScheduler: false, wantDiscord: false, wantGitHub: false,
			wantAbsent: []string{"scheduler", "memory", "github"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runMCPProvisioningCase(t, tc)
		})
	}
}

func assertVoiceAllowedPresent(t *testing.T, servers map[string]any, wantPresent []string, wantTools map[string][]string) {
	t.Helper()
	for _, name := range wantPresent {
		entry, ok := servers[name].(map[string]any)
		require.True(t, ok, "expected server %q to be present", name)
		if want, ok := wantTools[name]; ok {
			got, _ := entry["enabledTools"].([]string)
			assert.Equal(t, want, got, "server %q enabledTools = %v", name, entry["enabledTools"])
		}
		assert.NotContains(t, entry, "enabled_tools", "server %q retained enabled_tools key", name)
	}
}

func assertVoiceAllowedAbsent(t *testing.T, servers map[string]any, wantAbsent []string) {
	t.Helper()
	for _, name := range wantAbsent {
		assert.Nil(t, servers[name], "expected server %q to be absent", name)
	}
}

func TestApplyVoiceAllowedTools(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		allowedTools []string
		servers      map[string]any
		wantPresent  []string
		wantAbsent   []string
		wantTools    map[string][]string
	}{
		{
			name:         "nil allowed tools leaves servers untouched",
			allowedTools: nil,
			servers: map[string]any{
				"s1":    map[string]any{"enabledTools": []string{"t1"}},
				"stdio": map[string]any{"command": "npx"},
				"sse":   map[string]any{"url": "http://sse", "type": "sse"},
			},
			wantPresent: []string{"s1", "stdio", "sse"},
			wantTools:   map[string][]string{"s1": {"t1"}},
		},
		{
			name:         "only whitespace tool names clears all servers",
			allowedTools: []string{"  ", ""},
			servers: map[string]any{
				"s1": map[string]any{"serverUrl": "http://s1"},
			},
			wantAbsent: []string{"s1"},
		},
		{
			name:         "normalizes lowercase trims and deduplicates allowed tools",
			allowedTools: []string{"  TOOL_A ", "tool_a", "Tool_B"},
			servers: map[string]any{
				"unconstrained": map[string]any{"serverUrl": "http://u"},
				"intersected":   map[string]any{"serverUrl": "http://i", "enabled_tools": []string{"tool_b", "tool_c"}},
				"disjoint":      map[string]any{"serverUrl": "http://d", "enabledTools": []string{"tool_c"}},
			},
			wantPresent: []string{"unconstrained", "intersected"},
			wantAbsent:  []string{"disjoint"},
			wantTools: map[string][]string{
				"unconstrained": {"tool_a", "tool_b"},
				"intersected":   {"tool_b"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			applyAllowedTools(tc.servers, tc.allowedTools)
			assertVoiceAllowedPresent(t, tc.servers, tc.wantPresent, tc.wantTools)
			assertVoiceAllowedAbsent(t, tc.servers, tc.wantAbsent)
		})
	}
}

func TestMCPProvisioning_FallbacksAndErrors(t *testing.T) {
	tests := []mcpFallbacksAndErrorsCase{
		{name: "nil config yields no servers", target: TargetVoice, nilCfg: true},
		{
			name: "invalid json raw value is preserved verbatim and fails the marshal", target: TargetDiscord,
			noDefaults: true,
			servers:    config.TargetMcpConfig{Discord: mcpRaw("invalid_srv", `{not-valid-json`)}, wantEmpty: true,
		},
		{name: "SyncMCP error bubbles up when primary config write fails", blocker: "home/.gemini/config", wantSyncErr: true},
		{name: "SyncMCP error bubbles up when runtime config write fails", blocker: "data/runtimes/discord/.gemini/config", wantSyncErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runMCPFallbacksAndErrorsCase(t, tc)
		})
	}
}

func assertMCPHeaders(t *testing.T, name string, srv map[string]any, want map[string]any) {
	t.Helper()
	got, has := srv["headers"]
	if want == nil {
		assert.False(t, has, "%s headers = %+v, want no headers key", name, got)
		return
	}
	assert.Equal(t, want, got, "%s headers", name)
}

type skillsProvisioningCase struct {
	name             string
	target           RuleTarget
	superpowers      bool
	customFiles      map[string]string // extra files in the custom skills dir
	targetFiles      map[string]string // files pre-seeded in the target skills dir
	homeDirs         []string          // legacy dirs pre-created under home
	blockTarget      bool              // target skills dir is a regular file
	legacySymlinkDir bool              // target skills dir is a legacy symlink
	symlinkFail      string            // symlinkSkill fails for links with this suffix; "*" fails all
	renameFail       int               // renameSkill fails the first N calls; -1 fails all
	removeAllErr     bool
	wantLinked       bool // the target's skill set is linked
	wantAbsent       []string
	wantSymlink      []string
}

// installSkillFaults swaps the skill filesystem seams for failing fakes and restores them on cleanup.
func installSkillFaults(t *testing.T, symlinkFail string, renameFail int, removeAllErr bool) {
	t.Helper()
	origRemoveAll, origSymlink, origRename := removeAllSkills, symlinkSkill, renameSkill
	t.Cleanup(func() { removeAllSkills, symlinkSkill, renameSkill = origRemoveAll, origSymlink, origRename })
	if removeAllErr {
		removeAllSkills = func(string) error { return errors.New("simulated removeAll error") }
	}
	if symlinkFail != "" {
		symlinkSkill = func(oldname, newname string) error {
			if symlinkFail == "*" || strings.HasSuffix(newname, symlinkFail) {
				return errors.New("simulated symlink error")
			}
			return origSymlink(oldname, newname)
		}
	}
	if renameFail != 0 {
		calls := 0
		renameSkill = func(oldpath, newpath string) error {
			calls++
			if renameFail < 0 || calls <= renameFail {
				return errors.New("simulated rename error")
			}
			return origRename(oldpath, newpath)
		}
	}
}

func TestSweepOrphanedSymlinks(t *testing.T) {
	tests := []struct {
		name           string
		removeErr      error
		wantBrokenGone bool
	}{
		{name: "removes broken links, keeps valid links and files, skips missing dirs", wantBrokenGone: true},
		{name: "remove error leaves broken link in place", removeErr: errors.New("simulated sweep remove error")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origRemove := removeSkill
			t.Cleanup(func() { removeSkill = origRemove })
			if tc.removeErr != nil {
				removeSkill = func(string) error { return tc.removeErr }
			}
			tmpTarget := t.TempDir()
			validSrc := t.TempDir()
			writeTestFile(t, filepath.Join(validSrc, "file.txt"), "ok")
			validLink := filepath.Join(tmpTarget, "valid")
			brokenLink := filepath.Join(tmpTarget, "broken")
			require.NoError(t, os.Symlink(validSrc, validLink))
			require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "nonexistent"), brokenLink))
			plainFile := writeTestFile(t, filepath.Join(tmpTarget, "regular.txt"), "keep")

			sweepOrphanedSymlinks([]string{filepath.Join(tmpTarget, "missing_dir"), tmpTarget})

			_, err := os.Lstat(brokenLink)
			assert.Equal(t, tc.wantBrokenGone, os.IsNotExist(err), "broken symlink removed")
			_, err = os.Lstat(validLink)
			assert.NoError(t, err, "valid symlink was improperly removed")
			_, err = os.Stat(plainFile)
			assert.NoError(t, err, "plain file was improperly removed")
		})
	}
}

func assertSkillTargetRules(t *testing.T, target RuleTarget, superpowers bool, found map[string]bool) {
	t.Helper()
	switch target {
	case TargetDiscord:
		assert.True(t, found["custom-skill"] && found["discord-skill"] && superpowers == found["brainstorming"] && !found["voice-skill"], "unexpected skills for discord target: %v", found)
	case TargetVoice:
		assert.True(t, found["custom-skill"] && found["voice-skill"] && !found["discord-skill"] && !found["brainstorming"], "unexpected skills for voice target: %v", found)
	case TargetEphemeral:
		assert.True(t, found["eph-skill"] && !found["custom-skill"] && !found["discord-skill"] && !found["voice-skill"] && !found["brainstorming"], "unexpected skills for ephemeral target: %v", found)
	}
}

func assertSkillEntries(t *testing.T, tc skillsProvisioningCase, installed int, targetSkillsDir string) {
	t.Helper()
	if tc.blockTarget {
		return
	}
	if tc.wantLinked && tc.target != TargetEphemeral {
		require.NotZero(t, installed, "expected installed skills > 0 for target %s", tc.target)
	}
	found := make(map[string]bool)
	entries, err := os.ReadDir(targetSkillsDir)
	require.NoError(t, err, "ReadDir(%s)", targetSkillsDir)
	for _, e := range entries {
		found[e.Name()] = true
	}
	for _, name := range tc.wantAbsent {
		assert.False(t, found[name], "expected %s absent from target skills dir: %v", name, found)
	}
	for _, name := range tc.wantSymlink {
		fi, err := os.Lstat(filepath.Join(targetSkillsDir, name))
		if assert.NoError(t, err, "expected %s to be a symlink", name) {
			assert.NotZero(t, fi.Mode()&os.ModeSymlink, "expected %s to be a symlink: fi=%v", name, fi)
		}
	}
	if tc.wantLinked {
		assertSkillTargetRules(t, tc.target, tc.superpowers, found)
	}
}

func runSkillsProvisioningCase(t *testing.T, tc skillsProvisioningCase) {
	t.Helper()
	tmpHome := t.TempDir()
	tmpData := t.TempDir()
	p := newDisabledProvisioner(t, tmpHome, tmpData)

	customDir := t.TempDir()
	writeTestFile(t, filepath.Join(customDir, "README.txt"), "readme")
	writeSkillFixture(t, customDir, "common/custom-skill/SKILL.md", "---\nname: custom-skill\n---\nCustom skill body")
	writeSkillFixture(t, customDir, "discord/discord-skill/SKILL.md", "---\nname: discord-skill\n---\nDiscord only body")
	writeSkillFixture(t, customDir, "voice/voice-skill/SKILL.md", "---\nname: voice-skill\n---\nVoice only body")
	writeSkillFixture(t, customDir, "ephemeral/eph-skill/SKILL.md", "---\nname: eph-skill\n---\nEphemeral only body")
	for rel, content := range tc.customFiles {
		writeSkillFixture(t, customDir, rel, content)
	}
	p.SetCustomSkillsDir(customDir)

	p.SetSuperpowersDir("")
	if tc.superpowers {
		spDir := t.TempDir()
		writeSkillFixture(t, spDir, "brainstorming/SKILL.md", "---\nname: brainstorming\n---\nSuperpower body")
		p.SetSuperpowersDir(spDir)
	}

	targetSkillsDir := filepath.Join(tmpHome, ".gemini", "config", "skills")
	if tc.blockTarget {
		writeTestFile(t, targetSkillsDir, "file blocker")
	}
	if tc.legacySymlinkDir {
		require.NoError(t, os.MkdirAll(filepath.Dir(targetSkillsDir), 0o755))
		require.NoError(t, os.Symlink(t.TempDir(), targetSkillsDir))
	}
	for rel, content := range tc.targetFiles {
		writeTestFile(t, filepath.Join(targetSkillsDir, rel), content)
	}
	for _, rel := range tc.homeDirs {
		require.NoError(t, os.MkdirAll(filepath.Join(tmpHome, rel), 0o755))
	}
	installSkillFaults(t, tc.symlinkFail, tc.renameFail, tc.removeAllErr)

	require.NoError(t, p.SyncSkills(), "SyncSkills failed")
	installed := p.LinkTargetSkills(targetSkillsDir, tc.target)
	assertSkillEntries(t, tc, installed, targetSkillsDir)
}

func TestSkillsProvisioning(t *testing.T) {
	tests := []skillsProvisioningCase{
		{name: "discord target receives common and target skills and superpowers", target: TargetDiscord, superpowers: true, wantLinked: true},
		{name: "voice target excludes superpowers and discord skills", target: TargetVoice, superpowers: true, wantLinked: true},
		{name: "ephemeral target links exclusively ephemeral skills", target: TargetEphemeral, superpowers: true, wantLinked: true},
		{
			name: "torn read skips zero-byte SKILL.md", target: TargetDiscord, wantLinked: true,
			customFiles: map[string]string{"common/torn-skill/SKILL.md": ""}, wantAbsent: []string{"torn-skill"},
		},
		{
			name: "flat skill warning on un-nested root skill", target: TargetDiscord, wantLinked: true,
			customFiles: map[string]string{"flat-root-skill/SKILL.md": "---\nname: flat\n---\nFlat body"}, wantAbsent: []string{"flat-root-skill"},
		},
		{
			name: "active reconciliation prunes unauthorized skills", target: TargetDiscord, wantLinked: true,
			targetFiles: map[string]string{"unauthorized-rogue-skill": "rogue", "stale-skill.tmp": "tmp"}, wantAbsent: []string{"unauthorized-rogue-skill"},
		},
		{name: "target skills directory is existing legacy symlink", target: TargetDiscord, legacySymlinkDir: true, wantLinked: true},
		{
			name: "cleans up legacy skills and plugins directories", target: TargetDiscord, wantLinked: true,
			homeDirs: []string{".gemini/skills", ".gemini/config/plugins/superpowers"},
		},
		{
			name: "logs warning and handles legacy remove errors", target: TargetDiscord, homeDirs: []string{".gemini/skills"}, removeAllErr: true,
			wantLinked: true,
		},
		{name: "target skills directory creation blocked by file", target: TargetDiscord, blockTarget: true},
		{name: "symlink tmp fails and triggers direct symlink fallback", target: TargetDiscord, symlinkFail: ".tmp", wantLinked: true},
		{name: "both tmp and direct symlink fail gracefully", target: TargetDiscord, symlinkFail: "*"},
		{
			name: "rename fails and triggers destination removal fallback", target: TargetDiscord, wantLinked: true,
			targetFiles: map[string]string{"custom-skill": "existing"}, renameFail: 1,
		},
		{
			name: "replacing existing skill directory does not leave tmp symlink", target: TargetDiscord, wantLinked: true,
			targetFiles: map[string]string{"custom-skill/stale.txt": "old content"},
			wantAbsent:  []string{"custom-skill.tmp"}, wantSymlink: []string{"custom-skill"},
		},
		{name: "rename total failure cleans up tmp symlink", target: TargetDiscord, renameFail: -1, wantAbsent: []string{"custom-skill.tmp"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSkillsProvisioningCase(t, tc)
		})
	}
}

type syncHooksCase struct {
	name             string
	nilProv          bool
	emptyHome        bool
	withDataDir      bool
	withCustomAssets bool
	withCandidates   bool
	hooksDirIsFile   bool
	blockConfig      bool
	blockHooksDir    bool
	blockCodexDir    bool
}

func assertRuntimeHooksOutputs(t *testing.T, tc syncHooksCase, tmpHome, tmpData string) {
	t.Helper()
	for _, target := range allRuntimeTargets {
		rtHooksJSON := filepath.Join(tmpData, "runtimes", string(target), ".gemini", "config", "hooks.json")
		assert.FileExists(t, rtHooksJSON, "expected hooks.json in runtime %s", target)
		rtClaudeSettings := filepath.Join(tmpData, "runtimes", string(target), ".claude", "settings.json")
		assert.FileExists(t, rtClaudeSettings, "expected settings.json in claude runtime %s", target)
		rtCodexHooks := filepath.Join(tmpData, "runtimes", string(target), ".codex", "hooks.json")
		assert.FileExists(t, rtCodexHooks, "expected hooks.json in codex runtime %s", target)
		rtMuseSettings := filepath.Join(tmpData, "runtimes", string(target), ".config", "muse", "settings.json")
		assert.FileExists(t, rtMuseSettings, "expected settings.json in muse runtime %s", target)
		if !tc.withCustomAssets {
			// Check the three compiled-in engine configs; agy's hooks.json may come from /share/aerial before merge.
			for _, f := range []string{rtClaudeSettings, rtCodexHooks, rtMuseSettings} {
				data, err := os.ReadFile(f)
				require.NoError(t, err, "read %s", f)
				assert.NotContains(t, string(data), "hook-guard post-thought", "unexpected post-thought hook in %s", f)
				assert.Contains(t, string(data), "hook-guard pre-invocation", "expected pre-invocation hook in %s", f)
			}
		}
	}
	primaryClaudeSettings := filepath.Join(tmpHome, ".claude", "settings.json")
	assert.FileExists(t, primaryClaudeSettings, "expected settings.json in primary claude home")
	primaryMuseSettings := filepath.Join(tmpHome, ".config", "muse", "settings.json")
	assert.FileExists(t, primaryMuseSettings, "expected settings.json in primary muse home")
	if !tc.blockCodexDir {
		primaryCodexHooks := filepath.Join(tmpHome, ".codex", "hooks.json")
		assert.FileExists(t, primaryCodexHooks, "expected hooks.json in primary codex home")
	}
}

func assertCustomHooksOutputs(t *testing.T, p *Provisioner, tmpHome string) {
	t.Helper()
	scriptPath := filepath.Join(tmpHome, ".gemini", "config", "hooks", "custom_guard.py")
	fi, err := os.Stat(scriptPath)
	require.NoError(t, err, "expected copied script at %s", scriptPath)
	assert.NotZero(t, fi.Mode().Perm()&0o111, "expected executable script permissions, got %v", fi.Mode().Perm())
	assert.NoError(t, p.SyncHooks(), "second SyncHooks call failed")
}

func assertSyncHooksOutputs(t *testing.T, tc syncHooksCase, p *Provisioner, tmpHome, tmpData string) {
	t.Helper()
	if tc.withDataDir {
		assertRuntimeHooksOutputs(t, tc, tmpHome, tmpData)
	}
	if tc.withCustomAssets && !tc.blockHooksDir && !tc.blockConfig {
		assertCustomHooksOutputs(t, p, tmpHome)
	}
}

func runSyncHooksCase(t *testing.T, tc syncHooksCase) {
	t.Helper()
	if tc.nilProv {
		var pNil *Provisioner
		require.NoError(t, pNil.SyncHooks(), "expected nil error on nil provisioner")
		return
	}
	if tc.emptyHome {
		pEmpty := newDisabledProvisioner(t, "", "")
		require.NoError(t, pEmpty.SyncHooks(), "expected nil error on empty homeDir")
		return
	}

	tmpHome := t.TempDir()
	var tmpData string
	if tc.withDataDir {
		tmpData = t.TempDir()
	}

	p := newDisabledProvisioner(t, tmpHome, tmpData)

	if tc.blockConfig {
		writeTestFile(t, filepath.Join(tmpHome, ".gemini", "config"), "file blocker")
	}
	if tc.blockHooksDir {
		writeTestFile(t, filepath.Join(tmpHome, ".gemini", "config", "hooks"), "file blocker")
	}
	if tc.blockCodexDir {
		writeTestFile(t, filepath.Join(tmpHome, ".codex"), "file blocker")
	}
	if tc.withCustomAssets {
		sourceDir := t.TempDir()
		writeTestFile(t, filepath.Join(sourceDir, "hooks.json"), `{"custom-guard":{"PreToolUse":[]}}`)
		writeTestFile(t, filepath.Join(sourceDir, "custom_guard.py"), "#!/usr/bin/env python3\nprint('ok')\n")
		p.SetHooksDir(sourceDir)
	}
	if tc.withCandidates {
		sourceDir := t.TempDir()
		origPaths := DefaultHooksSearchPaths
		defer func() { DefaultHooksSearchPaths = origPaths }()
		DefaultHooksSearchPaths = []string{sourceDir}
		require.NoError(t, os.MkdirAll(filepath.Join(sourceDir, "subfolder"), 0o755), "MkdirAll")
		require.NoError(t, os.Symlink(filepath.Join(sourceDir, "nonexistent"), filepath.Join(sourceDir, "broken.sh")), "Symlink")
		p.SetHooksDir("")
	}
	if tc.hooksDirIsFile {
		p.SetHooksDir(writeTestFile(t, filepath.Join(tmpHome, "file.txt"), "not a dir"))
	}

	require.NoError(t, p.SyncHooks(), "SyncHooks failed")

	assertSyncHooksOutputs(t, tc, p, tmpHome, tmpData)
}

func TestSyncHooks(t *testing.T) {
	tests := []syncHooksCase{
		{name: "nil provisioner", nilProv: true},
		{name: "empty home", emptyHome: true},
		{name: "default canonical across runtimes", withDataDir: true},
		{name: "custom hooks and executable scripts", withCustomAssets: true},
		{name: "candidate search with subfolder and broken symlink", withCandidates: true},
		{name: "hooksDir points to plain file", hooksDirIsFile: true},
		{name: "config directory blocked by file", blockConfig: true},
		{name: "hooks scripts directory blocked by file", withCustomAssets: true, blockHooksDir: true},
		{name: "codex directory blocked by file", blockCodexDir: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSyncHooksCase(t, tc)
		})
	}
}

// authEngineLayout is the per-engine credential layout shared by the codex and muse seeding contract.
type authEngineLayout struct {
	dataSub string // canonical dir under dataDir
	homeSub string // canonical dir under home (no dataDir) and the primary link dir
}

var authEngineLayouts = map[string]authEngineLayout{
	config.EngineCodex: {"codex", ".codex"},
	config.EngineMuse:  {"muse", filepath.Join(".config", "muse")},
}

func setEngineAuthSource(p *Provisioner, engine, path string) {
	if p == nil {
		return
	}
	if engine == config.EngineCodex {
		p.SetCodexAuthSourcePath(path)
	} else {
		p.SetMuseAuthSourcePath(path)
	}
}

func provisionEngineAuth(p *Provisioner, engine string) error {
	if engine == config.EngineCodex {
		return p.provisionCodexAuthState()
	}
	return p.provisionMuseAuthState()
}

type authStateCase struct {
	name         string
	engine       string
	nilProv      bool
	emptyHome    bool
	noDataDir    bool
	source       string
	existingAuth string
	existingSHA  string // "match_source" = sha256 of source
	blockDir     bool
	wantErr      bool
	wantAuth     string
	wantSHA      string // "match_source" = sha256 of source
}

func resolveAuthSHA(sha, source string) string {
	if sha == "match_source" {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(source)))
	}
	return sha
}

func assertAuthStateOutput(t *testing.T, tc authStateCase, layout authEngineLayout, canonicalDir, tmpHome, tmpData string, p *Provisioner) {
	t.Helper()
	data, rErr := os.ReadFile(filepath.Join(canonicalDir, "auth.json"))
	require.NoError(t, rErr, "read auth.json")
	require.Equal(t, tc.wantAuth, string(data), "auth.json")
	wantSHA := resolveAuthSHA(tc.wantSHA, tc.source)
	shaData, sErr := os.ReadFile(filepath.Join(canonicalDir, ".auth.seed-sha256"))
	require.NoError(t, sErr, "read .auth.seed-sha256")
	require.Equal(t, wantSHA, strings.TrimSpace(string(shaData)), ".auth.seed-sha256")
	if tmpData == "" {
		return
	}
	links := []string{filepath.Join(tmpHome, layout.homeSub, "auth.json")}
	for _, target := range allRuntimeTargets {
		links = append(links, filepath.Join(p.runtimeHomeDir(target), layout.homeSub, "auth.json"))
	}
	for _, link := range links {
		fi, lErr := os.Lstat(link)
		require.NoError(t, lErr, "expected %s auth symlink at %s", tc.engine, link)
		require.NotZero(t, fi.Mode()&os.ModeSymlink, "expected %s auth symlink at %s", tc.engine, link)
	}
}

func runAuthStateCase(t *testing.T, tc authStateCase) {
	t.Helper()
	layout := authEngineLayouts[tc.engine]
	if tc.nilProv || tc.emptyHome {
		var p *Provisioner
		if tc.emptyHome {
			p = newDisabledProvisioner(t, "", "")
		}
		require.NoError(t, provisionEngineAuth(p, tc.engine), "provision %s auth: expected nil error", tc.engine)
		return
	}

	tmpHome := t.TempDir()
	var tmpData string
	canonicalDir := filepath.Join(tmpHome, layout.homeSub)
	if !tc.noDataDir {
		tmpData = t.TempDir()
		canonicalDir = filepath.Join(tmpData, layout.dataSub)
	}
	p := newDisabledProvisioner(t, tmpHome, tmpData)

	if tc.blockDir {
		writeTestFile(t, canonicalDir, "blocker")
	}
	if tc.existingAuth != "" {
		writeTestFile(t, filepath.Join(canonicalDir, "auth.json"), tc.existingAuth)
	}
	if tc.existingSHA != "" {
		writeTestFile(t, filepath.Join(canonicalDir, ".auth.seed-sha256"), resolveAuthSHA(tc.existingSHA, tc.source))
	}
	setEngineAuthSource(p, tc.engine, "")
	if tc.source != "" {
		setEngineAuthSource(p, tc.engine, writeTestFile(t, filepath.Join(tmpHome, "source-auth.json"), tc.source))
	}

	err := provisionEngineAuth(p, tc.engine)
	require.Equal(t, tc.wantErr, err != nil, "provision %s auth error = %v", tc.engine, err)
	if !tc.wantErr && tc.wantAuth != "" {
		assertAuthStateOutput(t, tc, layout, canonicalDir, tmpHome, tmpData, p)
	}
}

func TestProvisionAuthState(t *testing.T) {
	tests := []authStateCase{
		{name: "codex nil provisioner", engine: config.EngineCodex, nilProv: true},
		{name: "codex empty home", engine: config.EngineCodex, emptyHome: true},
		{
			name: "codex missing auth seeds from source", engine: config.EngineCodex, source: `{"tokens":"seed1"}`, wantAuth: `{"tokens":"seed1"}`,
			wantSHA: "match_source",
		},
		{
			name: "codex preserves live rotated refresh tokens when seed sha matches", engine: config.EngineCodex, source: `{"tokens":"seed1"}`,
			existingAuth: `{"tokens":"refreshed"}`, existingSHA: "match_source", wantAuth: `{"tokens":"refreshed"}`, wantSHA: "match_source",
		},
		{
			name: "codex overwrites auth when source seed sha differs", engine: config.EngineCodex, source: `{"tokens":"seed2"}`,
			existingAuth: `{"tokens":"old"}`, existingSHA: "old-sha", wantAuth: `{"tokens":"seed2"}`, wantSHA: "match_source",
		},
		{
			name: "codex seeds into home .codex when dataDir is empty", engine: config.EngineCodex, noDataDir: true,
			source: `{"tokens":"home-seed"}`, wantAuth: `{"tokens":"home-seed"}`, wantSHA: "match_source",
		},
		{name: "codex empty source content is skipped", engine: config.EngineCodex, source: "   "},
		{
			name: "codex mkdir failure returns error when dir is file blocker", engine: config.EngineCodex, source: `{"tokens":"seed"}`,
			blockDir: true, wantErr: true,
		},
		{name: "muse nil provisioner", engine: config.EngineMuse, nilProv: true},
		{name: "muse empty home", engine: config.EngineMuse, emptyHome: true},
		{
			name: "muse missing auth seeds from source", engine: config.EngineMuse, source: `{"jwt":"muse1"}`, wantAuth: `{"jwt":"muse1"}`,
			wantSHA: "match_source",
		},
		{
			name: "muse overwrites auth when source seed sha differs", engine: config.EngineMuse, source: `{"jwt":"muse2"}`,
			existingAuth: `{"jwt":"stale"}`, existingSHA: "stale-digest", wantAuth: `{"jwt":"muse2"}`, wantSHA: "match_source",
		},
		{
			name: "muse seeds into home config when dataDir is empty", engine: config.EngineMuse, noDataDir: true,
			source: `{"jwt":"home-token"}`, wantAuth: `{"jwt":"home-token"}`, wantSHA: "match_source",
		},
		{
			name: "muse mkdir failure returns error when dir is file blocker", engine: config.EngineMuse, source: `{"jwt":"token"}`, blockDir: true,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runAuthStateCase(t, tc)
		})
	}
}

func setupPruneTestFiles(baseDir string, setupFiles []string) {
	for _, spec := range setupFiles {
		if rel, ok := strings.CutPrefix(spec, "file:"); ok {
			full := filepath.Join(baseDir, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				panic(err)
			}
			if err := os.WriteFile(full, []byte("data"), 0o644); err != nil {
				panic(err)
			}
			continue
		}
		if rel, ok := strings.CutPrefix(spec, "dir:"); ok {
			full := filepath.Join(baseDir, rel)
			if err := os.MkdirAll(full, 0o755); err != nil {
				panic(err)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(spec, "symlink:"); ok {
			parts := strings.Split(rest, "->")
			target := filepath.Join(baseDir, parts[0])
			link := filepath.Join(baseDir, parts[1])
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				panic(err)
			}
			if err := os.Symlink(target, link); err != nil {
				panic(err)
			}
		}
	}
}

func TestPruneAgyLogDirs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		nilProv       bool
		withDataDir   bool
		setupFiles    []string
		wantRemoved   []string
		wantPreserved []string
	}{
		{name: "nil provisioner is safe", nilProv: true},
		{
			name:        "removes cli-*.log and preserves other entries across primary and runtimes",
			withDataDir: true,
			setupFiles: []string{
				"file:primary/.gemini/antigravity-cli/log/cli-12345.log",
				"file:primary/.gemini/antigravity-cli/log/cli-debug.log",
				"file:primary/.gemini/antigravity-cli/log/other.log",
				"file:primary/.gemini/antigravity-cli/log/cli-info.txt",
				"dir:primary/.gemini/antigravity-cli/log/cli-sub.log",
				"file:runtimes/discord/.gemini/antigravity-cli/log/cli-999.log",
				"file:runtimes/discord/.gemini/antigravity-cli/log/keep.log",
				"file:runtimes/voice/.gemini/antigravity-cli/log/cli-voice.log",
				"file:runtimes/ephemeral/.gemini/antigravity-cli/log/cli-eph.log",
			},
			wantRemoved: []string{
				"primary/.gemini/antigravity-cli/log/cli-12345.log",
				"primary/.gemini/antigravity-cli/log/cli-debug.log",
				"runtimes/discord/.gemini/antigravity-cli/log/cli-999.log",
				"runtimes/voice/.gemini/antigravity-cli/log/cli-voice.log",
				"runtimes/ephemeral/.gemini/antigravity-cli/log/cli-eph.log",
			},
			wantPreserved: []string{
				"primary/.gemini/antigravity-cli/log/other.log",
				"primary/.gemini/antigravity-cli/log/cli-info.txt",
				"primary/.gemini/antigravity-cli/log/cli-sub.log",
				"runtimes/discord/.gemini/antigravity-cli/log/keep.log",
			},
		},
		{
			name:        "preserves symlink log file",
			withDataDir: false,
			setupFiles: []string{
				"file:primary/target.txt",
				"symlink:primary/target.txt->primary/.gemini/antigravity-cli/log/cli-symlink.log",
			},
			wantPreserved: []string{
				"primary/.gemini/antigravity-cli/log/cli-symlink.log",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilProv {
				var p *Provisioner
				p.pruneAgyLogDirs()
				return
			}

			baseDir := t.TempDir()
			primaryHome := filepath.Join(baseDir, "primary")
			var dataDir string
			if tc.withDataDir {
				dataDir = baseDir
			}

			setupPruneTestFiles(baseDir, tc.setupFiles)

			p := newDisabledProvisioner(t, primaryHome, dataDir)
			p.pruneAgyLogDirs()

			for _, rel := range tc.wantRemoved {
				full := filepath.Join(baseDir, rel)
				_, err := os.Lstat(full)
				assert.True(t, os.IsNotExist(err), "expected %s to be removed, but it exists", rel)
			}
			for _, rel := range tc.wantPreserved {
				full := filepath.Join(baseDir, rel)
				_, err := os.Lstat(full)
				assert.NoError(t, err, "expected %s to be preserved", rel)
			}
		})
	}
}

func TestResolveCodexAuthDir(t *testing.T) {
	t.Parallel()
	homeDir, dataDir := t.TempDir(), t.TempDir()
	require.Equal(t, filepath.Join(homeDir, ".codex"), newDisabledProvisioner(t, homeDir, "").resolveCodexAuthDir(), "resolveCodexAuthDir() without dataDir")
	p := newDisabledProvisioner(t, homeDir, dataDir)
	require.Equal(t, filepath.Join(dataDir, "codex"), p.resolveCodexAuthDir(), "resolveCodexAuthDir() fallback")
	sharedDir := filepath.Join(dataDir, "codex-auth")
	require.NoError(t, os.MkdirAll(sharedDir, 0o755), "mkdir codex-auth")
	require.Equal(t, sharedDir, p.resolveCodexAuthDir(), "resolveCodexAuthDir() with codex-auth")
}

func TestProvisionCodexAuthStatePromotesNewerRegularFile(t *testing.T) {
	t.Parallel()
	homeDir, dataDir := t.TempDir(), t.TempDir()
	sharedDir := filepath.Join(dataDir, "codex-auth")
	require.NoError(t, os.MkdirAll(sharedDir, 0o755), "mkdir codex-auth")
	seedPayload := `{"last_refresh":"2026-12-01T10:00:00Z","rev":"seed"}`
	refreshedPayload := `{"last_refresh":"2026-12-01T11:00:00Z","rev":"refreshed"}`
	olderPayload := `{"last_refresh":"2026-12-01T09:00:00Z","rev":"older"}`

	p := newDisabledProvisioner(t, homeDir, dataDir)
	p.SetCodexAuthSourcePath(writeTestFile(t, filepath.Join(homeDir, "source-codex-auth.json"), seedPayload))
	require.NoError(t, p.provisionCodexAuthState(), "initial provisionCodexAuthState()")

	// Simulate codex replacing runtime symlink with a newer regular file and primary with an older file.
	discordAuth := filepath.Join(p.runtimeHomeDir("discord"), ".codex", "auth.json")
	primaryAuth := filepath.Join(homeDir, ".codex", "auth.json")
	_ = os.Remove(discordAuth)
	_ = os.Remove(primaryAuth)
	writeTestFile(t, discordAuth, refreshedPayload)
	writeTestFile(t, primaryAuth, olderPayload)

	require.NoError(t, p.provisionCodexAuthState(), "re-provisionCodexAuthState()")
	got, err := os.ReadFile(filepath.Join(sharedDir, "auth.json"))
	require.NoError(t, err, "read canonical auth.json")
	require.Equal(t, refreshedPayload, string(got), "canonical auth.json")
	fi, err := os.Lstat(discordAuth)
	require.NoError(t, err, "expected discord auth.json to be re-symlinked")
	require.NotZero(t, fi.Mode()&os.ModeSymlink, "expected discord auth.json to be re-symlinked")
}

func TestPromoteNewerCodexAuthIgnoresOlderAndSymlinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	canonicalAuth := filepath.Join(dir, "canonical", "auth.json")
	canonicalPayload := `{"last_refresh":"2026-12-01T12:00:00Z","rev":"canonical"}`
	writeTestFile(t, canonicalAuth, canonicalPayload)

	olderPath := writeTestFile(t, filepath.Join(dir, "older.json"), `{"last_refresh":"2026-12-01T11:00:00Z","rev":"older"}`)
	newerTarget := writeTestFile(t, filepath.Join(dir, "newer-target.json"), `{"last_refresh":"2026-12-01T13:00:00Z","rev":"symlink-target"}`)
	symlinkPath := filepath.Join(dir, "symlink.json")
	require.NoError(t, os.Symlink(newerTarget, symlinkPath), "symlink candidate")
	require.NoError(t, promoteNewerCodexAuth(canonicalAuth, olderPath, symlinkPath), "promoteNewerCodexAuth()")
	got, err := os.ReadFile(canonicalAuth)
	require.NoError(t, err, "read canonical auth.json")
	require.Equal(t, canonicalPayload, string(got), "canonical auth.json")
}
