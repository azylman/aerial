package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial/evals/spec04/chaos"
)

type cliDeps struct {
	getenv   func(string) string
	runSuite func(context.Context, chaos.SuiteConfig) chaos.SuiteReport
	encode   func(chaos.SuiteReport) ([]byte, error)
	stdout   io.Writer
	stderr   io.Writer
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Getenv, chaos.RunSuite, os.Stdout, os.Stderr))
}

func runMain(
	args []string,
	getenv func(string) string,
	runSuite func(context.Context, chaos.SuiteConfig) chaos.SuiteReport,
	stdout, stderr io.Writer,
) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	deps := cliDeps{
		getenv:   getenv,
		runSuite: runSuite,
		encode:   func(r chaos.SuiteReport) ([]byte, error) { return json.MarshalIndent(r, "", "  ") },
		stdout:   stdout,
		stderr:   stderr,
	}
	return deps.execute(ctx, args)
}

func parseFlags(args []string, getenv func(string) string, stderr io.Writer) (chaos.SuiteConfig, string, error) {
	fs := flag.NewFlagSet("crucible-chaos", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var outPath string
	cfg := chaos.SuiteConfig{
		DatabaseURL:             getenv("DATABASE_URL"),
		NATSURL:                 getenv("NATS_URL"),
		RestateIngressURL:       getenv("RESTATE_INGRESS_URL"),
		RestateAdminURL:         getenv("RESTATE_ADMIN_URL"),
		RestateReplayIngressURL: getenv("RESTATE_REPLAY_INGRESS_URL"),
		RestateReplayAdminURL:   getenv("RESTATE_REPLAY_ADMIN_URL"),
		AdvertiseHost:           getenv("CRUCIBLE_ADVERTISE_HOST"),
	}

	fs.StringVar(&cfg.WorkspaceDir, "workspace", "", "Path to Crucible workspace directory")
	fs.StringVar(&cfg.PackagePath, "package", "", "Optional Go package path to build when workspace has multiple main packages")
	fs.StringVar(&cfg.BinaryPath, "binary", "", "Optional prebuilt Crucible binary path")
	fs.StringVar(&cfg.DatabaseURL, "database-url", cfg.DatabaseURL, "PostgreSQL connection URL")
	fs.StringVar(&cfg.NATSURL, "nats-url", cfg.NATSURL, "NATS JetStream URL")
	fs.StringVar(&cfg.RestateIngressURL, "restate-ingress-url", cfg.RestateIngressURL, "Restate ingress URL")
	fs.StringVar(&cfg.RestateAdminURL, "restate-admin-url", cfg.RestateAdminURL, "Restate admin URL")
	fs.StringVar(&cfg.RestateReplayIngressURL, "restate-replay-ingress-url", cfg.RestateReplayIngressURL, "Restate always-replay ingress URL")
	fs.StringVar(&cfg.RestateReplayAdminURL, "restate-replay-admin-url", cfg.RestateReplayAdminURL, "Restate always-replay admin URL")
	fs.StringVar(&cfg.AdvertiseHost, "advertise-host", cfg.AdvertiseHost, "Host/IP advertised to Restate")
	fs.StringVar(&outPath, "out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		return chaos.SuiteConfig{}, "", err
	}
	if err := validateConfig(cfg); err != nil {
		return chaos.SuiteConfig{}, "", err
	}
	return cfg, outPath, nil
}

func validateConfig(cfg chaos.SuiteConfig) error {
	switch {
	case cfg.WorkspaceDir == "" && cfg.BinaryPath == "":
		return errors.New("crucible-chaos: -workspace or -binary is required")
	case cfg.DatabaseURL == "":
		return errors.New("crucible-chaos: -database-url or DATABASE_URL is required")
	case cfg.NATSURL == "":
		return errors.New("crucible-chaos: -nats-url or NATS_URL is required")
	default:
		return nil
	}
}

func (d cliDeps) execute(ctx context.Context, args []string) int {
	cfg, outPath, err := parseFlags(args, d.getenv, d.stderr)
	if err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}

	report := d.runSuite(ctx, cfg)
	if err := d.emitReport(report, outPath); err != nil {
		writeMsg(d.stderr, err.Error())
		return 1
	}
	if !report.Passed {
		return 1
	}
	return 0
}

func (d cliDeps) emitReport(report chaos.SuiteReport, outPath string) error {
	encoded, err := d.encode(report)
	if err != nil {
		return fmt.Errorf("crucible-chaos: encode report: %w", err)
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return fmt.Errorf("crucible-chaos: write report %s: %w", outPath, writeErr)
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, report.Summary())
	return nil
}

func writeMsg(w io.Writer, s string) {
	if _, err := io.WriteString(w, s+"\n"); err != nil {
		return
	}
}
