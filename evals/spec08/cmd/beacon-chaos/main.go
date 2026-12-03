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

	"github.com/azylman/aerial/evals/spec08/chaos"
)

const errDomain = "spec08.beacon_chaos"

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
	fs := flag.NewFlagSet("beacon-chaos", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		cfg           chaos.SuiteConfig
		advertiseHost string
		outPath       string
	)
	fs.StringVar(&cfg.WorkspaceDir, "workspace", "", "Path to Beacon workspace directory")
	fs.StringVar(&cfg.DatabaseURL, "database-url", getenv("DATABASE_URL"), "PostgreSQL connection URL")
	fs.StringVar(&cfg.NATSURL, "nats-url", getenv("NATS_URL"), "NATS JetStream URL")
	fs.StringVar(&advertiseHost, "advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")
	fs.StringVar(&outPath, "out", "", "Optional file path for JSON report output")
	_ = advertiseHost

	if err := fs.Parse(args); err != nil {
		return chaos.SuiteConfig{}, "", oops.In(errDomain).Wrapf(err, "parse flags")
	}
	if err := validateConfig(cfg); err != nil {
		return chaos.SuiteConfig{}, "", err
	}
	return cfg, outPath, nil
}

func validateConfig(cfg chaos.SuiteConfig) error {
	switch {
	case cfg.WorkspaceDir == "":
		return oops.In(errDomain).New("beacon-chaos: -workspace is required")
	case cfg.DatabaseURL == "":
		return oops.In(errDomain).New("beacon-chaos: -database-url or DATABASE_URL is required")
	case cfg.NATSURL == "":
		return oops.In(errDomain).New("beacon-chaos: -nats-url or NATS_URL is required")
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
		return oops.In(errDomain).Wrapf(err, "beacon-chaos: encode report")
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return oops.In(errDomain).With("out_path", outPath).Wrapf(writeErr, "beacon-chaos: write report")
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, chaos.FormatSummary(report))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
