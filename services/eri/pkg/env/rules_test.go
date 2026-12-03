package env

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func TestResolveDir(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		configured string
		candidates []string
		want       string
	}{
		{"existing configured dir wins", "cand", nil, "cand"},
		{"missing configured falls back to existing candidate", "missing", []string{"cand"}, "cand"},
		{"no existing dir returns configured default", "nonexistent", []string{"nonexistent2"}, "nonexistent"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(tmpDir, "cand"), 0o755))
			var candidates []string
			for _, c := range tc.candidates {
				candidates = append(candidates, filepath.Join(tmpDir, c))
			}
			assert.Equal(t, filepath.Join(tmpDir, tc.want), resolveDir(filepath.Join(tmpDir, tc.configured), candidates), "resolveDir()")
		})
	}
}

func TestDiscoverRuleFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		files     map[string]string // written under a temp root
		dir       string            // relative to the temp root; "-" passes an empty dir
		subfolder string
		wantFiles int
		wantErr   bool
	}{
		{name: "empty dir returns nil", dir: "-", subfolder: "common"},
		{
			name:      "skips nested dirs and non-md files",
			files:     map[string]string{"common/nested_dir/02.md": "nested", "common/notes.txt": "not a rule", "common/01.md": "valid rule"},
			subfolder: "common",
			wantFiles: 1,
		},
		{
			name: "ENOTDIR stat on subfolder errors", files: map[string]string{"file_blocker": "f"}, dir: "file_blocker", subfolder: "subfolder",
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for rel, content := range tc.files {
				writeTestFile(t, filepath.Join(root, rel), content)
			}
			dir := filepath.Join(root, tc.dir)
			if tc.dir == "-" {
				dir = ""
			}
			files, err := discoverRuleFiles(dir, tc.subfolder, "00_")
			require.Equal(t, tc.wantErr, err != nil, "discoverRuleFiles() error = %v", err)
			assert.Len(t, files, tc.wantFiles, "discoverRuleFiles()")
		})
	}
}

type compileRulesCase struct {
	name               string
	target             RuleTarget
	engine             string
	prompt             string
	wantPromptMD       bool
	wantPersona        bool
	wantPrefixOrder    []string
	wantExcludedPrefix string
}

func assertPrefixOrder(t *testing.T, wantPrefixOrder []string, rules []ruleSourceFile) {
	t.Helper()
	var actualPrefixes []string
	for _, r := range rules {
		if r.prefix != "" {
			actualPrefixes = append(actualPrefixes, r.prefix)
		}
	}
	orderIdx := 0
	for _, pfx := range actualPrefixes {
		if orderIdx < len(wantPrefixOrder) && strings.HasPrefix(pfx, wantPrefixOrder[orderIdx]) {
			orderIdx++
		}
	}
	assert.Equal(t, len(wantPrefixOrder), orderIdx, "prefix order check failed: expected prefixes (%v), got prefixes %v",
		wantPrefixOrder, actualPrefixes)
}

func assertCompileDiscoveryOutput(t *testing.T, tc compileRulesCase, rules []ruleSourceFile) {
	t.Helper()
	hasPrompt := false
	hasPersona := false
	for _, r := range rules {
		if r.filename == "99_custom_prompt.md" {
			hasPrompt = true
		}
		if strings.Contains(r.filename, "persona") {
			hasPersona = true
		}
		if tc.wantExcludedPrefix != "" {
			assert.False(t, strings.HasPrefix(r.prefix+r.filename, tc.wantExcludedPrefix), "found excluded prefix %s in compiled rule file %s", tc.wantExcludedPrefix, r.prefix+r.filename)
		}
	}
	assert.Equal(t, tc.wantPromptMD, hasPrompt, "prompt rule existence")
	assert.Equal(t, tc.wantPersona, hasPersona, "target %s persona existence", tc.target)
	if len(tc.wantPrefixOrder) > 0 {
		assertPrefixOrder(t, tc.wantPrefixOrder, rules)
	}
}

func runCompileRulesCase(t *testing.T, tc compileRulesCase) {
	t.Helper()
	p := newTestProvisioner(t, map[string]string{
		"common/01_identity.md":     "Aerial core identity",
		"discord/01_chat.md":        "Discord chat handling",
		"discord/claude/01_exec.md": "Claude discord instructions",
		"discord/codex/01_exec.md":  "Codex discord instructions",
		"voice/01_audio.md":         "Voice audio handling",
		"ephemeral/01_temp.md":      "Ephemeral worker rules",
	}, map[string]string{
		"common/10_persona_style.md":  "Config persona override",
		"common/20_facts.md":          "Standard rule body",
		"discord/30_user_chat.md":     "Config discord settings",
		"discord/claude/10_custom.md": "User claude customizations",
		"discord/codex/10_custom.md":  "User codex customizations",
	})

	var rules []ruleSourceFile
	var err error
	if tc.engine != "" {
		rules, err = p.compileTargetRules(tc.target, tc.prompt, tc.engine)
	} else {
		rules, err = p.compileTargetRules(tc.target, tc.prompt)
	}

	require.NoError(t, err, "compileTargetRules()")
	assertCompileDiscoveryOutput(t, tc, rules)
}

func TestCompileAndDiscoverRules(t *testing.T) {
	tests := []compileRulesCase{
		{
			name:         "discord target with custom prompt",
			target:       TargetDiscord,
			prompt:       "Do not compromise invariants",
			wantPromptMD: true,
			wantPersona:  true,
		},
		{
			name:        "voice target includes persona and target rules",
			target:      TargetVoice,
			wantPersona: true,
		},
		{
			name:        "ephemeral target compiles isolated rules and filters out persona",
			target:      TargetEphemeral,
			wantPersona: false,
		},
		{
			name:               "discord target with claude engine compiles engine rules in prefix order",
			target:             TargetDiscord,
			engine:             config.EngineClaude,
			wantPersona:        true,
			wantPrefixOrder:    []string{"00_aerial_common_", "10_user_common_", "20_aerial_discord_", "25_aerial_discord_claude_", "30_user_discord_", "35_user_discord_claude_"},
			wantExcludedPrefix: "25_aerial_discord_codex_",
		},
		{
			name:               "discord target with codex engine compiles codex rules and excludes claude",
			target:             TargetDiscord,
			engine:             config.EngineCodex,
			wantPersona:        true,
			wantPrefixOrder:    []string{"00_aerial_common_", "10_user_common_", "20_aerial_discord_", "25_aerial_discord_codex_", "30_user_discord_", "35_user_discord_codex_"},
			wantExcludedPrefix: "25_aerial_discord_claude_",
		},
		{
			name:               "voice target ignores engine parameter",
			target:             TargetVoice,
			engine:             config.EngineClaude,
			wantPersona:        true,
			wantExcludedPrefix: "25_aerial_discord_claude_",
		},
		{
			name:               "ephemeral target ignores engine parameter",
			target:             TargetEphemeral,
			engine:             config.EngineClaude,
			wantPersona:        false,
			wantExcludedPrefix: "25_aerial_discord_claude_",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runCompileRulesCase(t, tc)
		})
	}
}

type compileRulesFaultCase struct {
	name             string
	target           RuleTarget
	engine           string
	aerialBlockerRel string
	configBlockerRel string
	fileBody         string
	oversized        bool
}

func runCompileRulesFaultCase(t *testing.T, tc compileRulesFaultCase) {
	t.Helper()
	p := newTestProvisioner(t, map[string]string{
		"common/01_identity.md":     "Aerial core identity",
		"discord/01_chat.md":        "Discord chat handling",
		"discord/claude/01_exec.md": "Claude discord instructions",
		"discord/codex/01_exec.md":  "Codex discord instructions",
		"voice/01_audio.md":         "Voice audio handling",
		"ephemeral/01_temp.md":      "Ephemeral worker rules",
	}, map[string]string{
		"common/10_persona_style.md":  "Config persona override",
		"common/20_facts.md":          "Standard rule body",
		"discord/30_user_chat.md":     "Config discord settings",
		"discord/claude/10_custom.md": "User claude customizations",
		"discord/codex/10_custom.md":  "User codex customizations",
	})

	content := tc.fileBody
	if tc.oversized {
		content = strings.Repeat("B", MaxSourceRuleFileSizeBytes+200)
	}

	if tc.aerialBlockerRel != "" {
		path := filepath.Join(p.aerialRulesDir, tc.aerialBlockerRel)
		_ = os.RemoveAll(path)
		writeTestFile(t, path, content)
	}
	if tc.configBlockerRel != "" {
		path := filepath.Join(p.configRulesDir, tc.configBlockerRel)
		_ = os.RemoveAll(path)
		writeTestFile(t, path, content)
	}

	var err error
	if tc.engine != "" {
		_, err = p.compileTargetRules(tc.target, "", tc.engine)
	} else {
		_, err = p.compileTargetRules(tc.target, "")
	}

	require.Error(t, err, "compileTargetRules() error = nil, wantErr true")
}

func TestCompileAndDiscoverRules_DiscoveryFaults(t *testing.T) {
	tests := []compileRulesFaultCase{
		{
			name:             "rule file exceeding size limit triggers error",
			target:           TargetDiscord,
			configBlockerRel: "common/20_facts.md",
			oversized:        true,
		},
		{
			name:             "torn zero byte rule file triggers discovery error",
			target:           TargetDiscord,
			configBlockerRel: "common/20_facts.md",
			fileBody:         "",
		},
		{
			name:             "aerial common subfolder is regular file triggers discovery error",
			target:           TargetDiscord,
			aerialBlockerRel: "common",
			fileBody:         "file-not-dir",
		},
		{
			name:             "user target subfolder is regular file triggers discovery error",
			target:           TargetDiscord,
			configBlockerRel: "discord",
			fileBody:         "file-not-dir",
		},
		{
			name:             "aerial persona subfolder is regular file triggers error",
			target:           TargetDiscord,
			aerialBlockerRel: "persona",
			fileBody:         "file-not-dir",
		},
		{
			name:             "config persona subfolder is regular file triggers error",
			target:           TargetDiscord,
			configBlockerRel: "persona",
			fileBody:         "file-not-dir",
		},
		{
			name:             "aerial engine subfolder is regular file triggers discovery error",
			target:           TargetDiscord,
			engine:           config.EngineClaude,
			aerialBlockerRel: "discord/claude",
			fileBody:         "file-not-dir",
		},
		{
			name:             "user engine subfolder is regular file triggers discovery error",
			target:           TargetDiscord,
			engine:           config.EngineClaude,
			configBlockerRel: "discord/claude",
			fileBody:         "file-not-dir",
		},
		{
			name:             "aerial engine torn zero byte file triggers error",
			target:           TargetDiscord,
			engine:           config.EngineClaude,
			aerialBlockerRel: "discord/claude/torn.md",
			fileBody:         "",
		},
		{
			name:             "user engine oversized rule file triggers error",
			target:           TargetDiscord,
			engine:           config.EngineClaude,
			configBlockerRel: "discord/claude/oversized.md",
			oversized:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runCompileRulesFaultCase(t, tc)
		})
	}
}

type atomicSwapRulesCase struct {
	name             string
	emptyStaging     bool
	targetIsFile     bool
	parentIsFile     bool
	stagingWriteFail bool
	backupFail       bool
	stagingMoveFail  bool
	restoreFail      bool
	wantErr          bool
}

func runAtomicSwapRulesCase(t *testing.T, tc atomicSwapRulesCase) {
	t.Helper()
	origRename := renameRulesDir
	defer func() { renameRulesDir = origRename }()

	tmpParent := t.TempDir()
	targetDir := filepath.Join(tmpParent, "rules")
	origFile := writeTestFile(t, filepath.Join(targetDir, "original.md"), "active rule")

	if tc.parentIsFile {
		writeTestFile(t, filepath.Join(tmpParent, "blocked_parent"), "file")
		targetDir = filepath.Join(tmpParent, "blocked_parent", "rules")
	}
	if tc.targetIsFile {
		_ = os.RemoveAll(targetDir)
		writeTestFile(t, targetDir, "not a dir")
	}

	var rules []ruleSourceFile
	if tc.stagingWriteFail {
		rules = []ruleSourceFile{
			{filename: "nonexistent_sub/01.md", content: "data", prefix: "00_"},
		}
	} else if !tc.emptyStaging {
		rules = []ruleSourceFile{
			{filename: "new.md", prefix: "00_", content: "new rule"},
		}
	}

	if tc.backupFail {
		renameRulesDir = func(src, dst string) error {
			if strings.Contains(dst, ".rules.backup.") {
				return errors.New("simulated backup error")
			}
			return origRename(src, dst)
		}
	}

	if tc.stagingMoveFail {
		callCount := 0
		renameRulesDir = func(oldpath, newpath string) error {
			callCount++
			if callCount == 1 {
				return origRename(oldpath, newpath) // backup succeeds
			}
			if callCount == 2 {
				return errors.New("simulated staging move failure")
			}
			if tc.restoreFail {
				return errors.New("simulated restore failure")
			}
			return origRename(oldpath, newpath) // restore succeeds
		}
	}

	p := newDisabledProvisioner(t, "", "")
	err := p.atomicSwapRulesDir(rules, targetDir)
	require.Equal(t, tc.wantErr, err != nil, "atomicSwapRulesDir() error = %v", err)

	if tc.stagingMoveFail && !tc.restoreFail {
		data, rErr := os.ReadFile(origFile)
		require.NoError(t, rErr, "backup was not restored after failed swap")
		require.Equal(t, "active rule", string(data), "backup was not restored after failed swap")
	} else if !tc.wantErr {
		newFile := filepath.Join(targetDir, "00_new.md")
		data, rErr := os.ReadFile(newFile)
		require.NoError(t, rErr, "target rules dir does not contain new file")
		require.Equal(t, "new rule", string(data), "target rules dir does not contain new file")
	}
}

func TestAtomicSwapRulesDir(t *testing.T) {
	tests := []atomicSwapRulesCase{
		{name: "successful directory swap"},
		{name: "abort when staging has zero rules", emptyStaging: true, wantErr: true},
		{name: "error when target path is a file", targetIsFile: true, wantErr: true},
		{name: "error when parent dir creation fails", parentIsFile: true, wantErr: true},
		{name: "staging write failure on invalid relative path", stagingWriteFail: true, wantErr: true},
		{name: "backup failure when target backup rename fails", backupFail: true, wantErr: true},
		{name: "rollback restores backup when staging move fails", stagingMoveFail: true, wantErr: true},
		{name: "staging move failure and restore failure", stagingMoveFail: true, restoreFail: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runAtomicSwapRulesCase(t, tc)
		})
	}
}

type syncRulesProvisionCase struct {
	name           string
	emptyHome      bool
	noDataDir      bool
	staleClaudeMD  bool
	concurrent     bool
	checkIsolation bool
	wantPrimaryMD  bool
}

func assertNonEmptyWithoutFrontmatter(t *testing.T, path, label string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err, "expected %s in %s", label, path)
	require.NotEmpty(t, data, "expected %s in %s", label, path)
	assert.NotContains(t, string(data), "---", "%s should not contain YAML frontmatter", label)
}

func assertFileNotExist(t *testing.T, path, label string) {
	t.Helper()
	_, err := os.Stat(path)
	assert.True(t, os.IsNotExist(err), "expected no %s in %s, got err=%v", label, path, err)
}

func assertTargetDirectoryOrSymlink(t *testing.T, path, label string, isEphemeral bool) {
	t.Helper()
	fi, err := os.Lstat(path)
	if isEphemeral {
		if assert.NoError(t, err, "expected isolated %s dir", label) {
			assert.True(t, fi.IsDir() && fi.Mode()&os.ModeSymlink == 0, "expected isolated %s dir", label)
		}
		return
	}
	if assert.NoError(t, err, "expected %s symlink", label) {
		assert.NotZero(t, fi.Mode()&os.ModeSymlink, "expected %s symlink", label)
	}
}

func assertPrimaryRulesMD(t *testing.T, p *Provisioner, wantPrimaryMD, checkIsolation bool) {
	t.Helper()
	claudeMD := filepath.Join(p.homeDir, ".claude", "CLAUDE.md")
	codexMD := filepath.Join(p.homeDir, ".codex", "AGENTS.md")
	museMD := filepath.Join(p.homeDir, ".config", "muse", "AGENTS.md")
	if !wantPrimaryMD {
		assertFileNotExist(t, claudeMD, "CLAUDE.md")
		assertFileNotExist(t, codexMD, "AGENTS.md")
		assertFileNotExist(t, museMD, "muse AGENTS.md")
		return
	}
	assertNonEmptyWithoutFrontmatter(t, claudeMD, "CLAUDE.md")
	assertNonEmptyWithoutFrontmatter(t, codexMD, "AGENTS.md")
	assertNonEmptyWithoutFrontmatter(t, museMD, "muse AGENTS.md")

	if checkIsolation {
		assertPrimaryRulesIsolation(t, claudeMD, codexMD, museMD)
	}
}

func assertPrimaryRulesIsolation(t *testing.T, claudeMD, codexMD, museMD string) {
	t.Helper()
	cData, err := os.ReadFile(claudeMD)
	require.NoError(t, err, "ReadFile(claudeMD)")
	assert.Contains(t, string(cData), "Claude Discord Content", "primary CLAUDE.md isolation failure")
	assert.NotContains(t, string(cData), "Codex Discord Content", "primary CLAUDE.md isolation failure")
	codexData, err := os.ReadFile(codexMD)
	require.NoError(t, err, "ReadFile(codexMD)")
	assert.Contains(t, string(codexData), "Codex Discord Content", "primary AGENTS.md isolation failure")
	assert.NotContains(t, string(codexData), "Claude Discord Content", "primary AGENTS.md isolation failure")
	museData, err := os.ReadFile(museMD)
	require.NoError(t, err, "ReadFile(museMD)")
	assert.Contains(t, string(museData), "Muse Discord Content", "primary muse AGENTS.md isolation failure")
	assert.NotContains(t, string(museData), "Claude Discord Content", "primary muse AGENTS.md isolation failure")
}

func assertRuntimeRulesMD(t *testing.T, p *Provisioner) {
	t.Helper()
	for _, target := range allRuntimeTargets {
		rtHome := p.runtimeHomeDir(target)
		isEphemeral := target == TargetEphemeral
		for _, mdRel := range []string{
			filepath.Join(".claude", "CLAUDE.md"),
			filepath.Join(".codex", "AGENTS.md"),
			filepath.Join(".config", "muse", "AGENTS.md"),
		} {
			_, err := os.Stat(filepath.Join(rtHome, mdRel))
			assert.NoError(t, err, "expected %s in %s runtime", mdRel, target)
		}
		assertTargetDirectoryOrSymlink(t, filepath.Join(rtHome, ".claude", "projects"), "claude projects", isEphemeral)
		assertTargetDirectoryOrSymlink(t, filepath.Join(rtHome, ".codex", "sessions"), "codex sessions", isEphemeral)
		assertTargetDirectoryOrSymlink(t, filepath.Join(rtHome, ".local", "share", "muse", "sessions"), "muse sessions", isEphemeral)

		if target == TargetVoice && p.dataDir != "" {
			voiceData := filepath.Join(p.dataDir, "voice-sessions")
			for _, check := range []struct {
				linkPath string
				wantDst  string
			}{
				{filepath.Join(rtHome, ".claude", "projects"), filepath.Join(voiceData, "claude", "projects")},
				{filepath.Join(rtHome, ".codex", "sessions"), filepath.Join(voiceData, "codex", "sessions")},
				{filepath.Join(rtHome, ".local", "share", "muse", "sessions"), filepath.Join(voiceData, "muse", "sessions")},
				{filepath.Join(rtHome, ".gemini", "antigravity-cli", "brain"), filepath.Join(voiceData, ".gemini", "antigravity-cli", "brain")},
				{filepath.Join(rtHome, ".gemini", "antigravity-cli", "conversations"), filepath.Join(voiceData, ".gemini", "antigravity-cli", "conversations")},
			} {
				dst, err := os.Readlink(check.linkPath)
				if !assert.NoError(t, err, "expected %s to be symlink", check.linkPath) {
					continue
				}
				assert.Equal(t, filepath.Clean(check.wantDst), filepath.Clean(dst), "symlink %s target", check.linkPath)
			}
		}
	}
}

func assertDiscordGeminiIsolation(t *testing.T, p *Provisioner) {
	t.Helper()
	discordGeminiRules := filepath.Join(p.runtimeHomeDir(TargetDiscord), ".gemini", "rules")
	entries, err := os.ReadDir(discordGeminiRules)
	require.NoError(t, err, "failed to read discord .gemini/rules")
	hasAgy := false
	for _, e := range entries {
		if strings.Contains(e.Name(), "25_aerial_discord_agy_") || strings.Contains(e.Name(), "35_user_discord_agy_") {
			hasAgy = true
		}
		assert.False(t, strings.Contains(e.Name(), "claude") || strings.Contains(e.Name(), "codex") || strings.Contains(e.Name(), "muse"), "discord .gemini/rules leaked non-agy engine file: %s", e.Name())
	}
	assert.True(t, hasAgy, "discord .gemini/rules missing agy engine rules")
}

func assertDiscordEngineMDIsolation(t *testing.T, p *Provisioner) {
	t.Helper()
	discordClaudeMD, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(TargetDiscord), ".claude", "CLAUDE.md"))
	require.NoError(t, err, "ReadFile(discordClaudeMD)")
	assert.Contains(t, string(discordClaudeMD), "Claude Discord Content", "discord .claude/CLAUDE.md missing Claude content")
	assert.NotContains(t, string(discordClaudeMD), "Codex Discord Content", "discord .claude/CLAUDE.md leaked codex/muse content")
	assert.NotContains(t, string(discordClaudeMD), "Muse Discord Content", "discord .claude/CLAUDE.md leaked codex/muse content")

	discordCodexMD, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(TargetDiscord), ".codex", "AGENTS.md"))
	require.NoError(t, err, "ReadFile(discordCodexMD)")
	assert.Contains(t, string(discordCodexMD), "Codex Discord Content", "discord .codex/AGENTS.md missing Codex content")
	assert.NotContains(t, string(discordCodexMD), "Claude Discord Content", "discord .codex/AGENTS.md leaked claude/muse content")
	assert.NotContains(t, string(discordCodexMD), "Muse Discord Content", "discord .codex/AGENTS.md leaked claude/muse content")

	discordMuseMD, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(TargetDiscord), ".config", "muse", "AGENTS.md"))
	require.NoError(t, err, "ReadFile(discordMuseMD)")
	assert.Contains(t, string(discordMuseMD), "Muse Discord Content", "discord muse AGENTS.md missing Muse content")
	assert.NotContains(t, string(discordMuseMD), "Claude Discord Content", "discord muse AGENTS.md leaked claude/codex content")
	assert.NotContains(t, string(discordMuseMD), "Codex Discord Content", "discord muse AGENTS.md leaked claude/codex content")
}

func assertVoiceAndEphemeralIsolation(t *testing.T, p *Provisioner) {
	t.Helper()
	voiceClaudeMD, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(TargetVoice), ".claude", "CLAUDE.md"))
	require.NoError(t, err, "ReadFile(voiceClaudeMD)")
	assert.NotContains(t, string(voiceClaudeMD), "Claude Discord Content", "voice runtime leaked discord content")
	assert.NotContains(t, string(voiceClaudeMD), "Discord content", "voice runtime leaked discord content")
	assert.Contains(t, string(voiceClaudeMD), "Voice content", "voice runtime missing voice content")

	ephClaudeMD, err := os.ReadFile(filepath.Join(p.runtimeHomeDir(TargetEphemeral), ".claude", "CLAUDE.md"))
	require.NoError(t, err, "ReadFile(ephClaudeMD)")
	assert.NotContains(t, string(ephClaudeMD), "Claude Discord Content", "ephemeral runtime leaked discord content")
	assert.NotContains(t, string(ephClaudeMD), "Discord content", "ephemeral runtime leaked discord content")
}

func assertRuleEngineIsolation(t *testing.T, p *Provisioner) {
	t.Helper()
	assertDiscordGeminiIsolation(t, p)
	assertDiscordEngineMDIsolation(t, p)
	assertVoiceAndEphemeralIsolation(t, p)
}

func assertSyncRulesProvisionOutput(t *testing.T, tc syncRulesProvisionCase, p *Provisioner) {
	t.Helper()
	rulesDir := filepath.Join(p.homeDir, ".gemini", "rules")
	entries, rErr := os.ReadDir(rulesDir)
	require.NoError(t, rErr, "expected rules in %s", rulesDir)
	require.NotEmpty(t, entries, "expected rules in %s", rulesDir)
	assertPrimaryRulesMD(t, p, tc.wantPrimaryMD, tc.checkIsolation)
	if !tc.noDataDir {
		assertRuntimeRulesMD(t, p)
		if tc.checkIsolation {
			assertRuleEngineIsolation(t, p)
		}
	}
}

func runSyncRulesProvisionCase(t *testing.T, tc syncRulesProvisionCase) {
	t.Helper()
	if tc.emptyHome {
		p := newDisabledProvisioner(t, "", "")
		require.NoError(t, p.SyncRules(""), "expected nil error on empty home")
		return
	}

	p := newTestProvisioner(t, map[string]string{
		"common/01_rule.md":           "Common content",
		"discord/01_rule.md":          "Discord content",
		"discord/agy/01_agy.md":       "Agy Discord Content",
		"discord/claude/01_claude.md": "Claude Discord Content",
		"discord/codex/01_codex.md":   "Codex Discord Content",
		"discord/muse/01_muse.md":     "Muse Discord Content",
		"voice/01_rule.md":            "Voice content",
		"ephemeral/01_rule.md":        "Ephemeral content",
	}, nil)
	if tc.noDataDir {
		np := newDisabledProvisioner(t, t.TempDir(), "")
		np.SetAerialRulesDir(p.aerialRulesDir)
		np.SetConfigRulesDir(p.configRulesDir)
		p = np
	}
	if tc.staleClaudeMD {
		writeTestFile(t, filepath.Join(p.homeDir, ".claude", "CLAUDE.md"), "stale")
		writeTestFile(t, filepath.Join(p.homeDir, ".codex", "AGENTS.md"), "stale")
		writeTestFile(t, filepath.Join(p.homeDir, ".config", "muse", "AGENTS.md"), "stale")
	}

	if tc.concurrent {
		var wg sync.WaitGroup
		errCh := make(chan error, 5)
		for i := range 5 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				errCh <- p.SyncRules(fmt.Sprintf("Prompt %d", idx))
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			require.NoError(t, err, "concurrent SyncRules failed")
		}
		return
	}

	err := p.SyncRules("Custom System Prompt")
	require.NoError(t, err, "SyncRules()")

	assertSyncRulesProvisionOutput(t, tc, p)
}

func TestSyncRules_ProvisioningAndIsolation(t *testing.T) {
	tests := []syncRulesProvisionCase{
		{
			name:      "empty home returns nil",
			emptyHome: true,
		},
		{
			name: "successful sync compiles and provisions all runtimes",
		},
		{
			name:           "successful sync compiles and provisions all runtimes with strict engine isolation",
			checkIsolation: true,
		},
		{
			name:          "stale primary CLAUDE.md removed when runtimes exist",
			staleClaudeMD: true,
		},
		{
			name:          "no dataDir writes primary CLAUDE.md",
			noDataDir:     true,
			wantPrimaryMD: true,
		},
		{
			name:           "no dataDir writes primary CLAUDE.md and AGENTS.md with per-engine content",
			noDataDir:      true,
			checkIsolation: true,
			wantPrimaryMD:  true,
		},
		{
			name:       "concurrent sync execution safe under systemRulesMu",
			concurrent: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSyncRulesProvisionCase(t, tc)
		})
	}
}

type syncRulesFaultCase struct {
	name           string
	zeroRules      bool
	tornAerialRel  string
	homeBlockerRel string
	dataBlockerRel string
	wantErr        bool
}

func runSyncRulesFaultCase(t *testing.T, tc syncRulesFaultCase) {
	t.Helper()
	p := newTestProvisioner(t, map[string]string{
		"common/01_rule.md":           "Common content",
		"discord/01_rule.md":          "Discord content",
		"discord/agy/01_agy.md":       "Agy Discord Content",
		"discord/claude/01_claude.md": "Claude Discord Content",
		"discord/codex/01_codex.md":   "Codex Discord Content",
		"discord/muse/01_muse.md":     "Muse Discord Content",
		"voice/01_rule.md":            "Voice content",
		"ephemeral/01_rule.md":        "Ephemeral content",
	}, nil)

	if tc.zeroRules {
		p.SetAerialRulesDir(t.TempDir())
		p.SetConfigRulesDir(t.TempDir())
	}
	if tc.tornAerialRel != "" {
		writeTestFile(t, filepath.Join(p.aerialRulesDir, tc.tornAerialRel), "")
	}
	if tc.homeBlockerRel != "" {
		writeTestFile(t, filepath.Join(p.homeDir, tc.homeBlockerRel), "file blocker")
	}
	if tc.dataBlockerRel != "" {
		writeTestFile(t, filepath.Join(p.dataDir, tc.dataBlockerRel), "file blocker")
	}

	err := p.SyncRules("Custom System Prompt")
	require.Equal(t, tc.wantErr, err != nil, "SyncRules() error = %v", err)

	if !tc.wantErr {
		rulesDir := filepath.Join(p.homeDir, ".gemini", "rules")
		entries, rErr := os.ReadDir(rulesDir)
		require.NoError(t, rErr, "expected rules in %s", rulesDir)
		require.NotEmpty(t, entries, "expected rules in %s", rulesDir)
		assertPrimaryRulesMD(t, p, false, false)
		assertRuntimeRulesMD(t, p)
	}
}

func TestSyncRules_CompilationAndWriteFaults(t *testing.T) {
	tests := []syncRulesFaultCase{
		{
			name:      "zero rules aborts swap under lobotomy protection",
			zeroRules: true,
			wantErr:   true,
		},
		{
			name:          "voice rules compilation failure returns error",
			tornAerialRel: "voice/torn.md",
			wantErr:       true,
		},
		{
			name:          "ephemeral rules compilation failure returns error",
			tornAerialRel: "ephemeral/torn.md",
			wantErr:       true,
		},
		{
			name:          "claude discord rules compilation failure returns error",
			tornAerialRel: "discord/claude/torn.md",
			wantErr:       true,
		},
		{
			name:          "codex discord rules compilation failure returns error",
			tornAerialRel: "discord/codex/torn.md",
			wantErr:       true,
		},
		{
			name:           "primary rules write failure returns error",
			homeBlockerRel: ".gemini/rules",
			wantErr:        true,
		},
		{
			name:           "config rules write failure logs warning but succeeds",
			homeBlockerRel: ".gemini/config/rules",
			wantErr:        false,
		},
		{
			name:           "runtime rules write failure logs warning and continues",
			dataBlockerRel: "runtimes/discord/.gemini/rules",
			wantErr:        false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runSyncRulesFaultCase(t, tc)
		})
	}
}

func TestStripRuleFrontmatter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "with frontmatter", input: "---\nkey: val\n---\nbody text", want: "body text"},
		{name: "without frontmatter", input: "plain rule content", want: "plain rule content"},
		{name: "unterminated frontmatter", input: "---\nkey: val without closing", want: "---\nkey: val without closing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := stripRuleFrontmatter(tc.input)
			require.Equal(t, tc.want, got, "stripRuleFrontmatter(%q)", tc.input)
		})
	}
}
