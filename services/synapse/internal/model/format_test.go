package model

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDedupeTrimmedStrings(t *testing.T) {
	t.Parallel()
	in := []string{" a ", "b", "a", "", "  ", "c", "b "}
	want := []string{"a", "b", "c"}
	got := DedupeTrimmedStrings(in)
	require.Equal(t, want, got, "DedupeTrimmedStrings(%v)", in)
}

func TestCleanRepoName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in    string
		clean string
	}{
		{"aerial", "aerial"},
		{" acme/aerial ", "aerial"},
		{"other/repo", "repo"},
		{"", ""},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.clean, CleanRepoName(tc.in), "CleanRepoName(%q)", tc.in)
		})
	}
}

func TestDiscordValidationHelpers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		id          string
		norm        string
		isHeadless  bool
		isSnowflake bool
		isChannel   bool
	}{
		{"123456789012345678", "123456789012345678", false, true, true},
		{"discord-123456789012345678", "123456789012345678", false, false, true},
		{"pool:discord-123456789012345678", "123456789012345678", false, false, false},
		{"dispatch-abc-123", "dispatch-abc-123", true, false, true},
		{"heartbeat-daily", "heartbeat-daily", true, false, true},
		{"worker-0", "worker-0", true, false, true},
		{"discord:medium-worker-0", "medium-worker-0", true, false, false},
		{"general", "general", false, false, true},
		{"#general-chat", "#general-chat", false, false, true},
		{"invalid channel name with spaces", "invalid channel name with spaces", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.norm, NormalizeDiscordTargetID(tc.id), "NormalizeDiscordTargetID(%q)", tc.id)
			assert.Equal(t, tc.isHeadless, IsHeadlessSessionKey(tc.id), "IsHeadlessSessionKey(%q)", tc.id)
			assert.Equal(t, tc.isSnowflake, IsValidDiscordSnowflake(tc.id), "IsValidDiscordSnowflake(%q)", tc.id)
			assert.Equal(t, tc.isChannel, IsValidDiscordChannel(tc.id), "IsValidDiscordChannel(%q)", tc.id)
		})
	}
}

func TestIs4xxClientError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("request failed with status 404"), true},
		{errors.New("server error status 500"), false},
		{errors.New("invalid discord snowflake provided"), true},
		{errors.New("generic error"), false},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprint(tc.err), func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, Is4xxClientError(tc.err), "Is4xxClientError(%v)", tc.err)
		})
	}
}

func TestRandomNonce(t *testing.T) {
	t.Parallel()
	n1 := RandomNonce()
	n2 := RandomNonce()
	require.NotEmpty(t, n1, "RandomNonce()")
	require.NotEmpty(t, n2, "RandomNonce()")
	require.NotEqual(t, n1, n2, "RandomNonce() returned non-unique nonces")
}
