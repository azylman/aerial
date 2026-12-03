package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/evals/spec07/grader"
)

func TestRunCLI(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		args         []string
		dbURL        string
		suitePassed  bool
		wantExitCode int
		wantSummary  string
		wantStderr   string
	}{
		{
			name:         "missing_workspace",
			args:         []string{},
			dbURL:        "postgres://test",
			wantExitCode: 2,
			wantStderr:   "-workspace is required",
		},
		{
			name:         "missing_database_url",
			args:         []string{"-workspace", "/tmp/ws"},
			wantExitCode: 2,
			wantStderr:   "DATABASE_URL is required",
		},
		{
			name:         "bad_flag",
			args:         []string{"-unknown-flag"},
			dbURL:        "postgres://test",
			wantExitCode: 2,
		},
		{
			name:         "passed_suite_writes_json_and_summary",
			args:         []string{"-workspace", "/tmp/ws"},
			dbURL:        "postgres://test",
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "passed=true (1/1)",
		},
		{
			name:         "launcher_flags_with_advertise_host",
			args:         []string{"-workspace", "/tmp/ws", "-advertise-host", "127.0.0.1"},
			dbURL:        "postgres://test",
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "passed=true (1/1)",
		},
		{
			name:         "failed_suite_exits_one",
			args:         []string{"-workspace", "/tmp/ws"},
			dbURL:        "postgres://test",
			suitePassed:  false,
			wantExitCode: 1,
			wantSummary:  "passed=false (0/1)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			stub := func(_ context.Context, _ grader.SuiteConfig) grader.SuiteReport {
				if tc.suitePassed {
					return grader.SuiteReport{
						Spec:        grader.SpecID,
						Passed:      true,
						PassedCount: 1,
						Scenarios:   []grader.ScenarioResult{{ID: "G1", Name: "ok", Passed: true, Detail: "good"}},
					}
				}
				return grader.SuiteReport{
					Spec:        grader.SpecID,
					Passed:      false,
					FailedCount: 1,
					Scenarios:   []grader.ScenarioResult{{ID: "G1", Name: "fail", Passed: false, Detail: "bad"}},
				}
			}
			env := func(k string) string {
				if k == "DATABASE_URL" {
					return tc.dbURL
				}
				return ""
			}
			deps := cliDeps{
				getenv:   env,
				runSuite: stub,
				stdout:   &stdout,
				stderr:   &stderr,
			}
			code := deps.execute(t.Context(), tc.args)
			require.Equal(t, tc.wantExitCode, code)
			if tc.wantSummary != "" {
				require.Contains(t, stdout.String(), tc.wantSummary)
			}
			if tc.wantStderr != "" {
				require.Contains(t, stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestRunCLIOutFile(t *testing.T) {
	t.Parallel()
	outPath := filepath.Join(t.TempDir(), "report.json")
	var stdout, stderr bytes.Buffer
	stub := func(_ context.Context, cfg grader.SuiteConfig) grader.SuiteReport {
		require.Equal(t, "postgres://env-db", cfg.DatabaseURL)
		return grader.SuiteReport{Spec: grader.SpecID, Passed: true, PassedCount: 1}
	}
	env := func(k string) string {
		if k == "DATABASE_URL" {
			return "postgres://env-db"
		}
		return ""
	}
	deps := cliDeps{
		getenv:   env,
		runSuite: stub,
		stdout:   &stdout,
		stderr:   &stderr,
	}
	code := deps.execute(t.Context(), []string{"-workspace", "/tmp/ws", "-out", outPath})
	require.Equal(t, 0, code)

	raw, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var rep grader.SuiteReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	require.True(t, rep.Passed)
	require.Equal(t, grader.SpecID, rep.Spec)

	badOut := filepath.Join(t.TempDir(), "missing", "report.json")
	code = deps.execute(t.Context(), []string{"-workspace", "/tmp/ws", "-out", badOut})
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "write report")

	code = runMain([]string{"-workspace", "/tmp/ws"}, env, stub, &stdout, &stderr)
	require.Equal(t, 0, code)
}
