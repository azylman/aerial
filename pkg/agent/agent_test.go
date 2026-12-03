package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClean(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "whitespace only", input: "   ", want: ""},
		{name: "mixed case trimmed", input: "  Alpha ", want: "alpha"},
		{name: "unsafe chars kept", input: "Foo Bar", want: "foo bar"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, Clean(tc.input), "Clean(%q)", tc.input)
		})
	}
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty stays empty", input: "", want: ""},
		{name: "whitespace stays empty", input: " \t ", want: ""},
		{name: "default", input: "aerial", want: "aerial"},
		{name: "mixed case lowercases", input: " AlPha ", want: "alpha"},
		{name: "digits dash underscore", input: "agent_2-b", want: "agent_2-b"},
		{name: "space falls back to default", input: "Foo Bar", want: "aerial"},
		{name: "slash falls back to default", input: "a/b", want: "aerial"},
		{name: "non ascii falls back to default", input: "ägent", want: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, Normalize(tc.input), "Normalize(%q)", tc.input)
		})
	}
}

func TestScopedServiceName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		base  string
		agent string
		want  string
	}{
		{name: "empty agent", base: "ThreadSession", agent: "", want: "ThreadSession"},
		{name: "default agent", base: "ThreadSession", agent: "aerial", want: "ThreadSession"},
		{name: "default agent mixed case", base: "DispatchSession", agent: " Aerial ", want: "DispatchSession"},
		{name: "named agent", base: "DispatchSession", agent: "Beta", want: "DispatchSession-beta"},
		{name: "unsafe agent routes to default", base: "ThreadSession", agent: "bad name", want: "ThreadSession"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ScopedServiceName(tc.base, tc.agent), "ScopedServiceName(%q, %q)", tc.base, tc.agent)
		})
	}
}
