package prwire

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPRObjectKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		repo     string
		prNumber int
		want     string
	}{
		{name: "qualified repo", repo: "acme/aerial", prNumber: 42, want: "acme/aerial#42"},
		{name: "spaces trimmed", repo: "  acme/aerial  ", prNumber: 7, want: "acme/aerial#7"},
		{name: "zero pr", repo: "acme/aerial", prNumber: 0, want: "acme/aerial#0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, PRObjectKey(tc.repo, tc.prNumber), "PRObjectKey(%q, %d)", tc.repo, tc.prNumber)
		})
	}
}

func TestRepoObjectKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		repo string
		want string
	}{
		{name: "qualified repo", repo: "acme/aerial", want: "acme/aerial"},
		{name: "spaces trimmed", repo: " acme/aerial ", want: "acme/aerial"},
		{name: "empty", repo: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, RepoObjectKey(tc.repo), "RepoObjectKey(%q)", tc.repo)
		})
	}
}
