package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		".agents/skills/discord/self-improvement/SKILL.md":            "# self-improvement",
		".agents/skills/discord/vanadis-build-orchestration/SKILL.md": "# vanadis",
		".agents/skills/discord/incident-triage/SKILL.md":             "# triage",
		".agents/skills/discord/system-design-resilience/SKILL.md":    "# resilience v1",
	}

	for rel, content := range ruleFiles {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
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
			name:    "missing spec path",
			cfg:     TrialConfig{Engine: "muse", Mode: "control", OutputDir: "/tmp/out"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() error = %v, wantErr = %v", err, tc.wantErr)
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
		t.Fatalf("PrepareSterileTree() error = %v", err)
	}
	if paths.SkillSHA != tc.wantSHA {
		t.Fatalf("SkillSHA = %q, want %q", paths.SkillSHA, tc.wantSHA)
	}
	if !slices.Equal(paths.SymlinkedSkills, tc.wantSkills) {
		t.Fatalf("SymlinkedSkills = %v, want %v", paths.SymlinkedSkills, tc.wantSkills)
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
			t.Fatalf("expected allowlisted rule %s: %v", rel, statErr)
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
			t.Fatalf("banned rule %s should not exist in sterile tree", banned)
		}
	}
	if wantEngineRule != "" {
		p := filepath.Join(shareDir, "aerial", "rules", filepath.FromSlash(wantEngineRule))
		if _, statErr := os.Stat(p); statErr != nil {
			t.Fatalf("expected engine rule %s: %v", wantEngineRule, statErr)
		}
	}
}

func assertEmptyConfigAndExcludedSkills(t *testing.T, shareDir string) {
	t.Helper()
	cfgEntries, err := os.ReadDir(filepath.Join(shareDir, "aerial-config", "rules"))
	if err != nil || len(cfgEntries) != 0 {
		t.Fatalf("expected empty aerial-config/rules, got entries=%v err=%v", cfgEntries, err)
	}
	for name := range excludedDiscordSkills {
		p := filepath.Join(shareDir, "aerial", ".agents", "skills", "discord", name)
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Fatalf("excluded skill %s should not exist", name)
		}
	}
}

func assertWorkspaceFiles(t *testing.T, paths SterilePaths) {
	t.Helper()
	reqBytes, err := os.ReadFile(filepath.Join(paths.WorkspaceDir, "requirements.md"))
	if err != nil || string(reqBytes) != "# Spec 01" {
		t.Fatalf("requirements.md = %q, err = %v", string(reqBytes), err)
	}
	envBytes, err := os.ReadFile(paths.EnvFilePath)
	if err != nil {
		t.Fatalf("read .env: %v", err)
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
			t.Fatalf(".env missing %q in:\n%s", wantLine, envStr)
		}
	}
}

func TestPrepareSterileTree(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec 01"), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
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
		t.Fatal("expected error for empty TrialConfig")
	}

	outDir := filepath.Join(t.TempDir(), "trial")
	_, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        "/nonexistent/spec.md",
		OutputDir:       outDir,
		SourceAerialDir: "/nonexistent/aerial",
	})
	if err == nil {
		t.Fatal("expected error for missing source aerial directory")
	}

	// Missing spec file after rules/skills copy succeeds.
	srcAerial := createFakeAerialSource(t)
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        "/nonexistent/spec.md",
		OutputDir:       filepath.Join(t.TempDir(), "trial-nospec"),
		SourceAerialDir: srcAerial,
	})
	if err == nil {
		t.Fatal("expected error for missing spec file")
	}

	// Treatment mode with missing system-design-resilience/SKILL.md fails hashing.
	noSkillMD := createFakeAerialSource(t)
	if rmErr := os.Remove(filepath.Join(noSkillMD, ".agents", "skills", "discord", "system-design-resilience", "SKILL.md")); rmErr != nil {
		t.Fatalf("remove SKILL.md: %v", rmErr)
	}
	specFile := filepath.Join(t.TempDir(), "req.md")
	if wErr := os.WriteFile(specFile, []byte("# Spec"), 0o644); wErr != nil {
		t.Fatalf("write spec: %v", wErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-noskillmd"),
		SourceAerialDir: noSkillMD,
	})
	if err == nil {
		t.Fatal("expected error for missing SKILL.md in treatment mode")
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
	subTarget := filepath.Join(t.TempDir(), "linked-refs")
	if mkErr := os.MkdirAll(subTarget, 0o755); mkErr != nil {
		t.Fatalf("mkdir subTarget: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(subTarget, "ref.md"), []byte("ref"), 0o644); wErr != nil {
		t.Fatalf("write ref.md: %v", wErr)
	}
	alphaDir := filepath.Join(withSubdir, ".agents", "skills", "discord", "alpha")
	if symErr := os.Symlink(subTarget, filepath.Join(alphaDir, "refs")); symErr != nil {
		t.Fatalf("symlink refs: %v", symErr)
	}
	paths, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-subdir"),
		SourceAerialDir: withSubdir,
	})
	if err != nil {
		t.Fatalf("PrepareSterileTree with symlinked subdir failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(paths.ShareDir, "aerial", ".agents", "skills", "discord", "alpha", "refs", "ref.md")); statErr != nil {
		t.Fatalf("expected copied symlinked subdir file: %v", statErr)
	}

	// Missing discord skills directory returns error.
	noSkills := createFakeAerialSource(t)
	if rmErr := os.RemoveAll(filepath.Join(noSkills, ".agents", "skills", "discord")); rmErr != nil {
		t.Fatalf("remove skills dir: %v", rmErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-noskills"),
		SourceAerialDir: noSkills,
	})
	if err == nil {
		t.Fatal("expected error for missing discord skills dir")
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
		t.Fatal("expected error for unwritable OutputDir")
	}

	// Engine rules path is a file (not a directory) -> os.ReadDir error.
	badEngineRules := createFakeAerialSource(t)
	if rmErr := os.RemoveAll(filepath.Join(badEngineRules, "rules", "discord", "claude")); rmErr != nil {
		t.Fatalf("remove claude rules: %v", rmErr)
	}
	if wErr := os.WriteFile(filepath.Join(badEngineRules, "rules", "discord", "claude"), []byte("not-a-dir"), 0o644); wErr != nil {
		t.Fatalf("write claude file: %v", wErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-badengine"),
		SourceAerialDir: badEngineRules,
	})
	if err == nil {
		t.Fatal("expected error when engine rules path is a file")
	}

	// Non-directory entry in discord skills is skipped.
	withFileSkill := createFakeAerialSource(t)
	if wErr := os.WriteFile(filepath.Join(withFileSkill, ".agents", "skills", "discord", "README.md"), []byte("hi"), 0o644); wErr != nil {
		t.Fatalf("write README: %v", wErr)
	}
	paths2, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-fileskill"),
		SourceAerialDir: withFileSkill,
	})
	if err != nil || !slices.Equal(paths2.SymlinkedSkills, []string{"alpha"}) {
		t.Fatalf("unexpected result with file in skills dir: paths=%+v err=%v", paths2, err)
	}

	// Passing a directory path to writeWorkspaceEnv fails.
	if wErr := writeWorkspaceEnv(t.TempDir(), StackEndpoints{}); wErr == nil {
		t.Fatal("expected error when .env target is a directory")
	}
}

func testPrepareSterileTreeRuleAndSkillErrors(t *testing.T, _, specFile string) {
	t.Helper()
	// Missing allowlisted rule returns error.
	missingRule := createFakeAerialSource(t)
	if rmErr := os.Remove(filepath.Join(missingRule, "rules", "common", "01-identity.md")); rmErr != nil {
		t.Fatalf("remove rule: %v", rmErr)
	}
	_, err := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-missingrule"),
		SourceAerialDir: missingRule,
	})
	if err == nil {
		t.Fatal("expected error for missing allowlisted rule")
	}

	// Directory in place of engine rule file is skipped cleanly.
	dirEngineRule := createFakeAerialSource(t)
	if mkErr := os.MkdirAll(filepath.Join(dirEngineRule, "rules", "discord", "claude", "dir-rule"), 0o755); mkErr != nil {
		t.Fatalf("mkdir dir-rule: %v", mkErr)
	}
	if _, dErr := PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-direnginerule"),
		SourceAerialDir: dirEngineRule,
	}); dErr != nil {
		t.Fatalf("PrepareSterileTree with dir engine rule failed: %v", dErr)
	}
	// Broken symlink inside skill dir fails copyDirRecursive.
	brokenSkill := createFakeAerialSource(t)
	if symErr := os.Symlink("/nonexistent/target/xyz", filepath.Join(brokenSkill, ".agents", "skills", "discord", "alpha", "broken")); symErr != nil {
		t.Fatalf("symlink broken: %v", symErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-broken-skill"),
		SourceAerialDir: brokenSkill,
	})
	if err == nil {
		t.Fatal("expected error for broken symlink in skill dir")
	}

	// Broken symlink in engine rules dir fails copyFile.
	brokenEngineRule := createFakeAerialSource(t)
	if symErr := os.Symlink("/nonexistent/rule.md", filepath.Join(brokenEngineRule, "rules", "discord", "claude", "02-broken.md")); symErr != nil {
		t.Fatalf("symlink broken rule: %v", symErr)
	}
	_, err = PrepareSterileTree(TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-broken-enginerule"),
		SourceAerialDir: brokenEngineRule,
	})
	if err == nil {
		t.Fatal("expected error for broken symlink in engine rules dir")
	}

	// Symlink to a regular file inside a skill dir is copied as a file.
	fileLinkSkill := createFakeAerialSource(t)
	targetFile := filepath.Join(t.TempDir(), "extra.md")
	if wErr := os.WriteFile(targetFile, []byte("extra"), 0o644); wErr != nil {
		t.Fatalf("write extra: %v", wErr)
	}
	if symErr := os.Symlink(targetFile, filepath.Join(fileLinkSkill, ".agents", "skills", "discord", "alpha", "extra.md")); symErr != nil {
		t.Fatalf("symlink extra: %v", symErr)
	}
	filePaths, fErr := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "trial-filelink"),
		SourceAerialDir: fileLinkSkill,
	})
	if fErr != nil {
		t.Fatalf("PrepareSterileTree with file symlink failed: %v", fErr)
	}
	copiedExtra, rErr := os.ReadFile(filepath.Join(filePaths.ShareDir, "aerial", ".agents", "skills", "discord", "alpha", "extra.md"))
	if rErr != nil || string(copiedExtra) != "extra" {
		t.Fatalf("copied extra.md = %q, err = %v", string(copiedExtra), rErr)
	}

	// OutputDir that is an existing file fails cleaning sterile-share.
	fileOut := filepath.Join(t.TempDir(), "not-a-dir")
	if wErr := os.WriteFile(fileOut, []byte("x"), 0o644); wErr != nil {
		t.Fatalf("write fileOut: %v", wErr)
	}
	if _, oErr := PrepareSterileTree(TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       fileOut,
		SourceAerialDir: fileLinkSkill,
	}); oErr == nil {
		t.Fatal("expected error when OutputDir is a regular file")
	}

	if cErr := copyFile(specFile, "/dev/null/sub/file", 0o644); cErr == nil {
		t.Fatal("expected copyFile error for impossible destination")
	}
	if dErr := copyDirRecursive(filepath.Join(t.TempDir(), "missing"), t.TempDir()); dErr == nil {
		t.Fatal("expected copyDirRecursive error for missing source")
	}
}
