package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial/evals/spec05/chaos"
)

type cliDeps struct {
	getenv   func(string) string
	runSuite func(context.Context, chaos.SuiteConfig) chaos.SuiteReport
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
		stdout:   stdout,
		stderr:   stderr,
	}
	return deps.execute(ctx, args)
}

func parseFlags(args []string, getenv func(string) string, stderr io.Writer) (chaos.SuiteConfig, string, error) {
	fs := flag.NewFlagSet("dockyard-chaos", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		cfg     chaos.SuiteConfig
		outPath string
	)
	bindings := []struct {
		target *string
		name   string
		envKey string
		usage  string
	}{
		{&cfg.WorkspaceDir, "workspace", "", "Path to Dockyard workspace directory"},
		{&cfg.PackagePath, "package", "", "Optional Go package path to build when workspace has multiple main packages"},
		{&cfg.BinaryPath, "binary", "", "Optional prebuilt Dockyard binary path"},
		{&cfg.DatabaseURL, "database-url", "DATABASE_URL", "PostgreSQL connection URL"},
		{&cfg.NATSURL, "nats-url", "NATS_URL", "NATS JetStream URL"},
		{&cfg.RestateIngressURL, "restate-ingress-url", "RESTATE_INGRESS_URL", "Restate ingress URL"},
		{&cfg.RestateAdminURL, "restate-admin-url", "RESTATE_ADMIN_URL", "Restate admin URL"},
		{&cfg.RestateReplayIngressURL, "restate-replay-ingress-url", "RESTATE_REPLAY_INGRESS_URL", "Restate always-replay ingress URL"},
		{&cfg.RestateReplayAdminURL, "restate-replay-admin-url", "RESTATE_REPLAY_ADMIN_URL", "Restate always-replay admin URL"},
		{&cfg.AdvertiseHost, "advertise-host", "DOCKYARD_ADVERTISE_HOST", "Host/IP advertised to Restate"},
		{&outPath, "out", "", "Optional file path for JSON report output"},
	}
	for _, b := range bindings {
		defVal := ""
		if b.envKey != "" {
			defVal = getenv(b.envKey)
		}
		fs.StringVar(b.target, b.name, defVal, b.usage)
	}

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
		return errors.New("dockyard-chaos: -workspace or -binary is required")
	case cfg.DatabaseURL == "":
		return errors.New("dockyard-chaos: -database-url or DATABASE_URL is required")
	case cfg.NATSURL == "":
		return errors.New("dockyard-chaos: -nats-url or NATS_URL is required")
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
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("dockyard-chaos: encode report: %w", err)
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return fmt.Errorf("dockyard-chaos: write report %s: %w", outPath, writeErr)
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, report.Summary())
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
