package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/azylman/aerial/rrsi/pkg/rrsi"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeUsage(stderr)
		return 2
	}

	switch args[0] {
	case "summarize":
		return runSummarize(args[1:], stdout, stderr)
	case "check-diff":
		return runCheckDiff(args[1:], stdin, stdout, stderr)
	case "frontier":
		return runFrontier(args[1:], stdout, stderr)
	case "record":
		return runRecord(args[1:], stdin, stdout, stderr)
	case "propose":
		return runPropose(args[1:], stdin, stdout, stderr)
	case "run-round":
		return runRound(args[1:], stdout, stderr)
	case "run-matrix":
		return runMatrix(args[1:], stdout, stderr)
	default:
		writeErrf(stderr, "unknown subcommand %q\n", args[0])
		writeUsage(stderr)
		return 2
	}
}

func writeUsage(w io.Writer) {
	writeErrf(w, "usage: rrsi <summarize|check-diff|frontier|record|propose|run-round|run-matrix> [flags]\n")
}

func writeErrf(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		log.Printf("rrsi: write stderr: %v", err)
	}
}

func runSummarize(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("summarize", flag.ContinueOnError)
	fs.SetOutput(stderr)

	dir := fs.String("dir", "", "Path to run-group artifact directory")
	baselinePrefix := fs.String("baseline-prefix", "", "Optional run prefix to aggregate matching subdirectories under -dir")
	format := fs.String("format", "json", "Output format: json or markdown")
	maxBytes := fs.Int("max-transcript-bytes", rrsi.DefaultMaxTranscriptBytes, "Maximum bytes for transcript excerpts")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*dir) == "" {
		writeErrf(stderr, "summarize: -dir is required\n")
		return 2
	}

	var (
		summary rrsi.RunGroupSummary
		err     error
	)
	if strings.TrimSpace(*baselinePrefix) != "" {
		summary, err = rrsi.LoadRunGroupByPrefix(*dir, *baselinePrefix, *maxBytes)
	} else {
		summary, err = rrsi.LoadRunGroup(*dir, *maxBytes)
	}
	if err != nil {
		writeErrf(stderr, "summarize failed: %v\n", err)
		return 1
	}

	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "json":
		return writeJSON(stdout, stderr, summary)
	case "markdown":
		return writeMarkdownSummary(stdout, stderr, summary)
	default:
		writeErrf(stderr, "summarize: unsupported format %q (expected json or markdown)\n", *format)
		return 2
	}
}

func writeMarkdownSummary(stdout, stderr io.Writer, summary rrsi.RunGroupSummary) int {
	var b strings.Builder
	fmt.Fprintf(&b, "# Run Group Summary: %s\n\n", summary.Dir)
	for _, trial := range summary.Trials {
		fmt.Fprintf(&b, "- **%s** (%s): %d/%d passed, skill_loaded=%t, replay_passed=%t, duration_ms=%d\n",
			trial.Engine, trial.Mode, trial.Score.PassedCount, trial.Score.TotalScenarios,
			trial.Score.SkillLoaded, trial.Score.ReplayPassed, trial.Score.DurationMS)
		if len(trial.Score.FailedScenarioIDs) > 0 {
			fmt.Fprintf(&b, "  - failed: %s\n", strings.Join(trial.Score.FailedScenarioIDs, ", "))
		}
	}
	if _, err := io.WriteString(stdout, b.String()); err != nil {
		writeErrf(stderr, "write markdown summary: %v\n", err)
		return 1
	}
	return 0
}

func runCheckDiff(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check-diff", flag.ContinueOnError)
	fs.SetOutput(stderr)

	skill := fs.String("skill", "", "Target skill name under .agents/skills/discord/<skill>/")
	diffPath := fs.String("diff", "", "Path to unified diff file (defaults to stdin)")
	maxAdded := fs.Int("max-added-lines", 0, "Optional maximum number of added lines")
	domainsDir := fs.String("domains-dir", "", "Path to aerial-rrsi-domains repository root")
	domain := fs.String("domain", "", "Optional domain (<skill>/<domain>) within domains-dir")
	forbiddenFile := fs.String("forbidden-file", "", "Optional path to newline-delimited forbidden tokens file")
	forbiddenCSV := fs.String("forbidden", "", "Optional comma-separated extra forbidden tokens")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*skill) == "" {
		writeErrf(stderr, "check-diff: -skill is required\n")
		return 2
	}

	forbidden, err := rrsi.LoadForbiddenTokens(*domainsDir, *domain, *forbiddenFile)
	if err != nil {
		writeErrf(stderr, "check-diff: %v\n", err)
		return 2
	}
	forbidden = append(forbidden, splitCSV(*forbiddenCSV)...)

	diffBytes, err := readInputBytes(*diffPath, stdin)
	if err != nil {
		writeErrf(stderr, "check-diff: read diff: %v\n", err)
		return 1
	}

	cfg := rrsi.DiffGuardConfig{
		SkillName:       *skill,
		ForbiddenTokens: forbidden,
		MaxAddedLines:   *maxAdded,
	}
	violations := rrsi.ValidateSkillDiff(string(diffBytes), cfg)
	if violations == nil {
		violations = []rrsi.DiffViolation{}
	}
	if code := writeJSON(stdout, stderr, violations); code != 0 {
		return code
	}
	if len(violations) > 0 {
		return 1
	}
	return 0
}

func runFrontier(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("frontier", flag.ContinueOnError)
	fs.SetOutput(stderr)

	ledgerPath := fs.String("ledger", "", "Path to ledger.jsonl")
	enginesCSV := fs.String("engines", "", "Optional comma-separated engine list")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*ledgerPath) == "" {
		writeErrf(stderr, "frontier: -ledger is required\n")
		return 2
	}

	ledger, err := rrsi.LoadLedger(*ledgerPath)
	if err != nil {
		writeErrf(stderr, "frontier failed: %v\n", err)
		return 1
	}

	res := rrsi.ComputeParetoFrontier(ledger.Records, splitCSV(*enginesCSV))
	return writeJSON(stdout, stderr, res)
}

func runRecord(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	fs.SetOutput(stderr)

	ledgerPath := fs.String("ledger", "", "Path to ledger.jsonl")
	recordPath := fs.String("record", "", "Path to CandidateRecord JSON file (defaults to stdin)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*ledgerPath) == "" {
		writeErrf(stderr, "record: -ledger is required\n")
		return 2
	}

	raw, err := readInputBytes(*recordPath, stdin)
	if err != nil {
		writeErrf(stderr, "record: read input: %v\n", err)
		return 1
	}

	var rec rrsi.CandidateRecord
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		writeErrf(stderr, "record: parse candidate json: %v\n", err)
		return 1
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeErrf(stderr, "record: unexpected trailing data after candidate json\n")
		return 1
	}
	if err := rrsi.AppendLedger(*ledgerPath, rec); err != nil {
		writeErrf(stderr, "record failed: %v\n", err)
		return 1
	}
	if _, err := fmt.Fprintf(stdout, "recorded candidate %s\n", rec.ID); err != nil {
		writeErrf(stderr, "record: write stdout: %v\n", err)
		return 1
	}
	return 0
}

func runPropose(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runProposeWith(args, stdin, stdout, stderr, func(cfg rrsi.ProposerConfig) rrsi.Proposer {
		return rrsi.NewAgentProposer(cfg)
	})
}

func runProposeWith(args []string, stdin io.Reader, stdout, stderr io.Writer, newProposer func(rrsi.ProposerConfig) rrsi.Proposer) int {
	fs := flag.NewFlagSet("propose", flag.ContinueOnError)
	fs.SetOutput(stderr)

	engine := fs.String("engine", "claude", "Proposer agent CLI engine (claude or agy)")
	model := fs.String("model", "", "Optional model override for the proposer agent")
	repoURL := fs.String("repo-url", "", "Git repository URL to clone (defaults to aerial)")
	baseRef := fs.String("base-ref", "main", "Base branch or ref to branch candidate from")
	maxAdded := fs.Int("max-added-lines", 0, "Optional maximum number of added lines in candidate diff")
	domainsDir := fs.String("domains-dir", "", "Path to aerial-rrsi-domains repository root")
	domain := fs.String("domain", "", "Optional domain (<skill>/<domain>) within domains-dir")
	forbiddenFile := fs.String("forbidden-file", "", "Optional path to newline-delimited forbidden tokens file")
	forbiddenCSV := fs.String("forbidden", "", "Optional comma-separated extra forbidden tokens")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	forbidden, err := rrsi.LoadForbiddenTokens(*domainsDir, *domain, *forbiddenFile)
	if err != nil {
		writeErrf(stderr, "propose: %v\n", err)
		return 2
	}
	forbidden = append(forbidden, splitCSV(*forbiddenCSV)...)

	raw, err := io.ReadAll(stdin)
	if err != nil {
		writeErrf(stderr, "propose: read stdin: %v\n", err)
		return 1
	}

	var input rrsi.ProposalInput
	if uErr := json.Unmarshal(raw, &input); uErr != nil {
		writeErrf(stderr, "propose: parse proposal input json: %v\n", uErr)
		return 1
	}

	proposer := newProposer(rrsi.ProposerConfig{
		RepoURL:         *repoURL,
		BaseRef:         *baseRef,
		Engine:          *engine,
		Model:           *model,
		MaxAddedLines:   *maxAdded,
		ForbiddenTokens: forbidden,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	out, err := proposer.Propose(ctx, input)
	if err != nil {
		writeErrf(stderr, "propose failed: %v\n", err)
		return 1
	}

	return writeJSON(stdout, stderr, out)
}

func runRound(args []string, stdout, stderr io.Writer) int {
	return runRoundWith(args, stdout, stderr,
		func(cmd string, cmdArgs ...string) rrsi.Proposer {
			return rrsi.NewCommandProposer(cmd, cmdArgs...)
		},
		func(cfg rrsi.CriticConfig) rrsi.Critic {
			return rrsi.NewAgentCritic(cfg)
		},
	)
}

func runRoundWith(
	args []string,
	stdout, stderr io.Writer,
	newProposer func(cmd string, cmdArgs ...string) rrsi.Proposer,
	newCritic func(rrsi.CriticConfig) rrsi.Critic,
) int {
	fs := flag.NewFlagSet("run-round", flag.ContinueOnError)
	fs.SetOutput(stderr)

	evaluatorURL := fs.String("evaluator-url", rrsi.DefaultEvaluatorURL, "Base URL of rrsi-evaluator HTTP API")
	artifactsDir := fs.String("artifacts-dir", "", "Local root directory mapping evaluator /artifacts paths")
	baselineDir := fs.String("baseline-dir", "", "Optional directory containing baseline run-group artifacts")
	baselinePrefix := fs.String("baseline-prefix", "", "Optional run prefix to aggregate baseline subdirectories under -baseline-dir")
	ledgerPath := fs.String("ledger", "", "Path to ledger.jsonl")
	domain := fs.String("domain", "", "Target domain (<skill>/<domain>)")
	domainsRef := fs.String("domains-ref", "", "Optional git ref for aerial-rrsi-domains")
	runnerImage := fs.String("runner-image", "", "Optional OCI image override for trial runner container")
	domainsDir := fs.String("domains-dir", "", "Path to aerial-rrsi-domains repository root for critic denylist")
	forbiddenFile := fs.String("forbidden-file", "", "Optional path to newline-delimited forbidden tokens file")
	skill := fs.String("skill", "", "Target skill name under .agents/skills/discord/<skill>/")
	enginesCSV := fs.String("engines", strings.Join(rrsi.DefaultEngines, ","), "Comma-separated engine list")
	proposerCmd := fs.String("proposer-cmd", "", "External proposer command (and optional space-separated args)")
	criticEngine := fs.String("critic-engine", "claude", "Pre-eval semantic critic engine (claude or agy; empty disables)")
	criticModel := fs.String("critic-model", "", "Optional model override for the pre-eval semantic critic")
	stallWindow := fs.Int("stall-window", rrsi.DefaultStallWindow, "Consecutive non-improving accepted rounds before stall redirection")
	timeoutSec := fs.Int("timeout", 1800, "Per-engine trial timeout in seconds")
	runPrefix := fs.String("run-prefix", "", "Optional run ID prefix for rrsi-evaluator jobs")
	cleanup := fs.Bool("cleanup", true, "Delete rrsi-evaluator jobs after completion")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*evaluatorURL) == "" {
		writeErrf(stderr, "run-round: -evaluator-url is required\n")
		return 2
	}
	if strings.TrimSpace(*ledgerPath) == "" {
		writeErrf(stderr, "run-round: -ledger is required\n")
		return 2
	}
	if strings.TrimSpace(*domain) == "" {
		writeErrf(stderr, "run-round: -domain is required\n")
		return 2
	}
	if strings.TrimSpace(*skill) == "" {
		writeErrf(stderr, "run-round: -skill is required\n")
		return 2
	}
	cmdParts := strings.Fields(*proposerCmd)
	if len(cmdParts) == 0 {
		writeErrf(stderr, "run-round: -proposer-cmd is required\n")
		return 2
	}

	evaluator := rrsi.NewEvaluatorClient(*evaluatorURL, nil)
	proposer := newProposer(cmdParts[0], cmdParts[1:]...)
	var critic rrsi.Critic
	if strings.TrimSpace(*criticEngine) != "" && newCritic != nil {
		critic = newCritic(rrsi.CriticConfig{
			Engine: *criticEngine,
			Model:  *criticModel,
		})
	}
	runner := rrsi.NewRoundRunnerWithCritic(evaluator, proposer, critic)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, err := runner.RunRound(ctx, rrsi.RoundConfig{
		RunPrefix:      *runPrefix,
		BaselineDir:    *baselineDir,
		BaselinePrefix: *baselinePrefix,
		ArtifactsDir:   *artifactsDir,
		LedgerPath:     *ledgerPath,
		Domain:         *domain,
		DomainsRef:     *domainsRef,
		RunnerImage:    *runnerImage,
		DomainsDir:     *domainsDir,
		ForbiddenFile:  *forbiddenFile,
		SkillName:      *skill,
		Engines:        splitCSV(*enginesCSV),
		TimeoutSeconds: *timeoutSec,
		StallWindow:    *stallWindow,
		Cleanup:        *cleanup,
	})
	if err != nil {
		writeErrf(stderr, "run-round failed: %v\n", err)
		return 1
	}

	return writeJSON(stdout, stderr, res)
}

type runMatrixOutput struct {
	Matrix  rrsi.MatrixResult     `json:"matrix"`
	Summary *rrsi.RunGroupSummary `json:"summary,omitempty"`
}

func runMatrix(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run-matrix", flag.ContinueOnError)
	fs.SetOutput(stderr)

	evaluatorURL := fs.String("evaluator-url", rrsi.DefaultEvaluatorURL, "Base URL of rrsi-evaluator HTTP API")
	domain := fs.String("domain", "", "Target domain (<skill>/<domain>)")
	runPrefix := fs.String("run-prefix", "", "Optional run ID prefix for rrsi-evaluator jobs")
	enginesCSV := fs.String("engines", strings.Join(rrsi.DefaultEngines, ","), "Comma-separated engine list")
	mode := fs.String("mode", "treatment", "Trial mode (control or treatment)")
	model := fs.String("model", "", "Optional model override")
	gitRef := fs.String("git-ref", "main", "Git ref for target skill repository")
	domainsRef := fs.String("domains-ref", "", "Optional git ref for aerial-rrsi-domains")
	runnerImage := fs.String("runner-image", "", "Optional OCI image override for trial runner container")
	timeoutSec := fs.Int("timeout", 1800, "Per-engine trial timeout in seconds")
	maxConcurrency := fs.Int("max-concurrency", 0, "Maximum concurrent engine trials (0 = all engines)")
	cleanup := fs.Bool("cleanup", true, "Delete rrsi-evaluator jobs after completion")
	artifactsDir := fs.String("artifacts-dir", "", "Optional local root directory to summarize matching run artifacts")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*evaluatorURL) == "" {
		writeErrf(stderr, "run-matrix: -evaluator-url is required\n")
		return 2
	}
	if strings.TrimSpace(*domain) == "" {
		writeErrf(stderr, "run-matrix: -domain is required\n")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	evaluator := rrsi.NewEvaluatorClient(*evaluatorURL, nil)
	res, err := rrsi.RunMatrix(ctx, evaluator, rrsi.MatrixConfig{
		RunPrefix:      *runPrefix,
		Engines:        splitCSV(*enginesCSV),
		Mode:           *mode,
		Model:          *model,
		Domain:         *domain,
		DomainsRef:     *domainsRef,
		RunnerImage:    *runnerImage,
		GitRef:         *gitRef,
		TimeoutSeconds: *timeoutSec,
		MaxConcurrency: *maxConcurrency,
		Cleanup:        *cleanup,
	})
	if err != nil {
		writeErrf(stderr, "run-matrix failed: %v\n", err)
		return 1
	}

	out := runMatrixOutput{Matrix: res}
	if strings.TrimSpace(*artifactsDir) != "" {
		effectivePrefix := strings.TrimSpace(*runPrefix)
		if effectivePrefix == "" {
			effectivePrefix = "rrsi"
		}
		summary, err := rrsi.LoadRunGroupByPrefix(*artifactsDir, effectivePrefix, rrsi.DefaultMaxTranscriptBytes)
		if err != nil {
			writeErrf(stderr, "run-matrix summarize failed: %v\n", err)
			return 1
		}
		out.Summary = &summary
	}

	return writeJSON(stdout, stderr, out)
}

func readInputBytes(path string, stdin io.Reader) ([]byte, error) {
	if strings.TrimSpace(path) != "" {
		return os.ReadFile(path)
	}
	return io.ReadAll(stdin)
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		writeErrf(stderr, "encode json: %v\n", err)
		return 1
	}
	return 0
}
