package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
			name:      "path match with exact casing in tool call",
			content:   `{"tool":"read_file","path":"/share/aerial/.agents/skills/discord/system-design-resilience/SKILL.md"}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "case-insensitive skill path in nested tool_use block",
			content:   `{"type":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/skills/SYSTEM-DESIGN-RESILIENCE/skill.md"}}]}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "native skill invocation in tool_use record",
			content:   `{"type":"tool_use","name":"Skill","input":{"skill":"system-design-resilience"}}`,
			skillName: targetSkillName,
			want:      true,
		},
		{
			name:      "target skill name alongside another skill SKILL.md",
			content:   `{"tool":"read_file","note":"system-design-resilience","path":"/skills/other-skill/SKILL.md"}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "catalog or listing containing target path outside tool call",
			content:   `{"type":"system","text":"Available skills: /share/aerial/.agents/skills/discord/system-design-resilience/SKILL.md"}`,
			skillName: targetSkillName,
			want:      false,
		},
		{
			name:      "SKILL.md without target skill",
			content:   "\nnot-json\n{bad-json\n" + `{"tool":"read_file","path":"/skills/other-skill/SKILL.md"}`,
			skillName: targetSkillName,
			want:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := detectSkillLoaded([]byte(tc.content), tc.skillName); got != tc.want {
				t.Fatalf("detectSkillLoaded() = %v, want %v", got, tc.want)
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
			t.Fatalf("mkdir symlink parent %s: %v", linkPath, err)
		}
		if err := os.Symlink(targetPath, linkPath); err != nil {
			t.Fatalf("symlink %s -> %s: %v", linkPath, targetPath, err)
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
					content: `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
					age:     2 * time.Minute,
				},
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/conv-1/.system_generated/logs/aux.jsonl",
					content: `{"aux":true}`,
					age:     1 * time.Minute,
				},
			},
			wantContent:     `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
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
			name:   "claude selects newest non-empty project jsonl",
			engine: "claude",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.claude/projects/ws/old.jsonl",
					content: `{"type":"tool_use","name":"Read","input":{"file_path":"system-design-resilience/SKILL.md"}}`,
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
			wantContent:     `{"event":"final"}`,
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
					content: `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
					age:     5 * time.Minute,
				},
				{
					rel:     "runtimes/discord/.gemini/antigravity-cli/brain/child/.system_generated/logs/transcript.jsonl",
					content: `{"child":"no skill"}`,
					age:     1 * time.Minute,
				},
			},
			wantContent:     "{\"tool\":\"read_file\",\"path\":\"system-design-resilience/SKILL.md\"}\n{\"child\":\"no skill\"}",
			wantSkillLoaded: true,
		},
		{
			name:   "muse captures from local share sessions",
			engine: "muse",
			files: []transcriptFileSpec{
				{
					rel:     "runtimes/discord/.local/share/muse/sessions/sess-1.jsonl",
					content: `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
				},
			},
			wantContent:     `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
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

			captured, skillLoaded, err := captureEngineTranscript(tc.engine, dataDir, runtimeHome, destPath)
			if err != nil {
				t.Fatalf("captureEngineTranscript() error = %v", err)
			}
			if !captured || skillLoaded != tc.wantSkillLoaded {
				t.Fatalf("captureEngineTranscript() = (%v, %v), want (true, %v)", captured, skillLoaded, tc.wantSkillLoaded)
			}
			gotBytes, readErr := os.ReadFile(destPath)
			if readErr != nil || string(gotBytes) != tc.wantContent {
				t.Fatalf("captured content = (%q, %v), want (%q, nil)", string(gotBytes), readErr, tc.wantContent)
			}
		})
	}
}

func TestCaptureEngineTranscriptNoOp(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dest := filepath.Join(root, "out", innerTranscriptFilename)

	captured, skillLoaded, err := captureEngineTranscript("agy", root, root, dest)
	if err != nil || captured || skillLoaded {
		t.Fatalf("missing transcript = (%v, %v, %v), want (false, false, nil)", captured, skillLoaded, err)
	}

	captured, skillLoaded, err = captureEngineTranscript("unknown", root, root, dest)
	if err != nil || captured || skillLoaded {
		t.Fatalf("unknown engine = (%v, %v, %v), want (false, false, nil)", captured, skillLoaded, err)
	}

	// Symlink to a regular .jsonl file, broken symlink, and equal-modTime tie-break.
	symRoot := t.TempDir()
	realFile := filepath.Join(symRoot, "real.jsonl")
	sameTime := time.Now().Truncate(time.Second)
	writeTimedFile(t, realFile, `{"via":"symlink"}`, sameTime)
	sessionsDir := filepath.Join(symRoot, "codex", "sessions")
	if mkErr := os.MkdirAll(sessionsDir, 0o755); mkErr != nil {
		t.Fatalf("mkdir sessionsDir: %v", mkErr)
	}
	if sErr := os.Symlink(realFile, filepath.Join(sessionsDir, "a-link.jsonl")); sErr != nil {
		t.Fatalf("symlink file: %v", sErr)
	}
	if sErr := os.Symlink(filepath.Join(symRoot, "missing.jsonl"), filepath.Join(sessionsDir, "broken.jsonl")); sErr != nil {
		t.Fatalf("symlink broken: %v", sErr)
	}
	writeTimedFile(t, filepath.Join(sessionsDir, "z-tie.jsonl"), `{"tie":true}`, sameTime)

	captured, _, err = captureEngineTranscript("codex", symRoot, symRoot, filepath.Join(symRoot, "out.jsonl"))
	if err != nil || !captured {
		t.Fatalf("symlink/tie capture = (%v, %v), want (true, nil)", captured, err)
	}

	// Unwritable destination returns error; attachInnerTranscript treats it as best-effort.
	if _, _, capErr := captureEngineTranscript("codex", symRoot, symRoot, "/dev/null/impossible/out.jsonl"); capErr == nil {
		t.Fatal("expected error for unwritable transcript destination")
	}
	if _, _, capErr := captureEngineTranscript("codex", symRoot, symRoot, symRoot); capErr == nil {
		t.Fatal("expected error when transcript destination is a directory")
	}
	var res TrialResult
	attachInnerTranscript("codex", symRoot, symRoot, "/dev/null/impossible", &res)
	if res.TranscriptPath != "" {
		t.Fatalf("expected empty TranscriptPath on capture error, got %q", res.TranscriptPath)
	}
}

func TestMoveTranscriptArtifact(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	missing := filepath.Join(root, "does-not-exist.jsonl")
	dst := filepath.Join(root, "out", hostTranscriptFilename)
	moved, err := moveTranscriptArtifact(missing, dst)
	if err != nil || moved {
		t.Fatalf("moveTranscriptArtifact(missing) = (%v, %v), want (false, nil)", moved, err)
	}

	src := filepath.Join(root, "workspace", innerTranscriptFilename)
	writeTimedFile(t, src, `{"ok":true}`, time.Now())
	moved, err = moveTranscriptArtifact(src, dst)
	if err != nil || !moved {
		t.Fatalf("moveTranscriptArtifact(existing) = (%v, %v), want (true, nil)", moved, err)
	}
	if _, statErr := os.Stat(src); !os.IsNotExist(statErr) {
		t.Fatalf("expected source %s to be removed after move", src)
	}
	got, readErr := os.ReadFile(dst)
	if readErr != nil || string(got) != `{"ok":true}` {
		t.Fatalf("destination content = (%q, %v), want (%q, nil)", string(got), readErr, `{"ok":true}`)
	}

	// Unwritable destination dir triggers error.
	src2 := filepath.Join(root, "workspace", "src2.jsonl")
	writeTimedFile(t, src2, `{"ok":2}`, time.Now())
	if _, mErr := moveTranscriptArtifact(src2, "/dev/null/impossible/transcript.jsonl"); mErr == nil {
		t.Fatal("expected error for unwritable destination dir")
	}

	// Destination that is an existing directory causes rename to fail and exercises copy fallback error.
	existingDir := filepath.Join(root, "existing-dir")
	if mkErr := os.MkdirAll(existingDir, 0o755); mkErr != nil {
		t.Fatalf("mkdir existingDir: %v", mkErr)
	}
	if _, mErr := moveTranscriptArtifact(src2, existingDir); mErr == nil {
		t.Fatal("expected error when destination is an existing directory")
	}

	// Test the copy-and-remove fallback helper directly.
	dst3 := filepath.Join(root, "out", "copied-transcript.jsonl")
	if copied, cErr := copyAndRemoveTranscript(src2, dst3); cErr != nil || !copied {
		t.Fatalf("copyAndRemoveTranscript() = (%v, %v), want (true, nil)", copied, cErr)
	}
	if _, statErr := os.Stat(src2); !os.IsNotExist(statErr) {
		t.Fatalf("expected %s to be removed after copy fallback", src2)
	}
	copiedBytes, cReadErr := os.ReadFile(dst3)
	if cReadErr != nil || string(copiedBytes) != `{"ok":2}` {
		t.Fatalf("copied destination content = (%q, %v), want (%q, nil)", string(copiedBytes), cReadErr, `{"ok":2}`)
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
		t.Fatalf("mkdir workspace: %v", mkErr)
	}
	if sErr := os.Symlink(hostSecret, symSrc); sErr != nil {
		t.Fatalf("symlink symSrc: %v", sErr)
	}
	symDst := filepath.Join(root, "out", "sym-out.jsonl")
	if movedSym, symErr := moveTranscriptArtifact(symSrc, symDst); symErr == nil || movedSym {
		t.Fatalf("expected error rejecting symlink src, got (%v, %v)", movedSym, symErr)
	}
	if _, statErr := os.Stat(symDst); !os.IsNotExist(statErr) {
		t.Fatalf("expected symlink not to be promoted to %s", symDst)
	}

	// Inner writeFileNoFollow replaces a planted symlink without modifying its target.
	plantedLink := filepath.Join(root, "workspace", "planted-dest.jsonl")
	if sErr := os.Symlink(hostSecret, plantedLink); sErr != nil {
		t.Fatalf("symlink plantedLink: %v", sErr)
	}
	if wErr := writeFileNoFollow(plantedLink, []byte(`{"safe":true}`), 0o644); wErr != nil {
		t.Fatalf("writeFileNoFollow() error = %v", wErr)
	}
	linkInfo, lstatErr := os.Lstat(plantedLink)
	if lstatErr != nil || !linkInfo.Mode().IsRegular() {
		t.Fatalf("expected plantedLink to be replaced by regular file, got info=%v err=%v", linkInfo, lstatErr)
	}
	plantedBytes, pReadErr := os.ReadFile(plantedLink)
	if pReadErr != nil || string(plantedBytes) != `{"safe":true}` {
		t.Fatalf("plantedLink content = (%q, %v), want (%q, nil)", string(plantedBytes), pReadErr, `{"safe":true}`)
	}
	secretBytes, sReadErr := os.ReadFile(hostSecret)
	if sReadErr != nil || string(secretBytes) != "secret" {
		t.Fatalf("host secret modified through symlink: (%q, %v)", string(secretBytes), sReadErr)
	}
	// promoteTrialTranscript must reject a symlink at workspace/trial-transcript.jsonl and clear TranscriptPath.
	wsDir := filepath.Join(root, "ws-promote")
	outDir := filepath.Join(root, "out-promote")
	if mkErr := os.MkdirAll(wsDir, 0o755); mkErr != nil {
		t.Fatalf("mkdir wsDir: %v", mkErr)
	}
	if sErr := os.Symlink(hostSecret, filepath.Join(wsDir, innerTranscriptFilename)); sErr != nil {
		t.Fatalf("symlink ws transcript: %v", sErr)
	}
	res := TrialResult{TranscriptPath: "/workspace/trial-transcript.jsonl"}
	promoteTrialTranscript(wsDir, outDir, true, &res)
	if res.TranscriptPath != "" {
		t.Fatalf("expected TranscriptPath cleared on symlink rejection, got %q", res.TranscriptPath)
	}
	if _, statErr := os.Stat(filepath.Join(outDir, hostTranscriptFilename)); !os.IsNotExist(statErr) {
		t.Fatalf("expected symlink not to be promoted to %s", outDir)
	}
}

func writeTimedFile(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

func TestRunInnerCapturesTranscript(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		turnErr         error
		transcriptBody  string
		wantSkillLoaded bool
	}{
		{
			name:            "successful turn captures transcript and detects skill",
			transcriptBody:  `{"tool":"read_file","path":"system-design-resilience/SKILL.md"}`,
			wantSkillLoaded: true,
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
				t.Fatalf("mkdir ws: %v", err)
			}

			txFile := filepath.Join(runtimeHome, ".gemini", "antigravity-cli", "brain", "sess-1", ".system_generated", "logs", "transcript.jsonl")
			writeTimedFile(t, txFile, tc.transcriptBody, time.Now())

			res, err := RunInner(context.Background(), InnerConfig{
				Engine:       "agy",
				Mode:         ModeTreatment,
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
				t.Fatalf("RunInner() err = %v, wantErr = %v", err, tc.turnErr != nil)
			}
			wantPath := filepath.Join(ws, innerTranscriptFilename)
			if res.TranscriptPath != wantPath {
				t.Fatalf("TranscriptPath = %q, want %q", res.TranscriptPath, wantPath)
			}
			if res.SkillLoaded != tc.wantSkillLoaded {
				t.Fatalf("SkillLoaded = %v, want %v", res.SkillLoaded, tc.wantSkillLoaded)
			}
			got, readErr := os.ReadFile(wantPath)
			if readErr != nil || string(got) != tc.transcriptBody {
				t.Fatalf("persisted inner transcript = (%q, %v), want (%q, nil)", string(got), readErr, tc.transcriptBody)
			}
		})
	}
}
