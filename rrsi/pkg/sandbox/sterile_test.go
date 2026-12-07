package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func createFakeAerialSource(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	ruleFiles := map[string]string{
		"rules/common/01-identity.md":                                 "identity",
		"rules/common/02-invariants.md":                               "invariants",
		"rules/discord/01-messaging.md":                               "messaging",
		"rules/discord/04-engineering.md":                             "secret-eng",
		"rules/discord/05-security.md":                                "secret-sec",
		"rules/discord/06-architecture.md":                            "secret-arch",
		"rules/discord/07-checklist.md":                               "secret-check",
		"rules/discord/claude/01-claude.md":                           "claude-rule",
		"rules/discord/codex/01-codex.md":                             "codex-rule",
		"rules/discord/muse/01-muse.md":                               "muse-rule",
		".agents/skills/discord/alpha/SKILL.md":                       "# alpha",
		".agents/skills/discord/writing-go/SKILL.md":                  "# writing-go",
		".agents/skills/discord/ci-remediation/SKILL.md":              "# ci-remediation",
		".agents/skills/discord/self-improvement/SKILL.md":            "# self-improvement",
		".agents/skills/discord/vanadis-build-orchestration/SKILL.md": "# vanadis",
		".agents/skills/discord/codebase-sweep/SKILL.md":              "# codebase-sweep",
		".agents/skills/discord/incident-triage/SKILL.md":             "# triage",
		".agents/skills/discord/system-design-resilience/SKILL.md":    "# resilience v1",
	}

	for rel, content := range ruleFiles {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			require.FailNowf(t, "test failed", "write %s: %v", full, err)
		}
	}
	return root
}

func TestTrialConfigValidate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		cfg     TrialConfig
		wantErr bool
	}{
		{
			name:    "valid control agy",
			cfg:     TrialConfig{Engine: "agy", Mode: "control", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md"},
			wantErr: false,
		},
		{
			name:    "valid treatment claude",
			cfg:     TrialConfig{Engine: "CLAUDE", Mode: "TREATMENT", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md"},
			wantErr: false,
		},
		{
			name:    "invalid engine",
			cfg:     TrialConfig{Engine: "unknown", Mode: "control", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md"},
			wantErr: true,
		},
		{
			name:    "invalid mode",
			cfg:     TrialConfig{Engine: "codex", Mode: "baseline", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md"},
			wantErr: true,
		},
		{
			name:    "missing output dir",
			cfg:     TrialConfig{Engine: "muse", Mode: "control", SpecPath: "/tmp/req.md"},
			wantErr: true,
		},
		{
			name:    "missing spec and prompt path",
			cfg:     TrialConfig{Engine: "muse", Mode: "control", OutputDir: "/tmp/out"},
			wantErr: true,
		},
		{
			name:    "valid prompt file without spec",
			cfg:     TrialConfig{Engine: "muse", Mode: "control", OutputDir: "/tmp/out", PromptFilePath: "/tmp/prompt.txt"},
			wantErr: false,
		},
		{
			name:    "valid custom skill name",
			cfg:     TrialConfig{Engine: "agy", Mode: "treatment", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md", SkillName: "alpha"},
			wantErr: false,
		},
		{
			name:    "skill name with slash rejected",
			cfg:     TrialConfig{Engine: "agy", Mode: "treatment", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md", SkillName: "a/b"},
			wantErr: true,
		},
		{
			name:    "skill name with backslash rejected",
			cfg:     TrialConfig{Engine: "agy", Mode: "treatment", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md", SkillName: `a\b`},
			wantErr: true,
		},
		{
			name:    "skill name with dotdot rejected",
			cfg:     TrialConfig{Engine: "agy", Mode: "treatment", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md", SkillName: ".."},
			wantErr: true,
		},
		{
			name:    "skill name dot rejected",
			cfg:     TrialConfig{Engine: "agy", Mode: "treatment", OutputDir: "/tmp/out", SpecPath: "/tmp/req.md", SkillName: "."},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if (err != nil) != tc.wantErr {
				require.FailNowf(t, "test failed", "Validate() error = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

type sterileTreeCase struct {
	name           string
	engine         string
	mode           string
	wantEngineRule string
	wantSkills     []string
	wantSHA        string
}

func verifySterileTreeCase(t *testing.T, srcAerial, specFile string, tc sterileTreeCase) {
	t.Helper()
	outDir := filepath.Join(t.TempDir(), "trial")
	paths, err := PrepareSterileTree(TrialConfig{
		Engine:          tc.engine,
		Mode:            tc.mode,
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
		StackEndpoints: StackEndpoints{
			DatabaseURL:         "postgres://pulse:pulse@pg:5432/pulse",
			NATSURL:             "nats://nats:4222",
			RestateIngressURL:   "http://restate:8080",
			RestateAdminURL:     "http://restate:9070",
			RestateAdvertiseURL: "http://pod:9080",
		},
	})
	if err != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree() error = %v", err)
	}
	if paths.SkillSHA != tc.wantSHA {
		require.FailNowf(t, "test failed", "SkillSHA = %q, want %q", paths.SkillSHA, tc.wantSHA)
	}
	if !slices.Equal(paths.SymlinkedSkills, tc.wantSkills) {
		require.FailNowf(t, "test failed", "SymlinkedSkills = %v, want %v", paths.SymlinkedSkills, tc.wantSkills)
	}

	assertAllowlistedAndBannedRules(t, paths.ShareDir, tc.wantEngineRule)
	assertEmptyConfigAndExcludedSkills(t, paths.ShareDir)
	assertWorkspaceFiles(t, paths)
}

func assertAllowlistedAndBannedRules(t *testing.T, shareDir, wantEngineRule string) {
	t.Helper()
	for _, rel := range allowlistedRuleFiles {
		p := filepath.Join(shareDir, "aerial", "rules", filepath.FromSlash(rel))
		if _, statErr := os.Stat(p); statErr != nil {
			require.FailNowf(t, "test failed", "expected allowlisted rule %s: %v", rel, statErr)
		}
	}
	for _, banned := range []string{
		"discord/04-engineering.md",
		"discord/05-security.md",
		"discord/06-architecture.md",
		"discord/07-checklist.md",
	} {
		p := filepath.Join(shareDir, "aerial", "rules", filepath.FromSlash(banned))
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "banned rule %s should not exist in sterile tree", banned)
		}
	}
	if wantEngineRule != "" {
		p := filepath.Join(shareDir, "aerial", "rules", filepath.FromSlash(wantEngineRule))
		if _, statErr := os.Stat(p); statErr != nil {
			require.FailNowf(t, "test failed", "expected engine rule %s: %v", wantEngineRule, statErr)
		}
	}
}

func assertEmptyConfigAndExcludedSkills(t *testing.T, shareDir string) {
	t.Helper()
	cfgEntries, err := os.ReadDir(filepath.Join(shareDir, "aerial-config", "rules"))
	if err != nil || len(cfgEntries) != 0 {
		require.FailNowf(t, "test failed", "expected empty aerial-config/rules, got entries=%v err=%v", cfgEntries, err)
	}
	for name := range excludedDiscordSkills {
		p := filepath.Join(shareDir, "aerial", ".agents", "skills", "discord", name)
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "excluded skill %s should not exist", name)
		}
	}
}

func assertWorkspaceFiles(t *testing.T, paths SterilePaths) {
	t.Helper()
	reqBytes, err := os.ReadFile(filepath.Join(paths.WorkspaceDir, "requirements.md"))
	if err != nil || string(reqBytes) != "# Spec 01" {
		require.FailNowf(t, "test failed", "requirements.md = %q, err = %v", string(reqBytes), err)
	}
	envBytes, err := os.ReadFile(paths.EnvFilePath)
	if err != nil {
		require.FailNowf(t, "test failed", "read .env: %v", err)
	}
	envStr := string(envBytes)
	for _, wantLine := range []string{
		"DATABASE_URL=postgres://pulse:pulse@pg:5432/pulse",
		"NATS_URL=nats://nats:4222",
		"RESTATE_INGRESS_URL=http://restate:8080",
		"RESTATE_ADMIN_URL=http://restate:9070",
		"RESTATE_ADVERTISE_URL=http://pod:9080",
		"RESTATE_PORT=9080",
		"HTTP_PORT=8080",
	} {
		if !strings.Contains(envStr, wantLine) {
			require.FailNowf(t, "test failed", ".env missing %q in:\n%s", wantLine, envStr)
		}
	}
}

func TestPrepareSterileTree(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec 01"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}

	resilienceSum := sha256.Sum256([]byte("# resilience v1"))
	wantSHA := hex.EncodeToString(resilienceSum[:])

	cases := []sterileTreeCase{
		{
			name:       "agy control omits resilience",
			engine:     "agy",
			mode:       ModeControl,
			wantSkills: []string{"alpha"},
			wantSHA:    "",
		},
		{
			name:           "claude treatment includes resilience and claude rules",
			engine:         "claude",
			mode:           ModeTreatment,
			wantEngineRule: "discord/claude/01-claude.md",
			wantSkills:     []string{"alpha", "system-design-resilience"},
			wantSHA:        wantSHA,
		},
		{
			name:           "codex control omits resilience and includes codex rules",
			engine:         "codex",
			mode:           ModeControl,
			wantEngineRule: "discord/codex/01-codex.md",
			wantSkills:     []string{"alpha"},
			wantSHA:        "",
		},
		{
			name:           "muse treatment includes resilience and muse rules",
			engine:         "muse",
			mode:           ModeTreatment,
			wantEngineRule: "discord/muse/01-muse.md",
			wantSkills:     []string{"alpha", "system-design-resilience"},
			wantSHA:        wantSHA,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			verifySterileTreeCase(t, srcAerial, specFile, tc)
		})
	}
}

func TestPrepareSterileTreeErrors(t *testing.T) {
	t.Parallel()

	if _, err := PrepareSterileTree(TrialConfig{}); err == nil {
		require.FailNow(t, "expected error for empty TrialConfig")
	}

	// Missing spec file fails before copying.
	srcAerial := createFakeAerialSource(t)
	_, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        "/nonexistent/spec.md",
		OutputDir:       filepath.Join(t.TempDir(), "trial-nospec"),
		SourceAerialDir: srcAerial,
	})
	if err == nil {
		require.FailNow(t, "expected error for missing spec file")
	}

	// Treatment mode with missing system-design-resilience/SKILL.md fails hashing.
	noSkillMD := createFakeAerialSource(t)
	if rmErr := os.Remove(filepath.Join(noSkillMD, ".agents", "skills", "discord", "system-design-resilience", "SKILL.md")); rmErr != nil {
		require.FailNowf(t, "test failed", "remove SKILL.md: %v", rmErr)
	}
	specFile := filepath.Join(t.TempDir(), "req.md")
	if wErr := os.WriteFile(specFile, []byte("# Spec"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write spec: %v", wErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-noskillmd"),
		SourceAerialDir: noSkillMD,
	})
	if err == nil {
		require.FailNow(t, "expected error for missing SKILL.md in treatment mode")
	}

	// Copy skill with subdirectory and symlinked subdirectory.
	t.Run("symlinked subdir", func(t *testing.T) {
		t.Parallel()
		testPrepareSterileTreeSymlinkAndFiles(t, srcAerial, specFile)
	})
	t.Run("rule and skill errors", func(t *testing.T) {
		t.Parallel()
		testPrepareSterileTreeRuleAndSkillErrors(t, srcAerial, specFile)
	})
}

func testPrepareSterileTreeSymlinkAndFiles(t *testing.T, srcAerial, specFile string) {
	t.Helper()
	withSubdir := createFakeAerialSource(t)
	subTarget := filepath.Join(withSubdir, "linked-refs")
	if mkErr := os.MkdirAll(subTarget, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir subTarget: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(subTarget, "ref.md"), []byte("ref"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write ref.md: %v", wErr)
	}
	alphaDir := filepath.Join(withSubdir, ".agents", "skills", "discord", "alpha")
	if symErr := os.Symlink(subTarget, filepath.Join(alphaDir, "refs")); symErr != nil {
		require.FailNowf(t, "test failed", "symlink refs: %v", symErr)
	}
	paths, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-subdir"),
		SourceAerialDir: withSubdir,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree with symlinked subdir failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(paths.ShareDir, "aerial", ".agents", "skills", "discord", "alpha", "refs", "ref.md")); statErr != nil {
		require.FailNowf(t, "test failed", "expected copied symlinked subdir file: %v", statErr)
	}

	// Missing discord skills directory returns error.
	noSkills := createFakeAerialSource(t)
	if rmErr := os.RemoveAll(filepath.Join(noSkills, ".agents", "skills", "discord")); rmErr != nil {
		require.FailNowf(t, "test failed", "remove skills dir: %v", rmErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-noskills"),
		SourceAerialDir: noSkills,
	})
	if err == nil {
		require.FailNow(t, "expected error for missing discord skills dir")
	}

	// Unwritable OutputDir returns error.
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       "/dev/null/impossible-out",
		SourceAerialDir: srcAerial,
	})
	if err == nil {
		require.FailNow(t, "expected error for unwritable OutputDir")
	}

	// Engine rules path is a file (not a directory) -> os.ReadDir error.
	badEngineRules := createFakeAerialSource(t)
	if rmErr := os.RemoveAll(filepath.Join(badEngineRules, "rules", "discord", "claude")); rmErr != nil {
		require.FailNowf(t, "test failed", "remove claude rules: %v", rmErr)
	}
	if wErr := os.WriteFile(filepath.Join(badEngineRules, "rules", "discord", "claude"), []byte("not-a-dir"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write claude file: %v", wErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-badengine"),
		SourceAerialDir: badEngineRules,
	})
	if err == nil {
		require.FailNow(t, "expected error when engine rules path is a file")
	}

	// Non-directory entry in discord skills is skipped.
	withFileSkill := createFakeAerialSource(t)
	if wErr := os.WriteFile(filepath.Join(withFileSkill, ".agents", "skills", "discord", "README.md"), []byte("hi"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write README: %v", wErr)
	}
	paths2, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-fileskill"),
		SourceAerialDir: withFileSkill,
	})
	if err != nil || !slices.Equal(paths2.SymlinkedSkills, []string{"alpha"}) {
		require.FailNowf(t, "test failed", "unexpected result with file in skills dir: paths=%+v err=%v", paths2, err)
	}

	// Passing a directory path to writeWorkspaceEnv fails.
	if wErr := writeWorkspaceEnv(t.TempDir(), StackEndpoints{}); wErr == nil {
		require.FailNow(t, "expected error when .env target is a directory")
	}
}

func testPrepareSterileTreeRuleAndSkillErrors(t *testing.T, _, specFile string) {
	t.Helper()
	// Missing allowlisted rule returns error.
	missingRule := createFakeAerialSource(t)
	if rmErr := os.Remove(filepath.Join(missingRule, "rules", "common", "01-identity.md")); rmErr != nil {
		require.FailNowf(t, "test failed", "remove rule: %v", rmErr)
	}
	_, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-missingrule"),
		SourceAerialDir: missingRule,
	})
	if err == nil {
		require.FailNow(t, "expected error for missing allowlisted rule")
	}

	// Directory in place of engine rule file is skipped cleanly.
	dirEngineRule := createFakeAerialSource(t)
	if mkErr := os.MkdirAll(filepath.Join(dirEngineRule, "rules", "discord", "claude", "dir-rule"), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir dir-rule: %v", mkErr)
	}
	if _, dErr := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-direnginerule"),
		SourceAerialDir: dirEngineRule,
	}); dErr != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree with dir engine rule failed: %v", dErr)
	}
	// Broken symlink inside skill dir fails copyDirRecursive.
	brokenSkill := createFakeAerialSource(t)
	if symErr := os.Symlink("/nonexistent/target/xyz", filepath.Join(brokenSkill, ".agents", "skills", "discord", "alpha", "broken")); symErr != nil {
		require.FailNowf(t, "test failed", "symlink broken: %v", symErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-broken-skill"),
		SourceAerialDir: brokenSkill,
	})
	if err == nil {
		require.FailNow(t, "expected error for broken symlink in skill dir")
	}

	// Broken symlink in engine rules dir fails copyFile.
	brokenEngineRule := createFakeAerialSource(t)
	if symErr := os.Symlink("/nonexistent/rule.md", filepath.Join(brokenEngineRule, "rules", "discord", "claude", "02-broken.md")); symErr != nil {
		require.FailNowf(t, "test failed", "symlink broken rule: %v", symErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-broken-enginerule"),
		SourceAerialDir: brokenEngineRule,
	})
	if err == nil {
		require.FailNow(t, "expected error for broken symlink in engine rules dir")
	}

	// Symlink to a regular file inside SourceAerialDir is copied as a file.
	fileLinkSkill := createFakeAerialSource(t)
	targetFile := filepath.Join(fileLinkSkill, "extra.md")
	if wErr := os.WriteFile(targetFile, []byte("extra"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write extra: %v", wErr)
	}
	if symErr := os.Symlink(targetFile, filepath.Join(fileLinkSkill, ".agents", "skills", "discord", "alpha", "extra.md")); symErr != nil {
		require.FailNowf(t, "test failed", "symlink extra: %v", symErr)
	}
	filePaths, fErr := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-filelink"),
		SourceAerialDir: fileLinkSkill,
	})
	if fErr != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree with file symlink failed: %v", fErr)
	}
	copiedExtra, rErr := os.ReadFile(filepath.Join(filePaths.ShareDir, "aerial", ".agents", "skills", "discord", "alpha", "extra.md"))
	if rErr != nil || string(copiedExtra) != "extra" {
		require.FailNowf(t, "test failed", "copied extra.md = %q, err = %v", string(copiedExtra), rErr)
	}

	if cErr := copyFile(specFile, "/dev/null/sub/file", 0o644); cErr == nil {
		require.FailNow(t, "expected copyFile error for impossible destination")
	}
	if cErr := copyFile(t.TempDir(), filepath.Join(t.TempDir(), "out"), 0o644); cErr == nil {
		require.FailNow(t, "expected copyFile error when source is a directory")
	}
	if dErr := copyDirRecursive(filepath.Join(t.TempDir(), "missing"), t.TempDir(), ""); dErr == nil {
		require.FailNow(t, "expected copyDirRecursive error for missing source")
	}
}

func TestPrepareSterileTreeOwnershipAndSpecPreload(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "req.md")
	if err := os.WriteFile(specFile, []byte("# Spec"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}

	// Unmarked non-empty workspace directory must not be deleted.
	unownedOut := filepath.Join(t.TempDir(), "unowned")
	existingFile := filepath.Join(unownedOut, "workspace", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(existingFile), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir unowned workspace: %v", err)
	}
	if err := os.WriteFile(existingFile, []byte("precious"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write existing file: %v", err)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       unownedOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when OutputDir has non-empty workspace without ownership marker")
	}
	if got, err := os.ReadFile(existingFile); err != nil || string(got) != "precious" {
		require.FailNowf(t, "test failed", "existing file was modified or deleted: got=%q err=%v", string(got), err)
	}

	// Unmarked file at workspace path (not a directory) must also be rejected.
	fileAtWSOut := filepath.Join(t.TempDir(), "file-at-ws")
	if err := os.MkdirAll(fileAtWSOut, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir file-at-ws: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fileAtWSOut, "workspace"), []byte("x"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write file at workspace: %v", err)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       fileAtWSOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when workspace path is a regular file without ownership marker")
	}

	// Directory at ownership marker path must be rejected.
	dirMarkerOut := filepath.Join(t.TempDir(), "dir-marker")
	if err := os.MkdirAll(filepath.Join(dirMarkerOut, sterileOwnerMarker), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir dir marker: %v", err)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       dirMarkerOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when ownership marker is a directory")
	}

	// Unmarked non-empty sterile-share directory must not be deleted.
	unownedShareOut := filepath.Join(t.TempDir(), "unowned-share")
	existingShareFile := filepath.Join(unownedShareOut, "sterile-share", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(existingShareFile), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir unowned share: %v", err)
	}
	if err := os.WriteFile(existingShareFile, []byte("keep"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write existing share file: %v", err)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       unownedShareOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when sterile-share is non-empty without ownership marker")
	}

	// Runner-owned OutputDir is cleaned on reuse, and a spec inside workspace/ is preloaded before cleanup.
	testPrepareSterileTreeReuseAndSpecPreload(t, srcAerial, specFile)
}

func testPrepareSterileTreeReuseAndSpecPreload(t *testing.T, srcAerial, specFile string) {
	t.Helper()
	ownedOut := filepath.Join(t.TempDir(), "owned")
	paths1, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       ownedOut,
		SourceAerialDir: srcAerial,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "first PrepareSterileTree failed: %v", err)
	}
	staleFile := filepath.Join(paths1.WorkspaceDir, "stale.go")
	if wErr := os.WriteFile(staleFile, []byte("package main"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write stale file: %v", wErr)
	}
	prevSpec := filepath.Join(paths1.WorkspaceDir, "requirements.md")
	paths2, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        prevSpec,
		OutputDir:       ownedOut,
		SourceAerialDir: srcAerial,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "reuse PrepareSterileTree with spec inside workspace failed: %v", err)
	}
	if _, statErr := os.Stat(staleFile); !errors.Is(statErr, os.ErrNotExist) {
		require.FailNowf(t, "test failed", "expected stale file to be removed on reuse, stat err=%v", statErr)
	}
	gotSpec, err := os.ReadFile(filepath.Join(paths2.WorkspaceDir, "requirements.md"))
	if err != nil || string(gotSpec) != "# Spec" {
		require.FailNowf(t, "test failed", "reused requirements.md = %q, err = %v", string(gotSpec), err)
	}
}

func TestStackEndpointsHasAny(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		ep   StackEndpoints
		want bool
	}{
		{name: "zero value", ep: StackEndpoints{}, want: false},
		{name: "whitespace only", ep: StackEndpoints{DatabaseURL: "   ", HTTPPort: "\t"}, want: false},
		{name: "database url set", ep: StackEndpoints{DatabaseURL: "postgres://db"}, want: true},
		{name: "http port set", ep: StackEndpoints{HTTPPort: "9000"}, want: true},
		{name: "restate port set", ep: StackEndpoints{RestatePort: "9081"}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.ep.HasAny(); got != tc.want {
				require.FailNowf(t, "test failed", "HasAny() = %v, want %v", got, tc.want)
			}
		})
	}
}

func assertNoReservedSeededFiles(t *testing.T, workspaceDir string) {
	t.Helper()
	for _, reserved := range []string{trialResultFilename, innerTranscriptFilename, ".env"} {
		if _, statErr := os.Stat(filepath.Join(workspaceDir, reserved)); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "expected reserved seeded file %s to be stripped", reserved)
		}
	}
}

func TestPrepareSterileTreeGeneralizedOptions(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	alphaSum := sha256.Sum256([]byte("# alpha"))
	wantAlphaSHA := hex.EncodeToString(alphaSum[:])

	promptFile := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(promptFile, []byte("  Solve the Go kata in /workspace  \n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prompt: %v", err)
	}

	seedDir := filepath.Join(t.TempDir(), "seed")
	if err := os.MkdirAll(filepath.Join(seedDir, "pkg"), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir seed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "go.mod"), []byte("module example.com/kata\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write seed go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "pkg", "kata.go"), []byte("package pkg\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write seed kata.go: %v", err)
	}
	for _, reserved := range []string{trialResultFilename, innerTranscriptFilename, ".env"} {
		if err := os.WriteFile(filepath.Join(seedDir, reserved), []byte("stale"), 0o644); err != nil {
			require.FailNowf(t, "test failed", "write reserved seed %s: %v", reserved, err)
		}
	}

	t.Run("custom skill control omits alpha and no env when endpoints empty", func(t *testing.T) {
		t.Parallel()
		outDir := filepath.Join(t.TempDir(), "ctrl")
		paths, err := PrepareSterileTree(TrialConfig{
			Engine:          "agy",
			Mode:            ModeControl,
			SkillName:       "alpha",
			PromptFilePath:  promptFile,
			SeedDir:         seedDir,
			OutputDir:       outDir,
			SourceAerialDir: srcAerial,
		})
		if err != nil {
			require.FailNowf(t, "test failed", "PrepareSterileTree() error = %v", err)
		}
		if paths.SkillSHA != "" {
			require.FailNowf(t, "test failed", "SkillSHA = %q, want empty", paths.SkillSHA)
		}
		if !slices.Equal(paths.SymlinkedSkills, []string{"system-design-resilience"}) {
			require.FailNowf(t, "test failed", "SymlinkedSkills = %v, want [system-design-resilience]", paths.SymlinkedSkills)
		}
		if paths.EnvFilePath != "" {
			require.FailNowf(t, "test failed", "EnvFilePath = %q, want empty", paths.EnvFilePath)
		}
		if _, statErr := os.Stat(filepath.Join(paths.WorkspaceDir, ".env")); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "expected .env to be absent when StackEndpoints is empty")
		}
		if _, statErr := os.Stat(filepath.Join(paths.WorkspaceDir, "requirements.md")); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "expected requirements.md to be absent when SpecPath is empty")
		}
		gotPrompt, rErr := os.ReadFile(filepath.Join(paths.ShareDir, evalPromptFilename))
		if rErr != nil || strings.TrimSpace(string(gotPrompt)) != "Solve the Go kata in /workspace" {
			require.FailNowf(t, "test failed", "eval-prompt.txt = (%q, %v)", string(gotPrompt), rErr)
		}
		if _, statErr := os.Stat(filepath.Join(paths.WorkspaceDir, "pkg", "kata.go")); statErr != nil {
			require.FailNowf(t, "test failed", "expected seeded pkg/kata.go: %v", statErr)
		}
		assertNoReservedSeededFiles(t, paths.WorkspaceDir)
	})

	t.Run("custom skill treatment hashes alpha SKILL.md", func(t *testing.T) {
		t.Parallel()
		outDir := filepath.Join(t.TempDir(), "treat")
		paths, err := PrepareSterileTree(TrialConfig{
			Engine:          "agy",
			Mode:            ModeTreatment,
			SkillName:       "alpha",
			PromptFilePath:  promptFile,
			OutputDir:       outDir,
			SourceAerialDir: srcAerial,
		})
		if err != nil {
			require.FailNowf(t, "test failed", "PrepareSterileTree() error = %v", err)
		}
		if paths.SkillSHA != wantAlphaSHA {
			require.FailNowf(t, "test failed", "SkillSHA = %q, want %q", paths.SkillSHA, wantAlphaSHA)
		}
		if !slices.Equal(paths.SymlinkedSkills, []string{"alpha", "system-design-resilience"}) {
			require.FailNowf(t, "test failed", "SymlinkedSkills = %v, want [alpha system-design-resilience]", paths.SymlinkedSkills)
		}
	})
}

func TestPrepareSterileTreeCrossEvalExcludedSkill(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	promptFile := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(promptFile, []byte("Solve the Go kata\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prompt: %v", err)
	}

	writingGoSum := sha256.Sum256([]byte("# writing-go"))
	wantWritingGoSHA := hex.EncodeToString(writingGoSum[:])

	cases := []struct {
		name       string
		mode       string
		wantSkills []string
		wantSHA    string
	}{
		{
			name:       "control omits writing-go",
			mode:       ModeControl,
			wantSkills: []string{"alpha", "system-design-resilience"},
			wantSHA:    "",
		},
		{
			name:       "treatment includes and hashes writing-go",
			mode:       ModeTreatment,
			wantSkills: []string{"alpha", "system-design-resilience", "writing-go"},
			wantSHA:    wantWritingGoSHA,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			paths, err := PrepareSterileTree(TrialConfig{
				Engine:          "agy",
				Mode:            tc.mode,
				SkillName:       "writing-go",
				PromptFilePath:  promptFile,
				OutputDir:       filepath.Join(t.TempDir(), tc.mode),
				SourceAerialDir: srcAerial,
			})
			if err != nil {
				require.FailNowf(t, "test failed", "PrepareSterileTree() error = %v", err)
			}
			if paths.SkillSHA != tc.wantSHA {
				require.FailNowf(t, "test failed", "SkillSHA = %q, want %q", paths.SkillSHA, tc.wantSHA)
			}
			if !slices.Equal(paths.SymlinkedSkills, tc.wantSkills) {
				require.FailNowf(t, "test failed", "SymlinkedSkills = %v, want %v", paths.SymlinkedSkills, tc.wantSkills)
			}
		})
	}
}

func TestPrepareSterileTreeCrossEvalSkillIsolation(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	promptFile := filepath.Join(t.TempDir(), "prompt.txt")
	require.NoError(t, os.WriteFile(promptFile, []byte("Evaluate isolated skill\n"), 0o644))

	resilienceSum := sha256.Sum256([]byte("# resilience v1"))
	wantResilienceSHA := hex.EncodeToString(resilienceSum[:])

	skills := []struct {
		name         string
		skillContent string
		treatSkills  []string
	}{
		{
			name:         "vanadis-build-orchestration",
			skillContent: "# vanadis",
			treatSkills:  []string{"alpha", "system-design-resilience", "vanadis-build-orchestration"},
		},
		{
			name:         "codebase-sweep",
			skillContent: "# codebase-sweep",
			treatSkills:  []string{"alpha", "codebase-sweep", "system-design-resilience"},
		},
		{
			name:         "incident-triage",
			skillContent: "# triage",
			treatSkills:  []string{"alpha", "incident-triage", "system-design-resilience"},
		},
	}

	for _, sk := range skills {
		sum := sha256.Sum256([]byte(sk.skillContent))
		wantSkillSHA := hex.EncodeToString(sum[:])

		cases := []struct {
			name       string
			skillName  string
			mode       string
			wantSkills []string
			wantSHA    string
		}{
			{
				name:       "other skill eval excludes " + sk.name,
				skillName:  "system-design-resilience",
				mode:       ModeTreatment,
				wantSkills: []string{"alpha", "system-design-resilience"},
				wantSHA:    wantResilienceSHA,
			},
			{
				name:       sk.name + " control omits " + sk.name,
				skillName:  sk.name,
				mode:       ModeControl,
				wantSkills: []string{"alpha", "system-design-resilience"},
				wantSHA:    "",
			},
			{
				name:       sk.name + " treatment includes and hashes " + sk.name,
				skillName:  sk.name,
				mode:       ModeTreatment,
				wantSkills: sk.treatSkills,
				wantSHA:    wantSkillSHA,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				paths, err := PrepareSterileTree(TrialConfig{
					Engine:          "agy",
					Mode:            tc.mode,
					SkillName:       tc.skillName,
					PromptFilePath:  promptFile,
					OutputDir:       filepath.Join(t.TempDir(), tc.mode),
					SourceAerialDir: srcAerial,
				})
				require.NoError(t, err)
				require.Equal(t, tc.wantSHA, paths.SkillSHA)
				require.Equal(t, tc.wantSkills, paths.SymlinkedSkills)
				if tc.skillName == "system-design-resilience" {
					_, statErr := os.Stat(filepath.Join(paths.ShareDir, "aerial", ".agents", "skills", "discord", sk.name))
					require.ErrorIs(t, statErr, os.ErrNotExist)
				}
			})
		}
	}
}

func TestPrepareSterileTreeGeneralizedErrors(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	promptFile := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(promptFile, []byte("Solve the Go kata\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prompt: %v", err)
	}
	emptyPromptFile := filepath.Join(t.TempDir(), "empty-prompt.txt")
	if err := os.WriteFile(emptyPromptFile, []byte("   \n\t "), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write empty prompt: %v", err)
	}

	errCases := []struct {
		name               string
		cfg                TrialConfig
		wantOutDirUncreate bool
		wantErrSubstr      string
	}{
		{
			name: "missing prompt file",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeControl,
				PromptFilePath:  "/nonexistent/prompt.txt",
				OutputDir:       filepath.Join(t.TempDir(), "missing-prompt"),
				SourceAerialDir: srcAerial,
			},
			wantOutDirUncreate: true,
		},
		{
			name: "empty prompt file",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeControl,
				PromptFilePath:  emptyPromptFile,
				OutputDir:       filepath.Join(t.TempDir(), "empty-prompt"),
				SourceAerialDir: srcAerial,
			},
			wantOutDirUncreate: true,
		},
		{
			name: "missing seed dir",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeControl,
				PromptFilePath:  promptFile,
				SeedDir:         "/nonexistent/seed-dir",
				OutputDir:       filepath.Join(t.TempDir(), "missing-seed"),
				SourceAerialDir: srcAerial,
			},
			wantOutDirUncreate: true,
		},
		{
			name: "seed dir is a regular file",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeControl,
				PromptFilePath:  promptFile,
				SeedDir:         promptFile,
				OutputDir:       filepath.Join(t.TempDir(), "file-seed"),
				SourceAerialDir: srcAerial,
			},
			wantOutDirUncreate: true,
		},
		{
			name: "unknown skill in treatment mode",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeTreatment,
				SkillName:       "nonexistent-skill",
				PromptFilePath:  promptFile,
				OutputDir:       filepath.Join(t.TempDir(), "unknown-treat"),
				SourceAerialDir: srcAerial,
			},
		},
		{
			name: "unknown skill in control mode",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeControl,
				SkillName:       "nonexistent-skill",
				PromptFilePath:  promptFile,
				OutputDir:       filepath.Join(t.TempDir(), "unknown-ctrl"),
				SourceAerialDir: srcAerial,
			},
		},
		{
			name: "excluded skill rejected",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeTreatment,
				SkillName:       "self-improvement",
				PromptFilePath:  promptFile,
				OutputDir:       filepath.Join(t.TempDir(), "excluded-skill"),
				SourceAerialDir: srcAerial,
			},
			wantErrSubstr: "excluded from sterile evals",
		},
		{
			name: "excluded ci-remediation skill rejected",
			cfg: TrialConfig{
				Engine:          "agy",
				Mode:            ModeTreatment,
				SkillName:       "ci-remediation",
				PromptFilePath:  promptFile,
				OutputDir:       filepath.Join(t.TempDir(), "excluded-ci-remediation"),
				SourceAerialDir: srcAerial,
			},
			wantErrSubstr: "excluded from sterile evals",
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := PrepareSterileTree(tc.cfg)
			if err == nil {
				require.FailNowf(t, "test failed", "expected error for %s", tc.name)
			}
			if tc.wantErrSubstr != "" && !strings.Contains(err.Error(), tc.wantErrSubstr) {
				require.FailNowf(t, "test failed", "PrepareSterileTree() error = %q, want substring %q", err.Error(), tc.wantErrSubstr)
			}
			if tc.wantOutDirUncreate {
				if _, statErr := os.Stat(tc.cfg.OutputDir); !os.IsNotExist(statErr) {
					require.FailNowf(t, "test failed", "expected OutputDir %s to remain uncreated on early validation error, stat err=%v", tc.cfg.OutputDir, statErr)
				}
			}
		})
	}
}

func TestPrepareSterileTreeOverlappingSeedDir(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	promptFile := filepath.Join(t.TempDir(), "prompt.txt")
	if err := os.WriteFile(promptFile, []byte("Solve the Go kata\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prompt: %v", err)
	}

	parentDir := t.TempDir()
	nestedOut := filepath.Join(parentDir, "out")
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		PromptFilePath:  promptFile,
		SeedDir:         parentDir,
		OutputDir:       nestedOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when OutputDir is inside SeedDir")
	}
	if _, statErr := os.Stat(nestedOut); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected nested OutputDir %s to remain uncreated", nestedOut)
	}

	// SeedDir inside OutputDir (e.g. prior workspace) must also be rejected before cleanup.
	reusedOut := t.TempDir()
	priorWS := filepath.Join(reusedOut, "workspace")
	if mkErr := os.MkdirAll(priorWS, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir priorWS: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(reusedOut, sterileOwnerMarker), []byte("eval-runner\n"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write marker: %v", wErr)
	}
	keepFile := filepath.Join(priorWS, "keep.go")
	if wErr := os.WriteFile(keepFile, []byte("package keep\n"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write keep.go: %v", wErr)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		PromptFilePath:  promptFile,
		SeedDir:         priorWS,
		OutputDir:       reusedOut,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error when SeedDir is inside OutputDir")
	}
	if _, statErr := os.Stat(keepFile); statErr != nil {
		require.FailNowf(t, "test failed", "expected %s to survive rejected overlapping seed: %v", keepFile, statErr)
	}

	// Broken symlink inside seedDir fails during workspace seeding.
	brokenSeed := t.TempDir()
	if symErr := os.Symlink("/nonexistent/seed-target", filepath.Join(brokenSeed, "broken.go")); symErr != nil {
		require.FailNowf(t, "test failed", "symlink broken.go: %v", symErr)
	}
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		PromptFilePath:  promptFile,
		SeedDir:         brokenSeed,
		OutputDir:       filepath.Join(t.TempDir(), "broken-seed-out"),
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected error for broken symlink inside SeedDir")
	}
}

func TestPrepareSterileTreeSymlinkContainment_RejectsEscape(t *testing.T) {
	t.Parallel()

	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec 01"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}
	secretFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET_TOKEN"), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write secret: %v", err)
	}

	t.Run("skill file symlink outside source root", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		leakLink := filepath.Join(srcAerial, ".agents", "skills", "discord", "alpha", "leak.txt")
		if err := os.Symlink(secretFile, leakLink); err != nil {
			require.FailNowf(t, "test failed", "symlink leak: %v", err)
		}
		outDir := filepath.Join(t.TempDir(), "out")
		assertPrepareSterileFails(t, srcAerial, specFile, outDir)
		copiedLeak := filepath.Join(outDir, "sterile-share", "aerial", ".agents", "skills", "discord", "alpha", "leak.txt")
		if _, statErr := os.Stat(copiedLeak); !os.IsNotExist(statErr) {
			require.FailNowf(t, "test failed", "escaped symlink target %s should not exist in output", copiedLeak)
		}
	})

	t.Run("rule file symlink outside source root", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		rulePath := filepath.Join(srcAerial, "rules", "common", "01-identity.md")
		if err := os.Remove(rulePath); err != nil {
			require.FailNowf(t, "test failed", "remove rule: %v", err)
		}
		if err := os.Symlink(secretFile, rulePath); err != nil {
			require.FailNowf(t, "test failed", "symlink rule: %v", err)
		}
		assertPrepareSterileFails(t, srcAerial, specFile, filepath.Join(t.TempDir(), "out"))
	})

	t.Run("engine rule symlink outside source root", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		engineRule := filepath.Join(srcAerial, "rules", "discord", "claude", "02-leak.md")
		if err := os.Symlink(secretFile, engineRule); err != nil {
			require.FailNowf(t, "test failed", "symlink engine rule: %v", err)
		}
		assertPrepareSterileFails(t, srcAerial, specFile, filepath.Join(t.TempDir(), "out"))
	})

	t.Run("top-level skill dir symlink outside source root", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		outsideSkill := filepath.Join(t.TempDir(), "outside-skill")
		if err := os.MkdirAll(outsideSkill, 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir outside skill: %v", err)
		}
		if err := os.WriteFile(filepath.Join(outsideSkill, "SKILL.md"), []byte("leak"), 0o644); err != nil {
			require.FailNowf(t, "test failed", "write outside SKILL.md: %v", err)
		}
		if err := os.Symlink(outsideSkill, filepath.Join(srcAerial, ".agents", "skills", "discord", "beta")); err != nil {
			require.FailNowf(t, "test failed", "symlink skill dir: %v", err)
		}
		assertPrepareSterileFails(t, srcAerial, specFile, filepath.Join(t.TempDir(), "out"))
	})

	t.Run("allowlisted rule is a directory", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		rulePath := filepath.Join(srcAerial, "rules", "common", "01-identity.md")
		if err := os.Remove(rulePath); err != nil {
			require.FailNowf(t, "test failed", "remove rule: %v", err)
		}
		if err := os.MkdirAll(rulePath, 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir rule: %v", err)
		}
		assertPrepareSterileFails(t, srcAerial, specFile, filepath.Join(t.TempDir(), "out"))
	})

	t.Run("engine rule is a directory symlink", func(t *testing.T) {
		t.Parallel()
		srcAerial := createFakeAerialSource(t)
		subDir := filepath.Join(srcAerial, "rules", "discord", "sub")
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir sub: %v", err)
		}
		if err := os.Symlink(subDir, filepath.Join(srcAerial, "rules", "discord", "claude", "dir-link")); err != nil {
			require.FailNowf(t, "test failed", "symlink dir: %v", err)
		}
		assertPrepareSterileFails(t, srcAerial, specFile, filepath.Join(t.TempDir(), "out"))
	})
}

func TestPrepareSterileTreeSymlinkContainment_RejectsSpecEscape(t *testing.T) {
	t.Parallel()

	secretFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET_TOKEN"), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write secret: %v", err)
	}
	srcAerial := createFakeAerialSource(t)
	specDir := filepath.Join(srcAerial, "evals", "specs")
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir spec dir: %v", err)
	}
	inSourceSpec := filepath.Join(specDir, "01.md")
	if err := os.Symlink(secretFile, inSourceSpec); err != nil {
		require.FailNowf(t, "test failed", "symlink spec: %v", err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	assertPrepareSterileFails(t, srcAerial, inSourceSpec, outDir)
	copiedSpec := filepath.Join(outDir, "workspace", "requirements.md")
	if _, statErr := os.Stat(copiedSpec); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "escaped spec symlink target %s should not exist in output", copiedSpec)
	}
}

func assertPrepareSterileFails(t *testing.T, srcAerial, specFile, outDir string) {
	t.Helper()
	if _, err := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
	}); err == nil {
		require.FailNow(t, "expected PrepareSterileTree error for symlink escaping source root")
	}
}

func TestPrepareSterileTreeSymlinkContainment_AllowsInternal(t *testing.T) {
	t.Parallel()

	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec 01"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}
	realAerial := createFakeAerialSource(t)
	internalTarget := filepath.Join(realAerial, ".agents", "skills", "discord", "alpha", "SKILL.md")
	internalLink := filepath.Join(realAerial, ".agents", "skills", "discord", "alpha", "ALIAS.md")
	if err := os.Symlink(internalTarget, internalLink); err != nil {
		require.FailNowf(t, "test failed", "symlink internal: %v", err)
	}
	symlinkedSource := filepath.Join(t.TempDir(), "aerial-link")
	if err := os.Symlink(realAerial, symlinkedSource); err != nil {
		require.FailNowf(t, "test failed", "symlink source root: %v", err)
	}
	seedDir := filepath.Join(t.TempDir(), "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir seed: %v", err)
	}
	seedTarget := filepath.Join(t.TempDir(), "seed-note.txt")
	if err := os.WriteFile(seedTarget, []byte("seeded"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write seed target: %v", err)
	}
	if err := os.Symlink(seedTarget, filepath.Join(seedDir, "note.txt")); err != nil {
		require.FailNowf(t, "test failed", "symlink seed note: %v", err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	paths, err := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		SeedDir:         seedDir,
		OutputDir:       outDir,
		SourceAerialDir: symlinkedSource,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree() unexpected error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(paths.ShareDir, "aerial", ".agents", "skills", "discord", "alpha", "ALIAS.md"))
	if err != nil || string(got) != "# alpha" {
		require.FailNowf(t, "test failed", "ALIAS.md = %q, err = %v, want # alpha", string(got), err)
	}
	gotSeed, err := os.ReadFile(filepath.Join(paths.WorkspaceDir, "note.txt"))
	if err != nil || string(gotSeed) != "seeded" {
		require.FailNowf(t, "test failed", "workspace note.txt = %q, err = %v, want seeded", string(gotSeed), err)
	}

	// In-source spec symlink staying inside the symlinked checkout also succeeds.
	specDir := filepath.Join(realAerial, "evals", "specs")
	if mkErr := os.MkdirAll(specDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir spec dir: %v", mkErr)
	}
	specTarget := filepath.Join(realAerial, "evals", "shared-spec.md")
	if wErr := os.WriteFile(specTarget, []byte("# Internal Spec"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write spec target: %v", wErr)
	}
	inSourceSpecLink := filepath.Join(specDir, "01.md")
	if symErr := os.Symlink(filepath.Join("..", "shared-spec.md"), inSourceSpecLink); symErr != nil {
		require.FailNowf(t, "test failed", "symlink internal spec: %v", symErr)
	}
	paths2, err := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeTreatment,
		SpecPath:        filepath.Join(symlinkedSource, "evals", "specs", "01.md"),
		OutputDir:       filepath.Join(t.TempDir(), "out-internal-spec"),
		SourceAerialDir: symlinkedSource,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "PrepareSterileTree() with internal spec symlink unexpected error: %v", err)
	}
	gotSpec, err := os.ReadFile(filepath.Join(paths2.WorkspaceDir, "requirements.md"))
	if err != nil || string(gotSpec) != "# Internal Spec" {
		require.FailNowf(t, "test failed", "workspace requirements.md = %q, err = %v, want # Internal Spec", string(gotSpec), err)
	}
}

func TestPrepareSterileTreeSymlinkContainment_SeedAllowedRoot(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	domainsRoot := t.TempDir()
	seedDir := filepath.Join(domainsRoot, "domains", "demo", "seed")
	require.NoError(t, os.MkdirAll(seedDir, 0o755))

	specFile := filepath.Join(domainsRoot, "domains", "demo", "requirements.md")
	require.NoError(t, os.WriteFile(specFile, []byte("# Demo Spec"), 0o644))

	// Internal symlink inside domainsRoot succeeds.
	sharedFile := filepath.Join(domainsRoot, "shared.txt")
	require.NoError(t, os.WriteFile(sharedFile, []byte("shared-ok"), 0o644))
	require.NoError(t, os.Symlink(sharedFile, filepath.Join(seedDir, "shared.txt")))

	paths, err := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		SeedDir:         seedDir,
		SeedAllowedRoot: domainsRoot,
		OutputDir:       filepath.Join(t.TempDir(), "out-ok"),
		SourceAerialDir: srcAerial,
	})
	require.NoError(t, err)
	got, err := os.ReadFile(filepath.Join(paths.WorkspaceDir, "shared.txt"))
	require.NoError(t, err)
	require.Equal(t, "shared-ok", string(got))

	// Symlink escaping domainsRoot is rejected.
	outsideSecret := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outsideSecret, []byte("TOP_SECRET"), 0o600))
	require.NoError(t, os.Symlink(outsideSecret, filepath.Join(seedDir, "escape.txt")))

	outEscape := filepath.Join(t.TempDir(), "out-escape")
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		SeedDir:         seedDir,
		SeedAllowedRoot: domainsRoot,
		OutputDir:       outEscape,
		SourceAerialDir: srcAerial,
	})
	require.Error(t, err)
	_, statErr := os.Stat(filepath.Join(outEscape, "workspace", "escape.txt"))
	require.True(t, os.IsNotExist(statErr), "escaped symlink target should not be copied into workspace")
}
