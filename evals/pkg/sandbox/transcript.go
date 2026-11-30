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
// transcript for engine under dataDir/runtimeHome, copies it to destPath without
// following symlinks, and reports whether targetSkillName was loaded in any session
// transcript from the trial.
func captureEngineTranscript(engine, dataDir, runtimeHome, destPath string) (bool, bool, error) {
	roots := engineTranscriptRoots(engine, dataDir, runtimeHome)
	if len(roots) == 0 {
		return false, false, nil
	}

	preferTranscriptName := strings.ToLower(strings.TrimSpace(engine)) == config.EngineAgy
	candidates, best, found := findTranscriptCandidates(roots, preferTranscriptName)
	if !found {
		return false, false, nil
	}

	data, err := os.ReadFile(best.path)
	if err != nil {
		return false, false, fmt.Errorf("read transcript %s: %w", best.path, err)
	}
	if err := writeFileNoFollow(destPath, data, 0o644); err != nil {
		return false, false, err
	}

	skillLoaded := detectSkillLoaded(data, targetSkillName)
	if !skillLoaded {
		for _, cand := range candidates {
			if cand.path == best.path {
				continue
			}
			if extra, rErr := os.ReadFile(cand.path); rErr == nil && detectSkillLoaded(extra, targetSkillName) {
				skillLoaded = true
				break
			}
		}
	}

	return true, skillLoaded, nil
}

func writeFileNoFollow(destPath string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("create transcript dir: %w", err)
	}
	if err := os.Remove(destPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove existing transcript %s: %w", destPath, err)
	}
	f, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create transcript %s: %w", destPath, err)
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write transcript %s: %w", destPath, err)
	}
	return nil
}

func findTranscriptCandidates(roots []string, preferTranscriptName bool) ([]transcriptCandidate, transcriptCandidate, bool) {
	visitedDirs := make(map[string]struct{})
	var candidates []transcriptCandidate
	var best transcriptCandidate
	found := false

	for _, root := range roots {
		walkTranscriptRoot(root, visitedDirs, preferTranscriptName, &candidates, &best, &found)
	}
	return candidates, best, found
}

func walkTranscriptRoot(root string, visitedDirs map[string]struct{}, preferTranscriptName bool, candidates *[]transcriptCandidate, best *transcriptCandidate, found *bool) {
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
			handleTranscriptSymlink(entryPath, visitedDirs, preferTranscriptName, candidates, best, found)
			continue
		}
		if entry.IsDir() {
			walkTranscriptRoot(entryPath, visitedDirs, preferTranscriptName, candidates, best, found)
			continue
		}
		if fileInfo, infoErr := entry.Info(); infoErr == nil {
			considerTranscriptFile(entryPath, fileInfo, preferTranscriptName, candidates, best, found)
		}
	}
}

func handleTranscriptSymlink(path string, visitedDirs map[string]struct{}, preferTranscriptName bool, candidates *[]transcriptCandidate, best *transcriptCandidate, found *bool) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return
	}
	if targetInfo.IsDir() {
		walkTranscriptRoot(target, visitedDirs, preferTranscriptName, candidates, best, found)
		return
	}
	considerTranscriptFile(target, targetInfo, preferTranscriptName, candidates, best, found)
}

func considerTranscriptFile(path string, info fs.FileInfo, preferTranscriptName bool, candidates *[]transcriptCandidate, best *transcriptCandidate, found *bool) {
	if !strings.HasSuffix(strings.ToLower(info.Name()), ".jsonl") || info.Size() == 0 {
		return
	}
	cand := transcriptCandidate{
		path:      path,
		modTime:   info.ModTime(),
		preferred: preferTranscriptName && strings.EqualFold(info.Name(), "transcript.jsonl"),
	}
	*candidates = append(*candidates, cand)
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
	lower := strings.ToLower(string(content))
	return strings.Contains(lower, strings.ToLower(skillName)) && strings.Contains(lower, "skill.md")
}

// moveTranscriptArtifact moves a regular file from srcPath to dstPath, rejecting
// symlinks or non-regular files and falling back to copy+remove if os.Rename fails.
// Returns (false, nil) when srcPath does not exist.
func moveTranscriptArtifact(srcPath, dstPath string) (bool, error) {
	info, err := os.Lstat(srcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("lstat transcript %s: %w", srcPath, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("refusing to promote non-regular transcript %s (mode %s)", srcPath, info.Mode())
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
