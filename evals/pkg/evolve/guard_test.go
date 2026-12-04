package evolve

import (
	"testing"
)

func TestValidateSkillDiff(t *testing.T) {
	t.Parallel()

	validDiff := `diff --git a/.agents/skills/discord/system-design-resilience/SKILL.md b/.agents/skills/discord/system-design-resilience/SKILL.md
--- a/.agents/skills/discord/system-design-resilience/SKILL.md
+++ b/.agents/skills/discord/system-design-resilience/SKILL.md
@@ -1,1 +1,3 @@
 # Resilience
+Always pass deterministic idempotency keys on side-effecting calls.
+Classify transient errors separately from terminal validation errors.
`

	tests := []struct {
		name      string
		diff      string
		cfg       DiffGuardConfig
		wantRules []string
	}{
		{
			name: "valid_skill_diff",
			diff: validDiff,
			cfg:  DiffGuardConfig{SkillName: "system-design-resilience", MaxAddedLines: 5},
		},
		{
			name: "empty_diff",
			diff: "",
			cfg:  DiffGuardConfig{SkillName: "system-design-resilience"},
		},
		{
			name:      "invalid_skill_name",
			diff:      validDiff,
			cfg:       DiffGuardConfig{SkillName: "../evil"},
			wantRules: []string{"invalid_skill_name"},
		},
		{
			name:      "empty_skill_name",
			diff:      validDiff,
			cfg:       DiffGuardConfig{SkillName: "  "},
			wantRules: []string{"invalid_skill_name"},
		},
		{
			name:      "absolute_path_rejected",
			diff:      "--- /dev/null\n+++ /etc/passwd\n+root\n",
			cfg:       DiffGuardConfig{SkillName: "system-design-resilience"},
			wantRules: []string{"disallowed_path"},
		},
		{
			name: "disallowed_path_outside_skill",
			diff: "--- a/services/eri/main.go\n+++ b/services/eri/main.go\n+func foo() {}\n",
			cfg:  DiffGuardConfig{SkillName: "system-design-resilience"},
			wantRules: []string{
				"disallowed_path",
				"disallowed_path",
			},
		},
		{
			name:      "path_traversal_rejected",
			diff:      "--- /dev/null\n+++ b/.agents/skills/discord/system-design-resilience/../../other/SKILL.md\n+hello\n",
			cfg:       DiffGuardConfig{SkillName: "system-design-resilience"},
			wantRules: []string{"disallowed_path"},
		},
		{
			name: "forbidden_default_token_and_scenario_id",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle forge-chaos retries for D9.\n",
			cfg:  DiffGuardConfig{SkillName: "system-design-resilience"},
			wantRules: []string{
				"forbidden_token",
				"scenario_id_leak",
			},
		},
		{
			name: "forbidden_relay_tokens_and_q_scenario_id",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Test relay-chaos on spec-03-queue-coordinator with QUEUE_EVENTS for Q7.\n",
			cfg:  DiffGuardConfig{SkillName: "system-design-resilience"},
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
				"scenario_id_leak",
			},
		},
		{
			name:      "custom_forbidden_token_preserves_defaults",
			diff:      "--- a/.agents/skills/discord/my-skill/SKILL.md\n+++ b/.agents/skills/discord/my-skill/SKILL.md\n+Use SecretBenchmarkToken and forge-chaos here.\n",
			cfg:       DiffGuardConfig{SkillName: "my-skill", ForbiddenTokens: []string{"secretbenchmarktoken", "forge-chaos", ""}},
			wantRules: []string{"forbidden_token", "forbidden_token"},
		},
		{
			name:      "max_added_lines_exceeded",
			diff:      validDiff,
			cfg:       DiffGuardConfig{SkillName: "system-design-resilience", MaxAddedLines: 1},
			wantRules: []string{"max_added_lines"},
		},
		{
			name: "dev_null_new_file_allowed",
			diff: "--- /dev/null\n+++ b/.agents/skills/discord/my-skill/references/guide.md\t2026-05-01\n+Clean guidance.\n",
			cfg:  DiffGuardConfig{SkillName: "my-skill"},
		},
		{
			name: "hunk_added_triple_plus_and_deleted_triple_minus",
			diff: "diff --git a/.agents/skills/discord/my-skill/SKILL.md b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"--- a/.agents/skills/discord/my-skill/SKILL.md\n" +
				"+++ b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"@@ -1,2 +1,2 @@\n" +
				"--- -- deleted sql comment\n" +
				"+++ .agents/skills/discord/my-skill/ forge-chaos D9\n" +
				" context\n",
			cfg:       DiffGuardConfig{SkillName: "my-skill"},
			wantRules: []string{"forbidden_token", "scenario_id_leak"},
		},
		{
			name: "out_of_scope_pure_rename",
			diff: "diff --git a/services/eri/main.go b/services/eri/other.go\n" +
				"similarity index 100%\n" +
				"rename from services/eri/main.go\n" +
				"rename to services/eri/other.go\n",
			cfg:       DiffGuardConfig{SkillName: "my-skill"},
			wantRules: []string{"disallowed_path", "disallowed_path", "disallowed_path", "disallowed_path"},
		},
		{
			name: "out_of_scope_mode_and_binary_change",
			diff: "diff --git a/scripts/verify.sh b/scripts/verify.sh\n" +
				"old mode 100644\n" +
				"new mode 100755\n" +
				"Binary files a/scripts/verify.sh and b/scripts/verify.sh differ\n",
			cfg:       DiffGuardConfig{SkillName: "my-skill"},
			wantRules: []string{"disallowed_path", "disallowed_path"},
		},
		{
			name: "in_scope_pure_rename_allowed",
			diff: "diff --git a/.agents/skills/discord/my-skill/old.md b/.agents/skills/discord/my-skill/new.md\n" +
				"similarity index 100%\n" +
				"rename from .agents/skills/discord/my-skill/old.md\n" +
				"rename to .agents/skills/discord/my-skill/new.md\n",
			cfg: DiffGuardConfig{SkillName: "my-skill"},
		},
		{
			name:      "unparseable_diff_git_header_fails_closed",
			diff:      "diff --git malformed\n",
			cfg:       DiffGuardConfig{SkillName: "my-skill"},
			wantRules: []string{"disallowed_path"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertDiffViolationRules(t, ValidateSkillDiff(tc.diff, tc.cfg), tc.wantRules)
		})
	}
}

func TestValidateSkillDiff_MalformedAndBlankContextHunks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		diff      string
		wantRules []string
	}{
		{
			name: "blank_context_line_in_hunk_followed_by_triple_plus_addition",
			diff: "diff --git a/.agents/skills/discord/my-skill/SKILL.md b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"--- a/.agents/skills/discord/my-skill/SKILL.md\n" +
				"+++ b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"@@ -1,2 +1,3 @@\n" +
				" # Header\n" +
				"\n" +
				"+++ .agents/skills/discord/my-skill/ forge-chaos D9\n",
			wantRules: []string{"forbidden_token", "scenario_id_leak"},
		},
		{
			name: "over_declared_hunk_followed_by_out_of_scope_diff_git",
			diff: "diff --git a/.agents/skills/discord/my-skill/SKILL.md b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"--- a/.agents/skills/discord/my-skill/SKILL.md\n" +
				"+++ b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"@@ -1,3 +1,3 @@\n" +
				" # Header\n" +
				"diff --git a/scripts/verify.sh b/scripts/verify.sh\n" +
				"old mode 100644\n" +
				"new mode 100755\n",
			wantRules: []string{"malformed_hunk", "disallowed_path", "disallowed_path"},
		},
		{
			name: "unfinished_hunk_at_eof_fails_closed",
			diff: "diff --git a/.agents/skills/discord/my-skill/SKILL.md b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"--- a/.agents/skills/discord/my-skill/SKILL.md\n" +
				"+++ b/.agents/skills/discord/my-skill/SKILL.md\n" +
				"@@ -1,2 +1,2 @@\n" +
				" # Header\n",
			wantRules: []string{"malformed_hunk"},
		},
	}

	cfg := DiffGuardConfig{SkillName: "my-skill"}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertDiffViolationRules(t, ValidateSkillDiff(tc.diff, cfg), tc.wantRules)
		})
	}
}

func assertDiffViolationRules(t *testing.T, got []DiffViolation, wantRules []string) {
	t.Helper()
	if len(got) != len(wantRules) {
		t.Fatalf("got %d violations (%+v), want %d (%v)", len(got), got, len(wantRules), wantRules)
	}
	for i, wantRule := range wantRules {
		if got[i].Rule != wantRule {
			t.Fatalf("violation[%d] rule=%q, want %q (%+v)", i, got[i].Rule, wantRule, got[i])
		}
	}
}

func TestValidateSkillDiff_CrucibleTokensAndScenarioIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		diff      string
		wantRules []string
	}{
		{
			name:      "crucible_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Guard R1 transitions.\n+Guard R10 replay.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "crucible_and_spec_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+spec-01-scheduler spec-02-dag-orchestrator spec-04-release-train RELEASE_EVENTS ReleaseTrain\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
		{
			name:      "dockyard_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle B1 outbox.\n+Handle B10 drain.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "dockyard_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+dockyard-chaos spec-05-brownfield ORDER_EVENTS\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
		{
			name:      "ledgerline_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle F1 subscriptions.\n+Handle F10 payouts.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "ledgerline_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+ledgerline-chaos spec-06-feature-extension LEDGER_EVENTS\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
		{
			name:      "anvil_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle G1 healthz.\n+Handle G10 shutdown.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "anvil_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+anvil-grader spec-07-go-service check_runs\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
		{
			name:      "beacon_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle P1 coalescing.\n+Handle P10 sink.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "beacon_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+beacon-chaos spec-08-coalesced-projections CARD_WAKEUPS status_cards\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
		{
			name:      "sieve_scenario_ids_rejected",
			diff:      "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+Handle W1 ingestion.\n+Handle W10 shutdown.\n",
			wantRules: []string{"scenario_id_leak", "scenario_id_leak"},
		},
		{
			name: "sieve_forbidden_tokens",
			diff: "--- a/.agents/skills/discord/system-design-resilience/SKILL.md\n+++ b/.agents/skills/discord/system-design-resilience/SKILL.md\n+sieve-chaos spec-09-work-queue SIEVE_JOBS\n",
			wantRules: []string{
				"forbidden_token",
				"forbidden_token",
				"forbidden_token",
			},
		},
	}

	cfg := DiffGuardConfig{SkillName: "system-design-resilience"}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertDiffViolationRules(t, ValidateSkillDiff(tc.diff, cfg), tc.wantRules)
		})
	}
}
