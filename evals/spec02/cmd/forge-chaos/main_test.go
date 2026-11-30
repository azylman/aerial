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

	"github.com/azylman/aerial/evals/spec02/chaos"
)

func TestRunCLI(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		args         []string
		suitePassed  bool
		wantExitCode int
		wantSummary  string
	}{
		{
			name:         "missing_workspace_and_binary",
			args:         []string{},
			wantExitCode: 2,
		},
		{
			name:         "bad_flag",
			args:         []string{"-unknown-flag"},
			wantExitCode: 2,
		},
		{
			name:         "passed_suite_writes_json_and_summary",
			args:         []string{"-workspace", "/tmp/ws"},
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "Forge Chaos Suite: passed=true (1/1)",
		},
		{
			name:         "failed_suite_exits_one",
			args:         []string{"-binary", "/tmp/forge"},
			suitePassed:  false,
			wantExitCode: 1,
			wantSummary:  "Forge Chaos Suite: passed=false (0/1)",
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
						Scenarios:   []chaos.ScenarioResult{{ID: "D1", Name: "ok", Passed: true, Detail: "good"}},
					}
				}
				return chaos.SuiteReport{
					Passed:      false,
					FailedCount: 1,
					Scenarios:   []chaos.ScenarioResult{{ID: "D1", Name: "fail", Passed: false, Detail: "bad"}},
				}
			}
			env := func(k string) string {
				if k == "DATABASE_URL" {
					return "postgres://test"
				}
				if k == "FORGE_ADVERTISE_HOST" {
					return "127.0.0.1"
				}
				return ""
			}
			code := run(t.Context(), tc.args, env, stub, defaultEncodeReport, &stdout, &stderr)
			require.Equal(t, tc.wantExitCode, code)
			if tc.wantSummary != "" {
				require.Contains(t, stdout.String(), tc.wantSummary)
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
		require.Equal(t, "forge.local", cfg.AdvertiseHost)
		return chaos.SuiteReport{Passed: true, PassedCount: 1}
	}
	env := func(k string) string {
		switch k {
		case "DATABASE_URL":
			return "postgres://env-db"
		case "FORGE_ADVERTISE_HOST":
			return "forge.local"
		default:
			return ""
		}
	}
	code := run(t.Context(), []string{"-workspace", "/tmp/ws", "-out", outPath}, env, stub, defaultEncodeReport, &stdout, &stderr)
	require.Equal(t, 0, code)

	raw, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var rep chaos.SuiteReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	require.True(t, rep.Passed)

	badOut := filepath.Join(t.TempDir(), "missing", "report.json")
	code = run(t.Context(), []string{"-workspace", "/tmp/ws", "-out", badOut}, env, stub, defaultEncodeReport, &stdout, &stderr)
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "write report")

	failEncode := func(chaos.SuiteReport) ([]byte, error) {
		return nil, errors.New("encode boom")
	}
	code = run(t.Context(), []string{"-workspace", "/tmp/ws"}, env, stub, failEncode, &stdout, &stderr)
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "encode boom")

	code = runMain([]string{"-workspace", "/tmp/ws"}, env, stub, &stdout, &stderr)
	require.Equal(t, 0, code)
}
