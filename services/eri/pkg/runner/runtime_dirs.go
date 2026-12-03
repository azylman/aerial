package runner

import (
	"log"
	"os"
	"path/filepath"

	"github.com/samber/oops"
)

var lchownRuntimePath = os.Lchown

func rejectSymlinkDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return oops.In(errDomain).Wrapf(err, "failed to lstat runtime dir %q", path)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return oops.In(errDomain).Errorf("refusing symlink runtime dir %q", path)
	}
	return nil
}

func ensureRuntimeDirs(home string) (string, error) {
	geminiDir := filepath.Join(home, ".gemini")
	turnEnvDir := filepath.Join(geminiDir, "turn_env")
	dirs := []string{home, geminiDir, turnEnvDir}
	for _, dir := range dirs {
		if err := rejectSymlinkDir(dir); err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "failed to create runtime home directory %q", dir)
		}
	}
	if getEuid() == 0 {
		for _, dir := range dirs {
			if err := rejectSymlinkDir(dir); err != nil {
				return "", err
			}
			if err := lchownRuntimePath(dir, 1000, 1000); err != nil {
				log.Printf("[UnifiedProcessPool] Warning: failed chowning runtime dir %q: %v", dir, err)
			}
		}
	}
	return turnEnvDir, nil
}
