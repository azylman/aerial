package rrsi

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGitCall struct {
	dir  string
	env  []string
	args []string
}

type fakeGitRunner struct {
	calls     []fakeGitCall
	statusOut string
	diffOut   string
	failOn    string
}

func (f *fakeGitRunner) Run(_ context.Context, dir string, env []string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, fakeGitCall{dir: dir, env: slices.Clone(env), args: slices.Clone(args)})
	cmd := gitSubcommand(args)
	if f.failOn != "" && cmd == f.failOn {
		return nil, errors.New("simulated git failure on " + cmd)
	}
	switch cmd {
	case "status":
		return []byte(f.statusOut), nil
	case "diff":
		return []byte(f.diffOut), nil
	default:
		return nil, nil
	}
}

func gitSubcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return ""
}

type fakeAgentRunner struct {
	calledDir  string
	calledBin  string
	calledArgs []string
	calledIn   string
	metaJSON   string
	writeMeta  bool
	err        error
}

func (f *fakeAgentRunner) Run(_ context.Context, dir, bin string, args []string, stdin []byte) ([]byte, error) {
	f.calledDir = dir
	f.calledBin = bin
	f.calledArgs = slices.Clone(args)
	f.calledIn = string(stdin)
	if f.err != nil {
		return nil, f.err
	}
	if f.writeMeta {
		if err := os.WriteFile(filepath.Join(dir, proposalMetaFile), []byte(f.metaJSON), 0o600); err != nil {
			return nil, err
		}
	}
	return []byte("ok"), nil
}

func TestBuildProposalPrompt(t *testing.T) {
	t.Parallel()

	input := ProposalInput{
		SkillName: "resilience",
		Domain:    "demo/demo",
		Engines:   []string{"claude", "agy"},
		BaselineSummary: RunGroupSummary{
			Trials: []TrialSummary{
				{
					Engine: "claude",
					Mode:   "treatment",
					Score: EngineScore{
						Engine:            "claude",
						PassedCount:       8,
						FailedCount:       1,
						TotalScenarios:    9,
						SkillLoaded:       true,
						ReplayPassed:      true,
						FailedScenarioIDs: []string{"C4"},
					},
					Grade: &GradeReport{
						Scenarios: []ScenarioResult{
							{ID: "C4", Name: "idempotency", Passed: false, Detail: "duplicate side effect on retry"},
						},
					},
					DesignDoc:         "Architecture uses Restate virtual objects.",
					TranscriptExcerpt: `{"event":"error","msg":"retry failed"}`,
				},
			},
		},
		Frontier: ParetoResult{FrontierIDs: []string{"cand-100"}},
		Ledger: []CandidateRecord{
			{ID: "cand-100", Hypothesis: "clarify idempotency keys", Accepted: true},
			{ID: "cand-101", Hypothesis: "bad leak", Accepted: false, RejectionReason: "forbidden_token"},
		},
	}

	prompt := BuildProposalPrompt(input, proposalMetaFile)
	for _, want := range []string{
		".agents/skills/discord/resilience/",
		proposalMetaFile,
		"NEVER mention evaluation spec names",
		"Engine `claude` (treatment): 8/9 passed",
		"duplicate side effect on retry",
		"Architecture uses Restate virtual objects.",
		"Frontier candidate IDs: cand-100",
		"cand-100 (accepted): clarify idempotency keys",
		"cand-101 (rejected: forbidden_token): bad leak",
	} {
		if !strings.Contains(prompt, want) {
			assert.Failf(t, "test failed", "prompt missing %q:\n%s", want, prompt)
		}
	}

	emptyPrompt := BuildProposalPrompt(ProposalInput{SkillName: "resilience"}, proposalMetaFile)
	if !strings.Contains(emptyPrompt, "No baseline trials provided.") {
		assert.Failf(t, "test failed", "expected empty baseline note in prompt: %s", emptyPrompt)
	}
	if strings.Contains(emptyPrompt, "## Active Parent Candidate") {
		assert.Failf(t, "test failed", "unexpected active parent section when no parent is present: %s", emptyPrompt)
	}
}

func TestBuildProposalPrompt_WithActiveParentAndLedgerScores(t *testing.T) {
	t.Parallel()

	input := ProposalInput{
		SkillName: "resilience",
		Frontier:  ParetoResult{FrontierIDs: []string{"cand-200"}},
		Ledger: []CandidateRecord{
			{
				ID:          "cand-200",
				GitRef:      "eval/cand-200",
				Hypothesis:  "add durable retry guidance",
				DiffSummary: "added retry checklist to SKILL.md",
				Accepted:    true,
				EngineScores: map[string]EngineScore{
					"claude": {Engine: "claude", PassedCount: 8, TotalScenarios: 10, SkillLoaded: true, ReplayPassed: true, FailedScenarioIDs: []string{"C4", "D9"}},
					"agy":    {Engine: "agy", PassedCount: 9, TotalScenarios: 10, SkillLoaded: true, ReplayPassed: false, FailedScenarioIDs: []string{"D9"}},
				},
			},
		},
	}

	prompt := BuildProposalPrompt(input, proposalMetaFile)
	parentIdx := strings.Index(prompt, "## Active Parent Candidate")
	baselineIdx := strings.Index(prompt, "## Baseline Summary")
	if parentIdx < 0 || baselineIdx < 0 || parentIdx >= baselineIdx {
		require.FailNowf(t, "test failed", "expected ## Active Parent Candidate before ## Baseline Summary:\n%s", prompt)
	}

	agyIdx := strings.Index(prompt, "- Engine `agy`: 9/10 passed, skill_loaded=true, replay_passed=false")
	claudeIdx := strings.Index(prompt, "- Engine `claude`: 8/10 passed, skill_loaded=true, replay_passed=true")
	if agyIdx < 0 || claudeIdx < 0 || agyIdx >= claudeIdx {
		require.FailNowf(t, "test failed", "expected sorted per-engine parent scores:\n%s", prompt)
	}

	for _, want := range []string{
		"Parent ID: `cand-200`",
		"GitRef: `eval/cand-200`",
		"Diff Summary: added retry checklist to SKILL.md",
		"already checked out at parent branch `eval/cand-200`",
		"Failed scenarios: D9",
		"Failed scenarios: C4, D9",
		"cand-200 (accepted, 17/20 passed): add durable retry guidance [diff: added retry checklist to SKILL.md]",
	} {
		if !strings.Contains(prompt, want) {
			assert.Failf(t, "test failed", "prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestSelectFrontierParent(t *testing.T) {
	t.Parallel()

	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	tests := []struct {
		name     string
		records  []CandidateRecord
		frontier ParetoResult
		wantID   string
		wantOK   bool
	}{
		{
			name:   "empty_frontier",
			wantOK: false,
		},
		{
			name: "skips_rejected_missing_git_ref_and_non_frontier",
			records: []CandidateRecord{
				{ID: "c1", GitRef: "eval/c1", Accepted: false, EngineScores: map[string]EngineScore{"agy": {PassedCount: 10}}},
				{ID: "c2", GitRef: "   ", Accepted: true, EngineScores: map[string]EngineScore{"agy": {PassedCount: 10}}},
				{ID: "c3", GitRef: "eval/c3", Accepted: true, EngineScores: map[string]EngineScore{"agy": {PassedCount: 10}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"c1", "c2"}},
			wantOK:   false,
		},
		{
			name: "highest_total_passed_wins",
			records: []CandidateRecord{
				{ID: "c1", GitRef: "eval/c1", Accepted: true, CreatedAt: t2, EngineScores: map[string]EngineScore{"agy": {PassedCount: 7}, "claude": {PassedCount: 7}}},
				{ID: "c2", GitRef: "eval/c2", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8}, "claude": {PassedCount: 7}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"c1", "c2"}},
			wantID:   "c2",
			wantOK:   true,
		},
		{
			name: "tie_breaker_replay_passed_count",
			records: []CandidateRecord{
				{ID: "r1", GitRef: "eval/r1", Accepted: true, CreatedAt: t2, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8, ReplayPassed: true}, "claude": {PassedCount: 8, ReplayPassed: false}}},
				{ID: "r2", GitRef: "eval/r2", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8, ReplayPassed: true}, "claude": {PassedCount: 8, ReplayPassed: true}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"r1", "r2"}},
			wantID:   "r2",
			wantOK:   true,
		},
		{
			name: "tie_breaker_skill_loaded_count",
			records: []CandidateRecord{
				{ID: "s1", GitRef: "eval/s1", Accepted: true, CreatedAt: t2, EngineScores: map[string]EngineScore{"agy": {PassedCount: 9, SkillLoaded: false}}},
				{ID: "s2", GitRef: "eval/s2", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 9, SkillLoaded: true}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"s1", "s2"}},
			wantID:   "s2",
			wantOK:   true,
		},
		{
			name: "tie_breaker_newest_created_at",
			records: []CandidateRecord{
				{ID: "c1", GitRef: "eval/c1", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8}}},
				{ID: "c2", GitRef: "eval/c2", Accepted: true, CreatedAt: t2, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"c1", "c2"}},
			wantID:   "c2",
			wantOK:   true,
		},
		{
			name: "tie_breaker_lexicographically_smallest_id",
			records: []CandidateRecord{
				{ID: "cand-b", GitRef: "eval/b", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8}}},
				{ID: "cand-a", GitRef: "eval/a", Accepted: true, CreatedAt: t1, EngineScores: map[string]EngineScore{"agy": {PassedCount: 8}}},
			},
			frontier: ParetoResult{FrontierIDs: []string{"cand-b", "cand-a"}},
			wantID:   "cand-a",
			wantOK:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := SelectFrontierParent(tc.records, tc.frontier)
			if ok != tc.wantOK {
				require.FailNowf(t, "test failed", "SelectFrontierParent() ok=%t, want %t (got=%+v)", ok, tc.wantOK, got)
			}
			if ok && got.ID != tc.wantID {
				require.FailNowf(t, "test failed", "SelectFrontierParent() ID=%q, want %q", got.ID, tc.wantID)
			}
		})
	}
}

func TestAgentProposer_ParentBranchResolution(t *testing.T) {
	t.Parallel()

	cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n"

	tests := []struct {
		name          string
		cfgBaseRef    string
		input         ProposalInput
		wantCloneRef  string
		wantOutParent string
	}{
		{
			name:          "explicit_parent_git_ref_wins",
			cfgBaseRef:    "main",
			input:         ProposalInput{SkillName: "demo", ParentID: "cand-explicit", ParentGitRef: "eval/cand-explicit"},
			wantCloneRef:  "eval/cand-explicit",
			wantOutParent: "cand-explicit",
		},
		{
			name:       "frontier_parent_from_ledger",
			cfgBaseRef: "main",
			input: ProposalInput{
				SkillName: "demo",
				Frontier:  ParetoResult{FrontierIDs: []string{"cand-frontier"}},
				Ledger: []CandidateRecord{
					{ID: "cand-frontier", GitRef: "eval/cand-frontier", Accepted: true, EngineScores: map[string]EngineScore{"agy": {PassedCount: 9}}},
				},
			},
			wantCloneRef:  "eval/cand-frontier",
			wantOutParent: "cand-frontier",
		},
		{
			name:          "empty_frontier_falls_back_to_base_ref",
			cfgBaseRef:    "release/v1",
			input:         ProposalInput{SkillName: "demo"},
			wantCloneRef:  "release/v1",
			wantOutParent: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			git := &fakeGitRunner{
				statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
				diffOut:   cleanDiff,
			}
			agent := &fakeAgentRunner{
				writeMeta: true,
				metaJSON:  `{"hypothesis":"incremental fix"}`,
			}
			p := NewAgentProposerWithRunners(ProposerConfig{BaseRef: tc.cfgBaseRef}, git, agent)
			out, err := p.Propose(context.Background(), tc.input)
			if err != nil {
				require.FailNowf(t, "test failed", "Propose: %v", err)
			}
			if out.ParentID != tc.wantOutParent {
				require.FailNowf(t, "test failed", "ParentID=%q, want %q", out.ParentID, tc.wantOutParent)
			}
			if clonedBranch := clonedBranchFromCalls(git.calls); clonedBranch != tc.wantCloneRef {
				require.FailNowf(t, "test failed", "cloned --branch %q, want %q", clonedBranch, tc.wantCloneRef)
			}
		})
	}
}

func clonedBranchFromCalls(calls []fakeGitCall) string {
	for _, c := range calls {
		if gitSubcommand(c.args) != "clone" {
			continue
		}
		for i := range len(c.args) - 1 {
			if c.args[i] == "--branch" {
				return c.args[i+1]
			}
		}
	}
	return ""
}

func TestBuildAgentCommand(t *testing.T) {
	t.Parallel()

	bin, args, stdin, err := buildAgentCommand("claude", "claude-sonnet-4-5", "improve skill")
	require.NoError(t, err)
	assert.Equal(t, "claude", bin)
	assert.Contains(t, args, "--model")
	assert.Contains(t, args, "claude-sonnet-4-5")
	assert.Equal(t, []byte("improve skill"), stdin)

	agyBin, agyArgs, agyStdin, err := buildAgentCommand("agy", "gemini-2.5-pro", "improve skill")
	require.NoError(t, err)
	assert.Equal(t, "agy", agyBin)
	assert.Equal(t, []string{"--dangerously-skip-permissions", "--model", "gemini-2.5-pro", "-p", "improve skill"}, agyArgs)
	assert.Nil(t, agyStdin)

	_, _, _, err = buildAgentCommand("codex", "", "improve skill")
	require.Error(t, err)
}

func TestAgentProposer_SuccessAndAuthHeader(t *testing.T) {
	t.Parallel()

	cleanDiff := strings.Join([]string{
		"diff --git a/.agents/skills/discord/demo/SKILL.md b/.agents/skills/discord/demo/SKILL.md",
		"--- a/.agents/skills/discord/demo/SKILL.md",
		"+++ b/.agents/skills/discord/demo/SKILL.md",
		"@@ -1,1 +1,2 @@",
		" existing line",
		"+Use deterministic idempotency keys for external side effects.",
	}, "\n") + "\n"

	git := &fakeGitRunner{
		statusOut: " M .agents/skills/discord/demo/SKILL.md\n?? .agents/skills/discord/demo/references/extra.md\n",
		diffOut:   cleanDiff,
	}
	agent := &fakeAgentRunner{
		writeMeta: true,
		metaJSON:  `{"parent_id":"cand-0","hypothesis":"clarify idempotency guidance","target_failures":["C4"],"diff_summary":"added idempotency section"}`,
	}

	capturedScratch := filepath.Join(t.TempDir(), "scratch")
	p := NewAgentProposerWithRunners(ProposerConfig{
		Engine:    "agy",
		Model:     "gemini-2.5-pro",
		GitHubPAT: "ghp_secret_test_token",
	}, git, agent)
	p.now = func() time.Time { return time.Unix(1700000000, 123).UTC() }
	p.tempDir = func() (string, error) {
		if err := os.MkdirAll(capturedScratch, 0o700); err != nil {
			return "", err
		}
		return capturedScratch, nil
	}

	out, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"})
	if err != nil {
		require.FailNowf(t, "test failed", "Propose failed: %v", err)
	}
	wantCandID := "cand-1700000000000000123"
	wantBranch := "eval/" + wantCandID
	if out.CandidateID != wantCandID || out.GitRef != wantBranch ||
		out.ParentID != "cand-0" || out.Hypothesis != "clarify idempotency guidance" ||
		out.DiffSummary != "added idempotency section" || !slices.Equal(out.TargetFailures, []string{"C4"}) ||
		out.Diff != cleanDiff {
		require.FailNowf(t, "test failed", "unexpected ProposalOutput: %+v", out)
	}
	if _, err := os.Stat(capturedScratch); !errors.Is(err, os.ErrNotExist) {
		require.FailNowf(t, "test failed", "expected scratch dir %s to be removed, stat err=%v", capturedScratch, err)
	}

	wantEncoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_secret_test_token"))
	wantEnvVal := "GIT_CONFIG_VALUE_0=AUTHORIZATION: basic " + wantEncoded
	assertProposerGitCalls(t, git.calls, wantEnvVal, wantBranch)
}

func assertProposerGitCalls(t *testing.T, calls []fakeGitCall, wantEnvVal, wantBranch string) {
	t.Helper()
	var sawCloneAuth, sawCommit bool
	fetchIdx, pushIdx := -1, -1
	for i, c := range calls {
		assertNoGitCredentialLeak(t, c)
		switch gitSubcommand(c.args) {
		case "clone":
			sawCloneAuth = sawCloneAuth || slices.Contains(c.env, wantEnvVal)
		case "fetch":
			if slices.Contains(c.env, wantEnvVal) && slices.Contains(c.args, "main") {
				fetchIdx = i
			}
		case "push":
			if slices.Contains(c.env, wantEnvVal) && slices.Contains(c.args, wantBranch) {
				pushIdx = i
			}
		case "commit":
			sawCommit = sawCommit || slices.Contains(c.args, "user.name=Aerial Evolve")
		}
	}
	if !sawCloneAuth || fetchIdx < 0 || pushIdx < 0 || !sawCommit {
		require.FailNowf(t, "test failed", "missing expected git calls: cloneAuth=%t fetchIdx=%d pushIdx=%d commit=%t calls=%+v", sawCloneAuth, fetchIdx, pushIdx, sawCommit, calls)
	}
	if fetchIdx >= pushIdx {
		require.FailNowf(t, "test failed", "expected git fetch before git push: fetchIdx=%d pushIdx=%d", fetchIdx, pushIdx)
	}
}

func assertNoGitCredentialLeak(t *testing.T, c fakeGitCall) {
	t.Helper()
	if gitSubcommand(c.args) == "config" {
		require.FailNowf(t, "test failed", "git config must never be invoked to persist credentials: %v", c.args)
	}
	for _, arg := range c.args {
		if strings.Contains(arg, "AUTHORIZATION") || strings.Contains(arg, "ghp_secret_test_token") {
			require.FailNowf(t, "test failed", "credentials must not appear in git argv: %v", c.args)
		}
	}
}

func TestAgentProposer_RejectsOutOfScopeFileBeforePush(t *testing.T) {
	t.Parallel()

	git := &fakeGitRunner{
		statusOut: " M .agents/skills/discord/demo/SKILL.md\n M services/eri/main.go\n",
	}
	agent := &fakeAgentRunner{
		writeMeta: true,
		metaJSON:  `{"hypothesis":"stray edit"}`,
	}

	p := NewAgentProposerWithRunners(ProposerConfig{Engine: "claude"}, git, agent)
	_, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"})
	if err == nil || !strings.Contains(err.Error(), "out-of-scope file change") {
		require.FailNowf(t, "test failed", "expected out-of-scope error, got %v", err)
	}
	for _, c := range git.calls {
		if sub := gitSubcommand(c.args); sub == "commit" || sub == "push" {
			require.FailNowf(t, "test failed", "unexpected %s call after out-of-scope rejection", sub)
		}
	}
}

func TestAgentProposer_RejectsRRSIViolationWithoutPush(t *testing.T) {
	t.Parallel()

	badDiff := strings.Join([]string{
		"diff --git a/.agents/skills/discord/demo/SKILL.md b/.agents/skills/discord/demo/SKILL.md",
		"--- a/.agents/skills/discord/demo/SKILL.md",
		"+++ b/.agents/skills/discord/demo/SKILL.md",
		"@@ -1,1 +1,2 @@",
		" existing line",
		"+Fix crucible-chaos scenario C4 directly.",
	}, "\n") + "\n"

	git := &fakeGitRunner{
		statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
		diffOut:   badDiff,
	}
	agent := &fakeAgentRunner{
		writeMeta: true,
		metaJSON:  `{"hypothesis":"leaky edit"}`,
	}

	p := NewAgentProposerWithRunners(ProposerConfig{Engine: "claude"}, git, agent)
	_, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"})
	if err == nil || !strings.Contains(err.Error(), "failed RRSI guard") {
		require.FailNowf(t, "test failed", "expected RRSI guard error, got %v", err)
	}
	for _, c := range git.calls {
		if sub := gitSubcommand(c.args); sub == "commit" || sub == "push" {
			require.FailNowf(t, "test failed", "unexpected %s call after RRSI guard rejection", sub)
		}
	}
}

func TestAgentProposer_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("invalid_skill_name", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "../escape"}); err == nil {
			require.FailNow(t, "expected error for invalid skill name")
		}
	})

	t.Run("missing_runners", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, nil, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for nil git runner")
		}
		p2 := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, nil)
		if _, err := p2.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for nil agent runner")
		}
	})

	t.Run("unsupported_engine", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{Engine: "unknown"}, &fakeGitRunner{}, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for unsupported engine")
		}
	})

	t.Run("missing_meta_file", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: false})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error when .evolve-proposal.json is missing")
		}
	})

	t.Run("empty_hypothesis", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"  "}`})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for empty hypothesis")
		}
	})

	t.Run("no_file_changes", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{statusOut: ""}, &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"noop"}`})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error when no files changed")
		}
	})

	t.Run("empty_staged_diff", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(
			ProposerConfig{},
			&fakeGitRunner{statusOut: " M .agents/skills/discord/demo/SKILL.md\n", diffOut: "  "},
			&fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"empty diff"}`},
		)
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for empty staged diff")
		}
	})

	t.Run("git_failures", func(t *testing.T) {
		t.Parallel()
		cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean.\n"
		for _, failStep := range []string{"clone", "checkout", "status", "add", "diff", "commit", "push"} {
			git := &fakeGitRunner{
				statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
				diffOut:   cleanDiff,
				failOn:    failStep,
			}
			agent := &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"test"}`}
			p := NewAgentProposerWithRunners(ProposerConfig{}, git, agent)
			if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
				require.FailNowf(t, "test failed", "expected error when git %s fails", failStep)
			}
		}
	})

	t.Run("fetch_failure_is_best_effort", func(t *testing.T) {
		t.Parallel()
		cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean.\n"
		git := &fakeGitRunner{
			statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
			diffOut:   cleanDiff,
			failOn:    "fetch",
		}
		agent := &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"test"}`}
		p := NewAgentProposerWithRunners(ProposerConfig{}, git, agent)
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err != nil {
			require.FailNowf(t, "test failed", "expected Propose to succeed when pre-push fetch fails, got %v", err)
		}
	})

	t.Run("agent_failure", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{err: errors.New("agent crashed")})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error when agent fails")
		}
	})
}

func TestAgentProposer_HelpersAndRunners(t *testing.T) {
	t.Parallel()

	t.Run("rename_out_of_scope_and_truncate", func(t *testing.T) {
		t.Parallel()
		err := validatePorcelainStatus("R  .agents/skills/discord/demo/SKILL.md -> README.md\n", ".agents/skills/discord/demo/")
		if err == nil || !strings.Contains(err.Error(), "out-of-scope") {
			require.FailNowf(t, "test failed", "expected out-of-scope error for rename, got %v", err)
		}
		if got := truncateText("abcdef", 3); got != "abc..." {
			require.FailNowf(t, "test failed", "truncateText=%q, want abc...", got)
		}
	})

	t.Run("tempdir_and_malformed_meta", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposer(ProposerConfig{})
		p.git = &fakeGitRunner{}
		p.agent = &fakeAgentRunner{}
		p.tempDir = func() (string, error) { return "", errors.New("disk full") }
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error when tempDir fails")
		}

		p2 := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: true, metaJSON: "{bad"})
		if _, err := p2.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			require.FailNow(t, "expected error for malformed meta JSON")
		}
	})

	t.Run("scrub_env_and_format_exec_error", func(t *testing.T) {
		t.Parallel()
		scrubbed := scrubGitHubEnv([]string{"PATH=/usr/bin", "GITHUB_PAT=secret", "GH_TOKEN=secret2", "GITHUB_TOKEN=secret3", "HOME=/tmp"})
		if !slices.Equal(scrubbed, []string{"PATH=/usr/bin", "HOME=/tmp"}) {
			require.FailNowf(t, "test failed", "scrubGitHubEnv=%v, want [PATH=/usr/bin HOME=/tmp]", scrubbed)
		}
		baseErr := errors.New("exit status 1")
		if got := formatExecError(baseErr, "  permission denied\n"); !strings.Contains(got.Error(), "permission denied") {
			require.FailNowf(t, "test failed", "formatExecError with stderr = %v", got)
		}
		if got := formatExecError(baseErr, "   "); !errors.Is(got, baseErr) {
			require.FailNowf(t, "test failed", "formatExecError without stderr = %v", got)
		}
	})

	t.Run("run_command_with_stdin_stderr", func(t *testing.T) {
		t.Parallel()
		env := append(os.Environ(), "GO_WANT_EVOLVE_HELPER=fail")
		_, err := runCommandWithStdin(context.Background(), t.TempDir(), env, os.Args[0], []string{"-test.run=^TestEvolveHelperProcess$"}, []byte("input"))
		if err == nil || !strings.Contains(err.Error(), "helper stderr detail") {
			require.FailNowf(t, "test failed", "expected error containing helper stderr detail, got %v", err)
		}
	})
}

func TestEvolveHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_EVOLVE_HELPER") != "fail" {
		return
	}
	_, _ = os.Stderr.WriteString("helper stderr detail\n")
	os.Exit(1)
}

func TestDetectStall(t *testing.T) {
	t.Parallel()

	mkRec := func(id, parentID, hyp string, accepted bool, passed int) CandidateRecord {
		return CandidateRecord{
			ID:         id,
			ParentID:   parentID,
			GitRef:     "eval/" + id,
			SkillName:  "demo",
			Hypothesis: hyp,
			Accepted:   accepted,
			EngineScores: map[string]EngineScore{
				"agy": {Engine: "agy", PassedCount: passed, TotalScenarios: 10},
			},
		}
	}

	tests := []struct {
		name           string
		records        []CandidateRecord
		activeParentID string
		window         int
		want           StallState
	}{
		{
			name:    "no_accepted_records",
			records: []CandidateRecord{mkRec("c1", "p0", "try a", false, 0)},
			window:  2,
			want:    StallState{Stalled: false, RoundsSinceImprovement: 0, BestTotalPassed: 0},
		},
		{
			name: "improving_resets_counter",
			records: []CandidateRecord{
				mkRec("c1", "", "base", true, 5),
				mkRec("c2", "c1", "flat", true, 5),
				mkRec("c3", "c1", "better", true, 7),
			},
			activeParentID: "c1",
			window:         2,
			want: StallState{
				Stalled:                false,
				RoundsSinceImprovement: 0,
				BestTotalPassed:        7,
				RecentChildHypotheses:  []string{"flat", "better"},
			},
		},
		{
			name: "stalled_after_default_window_and_deduplicates_hypotheses",
			records: []CandidateRecord{
				mkRec("c1", "", "base", true, 8),
				mkRec("c2", "c1", "  retry rule  ", false, 0),
				mkRec("c3", "c1", "retry rule", true, 8),
				mkRec("c4", "c1", "timeout tweak", true, 7),
				mkRec("c5", "c4", "chained flat attempt", true, 6),
			},
			activeParentID: "c1",
			window:         0, // defaults to DefaultStallWindow (2)
			want: StallState{
				Stalled:                true,
				RoundsSinceImprovement: 3,
				BestTotalPassed:        8,
				RecentChildHypotheses:  []string{"retry rule", "timeout tweak", "chained flat attempt"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := DetectStall(tc.records, tc.activeParentID, tc.window)
			if got.Stalled != tc.want.Stalled ||
				got.RoundsSinceImprovement != tc.want.RoundsSinceImprovement ||
				got.BestTotalPassed != tc.want.BestTotalPassed ||
				!slices.Equal(got.RecentChildHypotheses, tc.want.RecentChildHypotheses) {
				require.FailNowf(t, "test failed", "DetectStall() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBuildProposalPrompt_StallRedirectionAndSkillBytes(t *testing.T) {
	t.Parallel()

	parent := CandidateRecord{
		ID:         "cand-1",
		GitRef:     "eval/cand-1",
		SkillName:  "demo",
		Hypothesis: "base",
		SkillBytes: 2000,
		Accepted:   true,
		EngineScores: map[string]EngineScore{
			"agy": {Engine: "agy", PassedCount: 8, TotalScenarios: 10, SkillLoaded: true, ReplayPassed: true},
		},
	}
	child := CandidateRecord{
		ID:         "cand-2",
		ParentID:   "cand-1",
		GitRef:     "eval/cand-2",
		SkillName:  "demo",
		Hypothesis: "add retry note",
		SkillBytes: 2150,
		Accepted:   true,
		EngineScores: map[string]EngineScore{
			"agy": {Engine: "agy", PassedCount: 8, TotalScenarios: 10, SkillLoaded: true, ReplayPassed: true},
		},
	}

	prompt := BuildProposalPrompt(ProposalInput{
		SkillName: "demo",
		ParentID:  "cand-1",
		Ledger:    []CandidateRecord{parent, child},
		Stall: StallState{
			Stalled:                true,
			RoundsSinceImprovement: 2,
			BestTotalPassed:        8,
			RecentChildHypotheses:  []string{"forbidden-stall-only-hypothesis"},
		},
	}, ".evolve-proposal.json")

	for _, want := range []string{
		"## Stalled-Run Redirection",
		"2 consecutive accepted rounds",
		"best total passed count (8)",
		"Prune & Simplify",
		"- Skill Size: 2000 bytes",
		"2150 bytes (+150 vs parent)",
	} {
		if !strings.Contains(prompt, want) {
			require.FailNowf(t, "test failed", "prompt missing %q:\n%s", want, prompt)
		}
	}

	stallIdx := strings.Index(prompt, "## Stalled-Run Redirection")
	baselineIdx := strings.Index(prompt, "## Baseline Summary")
	if stallIdx < 0 || baselineIdx <= stallIdx {
		require.FailNowf(t, "test failed", "missing or misordered stall redirection section:\n%s", prompt)
	}
	stallSection := prompt[stallIdx:baselineIdx]
	if !strings.Contains(stallSection, "forbidden-stall-only-hypothesis") {
		require.FailNowf(t, "test failed", "stall redirection section missing recent child hypothesis:\n%s", stallSection)
	}
}

func TestIsBetterFrontierParent_SkillBytesAndTokensTieBreak(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	baseScore := func(inTok, outTok int64) map[string]EngineScore {
		return map[string]EngineScore{
			"agy": {
				Engine:       "agy",
				PassedCount:  9,
				ReplayPassed: true,
				SkillLoaded:  true,
				InputTokens:  inTok,
				OutputTokens: outTok,
			},
		}
	}

	t.Run("prefers_smaller_skill_bytes", func(t *testing.T) {
		t.Parallel()
		smaller := CandidateRecord{ID: "a", SkillBytes: 1500, EngineScores: baseScore(1000, 500), CreatedAt: t0}
		larger := CandidateRecord{ID: "b", SkillBytes: 2500, EngineScores: baseScore(100, 50), CreatedAt: t0.Add(time.Hour)}
		if !isBetterFrontierParent(smaller, larger) {
			require.FailNowf(t, "test failed", "expected smaller SkillBytes candidate to win tie-break")
		}
		if isBetterFrontierParent(larger, smaller) {
			require.FailNowf(t, "test failed", "expected larger SkillBytes candidate to lose tie-break")
		}
	})

	t.Run("prefers_lower_tokens_when_skill_bytes_tied_or_missing", func(t *testing.T) {
		t.Parallel()
		lean := CandidateRecord{ID: "a", SkillBytes: 2000, EngineScores: baseScore(500, 200), CreatedAt: t0}
		heavy := CandidateRecord{ID: "b", SkillBytes: 2000, EngineScores: baseScore(900, 400), CreatedAt: t0.Add(time.Hour)}
		if !isBetterFrontierParent(lean, heavy) {
			require.FailNowf(t, "test failed", "expected lower token candidate to win tie-break")
		}
		if isBetterFrontierParent(heavy, lean) {
			require.FailNowf(t, "test failed", "expected higher token candidate to lose tie-break")
		}
	})
}

func TestMeasureSkillDirBytes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir references: %v", err)
	}
	mustWriteFile(t, filepath.Join(dir, "SKILL.md"), "hello")
	mustWriteFile(t, filepath.Join(dir, "references", "extra.md"), "world!")

	got, err := measureSkillDirBytes(dir)
	if err != nil {
		require.FailNowf(t, "test failed", "measureSkillDirBytes: %v", err)
	}
	if got != 11 {
		require.FailNowf(t, "test failed", "measureSkillDirBytes = %d, want 11", got)
	}

	missing, err := measureSkillDirBytes(filepath.Join(dir, "does-not-exist"))
	if err != nil || missing != 0 {
		require.FailNowf(t, "test failed", "missing dir = (%d, %v), want (0, nil)", missing, err)
	}
}

func TestAgentProposer_AgyPromptBudget(t *testing.T) {
	t.Parallel()

	cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n"

	t.Run("trims_old_ledger_keeping_newest_and_active_parent", func(t *testing.T) {
		t.Parallel()
		ledger := make([]CandidateRecord, 0, 200)
		for i := range 200 {
			rec := CandidateRecord{
				ID:              "cand-old",
				GitRef:          "eval/cand-old",
				SkillName:       "demo",
				Hypothesis:      strings.Repeat("h", 800),
				RejectionReason: strings.Repeat("r", 200),
			}
			if i == 0 {
				rec.ID = "cand-parent"
				rec.GitRef = "eval/cand-parent"
				rec.Accepted = true
				rec.SkillBytes = 1500
				rec.Hypothesis = "oldest frontier parent"
				rec.EngineScores = map[string]EngineScore{"agy": {Engine: "agy", PassedCount: 9, TotalScenarios: 10}}
			}
			if i == 199 {
				rec.ID = "cand-latest"
				rec.Hypothesis = "most recent ledger hypothesis"
			}
			ledger = append(ledger, rec)
		}

		git := &fakeGitRunner{
			statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
			diffOut:   cleanDiff,
		}
		agent := &fakeAgentRunner{
			writeMeta: true,
			metaJSON:  `{"hypothesis":"keep prompt bounded"}`,
		}
		p := NewAgentProposerWithRunners(ProposerConfig{Engine: "agy"}, git, agent)
		_, err := p.Propose(context.Background(), ProposalInput{
			SkillName: "demo",
			Frontier:  ParetoResult{FrontierIDs: []string{"cand-parent"}},
			Ledger:    ledger,
		})
		require.NoError(t, err)
		require.NotEmpty(t, agent.calledArgs)
		promptArg := agent.calledArgs[len(agent.calledArgs)-1]
		assert.LessOrEqual(t, len(promptArg), maxAgyPromptArgBytes)
		assert.Contains(t, promptArg, "most recent ledger hypothesis")
		assert.Contains(t, promptArg, "Parent ID: `cand-parent`")
		assert.Empty(t, agent.calledIn)
	})

	t.Run("rejects_oversized_prompt_without_ledger", func(t *testing.T) {
		t.Parallel()
		trials := make([]TrialSummary, 0, 40)
		for range 40 {
			trials = append(trials, TrialSummary{
				Engine:            "agy",
				Mode:              "treatment",
				TranscriptExcerpt: strings.Repeat("x", maxPromptExcerptLen),
			})
		}
		p := NewAgentProposerWithRunners(ProposerConfig{Engine: "agy"}, &fakeGitRunner{}, &fakeAgentRunner{})
		_, err := p.Propose(context.Background(), ProposalInput{
			SkillName:       "demo",
			BaselineSummary: RunGroupSummary{Trials: trials},
		})
		require.ErrorContains(t, err, "argv limit")
	})

	t.Run("claude_receives_full_prompt_on_stdin", func(t *testing.T) {
		t.Parallel()
		ledger := make([]CandidateRecord, 0, 200)
		for i := range 200 {
			rec := CandidateRecord{
				ID:         "cand-old",
				SkillName:  "demo",
				Hypothesis: strings.Repeat("h", 800),
			}
			if i == 0 {
				rec.ID = "cand-oldest"
				rec.Hypothesis = "very oldest hypothesis"
			}
			if i == 199 {
				rec.ID = "cand-latest"
				rec.Hypothesis = "very latest hypothesis"
			}
			ledger = append(ledger, rec)
		}
		git := &fakeGitRunner{
			statusOut: " M .agents/skills/discord/demo/SKILL.md\n",
			diffOut:   cleanDiff,
		}
		agent := &fakeAgentRunner{
			writeMeta: true,
			metaJSON:  `{"hypothesis":"claude full stdin"}`,
		}
		p := NewAgentProposerWithRunners(ProposerConfig{Engine: "claude"}, git, agent)
		_, err := p.Propose(context.Background(), ProposalInput{
			SkillName: "demo",
			Ledger:    ledger,
		})
		require.NoError(t, err)
		assert.Greater(t, len(agent.calledIn), maxAgyPromptArgBytes)
		assert.Contains(t, agent.calledIn, "very oldest hypothesis")
		assert.Contains(t, agent.calledIn, "very latest hypothesis")
	})
}
