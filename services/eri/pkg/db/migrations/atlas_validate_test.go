package migrations_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAtlasValidate(t *testing.T) {
	t.Parallel()

	var wsRoot string
	if srcDir := os.Getenv("TEST_SRCDIR"); srcDir != "" {
		ws := os.Getenv("TEST_WORKSPACE")
		if ws == "" {
			ws = "_main"
		}
		wsRoot = filepath.Join(srcDir, ws)
	}

	atlasBin := os.Getenv("ATLAS_BIN")
	if atlasBin == "" {
		atlasBin = "atlas"
	} else if !filepath.IsAbs(atlasBin) && wsRoot != "" {
		atlasBin = filepath.Join(wsRoot, atlasBin)
	}

	dbDir := ".."
	if wsRoot != "" {
		dbDir = filepath.Join(wsRoot, "services", "eri", "pkg", "db")
	}

	cmd := exec.CommandContext(t.Context(), atlasBin, "migrate", "validate", "--dir", "file://migrations")
	cmd.Dir = dbDir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "atlas migrate validate failed:\n%s", string(out))
}
