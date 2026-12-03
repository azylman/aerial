package evolve

import (
	"context"
	"errors"
	"strings"
	"testing"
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
			name: "prose_wrapped_fenced_json",
			raw:  "Verdict:\n```json\n{\"approved\": false, \"reason\": \"magic number\"}\n```\nEnd.",
			want: CriticVerdict{Approved: false, Reason: "magic number"},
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
					t.Fatalf("expected error containing %q, got nil", tc.errMatch)
				}
				if !strings.Contains(err.Error(), tc.errMatch) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.errMatch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("verdict = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestBuildCriticPrompt(t *testing.T) {
	t.Parallel()

	prompt := BuildCriticPrompt(CriticInput{
		SkillName:      "system-design-resilience",
		Spec:           "evals/specs/06-ledgerline/spec.md",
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
		"Benchmark-overfit magic numbers",
		"Repeated or rephrased failed hypothesis",
		"Internal rule contradictions",
		"clarify retry backoff",
		"D4, D9",
		"2048 bytes",
		"add static retry limit",
		"Use exponential backoff.",
		`{"approved": true, "reason": "brief justification"}`,
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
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
			t.Fatalf("Review failed: %v", err)
		}
		if !verdict.Approved || verdict.Reason != "clean" {
			t.Fatalf("unexpected verdict: %+v", verdict)
		}
		if runner.bin != "claude" {
			t.Fatalf("bin = %q, want claude", runner.bin)
		}
		if runner.dir == "" {
			t.Fatalf("expected isolated temp dir, got empty dir")
		}
		joinedArgs := strings.Join(runner.args, " ")
		if strings.Contains(joinedArgs, "--dangerously-skip-permissions") {
			t.Fatalf("critic must not skip permissions, got args %v", runner.args)
		}
		if !strings.Contains(joinedArgs, "--tools") {
			t.Fatalf("critic must disable tools, got args %v", runner.args)
		}
		if !strings.Contains(runner.stdin, "simplify rule") || !strings.Contains(runner.stdin, "untrusted data") {
			t.Fatalf("prompt missing hypothesis or untrusted-data boundary: %s", runner.stdin)
		}
	})

	t.Run("runner_error", func(t *testing.T) {
		t.Parallel()
		runner := &stubCriticAgentRunner{err: errors.New("boom")}
		critic := NewAgentCriticWithRunner(CriticConfig{Engine: "agy"}, runner)
		if _, err := critic.Review(context.Background(), CriticInput{SkillName: "demo"}); err == nil {
			t.Fatalf("expected error from failing agent runner")
		}
	})

	t.Run("nil_runner_and_unsupported_engine", func(t *testing.T) {
		t.Parallel()
		if _, err := NewAgentCriticWithRunner(CriticConfig{}, nil).Review(context.Background(), CriticInput{}); err == nil {
			t.Fatalf("expected error for nil runner")
		}
		runner := &stubCriticAgentRunner{}
		if _, err := NewAgentCriticWithRunner(CriticConfig{Engine: "unknown"}, runner).Review(context.Background(), CriticInput{}); err == nil {
			t.Fatalf("expected error for unsupported engine")
		}
	})
}
