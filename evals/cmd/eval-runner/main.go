package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/azylman/aerial/evals/pkg/sandbox"
)

type runnerFuncs struct {
	runTrial      func(ctx context.Context, cfg sandbox.TrialConfig, deps sandbox.RunnerDeps) (sandbox.TrialResult, error)
	runInner      func(ctx context.Context, cfg sandbox.InnerConfig, deps sandbox.RunnerDeps) (sandbox.TrialResult, error)
	pruneBinaries func(dir string) (int, error)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string, fns runnerFuncs) int {
	if fns.runTrial == nil {
		fns.runTrial = sandbox.RunTrial
	}
	if fns.runInner == nil {
		fns.runInner = sandbox.RunInner
	}
	if fns.pruneBinaries == nil {
		fns.pruneBinaries = sandbox.PruneELFBinaries
	}
	if getenv == nil {
		getenv = os.Getenv
	}

	fs := flag.NewFlagSet("eval-runner", flag.ContinueOnError)
	fs.SetOutput(stderr)

	engine := fs.String("engine", "agy", "Agent engine (agy, claude, codex, muse)")
	mode := fs.String("mode", sandbox.ModeControl, "Trial mode (control or treatment)")
	model := fs.String("model", "", "Model identifier")
	skillName := fs.String("skill", "", "Target skill directory name (default: system-design-resilience)")
	specPath := fs.String("spec", "", "Path to requirements.md spec file")
	promptFile := fs.String("prompt-file", "", "Path to custom prompt file (overrides canonical eval prompt)")
	seedDir := fs.String("seed-dir", "", "Path to fixture directory seeded into /workspace before trial")
	outDir := fs.String("out-dir", "", "Output directory for sterile workspace and trial-result.json")
	timeout := fs.Duration("timeout", 30*time.Minute, "Trial wall-clock timeout")
	databaseURL := fs.String("database-url", getenv("DATABASE_URL"), "PostgreSQL connection URL")
	natsURL := fs.String("nats-url", getenv("NATS_URL"), "NATS connection URL")
	restateIngressURL := fs.String("restate-ingress-url", getenv("RESTATE_INGRESS_URL"), "Restate ingress URL")
	restateAdminURL := fs.String("restate-admin-url", getenv("RESTATE_ADMIN_URL"), "Restate admin URL")
	restateAdvertiseURL := fs.String("restate-advertise-url", getenv("RESTATE_ADVERTISE_URL"), "Restate advertise URL")
	authFile := fs.String("auth-file", "", "Single auth file path for active engine")
	authRWDir := fs.String("auth-rw-dir", "", "Shared writable auth directory for codex engine")
	sourceAerialDir := fs.String("source-aerial-dir", "/share/aerial", "Source aerial directory")
	inner := fs.Bool("inner", false, "Internal re-exec mode inside bubblewrap")
	workspace := fs.String("workspace", "/workspace", "Workspace directory inside sandbox")
	skillSHA := fs.String("skill-sha", "", "SHA-256 of treatment skill SKILL.md")
	pruneBinaries := fs.String("prune-binaries", "", "Directory to strip compiled ELF binaries from and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *pruneBinaries != "" {
		removed, err := fns.pruneBinaries(*pruneBinaries)
		if err != nil {
			if _, wErr := fmt.Fprintf(stderr, "eval-runner prune-binaries failed: %v\n", err); wErr != nil {
				log.Printf("eval-runner prune-binaries: write stderr: %v", wErr)
			}
			return 1
		}
		if _, wErr := fmt.Fprintf(stdout, "pruned %d ELF binaries from %s\n", removed, *pruneBinaries); wErr != nil {
			return 1
		}
		return 0
	}

	var (
		res   sandbox.TrialResult
		err   error
		label = "eval-runner"
	)
	if *inner {
		label = "eval-runner inner"
		res, err = fns.runInner(ctx, sandbox.InnerConfig{
			Engine:       *engine,
			Mode:         *mode,
			Model:        *model,
			SkillName:    *skillName,
			WorkspaceDir: *workspace,
			OutputDir:    *outDir,
			AuthFilePath: *authFile,
			AuthRWDir:    *authRWDir,
			Timeout:      *timeout,
			SkillSHA:     *skillSHA,
		}, sandbox.DefaultRunnerDeps())
	} else {
		cfg := sandbox.TrialConfig{
			Engine:          *engine,
			Mode:            *mode,
			Model:           *model,
			SkillName:       *skillName,
			SpecPath:        *specPath,
			PromptFilePath:  *promptFile,
			SeedDir:         *seedDir,
			OutputDir:       *outDir,
			SourceAerialDir: *sourceAerialDir,
			AuthFilePath:    *authFile,
			AuthRWDir:       *authRWDir,
			Timeout:         *timeout,
			StackEndpoints: sandbox.StackEndpoints{
				DatabaseURL:         *databaseURL,
				NATSURL:             *natsURL,
				RestateIngressURL:   *restateIngressURL,
				RestateAdminURL:     *restateAdminURL,
				RestateAdvertiseURL: *restateAdvertiseURL,
			},
		}
		res, err = fns.runTrial(ctx, cfg, sandbox.DefaultRunnerDeps())
	}

	if err != nil {
		if _, wErr := fmt.Fprintf(stderr, "%s failed: %v\n", label, err); wErr != nil {
			log.Printf("%s: write stderr: %v", label, wErr)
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
