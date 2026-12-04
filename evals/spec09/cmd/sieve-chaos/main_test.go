package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/evals/spec09/chaos"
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
		wantAdvHost  string
		wantIngress  string
		wantAdmin    string
	}{
		{
			name:         "missing_workspace",
			args:         []string{},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			wantExitCode: 2,
			wantStderr:   "-workspace is required",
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
			name:         "launcher_flags_with_restate_and_advertise_host",
			args:         []string{"-workspace", "/tmp/ws", "-advertise-host", "restate.local", "-restate-ingress-url", "http://restate.local:8080", "-restate-admin-url", "http://restate.local:9070"},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "passed=true (1/1)",
			wantAdvHost:  "restate.local",
			wantIngress:  "http://restate.local:8080",
			wantAdmin:    "http://restate.local:9070",
		},
		{
			name:         "failed_suite_exits_one",
			args:         []string{"-workspace", "/tmp/ws"},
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
			var gotCfg chaos.SuiteConfig
			stub := func(_ context.Context, cfg chaos.SuiteConfig) chaos.SuiteReport {
				gotCfg = cfg
				if tc.suitePassed {
					return chaos.SuiteReport{
						Spec:        chaos.SpecName,
						Passed:      true,
						PassedCount: 1,
						Scenarios:   []chaos.ScenarioResult{{ID: "W1", Name: "ok", Passed: true, Detail: "good"}},
					}
				}
				return chaos.SuiteReport{
					Spec:        chaos.SpecName,
					Passed:      false,
					FailedCount: 1,
					Scenarios:   []chaos.ScenarioResult{{ID: "W1", Name: "fail", Passed: false, Detail: "bad"}},
				}
			}
			env := func(k string) string {
				switch k {
				case "DATABASE_URL":
					return tc.dbURL
				case "NATS_URL":
					return tc.natsURL
				default:
					return ""
				}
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
			if tc.wantAdvHost != "" {
				require.Equal(t, tc.wantAdvHost, gotCfg.AdvertiseHost)
				require.Equal(t, tc.wantIngress, gotCfg.RestateIngressURL)
				require.Equal(t, tc.wantAdmin, gotCfg.RestateAdminURL)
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
		require.Equal(t, "http://restate:8080", cfg.RestateIngressURL)
		require.Equal(t, "http://restate:9070", cfg.RestateAdminURL)
		require.Equal(t, "127.0.0.1", cfg.AdvertiseHost)
		return chaos.SuiteReport{Spec: chaos.SpecName, Passed: true, PassedCount: 1}
	}
	env := func(k string) string {
		switch k {
		case "DATABASE_URL":
			return "postgres://env-db"
		case "NATS_URL":
			return "nats://env-nats:4222"
		case "RESTATE_INGRESS_URL":
			return "http://restate:8080"
		case "RESTATE_ADMIN_URL":
			return "http://restate:9070"
		default:
			return ""
		}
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
	var rep chaos.SuiteReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	require.True(t, rep.Passed)

	badOut := filepath.Join(t.TempDir(), "missing", "report.json")
	code = deps.execute(t.Context(), []string{"-workspace", "/tmp/ws", "-out", badOut})
	require.Equal(t, 1, code)
	require.Contains(t, stderr.String(), "write report")

	code = runMain([]string{"-workspace", "/tmp/ws"}, env, stub, &stdout, &stderr)
	require.Equal(t, 0, code)
}
