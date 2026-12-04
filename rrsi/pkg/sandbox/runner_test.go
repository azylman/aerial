package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type fakeSyncer struct {
	err    error
	called bool
}

func (f *fakeSyncer) Sync(_ context.Context, _ *config.Config) error {
	f.called = true
	return f.err
}

type fakePoolRunner struct {
	res       *runner.TurnResult
	err       error
	closed    bool
	gotTarget string
	gotPrompt string
	gotCfg    runner.PoolConfig
}

func (f *fakePoolRunner) RunTurn(_ context.Context, targetKey, prompt string) (*runner.TurnResult, error) {
	f.gotTarget = targetKey
	f.gotPrompt = prompt
	return f.res, f.err
}

func (f *fakePoolRunner) Close() error {
	f.closed = true
	return nil
}

func TestBuildInnerConfigData(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name              string
		cfg               InnerConfig
		wantOAuthDisabled bool
		wantOAuthPath     string
		wantCodexDisabled bool
		wantCodexPath     string
		wantMuseDisabled  bool
		wantMusePath      string
	}{
		{
			name:              "agy with auth file",
			cfg:               InnerConfig{Engine: "agy", AuthFilePath: "/secrets/oauth"},
			wantOAuthDisabled: false,
			wantOAuthPath:     "/secrets/oauth",
			wantCodexDisabled: true,
			wantMuseDisabled:  true,
		},
		{
			name:              "codex with auth file",
			cfg:               InnerConfig{Engine: "codex", AuthFilePath: "/secrets/codex.json"},
			wantOAuthDisabled: true,
			wantCodexDisabled: false,
			wantCodexPath:     "/secrets/codex.json",
			wantMuseDisabled:  true,
		},
		{
			name:              "codex with auth rw dir keeps codex disabled",
			cfg:               InnerConfig{Engine: "codex", AuthRWDir: "/data/codex"},
			wantOAuthDisabled: true,
			wantCodexDisabled: true,
			wantMuseDisabled:  true,
		},
		{
			name:              "muse with auth file",
			cfg:               InnerConfig{Engine: "muse", AuthFilePath: "/secrets/muse.json"},
			wantOAuthDisabled: true,
			wantCodexDisabled: true,
			wantMuseDisabled:  false,
			wantMusePath:      "/secrets/muse.json",
		},
		{
			name:              "claude disables all file sources",
			cfg:               InnerConfig{Engine: "claude", AuthFilePath: "/secrets/ignored"},
			wantOAuthDisabled: true,
			wantCodexDisabled: true,
			wantMuseDisabled:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := BuildInnerConfigData(tc.cfg)
			if got.CredentialSources.OAuth.Disabled != tc.wantOAuthDisabled || got.CredentialSources.OAuth.Path != tc.wantOAuthPath {
				require.FailNowf(t, "test failed", "OAuth = %+v, want disabled=%v path=%q", got.CredentialSources.OAuth, tc.wantOAuthDisabled, tc.wantOAuthPath)
			}
			if got.CredentialSources.Codex.Disabled != tc.wantCodexDisabled || got.CredentialSources.Codex.Path != tc.wantCodexPath {
				require.FailNowf(t, "test failed", "Codex = %+v, want disabled=%v path=%q", got.CredentialSources.Codex, tc.wantCodexDisabled, tc.wantCodexPath)
			}
			if got.CredentialSources.Muse.Disabled != tc.wantMuseDisabled || got.CredentialSources.Muse.Path != tc.wantMusePath {
				require.FailNowf(t, "test failed", "Muse = %+v, want disabled=%v path=%q", got.CredentialSources.Muse, tc.wantMuseDisabled, tc.wantMusePath)
			}
		})
	}
}

func TestClearHookGuardArtifacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	homeDir := filepath.Join(root, "home")
	dataDir := filepath.Join(root, "data")
	runtimeDiscord := filepath.Join(dataDir, "runtimes", "discord")

	for _, base := range []string{homeDir, runtimeDiscord} {
		for _, rel := range []string{
			".gemini/config/hooks.json",
			".gemini/config/hooks/pre.sh",
			".codex/hooks.json",
			".claude/settings.json",
		} {
			p := filepath.Join(base, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				require.FailNowf(t, "test failed", "mkdir %s: %v", p, err)
			}
			if err := os.WriteFile(p, []byte("hook"), 0o644); err != nil {
				require.FailNowf(t, "test failed", "write %s: %v", p, err)
			}
		}
		musePath := filepath.Join(base, ".config", "muse", "settings.json")
		if err := os.MkdirAll(filepath.Dir(musePath), 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir muse: %v", err)
		}
		if err := os.WriteFile(musePath, []byte(`{"mcpServers":{"k":{}},"hooks":{"PreToolUse":[]}}`), 0o644); err != nil {
			require.FailNowf(t, "test failed", "write muse: %v", err)
		}
	}

	if err := ClearHookGuardArtifacts(homeDir, dataDir); err != nil {
		require.FailNowf(t, "test failed", "ClearHookGuardArtifacts() error = %v", err)
	}

	for _, base := range []string{homeDir, runtimeDiscord} {
		for _, rel := range []string{
			".gemini/config/hooks.json",
			".gemini/config/hooks",
			".codex/hooks.json",
			".claude/settings.json",
		} {
			p := filepath.Join(base, filepath.FromSlash(rel))
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				require.FailNowf(t, "test failed", "expected %s to be removed", p)
			}
		}
		museBytes, err := os.ReadFile(filepath.Join(base, ".config", "muse", "settings.json"))
		if err != nil {
			require.FailNowf(t, "test failed", "read muse settings: %v", err)
		}
		if strings.Contains(string(museBytes), `"hooks"`) {
			require.FailNowf(t, "test failed", "expected hooks stripped from muse settings: %s", string(museBytes))
		}
		if !strings.Contains(string(museBytes), `"mcpServers"`) {
			require.FailNowf(t, "test failed", "expected mcpServers preserved in muse settings: %s", string(museBytes))
		}
	}
}

type runInnerCase struct {
	name         string
	engine       string
	mode         string
	response     string
	turnErr      error
	syncErr      error
	provErr      error
	clearErr     error
	wantExitCode int
	wantErr      bool
}

func verifyRunInnerCase(t *testing.T, tc runInnerCase) {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "workspace")
	share := filepath.Join(root, "share")
	skillDir := filepath.Join(share, "aerial", ".agents", "skills", "discord", "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir skill: %v", err)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir ws: %v", err)
	}

	syncer := &fakeSyncer{err: tc.syncErr}
	pool := &fakePoolRunner{
		res: &runner.TurnResult{
			Response: tc.response,
			Usage:    runner.AgyUsage{InputTokens: 100, OutputTokens: 50, TotalTokens: 150},
		},
		err: tc.turnErr,
	}

	ticks := 0
	baseTime := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	deps := RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			if tc.provErr != nil {
				return nil, tc.provErr
			}
			return syncer, nil
		},
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			pool.gotCfg = cfg
			return pool
		},
		ClearHooks: func(_, _ string) error {
			return tc.clearErr
		},
		Now: func() time.Time {
			ticks++
			return baseTime.Add(time.Duration(ticks) * 250 * time.Millisecond)
		},
	}

	res, err := RunInner(context.Background(), InnerConfig{
		Engine:       tc.engine,
		Mode:         tc.mode,
		Model:        "test-model",
		WorkspaceDir: ws,
		OutputDir:    ws,
		ShareDir:     share,
		HomeDir:      filepath.Join(root, "home"),
		DataDir:      filepath.Join(root, "data"),
		Timeout:      5 * time.Minute,
		SkillSHA:     "abc123",
	}, deps)

	if (err != nil) != tc.wantErr {
		require.FailNowf(t, "test failed", "RunInner() error = %v, wantErr = %v", err, tc.wantErr)
	}
	if tc.wantErr && tc.turnErr == nil {
		return
	}
	if res.ExitCode != tc.wantExitCode {
		require.FailNowf(t, "test failed", "ExitCode = %d, want %d", res.ExitCode, tc.wantExitCode)
	}
	if !syncer.called || !pool.closed {
		require.FailNowf(t, "test failed", "expected syncer.called=%v and pool.closed=%v", syncer.called, pool.closed)
	}
	if pool.gotPrompt != CanonicalEvalPrompt() ||
		!strings.Contains(pool.gotPrompt, "Design and implement the service specified") ||
		!strings.Contains(pool.gotPrompt, "DESIGN.md") ||
		!strings.Contains(pool.gotPrompt, "/workspace/requirements.md") ||
		!strings.Contains(pool.gotPrompt, "/workspace/.env") {
		require.FailNowf(t, "test failed", "expected canonical eval prompt requesting design, DESIGN.md, /workspace/requirements.md, and /workspace/.env, got %q", pool.gotPrompt)
	}
	if pool.gotTarget != "eval-"+tc.engine || pool.gotCfg.Engine != tc.engine || pool.gotCfg.Cwd != ws || pool.gotCfg.GeminiHomeDir != filepath.Join(root, "data", "runtimes", "discord") {
		require.FailNowf(t, "test failed", "unexpected pool wiring: target=%q cfg=%+v", pool.gotTarget, pool.gotCfg)
	}
	assertDiskTrialResult(t, ws, tc)
}

func assertDiskTrialResult(t *testing.T, ws string, tc runInnerCase) {
	t.Helper()
	raw, readErr := os.ReadFile(filepath.Join(ws, trialResultFilename))
	if readErr != nil {
		require.FailNowf(t, "test failed", "read trial-result.json: %v", readErr)
	}
	var disk TrialResult
	if uErr := json.Unmarshal(raw, &disk); uErr != nil {
		require.FailNowf(t, "test failed", "unmarshal trial-result.json: %v", uErr)
	}
	if disk.DurationMS != 250 {
		require.FailNowf(t, "test failed", "DurationMS = %d, want 250", disk.DurationMS)
	}
	if disk.SkillSHA != "abc123" || !slices.Equal(disk.SymlinkedSkills, []string{"alpha"}) {
		require.FailNowf(t, "test failed", "unexpected skills metadata in disk result: sha=%q skills=%v", disk.SkillSHA, disk.SymlinkedSkills)
	}
	if tc.turnErr != nil {
		if disk.Usage.InputTokens != 42 || disk.Error == "" {
			require.FailNowf(t, "test failed", "expected error usage=42 and non-empty error in %+v", disk)
		}
		return
	}
	if disk.FinalResponseSummary != tc.response || disk.Usage.TotalTokens != 150 {
		require.FailNowf(t, "test failed", "unexpected success disk result: %+v", disk)
	}
}

func TestRunInner(t *testing.T) {
	t.Parallel()

	cases := []runInnerCase{
		{
			name:         "successful treatment turn",
			engine:       "agy",
			mode:         ModeTreatment,
			response:     "Implemented Pulse in /workspace",
			wantExitCode: 0,
		},
		{
			name:         "turn error with usage",
			engine:       "claude",
			mode:         ModeControl,
			turnErr:      &runner.TurnError{Err: errors.New("timeout"), Usage: runner.AgyUsage{InputTokens: 42, OutputTokens: 10}},
			wantExitCode: 1,
			wantErr:      true,
		},
		{
			name:    "unsupported engine",
			engine:  "bogus",
			mode:    ModeControl,
			wantErr: true,
		},
		{
			name:    "provisioner creation failure",
			engine:  "agy",
			mode:    ModeControl,
			provErr: errors.New("bad creds"),
			wantErr: true,
		},
		{
			name:    "sync failure",
			engine:  "agy",
			mode:    ModeControl,
			syncErr: errors.New("sync failed"),
			wantErr: true,
		},
		{
			name:     "clear hooks failure",
			engine:   "agy",
			mode:     ModeControl,
			clearErr: errors.New("clear failed"),
			wantErr:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			verifyRunInnerCase(t, tc)
		})
	}
}

func TestRunTrial(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec 01"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}

	outDir := filepath.Join(t.TempDir(), "trial-out")
	var capturedBwrap []string
	deps := RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, args []string) (int, error) {
			capturedBwrap = args
			wsResult := filepath.Join(outDir, "workspace", trialResultFilename)
			return 0, writeTrialResult(wsResult, TrialResult{
				Engine:               "agy",
				Mode:                 ModeTreatment,
				Model:                "gemini-test",
				DurationMS:           1234,
				ExitCode:             0,
				Usage:                runner.AgyUsage{TotalTokens: 300},
				FinalResponseSummary: "done",
			})
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	}

	res, err := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeTreatment,
		Model:           "gemini-test",
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
		Timeout:         10 * time.Minute,
	}, deps)
	if err != nil {
		require.FailNowf(t, "test failed", "RunTrial() error = %v", err)
	}
	if res.ExitCode != 0 || res.SkillSHA == "" || len(res.SymlinkedSkills) != 2 {
		require.FailNowf(t, "test failed", "unexpected TrialResult: %+v", res)
	}
	joinedBwrap := strings.Join(capturedBwrap, " ")
	if !strings.Contains(joinedBwrap, "--inner") || !strings.Contains(joinedBwrap, "--skill-sha "+res.SkillSHA) {
		require.FailNowf(t, "test failed", "expected --inner and --skill-sha %s in bwrap args: %v", res.SkillSHA, capturedBwrap)
	}

	// Verify RunTrial moves workspace trial-transcript.jsonl to OutputDir/transcript.jsonl and keeps workspace clean.
	txOut := filepath.Join(t.TempDir(), "trial-tx")
	txRes, txErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       txOut,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			wsTx := filepath.Join(txOut, "workspace", innerTranscriptFilename)
			if wErr := os.WriteFile(wsTx, []byte(`{"path":"system-design-resilience/SKILL.md"}`), 0o644); wErr != nil {
				return 1, wErr
			}
			return 0, writeTrialResult(filepath.Join(txOut, "workspace", trialResultFilename), TrialResult{
				Engine:         "agy",
				Mode:           ModeTreatment,
				TranscriptPath: filepath.Join(defaultInnerWorkspacePath, innerTranscriptFilename),
				SkillLoaded:    true,
			})
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	if txErr != nil {
		require.FailNowf(t, "test failed", "RunTrial(transcript) error = %v", txErr)
	}
	wantHostTx := filepath.Join(txOut, hostTranscriptFilename)
	if txRes.TranscriptPath != wantHostTx || !txRes.SkillLoaded {
		require.FailNowf(t, "test failed", "unexpected transcript fields in TrialResult: %+v", txRes)
	}
	if _, statErr := os.Stat(filepath.Join(txOut, "workspace", innerTranscriptFilename)); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected workspace %s to be removed", innerTranscriptFilename)
	}
	if _, statErr := os.Stat(wantHostTx); statErr != nil {
		require.FailNowf(t, "test failed", "expected host transcript at %s: %v", wantHostTx, statErr)
	}

	// Reusing txOut when the new trial captures no transcript must clear stale transcript.jsonl
	// and ignore any unverified file planted in workspace/trial-transcript.jsonl.
	rerunRes, rerunErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       txOut,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			if wErr := os.WriteFile(filepath.Join(txOut, "workspace", innerTranscriptFilename), []byte(`{"planted":true}`), 0o644); wErr != nil {
				return 1, wErr
			}
			return 0, writeTrialResult(filepath.Join(txOut, "workspace", trialResultFilename), TrialResult{
				Engine: "agy",
				Mode:   ModeControl,
			})
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	if rerunErr != nil || rerunRes.TranscriptPath != "" {
		require.FailNowf(t, "test failed", "expected empty TranscriptPath on rerun without inner capture, got res=%+v err=%v", rerunRes, rerunErr)
	}
	if _, statErr := os.Stat(wantHostTx); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected stale %s to be removed on rerun", wantHostTx)
	}

	// Verify fallback TrialResult when ExecBwrap fails without writing workspace result.
	failOut := filepath.Join(t.TempDir(), "trial-fail")
	failDeps := RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			return 2, errors.New("bwrap exited 2")
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	}
	failRes, failErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       failOut,
		SourceAerialDir: srcAerial,
	}, failDeps)
	if failErr == nil || failRes.ExitCode != 2 {
		require.FailNowf(t, "test failed", "expected error with exit code 2, got res=%+v err=%v", failRes, failErr)
	}
}

func TestSummarizeResponse(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", maxResponseSummaryRunes+25)
	got := summarizeResponse("  " + long + "  ")
	if len([]rune(got)) != maxResponseSummaryRunes+3 || !strings.HasSuffix(got, "...") {
		require.FailNowf(t, "test failed", "unexpected summarized length %d", len([]rune(got)))
	}
}

func TestDefaultRunnerDeps(t *testing.T) {
	t.Parallel()

	deps := DefaultRunnerDeps()
	prov, err := deps.NewProvisioner(t.TempDir(), t.TempDir(), config.CredentialSources{
		OAuth: config.CredentialSource{Disabled: true},
		Codex: config.CredentialSource{Disabled: true},
		Muse:  config.CredentialSource{Disabled: true},
	})
	if err != nil || prov == nil {
		require.FailNowf(t, "test failed", "NewProvisioner() = (%v, %v), want non-nil", prov, err)
	}

	pool := deps.NewPool(runner.PoolConfig{Engine: "agy", Cwd: t.TempDir()})
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, turnErr := pool.RunTurn(cancelledCtx, "eval-agy", "hi"); turnErr == nil {
		require.FailNow(t, "expected error from RunTurn with cancelled context")
	}
	if closeErr := pool.Close(); closeErr != nil {
		require.FailNowf(t, "test failed", "pool.Close() error = %v", closeErr)
	}

	if code, bErr := execBwrapCommand(context.Background(), "true", nil); bErr != nil || code != 0 {
		require.FailNowf(t, "test failed", "execBwrapCommand(true) = (%d, %v), want (0, nil)", code, bErr)
	}
	if code, bErr := execBwrapCommand(context.Background(), "false", nil); bErr == nil || code != 1 {
		require.FailNowf(t, "test failed", "execBwrapCommand(false) = (%d, %v), want (1, err)", code, bErr)
	}
	if code, bErr := execBwrapCommand(context.Background(), "/nonexistent-binary-xyz", nil); bErr == nil || code != 1 {
		require.FailNowf(t, "test failed", "execBwrapCommand(missing) = (%d, %v), want (1, err)", code, bErr)
	}

	// Corrupted muse settings.json returns error from ClearHookGuardArtifacts.
	badRoot := t.TempDir()
	musePath := filepath.Join(badRoot, ".config", "muse", "settings.json")
	if mkErr := os.MkdirAll(filepath.Dir(musePath), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir muse: %v", mkErr)
	}
	if wErr := os.WriteFile(musePath, []byte("{bad-json"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write bad muse: %v", wErr)
	}
	if cErr := ClearHookGuardArtifacts(badRoot, ""); cErr == nil {
		require.FailNow(t, "expected error for corrupted muse settings.json")
	}
	if cErr := ClearHookGuardArtifacts("", ""); cErr != nil {
		require.FailNowf(t, "test failed", "ClearHookGuardArtifacts empty failed: %v", cErr)
	}
}

func TestRunTrialErrorsAndDefaults(t *testing.T) {
	t.Parallel()

	// RunTrial validation, SelfBin error, and optional flags (Model, AuthFilePath, Timeout=0).
	if _, rErr := RunTrial(context.Background(), TrialConfig{}, RunnerDeps{}); rErr == nil {
		require.FailNow(t, "expected error for invalid TrialConfig")
	}
	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "req.md")
	if wErr := os.WriteFile(specFile, []byte("# Spec"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write spec: %v", wErr)
	}
	if _, rErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       filepath.Join(t.TempDir(), "out"),
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "", errors.New("no self bin") },
	}); rErr == nil {
		require.FailNow(t, "expected error when SelfBin fails")
	}

	optOut := filepath.Join(t.TempDir(), "out-opts")
	var optBwrapArgs []string
	optRes, optErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "claude",
		Mode:            ModeControl,
		Model:           "claude-sonnet",
		SkillName:       "alpha",
		AuthFilePath:    "/secrets/claude",
		SpecPath:        specFile,
		OutputDir:       optOut,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, args []string) (int, error) {
			optBwrapArgs = args
			return 0, nil
		},
	})
	if optErr != nil || optRes.ExitCode != 0 {
		require.FailNowf(t, "test failed", "RunTrial with optional flags failed: res=%+v err=%v", optRes, optErr)
	}
	joinedOpt := strings.Join(optBwrapArgs, " ")
	for _, want := range []string{"--model claude-sonnet", "--skill alpha", "--auth-file /secrets/claude", "--timeout 30m0s", "--ro-bind /bin/eval-runner /run/eval-runner"} {
		if !strings.Contains(joinedOpt, want) {
			require.FailNowf(t, "test failed", "expected %q in bwrap args: %s", want, joinedOpt)
		}
	}

	// RunTrial when ExecBwrap returns non-zero after inner wrote exit_code=0.
	outOverride := filepath.Join(t.TempDir(), "out-override")
	resOverride, errOverride := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       outOverride,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			if wErr := writeTrialResult(filepath.Join(outOverride, "workspace", trialResultFilename), TrialResult{ExitCode: 0}); wErr != nil {
				return 1, wErr
			}
			return 3, errors.New("exit 3")
		},
	})
	if errOverride == nil || resOverride.ExitCode != 3 {
		require.FailNowf(t, "test failed", "expected ExitCode 3, got res=%+v err=%v", resOverride, errOverride)
	}
}

func TestRunInnerDefaultPaths(t *testing.T) {
	t.Parallel()

	// Empty HomeDir, DataDir, and OutputDir default to bwrapHomeDir subdirs and WorkspaceDir;
	// a pool.Close() error must not fail the run.
	ws := filepath.Join(t.TempDir(), "ws")
	if mkErr := os.MkdirAll(ws, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir ws: %v", mkErr)
	}
	var gotProvHome, gotProvData, gotHooksHome, gotHooksData string
	var gotPoolCfg runner.PoolConfig
	res, err := RunInner(context.Background(), InnerConfig{
		Engine:       "agy",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		ShareDir:     t.TempDir(),
	}, RunnerDeps{
		NewProvisioner: func(homeDir, dataDir string, _ config.CredentialSources) (Syncer, error) {
			gotProvHome = homeDir
			gotProvData = dataDir
			return &fakeSyncer{}, nil
		},
		NewPool: func(pc runner.PoolConfig) PoolRunner {
			gotPoolCfg = pc
			return &errClosePoolRunner{res: &runner.TurnResult{Response: "ok"}}
		},
		ClearHooks: func(homeDir, dataDir string) error {
			gotHooksHome = homeDir
			gotHooksData = dataDir
			return nil
		},
	})
	if err != nil || res.ExitCode != 0 {
		require.FailNowf(t, "test failed", "RunInner empty home/data/output failed: res=%+v err=%v", res, err)
	}
	if gotProvHome != "/tmp/eval-home/home" || gotProvData != "/tmp/eval-home/data" {
		require.FailNowf(t, "test failed", "NewProvisioner paths = (%q, %q), want (/tmp/eval-home/home, /tmp/eval-home/data)", gotProvHome, gotProvData)
	}
	if gotHooksHome != "/tmp/eval-home/home" || gotHooksData != "/tmp/eval-home/data" {
		require.FailNowf(t, "test failed", "ClearHooks paths = (%q, %q), want (/tmp/eval-home/home, /tmp/eval-home/data)", gotHooksHome, gotHooksData)
	}
	if gotPoolCfg.GeminiHomeDir != "/tmp/eval-home/data/runtimes/discord" {
		require.FailNowf(t, "test failed", "NewPool GeminiHomeDir = %q, want /tmp/eval-home/data/runtimes/discord", gotPoolCfg.GeminiHomeDir)
	}
	diskRes, readErr := readTrialResult(filepath.Join(ws, "trial-result.json"))
	if readErr != nil {
		require.FailNowf(t, "test failed", "expected trial-result.json in defaulted OutputDir %s: %v", ws, readErr)
	}
	if diskRes.Engine != "agy" || diskRes.Mode != ModeControl || diskRes.ExitCode != 0 || diskRes.FinalResponseSummary != "ok" {
		require.FailNowf(t, "test failed", "unexpected persisted trial-result.json: %+v", diskRes)
	}

	// Empty WorkspaceDir defaults Cwd to /workspace without touching host /workspace or /share.
	defaultWSOut := t.TempDir()
	var gotDefaultWSPoolCfg runner.PoolConfig
	defaultWSRes, wErr := RunInner(context.Background(), InnerConfig{
		Engine:    "agy",
		Mode:      ModeControl,
		OutputDir: defaultWSOut,
		ShareDir:  t.TempDir(),
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		ClearHooks: func(_, _ string) error { return nil },
		NewPool: func(pc runner.PoolConfig) PoolRunner {
			gotDefaultWSPoolCfg = pc
			return &fakePoolRunner{res: &runner.TurnResult{Response: "default ws ok"}}
		},
	})
	if wErr != nil || defaultWSRes.ExitCode != 0 {
		require.FailNowf(t, "test failed", "RunInner empty WorkspaceDir failed: res=%+v err=%v", defaultWSRes, wErr)
	}
	if gotDefaultWSPoolCfg.Cwd != "/workspace" {
		require.FailNowf(t, "test failed", "NewPool Cwd = %q, want /workspace", gotDefaultWSPoolCfg.Cwd)
	}
}

func TestResolveEvalPrompt(t *testing.T) {
	t.Parallel()

	customShare := t.TempDir()
	if err := os.WriteFile(filepath.Join(customShare, evalPromptFilename), []byte("  Custom eval prompt  \n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write custom prompt: %v", err)
	}
	if got := resolveEvalPrompt(customShare); got != "Custom eval prompt" {
		require.FailNowf(t, "test failed", "resolveEvalPrompt(custom) = %q, want %q", got, "Custom eval prompt")
	}

	blankShare := t.TempDir()
	if err := os.WriteFile(filepath.Join(blankShare, evalPromptFilename), []byte("  \n\t "), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write blank prompt: %v", err)
	}
	if got := resolveEvalPrompt(blankShare); got != CanonicalEvalPrompt() {
		require.FailNowf(t, "test failed", "resolveEvalPrompt(blank) = %q, want canonical prompt", got)
	}

	if got := resolveEvalPrompt(t.TempDir()); got != CanonicalEvalPrompt() {
		require.FailNowf(t, "test failed", "resolveEvalPrompt(missing) = %q, want canonical prompt", got)
	}
}

func TestRunTrialReuseClearsWorkspace(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "req.md")
	if wErr := os.WriteFile(specFile, []byte("# Spec"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write spec: %v", wErr)
	}
	// Reusing outDir for a failing control run after a treatment run must not leak solution files or old results.
	reuseOut := filepath.Join(t.TempDir(), "reuse-out")
	if _, tErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       reuseOut,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			if wErr := os.WriteFile(filepath.Join(reuseOut, "workspace", "main.go"), []byte("package main"), 0o644); wErr != nil {
				return 1, wErr
			}
			return 0, writeTrialResult(filepath.Join(reuseOut, "workspace", trialResultFilename), TrialResult{
				Engine:               "agy",
				Mode:                 ModeTreatment,
				Usage:                runner.AgyUsage{TotalTokens: 999},
				FinalResponseSummary: "treatment solution",
			})
		},
	}); tErr != nil {
		require.FailNowf(t, "test failed", "treatment RunTrial failed: %v", tErr)
	}
	ctrlRes, ctrlErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       reuseOut,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin:   func() (string, error) { return "/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) { return 2, errors.New("failed before write") },
	})
	if ctrlErr == nil || ctrlRes.Mode != ModeControl || ctrlRes.FinalResponseSummary != "" || ctrlRes.Usage.TotalTokens != 0 {
		require.FailNowf(t, "test failed", "expected clean fallback result on reused outDir, got %+v err=%v", ctrlRes, ctrlErr)
	}
	if _, statErr := os.Stat(filepath.Join(reuseOut, "workspace", "main.go")); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected previous treatment main.go to be removed from reused workspace")
	}
}

type errClosePoolRunner struct {
	res *runner.TurnResult
}

func (e *errClosePoolRunner) RunTurn(_ context.Context, _, _ string) (*runner.TurnResult, error) {
	return e.res, nil
}

func (*errClosePoolRunner) Close() error {
	return errors.New("close failed")
}

type pipeCloseWriter struct {
	onWriteOrClose func()
}

func (p *pipeCloseWriter) Write(b []byte) (int, error) {
	if p.onWriteOrClose != nil {
		p.onWriteOrClose()
	}
	return len(b), nil
}

func (p *pipeCloseWriter) Close() error {
	if p.onWriteOrClose != nil {
		p.onWriteOrClose()
	}
	return nil
}

type fakeProcHandle struct{}

func (fakeProcHandle) Kill() error { return nil }
func (fakeProcHandle) Wait() error { return nil }

type fakeDaemonSpawner struct{}

func (fakeDaemonSpawner) Spawn(_ context.Context, _ runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	pr, pw := io.Pipe()
	go func() {
		if _, err := io.WriteString(pw, `{"event":"init","conversation_id":"00000000-0000-0000-0000-000000000001"}`+"\n"); err != nil {
			return
		}
	}()
	stdin := &pipeCloseWriter{onWriteOrClose: func() {
		if err := pw.Close(); err != nil {
			return
		}
	}}
	stderr := io.NopCloser(strings.NewReader(""))
	return stdin, pr, stderr, fakeProcHandle{}, nil
}

func TestUnifiedPoolAdapterRunTurn(t *testing.T) {
	t.Parallel()

	adapter := &unifiedPoolAdapter{
		pool: runner.NewUnifiedProcessPool(runner.PoolConfig{
			Engine: "agy",
			Cwd:    t.TempDir(),
		}, fakeDaemonSpawner{}),
	}
	defer func() {
		if err := adapter.Close(); err != nil {
			require.FailNowf(t, "test failed", "Close() error = %v", err)
		}
	}()

	_, err := adapter.RunTurn(context.Background(), "eval-agy", "hello")
	if err == nil {
		require.FailNow(t, "expected error when fake daemon closes stdout before result")
	}
	if strings.Contains(err.Error(), "acquire lease") {
		require.FailNowf(t, "test failed", "expected post-lease execution error, got %v", err)
	}
}

func TestRunInnerAndArtifactErrors(t *testing.T) {
	t.Parallel()

	// RunInner with unwritable OutputDir and non-empty directory at hooks.json.
	if _, rErr := RunInner(context.Background(), InnerConfig{
		Engine:       "agy",
		Mode:         ModeControl,
		WorkspaceDir: t.TempDir(),
		OutputDir:    "/dev/null/impossible-out",
		HomeDir:      t.TempDir(),
		DataDir:      t.TempDir(),
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(_ runner.PoolConfig) PoolRunner {
			return &fakePoolRunner{res: &runner.TurnResult{Response: "ok"}}
		},
		ClearHooks: func(_, _ string) error { return nil },
	}); rErr == nil {
		require.FailNow(t, "expected error for unwritable OutputDir in RunInner")
	}

	hookDirRoot := t.TempDir()
	nonEmptyHookDir := filepath.Join(hookDirRoot, ".gemini", "config", "hooks.json", "nested")
	if mkErr := os.MkdirAll(nonEmptyHookDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir nested hook: %v", mkErr)
	}
	if cErr := ClearHookGuardArtifacts(hookDirRoot, ""); cErr == nil {
		require.FailNow(t, "expected error when hooks.json is a non-empty directory")
	}

	fileSkillRoot := t.TempDir()
	discDir := filepath.Join(fileSkillRoot, "aerial", ".agents", "skills", "discord")
	if mkErr := os.MkdirAll(discDir, 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir discDir: %v", mkErr)
	}
	if wErr := os.WriteFile(filepath.Join(discDir, "not-a-dir"), []byte("x"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write file: %v", wErr)
	}
	if got := discoverSyncedDiscordSkills(fileSkillRoot); len(got) != 0 {
		require.FailNowf(t, "test failed", "expected 0 dir skills, got %v", got)
	}

	// muse settings.json as directory triggers read error in stripMuseHooks.
	museDirRoot := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(museDirRoot, ".config", "muse", "settings.json"), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir muse settings dir: %v", mkErr)
	}
	if cErr := ClearHookGuardArtifacts(museDirRoot, ""); cErr == nil {
		require.FailNow(t, "expected error when muse settings.json is a directory")
	}

	// DefaultRunnerDeps.ExecBwrap with cancelled context.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, bErr := DefaultRunnerDeps().ExecBwrap(cancelledCtx, []string{"--version"}); bErr == nil {
		require.FailNow(t, "expected error from ExecBwrap with cancelled context")
	}

	// discoverSyncedDiscordSkills with nonexistent dir.
	if got := discoverSyncedDiscordSkills(filepath.Join(t.TempDir(), "nonexistent")); got != nil {
		require.FailNowf(t, "test failed", "expected nil skills for nonexistent dir, got %v", got)
	}

	// writeTrialResult when target path is a directory, and readTrialResult invalid JSON.
	dirTarget := t.TempDir()
	if wErr := writeTrialResult(dirTarget, TrialResult{}); wErr == nil {
		require.FailNow(t, "expected error writing trial result to directory")
	}
	badJSON := filepath.Join(t.TempDir(), "bad.json")
	if wErr := os.WriteFile(badJSON, []byte("{"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write bad json: %v", wErr)
	}
	if _, rErr := readTrialResult(badJSON); rErr == nil {
		require.FailNow(t, "expected error reading invalid JSON")
	}

	// RunTrial with empty SelfBin triggers BuildBwrapArgs error.
	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "req.md")
	if wErr := os.WriteFile(specFile, []byte("# Spec"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write spec: %v", wErr)
	}
	if _, rErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       t.TempDir(),
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "", nil },
	}); rErr == nil {
		require.FailNow(t, "expected error when SelfBin returns empty string")
	}

	// RunTrial when OutputDir/trial-result.json is a directory fails writeTrialResult.
	outWithDir := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(outWithDir, trialResultFilename), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir trial-result.json dir: %v", mkErr)
	}
	if _, rErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "agy",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       outWithDir,
		SourceAerialDir: srcAerial,
	}, RunnerDeps{
		SelfBin:   func() (string, error) { return "/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) { return 0, nil },
	}); rErr == nil {
		require.FailNow(t, "expected error when trial-result.json path is a directory")
	}
}

type captureDaemonSpawner struct {
	gotCfg runner.DaemonConfig
}

func (s *captureDaemonSpawner) Spawn(_ context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
	s.gotCfg = cfg
	return nil, nil, nil, nil, errors.New("fake spawn stop")
}

func TestRunInnerDaemonEnvAndClaudeAuth(t *testing.T) {
	t.Setenv("PATH", "/custom/go/bin:/usr/bin")
	t.Setenv("GOPROXY", "file:///run/host-gomodcache/cache/download,https://proxy.golang.org,direct")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-test-key")
	t.Setenv("GEMINI_API_KEY", "gem-test-key")
	t.Setenv("DATABASE_URL", "postgres://secret-should-not-leak")
	t.Setenv("RESTATE_PORT", "9080")

	root := t.TempDir()
	claudeCredSrc := filepath.Join(root, "claude-creds.json")
	if err := os.WriteFile(claudeCredSrc, []byte(`{"oauth":"tok"}`), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write claude creds: %v", err)
	}

	dataDir := filepath.Join(root, "data")
	ws := filepath.Join(root, "workspace")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir workspace: %v", err)
	}

	spawner := &captureDaemonSpawner{}
	_, err := RunInner(context.Background(), InnerConfig{
		Engine:       "claude",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		HomeDir:      filepath.Join(root, "home"),
		DataDir:      dataDir,
		AuthFilePath: claudeCredSrc,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			return &unifiedPoolAdapter{pool: runner.NewUnifiedProcessPool(cfg, spawner)}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	if err == nil {
		require.FailNow(t, "expected error from fake spawn stop")
	}

	gotEnv := strings.Join(spawner.gotCfg.Env, "\n")
	for _, want := range []string{
		"PATH=/custom/go/bin:/usr/bin",
		"GOPROXY=file:///run/host-gomodcache/cache/download,https://proxy.golang.org,direct",
		"ANTHROPIC_API_KEY=sk-ant-test-key",
	} {
		if !strings.Contains(gotEnv, want) {
			require.FailNowf(t, "test failed", "DaemonConfig.Env missing %q in:\n%s", want, gotEnv)
		}
	}
	for _, forbid := range []string{"GEMINI_API_KEY=", "DATABASE_URL=", "RESTATE_PORT="} {
		if strings.Contains(gotEnv, forbid) {
			require.FailNowf(t, "test failed", "DaemonConfig.Env unexpectedly contained %q in:\n%s", forbid, gotEnv)
		}
	}

	seededCreds, readErr := os.ReadFile(filepath.Join(dataDir, "runtimes", "discord", ".claude", ".credentials.json"))
	if readErr != nil || string(seededCreds) != `{"oauth":"tok"}` {
		require.FailNowf(t, "test failed", "seeded claude credentials = %q, err = %v", string(seededCreds), readErr)
	}

	// Verify missing claude auth file returns an error before spawning.
	missingPoolCalled := false
	_, authErr := RunInner(context.Background(), InnerConfig{
		Engine:       "claude",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		HomeDir:      filepath.Join(root, "home"),
		DataDir:      dataDir,
		AuthFilePath: filepath.Join(root, "missing-creds.json"),
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(_ runner.PoolConfig) PoolRunner {
			missingPoolCalled = true
			return &fakePoolRunner{}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	if authErr == nil || !strings.Contains(authErr.Error(), "seed claude credentials") {
		require.FailNowf(t, "test failed", "expected seed claude credentials error, got %v", authErr)
	}
	if missingPoolCalled {
		require.FailNow(t, "expected NewPool not to be called when claude AuthFilePath does not exist")
	}

	// Verify agy engine receives GEMINI_API_KEY and omits ANTHROPIC_API_KEY.
	agySpawner := &captureDaemonSpawner{}
	if _, agyErr := RunInner(context.Background(), InnerConfig{
		Engine:       "agy",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		HomeDir:      filepath.Join(root, "home"),
		DataDir:      dataDir,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			return &unifiedPoolAdapter{pool: runner.NewUnifiedProcessPool(cfg, agySpawner)}
		},
		ClearHooks: func(_, _ string) error { return nil },
	}); agyErr == nil {
		require.FailNow(t, "expected error from fake spawn stop")
	}
	agyEnv := strings.Join(agySpawner.gotCfg.Env, "\n")
	if !strings.Contains(agyEnv, "GEMINI_API_KEY=gem-test-key") {
		require.FailNowf(t, "test failed", "expected GEMINI_API_KEY in agy DaemonConfig.Env:\n%s", agyEnv)
	}
	if strings.Contains(agyEnv, "ANTHROPIC_API_KEY=") {
		require.FailNowf(t, "test failed", "did not expect ANTHROPIC_API_KEY in agy DaemonConfig.Env:\n%s", agyEnv)
	}
	agyArgs := strings.Join(runner.BuildDaemonArgs(agySpawner.gotCfg), " ")
	if !strings.Contains(agyArgs, "--print-timeout 60m") {
		require.FailNowf(t, "test failed", "expected default --print-timeout 60m for agy, got: %s", agyArgs)
	}

	// Verify agy trial timeout above 60m propagates to --print-timeout.
	longSpawner := &captureDaemonSpawner{}
	if _, longErr := RunInner(context.Background(), InnerConfig{
		Engine:       "agy",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		HomeDir:      filepath.Join(root, "home"),
		DataDir:      dataDir,
		Timeout:      90 * time.Minute,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			return &unifiedPoolAdapter{pool: runner.NewUnifiedProcessPool(cfg, longSpawner)}
		},
		ClearHooks: func(_, _ string) error { return nil },
	}); longErr == nil {
		require.FailNow(t, "expected error from fake spawn stop")
	}
	longArgs := strings.Join(runner.BuildDaemonArgs(longSpawner.gotCfg), " ")
	if !strings.Contains(longArgs, "--print-timeout 90m") {
		require.FailNowf(t, "test failed", "expected --print-timeout 90m for 90m trial timeout, got: %s", longArgs)
	}

	// Verify a bare auth key without '=' does not overwrite a prior valid key in extraEnv.
	_, extraEnv := buildInnerPoolEnv("agy", []string{"PATH=/bin", "GEMINI_API_KEY=k1", "GEMINI_API_KEY"})
	if !slices.Contains(extraEnv, "GEMINI_API_KEY=k1") {
		require.FailNowf(t, "test failed", "expected bare GEMINI_API_KEY not to overwrite k1, got extra=%v", extraEnv)
	}
}

func TestRunInnerSharedCodexAuth(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sharedDir := filepath.Join(root, "shared-codex")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir shared-codex: %v", err)
	}
	sharedAuth := filepath.Join(sharedDir, "auth.json")
	if err := os.WriteFile(sharedAuth, []byte(`{"tokens":{"refresh_token":"tok"}}`), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write shared auth.json: %v", err)
	}

	ws := filepath.Join(root, "workspace")
	homeDir := filepath.Join(root, "home")
	dataDir := filepath.Join(root, "data")
	runtimeHome := filepath.Join(dataDir, "runtimes", "discord")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir ws: %v", err)
	}
	// Pre-populate stale files at both destinations to ensure symlinking replaces them.
	for _, base := range []string{homeDir, runtimeHome} {
		dst := filepath.Join(base, ".codex", "auth.json")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			require.FailNowf(t, "test failed", "mkdir %s: %v", filepath.Dir(dst), err)
		}
		if err := os.WriteFile(dst, []byte(`{"stale":true}`), 0o600); err != nil {
			require.FailNowf(t, "test failed", "write stale %s: %v", dst, err)
		}
	}

	var gotSources config.CredentialSources
	res, err := RunInner(context.Background(), InnerConfig{
		Engine:       "codex",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		OutputDir:    ws,
		ShareDir:     t.TempDir(),
		HomeDir:      homeDir,
		DataDir:      dataDir,
		AuthRWDir:    sharedDir,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, sources config.CredentialSources) (Syncer, error) {
			gotSources = sources
			return &fakeSyncer{}, nil
		},
		NewPool: func(_ runner.PoolConfig) PoolRunner {
			return &fakePoolRunner{res: &runner.TurnResult{Response: "codex ok"}}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	if err != nil || res.ExitCode != 0 {
		require.FailNowf(t, "test failed", "RunInner(codex shared auth) failed: res=%+v err=%v", res, err)
	}
	if !gotSources.Codex.Disabled {
		require.FailNowf(t, "test failed", "expected Codex credential source disabled when AuthRWDir is set, got %+v", gotSources.Codex)
	}
	for _, base := range []string{homeDir, runtimeHome} {
		dst := filepath.Join(base, ".codex", "auth.json")
		target, linkErr := os.Readlink(dst)
		if linkErr != nil {
			require.FailNowf(t, "test failed", "Readlink(%s) error = %v", dst, linkErr)
		}
		if target != sharedAuth {
			require.FailNowf(t, "test failed", "symlink %s -> %q, want %q", dst, target, sharedAuth)
		}
	}

	// Missing auth.json in AuthRWDir fails before spawning the pool.
	poolCalled := false
	_, missingErr := RunInner(context.Background(), InnerConfig{
		Engine:       "codex",
		Mode:         ModeControl,
		WorkspaceDir: ws,
		OutputDir:    ws,
		ShareDir:     t.TempDir(),
		HomeDir:      homeDir,
		DataDir:      dataDir,
		AuthRWDir:    t.TempDir(),
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) {
			return &fakeSyncer{}, nil
		},
		NewPool: func(_ runner.PoolConfig) PoolRunner {
			poolCalled = true
			return &fakePoolRunner{}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	if missingErr == nil || !strings.Contains(missingErr.Error(), "link shared codex auth") {
		require.FailNowf(t, "test failed", "expected link shared codex auth error, got %v", missingErr)
	}
	if poolCalled {
		require.FailNow(t, "expected NewPool not to be called when shared codex auth.json is missing")
	}

	// Directory at auth.json fails linkSharedCodexAuth.
	dirAuthRoot := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(dirAuthRoot, "auth.json"), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir auth.json dir: %v", mkErr)
	}
	if linkErr := linkSharedCodexAuth(dirAuthRoot, homeDir, runtimeHome); linkErr == nil {
		require.FailNow(t, "expected error when shared auth.json is a directory")
	}
	// Non-empty directory at destination .codex/auth.json fails os.Remove.
	badHome := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(badHome, ".codex", "auth.json", "nested"), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir nested dst auth.json: %v", mkErr)
	}
	if linkErr := linkSharedCodexAuth(sharedDir, badHome, runtimeHome); linkErr == nil {
		require.FailNow(t, "expected error when destination .codex/auth.json is a non-empty directory")
	}
}

func TestRunTrialSharedCodexAuthAndDesignPromotion(t *testing.T) {
	t.Parallel()

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "requirements.md")
	if err := os.WriteFile(specFile, []byte("# Spec"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write spec: %v", err)
	}

	// TrialConfig.Validate rejects AuthRWDir for non-codex or combined with AuthFilePath.
	for _, bad := range []TrialConfig{
		{Engine: "agy", Mode: ModeControl, SpecPath: specFile, OutputDir: t.TempDir(), AuthRWDir: "/var/lib/codex"},
		{Engine: "codex", Mode: ModeControl, SpecPath: specFile, OutputDir: t.TempDir(), AuthFilePath: "/secrets/auth.json", AuthRWDir: "/var/lib/codex"},
	} {
		if err := bad.Validate(); err == nil {
			require.FailNowf(t, "test failed", "expected Validate() error for %+v", bad)
		}
	}

	outDir := filepath.Join(t.TempDir(), "codex-out")
	var capturedBwrap []string
	res, err := RunTrial(context.Background(), TrialConfig{
		Engine:          "codex",
		Mode:            ModeTreatment,
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
		AuthRWDir:       "/var/lib/aerial/codex",
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, args []string) (int, error) {
			capturedBwrap = args
			if wErr := os.WriteFile(filepath.Join(outDir, "workspace", designFilename), []byte("# Architecture\n"), 0o644); wErr != nil {
				return 1, wErr
			}
			return 0, writeTrialResult(filepath.Join(outDir, "workspace", trialResultFilename), TrialResult{
				Engine: "codex",
				Mode:   ModeTreatment,
			})
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunTrial() error = %v", err)
	}
	joined := strings.Join(capturedBwrap, " ")
	for _, want := range []string{"--bind /var/lib/aerial/codex /data/codex", "--auth-rw-dir /data/codex"} {
		if !strings.Contains(joined, want) {
			require.FailNowf(t, "test failed", "bwrap args missing %q in:\n%s", want, joined)
		}
	}
	wantDesign := filepath.Join(outDir, designFilename)
	if res.DesignPath != wantDesign {
		require.FailNowf(t, "test failed", "DesignPath = %q, want %q", res.DesignPath, wantDesign)
	}
	gotDesign, readErr := os.ReadFile(wantDesign)
	if readErr != nil || string(gotDesign) != "# Architecture\n" {
		require.FailNowf(t, "test failed", "promoted DESIGN.md = %q, err = %v", string(gotDesign), readErr)
	}

	// Re-running on the same OutputDir without workspace/DESIGN.md removes stale OutputDir/DESIGN.md.
	rerunRes, rerunErr := RunTrial(context.Background(), TrialConfig{
		Engine:          "codex",
		Mode:            ModeControl,
		SpecPath:        specFile,
		OutputDir:       outDir,
		SourceAerialDir: srcAerial,
		AuthRWDir:       "/var/lib/aerial/codex",
	}, RunnerDeps{
		SelfBin: func() (string, error) { return "/usr/local/bin/eval-runner", nil },
		ExecBwrap: func(_ context.Context, _ []string) (int, error) {
			return 0, writeTrialResult(filepath.Join(outDir, "workspace", trialResultFilename), TrialResult{
				Engine:     "codex",
				Mode:       ModeControl,
				DesignPath: "/workspace/DESIGN.md",
			})
		},
		Now: func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) },
	})
	if rerunErr != nil || rerunRes.DesignPath != "" {
		require.FailNowf(t, "test failed", "expected empty DesignPath on rerun without DESIGN.md, got res=%+v err=%v", rerunRes, rerunErr)
	}
	if _, statErr := os.Stat(wantDesign); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected stale %s to be removed on rerun", wantDesign)
	}
}

func TestPromoteTrialDesignGuards(t *testing.T) {
	t.Parallel()

	// Directory at workspace/DESIGN.md is ignored by promoteTrialDesign without creating output file.
	dirWS := t.TempDir()
	dirOut := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(dirWS, designFilename), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir DESIGN.md dir: %v", mkErr)
	}
	var dirRes TrialResult
	promoteTrialDesign(dirWS, dirOut, "", &dirRes)
	if dirRes.DesignPath != "" {
		require.FailNowf(t, "test failed", "expected empty DesignPath when workspace/DESIGN.md is a directory, got %q", dirRes.DesignPath)
	}
	if _, statErr := os.Stat(filepath.Join(dirOut, designFilename)); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected no output DESIGN.md for directory source, stat err = %v", statErr)
	}

	// Symlink at workspace/DESIGN.md pointing outside the workspace is rejected and nothing is copied.
	secretFile := filepath.Join(t.TempDir(), "secret.txt")
	if wErr := os.WriteFile(secretFile, []byte("top-secret"), 0o600); wErr != nil {
		require.FailNowf(t, "test failed", "write secret: %v", wErr)
	}
	symWS := t.TempDir()
	symOut := t.TempDir()
	if symErr := os.Symlink(secretFile, filepath.Join(symWS, designFilename)); symErr != nil {
		require.FailNowf(t, "test failed", "symlink DESIGN.md: %v", symErr)
	}
	var symRes TrialResult
	promoteTrialDesign(symWS, symOut, "", &symRes)
	if symRes.DesignPath != "" {
		require.FailNowf(t, "test failed", "expected empty DesignPath for symlinked DESIGN.md, got %q", symRes.DesignPath)
	}
	if _, statErr := os.Stat(filepath.Join(symOut, designFilename)); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected no output DESIGN.md for symlink source, stat err = %v", statErr)
	}

	// Unchanged seeded DESIGN.md is not promoted as trial output.
	seedWS := t.TempDir()
	seedOut := t.TempDir()
	seedPath := filepath.Join(seedWS, designFilename)
	if wErr := os.WriteFile(seedPath, []byte("# Seeded Input\n"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write seeded DESIGN.md: %v", wErr)
	}
	seededSHA := regularFileSHA256(seedPath)
	var seedRes TrialResult
	promoteTrialDesign(seedWS, seedOut, seededSHA, &seedRes)
	if seedRes.DesignPath != "" {
		require.FailNowf(t, "test failed", "expected empty DesignPath for unchanged seeded DESIGN.md, got %q", seedRes.DesignPath)
	}
	if _, statErr := os.Stat(filepath.Join(seedOut, designFilename)); !os.IsNotExist(statErr) {
		require.FailNowf(t, "test failed", "expected no output DESIGN.md for unchanged seeded file, stat err = %v", statErr)
	}

	// Copy error in promoteTrialDesign leaves DesignPath empty, and clearStaleTrialOutputs fails on non-empty dir.
	badOut := t.TempDir()
	if mkErr := os.MkdirAll(filepath.Join(badOut, designFilename, "nested"), 0o755); mkErr != nil {
		require.FailNowf(t, "test failed", "mkdir nested DESIGN.md: %v", mkErr)
	}
	if clearErr := clearStaleTrialOutputs(badOut); clearErr == nil {
		require.FailNow(t, "expected clearStaleTrialOutputs error for non-empty DESIGN.md directory")
	}
	copyWS := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(copyWS, designFilename), []byte("# Doc"), 0o644); wErr != nil {
		require.FailNowf(t, "test failed", "write DESIGN.md: %v", wErr)
	}
	var copyFailRes TrialResult
	promoteTrialDesign(copyWS, badOut, "", &copyFailRes)
	if copyFailRes.DesignPath != "" {
		require.FailNowf(t, "test failed", "expected empty DesignPath on copy error, got %q", copyFailRes.DesignPath)
	}
}

func TestSyncRefreshedCodexAuthPromotesNewer(t *testing.T) {
	t.Parallel()
	authRWDir, homeDir, runtimeHome := t.TempDir(), t.TempDir(), t.TempDir()
	canonicalAuth := filepath.Join(authRWDir, "auth.json")
	if err := os.WriteFile(canonicalAuth, []byte(`{"last_refresh":"2026-12-01T10:00:00Z","rev":"old"}`), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write canonical auth: %v", err)
	}
	if err := linkSharedCodexAuth(authRWDir, homeDir, runtimeHome); err != nil {
		require.FailNowf(t, "test failed", "linkSharedCodexAuth: %v", err)
	}
	rtAuth := filepath.Join(runtimeHome, ".codex", "auth.json")
	if err := os.Remove(rtAuth); err != nil {
		require.FailNowf(t, "test failed", "remove runtime symlink: %v", err)
	}
	wantPayload := `{"last_refresh":"2026-12-01T12:30:00Z","rev":"new"}`
	if err := os.WriteFile(rtAuth, []byte(wantPayload), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write refreshed auth: %v", err)
	}
	if err := syncRefreshedCodexAuth(authRWDir, homeDir, runtimeHome); err != nil {
		require.FailNowf(t, "test failed", "syncRefreshedCodexAuth() error = %v", err)
	}
	if got, err := os.ReadFile(canonicalAuth); err != nil || string(got) != wantPayload {
		require.FailNowf(t, "test failed", "canonical auth = %q, %v; want %q", string(got), err, wantPayload)
	}
	if fi, err := os.Stat(canonicalAuth); err != nil || fi.Mode().Perm() != 0o600 {
		require.FailNowf(t, "test failed", "canonical auth mode = %v, %v; want 0600", fi, err)
	}
}

func TestRunInnerCodexSyncErrorDoesNotFailTrial(t *testing.T) {
	t.Parallel()
	ws, homeDir, dataDir, authRWDir := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	canonicalAuth := filepath.Join(authRWDir, "auth.json")
	if err := os.WriteFile(canonicalAuth, []byte(`{"last_refresh":"2026-12-01T10:00:00Z"}`), 0o600); err != nil {
		require.FailNowf(t, "test failed", "write canonical auth: %v", err)
	}
	res, err := RunInner(context.Background(), InnerConfig{
		Engine: "codex", Mode: ModeControl, WorkspaceDir: ws, OutputDir: ws,
		ShareDir: t.TempDir(), HomeDir: homeDir, DataDir: dataDir, AuthRWDir: authRWDir,
	}, RunnerDeps{
		NewProvisioner: func(_, _ string, _ config.CredentialSources) (Syncer, error) { return &fakeSyncer{}, nil },
		NewPool: func(_ runner.PoolConfig) PoolRunner {
			rtAuth := filepath.Join(dataDir, "runtimes", "discord", ".codex", "auth.json")
			if rmErr := os.Remove(rtAuth); rmErr != nil {
				assert.Failf(t, "test failed", "remove runtime symlink: %v", rmErr)
			}
			if wErr := os.WriteFile(rtAuth, []byte(`{"last_refresh":"2026-12-01T12:00:00Z"}`), 0o600); wErr != nil {
				assert.Failf(t, "test failed", "write refreshed auth: %v", wErr)
			}
			if chErr := os.Chmod(authRWDir, 0o500); chErr != nil {
				assert.Failf(t, "test failed", "chmod authRWDir: %v", chErr)
			}
			t.Cleanup(func() {
				if chErr := os.Chmod(authRWDir, 0o700); chErr != nil {
					assert.Failf(t, "test failed", "restore authRWDir perms: %v", chErr)
				}
			})
			return &fakePoolRunner{res: &runner.TurnResult{Response: "ok"}}
		},
		ClearHooks: func(_, _ string) error { return nil },
	})
	if err != nil || res.ExitCode != 0 {
		require.FailNowf(t, "test failed", "RunInner() = (%+v, %v), want exit 0 and nil err", res, err)
	}
}
