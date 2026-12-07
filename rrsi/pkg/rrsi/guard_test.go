package rrsi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadForbiddenTokens(t *testing.T) {
	t.Parallel()

	_, err := LoadForbiddenTokens("", "", "")
	require.ErrorContains(t, err, "either --domains-dir or --forbidden-file is required")

	root := t.TempDir()
	pulseDir := filepath.Join(root, "domains", "system-design-resilience", "pulse")
	require.NoError(t, os.MkdirAll(pulseDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(pulseDir, "rrsi.json"), []byte(`{"critic_denylist":["pulse-chaos","BUILD_EVENTS"]}`), 0o644))

	tokFile := filepath.Join(t.TempDir(), "forbidden.txt")
	require.NoError(t, os.WriteFile(tokFile, []byte("# comment\n\nEXTRA_TOK\npulse-chaos\n"), 0o644))

	got, err := LoadForbiddenTokens(root, "system-design-resilience/pulse", tokFile)
	require.NoError(t, err)
	assert.Equal(t, []string{"pulse-chaos", "BUILD_EVENTS", "EXTRA_TOK"}, got)

	gotAll, err := LoadForbiddenTokens(root, "", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"pulse-chaos", "BUILD_EVENTS"}, gotAll)

	_, err = LoadForbiddenTokens(t.TempDir(), "", "")
	require.ErrorContains(t, err, "no rrsi.json manifests found")

	_, err = LoadForbiddenTokens("", "", filepath.Join(t.TempDir(), "missing.txt"))
	require.ErrorContains(t, err, "read forbidden tokens file")

	// Missing single domain manifest and malformed JSON manifest.
	_, err = LoadForbiddenTokens(root, "system-design-resilience/missing", "")
	require.ErrorContains(t, err, "read domain manifest")

	badDir := filepath.Join(root, "domains", "system-design-resilience", "bad")
	require.NoError(t, os.MkdirAll(badDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(badDir, "rrsi.json"), []byte(`{bad`), 0o644))
	_, err = LoadForbiddenTokens(root, "system-design-resilience/bad", "")
	require.ErrorContains(t, err, "parse domain manifest")

	// Empty critic_denylist and comment-only forbidden file both fail closed.
	emptyDir := filepath.Join(root, "domains", "system-design-resilience", "empty")
	require.NoError(t, os.MkdirAll(emptyDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(emptyDir, "rrsi.json"), []byte(`{"schema_version":1}`), 0o644))
	_, err = LoadForbiddenTokens(root, "system-design-resilience/empty", "")
	require.ErrorContains(t, err, "forbidden token denylist is empty")

	commentOnly := filepath.Join(t.TempDir(), "comments.txt")
	require.NoError(t, os.WriteFile(commentOnly, []byte("# only comments\n\n"), 0o644))
	_, err = LoadForbiddenTokens("", "", commentOnly)
	require.ErrorContains(t, err, "forbidden token denylist is empty")
}

func TestValidateSkillDiff_Rules(t *testing.T) {
	t.Parallel()

	// Invalid skill name.
	v := ValidateSkillDiff("", DiffGuardConfig{SkillName: "../bad"})
	require.Len(t, v, 1)
	assert.Equal(t, "invalid_skill_name", v[0].Rule)

	// Disallowed path, forbidden token, scenario ID leak, max added lines, malformed hunk.
	diff := "" +
		"diff --git a/services/eri/main.go b/services/eri/main.go\n" +
		"rename from .agents/skills/discord/demo/a.md\n" +
		"rename to .agents/skills/discord/demo/b.md\n" +
		"copy from .agents/skills/discord/demo/a.md\n" +
		"copy to .agents/skills/discord/demo/c.md\n" +
		"--- a/.agents/skills/discord/demo/SKILL.md\t2026-01-01\n" +
		"+++ b/.agents/skills/discord/demo/SKILL.md\t2026-01-01\n" +
		"@@ -1,2 +1,3 @@\n" +
		" context\n" +
		"-removed\n" +
		"+mentions pulse-chaos and F1\n" +
		"\\ No newline at end of file\n" +
		"+extra line\n"
	v = ValidateSkillDiff(diff, DiffGuardConfig{
		SkillName:       "demo",
		ForbiddenTokens: []string{"pulse-chaos"},
		MaxAddedLines:   1,
	})
	rules := make([]string, 0, len(v))
	for _, item := range v {
		rules = append(rules, item.Rule)
	}
	assert.Contains(t, rules, "disallowed_path")
	assert.Contains(t, rules, "forbidden_token")
	assert.Contains(t, rules, "scenario_id_leak")
	assert.Contains(t, rules, "max_added_lines")

	// Unexpected line mid-hunk and bad diff header.
	badHunk := "diff --git bad\n--- /dev/null\n+++ b/.agents/skills/discord/demo/SKILL.md\n@@ -0,0 +1,5 @@\n+only one\nnot-a-hunk-line\n"
	v = ValidateSkillDiff(badHunk, DiffGuardConfig{SkillName: "demo"})
	badRules := make([]string, 0, len(v))
	for _, item := range v {
		badRules = append(badRules, item.Rule)
	}
	assert.Equal(t, []string{"disallowed_path", "malformed_hunk"}, badRules)

	// Unclosed hunk at EOF (lines still owed).
	unclosedHunk := "--- /dev/null\n+++ b/.agents/skills/discord/demo/SKILL.md\n@@ -0,0 +1,5 @@\n+only one\n"
	v = ValidateSkillDiff(unclosedHunk, DiffGuardConfig{SkillName: "demo"})
	unclosedRules := make([]string, 0, len(v))
	for _, item := range v {
		unclosedRules = append(unclosedRules, item.Rule)
	}
	assert.Equal(t, []string{"malformed_hunk"}, unclosedRules)

	assert.False(t, isAllowedSkillPath("/abs/path", ".agents/skills/discord/demo/"))
	assert.False(t, isAllowedSkillPath(".agents/skills/discord/demo/../other", ".agents/skills/discord/demo/"))

	d2Diff := "" +
		"--- a/.agents/skills/discord/data-visualization/SKILL.md\n" +
		"+++ b/.agents/skills/discord/data-visualization/SKILL.md\n" +
		"@@ -1,1 +1,2 @@\n" +
		" context\n" +
		"+Use D2 for architecture diagrams.\n"
	assert.Empty(t, ValidateSkillDiff(d2Diff, DiffGuardConfig{SkillName: "data-visualization"}))

	mixedD2LeakDiff := "" +
		"--- a/.agents/skills/discord/data-visualization/SKILL.md\n" +
		"+++ b/.agents/skills/discord/data-visualization/SKILL.md\n" +
		"@@ -1,1 +1,2 @@\n" +
		" context\n" +
		"+Use D2 here, as scenario B3 expects.\n"
	mixedV := ValidateSkillDiff(mixedD2LeakDiff, DiffGuardConfig{SkillName: "data-visualization"})
	require.Len(t, mixedV, 1)
	assert.Equal(t, "scenario_id_leak", mixedV[0].Rule)
	assert.Contains(t, mixedV[0].Message, `"B3"`)

	otherD2Diff := "" +
		"--- a/.agents/skills/discord/demo/SKILL.md\n" +
		"+++ b/.agents/skills/discord/demo/SKILL.md\n" +
		"@@ -1,1 +1,2 @@\n" +
		" context\n" +
		"+Mentions D2 scenario.\n"
	otherV := ValidateSkillDiff(otherD2Diff, DiffGuardConfig{SkillName: "demo"})
	require.Len(t, otherV, 1)
	assert.Equal(t, "scenario_id_leak", otherV[0].Rule)
}
