package env

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func (p *Provisioner) SetCustomSkillsDir(dir string) { p.customSkillsDir = dir }
func (p *Provisioner) SetSuperpowersDir(dir string)  { p.superpowersDir = dir }
func (p *Provisioner) SetAgentsSkillsDir(dir string) { p.agentsSkillsDir = dir }
func (p *Provisioner) SetAerialRulesDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.aerialRulesDir = dir
}

func (p *Provisioner) SetConfigRulesDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.configRulesDir = dir
}

func (p *Provisioner) SetHooksDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hooksDir = dir
}

func (p *Provisioner) SetCustomHooksDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.customHooksDir = dir
}

func (p *Provisioner) SetOAuthTokenSourcePath(path string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.oauthTokenSourcePath = path
}

func (p *Provisioner) SetCodexAuthSourcePath(path string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.codexAuthSourcePath = path
}

func (p *Provisioner) SetMuseAuthSourcePath(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.museAuthSourcePath = path
}

func newTestConfig(mutators ...func(*config.ConfigData)) *config.Config {
	data := config.DefaultConfigData()
	data.CredentialSources = config.CredentialSources{OAuth: config.CredentialSource{Disabled: true}, Codex: config.CredentialSource{Disabled: true}}
	data.DatabaseURL, data.Port = ":memory:", "0"
	data.DiscordToken, data.APIKey, data.HarnessAPIKey, data.GitHubPAT = "", "", "", ""
	data.GeminiHomeDir = filepath.Join(os.TempDir(), "aerial-test-gemini")
	data.DataDir = filepath.Join(os.TempDir(), "aerial-test-data")
	for _, fn := range mutators {
		if fn != nil {
			fn(data)
		}
	}
	return config.NewFromData(data)
}

func writeTestFile(t *testing.T, path, content string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755), "mkdir %s", filepath.Dir(path))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644), "write %s", path)
	return path
}

func newTestProvisioner(t *testing.T, aerialFiles, configFiles map[string]string) *Provisioner {
	t.Helper()
	aerialDir := filepath.Join(t.TempDir(), "aerial")
	configDir := filepath.Join(t.TempDir(), "config")
	for rel, c := range aerialFiles {
		writeTestFile(t, filepath.Join(aerialDir, rel), c)
	}
	for rel, c := range configFiles {
		writeTestFile(t, filepath.Join(configDir, rel), c)
	}
	p := newDisabledProvisioner(t, t.TempDir(), t.TempDir())
	p.SetAerialRulesDir(aerialDir)
	p.SetConfigRulesDir(configDir)
	return p
}

func writeSkillFixture(t *testing.T, baseDir, relPath, content string) string {
	t.Helper()
	return writeTestFile(t, filepath.Join(baseDir, relPath), content)
}

type provisionerInitCase struct {
	name              string
	optSkillsErr      bool
	optSuperpowersOk  bool
	agentsSkillsApp   bool
	nilConfig         bool
	testSetters       bool
	testNilReceiver   bool
	expectedHome      string
	expectedData      string
	expectedSkillsDir string
}

func assertNilReceiver(t *testing.T) {
	t.Helper()
	var pNil *Provisioner
	pNil.SetOAuthTokenSourcePath("/ignored")
	pNil.SetCodexAuthSourcePath("/ignored")

	assert.NoError(t, pNil.Sync(context.Background(), nil), "expected nil error on Sync with nil receiver")
	assert.NoError(t, pNil.SyncRules(), "expected nil error on SyncRules with nil receiver")
	assert.NoError(t, pNil.SyncMCP(context.Background(), nil), "expected nil error on SyncMCP with nil receiver")
	assert.NoError(t, pNil.SyncSkills(), "expected nil error on SyncSkills with nil receiver")
	assert.NoError(t, pNil.SyncSettings("", ""), "expected nil error on SyncSettings with nil receiver")
	assert.Zero(t, pNil.LinkTargetSkills("/tmp", TargetDiscord), "expected 0 skills linked on nil receiver")
	assert.NoError(t, pNil.EnsureTargetCodexConfigTOML("/tmp", nil), "expected nil error on EnsureTargetCodexConfigTOML with nil receiver")
	assert.NoError(t, pNil.EnsureTargetMuseSettingsJSON("/tmp", nil), "expected nil error on EnsureTargetMuseSettingsJSON with nil receiver")
}

func assertProvisionerSetters(t *testing.T) {
	t.Helper()
	p := newDisabledProvisioner(t, "/h", "/d")
	require.Empty(t, p.oauthTokenSourcePath, "unexpected default oauthTokenSourcePath")
	p.SetCustomSkillsDir("/custom/skills")
	p.SetSuperpowersDir("/super/skills")
	p.SetAgentsSkillsDir("/agents/skills")
	p.SetAerialRulesDir("/aerial/rules")
	p.SetConfigRulesDir("/config/rules")
	p.SetHooksDir("/hooks/dir")
	p.SetOAuthTokenSourcePath("/custom/oauth")

	require.Equal(t, "/custom/skills", p.customSkillsDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/super/skills", p.superpowersDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/agents/skills", p.agentsSkillsDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/aerial/rules", p.aerialRulesDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/config/rules", p.configRulesDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/hooks/dir", p.hooksDir, "setters failed to update Provisioner fields")
	require.Equal(t, "/custom/oauth", p.oauthTokenSourcePath, "setters failed to update Provisioner fields")
	require.Equal(t, "/h", p.homeDir, "unexpected HomeDir")
	require.Equal(t, "/d", p.dataDir, "unexpected DataDir")
}

func runProvisionerInitCase(t *testing.T, tc provisionerInitCase) {
	t.Helper()
	origOpt := statOptSkills
	origAgents := statAgentsSkills
	defer func() {
		statOptSkills = origOpt
		statAgentsSkills = origAgents
	}()

	if tc.optSkillsErr {
		statOptSkills = func(name string) (os.FileInfo, error) {
			if name == "/opt/skills" {
				return nil, os.ErrNotExist
			}
			if name == "/opt/superpowers/skills" && tc.optSuperpowersOk {
				return nil, nil
			}
			return nil, os.ErrNotExist
		}
	}

	if tc.agentsSkillsApp {
		statAgentsSkills = func(name string) (os.FileInfo, error) {
			if strings.Contains(name, "/share/aerial") {
				return nil, os.ErrNotExist
			}
			return nil, nil
		}
	}

	if tc.testNilReceiver {
		assertNilReceiver(t)
		return
	}

	if tc.testSetters {
		assertProvisionerSetters(t)
		return
	}

	if tc.nilConfig {
		_, err := NewFromConfig(nil)
		require.Error(t, err, "expected nil configuration error")
		return
	}

	if tc.expectedHome == "/custom/gemini" {
		cfg := newTestConfig(func(c *config.ConfigData) {
			c.GeminiHomeDir = "/custom/gemini"
			c.DataDir = "/custom/data"
		})
		p, err := NewFromConfig(cfg)
		require.NoError(t, err)
		require.Equal(t, "/custom/gemini", p.homeDir, "unexpected home path from config")
		require.Equal(t, "/custom/data", p.dataDir, "unexpected data path from config")
		return
	}

	p := newDisabledProvisioner(t, tc.expectedHome, tc.expectedData)
	require.Equal(t, tc.expectedHome, p.homeDir, "unexpected home path")
	require.Equal(t, tc.expectedData, p.dataDir, "unexpected data path")
	if tc.expectedSkillsDir != "" {
		require.Equal(t, tc.expectedSkillsDir, p.superpowersDir, "unexpected superpowersDir")
	}
}

func TestProvisioner_InitAndGetters(t *testing.T) {
	tests := []provisionerInitCase{
		{name: "standard initialization with existing opt skills", expectedHome: "/tmp/home", expectedData: "/tmp/data", expectedSkillsDir: "/opt/skills"},
		{name: "fallback to superpowers skills directory", optSkillsErr: true, optSuperpowersOk: true, expectedHome: "/tmp/home", expectedData: "/tmp/data", expectedSkillsDir: "/opt/superpowers/skills"},
		{name: "fallback agents skills to app directory", agentsSkillsApp: true, expectedHome: "/tmp/home", expectedData: "/tmp/data"},
		{name: "NewFromConfig with nil config", nilConfig: true},
		{name: "NewFromConfig with active config", expectedHome: "/custom/gemini", expectedData: "/custom/data"},
		{name: "all setters and getters", testSetters: true},
		{name: "nil receiver safety", testNilReceiver: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runProvisionerInitCase(t, tc)
		})
	}
}

type syncCase struct {
	name            string
	emptyHome       bool
	withActiveCfg   bool
	failCredSources bool
	failSettings    bool
	failCodexAuth   bool
	failMuseAuth    bool
	failRules       bool
	failMCP         bool
	wantErr         bool
}

func assertRuntimeIsolation(t *testing.T, p *Provisioner) {
	t.Helper()
	for _, target := range allRuntimeTargets {
		targetGemini := filepath.Join(p.dataDir, "runtimes", string(target), ".gemini")
		assert.FileExists(t, filepath.Join(targetGemini, "rules", "00_aerial_common_01_base.md"), "expected common rule in %s runtime", target)
		assert.FileExists(t, filepath.Join(targetGemini, "config", "mcp_config.json"), "expected mcp config in %s runtime", target)
		targetCodex := filepath.Join(p.dataDir, "runtimes", string(target), ".codex")
		assert.FileExists(t, filepath.Join(targetCodex, "AGENTS.md"), "expected AGENTS.md in %s runtime", target)
		assert.FileExists(t, filepath.Join(targetCodex, "config.toml"), "expected config.toml in %s runtime", target)
	}

	ephemeralMCP := filepath.Join(p.dataDir, "runtimes", "ephemeral", ".gemini", "config", "mcp_config.json")
	data, err := os.ReadFile(ephemeralMCP)
	require.NoError(t, err, "ReadFile(ephemeralMCP)")
	assert.NotContains(t, string(data), "scheduler", "ephemeral runtime should not include scheduler")
}

func injectSyncFailure(t *testing.T, tc syncCase, p *Provisioner) {
	t.Helper()
	if tc.failSettings {
		writeTestFile(t, filepath.Join(p.homeDir, ".gemini", "antigravity-cli"), "file-blocking-dir")
	}
	if tc.failCodexAuth {
		writeTestFile(t, filepath.Join(p.dataDir, "codex"), "file-blocking-dir")
		p.SetCodexAuthSourcePath(writeTestFile(t, filepath.Join(t.TempDir(), "auth.json"), `{"seed":1}`))
	}
	if tc.failMuseAuth {
		writeTestFile(t, filepath.Join(p.dataDir, "muse"), "file-blocking-dir")
		p.SetMuseAuthSourcePath(writeTestFile(t, filepath.Join(p.homeDir, "source-auth.json"), `{"seed":1}`))
	}
	if tc.failRules {
		writeTestFile(t, filepath.Join(p.homeDir, ".gemini", "rules"), "file-blocking-dir")
	}
	if tc.failMCP {
		writeTestFile(t, filepath.Join(p.homeDir, ".gemini", "config", "mcp_config.json", "blocker"), "b")
	}
}

func assertSyncAuthFailure(t *testing.T, tc syncCase, err error) {
	t.Helper()
	if tc.failCodexAuth {
		require.ErrorContains(t, err, "codex auth")
	}
	if tc.failMuseAuth {
		require.ErrorContains(t, err, "muse auth")
	}
}

func runSyncCase(t *testing.T, tc syncCase) {
	t.Helper()
	if tc.emptyHome {
		p := newDisabledProvisioner(t, "", "")
		require.NoError(t, p.Sync(context.Background(), nil), "expected nil error on empty home")
		return
	}

	p := newTestProvisioner(t, map[string]string{
		"common/01_base.md":  "Base rule content",
		"discord/01_flow.md": "Discord flow content",
		"voice/01_flow.md":   "Voice flow content",
	}, nil)

	injectSyncFailure(t, tc, p)

	var cfg *config.Config
	if tc.withActiveCfg {
		cfg = newTestConfig(func(c *config.ConfigData) {
			c.APIKey = "test-key"
			c.Model = "gemini-2.5-pro"
			if tc.failCredSources {
				c.CredentialSources.OAuth = config.CredentialSource{Path: filepath.Join(p.homeDir, "missing-oauth-token")}
			}
			if tc.failMuseAuth {
				c.CredentialSources.Muse = config.CredentialSource{Path: filepath.Join(p.homeDir, "source-auth.json")}
			}
		})
	}

	err := p.Sync(context.Background(), cfg)
	require.Equal(t, tc.wantErr, err != nil, "Sync() error = %v", err)
	assertSyncAuthFailure(t, tc, err)

	if !tc.wantErr && tc.withActiveCfg {
		assertRuntimeIsolation(t, p)
	}
}

func TestSync_EndToEndAndIsolation(t *testing.T) {
	tests := []syncCase{
		{name: "empty home returns nil", emptyHome: true, wantErr: false},
		{name: "successful default sync with default config data", withActiveCfg: false, wantErr: false},
		{name: "successful sync with active config and partitioned runtimes", withActiveCfg: true, wantErr: false},
		{name: "sync failure propagated from invalid credential sources", withActiveCfg: true, failCredSources: true, wantErr: true},
		{name: "sync failure propagated from settings error", failSettings: true, wantErr: true},
		{name: "sync failure propagated from codex auth error", failCodexAuth: true, wantErr: true},
		{name: "sync failure propagated from muse auth error", withActiveCfg: true, failMuseAuth: true, wantErr: true},
		{name: "sync failure propagated from rules error", failRules: true, wantErr: true},
		{name: "sync failure propagated from mcp error", failMCP: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSyncCase(t, tc)
		})
	}
}

type syncSettingsCase struct {
	name                  string
	apiKey                string
	model                 string
	preSeedOAuth          bool
	seedOAuthSource       bool
	preExistingOAuthFiles bool
	blockOAuthToken       bool
	blockInstallID        bool
	blockJetskiState      bool
	corruptedInput        bool
	blockFile             bool
	wantErr               bool
}

func assertSyncSettingsOAuth(t *testing.T, tc syncSettingsCase, configDir string, parsed map[string]any) {
	t.Helper()
	assert.NotContains(t, parsed, "apiKey", "expected apiKey deleted in OAuth mode")
	assert.NotContains(t, parsed, "modelProvider", "expected modelProvider deleted in OAuth mode")
	assert.Equal(t, true, parsed["useG1Credits"], "expected useG1Credits=true in OAuth mode")
	assert.Contains(t, parsed, "trustedWorkspaces", "expected trustedWorkspaces in OAuth mode")
	installBytes, err := os.ReadFile(filepath.Join(configDir, "installation_id"))
	require.NoError(t, err, "expected non-empty installation_id")
	require.NotEmpty(t, strings.TrimSpace(string(installBytes)), "expected non-empty installation_id")
	jetskiBytes, err := os.ReadFile(filepath.Join(configDir, "jetski_state.pbtxt"))
	require.NoError(t, err, "expected non-empty jetski_state.pbtxt")
	require.NotEmpty(t, strings.TrimSpace(string(jetskiBytes)), "expected non-empty jetski_state.pbtxt")
	if tc.seedOAuthSource {
		tokBytes, err := os.ReadFile(filepath.Join(configDir, "antigravity-oauth-token"))
		require.NoError(t, err, "expected antigravity-oauth-token")
		wantSub := "seeded-tok"
		if tc.preExistingOAuthFiles {
			wantSub = "refreshed-tok"
		}
		assert.Contains(t, string(tokBytes), wantSub, "unexpected token content")
	}
}

func assertSyncSettingsOutput(t *testing.T, tc syncSettingsCase, configDir, settingsPath string) {
	t.Helper()
	data, err := os.ReadFile(settingsPath)
	require.NoError(t, err, "failed reading settings")
	var parsed map[string]any
	require.NoError(t, json.Unmarshal(data, &parsed), "settings is not valid json")

	if tc.apiKey != "" {
		assert.Equal(t, tc.apiKey, parsed["apiKey"], "expected apiKey: %v", parsed)
		assert.Equal(t, "gemini", parsed["modelProvider"], "expected gemini provider: %v", parsed)
	} else {
		assertSyncSettingsOAuth(t, tc, configDir, parsed)
	}
	if tc.model != "" {
		assert.Equal(t, tc.model, parsed["model"], "expected model")
	}
}

func runSyncSettingsCase(t *testing.T, tc syncSettingsCase) {
	t.Helper()
	tmpHome := t.TempDir()
	p := newDisabledProvisioner(t, tmpHome, "")
	p.SetOAuthTokenSourcePath("")
	configDir := filepath.Join(tmpHome, ".gemini", "antigravity-cli")
	settingsPath := filepath.Join(configDir, "settings.json")

	if tc.seedOAuthSource {
		srcTokenPath := writeTestFile(t, filepath.Join(tmpHome, "secret-oauth-token"), `{"refresh_token":"seeded-tok"}`)
		p.SetOAuthTokenSourcePath(srcTokenPath)
	}
	if tc.preExistingOAuthFiles {
		writeTestFile(t, filepath.Join(configDir, "antigravity-oauth-token"), `{"access_token":"refreshed-tok"}`)
		if tc.seedOAuthSource {
			seedSHA := fmt.Sprintf("%x\n", sha256.Sum256([]byte(`{"refresh_token":"seeded-tok"}`)))
			writeTestFile(t, filepath.Join(configDir, ".antigravity-oauth-token.seed-sha256"), seedSHA)
		}
		writeTestFile(t, filepath.Join(configDir, "installation_id"), "existing-uuid-123\n")
		writeTestFile(t, filepath.Join(configDir, "jetski_state.pbtxt"), "existing-jetski-state\n")
	}
	if tc.blockOAuthToken {
		writeTestFile(t, filepath.Join(configDir, "antigravity-oauth-token", "blocker"), "b")
	}
	if tc.blockInstallID {
		writeTestFile(t, filepath.Join(configDir, "installation_id", "blocker"), "b")
	}
	if tc.blockJetskiState {
		writeTestFile(t, filepath.Join(configDir, "jetski_state.pbtxt", "blocker"), "b")
	}

	if tc.preSeedOAuth {
		require.NoError(t, os.MkdirAll(filepath.Dir(settingsPath), 0o755), "MkdirAll")
		require.NoError(t, os.WriteFile(settingsPath, []byte(`{"apiKey":"old","modelProvider":"gemini"}`), 0o644), "WriteFile")
	}
	if tc.corruptedInput {
		require.NoError(t, os.MkdirAll(filepath.Dir(settingsPath), 0o755), "MkdirAll")
		require.NoError(t, os.WriteFile(settingsPath, []byte("{broken json:"), 0o644), "WriteFile")
	}
	if tc.blockFile {
		require.NoError(t, os.MkdirAll(filepath.Join(tmpHome, ".gemini"), 0o755), "MkdirAll")
		require.NoError(t, os.WriteFile(filepath.Join(tmpHome, ".gemini", "antigravity-cli"), []byte("file-blocker"), 0o644), "WriteFile")
	}

	err := p.SyncSettings(tc.apiKey, tc.model)
	require.Equal(t, tc.wantErr, err != nil, "SyncSettings() error = %v", err)

	if !tc.wantErr {
		assertSyncSettingsOutput(t, tc, configDir, settingsPath)
	}
}

func TestSyncSettings(t *testing.T) {
	tests := []syncSettingsCase{
		{name: "api key and custom model", apiKey: "api-secret-123", model: "gemini-2.5-pro"},
		{name: "oauth mode without api key removes apiKey and provider", apiKey: "", model: "gemini-flash", preSeedOAuth: true},
		{name: "oauth mode seeds token from source and generates installation_id and jetski_state", apiKey: "", model: "gemini-flash", seedOAuthSource: true},
		{name: "oauth mode preserves existing token and installation_id across reloads", apiKey: "", model: "gemini-flash", seedOAuthSource: true, preExistingOAuthFiles: true},
		{name: "oauth mode fails when token destination is blocked by directory", apiKey: "", seedOAuthSource: true, blockOAuthToken: true, wantErr: true},
		{name: "oauth mode fails when installation_id destination is blocked by directory", apiKey: "", blockInstallID: true, wantErr: true},
		{name: "oauth mode fails when jetski_state destination is blocked by directory", apiKey: "", blockJetskiState: true, wantErr: true},
		{name: "recovers gracefully from corrupted json file", apiKey: "rec-key", model: "rec-model", corruptedInput: true},
		{name: "write failure returns error when parent dir blocked", blockFile: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSyncSettingsCase(t, tc)
		})
	}
}

func TestWriteAtomic(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		files   map[string]string // pre-existing files under the temp root
		dirs    []string          // pre-existing empty dirs under the temp root
		path    string
		wantErr bool
	}{
		{name: "fails on parent directory blocker", files: map[string]string{"blocker": "file"}, path: "blocker/sub/test.txt", wantErr: true},
		{name: "replaces empty directory fallback", dirs: []string{"replace_dir"}, path: "replace_dir"},
		{name: "fails replacing non-empty directory", files: map[string]string{"replace_dir/child.txt": "child"}, path: "replace_dir", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			for rel, content := range tc.files {
				writeTestFile(t, filepath.Join(tmpDir, rel), content)
			}
			for _, rel := range tc.dirs {
				require.NoError(t, os.Mkdir(filepath.Join(tmpDir, rel), 0o755), "mkdir")
			}
			p := newDisabledProvisioner(t, tmpDir, tmpDir)
			target := filepath.Join(tmpDir, tc.path)
			err := p.writeAtomic(target, "new content")
			require.Equal(t, tc.wantErr, err != nil, "writeAtomic() error = %v", err)
			if tc.wantErr {
				return
			}
			data, err := os.ReadFile(target)
			require.NoError(t, err, "ReadFile(%s)", target)
			assert.Equal(t, "new content", string(data), "writeAtomic content")
		})
	}
}

type claudeTargetMcpCase struct {
	name          string
	nilProv       bool
	emptyDir      bool
	emptyRaw      json.RawMessage
	invalidJSON   json.RawMessage
	noMCPServers  json.RawMessage
	blockedClaude bool
}

func runClaudeTargetMcpCase(t *testing.T, tc claudeTargetMcpCase) {
	t.Helper()
	tmp := t.TempDir()
	var p *Provisioner
	if !tc.nilProv {
		p = newDisabledProvisioner(t, tmp, tmp)
	}
	targetDir := filepath.Join(tmp, ".claude")
	if tc.emptyDir {
		targetDir = ""
	}
	if tc.blockedClaude {
		targetDir = filepath.Join(tmp, "blocked_claude")
		writeTestFile(t, targetDir, "blocking file")
	}

	raw := json.RawMessage(`{"mcpServers":{"srv":{"server_url":"http://test:8080"}}}`)
	if len(tc.emptyRaw) > 0 {
		raw = tc.emptyRaw
	}
	if len(tc.invalidJSON) > 0 {
		converted := ConvertMCPConfigForClaude(tc.invalidJSON)
		require.Equal(t, string(tc.invalidJSON), string(converted), "expected raw return on invalid JSON")
	}
	if len(tc.noMCPServers) > 0 {
		converted := ConvertMCPConfigForClaude(tc.noMCPServers)
		require.Equal(t, string(tc.noMCPServers), string(converted), "expected raw return when no mcpServers")
	}

	if p != nil {
		err := p.EnsureTargetClaudeMcpConfig(targetDir, raw)
		require.Equal(t, tc.blockedClaude, err != nil, "EnsureTargetClaudeMcpConfig error = %v", err)
		p.provisionTargetClaudeSettings(targetDir)
	}
}

func TestClaudeTargetMcpAndSettingsProvisioning(t *testing.T) {
	tests := []claudeTargetMcpCase{
		{name: "nil provisioner", nilProv: true},
		{name: "empty dir", emptyDir: true},
		{name: "empty raw config", emptyRaw: json.RawMessage("")},
		{name: "null raw config", emptyRaw: json.RawMessage("null")},
		{name: "quotes raw config", emptyRaw: json.RawMessage(`""`)},
		{name: "invalid json returns raw", invalidJSON: json.RawMessage(`{not valid`), emptyRaw: json.RawMessage(`{not valid`)},
		{name: "no mcpServers in json", noMCPServers: json.RawMessage(`{"other": 1}`)},
		{name: "blocked claude dir", blockedClaude: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runClaudeTargetMcpCase(t, tc)
		})
	}
}

type codexTargetCase struct {
	name        string
	nilProv     bool
	emptyDir    bool
	rawConfig   json.RawMessage
	blockedDir  bool
	wantErr     bool
	wantTOML    bool
	wantContent string
}

func assertTargetConfigFileExists(t *testing.T, targetDir, filename string, expectFile bool, wantContent string) {
	t.Helper()
	if targetDir == "" {
		return
	}
	filePath := filepath.Join(targetDir, filename)
	data, readErr := os.ReadFile(filePath)
	if expectFile {
		require.NoError(t, readErr, "expected %s at %s, but read failed", filename, filePath)
	} else {
		require.Error(t, readErr, "did not expect %s at %s, but file exists", filename, filePath)
	}
	if wantContent != "" {
		require.Contains(t, string(data), wantContent, "%s missing expected substring", filename)
	}
}

func assertCodexTargetTOML(t *testing.T, targetDir string, tc codexTargetCase) {
	t.Helper()
	assertTargetConfigFileExists(t, targetDir, "config.toml", tc.wantTOML, tc.wantContent)
}

func TestCodexTargetMcpAndHooksProvisioning(t *testing.T) {
	tests := []codexTargetCase{
		{
			name:        "valid target config written",
			rawConfig:   json.RawMessage(`{"mcpServers":{"srv":{"server_url":"http://test:8080"}}}`),
			wantErr:     false,
			wantTOML:    true,
			wantContent: `url = "http://test:8080"`,
		},
		{
			name:       "blocked codex dir returns error",
			rawConfig:  json.RawMessage(`{"mcpServers":{"srv":{"server_url":"http://test:8080"}}}`),
			blockedDir: true,
			wantErr:    true,
			wantTOML:   false,
		},
		{name: "empty raw config does not write toml", rawConfig: json.RawMessage(""), wantErr: false, wantTOML: false},
		{name: "null raw config does not write toml", rawConfig: json.RawMessage("null"), wantErr: false, wantTOML: false},
		{name: "quoted empty raw config does not write toml", rawConfig: json.RawMessage(`""`), wantErr: false, wantTOML: false},
		{
			name:      "empty dir returns nil without writing",
			emptyDir:  true,
			rawConfig: json.RawMessage(`{"mcpServers":{"srv":{"server_url":"http://test:8080"}}}`),
			wantErr:   false,
			wantTOML:  false,
		},
		{
			name:      "nil provisioner returns nil",
			nilProv:   true,
			rawConfig: json.RawMessage(`{"mcpServers":{"srv":{"server_url":"http://test:8080"}}}`),
			wantErr:   false,
			wantTOML:  false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			var p *Provisioner
			if !tc.nilProv {
				p = newDisabledProvisioner(t, tmp, tmp)
			}
			targetDir := filepath.Join(tmp, ".codex")
			if tc.emptyDir {
				targetDir = ""
			}
			if tc.blockedDir {
				targetDir = filepath.Join(tmp, "blocked_codex")
				writeTestFile(t, targetDir, "blocking file")
			}

			err := p.EnsureTargetCodexConfigTOML(targetDir, tc.rawConfig)
			require.Equal(t, tc.wantErr, err != nil, "EnsureTargetCodexConfigTOML() error = %v", err)

			assertCodexTargetTOML(t, targetDir, tc)
		})
	}
}

type museSettingsWriteCase struct {
	label       string
	skippedDir  string
	jsonInput   json.RawMessage
	isBlocked   bool
	isNil       bool
	expectError bool
	expectFile  bool
	matchSubstr string
}

func assertMuseSettingsFile(t *testing.T, targetDir string, tc museSettingsWriteCase) {
	t.Helper()
	assertTargetConfigFileExists(t, targetDir, "settings.json", tc.expectFile, tc.matchSubstr)
}

func TestMuseTargetMcpAndHooksProvisioning(t *testing.T) {
	tests := []museSettingsWriteCase{
		{
			label:       "write valid settings.json with streamable http server",
			jsonInput:   json.RawMessage(`{"mcpServers":{"primary":{"serverUrl":"http://127.0.0.1:4040/mcp"}}}`),
			expectFile:  true,
			matchSubstr: `"type": "streamable-http"`,
		},
		{
			label:       "error when target config directory is obstructed by file",
			jsonInput:   json.RawMessage(`{"mcpServers":{"srv":{"url":"http://localhost:8080"}}}`),
			isBlocked:   true,
			expectError: true,
		},
		{label: "do not write on empty raw json config payload", jsonInput: json.RawMessage("")},
		{label: "do not write on null json string literal", jsonInput: json.RawMessage(nullLiteral)},
		{label: "do not write on empty json string literal", jsonInput: json.RawMessage(`""`)},
		{
			label:      "skip write when target directory argument is blank",
			skippedDir: "blank",
			jsonInput:  json.RawMessage(`{"mcpServers":{"srv":{"url":"http://test"}}}`),
		},
		{
			label:     "nil provisioner receiver gracefully succeeds without writing",
			isNil:     true,
			jsonInput: json.RawMessage(`{"mcpServers":{"srv":{"url":"http://test"}}}`),
		},
	}
	for _, tc := range tests {
		t.Run(tc.label, func(t *testing.T) {
			tmp := t.TempDir()
			var p *Provisioner
			if !tc.isNil {
				p = newDisabledProvisioner(t, tmp, tmp)
			}
			targetDir := filepath.Join(tmp, ".config", "muse")
			if tc.skippedDir != "" {
				targetDir = ""
			}
			if tc.isBlocked {
				targetDir = filepath.Join(tmp, "blocked_path")
				writeTestFile(t, targetDir, "conflict")
			}

			err := p.EnsureTargetMuseSettingsJSON(targetDir, tc.jsonInput)
			require.Equal(t, tc.expectError, err != nil, "EnsureTargetMuseSettingsJSON() error = %v", err)
			assertMuseSettingsFile(t, targetDir, tc)
		})
	}
}

func TestProvisionOAuthState_SeedSHATracking(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	configDir := filepath.Join(tmp, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	srcPath := filepath.Join(tmp, "oauth-token")
	require.NoError(t, os.WriteFile(srcPath, []byte("token-v1"), 0o600))

	p := newDisabledProvisioner(t, tmp, tmp)
	p.SetOAuthTokenSourcePath(srcPath)

	tokenDest := filepath.Join(configDir, "antigravity-oauth-token")
	seedSHAPath := filepath.Join(configDir, ".antigravity-oauth-token.seed-sha256")

	// First seed writes tokenDest and seed SHA.
	require.NoError(t, p.provisionOAuthState(configDir))
	got, err := os.ReadFile(tokenDest)
	require.NoError(t, err)
	assert.Equal(t, "token-v1", string(got))
	assert.FileExists(t, seedSHAPath)

	// Runtime refresh by agy is preserved when source SHA is unchanged.
	require.NoError(t, os.WriteFile(tokenDest, []byte("runtime-refreshed-v1"), 0o600))
	require.NoError(t, p.provisionOAuthState(configDir))
	got, err = os.ReadFile(tokenDest)
	require.NoError(t, err)
	assert.Equal(t, "runtime-refreshed-v1", string(got))

	// Rotated source token overwrites tokenDest and updates seed SHA.
	require.NoError(t, os.WriteFile(srcPath, []byte("token-v2"), 0o600))
	require.NoError(t, p.provisionOAuthState(configDir))
	got, err = os.ReadFile(tokenDest)
	require.NoError(t, err)
	assert.Equal(t, "token-v2", string(got))
}

func TestProvisionOAuthState_UpgradeWithoutMarkerPreservesToken(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	configDir := filepath.Join(tmp, "config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))

	srcPath := filepath.Join(tmp, "oauth-token")
	require.NoError(t, os.WriteFile(srcPath, []byte("mounted-seed-v1"), 0o600))

	tokenDest := filepath.Join(configDir, "antigravity-oauth-token")
	seedSHAPath := filepath.Join(configDir, ".antigravity-oauth-token.seed-sha256")
	require.NoError(t, os.WriteFile(tokenDest, []byte("persisted-refreshed-token"), 0o600))

	p := newDisabledProvisioner(t, tmp, tmp)
	p.SetOAuthTokenSourcePath(srcPath)

	// Upgrade with existing non-empty token and no marker preserves token and records source SHA.
	require.NoError(t, p.provisionOAuthState(configDir))
	got, err := os.ReadFile(tokenDest)
	require.NoError(t, err)
	assert.Equal(t, "persisted-refreshed-token", string(got))
	assert.FileExists(t, seedSHAPath)

	// Subsequent source rotation still overwrites tokenDest.
	require.NoError(t, os.WriteFile(srcPath, []byte("mounted-seed-v2"), 0o600))
	require.NoError(t, p.provisionOAuthState(configDir))
	got, err = os.ReadFile(tokenDest)
	require.NoError(t, err)
	assert.Equal(t, "mounted-seed-v2", string(got))
}

func TestResolveCodexAuthDir_Exported(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	dataWithMount := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dataWithMount, "codex-auth"), 0o755))

	dataWithFile := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dataWithFile, "codex-auth"), []byte("not-a-dir"), 0o600))

	dataWithoutMount := t.TempDir()

	tests := []struct {
		name    string
		dataDir string
		homeDir string
		want    string
	}{
		{
			name:    "uses codex-auth mount dir when present",
			dataDir: dataWithMount,
			homeDir: homeDir,
			want:    filepath.Join(dataWithMount, "codex-auth"),
		},
		{
			name:    "falls back to dataDir codex when codex-auth is a file",
			dataDir: dataWithFile,
			homeDir: homeDir,
			want:    filepath.Join(dataWithFile, "codex"),
		},
		{
			name:    "falls back to dataDir codex when codex-auth dir is absent",
			dataDir: dataWithoutMount,
			homeDir: homeDir,
			want:    filepath.Join(dataWithoutMount, "codex"),
		},
		{
			name:    "falls back to homeDir .codex when dataDir is empty",
			dataDir: "",
			homeDir: homeDir,
			want:    filepath.Join(homeDir, ".codex"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ResolveCodexAuthDir(tc.dataDir, tc.homeDir))
		})
	}
}
