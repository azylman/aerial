package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

const (
	innerTranscriptFilename = "trial-transcript.jsonl"
	hostTranscriptFilename  = "transcript.jsonl"
	targetSkillName         = "system-design-resilience"
)

type transcriptCandidate struct {
	path      string
	modTime   time.Time
	preferred bool
}

// engineTranscriptRoots returns the candidate session directories for the given engine.
func engineTranscriptRoots(engine, dataDir, runtimeHome string) []string {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case config.EngineAgy:
		return []string{
			filepath.Join(runtimeHome, ".gemini", "antigravity-cli", "brain"),
			filepath.Join(dataDir, "brain"),
		}
	case config.EngineClaude:
		return []string{
			filepath.Join(runtimeHome, ".claude", "projects"),
		}
	case config.EngineCodex:
		return []string{
			filepath.Join(dataDir, "codex", "sessions"),
			filepath.Join(runtimeHome, ".codex", "sessions"),
		}
	case config.EngineMuse:
		return []string{
			filepath.Join(runtimeHome, ".local", "share", "muse", "sessions"),
			filepath.Join(runtimeHome, ".config", "muse", "sessions"),
		}
	default:
		return nil
	}
}

// captureEngineTranscript locates the most recently modified non-empty .jsonl session
// transcript for engine under dataDir/runtimeHome, copies it to destPath, and reports
// whether targetSkillName was loaded in the transcript.
func captureEngineTranscript(engine, dataDir, runtimeHome, destPath string) (bool, bool, error) {
	roots := engineTranscriptRoots(engine, dataDir, runtimeHome)
	if len(roots) == 0 {
		return false, false, nil
	}

	preferTranscriptName := strings.ToLower(strings.TrimSpace(engine)) == config.EngineAgy
	best, found := findLatestTranscript(roots, preferTranscriptName)
	if !found {
		return false, false, nil
	}

	data, err := os.ReadFile(best.path)
	if err != nil {
		return false, false, fmt.Errorf("read transcript %s: %w", best.path, err)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return false, false, fmt.Errorf("create transcript dir: %w", err)
	}
	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return false, false, fmt.Errorf("write transcript %s: %w", destPath, err)
	}

	return true, detectSkillLoaded(data, targetSkillName), nil
}

func findLatestTranscript(roots []string, preferTranscriptName bool) (transcriptCandidate, bool) {
	visitedDirs := make(map[string]struct{})
	var best transcriptCandidate
	found := false

	for _, root := range roots {
		walkTranscriptRoot(root, visitedDirs, preferTranscriptName, &best, &found)
	}
	return best, found
}

func walkTranscriptRoot(root string, visitedDirs map[string]struct{}, preferTranscriptName bool, best *transcriptCandidate, found *bool) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return
	}
	if _, seen := visitedDirs[resolved]; seen {
		return
	}
	visitedDirs[resolved] = struct{}{}

	entries, err := os.ReadDir(resolved)
	if err != nil {
		return
	}
	for _, entry := range entries {
		entryPath := filepath.Join(resolved, entry.Name())
		if entry.Type()&os.ModeSymlink != 0 {
			handleTranscriptSymlink(entryPath, visitedDirs, preferTranscriptName, best, found)
			continue
		}
		if entry.IsDir() {
			walkTranscriptRoot(entryPath, visitedDirs, preferTranscriptName, best, found)
			continue
		}
		if fileInfo, infoErr := entry.Info(); infoErr == nil {
			considerTranscriptFile(entryPath, fileInfo, preferTranscriptName, best, found)
		}
	}
}

func handleTranscriptSymlink(path string, visitedDirs map[string]struct{}, preferTranscriptName bool, best *transcriptCandidate, found *bool) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return
	}
	if targetInfo.IsDir() {
		walkTranscriptRoot(target, visitedDirs, preferTranscriptName, best, found)
		return
	}
	considerTranscriptFile(target, targetInfo, preferTranscriptName, best, found)
}

func considerTranscriptFile(path string, info fs.FileInfo, preferTranscriptName bool, best *transcriptCandidate, found *bool) {
	if !strings.HasSuffix(strings.ToLower(info.Name()), ".jsonl") || info.Size() == 0 {
		return
	}
	cand := transcriptCandidate{
		path:      path,
		modTime:   info.ModTime(),
		preferred: preferTranscriptName && strings.EqualFold(info.Name(), "transcript.jsonl"),
	}
	if !*found || isBetterCandidate(cand, *best) {
		*best = cand
		*found = true
	}
}

func isBetterCandidate(a, b transcriptCandidate) bool {
	if a.preferred != b.preferred {
		return a.preferred
	}
	if !a.modTime.Equal(b.modTime) {
		return a.modTime.After(b.modTime)
	}
	return a.path < b.path
}

// detectSkillLoaded reports whether content references both skillName and SKILL.md
// (case-insensitive), indicating the agent loaded or read the target skill.
func detectSkillLoaded(content []byte, skillName string) bool {
	needle := strings.ToLower(strings.TrimSpace(skillName))
	if needle == "" || len(content) == 0 {
		return false
	}
	lower := strings.ToLower(string(content))
	return strings.Contains(lower, needle) && strings.Contains(lower, "skill.md")
}

// moveTranscriptArtifact moves srcPath to dstPath, falling back to copy+remove if
// os.Rename fails (e.g. across filesystems). Returns (false, nil) when srcPath does not exist.
func moveTranscriptArtifact(srcPath, dstPath string) (bool, error) {
	if _, err := os.Stat(srcPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat transcript %s: %w", srcPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return false, fmt.Errorf("create transcript output dir: %w", err)
	}
	if err := os.Rename(srcPath, dstPath); err == nil {
		return true, nil
	}
	return copyAndRemoveTranscript(srcPath, dstPath)
}

func copyAndRemoveTranscript(srcPath, dstPath string) (bool, error) {
	if err := copyFile(srcPath, dstPath, 0o644); err != nil {
		return false, fmt.Errorf("copy transcript to %s: %w", dstPath, err)
	}
	if err := os.Remove(srcPath); err != nil {
		return false, fmt.Errorf("remove workspace transcript %s: %w", srcPath, err)
	}
	return true, nil
}
