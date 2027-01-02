package discordutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSnowflake(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "empty", input: "", want: false},
		{name: "16 digits too short", input: "1234567890123456", want: false},
		{name: "17 digits", input: "12345678901234567", want: true},
		{name: "18 digits", input: "123456789012345678", want: true},
		{name: "20 digits", input: "12345678901234567890", want: true},
		{name: "21 digits too long", input: "123456789012345678901", want: false},
		{name: "single digit", input: "0", want: false},
		{name: "leading space not trimmed", input: " 123456789012345678", want: false},
		{name: "trailing newline not trimmed", input: "123456789012345678\n", want: false},
		{name: "letters", input: "12345678901234567a", want: false},
		{name: "negative sign", input: "-12345678901234567", want: false},
		{name: "non ascii digit", input: "١٢٣٤٥٦٧٨٩٠١٢٣٤٥٦٧٨", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsSnowflake(tc.input), "IsSnowflake(%q)", tc.input)
		})
	}
}

func TestNormalizeThreadID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "bare id", input: "123456789012345678", want: "123456789012345678"},
		{name: "padded id", input: "  123  ", want: "123"},
		{name: "discord prefix", input: "discord-123", want: "123"},
		{name: "channel prefix", input: "discord:123", want: "123"},
		{name: "last colon wins", input: "a:b: discord-456 ", want: "456"},
		{name: "trailing colon", input: "discord:", want: ""},
		{name: "prefix only stripped once", input: "discord-discord-7", want: "discord-7"},
		{name: "non numeric kept", input: "thread-abc", want: "thread-abc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeThreadID(tc.input), "NormalizeThreadID(%q)", tc.input)
		})
	}
}

func TestIsHeadlessSessionKey(t *testing.T) {
	t.Parallel()
	type testCase struct {
		name      string
		sessionID string
		expected  bool
	}
	tc := func(name, sessionID string, expected bool) testCase {
		return testCase{name: name, sessionID: sessionID, expected: expected}
	}
	tests := []testCase{
		tc("empty", "", false),
		tc("bare dispatch", "dispatch-123", true),
		tc("scoped dispatch", "pool:dispatch-123", true),
		tc("heartbeat", "heartbeat-abc", true),
		tc("worker prefix", "worker-xyz", true),
		tc("worker infix", "sub-worker-task", true),
		tc("regular snowflake", "123456789012345678", false),
		tc("regular channel", "general", false),
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, c.expected, IsHeadlessSessionKey(c.sessionID), "IsHeadlessSessionKey(%q)", c.sessionID)
		})
	}
}
