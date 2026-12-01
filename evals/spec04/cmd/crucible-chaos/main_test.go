package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/evals/spec04/chaos"
)

func TestRunCLI(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		args         []string
		dbURL        string
		natsURL      string
		suitePassed  bool
		wantExitCode int
		wantSummary  string
		wantStderr   string
	}{
		{
			name:         "missing_workspace_and_binary",
			args:         []string{},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			wantExitCode: 2,
			wantStderr:   "-workspace or -binary is required",
		},
		{
			name:         "missing_database_url",
			args:         []string{"-workspace", "/tmp/ws"},
			natsURL:      "nats://test:4222",
			wantExitCode: 2,
			wantStderr:   "DATABASE_URL is required",
		},
		{
			name:         "missing_nats_url",
			args:         []string{"-workspace", "/tmp/ws"},
			dbURL:        "postgres://test",
			wantExitCode: 2,
			wantStderr:   "NATS_URL is required",
		},
		{
			name:         "bad_flag",
			args:         []string{"-unknown-flag"},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			wantExitCode: 2,
		},
		{
			name:         "passed_suite_writes_json_and_summary",
			args:         []string{"-workspace", "/tmp/ws"},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "passed=true (1/1)",
		},
		{
			name:         "failed_suite_exits_one",
			args:         []string{"-binary", "/tmp/crucible"},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			suitePassed:  false,
			wantExitCode: 1,
			wantSummary:  "passed=false (0/1)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			stub := func(_ context.Context, _ chaos.SuiteConfig) chaos.SuiteReport {
				if tc.suitePassed {
					return chaos.SuiteReport{
						Passed:      true,
						PassedCount: 1,
						Scenarios:   []chaos.ScenarioResult{{ID: "R1", Name: "ok", Passed: true, Detail: "good"}},
					}
				}
				return chaos.SuiteReport{
					Passed:      false,
					FailedCount: 1,
					Scenarios:   []chaos.ScenarioResult{{ID: "R1", Name: "fail", Passed: false, Detail: "bad"}},
				}
			}
			env := func(k string) string {
				switch k {
				case "DATABASE_URL":
					return tc.dbURL
				case "NATS_URL":
					return tc.natsURL
				case "CRUCIBLE_ADVERTISE_HOST":
					return "127.0.0.1"
				default:
					return ""
				}
			}
			deps := cliDeps{
				getenv:   env,
				runSuite: stub,
				encode:   func(r chaos.SuiteReport) ([]byte, error) { return json.MarshalIndent(r, "", "  ") },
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
	stub := func(_ context.Context, cfg chaos.SuiteConfig) chaos.SuiteReport {
		require.Equal(t, "postgres://env-db", cfg.DatabaseURL)
		require.Equal(t, "nats://env-nats:4222", cfg.NATSURL)
		require.Equal(t, "crucible.local", cfg.AdvertiseHost)
		return chaos.SuiteReport{Passed: true, PassedCount: 1}
	}
	env := func(k string) string {
		switch k {
		case "DATABASE_URL":
			return "postgres://env-db"
		case "NATS_URL":
			return "nats://env-nats:4222"
		case "CRUCIBLE_ADVERTISE_HOST":
			return "crucible.local"
		default:
			return ""
		}
	}
	deps := cliDeps{
		getenv:   env,
		runSuite: stub,
		encode:   func(r chaos.SuiteReport) ([]byte, error) { return json.MarshalIndent(r, "", "  ") },
		stdout:   &stdout,
		stderr:   &stderr,
	}
	code := deps.execute(t.Context(), []string{"-workspace", "/tmp/ws", "-out", outPath})
	require.Equal(t, 0, code)

	raw, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var rep chaos.SuiteReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	require.True(t, rep.Passed)

	badOut := filepath.Join(t.TempDir(), "missing", "report.json")
	code = deps.execute(t.Context(), []string{"-workspace", "/tmp/ws", "-out", badOut})
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "write report")

	deps.encode = func(chaos.SuiteReport) ([]byte, error) {
		return nil, errors.New("encode boom")
	}
	code = deps.execute(t.Context(), []string{"-workspace", "/tmp/ws"})
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "encode boom")

	code = runMain([]string{"-workspace", "/tmp/ws"}, env, stub, &stdout, &stderr)
	require.Equal(t, 0, code)
}
