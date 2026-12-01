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

	bin, args, err := buildAgentCommand("claude", "claude-sonnet-4-5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if bin != "claude" || !slices.Contains(args, "--model") || !slices.Contains(args, "claude-sonnet-4-5") {
		t.Fatalf("expected --model pass-through, got (%q, %v)", bin, args)
	}

	if _, _, err := buildAgentCommand("codex", ""); err == nil {
		t.Fatal("expected error for unsupported engine codex")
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
	p.now = func() time.Time { return time.Unix(1700000000, 123).UTC() }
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
	wantCandID := "cand-1700000000000000123"
	wantBranch := "eval/" + wantCandID
	if out.CandidateID != wantCandID || out.GitRef != wantBranch ||
		out.ParentID != "cand-0" || out.Hypothesis != "clarify idempotency guidance" ||
		out.DiffSummary != "added idempotency section" || !slices.Equal(out.TargetFailures, []string{"C4"}) ||
		out.Diff != cleanDiff {
		t.Fatalf("unexpected ProposalOutput: %+v", out)
	}
	if _, err := os.Stat(capturedScratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected scratch dir %s to be removed, stat err=%v", capturedScratch, err)
	}

	wantEncoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_secret_test_token"))
	wantEnvVal := "GIT_CONFIG_VALUE_0=AUTHORIZATION: basic " + wantEncoded
	assertProposerGitCalls(t, git.calls, wantEnvVal, wantBranch)
}

func assertProposerGitCalls(t *testing.T, calls []fakeGitCall, wantEnvVal, wantBranch string) {
	t.Helper()
	var sawCloneAuth, sawPushAuth, sawCommit bool
	for _, c := range calls {
		sub := gitSubcommand(c.args)
		if sub == "config" {
			t.Fatalf("git config must never be invoked to persist credentials: %v", c.args)
		}
		for _, arg := range c.args {
			if strings.Contains(arg, "AUTHORIZATION") || strings.Contains(arg, "ghp_secret_test_token") {
				t.Fatalf("credentials must not appear in git argv: %v", c.args)
			}
		}
		if sub == "clone" && slices.Contains(c.env, wantEnvVal) {
			sawCloneAuth = true
		}
		if sub == "push" && slices.Contains(c.env, wantEnvVal) && slices.Contains(c.args, wantBranch) {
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

	t.Run("scrub_env_and_format_exec_error", func(t *testing.T) {
		t.Parallel()
		scrubbed := scrubGitHubEnv([]string{"PATH=/usr/bin", "GITHUB_PAT=secret", "GH_TOKEN=secret2", "GITHUB_TOKEN=secret3", "HOME=/tmp"})
		if !slices.Equal(scrubbed, []string{"PATH=/usr/bin", "HOME=/tmp"}) {
			t.Fatalf("scrubGitHubEnv=%v, want [PATH=/usr/bin HOME=/tmp]", scrubbed)
		}
		baseErr := errors.New("exit status 1")
		if got := formatExecError(baseErr, "  permission denied\n"); !strings.Contains(got.Error(), "permission denied") {
			t.Fatalf("formatExecError with stderr = %v", got)
		}
		if got := formatExecError(baseErr, "   "); !errors.Is(got, baseErr) {
			t.Fatalf("formatExecError without stderr = %v", got)
		}
	})

	t.Run("run_command_with_stdin_stderr", func(t *testing.T) {
		t.Parallel()
		env := append(os.Environ(), "GO_WANT_EVOLVE_HELPER=fail")
		_, err := runCommandWithStdin(context.Background(), t.TempDir(), env, os.Args[0], []string{"-test.run=^TestEvolveHelperProcess$"}, []byte("input"))
		if err == nil || !strings.Contains(err.Error(), "helper stderr detail") {
			t.Fatalf("expected error containing helper stderr detail, got %v", err)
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
