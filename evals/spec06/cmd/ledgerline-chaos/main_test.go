package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/evals/spec06/chaos"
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
			name:         "launcher_flags_with_advertise_host",
			args:         []string{"-workspace", "/tmp/ws", "-advertise-host", "127.0.0.1"},
			dbURL:        "postgres://test",
			natsURL:      "nats://test:4222",
			suitePassed:  true,
			wantExitCode: 0,
			wantSummary:  "passed=true (1/1)",
		},
		{
			name:         "failed_suite_exits_one",
			args:         []string{"-binary", "/tmp/ledgerline"},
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
						Scenarios:   []chaos.ScenarioResult{{ID: "F1", Name: "ok", Passed: true, Detail: "good"}},
					}
				}
				return chaos.SuiteReport{
					Passed:      false,
					FailedCount: 1,
					Scenarios:   []chaos.ScenarioResult{{ID: "F1", Name: "fail", Passed: false, Detail: "bad"}},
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
		return chaos.SuiteReport{Passed: true, PassedCount: 1}
	}
	env := func(k string) string {
		switch k {
		case "DATABASE_URL":
			return "postgres://env-db"
		case "NATS_URL":
			return "nats://env-nats:4222"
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

func TestParseFlagsRestateWiring(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		args []string
		env  map[string]string
		want chaos.SuiteConfig
	}{
		{
			name: "from_env",
			args: []string{"-workspace", "/tmp/ws"},
			env: map[string]string{
				"DATABASE_URL":               "postgres://db",
				"NATS_URL":                   "nats://nats:4222",
				"RESTATE_INGRESS_URL":        "http://restate:8080",
				"RESTATE_ADMIN_URL":          "http://restate:9070",
				"RESTATE_REPLAY_INGRESS_URL": "http://replay:8080",
				"RESTATE_REPLAY_ADMIN_URL":   "http://replay:9070",
				"LEDGERLINE_ADVERTISE_HOST":  "ledgerline-env.test",
			},
			want: chaos.SuiteConfig{
				WorkspaceDir:            "/tmp/ws",
				DatabaseURL:             "postgres://db",
				NATSURL:                 "nats://nats:4222",
				RestateIngressURL:       "http://restate:8080",
				RestateAdminURL:         "http://restate:9070",
				RestateReplayIngressURL: "http://replay:8080",
				RestateReplayAdminURL:   "http://replay:9070",
				AdvertiseHost:           "ledgerline-env.test",
			},
		},
		{
			name: "flags_override_env",
			args: []string{
				"-workspace", "/tmp/ws",
				"-restate-ingress-url", "http://flag-in:8080",
				"-restate-admin-url", "http://flag-admin:9070",
				"-restate-replay-ingress-url", "http://flag-replay-in:8080",
				"-restate-replay-admin-url", "http://flag-replay-admin:9070",
				"-advertise-host", "ledgerline-flag.test",
			},
			env: map[string]string{
				"DATABASE_URL":               "postgres://db",
				"NATS_URL":                   "nats://nats:4222",
				"RESTATE_INGRESS_URL":        "http://env-in:8080",
				"RESTATE_ADMIN_URL":          "http://env-admin:9070",
				"RESTATE_REPLAY_INGRESS_URL": "http://env-replay-in:8080",
				"RESTATE_REPLAY_ADMIN_URL":   "http://env-replay-admin:9070",
				"LEDGERLINE_ADVERTISE_HOST":  "ledgerline-env-old.test",
			},
			want: chaos.SuiteConfig{
				WorkspaceDir:            "/tmp/ws",
				DatabaseURL:             "postgres://db",
				NATSURL:                 "nats://nats:4222",
				RestateIngressURL:       "http://flag-in:8080",
				RestateAdminURL:         "http://flag-admin:9070",
				RestateReplayIngressURL: "http://flag-replay-in:8080",
				RestateReplayAdminURL:   "http://flag-replay-admin:9070",
				AdvertiseHost:           "ledgerline-flag.test",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			cfg, _, err := parseFlags(tc.args, func(k string) string { return tc.env[k] }, &stderr)
			require.NoError(t, err)
			require.Equal(t, tc.want, cfg)
		})
	}
}
