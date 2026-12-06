package rrsi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"
)

// ProposalInput is the structured JSON payload sent to a Proposer.
type ProposalInput struct {
	SkillName       string            `json:"skill_name"`
	Domain          string            `json:"domain"`
	Engines         []string          `json:"engines"`
	ParentID        string            `json:"parent_id,omitempty"`
	ParentGitRef    string            `json:"parent_git_ref,omitempty"`
	BaselineSummary RunGroupSummary   `json:"baseline_summary"`
	Ledger          []CandidateRecord `json:"ledger,omitempty"`
	Frontier        ParetoResult      `json:"frontier"`
	Stall           StallState        `json:"stall,omitempty"`
}

// ProposalOutput is the structured JSON payload returned by a Proposer.
type ProposalOutput struct {
	CandidateID    string   `json:"candidate_id,omitempty"`
	ParentID       string   `json:"parent_id,omitempty"`
	Hypothesis     string   `json:"hypothesis"`
	TargetFailures []string `json:"target_failures,omitempty"`
	GitRef         string   `json:"git_ref"`
	Diff           string   `json:"diff"`
	DiffSummary    string   `json:"diff_summary,omitempty"`
	SkillBytes     int      `json:"skill_bytes,omitempty"`
}

// Proposer generates a candidate skill revision given baseline artifacts and ledger history.
type Proposer interface {
	Propose(ctx context.Context, input ProposalInput) (ProposalOutput, error)
}

// CommandProposer invokes an external CLI command with ProposalInput JSON on stdin
// and parses ProposalOutput JSON from stdout.
type CommandProposer struct {
	Command string
	Args    []string
	runFn   func(ctx context.Context, command string, args []string, stdin []byte) ([]byte, error)
}

// NewCommandProposer constructs a CommandProposer for an external proposer binary.
func NewCommandProposer(command string, args ...string) *CommandProposer {
	return &CommandProposer{
		Command: strings.TrimSpace(command),
		Args:    args,
	}
}

// Propose marshals input to JSON on stdin, executes the configured command, and parses stdout JSON.
func (p *CommandProposer) Propose(ctx context.Context, input ProposalInput) (ProposalOutput, error) {
	if strings.TrimSpace(p.Command) == "" {
		return ProposalOutput{}, oops.In(errDomain).New("proposer command is required")
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Wrapf(err, "marshal proposal input")
	}

	var stdout []byte
	if p.runFn != nil {
		stdout, err = p.runFn(ctx, p.Command, p.Args, payload)
	} else {
		stdout, err = execProposerCommand(ctx, p.Command, p.Args, payload)
	}
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Wrapf(err, "run proposer command %q", p.Command)
	}

	var out ProposalOutput
	if err := json.Unmarshal(stdout, &out); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Wrapf(err, "parse proposer output")
	}
	if strings.TrimSpace(out.GitRef) == "" {
		return ProposalOutput{}, oops.In(errDomain).New("proposer output missing git_ref")
	}
	return out, nil
}

func execProposerCommand(ctx context.Context, command string, args []string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return nil, oops.In(errDomain).Errorf("%w: %s", err, errText)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// RoundConfig configures a single outer-loop evolution round.
type RoundConfig struct {
	RunPrefix          string
	BaselineDir        string
	BaselinePrefix     string
	ArtifactsDir       string
	LedgerPath         string
	Domain             string
	DomainsRef         string
	RunnerImage        string
	DomainsDir         string
	ForbiddenFile      string
	SkillName          string
	Mode               string
	Model              string
	Engines            []string
	TimeoutSeconds     int
	MaxConcurrency     int
	MaxAddedLines      int
	ForbiddenTokens    []string
	MaxTranscriptBytes int
	StallWindow        int
	Cleanup            bool
}

// RoundResult captures the outcome of a single outer-loop evolution round.
type RoundResult struct {
	Candidate     CandidateRecord `json:"candidate"`
	Violations    []DiffViolation `json:"violations,omitempty"`
	CriticVerdict *CriticVerdict  `json:"critic_verdict,omitempty"`
	Matrix        *MatrixResult   `json:"matrix,omitempty"`
	Frontier      ParetoResult    `json:"frontier"`
}

// RoundRunner orchestrates a single outer-loop skill evolution round.
type RoundRunner struct {
	evaluator *EvaluatorClient
	proposer  Proposer
	critic    Critic
	now       func() time.Time
}

// NewRoundRunner constructs a RoundRunner with explicit EvaluatorClient and Proposer dependencies.
func NewRoundRunner(evaluator *EvaluatorClient, proposer Proposer) *RoundRunner {
	return NewRoundRunnerWithCritic(evaluator, proposer, nil)
}

// NewRoundRunnerWithCritic constructs a RoundRunner with an optional pre-eval semantic Critic.
func NewRoundRunnerWithCritic(evaluator *EvaluatorClient, proposer Proposer, critic Critic) *RoundRunner {
	return &RoundRunner{
		evaluator: evaluator,
		proposer:  proposer,
		critic:    critic,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// RunRound loads baseline artifacts and ledger history, invokes the Proposer, enforces the RRSI
// diff gate, runs the full parallel engine matrix, ingests resulting artifacts, appends the
// CandidateRecord to ledger.jsonl, and recomputes the Pareto frontier.
func (r *RoundRunner) RunRound(ctx context.Context, cfg RoundConfig) (RoundResult, error) {
	if r.proposer == nil {
		return RoundResult{}, oops.In(errDomain).New("proposer is required")
	}
	if err := prepareRoundConfig(&cfg); err != nil {
		return RoundResult{}, err
	}

	engines := cfg.Engines
	if len(engines) == 0 {
		engines = DefaultEngines
	}

	baseline, err := loadBaselineSummary(cfg)
	if err != nil {
		return RoundResult{}, err
	}

	ledger, err := LoadLedger(cfg.LedgerPath)
	if err != nil {
		return RoundResult{}, oops.In(errDomain).Wrapf(err, "load ledger")
	}
	currentFrontier := ComputeParetoFrontier(ledger.Records, engines)

	var parentID, parentGitRef string
	if parent, ok := SelectFrontierParent(ledger.Records, currentFrontier); ok {
		parentID = parent.ID
		parentGitRef = strings.TrimSpace(parent.GitRef)
	}

	stall := DetectStall(ledger.Records, parentID, cfg.StallWindow)

	proposal, err := r.proposer.Propose(ctx, ProposalInput{
		SkillName:       cfg.SkillName,
		Domain:          cfg.Domain,
		Engines:         engines,
		ParentID:        parentID,
		ParentGitRef:    parentGitRef,
		BaselineSummary: baseline,
		Ledger:          ledger.Records,
		Frontier:        currentFrontier,
		Stall:           stall,
	})
	if err != nil {
		return RoundResult{}, oops.In(errDomain).Wrapf(err, "propose candidate")
	}

	now := r.now()
	candID := strings.TrimSpace(proposal.CandidateID)
	if candID == "" {
		candID = fmt.Sprintf("cand-%d", now.Unix())
	}

	violations := validateProposalDiff(proposal.Diff, cfg)
	if len(violations) > 0 {
		rec := CandidateRecord{
			ID:              candID,
			ParentID:        proposal.ParentID,
			GitRef:          proposal.GitRef,
			SkillName:       cfg.SkillName,
			Hypothesis:      proposal.Hypothesis,
			TargetFailures:  proposal.TargetFailures,
			DiffSummary:     proposal.DiffSummary,
			SkillBytes:      proposal.SkillBytes,
			EngineScores:    map[string]EngineScore{},
			Accepted:        false,
			RejectionReason: formatDiffViolations(violations),
			CreatedAt:       now,
		}
		if appendErr := AppendLedger(cfg.LedgerPath, rec); appendErr != nil {
			return RoundResult{}, oops.In(errDomain).Wrapf(appendErr, "append rejected candidate")
		}
		return RoundResult{
			Candidate:  rec,
			Violations: violations,
			Frontier:   currentFrontier,
		}, nil
	}

	criticVerdict, rejectedRes, err := r.runCriticGate(ctx, cfg, candID, proposal, ledger.Records, currentFrontier, now)
	if err != nil {
		return RoundResult{}, err
	}
	if rejectedRes != nil {
		return *rejectedRes, nil
	}

	if r.evaluator == nil {
		return RoundResult{}, oops.In(errDomain).New("evaluator client is required")
	}

	runPrefix := strings.TrimSpace(cfg.RunPrefix)
	if runPrefix == "" {
		runPrefix = candID
	}

	matrixRes, err := RunMatrix(ctx, r.evaluator, buildRoundMatrixConfig(cfg, runPrefix, proposal.GitRef, engines))
	if err != nil {
		return RoundResult{}, oops.In(errDomain).Wrapf(err, "run evaluation matrix")
	}

	engineScores, err := loadCandidateEngineScores(cfg.ArtifactsDir, engines, matrixRes.ArtifactDirs, cfg.MaxTranscriptBytes)
	if err != nil {
		return RoundResult{}, oops.In(errDomain).Wrapf(err, "load candidate artifacts")
	}

	if err := r.retryFlakedEngines(ctx, cfg, runPrefix, proposal.GitRef, engines, engineScores, &matrixRes); err != nil {
		return RoundResult{}, err
	}

	missingEngines := findMissingGradedEngines(engines, engineScores)
	accepted := len(missingEngines) == 0
	rejectionReason := ""
	if !accepted {
		rejectionReason = "incomplete matrix: missing graded results for engines: " + strings.Join(missingEngines, ", ")
	}

	rec := CandidateRecord{
		ID:              candID,
		ParentID:        proposal.ParentID,
		GitRef:          proposal.GitRef,
		SkillName:       cfg.SkillName,
		Hypothesis:      proposal.Hypothesis,
		TargetFailures:  proposal.TargetFailures,
		DiffSummary:     proposal.DiffSummary,
		SkillBytes:      proposal.SkillBytes,
		EngineScores:    engineScores,
		Accepted:        accepted,
		RejectionReason: rejectionReason,
		CreatedAt:       now,
	}
	if err := AppendLedger(cfg.LedgerPath, rec); err != nil {
		return RoundResult{}, oops.In(errDomain).Wrapf(err, "append candidate")
	}

	ledger.Records = append(ledger.Records, rec)
	newFrontier := ComputeParetoFrontier(ledger.Records, engines)

	return RoundResult{
		Candidate:     rec,
		CriticVerdict: criticVerdict,
		Matrix:        &matrixRes,
		Frontier:      newFrontier,
	}, nil
}

func loadBaselineSummary(cfg RoundConfig) (RunGroupSummary, error) {
	if strings.TrimSpace(cfg.BaselineDir) == "" {
		return RunGroupSummary{}, nil
	}
	var (
		baseline RunGroupSummary
		err      error
	)
	if strings.TrimSpace(cfg.BaselinePrefix) != "" {
		baseline, err = LoadRunGroupByPrefix(cfg.BaselineDir, cfg.BaselinePrefix, cfg.MaxTranscriptBytes)
	} else {
		baseline, err = LoadRunGroup(cfg.BaselineDir, cfg.MaxTranscriptBytes)
	}
	if err != nil {
		return RunGroupSummary{}, oops.In(errDomain).Wrapf(err, "load baseline artifacts")
	}
	if len(baseline.Trials) == 0 {
		return RunGroupSummary{}, oops.In(errDomain).Errorf("load baseline artifacts: no trials found in %q", cfg.BaselineDir)
	}
	return baseline, nil
}

func (r *RoundRunner) runCriticGate(
	ctx context.Context,
	cfg RoundConfig,
	candID string,
	proposal ProposalOutput,
	records []CandidateRecord,
	currentFrontier ParetoResult,
	now time.Time,
) (*CriticVerdict, *RoundResult, error) {
	if r.critic == nil {
		return nil, nil, nil
	}
	verdict, err := r.critic.Review(ctx, CriticInput{
		SkillName:      cfg.SkillName,
		Domain:         cfg.Domain,
		Hypothesis:     proposal.Hypothesis,
		TargetFailures: proposal.TargetFailures,
		Diff:           proposal.Diff,
		DiffSummary:    proposal.DiffSummary,
		SkillBytes:     proposal.SkillBytes,
		Ledger:         records,
	})
	if err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "critic review")
	}
	if verdict.Approved {
		return &verdict, nil, nil
	}
	rec := CandidateRecord{
		ID:              candID,
		ParentID:        proposal.ParentID,
		GitRef:          proposal.GitRef,
		SkillName:       cfg.SkillName,
		Hypothesis:      proposal.Hypothesis,
		TargetFailures:  proposal.TargetFailures,
		DiffSummary:     proposal.DiffSummary,
		SkillBytes:      proposal.SkillBytes,
		EngineScores:    map[string]EngineScore{},
		Accepted:        false,
		RejectionReason: "critic: " + strings.TrimSpace(verdict.Reason),
		CreatedAt:       now,
	}
	if appendErr := AppendLedger(cfg.LedgerPath, rec); appendErr != nil {
		return nil, nil, oops.In(errDomain).Wrapf(appendErr, "append critic-rejected candidate")
	}
	return &verdict, &RoundResult{
		Candidate:     rec,
		CriticVerdict: &verdict,
		Frontier:      currentFrontier,
	}, nil
}

func prepareRoundConfig(cfg *RoundConfig) error {
	if err := validateRoundConfig(*cfg); err != nil {
		return err
	}
	return resolveRoundForbiddenTokens(cfg)
}

func resolveRoundForbiddenTokens(cfg *RoundConfig) error {
	if len(cfg.ForbiddenTokens) > 0 {
		return nil
	}
	loaded, err := LoadForbiddenTokens(cfg.DomainsDir, cfg.Domain, cfg.ForbiddenFile)
	if err != nil {
		return err
	}
	cfg.ForbiddenTokens = loaded
	return nil
}

func validateRoundConfig(cfg RoundConfig) error {
	if strings.TrimSpace(cfg.LedgerPath) == "" {
		return oops.In(errDomain).New("ledger path is required")
	}
	if strings.TrimSpace(cfg.Domain) == "" {
		return oops.In(errDomain).New("domain is required")
	}
	if strings.TrimSpace(cfg.SkillName) == "" {
		return oops.In(errDomain).New("skill name is required")
	}
	return nil
}

func validateProposalDiff(diff string, cfg RoundConfig) []DiffViolation {
	if strings.TrimSpace(diff) == "" {
		return []DiffViolation{{
			Rule:    "empty_diff",
			Message: "candidate diff is empty",
		}}
	}
	return ValidateSkillDiff(diff, DiffGuardConfig{
		SkillName:       cfg.SkillName,
		ForbiddenTokens: cfg.ForbiddenTokens,
		MaxAddedLines:   cfg.MaxAddedLines,
	})
}

func findMissingGradedEngines(engines []string, scores map[string]EngineScore) []string {
	var missing []string
	for _, eng := range engines {
		sc, ok := scores[eng]
		if !ok || sc.TotalScenarios <= 0 {
			missing = append(missing, eng)
		}
	}
	return missing
}

func buildRoundMatrixConfig(cfg RoundConfig, runPrefix, gitRef string, engines []string) MatrixConfig {
	return MatrixConfig{
		RunPrefix:      runPrefix,
		Engines:        engines,
		Mode:           cfg.Mode,
		Model:          cfg.Model,
		Domain:         cfg.Domain,
		DomainsRef:     cfg.DomainsRef,
		RunnerImage:    cfg.RunnerImage,
		GitRef:         gitRef,
		TimeoutSeconds: cfg.TimeoutSeconds,
		MaxConcurrency: cfg.MaxConcurrency,
		Cleanup:        cfg.Cleanup,
	}
}

func (r *RoundRunner) retryFlakedEngines(
	ctx context.Context,
	cfg RoundConfig,
	runPrefix, gitRef string,
	engines []string,
	engineScores map[string]EngineScore,
	matrixRes *MatrixResult,
) error {
	retryEngines := enginesNeedingRetry(engines, engineScores)
	if len(retryEngines) == 0 {
		return nil
	}
	retryRes, err := RunMatrix(ctx, r.evaluator, buildRoundMatrixConfig(cfg, runPrefix+"-retry1", gitRef, retryEngines))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "retry evaluation matrix")
	}
	retryScores, err := loadCandidateEngineScores(cfg.ArtifactsDir, retryEngines, retryRes.ArtifactDirs, cfg.MaxTranscriptBytes)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "load retried candidate artifacts")
	}
	mergeRetryResults(retryEngines, engineScores, retryScores, matrixRes, retryRes)
	return nil
}

func isInitOrMissingScore(sc EngineScore, ok bool) bool {
	if !ok || sc.TotalScenarios <= 0 {
		return true
	}
	return sc.TotalScenarios <= 1 && sc.PassedCount == 0 && slices.Equal(sc.FailedScenarioIDs, []string{"INIT"})
}

func enginesNeedingRetry(engines []string, scores map[string]EngineScore) []string {
	var retry []string
	for _, eng := range engines {
		sc, ok := scores[eng]
		if isInitOrMissingScore(sc, ok) {
			retry = append(retry, eng)
		}
	}
	return retry
}

func shouldUseRetryScore(initial EngineScore, hasInitial bool, retried EngineScore, hasRetried bool) bool {
	if !hasRetried {
		return false
	}
	if !hasInitial {
		return true
	}
	initFlaked := isInitOrMissingScore(initial, true)
	retryFlaked := isInitOrMissingScore(retried, true)
	if initFlaked && !retryFlaked {
		return true
	}
	if !initFlaked && retryFlaked {
		return false
	}
	return retried.PassedCount > initial.PassedCount || retried.TotalScenarios > initial.TotalScenarios
}

func mergeRetryResults(retryEngines []string, engineScores, retryScores map[string]EngineScore, matrixRes *MatrixResult, retryRes MatrixResult) {
	for _, eng := range retryEngines {
		initScore, hasInit := engineScores[eng]
		retryScore, hasRetry := retryScores[eng]
		if shouldUseRetryScore(initScore, hasInit, retryScore, hasRetry) {
			engineScores[eng] = retryScore
			if dir := retryRes.ArtifactDirs[eng]; dir != "" {
				matrixRes.ArtifactDirs[eng] = dir
			}
			if st, ok := retryRes.Statuses[eng]; ok {
				matrixRes.Statuses[eng] = st
			}
		}
	}
	for eng, msg := range retryRes.CleanupErrors {
		if matrixRes.CleanupErrors == nil {
			matrixRes.CleanupErrors = make(map[string]string)
		}
		matrixRes.CleanupErrors[eng] = msg
	}
}

// LoadMatrixSummary loads trial summaries exclusively from the artifact directories
// returned by RunMatrix, mapping evaluator /artifacts paths onto artifactsRoot.
func LoadMatrixSummary(artifactsRoot string, res MatrixResult, maxTranscriptBytes int) (RunGroupSummary, error) {
	trimmedRoot := strings.TrimSpace(artifactsRoot)
	if trimmedRoot == "" {
		return RunGroupSummary{}, oops.In(errDomain).New("artifacts root directory is required")
	}
	if _, err := os.Stat(trimmedRoot); err != nil {
		return RunGroupSummary{}, oops.In(errDomain).Errorf("stat artifacts dir %q: %w", trimmedRoot, err)
	}
	if maxTranscriptBytes <= 0 {
		maxTranscriptBytes = DefaultMaxTranscriptBytes
	}

	summary := RunGroupSummary{
		Dir:          trimmedRoot,
		EngineScores: make(map[string]EngineScore, len(res.ArtifactDirs)),
	}
	seenArms := make(map[string]struct{}, len(res.ArtifactDirs))

	engines := make([]string, 0, len(res.ArtifactDirs))
	for eng := range res.ArtifactDirs {
		engines = append(engines, eng)
	}
	slices.Sort(engines)

	for _, eng := range engines {
		rawDir := strings.TrimSpace(res.ArtifactDirs[eng])
		if rawDir == "" {
			continue
		}
		dir := resolveEngineArtifactDir(trimmedRoot, rawDir)
		if hasTrialArtifacts(dir) {
			dirEngine, dirMode, _ := splitTrialDirName(filepath.Base(dir))
			if dirEngine == "" {
				dirEngine = eng
			}
			trial, err := loadTrialDir(dir, filepath.Base(dir), dirEngine, dirMode, maxTranscriptBytes)
			if err != nil {
				return RunGroupSummary{}, err
			}
			if err := appendUniqueTrial(&summary, seenArms, trial, dir); err != nil {
				return RunGroupSummary{}, err
			}
			continue
		}
		if err := appendTrialsFromDir(dir, 1, maxTranscriptBytes, &summary, seenArms); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return RunGroupSummary{}, err
		}
	}

	sortTrials(summary.Trials)
	return summary, nil
}

func resolveEngineArtifactDir(artifactsRoot, returnedDir string) string {
	if artifactsRoot == "" || returnedDir == "" {
		return returnedDir
	}
	cleanRoot := filepath.Clean(artifactsRoot)
	cleanReturned := filepath.Clean(returnedDir)
	if cleanReturned == cleanRoot || strings.HasPrefix(cleanReturned, cleanRoot+string(os.PathSeparator)) {
		return cleanReturned
	}
	if rel, ok := strings.CutPrefix(cleanReturned, "/artifacts/"); ok && rel != "" {
		return filepath.Join(cleanRoot, filepath.FromSlash(rel))
	}
	return cleanReturned
}

func loadCandidateEngineScores(configuredDir string, engines []string, perEngine map[string]string, maxTranscriptBytes int) (map[string]EngineScore, error) {
	trimmedRoot := strings.TrimSpace(configuredDir)
	if len(perEngine) == 0 && trimmedRoot != "" {
		runGroup, err := LoadRunGroup(trimmedRoot, maxTranscriptBytes)
		if err != nil {
			return nil, err
		}
		return runGroup.EngineScores, nil
	}

	scores := make(map[string]EngineScore, len(engines))
	for _, eng := range engines {
		dir := resolveEngineArtifactDir(trimmedRoot, strings.TrimSpace(perEngine[eng]))
		if dir == "" {
			continue
		}
		runGroup, err := LoadRunGroup(dir, maxTranscriptBytes)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if sc, ok := runGroup.EngineScores[eng]; ok {
			scores[eng] = sc
			continue
		}
		if dirEngine, _, ok := splitTrialDirName(filepath.Base(dir)); ok && dirEngine == eng {
			parentGroup, err := LoadRunGroup(filepath.Dir(dir), maxTranscriptBytes)
			if err != nil {
				return nil, err
			}
			if sc, ok := parentGroup.EngineScores[eng]; ok {
				scores[eng] = sc
			}
		}
	}
	return scores, nil
}

func formatDiffViolations(violations []DiffViolation) string {
	parts := make([]string, 0, len(violations))
	for _, v := range violations {
		parts = append(parts, fmt.Sprintf("%s: %s", v.Rule, v.Message))
	}
	return strings.Join(parts, "; ")
}
