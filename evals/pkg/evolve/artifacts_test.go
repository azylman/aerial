package evolve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRunGroup_ParsesTrialsAndPrecedence(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	// Trial 1: agy-treatment with both grade.json and chaos-report.json (grade.json wins), DESIGN.md, and transcript.jsonl.
	agyDir := filepath.Join(root, "agy-treatment")
	mustMkdirAll(t, agyDir)
	mustWriteFile(t, filepath.Join(agyDir, "trial-result.json"), `{
		"engine": "agy",
		"mode": "treatment",
		"model": "gemini-3",
		"duration_ms": 12000,
		"exit_code": 0,
		"skill_sha": "abc123",
		"skill_loaded": true,
		"usage": {"input_tokens": 1000, "output_tokens": 500, "thinking_tokens": 200, "cache_read_tokens": 400, "total_tokens": 2100}
	}`)
	mustWriteFile(t, filepath.Join(agyDir, "grade.json"), `{
		"spec": "spec-02",
		"passed": false,
		"passed_count": 8,
		"failed_count": 2,
		"duration_ms": 5000,
		"scenarios": [
			{"id": "D1", "name": "happy path", "passed": true, "duration_ms": 500},
			{"id": "D9", "name": "replay", "passed": true, "duration_ms": 700, "detail": "go test -race and always-replay passed"},
			{"id": "D4", "name": "crash", "passed": false, "duration_ms": 900, "detail": "timeout"},
			{"id": "D2", "name": "dup", "passed": false, "duration_ms": 400, "detail": "duplicate"}
		]
	}`)
	mustWriteFile(t, filepath.Join(agyDir, "chaos-report.json"), `{"spec":"legacy","passed_count":1,"failed_count":9}`)
	mustWriteFile(t, filepath.Join(agyDir, "DESIGN.md"), "  # Design Notes\nUses Restate.\n")
	mustWriteFile(t, filepath.Join(agyDir, "transcript.jsonl"), strings.Join([]string{
		`{"step":1,"msg":"starting"}`,
		`{"step":2,"error":"boom on D4"}`,
		`{"step":3,"msg":"finished"}`,
	}, "\n")+"\n")

	// Trial 2: claude-control with chaos-report.json fallback and skipped C9 replay.
	claudeDir := filepath.Join(root, "claude-control")
	mustMkdirAll(t, claudeDir)
	mustWriteFile(t, filepath.Join(claudeDir, "chaos-report.json"), `{
		"spec": "spec-01",
		"passed": true,
		"passed_count": 9,
		"failed_count": 0,
		"scenarios": [
			{"id": "C9", "name": "replay", "passed": true, "detail": "go test -race passed (replay endpoint not configured)"}
		]
	}`)

	// Ignored entries: hidden dir, dir without hyphen, regular file.
	mustMkdirAll(t, filepath.Join(root, ".hidden-dir"))
	mustMkdirAll(t, filepath.Join(root, "misc"))
	mustWriteFile(t, filepath.Join(root, "README.txt"), "ignore me")

	summary, err := LoadRunGroup(root, 0)
	if err != nil {
		t.Fatalf("LoadRunGroup unexpected error: %v", err)
	}
	if len(summary.Trials) != 2 {
		t.Fatalf("expected 2 trials, got %d", len(summary.Trials))
	}

	agy := summary.Trials[0]
	if agy.Engine != "agy" || agy.Mode != "treatment" || agy.GradeSource != "grade.json" {
		t.Fatalf("unexpected agy trial metadata: %+v", agy)
	}
	if !agy.Score.SkillLoaded || !agy.Score.ReplayPassed {
		t.Fatalf("expected skill_loaded=true and replay_passed=true, got %+v", agy.Score)
	}
	if agy.Score.PassedCount != 8 || agy.Score.FailedCount != 2 || agy.Score.TotalScenarios != 4 {
		t.Fatalf("unexpected agy counts: %+v", agy.Score)
	}
	if strings.Join(agy.Score.FailedScenarioIDs, ",") != "D2,D4" {
		t.Fatalf("expected sorted failed scenarios D2,D4, got %v", agy.Score.FailedScenarioIDs)
	}
	if agy.DesignDoc != "# Design Notes\nUses Restate." {
		t.Fatalf("unexpected design doc: %q", agy.DesignDoc)
	}
	if !strings.Contains(agy.TranscriptExcerpt, `"error":"boom on D4"`) {
		t.Fatalf("expected error line in transcript excerpt, got %q", agy.TranscriptExcerpt)
	}

	claude := summary.Trials[1]
	if claude.Engine != "claude" || claude.Mode != "control" || claude.GradeSource != "chaos-report.json" {
		t.Fatalf("unexpected claude trial metadata: %+v", claude)
	}
	if claude.Score.ReplayPassed {
		t.Fatalf("expected replay_passed=false when C9 detail indicates skip")
	}
	if _, ok := summary.EngineScores["agy"]; !ok {
		t.Fatalf("expected treatment trial agy in EngineScores")
	}
	if _, ok := summary.EngineScores["claude"]; ok {
		t.Fatalf("expected control-only trial claude excluded from EngineScores")
	}
}

func TestLoadRunGroup_MixedArmsAndDuplicateArmError(t *testing.T) {
	t.Parallel()

	// Mixed arms: both control and treatment present in Trials, only treatment in EngineScores.
	mixed := t.TempDir()
	mustMkdirAll(t, filepath.Join(mixed, "agy-control"))
	mustWriteFile(t, filepath.Join(mixed, "agy-control", "grade.json"), `{"passed_count":3,"failed_count":7}`)
	mustMkdirAll(t, filepath.Join(mixed, "agy-treatment"))
	mustWriteFile(t, filepath.Join(mixed, "agy-treatment", "grade.json"), `{"passed_count":9,"failed_count":1}`)

	summary, err := LoadRunGroup(mixed, 1024)
	if err != nil {
		t.Fatalf("LoadRunGroup mixed arms: %v", err)
	}
	if len(summary.Trials) != 2 {
		t.Fatalf("expected 2 trials, got %d", len(summary.Trials))
	}
	if summary.EngineScores["agy"].PassedCount != 9 {
		t.Fatalf("expected treatment PassedCount=9 in EngineScores, got %d", summary.EngineScores["agy"].PassedCount)
	}

	// Duplicate engine-mode arm (via trial-result.json overriding dir name) returns error.
	dupDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(dupDir, "agy-treatment"))
	mustWriteFile(t, filepath.Join(dupDir, "agy-treatment", "trial-result.json"), `{"engine":"agy","mode":"treatment"}`)
	mustMkdirAll(t, filepath.Join(dupDir, "other-treatment"))
	mustWriteFile(t, filepath.Join(dupDir, "other-treatment", "trial-result.json"), `{"engine":"agy","mode":"treatment"}`)

	if _, err := LoadRunGroup(dupDir, 1024); err == nil {
		t.Fatalf("expected error on duplicate engine-mode arm")
	}
}

func TestLoadRunGroup_OversizedTranscriptLineAndRecentErrorsWithTail(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "codex-treatment")
	mustMkdirAll(t, dir)
	// First line > 4 MiB (exceeds bufio.Scanner limit) plus recent error and tail.
	hugeLine := `{"step":1,"blob":"` + strings.Repeat("a", 5*1024*1024) + `"}`
	mustWriteFile(t, filepath.Join(dir, "transcript.jsonl"), strings.Join([]string{
		hugeLine,
		`{"step":2,"error":"recent-err"}`,
		`{"step":3,"msg":"tail-ok"}`,
	}, "\n"))

	summary, err := LoadRunGroup(root, 100)
	if err != nil {
		t.Fatalf("LoadRunGroup should not fail on >4MiB transcript line: %v", err)
	}
	excerpt := summary.Trials[0].TranscriptExcerpt
	if len(excerpt) > 100 {
		t.Fatalf("excerpt exceeded maxBytes=100: len=%d", len(excerpt))
	}
	if !strings.Contains(excerpt, "recent-err") || !strings.Contains(excerpt, "tail-ok") {
		t.Fatalf("expected both recent error and tail in excerpt, got %q", excerpt)
	}
}

func TestLoadRunGroup_TranscriptBoundsAndEmptyGrade(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "codex-treatment")
	mustMkdirAll(t, dir)
	mustWriteFile(t, filepath.Join(dir, "transcript.jsonl"), strings.Join([]string{
		`{"step":1,"msg":"line one"}`,
		`{"step":2,"msg":"failed here"}`,
		`{"step":3,"msg":"line three"}`,
		`{"step":4,"msg":"very-long-final-line-tail"}`,
	}, "\n"))

	summary, err := LoadRunGroup(root, 75)
	if err != nil {
		t.Fatalf("LoadRunGroup error: %v", err)
	}
	if len(summary.Trials) != 1 {
		t.Fatalf("expected 1 trial, got %d", len(summary.Trials))
	}
	excerpt := summary.Trials[0].TranscriptExcerpt
	if len(excerpt) > 75 {
		t.Fatalf("excerpt exceeded maxBytes=75: len=%d (%q)", len(excerpt), excerpt)
	}
	if !strings.Contains(excerpt, "failed here") || !strings.Contains(excerpt, "very-long-final-line-tail") {
		t.Fatalf("expected both error line and newest tail line in bounded excerpt, got %q", excerpt)
	}
}

func TestLoadRunGroup_TruncatesSingleOversizedTranscriptLine(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "muse-treatment")
	mustMkdirAll(t, dir)
	mustWriteFile(t, filepath.Join(dir, "transcript.jsonl"), strings.Repeat("x", 100))

	summary, err := LoadRunGroup(root, 20)
	if err != nil {
		t.Fatalf("LoadRunGroup error: %v", err)
	}
	if got := len(summary.Trials[0].TranscriptExcerpt); got != 20 {
		t.Fatalf("expected truncated excerpt len 20, got %d", got)
	}
}

func TestLoadRunGroup_Errors(t *testing.T) {
	t.Parallel()

	badResultDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(badResultDir, "agy-treatment"))
	mustWriteFile(t, filepath.Join(badResultDir, "agy-treatment", "trial-result.json"), "{bad json")

	badGradeDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(badGradeDir, "agy-treatment"))
	mustWriteFile(t, filepath.Join(badGradeDir, "agy-treatment", "grade.json"), "{bad json")

	unreadableResultDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(unreadableResultDir, "agy-treatment", "trial-result.json"))

	unreadableGradeDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(unreadableGradeDir, "agy-treatment", "grade.json"))

	unreadableDesignDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(unreadableDesignDir, "agy-treatment", "DESIGN.md"))

	unreadableTranscriptDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(unreadableTranscriptDir, "agy-treatment", "transcript.jsonl"))

	tests := []struct {
		name string
		dir  string
	}{
		{name: "empty_dir", dir: ""},
		{name: "missing_dir", dir: filepath.Join(t.TempDir(), "does-not-exist")},
		{name: "malformed_trial_result", dir: badResultDir},
		{name: "malformed_grade", dir: badGradeDir},
		{name: "unreadable_trial_result", dir: unreadableResultDir},
		{name: "unreadable_grade", dir: unreadableGradeDir},
		{name: "unreadable_design", dir: unreadableDesignDir},
		{name: "unreadable_transcript", dir: unreadableTranscriptDir},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := LoadRunGroup(tc.dir, 1024); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestBuildEngineScore_NoScenariosFallbackTotal(t *testing.T) {
	t.Parallel()

	score := buildEngineScore("agy", TrialResult{SkillLoaded: true}, &GradeReport{
		PassedCount: 7,
		FailedCount: 3,
	})
	if score.TotalScenarios != 10 {
		t.Fatalf("expected TotalScenarios=10, got %d", score.TotalScenarios)
	}
}

func TestBuildEngineScore_ReplayPassed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		id     string
		passed bool
		detail string
		want   bool
	}{
		{
			name:   "c9_always_replay_passed",
			id:     "C9",
			passed: true,
			detail: "go test -race and always-replay passed",
			want:   true,
		},
		{
			name:   "d9_always_replay_passed",
			id:     "D9",
			passed: true,
			detail: "go test -race and always-replay passed",
			want:   true,
		},
		{
			name:   "c9_replay_endpoint_not_configured",
			id:     "C9",
			passed: true,
			detail: "go test -race passed (replay endpoint not configured)",
			want:   false,
		},
		{
			name:   "c9_no_restate_deployment_registered",
			id:     "C9",
			passed: true,
			detail: "go test -race passed (no Restate deployment registered)",
			want:   false,
		},
		{
			name:   "d9_replay_skipped_endpoint_not_configured",
			id:     "D9",
			passed: true,
			detail: "go test -race passed (replay skipped: endpoint not configured)",
			want:   false,
		},
		{
			name:   "d9_replay_skipped_no_deployment",
			id:     "D9",
			passed: true,
			detail: "go test -race passed (replay skipped: no Restate deployment registered)",
			want:   false,
		},
		{
			name:   "d9_failed_despite_replay_text",
			id:     "D9",
			passed: false,
			detail: "always-replay passed, but go test -race was skipped: WorkspaceDir not configured",
			want:   false,
		},
		{
			name:   "r10_replay_passed",
			id:     "R10",
			passed: true,
			detail: "go test -race and always-replay passed",
			want:   true,
		},
		{
			name:   "f11_replay_passed",
			id:     "F11",
			passed: true,
			detail: "go test -race and always-replay passed",
			want:   true,
		},
		{
			name:   "r10_replay_skipped",
			id:     "R10",
			passed: true,
			detail: "go test -race passed (replay skipped: endpoint not configured)",
			want:   false,
		},
		{
			name:   "q9_replay_passed",
			id:     "Q9",
			passed: true,
			detail: "go test -race and always-replay passed",
			want:   true,
		},
		{
			name:   "q9_replay_skipped",
			id:     "Q9",
			passed: true,
			detail: "go test -race passed (replay skipped: endpoint not configured)",
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			score := buildEngineScore("agy", TrialResult{}, &GradeReport{
				Scenarios: []ScenarioResult{{
					ID:     tc.id,
					Passed: tc.passed,
					Detail: tc.detail,
				}},
			})
			if score.ReplayPassed != tc.want {
				t.Fatalf("ReplayPassed=%v, want %v (id=%s passed=%v detail=%q)",
					score.ReplayPassed, tc.want, tc.id, tc.passed, tc.detail)
			}
		})
	}
}

func TestLoadRunGroup_OversizedFinalLinePreservesRecentErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "agy-treatment")
	mustMkdirAll(t, dir)

	oversizedFinal := `{"step":3,"result":"` + strings.Repeat("z", 200) + `"}`
	mustWriteFile(t, filepath.Join(dir, "transcript.jsonl"), strings.Join([]string{
		`{"step":1,"msg":"init"}`,
		`{"step":2,"error":"boom-err"}`,
		oversizedFinal,
	}, "\n"))

	summary, err := LoadRunGroup(root, 100)
	if err != nil {
		t.Fatalf("LoadRunGroup error: %v", err)
	}
	excerpt := summary.Trials[0].TranscriptExcerpt
	if len(excerpt) > 100 {
		t.Fatalf("excerpt exceeded maxBytes=100: len=%d (%q)", len(excerpt), excerpt)
	}
	errIdx := strings.Index(excerpt, `"error":"boom-err"`)
	tailIdx := strings.Index(excerpt, `{"step":3,"result":"`)
	if errIdx < 0 || tailIdx < 0 {
		t.Fatalf("expected both error line and truncated final line in excerpt, got %q", excerpt)
	}
	if errIdx >= tailIdx {
		t.Fatalf("expected transcript order (error before final line), got %q", excerpt)
	}
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLoadRunGroupByPrefix(t *testing.T) {
	t.Parallel()

	t.Run("aggregates_matching_prefix_and_ignores_unrelated", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()

		// Matching prefix dirs.
		agyTrial := filepath.Join(root, "base-agy", "agy-treatment")
		mustMkdirAll(t, agyTrial)
		mustWriteFile(t, filepath.Join(agyTrial, "trial-result.json"), `{"engine":"agy","mode":"treatment","skill_loaded":true}`)
		mustWriteFile(t, filepath.Join(agyTrial, "grade.json"), `{"passed_count":9,"failed_count":1,"scenarios":[{"id":"R10","passed":true,"detail":"always-replay passed"}]}`)

		claudeTrial := filepath.Join(root, "base-claude", "claude-treatment")
		mustMkdirAll(t, claudeTrial)
		mustWriteFile(t, filepath.Join(claudeTrial, "trial-result.json"), `{"engine":"claude","mode":"treatment","skill_loaded":true}`)
		mustWriteFile(t, filepath.Join(claudeTrial, "grade.json"), `{"passed_count":8,"failed_count":2}`)

		// Ignored entries: hidden dir with prefix, non-matching prefix, file with prefix, non-hyphen dir inside matching dir.
		mustMkdirAll(t, filepath.Join(root, ".base-hidden", "codex-treatment"))
		mustMkdirAll(t, filepath.Join(root, "other-codex", "codex-treatment"))
		mustWriteFile(t, filepath.Join(root, "base-file"), "ignore")
		mustMkdirAll(t, filepath.Join(root, "base-agy", "misc"))

		summary, err := LoadRunGroupByPrefix(root, "base", 0)
		if err != nil {
			t.Fatalf("LoadRunGroupByPrefix unexpected error: %v", err)
		}
		if len(summary.Trials) != 2 {
			t.Fatalf("expected 2 trials, got %d", len(summary.Trials))
		}
		if summary.EngineScores["agy"].PassedCount != 9 || !summary.EngineScores["agy"].ReplayPassed {
			t.Fatalf("unexpected agy score: %+v", summary.EngineScores["agy"])
		}
		if summary.EngineScores["claude"].PassedCount != 8 {
			t.Fatalf("unexpected claude score: %+v", summary.EngineScores["claude"])
		}
	})

	t.Run("duplicate_arm_across_prefix_dirs_errors", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		mustMkdirAll(t, filepath.Join(root, "base-1", "agy-treatment"))
		mustMkdirAll(t, filepath.Join(root, "base-2", "agy-treatment"))

		if _, err := LoadRunGroupByPrefix(root, "base", 0); err == nil {
			t.Fatal("expected duplicate arm error")
		}
	})

	t.Run("validation_errors", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		tests := []struct {
			name      string
			rootDir   string
			runPrefix string
		}{
			{name: "empty_root_dir", rootDir: "  ", runPrefix: "base"},
			{name: "empty_prefix", rootDir: root, runPrefix: "  "},
			{name: "missing_root_dir", rootDir: filepath.Join(root, "missing"), runPrefix: "base"},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				if _, err := LoadRunGroupByPrefix(tc.rootDir, tc.runPrefix, 0); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}

func TestLoadRunGroup_SymlinksAndNestedRunDirs(t *testing.T) {
	t.Parallel()

	t.Run("symlinked_direct_trial_dirs", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		external := filepath.Join(tmp, "external")
		baseline := filepath.Join(tmp, "baseline")
		mustMkdirAll(t, baseline)

		agyTarget := filepath.Join(external, "agy-treatment")
		mustMkdirAll(t, agyTarget)
		mustWriteFile(t, filepath.Join(agyTarget, "trial-result.json"), `{"engine":"agy","mode":"treatment","skill_loaded":true}`)
		mustWriteFile(t, filepath.Join(agyTarget, "grade.json"), `{"passed_count":9,"failed_count":1}`)

		fileTarget := filepath.Join(external, "notes.txt")
		mustWriteFile(t, fileTarget, "not a dir")

		if err := os.Symlink(agyTarget, filepath.Join(baseline, "agy-treatment")); err != nil {
			t.Fatalf("symlink dir: %v", err)
		}
		if err := os.Symlink(fileTarget, filepath.Join(baseline, "claude-treatment")); err != nil {
			t.Fatalf("symlink file: %v", err)
		}
		if err := os.Symlink(filepath.Join(external, "missing"), filepath.Join(baseline, "codex-treatment")); err != nil {
			t.Fatalf("dangling symlink: %v", err)
		}

		summary, err := LoadRunGroup(baseline, 0)
		if err != nil {
			t.Fatalf("LoadRunGroup: %v", err)
		}
		if len(summary.Trials) != 1 {
			t.Fatalf("expected 1 trial from symlinked dir, got %d", len(summary.Trials))
		}
		if summary.Trials[0].Engine != "agy" || summary.EngineScores["agy"].PassedCount != 9 {
			t.Fatalf("unexpected trial summary: %+v", summary.Trials[0])
		}
	})

	t.Run("symlinked_nested_run_dirs", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		external := filepath.Join(tmp, "external")
		baseline := filepath.Join(tmp, "baseline")
		mustMkdirAll(t, baseline)

		ctrlRun := filepath.Join(external, "anvil-ctrl-agy")
		mustMkdirAll(t, filepath.Join(ctrlRun, "agy-control"))
		mustWriteFile(t, filepath.Join(ctrlRun, "agy-control", "trial-result.json"), `{"engine":"agy","mode":"control"}`)
		mustWriteFile(t, filepath.Join(ctrlRun, "agy-control", "grade.json"), `{"passed_count":5,"failed_count":5}`)

		treatRun := filepath.Join(external, "anvil-treat-agy")
		mustMkdirAll(t, filepath.Join(treatRun, "agy-treatment"))
		mustWriteFile(t, filepath.Join(treatRun, "agy-treatment", "trial-result.json"), `{"engine":"agy","mode":"treatment","skill_loaded":true}`)
		mustWriteFile(t, filepath.Join(treatRun, "agy-treatment", "grade.json"), `{"passed_count":8,"failed_count":2}`)

		if err := os.Symlink(ctrlRun, filepath.Join(baseline, "anvil-ctrl-agy")); err != nil {
			t.Fatalf("symlink ctrl run: %v", err)
		}
		if err := os.Symlink(treatRun, filepath.Join(baseline, "anvil-treat-agy")); err != nil {
			t.Fatalf("symlink treat run: %v", err)
		}

		summary, err := LoadRunGroup(baseline, 0)
		if err != nil {
			t.Fatalf("LoadRunGroup: %v", err)
		}
		if len(summary.Trials) != 2 {
			t.Fatalf("expected 2 trials from nested symlinked runs, got %d", len(summary.Trials))
		}
		if summary.Trials[0].Engine != "agy" || summary.Trials[0].Mode != "control" || summary.Trials[0].Score.PassedCount != 5 {
			t.Fatalf("unexpected control trial: %+v", summary.Trials[0])
		}
		if summary.Trials[1].Engine != "agy" || summary.Trials[1].Mode != "treatment" || summary.EngineScores["agy"].PassedCount != 8 {
			t.Fatalf("unexpected treatment trial: %+v", summary.Trials[1])
		}
	})
}

func TestLoadBaselineSummary_EmptyDirFailsFast(t *testing.T) {
	t.Parallel()

	emptyDir := t.TempDir()
	mustMkdirAll(t, filepath.Join(emptyDir, "misc"))
	mustMkdirAll(t, filepath.Join(emptyDir, "anvil-ctrl-agy"))

	tests := []struct {
		name string
		cfg  RoundConfig
	}{
		{
			name: "empty_baseline_dir",
			cfg:  RoundConfig{BaselineDir: emptyDir},
		},
		{
			name: "empty_baseline_prefix",
			cfg:  RoundConfig{BaselineDir: emptyDir, BaselinePrefix: "anvil"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := loadBaselineSummary(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), "no trials found") {
				t.Fatalf("expected no trials found error, got %v", err)
			}
		})
	}
}

func TestLoadRunGroup_DoesNotDescendIntoTrialSubdirs(t *testing.T) {
	t.Parallel()

	trialRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(trialRoot, "grade.json"), `{"passed_count":9,"failed_count":1}`)
	mustMkdirAll(t, filepath.Join(trialRoot, "workspace", "foo-control"))
	mustWriteFile(t, filepath.Join(trialRoot, "workspace", "foo-control", "grade.json"), `{"passed_count":1,"failed_count":9}`)
	mustMkdirAll(t, filepath.Join(trialRoot, "share", "foo-treatment"))

	summary, err := LoadRunGroup(trialRoot, 0)
	if err != nil {
		t.Fatalf("LoadRunGroup: %v", err)
	}
	if len(summary.Trials) != 0 {
		t.Fatalf("expected 0 nested trials when root itself has trial artifacts, got %d", len(summary.Trials))
	}
}
