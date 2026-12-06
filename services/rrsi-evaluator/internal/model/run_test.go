package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

func validRequest() model.RunRequest {
	return model.RunRequest{
		RunID:          "run-01",
		Engine:         "claude",
		Mode:           "treatment",
		Domain:         "system-design-resilience/pulse",
		TimeoutSeconds: 600,
	}
}

func TestValidateRunID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{name: "simple", id: "run-01"},
		{name: "single char", id: "a"},
		{name: "empty", id: "", wantErr: true},
		{name: "uppercase", id: "Run-01", wantErr: true},
		{name: "trailing dash", id: "run-01-", wantErr: true},
		{name: "too long", id: strings.Repeat("a", 42), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := model.ValidateRunID(tc.id)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateDomain(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		domain  string
		wantErr bool
	}{
		{name: "valid sdr pulse", domain: "system-design-resilience/pulse"},
		{name: "valid writing-go anvil", domain: "writing-go/anvil"},
		{name: "empty", domain: "", wantErr: true},
		{name: "missing slash", domain: "pulse", wantErr: true},
		{name: "traversal", domain: "system-design-resilience/../pulse", wantErr: true},
		{name: "extra segment", domain: "a/b/c", wantErr: true},
		{name: "uppercase", domain: "System/pulse", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := model.ValidateDomain(tc.domain)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateGitRef(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ref     string
		wantErr bool
	}{
		{name: "empty", ref: ""},
		{name: "main", ref: "main"},
		{name: "eval branch", ref: "eval/cand-1"},
		{name: "rrsi branch", ref: "rrsi/round-2"},
		{name: "40 char sha", ref: "0123456789abcdef0123456789abcdef01234567"},
		{name: "arbitrary branch rejected", ref: "feat/other", wantErr: true},
		{name: "traversal rejected", ref: "rrsi/a..b", wantErr: true},
		{name: "double slash rejected", ref: "rrsi/a//b", wantErr: true},
		{name: "trailing slash rejected", ref: "rrsi/a/", wantErr: true},
		{name: "trailing dot rejected", ref: "rrsi/a.", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := model.ValidateGitRef(tc.ref)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateRunnerImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		image   string
		wantErr bool
	}{
		{name: "empty allowed", image: ""},
		{name: "ghcr image with tag", image: "ghcr.io/azylman/aerial-rrsi-domains-trial:latest"},
		{name: "arbitrary registry with port and tag", image: "localhost:5000/team/custom-trial:v1.2.3"},
		{name: "digest pinned", image: "ghcr.io/org/repo@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{name: "tag and digest", image: "docker.io/library/ubuntu:24.04@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{name: "whitespace rejected", image: "ghcr.io/org/repo:latest --evil", wantErr: true},
		{name: "shell metachar rejected", image: "ghcr.io/org/repo:latest;rm", wantErr: true},
		{name: "traversal rejected", image: "ghcr.io/org/../repo:latest", wantErr: true},
		{name: "double slash rejected", image: "ghcr.io//org/repo:latest", wantErr: true},
		{name: "too long rejected", image: "ghcr.io/org/" + strings.Repeat("a", 512), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := model.ValidateRunnerImage(tc.image)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			err = model.ValidateDomainImage(tc.image)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestRunRequest_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		req     model.RunRequest
		wantErr string
	}{
		{
			name: "valid minimal",
			req:  validRequest(),
		},
		{
			name: "valid full",
			req: model.RunRequest{
				RunID:          "run-02",
				Engine:         "agy",
				Mode:           "control",
				Model:          "gemini-2.5-pro",
				Domain:         "writing-go/anvil",
				DomainsRef:     "main",
				DomainImage:    "ghcr.io/azylman/rrsi-domain-writing-go-anvil:latest",
				RunnerImage:    "ghcr.io/azylman/aerial-rrsi-domains-trial:latest",
				GitRef:         "rrsi/cand-1",
				TimeoutSeconds: 1800,
			},
		},
		{
			name:    "invalid run_id",
			req:     model.RunRequest{RunID: "BAD", Engine: "claude", Mode: "treatment", Domain: "a/b", TimeoutSeconds: 600},
			wantErr: "invalid run_id",
		},
		{
			name:    "invalid engine",
			req:     model.RunRequest{RunID: "run-01", Engine: "unknown", Mode: "treatment", Domain: "a/b", TimeoutSeconds: 600},
			wantErr: "invalid engine",
		},
		{
			name:    "invalid mode",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "fast", Domain: "a/b", TimeoutSeconds: 600},
			wantErr: "invalid mode",
		},
		{
			name:    "invalid model traversal",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Model: "a..b", Domain: "a/b", TimeoutSeconds: 600},
			wantErr: "invalid model",
		},
		{
			name:    "invalid domain",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "../bad", TimeoutSeconds: 600},
			wantErr: "invalid domain",
		},
		{
			name:    "invalid domains_ref",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", DomainsRef: "feat/bad", TimeoutSeconds: 600},
			wantErr: "invalid domains_ref",
		},
		{
			name:    "invalid domain_image",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", DomainImage: "bad image", TimeoutSeconds: 600},
			wantErr: "invalid domain_image",
		},
		{
			name:    "invalid runner_image",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", RunnerImage: "bad image", TimeoutSeconds: 600},
			wantErr: "invalid runner_image",
		},
		{
			name:    "invalid git_ref",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", GitRef: "feat/bad", TimeoutSeconds: 600},
			wantErr: "invalid git_ref",
		},
		{
			name:    "timeout too low",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", TimeoutSeconds: 10},
			wantErr: "invalid timeout_seconds",
		},
		{
			name:    "timeout too high",
			req:     model.RunRequest{RunID: "run-01", Engine: "claude", Mode: "treatment", Domain: "a/b", TimeoutSeconds: 99999},
			wantErr: "invalid timeout_seconds",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.req.Validate()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
