package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/azylman/aerial/evals/pkg/sandbox"
)

type runnerFuncs struct {
	runTrial func(ctx context.Context, cfg sandbox.TrialConfig, deps sandbox.RunnerDeps) (sandbox.TrialResult, error)
	runInner func(ctx context.Context, cfg sandbox.InnerConfig, deps sandbox.RunnerDeps) (sandbox.TrialResult, error)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string, fns runnerFuncs) int {
	if fns.runTrial == nil {
		fns.runTrial = sandbox.RunTrial
	}
	if fns.runInner == nil {
		fns.runInner = sandbox.RunInner
	}
	if getenv == nil {
		getenv = os.Getenv
	}

	fs := flag.NewFlagSet("eval-runner", flag.ContinueOnError)
	fs.SetOutput(stderr)

	engine := fs.String("engine", "agy", "Agent engine (agy, claude, codex, muse)")
	mode := fs.String("mode", sandbox.ModeControl, "Trial mode (control or treatment)")
	model := fs.String("model", "", "Model identifier")
	specPath := fs.String("spec", "", "Path to requirements.md spec file")
	outDir := fs.String("out-dir", "", "Output directory for sterile workspace and trial-result.json")
	timeout := fs.Duration("timeout", 30*time.Minute, "Trial wall-clock timeout")
	databaseURL := fs.String("database-url", getenv("DATABASE_URL"), "PostgreSQL connection URL")
	natsURL := fs.String("nats-url", getenv("NATS_URL"), "NATS connection URL")
	restateIngressURL := fs.String("restate-ingress-url", getenv("RESTATE_INGRESS_URL"), "Restate ingress URL")
	restateAdminURL := fs.String("restate-admin-url", getenv("RESTATE_ADMIN_URL"), "Restate admin URL")
	restateAdvertiseURL := fs.String("restate-advertise-url", getenv("RESTATE_ADVERTISE_URL"), "Restate advertise URL")
	authFile := fs.String("auth-file", "", "Single auth file path for active engine")
	sourceAerialDir := fs.String("source-aerial-dir", "/share/aerial", "Source aerial directory")
	inner := fs.Bool("inner", false, "Internal re-exec mode inside bubblewrap")
	workspace := fs.String("workspace", "/workspace", "Workspace directory inside sandbox")
	skillSHA := fs.String("skill-sha", "", "SHA-256 of treatment skill SKILL.md")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *inner {
		res, err := fns.runInner(ctx, sandbox.InnerConfig{
			Engine:       *engine,
			Mode:         *mode,
			Model:        *model,
			WorkspaceDir: *workspace,
			OutputDir:    *outDir,
			AuthFilePath: *authFile,
			Timeout:      *timeout,
			SkillSHA:     *skillSHA,
		}, sandbox.DefaultRunnerDeps())
		if err != nil {
			if _, wErr := fmt.Fprintf(stderr, "eval-runner inner failed: %v\n", err); wErr != nil {
				return 1
			}
			return 1
		}
		if _, wErr := fmt.Fprintf(stdout, "trial completed: engine=%s mode=%s duration_ms=%d exit_code=%d\n",
			res.Engine, res.Mode, res.DurationMS, res.ExitCode); wErr != nil {
			return 1
		}
		return res.ExitCode
	}

	cfg := sandbox.TrialConfig{
		Engine:          *engine,
		Mode:            *mode,
		Model:           *model,
		SpecPath:        *specPath,
		OutputDir:       *outDir,
		SourceAerialDir: *sourceAerialDir,
		AuthFilePath:    *authFile,
		Timeout:         *timeout,
		StackEndpoints: sandbox.StackEndpoints{
			DatabaseURL:         *databaseURL,
			NATSURL:             *natsURL,
			RestateIngressURL:   *restateIngressURL,
			RestateAdminURL:     *restateAdminURL,
			RestateAdvertiseURL: *restateAdvertiseURL,
		},
	}

	res, err := fns.runTrial(ctx, cfg, sandbox.DefaultRunnerDeps())
	if err != nil {
		if _, wErr := fmt.Fprintf(stderr, "eval-runner failed: %v\n", err); wErr != nil {
			return 1
		}
		return 1
	}
	if _, wErr := fmt.Fprintf(stdout, "trial completed: engine=%s mode=%s duration_ms=%d exit_code=%d\n",
		res.Engine, res.Mode, res.DurationMS, res.ExitCode); wErr != nil {
		return 1
	}
	return res.ExitCode
}

func runWithSignals(args []string, stdout, stderr io.Writer, getenv func(string) string, fns runnerFuncs) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return run(ctx, args, stdout, stderr, getenv, fns)
}

func main() {
	os.Exit(runWithSignals(os.Args[1:], os.Stdout, os.Stderr, os.Getenv, runnerFuncs{}))
}
