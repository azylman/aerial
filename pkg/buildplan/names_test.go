package buildplan

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestServiceNamesCallThrough exercises exported helpers consumed by sibling service modules
// to satisfy deadcode analysis until later chunks inline the canonical constants.
func TestServiceNamesCallThrough(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		agent string
	}{
		{"empty agent", ""},
		{"named agent", "some-agent"},
		{"other agent", "other-agent"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, "Build", BuildServiceName(tc.agent))
			require.Equal(t, "BuildRouter", BuildRouterServiceName(tc.agent))
		})
	}
}
