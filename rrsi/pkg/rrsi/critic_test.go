package rrsi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubCriticAgentRunner struct {
	stdout []byte
	err    error
	dir    string
	bin    string
	args   []string
	stdin  string
}

func (s *stubCriticAgentRunner) Run(_ context.Context, dir, bin string, args []string, stdin []byte) ([]byte, error) {
	s.dir = dir
	s.bin = bin
	s.args = append([]string(nil), args...)
	s.stdin = string(stdin)
	if s.err != nil {
		return nil, s.err
	}
	return s.stdout, nil
}

func TestParseCriticVerdict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		raw      string
		want     CriticVerdict
		wantErr  bool
		errMatch string
	}{
		{
			name: "plain_approved",
			raw:  `{"approved": true, "reason": "general guidance"}`,
			want: CriticVerdict{Approved: true, Reason: "general guidance"},
		},
		{
			name: "fenced_json_rejected",
			raw:  "```json\n{\"approved\": false, \"reason\": \"  hardcoded retry budget of 3  \"}\n```",
			want: CriticVerdict{Approved: false, Reason: "hardcoded retry budget of 3"},
		},
		{
			name: "fenced_plain_approved",
			raw:  "```\n{\"approved\":true}\n```",
			want: CriticVerdict{Approved: true},
		},
		{
			name: "prose_wrapped_json",
			raw:  "Here is my verdict:\n{\"approved\": true, \"reason\": \"general rule\"}\nDone.",
			want: CriticVerdict{Approved: true, Reason: "general rule"},
		},
		{
			name:     "empty_output",
			raw:      "   \n\t ",
			wantErr:  true,
			errMatch: "empty output",
		},
		{
			name:     "invalid_json",
			raw:      "not json at all",
			wantErr:  true,
			errMatch: "parse critic verdict json",
		},
		{
			name:     "rejected_without_reason",
			raw:      `{"approved": false, "reason": "   "}`,
			wantErr:  true,
			errMatch: "without a reason",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseCriticVerdict([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					require.FailNowf(t, "test failed", "expected error containing %q, got nil", tc.errMatch)
				}
				if !strings.Contains(err.Error(), tc.errMatch) {
					require.FailNowf(t, "test failed", "error = %q, want substring %q", err.Error(), tc.errMatch)
				}
				return
			}
			if err != nil {
				require.FailNowf(t, "test failed", "unexpected error: %v", err)
			}
			if got != tc.want {
				require.FailNowf(t, "test failed", "verdict = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBuildCriticPrompt(t *testing.T) {
	t.Parallel()

	prompt := BuildCriticPrompt(CriticInput{
		SkillName:      "system-design-resilience",
		Domain:         "system-design-resilience/ledgerline",
		Hypothesis:     "clarify retry backoff",
		TargetFailures: []string{"D4", "D9"},
		Diff:           "--- a/SKILL.md\n+++ b/SKILL.md\n+Use exponential backoff.\n",
		DiffSummary:    "+1 -0",
		SkillBytes:     2048,
		Ledger: []CandidateRecord{
			{
				ID:              "cand-1",
				GitRef:          "eval/cand-1",
				SkillName:       "system-design-resilience",
				Hypothesis:      "add static retry limit",
				Accepted:        false,
				RejectionReason: "critic: magic number",
			},
		},
	})

	for _, want := range []string{
		"system-design-resilience",
		"clarify retry backoff",
		"D4, D9",
		"2048 bytes",
		"add static retry limit",
		"Use exponential backoff.",
		"4. Domain-specific tailoring or non-generalizable advice:",
		"universal engineering principles applicable across arbitrary projects",
	} {
		if !strings.Contains(prompt, want) {
			require.FailNowf(t, "test failed", "prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestAgentCritic_Review(t *testing.T) {
	t.Parallel()

	t.Run("defaults_to_claude_and_approves", func(t *testing.T) {
		t.Parallel()
		runner := &stubCriticAgentRunner{
			stdout: []byte(`{"approved":true,"reason":"clean"}`),
		}
		critic := NewAgentCriticWithRunner(CriticConfig{Model: "claude-sonnet-4-6"}, runner)
		verdict, err := critic.Review(context.Background(), CriticInput{
			SkillName:  "demo",
			Hypothesis: "simplify rule",
			Diff:       "+Be concise.",
		})
		if err != nil {
			require.FailNowf(t, "test failed", "Review failed: %v", err)
		}
		if !verdict.Approved || verdict.Reason != "clean" {
			require.FailNowf(t, "test failed", "unexpected verdict: %+v", verdict)
		}
		if runner.bin != "claude" {
			require.FailNowf(t, "test failed", "bin = %q, want claude", runner.bin)
		}
		if !strings.HasPrefix(filepath.Base(runner.dir), "rrsi-critic-") {
			require.FailNowf(t, "test failed", "expected per-review scratch dir with rrsi-critic- prefix, got %q", runner.dir)
		}
		if _, statErr := os.Stat(runner.dir); !errors.Is(statErr, os.ErrNotExist) {
			require.FailNowf(t, "test failed", "expected critic scratch dir %q to be removed after Review, statErr=%v", runner.dir, statErr)
		}
		if slices.Contains(runner.args, "--dangerously-skip-permissions") {
			require.FailNowf(t, "test failed", "critic must not skip permissions, got args %v", runner.args)
		}
		toolsIdx := slices.Index(runner.args, "--tools")
		if toolsIdx < 0 || toolsIdx+1 >= len(runner.args) || runner.args[toolsIdx+1] != "" {
			require.FailNowf(t, "test failed", "critic must pass --tools followed by empty string, got args %v", runner.args)
		}
		if !strings.Contains(runner.stdin, "simplify rule") {
			require.FailNowf(t, "test failed", "prompt missing hypothesis: %s", runner.stdin)
		}
	})

	t.Run("runner_error", func(t *testing.T) {
		t.Parallel()
		runner := &stubCriticAgentRunner{err: errors.New("boom")}
		critic := NewAgentCriticWithRunner(CriticConfig{Engine: "agy", Model: "gemini-2.5-pro"}, runner)
		input := CriticInput{SkillName: "demo", Hypothesis: "tighten rule"}
		if _, err := critic.Review(context.Background(), input); err == nil {
			require.FailNowf(t, "test failed", "expected error from failing agent runner")
		}
		wantArgs := []string{"--sandbox", "--mode", "plan", "--model", "gemini-2.5-pro", "-p", BuildCriticPrompt(input)}
		if !slices.Equal(runner.args, wantArgs) {
			require.FailNowf(t, "test failed", "agy critic args = %v, want %v", runner.args, wantArgs)
		}
		if runner.stdin != "" {
			require.FailNowf(t, "test failed", "agy critic should pass prompt via -p, not stdin; got stdin %q", runner.stdin)
		}
	})

	t.Run("nil_runner_and_unsupported_engine", func(t *testing.T) {
		t.Parallel()
		if _, err := NewAgentCriticWithRunner(CriticConfig{}, nil).Review(context.Background(), CriticInput{}); err == nil {
			require.FailNowf(t, "test failed", "expected error for nil runner")
		}
		runner := &stubCriticAgentRunner{}
		if _, err := NewAgentCriticWithRunner(CriticConfig{Engine: "unknown"}, runner).Review(context.Background(), CriticInput{}); err == nil {
			require.FailNowf(t, "test failed", "expected error for unsupported engine")
		}
	})
}

func TestAgentCritic_AgyPromptBudget(t *testing.T) {
	t.Parallel()

	t.Run("trims_old_ledger_to_stay_under_argv_limit", func(t *testing.T) {
		t.Parallel()
		ledger := make([]CandidateRecord, 0, 200)
		for i := range 200 {
			ledger = append(ledger, CandidateRecord{
				ID:              "cand-old",
				GitRef:          "eval/cand-old",
				SkillName:       "demo",
				Hypothesis:      strings.Repeat("h", 800),
				RejectionReason: strings.Repeat("r", 200),
			})
			if i == 199 {
				ledger[i].ID = "cand-latest"
				ledger[i].Hypothesis = "most recent hypothesis"
			}
		}
		runner := &stubCriticAgentRunner{stdout: []byte(`{"approved":true,"reason":"ok"}`)}
		critic := NewAgentCriticWithRunner(CriticConfig{Engine: "agy"}, runner)
		verdict, err := critic.Review(context.Background(), CriticInput{
			SkillName:  "demo",
			Hypothesis: "keep it concise",
			Diff:       "+Be concise.",
			Ledger:     ledger,
		})
		if err != nil {
			require.FailNowf(t, "test failed", "Review failed with large ledger: %v", err)
		}
		if !verdict.Approved {
			require.FailNowf(t, "test failed", "expected approved verdict, got %+v", verdict)
		}
		promptArg := runner.args[len(runner.args)-1]
		if len(promptArg) > maxAgyPromptArgBytes {
			require.FailNowf(t, "test failed", "agy prompt arg length %d exceeds limit %d", len(promptArg), maxAgyPromptArgBytes)
		}
		if !strings.Contains(promptArg, "most recent hypothesis") || !strings.Contains(promptArg, "+Be concise.") {
			require.FailNowf(t, "test failed", "trimmed prompt missing latest ledger record or diff")
		}
	})

	t.Run("rejects_oversized_diff_without_truncating", func(t *testing.T) {
		t.Parallel()
		runner := &stubCriticAgentRunner{stdout: []byte(`{"approved":true,"reason":"ok"}`)}
		critic := NewAgentCriticWithRunner(CriticConfig{Engine: "agy"}, runner)
		_, err := critic.Review(context.Background(), CriticInput{
			SkillName:  "demo",
			Hypothesis: "huge diff",
			Diff:       "+" + strings.Repeat("x", maxAgyPromptArgBytes+1024),
		})
		if err == nil || !strings.Contains(err.Error(), "argv limit") {
			require.FailNowf(t, "test failed", "expected argv limit error for oversized diff, got %v", err)
		}
	})
}
