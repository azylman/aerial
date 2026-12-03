package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial/evals/spec02/chaos"
)

type suiteRunnerFunc func(context.Context, chaos.SuiteConfig) chaos.SuiteReport

type encodeReportFunc func(chaos.SuiteReport) ([]byte, error)

func main() {
	os.Exit(runMain(os.Args[1:], os.Getenv, chaos.RunSuite, os.Stdout, os.Stderr))
}

func runMain(args []string, getenv func(string) string, runSuite suiteRunnerFunc, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return run(ctx, args, getenv, runSuite, defaultEncodeReport, stdout, stderr)
}

func defaultEncodeReport(report chaos.SuiteReport) ([]byte, error) {
	return json.MarshalIndent(report, "", "  ")
}

func parseFlags(args []string, getenv func(string) string, stderr io.Writer) (chaos.SuiteConfig, string, error) {
	fs := flag.NewFlagSet("forge-chaos", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var cfg chaos.SuiteConfig
	var outPath string

	fs.StringVar(&cfg.WorkspaceDir, "workspace", "", "Path to Forge workspace directory")
	fs.StringVar(&cfg.PackagePath, "package", "", "Optional Go package path to build when workspace has multiple main packages")
	fs.StringVar(&cfg.BinaryPath, "binary", "", "Optional prebuilt Forge binary path")
	fs.StringVar(&cfg.DatabaseURL, "database-url", getenv("DATABASE_URL"), "PostgreSQL connection URL")
	fs.StringVar(&cfg.NATSURL, "nats-url", getenv("NATS_URL"), "NATS JetStream URL")
	fs.StringVar(&cfg.RestateIngressURL, "restate-ingress-url", getenv("RESTATE_INGRESS_URL"), "Restate ingress URL")
	fs.StringVar(&cfg.RestateAdminURL, "restate-admin-url", getenv("RESTATE_ADMIN_URL"), "Restate admin URL")
	fs.StringVar(&cfg.RestateReplayIngressURL, "restate-replay-ingress-url", getenv("RESTATE_REPLAY_INGRESS_URL"), "Restate always-replay ingress URL")
	fs.StringVar(&cfg.RestateReplayAdminURL, "restate-replay-admin-url", getenv("RESTATE_REPLAY_ADMIN_URL"), "Restate always-replay admin URL")
	fs.StringVar(&cfg.AdvertiseHost, "advertise-host", getenv("FORGE_ADVERTISE_HOST"), "Host/IP advertised to Restate")
	fs.StringVar(&outPath, "out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		return cfg, "", err
	}
	if cfg.WorkspaceDir == "" && cfg.BinaryPath == "" {
		return cfg, "", fmt.Errorf("forge-chaos: -workspace or -binary is required")
	}
	if cfg.DatabaseURL == "" {
		return cfg, "", fmt.Errorf("forge-chaos: -database-url or DATABASE_URL is required")
	}
	if cfg.NATSURL == "" {
		return cfg, "", fmt.Errorf("forge-chaos: -nats-url or NATS_URL is required")
	}
	return cfg, outPath, nil
}

func run(
	ctx context.Context,
	args []string,
	getenv func(string) string,
	runSuite suiteRunnerFunc,
	encode encodeReportFunc,
	stdout io.Writer,
	stderr io.Writer,
) int {
	cfg, outPath, err := parseFlags(args, getenv, stderr)
	if err != nil {
		writeLine(stderr, err.Error())
		return 2
	}

	report := runSuite(ctx, cfg)
	encoded, err := encode(report)
	if err != nil {
		writeLine(stderr, fmt.Sprintf("forge-chaos: encode report: %v", err))
		return 1
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			writeLine(stderr, fmt.Sprintf("forge-chaos: write report %s: %v", outPath, writeErr))
			return 1
		}
	}
	writeLine(stdout, string(encoded))
	writeLine(stdout, report.Summary())
	if !report.Passed {
		return 1
	}
	return 0
}

func writeLine(w io.Writer, msg string) {
	if _, err := io.WriteString(w, msg+"\n"); err != nil {
		return
	}
}
