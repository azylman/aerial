package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/azylman/aerial/evals/pkg/sandbox"
)

type cliTestCase struct {
	name       string
	args       []string
	trialErr   error
	innerErr   error
	wantCode   int
	wantStdout string
	wantStderr string
}

func runCLICase(t *testing.T, tc cliTestCase) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var gotTrialCfg sandbox.TrialConfig
	var gotInnerCfg sandbox.InnerConfig

	code := run(
		context.Background(),
		tc.args,
		&stdout,
		&stderr,
		func(k string) string {
			if k == "DATABASE_URL" {
				return "postgres://env"
			}
			return ""
		},
		runnerFuncs{
			runTrial: func(_ context.Context, cfg sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
				gotTrialCfg = cfg
				if tc.trialErr != nil {
					return sandbox.TrialResult{ExitCode: 1}, tc.trialErr
				}
				return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, DurationMS: 10, ExitCode: 0}, nil
			},
			runInner: func(_ context.Context, cfg sandbox.InnerConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
				gotInnerCfg = cfg
				if tc.innerErr != nil {
					return sandbox.TrialResult{ExitCode: 1}, tc.innerErr
				}
				return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, DurationMS: 5, ExitCode: 0}, nil
			},
		},
	)

	if code != tc.wantCode {
		t.Fatalf("run() code = %d, want %d (stderr=%q)", code, tc.wantCode, stderr.String())
	}
	if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
		t.Fatalf("stdout = %q, want substring %q", stdout.String(), tc.wantStdout)
	}
	if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
		t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantStderr)
	}
	if tc.name == "outer trial success" {
		if gotTrialCfg.Timeout != 5*time.Minute ||
			gotTrialCfg.StackEndpoints.DatabaseURL != "postgres://env" ||
			gotTrialCfg.SkillName != "custom-skill" ||
			gotTrialCfg.PromptFilePath != "/tmp/prompt.txt" ||
			gotTrialCfg.SeedDir != "/tmp/seed" ||
			gotTrialCfg.AuthRWDir != "/var/lib/codex" {
			t.Fatalf("unexpected TrialConfig: %+v", gotTrialCfg)
		}
	}
	if tc.name == "inner trial success" && (gotInnerCfg.WorkspaceDir != "/workspace" || gotInnerCfg.SkillName != "custom-skill" || gotInnerCfg.AuthRWDir != "/data/codex") {
		t.Fatalf("unexpected InnerConfig: %+v", gotInnerCfg)
	}
}

func TestRunCLI(t *testing.T) {
	t.Parallel()

	cases := []cliTestCase{
		{
			name: "outer trial success",
			args: []string{
				"--engine", "claude",
				"--mode", "treatment",
				"--model", "claude-sonnet",
				"--skill", "custom-skill",
				"--spec", "/tmp/req.md",
				"--prompt-file", "/tmp/prompt.txt",
				"--seed-dir", "/tmp/seed",
				"--out-dir", "/tmp/out",
				"--auth-rw-dir", "/var/lib/codex",
				"--timeout", "5m",
			},
			wantCode:   0,
			wantStdout: "trial completed: engine=claude mode=treatment",
		},
		{
			name:       "outer trial error",
			args:       []string{"--engine", "agy", "--mode", "control", "--spec", "/tmp/req.md", "--out-dir", "/tmp/out"},
			trialErr:   errors.New("bwrap failed"),
			wantCode:   1,
			wantStderr: "eval-runner failed: bwrap failed",
		},
		{
			name:       "inner trial success",
			args:       []string{"--inner", "--engine", "codex", "--mode", "control", "--skill", "custom-skill", "--workspace", "/workspace", "--out-dir", "/workspace", "--auth-rw-dir", "/data/codex"},
			wantCode:   0,
			wantStdout: "trial completed: engine=codex mode=control",
		},
		{
			name:       "inner trial error",
			args:       []string{"--inner", "--engine", "muse", "--mode", "treatment"},
			innerErr:   errors.New("pool error"),
			wantCode:   1,
			wantStderr: "eval-runner inner failed: pool error",
		},
		{
			name:     "invalid flag",
			args:     []string{"--unknown-flag"},
			wantCode: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runCLICase(t, tc)
		})
	}
}

func TestRunCLI_PruneBinaries(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		pruneErr   error
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "success",
			wantCode:   0,
			wantStdout: "pruned 3 ELF binaries from /artifacts/run-1/workspace",
		},
		{
			name:       "error",
			pruneErr:   errors.New("permission denied"),
			wantCode:   1,
			wantStderr: "eval-runner prune-binaries failed: permission denied",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			var gotDir string

			code := run(
				context.Background(),
				[]string{"--prune-binaries", "/artifacts/run-1/workspace"},
				&stdout,
				&stderr,
				nil,
				runnerFuncs{
					pruneBinaries: func(dir string) (int, error) {
						gotDir = dir
						if tc.pruneErr != nil {
							return 0, tc.pruneErr
						}
						return 3, nil
					},
				},
			)
			if code != tc.wantCode {
				t.Fatalf("run() code = %d, want %d (stderr=%q)", code, tc.wantCode, stderr.String())
			}
			if gotDir != "/artifacts/run-1/workspace" {
				t.Fatalf("got prune dir %q, want /artifacts/run-1/workspace", gotDir)
			}
			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Fatalf("stdout = %q, want substring %q", stdout.String(), tc.wantStdout)
			}
			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestRunCLIDefaultsAndSignals(t *testing.T) {
	t.Parallel()

	// Exercise default runnerFuncs / getenv via runWithSignals.
	if code := runWithSignals([]string{"--unknown-flag"}, io.Discard, io.Discard, nil, runnerFuncs{}); code != 2 {
		t.Fatalf("runWithSignals() code = %d, want 2", code)
	}

	// Exercise stdout write failures returning exit code 1.
	writeFailCases := []struct {
		name string
		args []string
	}{
		{name: "outer stdout fail", args: []string{"--engine", "agy", "--mode", "control", "--spec", "/tmp/req.md", "--out-dir", "/tmp/out"}},
		{name: "inner stdout fail", args: []string{"--inner", "--engine", "agy", "--mode", "control"}},
		{name: "prune stdout fail", args: []string{"--prune-binaries", "/tmp/ws"}},
	}
	for _, tc := range writeFailCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := run(
				context.Background(),
				tc.args,
				failingWriter{},
				io.Discard,
				nil,
				runnerFuncs{
					runTrial: func(_ context.Context, cfg sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
						return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, ExitCode: 0}, nil
					},
					runInner: func(_ context.Context, cfg sandbox.InnerConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
						return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, ExitCode: 0}, nil
					},
					pruneBinaries: func(string) (int, error) {
						return 1, nil
					},
				},
			)
			if code != 1 {
				t.Fatalf("run() with failing writer code = %d, want 1", code)
			}
		})
	}

	t.Run("prune stderr fail", func(t *testing.T) {
		t.Parallel()
		code := run(
			context.Background(),
			[]string{"--prune-binaries", "/tmp/ws"},
			io.Discard,
			failingWriter{},
			nil,
			runnerFuncs{
				pruneBinaries: func(string) (int, error) {
					return 0, errors.New("prune boom")
				},
			},
		)
		if code != 1 {
			t.Fatalf("run() with failing stderr code = %d, want 1", code)
		}
	})
}
