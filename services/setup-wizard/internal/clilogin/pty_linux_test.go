//go:build linux

package clilogin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenPTYAt_Errors(t *testing.T) {
	t.Parallel()

	_, _, err := openPTYAt(filepath.Join(t.TempDir(), "missing-ptmx"), "/dev/pts")
	require.Error(t, err)

	regPath := filepath.Join(t.TempDir(), "not-a-pty")
	require.NoError(t, os.WriteFile(regPath, nil, 0o600))
	_, _, err = openPTYAt(regPath, "/dev/pts")
	require.Error(t, err)

	if _, statErr := os.Stat("/dev/ptmx"); statErr == nil {
		_, _, err = openPTYAt("/dev/ptmx", filepath.Join(t.TempDir(), "missing-pts"))
		require.Error(t, err)
	}
}
