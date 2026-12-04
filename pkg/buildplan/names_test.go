package buildplan

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestServiceNamesCallThrough exercises the canonical service name helpers
// consumed by sibling service modules.
func TestServiceNamesCallThrough(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Build", BuildServiceName())
	require.Equal(t, "BuildRouter", BuildRouterServiceName())
}
