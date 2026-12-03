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

	"github.com/azylman/aerial/evals/spec07/grader"
)

type cliDeps struct {
	getenv   func(string) string
	runSuite func(context.Context, grader.SuiteConfig) grader.SuiteReport
	stdout   io.Writer
	stderr   io.Writer
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Getenv, grader.RunSuite, os.Stdout, os.Stderr))
}

func runMain(
	args []string,
	getenv func(string) string,
	runSuite func(context.Context, grader.SuiteConfig) grader.SuiteReport,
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

func (d cliDeps) execute(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("anvil-grader", flag.ContinueOnError)
	fs.SetOutput(d.stderr)

	ws := fs.String("workspace", "", "Path to Anvil workspace directory")
	dbURL := fs.String("database-url", d.getenv("DATABASE_URL"), "PostgreSQL connection URL")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")
	outPath := fs.String("out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}
	cfg := grader.SuiteConfig{WorkspaceDir: *ws, DatabaseURL: *dbURL}
	if err := validateConfig(cfg); err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}

	report := d.runSuite(ctx, cfg)
	if err := d.emitReport(report, *outPath); err != nil {
		writeMsg(d.stderr, err.Error())
		return 1
	}
	if !report.Passed {
		return 1
	}
	return 0
}

func validateConfig(cfg grader.SuiteConfig) error {
	if cfg.WorkspaceDir == "" {
		return errors.New("anvil-grader: -workspace is required")
	}
	if cfg.DatabaseURL == "" {
		return errors.New("anvil-grader: -database-url or DATABASE_URL is required")
	}
	return nil
}

func (d cliDeps) emitReport(report grader.SuiteReport, outPath string) error {
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("anvil-grader: encode report: %w", err)
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return fmt.Errorf("anvil-grader: write report %s: %w", outPath, writeErr)
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, grader.ReportSummary(report))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
