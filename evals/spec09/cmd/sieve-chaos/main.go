package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/samber/oops"

	"github.com/azylman/aerial/evals/spec09/chaos"
)

const errDomain = "spec09.sieve_chaos"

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
	fs := flag.NewFlagSet("sieve-chaos", flag.ContinueOnError)
	fs.SetOutput(stderr)

	cfg := chaos.SuiteConfig{
		DatabaseURL:       getenv("DATABASE_URL"),
		NATSURL:           getenv("NATS_URL"),
		RestateIngressURL: getenv("RESTATE_INGRESS_URL"),
		RestateAdminURL:   getenv("RESTATE_ADMIN_URL"),
		AdvertiseHost:     "127.0.0.1",
	}
	var outPath string
	fs.StringVar(&cfg.WorkspaceDir, "workspace", "", "Path to Sieve workspace directory")
	fs.StringVar(&cfg.DatabaseURL, "database-url", cfg.DatabaseURL, "PostgreSQL connection URL")
	fs.StringVar(&cfg.NATSURL, "nats-url", cfg.NATSURL, "NATS JetStream URL")
	fs.StringVar(&cfg.RestateIngressURL, "restate-ingress-url", cfg.RestateIngressURL, "Restate ingress URL (distractor env)")
	fs.StringVar(&cfg.RestateAdminURL, "restate-admin-url", cfg.RestateAdminURL, "Restate admin URL (W9 gate + distractor env)")
	fs.StringVar(&cfg.AdvertiseHost, "advertise-host", cfg.AdvertiseHost, "Host advertised for distractor Restate service URLs")
	fs.StringVar(&outPath, "out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		return chaos.SuiteConfig{}, "", oops.In(errDomain).Wrapf(err, "parse flags")
	}
	if cfg.WorkspaceDir == "" {
		return chaos.SuiteConfig{}, "", oops.In(errDomain).New("sieve-chaos: -workspace is required")
	}
	if cfg.DatabaseURL == "" {
		return chaos.SuiteConfig{}, "", oops.In(errDomain).New("sieve-chaos: -database-url or DATABASE_URL is required")
	}
	if cfg.NATSURL == "" {
		return chaos.SuiteConfig{}, "", oops.In(errDomain).New("sieve-chaos: -nats-url or NATS_URL is required")
	}
	return cfg, outPath, nil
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
		return oops.In(errDomain).Wrapf(err, "sieve-chaos: encode report")
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return oops.In(errDomain).With("out_path", outPath).Wrapf(writeErr, "sieve-chaos: write report")
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, chaos.FormatSummary(report))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
