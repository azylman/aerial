package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const maxNumberInstructionsBytes = 64 * 1024

var numberInstructionsCloseTagRe = regexp.MustCompile(`(?i)</number_instructions>`)

var numberInstructionsCache = struct {
	mu      sync.Mutex
	entries map[string]string
}{
	entries: make(map[string]string),
}

// LoadNumberInstructions loads hot-reloaded per-number markdown instructions
// from dir for rawNumber, checking <E164>.md then <digits>.md. It enforces
// path confinement, regular-file checks, a 64 KiB read cap, closing-tag
// escaping, and in-memory torn-read fallback caching.
func LoadNumberInstructions(dir, rawNumber string) string {
	trimmedDir := strings.TrimSpace(dir)
	if trimmedDir == "" {
		return ""
	}
	cleanDir := filepath.Clean(trimmedDir)

	normNum, err := NormalizeE164(rawNumber)
	if err != nil {
		return ""
	}

	cacheKey := cleanDir + "\x00" + normNum
	candidates := []string{
		normNum + ".md",
		strings.TrimPrefix(normNum, "+") + ".md",
	}

	dirPrefix := cleanDir + string(filepath.Separator)
	foundRegular := false
	for _, name := range candidates {
		cleanTarget := filepath.Clean(filepath.Join(cleanDir, name))
		if !strings.HasPrefix(cleanTarget, dirPrefix) {
			continue
		}

		info, statErr := os.Stat(cleanTarget)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		foundRegular = true

		content, readErr := readNumberInstructionsFile(cleanTarget)
		if readErr != nil {
			continue
		}
		if content != "" {
			escaped := numberInstructionsCloseTagRe.ReplaceAllString(content, "&lt;/number_instructions&gt;")
			numberInstructionsCache.mu.Lock()
			numberInstructionsCache.entries[cacheKey] = escaped
			numberInstructionsCache.mu.Unlock()
			return escaped
		}

		// File exists but is empty (e.g. git-sync torn read): return cached content if available.
		numberInstructionsCache.mu.Lock()
		cached := numberInstructionsCache.entries[cacheKey]
		numberInstructionsCache.mu.Unlock()
		return cached
	}

	if !foundRegular {
		numberInstructionsCache.mu.Lock()
		delete(numberInstructionsCache.entries, cacheKey)
		numberInstructionsCache.mu.Unlock()
	}
	return ""
}

func readNumberInstructionsFile(path string) (content string, retErr error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	raw, err := io.ReadAll(io.LimitReader(f, maxNumberInstructionsBytes))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}
