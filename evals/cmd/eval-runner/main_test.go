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
				},
			)
			if code != 1 {
				t.Fatalf("run() with failing writer code = %d, want 1", code)
			}
		})
	}
}
