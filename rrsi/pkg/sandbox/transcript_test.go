package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

func TestDetectSkillLoaded(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		content   string
		skillName string
		want      bool
	}{
		{
			name:      "agy planner response tool_calls reads target SKILL.md",
			content:   `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"/share/aerial/.agents/skills/discord/system-design-resilience/SKILL.md"}}]}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "claude nested assistant message tool_use reads SKILL.md case-insensitively",
			content:   `{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"plan"},{"type":"tool_use","name":"Read","input":{"file_path":"/skills/SYSTEM-DESIGN-RESILIENCE/skill.md"}}]}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "claude nested assistant message native Skill invocation",
			content:   `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Skill","input":{"skill":"system-design-resilience"}}]}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "codex response_item function_call reads target SKILL.md",
			content:   `{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"cmd\":\"cat /skills/system-design-resilience/SKILL.md\"}"}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "codex response_item custom_tool_call reads target SKILL.md",
			content:   `{"type":"response_item","payload":{"type":"custom_tool_call","name":"read_file","input":"/skills/system-design-resilience/SKILL.md"}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "codex response_item local_shell_call reads target SKILL.md",
			content:   `{"type":"response_item","payload":{"type":"local_shell_call","command":"cat /skills/system-design-resilience/SKILL.md"}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "muse assistant_tool_calls_committed reads target SKILL.md",
			content:   `{"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"read_file","args":{"path":"/skills/system-design-resilience/SKILL.md"}}]}}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "muse assistant_tool_calls_committed native read_skill invocation",
			content:   `{"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"read_skill","args":{"name":"system-design-resilience"}}]}}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "codex response_item custom_tool_call shell loop reads SKILL.md",
			content:   `{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec_command","input":"for s in golang-safety system-design-resilience; do head -65 /share/aerial/.agents/skills/discord/$s/SKILL.md; done"}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "agy planner response with unrelated tool call and sibling text mentioning SKILL.md",
			content:   `{"type":"PLANNER_RESPONSE","thinking":"maybe read system-design-resilience/SKILL.md","content":"skipping system-design-resilience/SKILL.md","tool_calls":[{"name":"read_file","arguments":{"Path":"/workspace/main.go"}}]}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "claude tool_result mentioning target SKILL.md is not a tool call",
			content:   `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu-1","content":"/skills/system-design-resilience/SKILL.md"}]}}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "codex function_call_output mentioning target SKILL.md is not a tool call",
			content:   `{"type":"response_item","payload":{"type":"function_call_output","output":"/skills/system-design-resilience/SKILL.md"}}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "passive skill_listing system prompt mention without tool call",
			content:   `{"type":"skill_listing","content":"Available skills: system-design-resilience (/skills/system-design-resilience/SKILL.md)"}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "muse read_skill mentioning another skill",
			content:   `{"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"read_skill","args":{"name":"other-skill"}}]}}}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "catalog record with skill type mentioning target SKILL.md",
			content:   `{"type":"skill_catalog","text":"Available skills: /share/aerial/.agents/skills/discord/system-design-resilience/SKILL.md"}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "SKILL.md without target skill",
			content:   "\nnot-json\n{bad-json\n" + `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"path":"/skills/other-skill/SKILL.md"}}]}`,
			skillName: targetSkillName,
			want:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := detectSkillLoaded([]byte(tc.content), tc.skillName); got != tc.want {
				require.FailNowf(t, "test failed", "detectSkillLoaded() = %v, want %v", got, tc.want)
			}
		})
	}
}

type transcriptFileSpec struct {
	rel     string
	content string
	age     time.Duration
}

type transcriptSymlinkSpec struct {
	linkRel   string
	targetRel string
}

func setupTranscriptFixtures(t *testing.T, dataDir string, files []transcriptFileSpec, symlinks []transcriptSymlinkSpec) {
	t.Helper()
	now := time.Now()
	for _, f := range files {
		writeTimedFile(t, filepath.Join(dataDir, filepath.FromSlash(f.rel)), f.content, now.Add(-f.age))
	}
	for _, s := range symlinks {
		linkPath := filepath.Join(dataDir, filepath.FromSlash(s.linkRel))
		targetPath := filepath.Join(dataDir, filepath.FromSlash(s.targetRel))
		if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir symlink parent %s: %v", linkPath, err)
		}
		if err := os.Symlink(targetPath, linkPath); err != nil {
			require.FailNowf(t, "test failed", "symlink %s -> %s: %v", linkPath, targetPath, err)
		}
	}
}

func TestCaptureEngineTranscript(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		engine          string
		files           []transcriptFileSpec
		symlinks        []transcriptSymlinkSpec
		wantContent     string
		wantSkillLoaded bool
	}{
		{
			name:   "agy prefers transcript.jsonl over newer auxiliary jsonl",
			engine: "agy",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/conv-1/.system_generated/logs/transcript.jsonl",
					content: `{"type":"PLANNER_RESPONSE","content":"done"}`,
					age:     2 * time.Minute,
				},
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/conv-1/.system_generated/logs/aux.jsonl",
					content: `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"system-design-resilience/SKILL.md"}}]}`,
					age:     1 * time.Minute,
				},
			},
			wantContent:     `{"type":"PLANNER_RESPONSE","content":"done"}`,
			wantSkillLoaded: true,
		},
		{
			name:   "agy fallback to dataDir brain direct transcript.jsonl",
			engine: "agy",
			files: []transcriptFileSpec{
				{
					rel:     "brain/conv-2/transcript.jsonl",
					content: `{"event":"done"}`,
				},
			},
			wantContent:     `{"event":"done"}`,
			wantSkillLoaded: false,
		},
		{
			name:   "claude combines parent and child project jsonl in chronological order and skips empty",
			engine: "claude",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.claude/projects/ws/old.jsonl",
					content: `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"system-design-resilience/SKILL.md"}}]}}`,
					age:     5 * time.Minute,
				},
				{
					rel:     "runtimes/discord/.claude/projects/ws/empty.jsonl",
					content: "",
				},
				{
					rel:     "runtimes/discord/.claude/projects/ws/new.jsonl",
					content: `{"event":"final"}`,
					age:     1 * time.Minute,
				},
			},
			wantContent:     "{\"type\":\"assistant\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"tool_use\",\"name\":\"Read\",\"input\":{\"file_path\":\"system-design-resilience/SKILL.md\"}}]}}\n{\"event\":\"final\"}",
			wantSkillLoaded: true,
		},
		{
			name:   "codex follows symlinked sessions dir safely without looping",
			engine: "codex",
			files: []transcriptFileSpec{
				{
					rel:     "external-codex/rollout-1.jsonl",
					content: `{"codex":"ok"}`,
				},
			},
			symlinks: []transcriptSymlinkSpec{
				{linkRel: "codex/sessions/linked", targetRel: "external-codex"},
				{linkRel: "runtimes/discord/.codex/sessions", targetRel: "codex/sessions"},
				{linkRel: "codex/sessions/loop", targetRel: "codex/sessions"},
			},
			wantContent:     `{"codex":"ok"}`,
			wantSkillLoaded: false,
		},
		{
			name:   "agy preserves parent and child transcripts and detects skill loaded in parent",
			engine: "agy",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/parent/.system_generated/logs/transcript.jsonl",
					content: `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"system-design-resilience/SKILL.md"}}]}`,
					age:     5 * time.Minute,
				},
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/child/.system_generated/logs/transcript.jsonl",
					content: `{"child":"no skill"}`,
					age:     1 * time.Minute,
				},
			},
			wantContent:     "{\"type\":\"PLANNER_RESPONSE\",\"tool_calls\":[{\"name\":\"read_file\",\"arguments\":{\"Path\":\"system-design-resilience/SKILL.md\"}}]}\n{\"child\":\"no skill\"}",
			wantSkillLoaded: true,
		},
		{
			name:   "muse captures from local share sessions",
			engine: "muse",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.local/share/muse/sessions/sess-1.jsonl",
					content: `{"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"read_file","args":{"path":"system-design-resilience/SKILL.md"}}]}}}`,
				},
			},
			wantContent:     `{"payload_type":"runtime.session","payload":{"kind":"run","event":{"kind":"assistant_tool_calls_committed","tool_calls":[{"name":"read_file","args":{"path":"system-design-resilience/SKILL.md"}}]}}}`,
			wantSkillLoaded: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			dataDir := filepath.Join(root, "data")
			runtimeHome := filepath.Join(dataDir, "runtimes", "discord")
			destPath := filepath.Join(root, "out", innerTranscriptFilename)
			setupTranscriptFixtures(t, dataDir, tc.files, tc.symlinks)

			captured, skillLoaded, err := captureEngineTranscript(tc.engine, dataDir, runtimeHome, destPath, "")
			if err != nil {
				require.FailNowf(t, "test failed", "captureEngineTranscript() error = %v", err)
			}
			if !captured || skillLoaded != tc.wantSkillLoaded {
				require.FailNowf(t, "test failed", "captureEngineTranscript() = (%v, %v), want (true, %v)", captured, skillLoaded, tc.wantSkillLoaded)
			}
			gotBytes, readErr := os.ReadFile(destPath)
			if readErr != nil || string(gotBytes) != tc.wantContent {
				require.FailNowf(t, "test failed", "captured content = (%q, %v), want (%q, nil)", string(gotBytes), readErr, tc.wantContent)
			}
		})
	}
}

func TestCaptureEngineTranscriptNoOp(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dest := filepath.Join(root, "out", innerTranscriptFilename)

	captured, skillLoaded, err := captureEngineTranscript("agy", root, root, dest, "")
	if err != nil || captured || skillLoaded {
		require.FailNowf(t, "test failed", "missing transcript = (%v, %v, %v), want (false, false, nil)", captured, skillLoaded, err)
	}

	captured, skillLoaded, err = captureEngineTranscript("unknown", root, root, dest, "")
	if err != nil || captured || skillLoaded {
		require.FailNowf(t, "test failed", "unknown engine = (%v, %v, %v), want (false, false, nil)", captured, skillLoaded, err)
	}

	// Unwritable destination returns error; attachInnerTranscript treats it as best-effort.
	errRoot := t.TempDir()
	writeTimedFile(t, filepath.Join(errRoot, "codex", "sessions", "sess.jsonl"), `{"ok":true}`, time.Now())
	if _, _, capErr := captureEngineTranscript("codex", errRoot, errRoot, "/dev/null/impossible/out.jsonl", ""); capErr == nil {
		require.FailNow(t, "expected error for unwritable transcript destination")
	}
	if _, _, capErr := captureEngineTranscript("codex", errRoot, errRoot, errRoot, ""); capErr == nil {
		require.FailNow(t, "expected error when transcript destination is a directory")
	}
	var res TrialResult
	attachInnerTranscript("codex", errRoot, errRoot, "/dev/null/impossible", defaultTreatmentSkillName, &res)
	if res.TranscriptPath != "" {
		require.FailNowf(t, "test failed", "expected empty TranscriptPath on capture error, got %q", res.TranscriptPath)
	}
}

func TestCaptureEngineTranscriptSymlinkAndTieBreak(t *testing.T) {
	t.Parallel()

	// Symlink to a regular .jsonl file as the sole valid candidate, alongside a broken symlink.
	symRoot := t.TempDir()
	realFile := filepath.Join(symRoot, "real.jsonl")
	sameTime := time.Now().Truncate(time.Second)
	writeTimedFile(t, realFile, `{"via":"symlink"}`, sameTime)
	sessionsDir := filepath.Join(symRoot, "codex", "sessions")
	if mkErr := os.MkdirAll(sessionsDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir sessionsDir: %v", mkErr)
	}
	if sErr := os.Symlink(realFile, filepath.Join(sessionsDir, "a-link.jsonl")); sErr != nil {
		require.FailNowf(t, "test failed", "symlink file: %v", sErr)
	}
	if sErr := os.Symlink(filepath.Join(symRoot, "missing.jsonl"), filepath.Join(sessionsDir, "broken.jsonl")); sErr != nil {
		require.FailNowf(t, "test failed", "symlink broken: %v", sErr)
	}

	symOut := filepath.Join(symRoot, "out.jsonl")
	captured, _, err := captureEngineTranscript("codex", symRoot, symRoot, symOut, "")
	if err != nil || !captured {
		require.FailNowf(t, "test failed", "symlink capture = (%v, %v), want (true, nil)", captured, err)
	}
	symBytes, symReadErr := os.ReadFile(symOut)
	if symReadErr != nil || string(symBytes) != `{"via":"symlink"}` {
		require.FailNowf(t, "test failed", "symlink captured content = (%q, %v), want (%q, nil)", string(symBytes), symReadErr, `{"via":"symlink"}`)
	}

	// Equal-modTime tie-break orders lexicographically smaller path first.
	tieRoot := t.TempDir()
	tieSessions := filepath.Join(tieRoot, "codex", "sessions")
	writeTimedFile(t, filepath.Join(tieSessions, "b-second.jsonl"), `{"order":2}`, sameTime)
	writeTimedFile(t, filepath.Join(tieSessions, "a-first.jsonl"), `{"order":1}`, sameTime)
	tieOut := filepath.Join(tieRoot, "tie-out.jsonl")
	captured, _, err = captureEngineTranscript("codex", tieRoot, tieRoot, tieOut, "")
	if err != nil || !captured {
		require.FailNowf(t, "test failed", "tie capture = (%v, %v), want (true, nil)", captured, err)
	}
	tieBytes, tieReadErr := os.ReadFile(tieOut)
	if tieReadErr != nil || string(tieBytes) != "{\"order\":1}\n{\"order\":2}" {
		require.FailNowf(t, "test failed", "tie captured content = (%q, %v), want (%q, nil)", string(tieBytes), tieReadErr, "{\"order\":1}\n{\"order\":2}")
	}
}

func TestMoveTranscriptArtifact(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	missing := filepath.Join(root, "does-not-exist.jsonl")
	dst := filepath.Join(root, "out", hostTranscriptFilename)
	moved, err := moveTranscriptArtifact(missing, dst)
	if err != nil || moved {
		require.FailNowf(t, "test failed", "moveTranscriptArtifact(missing) = (%v, %v), want (false, nil)", moved, err)
	}

	src := filepath.Join(root, "workspace", innerTranscriptFilename)
	writeTimedFile(t, src, `{"ok":true}`, time.Now())
	moved, err = moveTranscriptArtifact(src, dst)
	if err != nil || !moved {
		require.FailNowf(t, "test failed", "moveTranscriptArtifact(existing) = (%v, %v), want (true, nil)", moved, err)
	}
	if _, statErr := os.Stat(src); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected source %s to be removed after move", src)
	}
	got, readErr := os.ReadFile(dst)
	if readErr != nil || string(got) != `{"ok":true}` {
		require.FailNowf(t, "test failed", "destination content = (%q, %v), want (%q, nil)", string(got), readErr, `{"ok":true}`)
	}

	// Unwritable destination dir triggers error.
	src2 := filepath.Join(root, "workspace", "src2.jsonl")
	writeTimedFile(t, src2, `{"ok":2}`, time.Now())
	if _, mErr := moveTranscriptArtifact(src2, "/dev/null/impossible/transcript.jsonl"); mErr == nil {
		require.FailNow(t, "expected error for unwritable destination dir")
	}

	// Destination that is an existing directory causes rename to fail and exercises copy fallback error.
	existingDir := filepath.Join(root, "existing-dir")
	if mkErr := os.MkdirAll(existingDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir existingDir: %v", mkErr)
	}
	if _, mErr := moveTranscriptArtifact(src2, existingDir); mErr == nil {
		require.FailNow(t, "expected error when destination is an existing directory")
	}

	// Test the copy-and-remove fallback helper directly.
	dst3 := filepath.Join(root, "out", "copied-transcript.jsonl")
	if copied, cErr := copyAndRemoveTranscript(src2, dst3); cErr != nil || !copied {
		require.FailNowf(t, "test failed", "copyAndRemoveTranscript() = (%v, %v), want (true, nil)", copied, cErr)
	}
	if _, statErr := os.Stat(src2); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected %s to be removed after copy fallback", src2)
	}
	copiedBytes, cReadErr := os.ReadFile(dst3)
	if cReadErr != nil || string(copiedBytes) != `{"ok":2}` {
		require.FailNowf(t, "test failed", "copied destination content = (%q, %v), want (%q, nil)", string(copiedBytes), cReadErr, `{"ok":2}`)
	}
}

func TestTranscriptSymlinkSafety(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	hostSecret := filepath.Join(root, "host-secret.txt")
	writeTimedFile(t, hostSecret, "secret", time.Now())

	// Symlink at srcPath must be rejected and never reach dstPath.
	symSrc := filepath.Join(root, "workspace", "sym-transcript.jsonl")
	if mkErr := os.MkdirAll(filepath.Dir(symSrc), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir workspace: %v", mkErr)
	}
	if sErr := os.Symlink(hostSecret, symSrc); sErr != nil {
		require.FailNowf(t, "test failed", "symlink symSrc: %v", sErr)
	}
	symDst := filepath.Join(root, "out", "sym-out.jsonl")
	if movedSym, symErr := moveTranscriptArtifact(symSrc, symDst); symErr == nil || movedSym {
		require.FailNowf(t, "test failed", "expected error rejecting symlink src, got (%v, %v)", movedSym, symErr)
	}
	if _, statErr := os.Stat(symDst); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected symlink not to be promoted to %s", symDst)
	}

	// Inner writeFileNoFollow replaces a planted symlink without modifying its target.
	plantedLink := filepath.Join(root, "workspace", "planted-dest.jsonl")
	if sErr := os.Symlink(hostSecret, plantedLink); sErr != nil {
		require.FailNowf(t, "test failed", "symlink plantedLink: %v", sErr)
	}
	if wErr := writeFileNoFollow(plantedLink, []byte(`{"safe":true}`), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "writeFileNoFollow() error = %v", wErr)
	}
	linkInfo, lstatErr := os.Lstat(plantedLink)
	if lstatErr != nil || !linkInfo.Mode().IsRegular() {
		require.FailNowf(t, "test failed", "expected plantedLink to be replaced by regular file, got info=%v err=%v", linkInfo, lstatErr)
	}
	plantedBytes, pReadErr := os.ReadFile(plantedLink)
	if pReadErr != nil || string(plantedBytes) != `{"safe":true}` {
		require.FailNowf(t, "test failed", "plantedLink content = (%q, %v), want (%q, nil)", string(plantedBytes), pReadErr, `{"safe":true}`)
	}
	secretBytes, sReadErr := os.ReadFile(hostSecret)
	if sReadErr != nil || string(secretBytes) != "secret" {
		require.FailNowf(t, "test failed", "host secret modified through symlink: (%q, %v)", string(secretBytes), sReadErr)
	}
	// promoteTrialTranscript must reject a symlink at workspace/trial-transcript.jsonl and clear TranscriptPath.
	wsDir := filepath.Join(root, "ws-promote")
	outDir := filepath.Join(root, "out-promote")
	if mkErr := os.MkdirAll(wsDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir wsDir: %v", mkErr)
	}
	if sErr := os.Symlink(hostSecret, filepath.Join(wsDir, innerTranscriptFilename)); sErr != nil {
		require.FailNowf(t, "test failed", "symlink ws transcript: %v", sErr)
	}
	res := TrialResult{TranscriptPath: "/workspace/trial-transcript.jsonl"}
	promoteTrialTranscript(wsDir, outDir, true, &res)
	if res.TranscriptPath != "" {
		require.FailNowf(t, "test failed", "expected TranscriptPath cleared on symlink rejection, got %q", res.TranscriptPath)
	}
	if _, statErr := os.Stat(filepath.Join(outDir, hostTranscriptFilename)); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected symlink not to be promoted to %s", outDir)
	}
}

func writeTimedFile(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write %s: %v", path, err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		require.FailNowf(t, "test failed", "chtimes %s: %v", path, err)
	}
}

func TestRunInnerCapturesTranscript(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		skillName       string
		turnErr         error
		transcriptBody  string
		wantSkillLoaded bool
	}{
		{
			name:            "successful turn captures transcript and detects default skill",
			transcriptBody:  `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"system-design-resilience/SKILL.md"}}]}`,
			wantSkillLoaded: true,
		},
		{
			name:            "successful turn detects custom skill",
			skillName:       "alpha",
			transcriptBody:  `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"/skills/alpha/SKILL.md"}}]}`,
			wantSkillLoaded: true,
		},
		{
			name:            "custom skill ignores default skill",
			skillName:       "alpha",
			transcriptBody:  `{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","arguments":{"Path":"system-design-resilience/SKILL.md"}}]}`,
			wantSkillLoaded: false,
		},
		{
			name:            "failed turn still captures transcript",
			turnErr:         errors.New("turn timed out"),
			transcriptBody:  `{"event":"timeout"}`,
			wantSkillLoaded: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			ws := filepath.Join(root, "workspace")
			dataDir := filepath.Join(root, "data")
			runtimeHome := filepath.Join(dataDir, "runtimes", "discord")
			if err := os.MkdirAll(ws, 0o755); err != nil {
				require.FailNowf(t, "test failed", "mkdir ws: %v", err)
			}

			txFile := filepath.Join(runtimeHome, ".gemini", "antigravity-cli", "brain", "sess-1", ".system_generated", "logs", "transcript.jsonl")
			writeTimedFile(t, txFile, tc.transcriptBody, time.Now())

			res, err := RunInner(context.Background(), InnerConfig{
				Engine:       "agy",
				Mode:         ModeTreatment,
				SkillName:    tc.skillName,
				WorkspaceDir: ws,
				OutputDir:    ws,
				ShareDir:     t.TempDir(),
				HomeDir:      filepath.Join(root, "home"),
				DataDir:      dataDir,
			}, RunnerDeps{
				NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
					return &fakeSyncer{}, nil
				},
				NewPool: func(_ runner.PoolConfig) PoolRunner {
					return &fakePoolRunner{
						res: &runner.TurnResult{Response: "done"},
						err: tc.turnErr,
					}
				},
				ClearHooks: func(_, _ string) error { return nil },
			})
			if (err != nil) != (tc.turnErr != nil) {
				require.FailNowf(t, "test failed", "RunInner() err = %v, wantErr = %v", err, tc.turnErr != nil)
			}
			wantPath := filepath.Join(ws, innerTranscriptFilename)
			if res.TranscriptPath != wantPath {
				require.FailNowf(t, "test failed", "TranscriptPath = %q, want %q", res.TranscriptPath, wantPath)
			}
			if res.SkillLoaded != tc.wantSkillLoaded {
				require.FailNowf(t, "test failed", "SkillLoaded = %v, want %v", res.SkillLoaded, tc.wantSkillLoaded)
			}
			got, readErr := os.ReadFile(wantPath)
			if readErr != nil || string(got) != tc.transcriptBody {
				require.FailNowf(t, "test failed", "persisted inner transcript = (%q, %v), want (%q, nil)", string(got), readErr, tc.transcriptBody)
			}
		})
	}
}
