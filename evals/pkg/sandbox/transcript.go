package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

	toWrite := []transcriptCandidate{best}
	if preferTranscriptName && best.preferred {
		var preferred []transcriptCandidate
		for _, c := range candidates {
			if c.preferred {
				preferred = append(preferred, c)
			}
		}
		slices.SortFunc(preferred, func(a, b transcriptCandidate) int {
			if cmp := a.modTime.Compare(b.modTime); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.path, b.path)
		})
		toWrite = preferred
	}

	var combined bytes.Buffer
	for i, c := range toWrite {
		chunk, rErr := os.ReadFile(c.path)
		if rErr != nil {
			return false, false, fmt.Errorf("read transcript %s: %w", c.path, rErr)
		}
		if i > 0 && combined.Len() > 0 && !bytes.HasSuffix(combined.Bytes(), []byte("\n")) {
			combined.WriteByte('\n')
		}
		combined.Write(chunk)
	}
	if err := writeFileNoFollow(destPath, combined.Bytes(), 0o644); err != nil {
		return false, false, err
	}

	skillLoaded := detectSkillLoaded(combined.Bytes(), targetSkillName)
	if !skillLoaded {
		for _, cand := range candidates {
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

// detectSkillLoaded reports whether any tool-call or skill-invocation JSONL record in
// content reads skillName/SKILL.md or natively invokes skillName (case-insensitive).
func detectSkillLoaded(content []byte, skillName string) bool {
	lowerSkill := strings.ToLower(skillName)
	skillPath := lowerSkill + "/skill.md"
	quotedSkill := `"` + lowerSkill + `"`

	for line := range strings.SplitSeq(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
			continue
		}
		if !isToolCallRecord(obj) {
			continue
		}
		lowerLine := strings.ToLower(trimmed)
		if strings.Contains(lowerLine, skillPath) {
			return true
		}
		if strings.Contains(lowerLine, `"skill"`) && strings.Contains(lowerLine, quotedSkill) {
			return true
		}
	}
	return false
}

func isToolCallRecord(obj map[string]any) bool {
	for _, key := range []string{"tool", "tool_calls", "tool_use", "function_call", "tool_name"} {
		if _, ok := obj[key]; ok {
			return true
		}
	}
	if typ, ok := obj["type"].(string); ok {
		lowerType := strings.ToLower(typ)
		if strings.Contains(lowerType, "tool") || strings.Contains(lowerType, "function") || strings.Contains(lowerType, "skill") {
			return true
		}
	}
	if blocks, ok := obj["content"].([]any); ok {
		for _, block := range blocks {
			if m, ok := block.(map[string]any); ok {
				if isToolCallRecord(m) {
					return true
				}
			}
		}
	}
	return false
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
