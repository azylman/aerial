package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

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

// captureEngineTranscript locates all non-empty .jsonl session transcripts for
// engine under dataDir/runtimeHome, combines them in chronological order
// (preferring transcript.jsonl files for agy), writes the combined transcript to
// destPath without following symlinks, and reports whether skillName was
// loaded in any session transcript from the trial.
func captureEngineTranscript(engine, dataDir, runtimeHome, destPath, skillName string) (bool, bool, error) {
	skillName = resolveSkillName(skillName)
	roots := engineTranscriptRoots(engine, dataDir, runtimeHome)
	if len(roots) == 0 {
		return false, false, nil
	}

	preferTranscriptName := strings.ToLower(strings.TrimSpace(engine)) == config.EngineAgy
	candidates, best, found := findTranscriptCandidates(roots, preferTranscriptName)
	if !found {
		return false, false, nil
	}

	var toWrite []transcriptCandidate
	if preferTranscriptName && best.preferred {
		for _, c := range candidates {
			if c.preferred {
				toWrite = append(toWrite, c)
			}
		}
	} else {
		toWrite = append(toWrite, candidates...)
	}
	slices.SortFunc(toWrite, compareTranscriptCandidates)

	var combined bytes.Buffer
	for i, c := range toWrite {
		chunk, rErr := os.ReadFile(c.path)
		if rErr != nil {
			return false, false, oops.In(errDomain).Errorf("read transcript %s: %w", c.path, rErr)
		}
		if i > 0 && combined.Len() > 0 && !bytes.HasSuffix(combined.Bytes(), []byte("\n")) {
			combined.WriteByte('\n')
		}
		combined.Write(chunk)
	}
	if err := writeFileNoFollow(destPath, combined.Bytes(), 0o644); err != nil {
		return false, false, err
	}

	skillLoaded := detectSkillLoaded(combined.Bytes(), skillName)
	if !skillLoaded && len(toWrite) < len(candidates) {
		for _, cand := range candidates {
			if extra, rErr := os.ReadFile(cand.path); rErr == nil && detectSkillLoaded(extra, skillName) {
				skillLoaded = true
				break
			}
		}
	}

	return true, skillLoaded, nil
}

func compareTranscriptCandidates(a, b transcriptCandidate) int {
	if cmp := a.modTime.Compare(b.modTime); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.path, b.path)
}

func writeFileNoFollow(destPath string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return oops.In(errDomain).Errorf("create transcript dir: %w", err)
	}
	if err := os.Remove(destPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return oops.In(errDomain).Errorf("remove existing transcript %s: %w", destPath, err)
	}
	f, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return oops.In(errDomain).Errorf("create transcript %s: %w", destPath, err)
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return oops.In(errDomain).Errorf("write transcript %s: %w", destPath, err)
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

type extractedToolCall struct {
	name string
	args string
}

// detectSkillLoaded reports whether any tool-call or skill-invocation JSONL record in
// content reads skillName/SKILL.md (including shell loops over /SKILL.md) or natively
// invokes skillName via skill/read_skill (case-insensitive).
func detectSkillLoaded(content []byte, skillName string) bool {
	lowerSkill := strings.ToLower(strings.TrimSpace(skillName))
	if lowerSkill == "" {
		return false
	}
	quotedSkill := `"` + lowerSkill + `"`

	for line := range strings.SplitSeq(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		for _, call := range extractToolCalls([]byte(trimmed)) {
			lowerArgs := strings.ToLower(call.args)
			if strings.Contains(lowerArgs, lowerSkill) && strings.Contains(lowerArgs, "/skill.md") {
				return true
			}
			toolName := strings.TrimSpace(call.name)
			if (strings.EqualFold(toolName, "skill") || strings.EqualFold(toolName, "read_skill")) && strings.Contains(lowerArgs, quotedSkill) {
				return true
			}
		}
	}
	return false
}

func decodeRawArgs(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var s string
	if trimmed[0] == '"' && json.Unmarshal(trimmed, &s) == nil {
		return s
	}
	return string(trimmed)
}

func extractToolCalls(line []byte) []extractedToolCall {
	var rec struct {
		Type      string `json:"type"`
		ToolCalls []struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Args      json.RawMessage `json:"args"`
			Input     json.RawMessage `json:"input"`
		} `json:"tool_calls"`
		Message struct {
			Content []struct {
				Type  string          `json:"type"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		} `json:"message"`
		PayloadType string `json:"payload_type"`
		Payload     struct {
			Type      string          `json:"type"`
			Kind      string          `json:"kind"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Input     json.RawMessage `json:"input"`
			Command   json.RawMessage `json:"command"`
			Cmd       json.RawMessage `json:"cmd"`
			Event     struct {
				Kind      string `json:"kind"`
				ToolCalls []struct {
					Name      string          `json:"name"`
					Args      json.RawMessage `json:"args"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"tool_calls"`
			} `json:"event"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &rec); err != nil {
		return nil
	}

	var calls []extractedToolCall

	// Agy PLANNER_RESPONSE tool_calls.
	for _, tc := range rec.ToolCalls {
		args := firstNonEmptyRaw(tc.Arguments, tc.Args, tc.Input)
		calls = append(calls, extractedToolCall{name: tc.Name, args: decodeRawArgs(args)})
	}

	// Claude assistant message.content[] tool_use blocks.
	for _, b := range rec.Message.Content {
		if b.Type == "tool_use" {
			calls = append(calls, extractedToolCall{name: b.Name, args: decodeRawArgs(b.Input)})
		}
	}

	// Codex response_item payload tool calls.
	if rec.Type == "response_item" {
		switch rec.Payload.Type {
		case "function_call":
			calls = append(calls, extractedToolCall{
				name: rec.Payload.Name,
				args: decodeRawArgs(firstNonEmptyRaw(rec.Payload.Arguments, rec.Payload.Input)),
			})
		case "custom_tool_call":
			calls = append(calls, extractedToolCall{
				name: rec.Payload.Name,
				args: decodeRawArgs(firstNonEmptyRaw(rec.Payload.Input, rec.Payload.Arguments)),
			})
		case "local_shell_call":
			calls = append(calls, extractedToolCall{
				name: "local_shell_call",
				args: decodeRawArgs(firstNonEmptyRaw(rec.Payload.Command, rec.Payload.Cmd, rec.Payload.Arguments, rec.Payload.Input)),
			})
		}
	}

	// Muse runtime.session run assistant_tool_calls_committed events.
	if rec.PayloadType == "runtime.session" && rec.Payload.Kind == "run" && rec.Payload.Event.Kind == "assistant_tool_calls_committed" {
		for _, tc := range rec.Payload.Event.ToolCalls {
			calls = append(calls, extractedToolCall{
				name: tc.Name,
				args: decodeRawArgs(firstNonEmptyRaw(tc.Args, tc.Arguments)),
			})
		}
	}

	return calls
}

func firstNonEmptyRaw(vals ...json.RawMessage) json.RawMessage {
	for _, v := range vals {
		if len(bytes.TrimSpace(v)) > 0 {
			return v
		}
	}
	return nil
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
		return false, oops.In(errDomain).Errorf("lstat transcript %s: %w", srcPath, err)
	}
	if !info.Mode().IsRegular() {
		return false, oops.In(errDomain).Errorf("refusing to promote non-regular transcript %s (mode %s)", srcPath, info.Mode())
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return false, oops.In(errDomain).Errorf("create transcript output dir: %w", err)
	}
	if err := os.Rename(srcPath, dstPath); err == nil {
		return true, nil
	}
	return copyAndRemoveTranscript(srcPath, dstPath)
}

func copyAndRemoveTranscript(srcPath, dstPath string) (bool, error) {
	if err := copyFile(srcPath, dstPath, 0o644); err != nil {
		return false, oops.In(errDomain).Errorf("copy transcript to %s: %w", dstPath, err)
	}
	if err := os.Remove(srcPath); err != nil {
		return false, oops.In(errDomain).Errorf("remove workspace transcript %s: %w", srcPath, err)
	}
	return true, nil
}
