package httpkit

import (
	"os"
	"strings"
)

// ResolveConfigPathWithLocal resolves the configuration file path.
// 1. Checks strings.TrimSpace(os.Getenv(envKey)) (defaults envKey to "CONFIG_PATH" if empty).
// 2. If localPath != "", checks os.Stat(localPath) and returns localPath if err == nil && fi.Size() > 0.
// 3. Iterates fallbackPaths and returns the first path where os.Stat(p) succeeds.
// 4. If none exist on disk, returns fallbackPaths[0] (or "" if fallbackPaths is empty).
func ResolveConfigPathWithLocal(envKey, localPath string, fallbackPaths ...string) string {
	key := strings.TrimSpace(envKey)
	if key == "" {
		key = "CONFIG_PATH"
	}
	if env := strings.TrimSpace(os.Getenv(key)); env != "" {
		return env
	}
	if localPath != "" {
		if fi, err := os.Stat(localPath); err == nil && fi.Size() > 0 {
			return localPath
		}
	}
	for _, p := range fallbackPaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if len(fallbackPaths) > 0 {
		return fallbackPaths[0]
	}
	return ""
}
