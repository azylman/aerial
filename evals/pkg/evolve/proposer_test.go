package evolve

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
)

type fakeGitCall struct {
	dir  string
	args []string
}

type fakeGitRunner struct {
	calls     []fakeGitCall
	statusOut string
	diffOut   string
	failOn    string
}

func (f *fakeGitRunner) Run(_ context.Context, dir string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, fakeGitCall{dir: dir, args: slices.Clone(args)})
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
		Spec:      "evals/specs/demo.md",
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
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}

	emptyPrompt := BuildProposalPrompt(ProposalInput{SkillName: "resilience"}, proposalMetaFile)
	if !strings.Contains(emptyPrompt, "No baseline trials provided.") {
		t.Errorf("expected empty baseline note in prompt: %s", emptyPrompt)
	}
}

func TestBuildAgentCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		engine   string
		model    string
		wantBin  string
		wantArgs []string
		wantErr  bool
	}{
		{
			name:     "claude_default",
			engine:   "claude",
			wantBin:  "claude",
			wantArgs: []string{"-p", "--dangerously-skip-permissions"},
		},
		{
			name:     "claude_with_model",
			engine:   "claude",
			model:    "claude-sonnet-4-5",
			wantBin:  "claude",
			wantArgs: []string{"-p", "--dangerously-skip-permissions", "--model", "claude-sonnet-4-5"},
		},
		{
			name:     "agy_default",
			engine:   "agy",
			wantBin:  "agy",
			wantArgs: []string{"-p"},
		},
		{
			name:     "agy_with_model",
			engine:   "agy",
			model:    "gemini-2.5-pro",
			wantBin:  "agy",
			wantArgs: []string{"-p", "--model", "gemini-2.5-pro"},
		},
		{
			name:    "unsupported_engine",
			engine:  "codex",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin, args, err := buildAgentCommand(tc.engine, tc.model)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for engine %q, got nil", tc.engine)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if bin != tc.wantBin || !slices.Equal(args, tc.wantArgs) {
				t.Fatalf("got (%q, %v), want (%q, %v)", bin, args, tc.wantBin, tc.wantArgs)
			}
		})
	}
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
	p.now = func() time.Time { return time.Unix(1700000000, 0).UTC() }
	p.tempDir = func() (string, error) {
		if err := os.MkdirAll(capturedScratch, 0o700); err != nil {
			return "", err
		}
		return capturedScratch, nil
	}

	out, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"})
	if err != nil {
		t.Fatalf("Propose failed: %v", err)
	}
	if out.CandidateID != "cand-1700000000" || out.GitRef != "eval/cand-1700000000" ||
		out.ParentID != "cand-0" || out.Hypothesis != "clarify idempotency guidance" ||
		out.DiffSummary != "added idempotency section" || !slices.Equal(out.TargetFailures, []string{"C4"}) ||
		out.Diff != cleanDiff {
		t.Fatalf("unexpected ProposalOutput: %+v", out)
	}
	if agent.calledBin != "agy" || !slices.Equal(agent.calledArgs, []string{"-p", "--model", "gemini-2.5-pro"}) {
		t.Fatalf("unexpected agent invocation: bin=%q args=%v", agent.calledBin, agent.calledArgs)
	}
	if _, err := os.Stat(capturedScratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected scratch dir %s to be removed, stat err=%v", capturedScratch, err)
	}

	wantEncoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_secret_test_token"))
	wantHeader := "http.https://github.com/.extraheader=AUTHORIZATION: basic " + wantEncoded
	assertProposerGitCalls(t, git.calls, wantHeader, "eval/cand-1700000000")
}

func assertProposerGitCalls(t *testing.T, calls []fakeGitCall, wantHeader, wantBranch string) {
	t.Helper()
	var sawCloneAuth, sawPushAuth, sawCommit bool
	for _, c := range calls {
		sub := gitSubcommand(c.args)
		if sub == "config" {
			t.Fatalf("git config must never be invoked to persist credentials: %v", c.args)
		}
		if sub == "clone" && slices.Contains(c.args, wantHeader) {
			sawCloneAuth = true
		}
		if sub == "push" && slices.Contains(c.args, wantHeader) && slices.Contains(c.args, wantBranch) {
			sawPushAuth = true
		}
		if sub == "commit" && slices.Contains(c.args, "user.name=Aerial Evolve") {
			sawCommit = true
		}
	}
	if !sawCloneAuth || !sawPushAuth || !sawCommit {
		t.Fatalf("missing expected git calls: cloneAuth=%t pushAuth=%t commit=%t calls=%+v", sawCloneAuth, sawPushAuth, sawCommit, calls)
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
		t.Fatalf("expected out-of-scope error, got %v", err)
	}
	for _, c := range git.calls {
		if sub := gitSubcommand(c.args); sub == "commit" || sub == "push" {
			t.Fatalf("unexpected %s call after out-of-scope rejection", sub)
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
		t.Fatalf("expected RRSI guard error, got %v", err)
	}
	for _, c := range git.calls {
		if sub := gitSubcommand(c.args); sub == "commit" || sub == "push" {
			t.Fatalf("unexpected %s call after RRSI guard rejection", sub)
		}
	}
}

func TestAgentProposer_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("invalid_skill_name", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "../escape"}); err == nil {
			t.Fatal("expected error for invalid skill name")
		}
	})

	t.Run("missing_runners", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, nil, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error for nil git runner")
		}
		p2 := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, nil)
		if _, err := p2.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error for nil agent runner")
		}
	})

	t.Run("unsupported_engine", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{Engine: "unknown"}, &fakeGitRunner{}, &fakeAgentRunner{})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error for unsupported engine")
		}
	})

	t.Run("missing_meta_file", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: false})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error when .evolve-proposal.json is missing")
		}
	})

	t.Run("empty_hypothesis", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"  "}`})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error for empty hypothesis")
		}
	})

	t.Run("no_file_changes", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{statusOut: ""}, &fakeAgentRunner{writeMeta: true, metaJSON: `{"hypothesis":"noop"}`})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error when no files changed")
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
			t.Fatal("expected error for empty staged diff")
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
				t.Fatalf("expected error when git %s fails", failStep)
			}
		}
	})

	t.Run("agent_failure", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{err: errors.New("agent crashed")})
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error when agent fails")
		}
	})
}

func TestAgentProposer_HelpersAndRunners(t *testing.T) {
	t.Parallel()

	t.Run("rename_out_of_scope_and_truncate", func(t *testing.T) {
		t.Parallel()
		err := validatePorcelainStatus("R  .agents/skills/discord/demo/SKILL.md -> README.md\n", ".agents/skills/discord/demo/")
		if err == nil || !strings.Contains(err.Error(), "out-of-scope") {
			t.Fatalf("expected out-of-scope error for rename, got %v", err)
		}
		if got := truncateText("abcdef", 3); got != "abc..." {
			t.Fatalf("truncateText=%q, want abc...", got)
		}
	})

	t.Run("tempdir_and_malformed_meta", func(t *testing.T) {
		t.Parallel()
		p := NewAgentProposer(ProposerConfig{})
		p.git = &fakeGitRunner{}
		p.agent = &fakeAgentRunner{}
		p.tempDir = func() (string, error) { return "", errors.New("disk full") }
		if _, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error when tempDir fails")
		}

		p2 := NewAgentProposerWithRunners(ProposerConfig{}, &fakeGitRunner{}, &fakeAgentRunner{writeMeta: true, metaJSON: "{bad"})
		if _, err := p2.Propose(context.Background(), ProposalInput{SkillName: "demo"}); err == nil {
			t.Fatal("expected error for malformed meta JSON")
		}
	})

	t.Run("run_command_with_stdin", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, err := execAgentRunner{}.Run(context.Background(), dir, "sh", []string{"-c", "cat"}, []byte("hello"))
		if err != nil || string(out) != "hello" {
			t.Fatalf("execAgentRunner got (%q, %v), want (hello, nil)", string(out), err)
		}
		if _, err := runCommandWithStdin(context.Background(), dir, "sh", []string{"-c", "echo boom >&2; exit 1"}, nil); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected stderr error containing boom, got %v", err)
		}
	})
}
