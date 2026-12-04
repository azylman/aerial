package model_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

func TestRunRequestValidate_Valid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		req  model.RunRequest
	}{
		{
			name: "full request",
			req: model.RunRequest{
				RunID:          "run-2026-01",
				Engine:         "claude",
				Mode:           "treatment",
				Model:          "claude-sonnet-4-6",
				Spec:           "evals/specs/pulse/requirements.md",
				Skill:          "system-design-resilience",
				Grader:         "pulse-chaos",
				TimeoutSeconds: 1800,
			},
		},
		{
			name: "minimal request without optional fields",
			req: model.RunRequest{
				RunID:          "run-2026-02",
				Engine:         "agy",
				Mode:           "control",
				Spec:           "evals/specs/pulse/requirements.md",
				TimeoutSeconds: 60,
			},
		},
		{
			name: "codex with forge-chaos and max timeout",
			req: model.RunRequest{
				RunID:          "run-2026-03",
				Engine:         "codex",
				Mode:           "control",
				Spec:           "evals/specs/forge/requirements.md",
				Grader:         "forge-chaos",
				TimeoutSeconds: 7200,
			},
		},
		{
			name: "valid eval branch git_ref",
			req: model.RunRequest{
				RunID:          "run-2026-04",
				Engine:         "muse",
				Mode:           "treatment",
				Spec:           "evals/specs/pulse/requirements.md",
				GitRef:         "eval/skill-opt/round-1_a",
				TimeoutSeconds: 600,
			},
		},
		{
			name: "valid 40-char hex sha git_ref",
			req: model.RunRequest{
				RunID:          "run-2026-05",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/pulse/requirements.md",
				GitRef:         "0123456789abcdef0123456789abcdef01234567",
				TimeoutSeconds: 600,
			},
		},
		{
			name: "claude with crucible-chaos",
			req: model.RunRequest{
				RunID:          "run-2026-06",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/spec-04-release-train/requirements.md",
				Grader:         "crucible-chaos",
				TimeoutSeconds: 3600,
			},
		},
		{
			name: "claude with dockyard-chaos seed_dir and prompt_file",
			req: model.RunRequest{
				RunID:          "run-2026-07",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/spec-05-brownfield/requirements.md",
				SeedDir:        "evals/specs/spec-05-brownfield/seed",
				PromptFile:     "evals/specs/spec-05-brownfield/prompt.md",
				Grader:         "dockyard-chaos",
				TimeoutSeconds: 3600,
			},
		},
		{
			name: "claude with relay-chaos",
			req: model.RunRequest{
				RunID:          "run-2026-08",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/spec-03-queue-coordinator/requirements.md",
				Grader:         "relay-chaos",
				TimeoutSeconds: 3600,
			},
		},
		{
			name: "claude with ledgerline-chaos seed_dir and prompt_file",
			req: model.RunRequest{
				RunID:          "run-2026-09",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/spec-06-feature-extension/requirements.md",
				SeedDir:        "evals/specs/spec-06-feature-extension/seed",
				PromptFile:     "evals/specs/spec-06-feature-extension/prompt.md",
				Grader:         "ledgerline-chaos",
				TimeoutSeconds: 3600,
			},
		},
		{
			name: "claude with anvil-grader seed_dir and prompt_file",
			req: model.RunRequest{
				RunID:          "run-2026-10",
				Engine:         "claude",
				Mode:           "control",
				Spec:           "evals/specs/spec-07-go-service/requirements.md",
				SeedDir:        "evals/specs/spec-07-go-service/seed",
				PromptFile:     "evals/specs/spec-07-go-service/prompt.md",
				Grader:         "anvil-grader",
				TimeoutSeconds: 3600,
			},
		},
		{
			name: "claude with beacon-chaos seed_dir and prompt_file",
			req: model.RunRequest{
				RunID:          "run-2026-11",
				Engine:         "claude",
				Mode:           "treatment",
				Spec:           "evals/specs/spec-08-coalesced-projections/requirements.md",
				SeedDir:        "evals/specs/spec-08-coalesced-projections/seed",
				PromptFile:     "evals/specs/spec-08-coalesced-projections/prompt.md",
				Grader:         "beacon-chaos",
				TimeoutSeconds: 3600,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.req.Validate(), "Validate()")
		})
	}
}

func TestRunRequestValidate_ValidSieve(t *testing.T) {
	t.Parallel()

	req := model.RunRequest{
		RunID:          "run-2026-12",
		Engine:         "claude",
		Mode:           "treatment",
		Spec:           "evals/specs/spec-09-work-queue/requirements.md",
		Grader:         "sieve-chaos",
		TimeoutSeconds: 3600,
	}
	require.NoError(t, req.Validate(), "Validate()")
}

func TestRunRequestValidate_Invalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		req  model.RunRequest
	}{
		{
			name: "run_id uppercase",
			req:  model.RunRequest{RunID: "Run-1", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "run_id trailing hyphen",
			req:  model.RunRequest{RunID: "run-1-", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "run_id too long",
			req:  model.RunRequest{RunID: "a12345678901234567890123456789012345678901", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "invalid engine",
			req:  model.RunRequest{RunID: "run-01", Engine: "bash", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "invalid mode",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "canary", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "model shell metacharacter",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Model: "claude;rm -rf /", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "spec leading slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "/evals/specs/pulse/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "spec traversal",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/../../etc/passwd", TimeoutSeconds: 600},
		},
		{
			name: "spec outside evals/specs",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/other/requirements.md", TimeoutSeconds: 600},
		},
		{
			name: "spec shell metacharacter",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/$(whoami).md", TimeoutSeconds: 600},
		},
		{
			name: "seed_dir leading slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", SeedDir: "/evals/specs/spec-05-brownfield/seed", TimeoutSeconds: 600},
		},
		{
			name: "seed_dir traversal",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", SeedDir: "evals/specs/../../etc", TimeoutSeconds: 600},
		},
		{
			name: "seed_dir outside evals/specs",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", SeedDir: "evals/other/seed", TimeoutSeconds: 600},
		},
		{
			name: "prompt_file leading slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", PromptFile: "/evals/specs/spec-05-brownfield/prompt.md", TimeoutSeconds: 600},
		},
		{
			name: "prompt_file traversal",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", PromptFile: "evals/specs/../../etc/passwd", TimeoutSeconds: 600},
		},
		{
			name: "prompt_file outside evals/specs",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/spec-05-brownfield/requirements.md", PromptFile: "evals/other/prompt.md", TimeoutSeconds: 600},
		},
		{
			name: "skill with slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", Skill: "../secrets", TimeoutSeconds: 600},
		},
		{
			name: "invalid grader",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", Grader: "sh", TimeoutSeconds: 600},
		},
		{
			name: "timeout below minimum",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 59},
		},
		{
			name: "timeout above maximum",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", TimeoutSeconds: 7201},
		},
		{
			name: "git_ref non-eval branch main",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "main", TimeoutSeconds: 600},
		},
		{
			name: "git_ref traversal",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "../evil", TimeoutSeconds: 600},
		},
		{
			name: "git_ref double dot in eval branch",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "eval/foo..bar", TimeoutSeconds: 600},
		},
		{
			name: "git_ref trailing slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "eval/foo/", TimeoutSeconds: 600},
		},
		{
			name: "git_ref double slash",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "eval/foo//bar", TimeoutSeconds: 600},
		},
		{
			name: "git_ref trailing dot",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "eval/foo.", TimeoutSeconds: 600},
		},
		{
			name: "git_ref flag injection",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "--repo=https://evil.example/repo.git", TimeoutSeconds: 600},
		},
		{
			name: "git_ref uppercase sha",
			req:  model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Spec: "evals/specs/pulse/requirements.md", GitRef: "0123456789ABCDEF0123456789ABCDEF01234567", TimeoutSeconds: 600},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Error(t, tc.req.Validate(), "Validate()")
		})
	}
}
