package rrsi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"
)

// DefaultStallWindow is the default number of consecutive non-improving accepted
// rounds before stalled-run redirection is injected into the proposer prompt.
const DefaultStallWindow = 2

// StallState summarizes whether the evolution loop has stalled without improving
// total passed scenarios and lists recent child hypotheses tried on the active parent.
type StallState struct {
	Stalled                bool     `json:"stalled,omitempty"`
	RoundsSinceImprovement int      `json:"rounds_since_improvement,omitempty"`
	BestTotalPassed        int      `json:"best_total_passed,omitempty"`
	RecentChildHypotheses  []string `json:"recent_child_hypotheses,omitempty"`
}

// DetectStall scans ledger records in order to determine whether accepted rounds have
// failed to improve total passed scenarios for at least window rounds, and collects
// deduplicated non-empty child hypotheses attempted on activeParentID.
func DetectStall(records []CandidateRecord, activeParentID string, window int) StallState {
	if window <= 0 {
		window = DefaultStallWindow
	}

	var (
		hasAccepted            bool
		bestTotalPassed        int
		roundsSinceImprovement int
		recentHypotheses       []string
		stalledHypotheses      []string
	)
	trimmedParent := strings.TrimSpace(activeParentID)
	seenParent := make(map[string]struct{})

	for _, rec := range records {
		hyp := strings.TrimSpace(rec.Hypothesis)
		if trimmedParent != "" && strings.TrimSpace(rec.ParentID) == trimmedParent && hyp != "" {
			if _, seen := seenParent[hyp]; !seen {
				seenParent[hyp] = struct{}{}
				recentHypotheses = append(recentHypotheses, hyp)
			}
		}

		if !rec.Accepted {
			if hasAccepted && hyp != "" {
				stalledHypotheses = append(stalledHypotheses, hyp)
			}
			continue
		}
		totalPassed, _, _ := summarizeCandidateScores(rec.EngineScores)
		if !hasAccepted || totalPassed > bestTotalPassed {
			bestTotalPassed = totalPassed
			roundsSinceImprovement = 0
			stalledHypotheses = nil
			hasAccepted = true
		} else {
			roundsSinceImprovement++
			if hyp != "" {
				stalledHypotheses = append(stalledHypotheses, hyp)
			}
		}
	}

	for _, hyp := range stalledHypotheses {
		if _, seen := seenParent[hyp]; !seen {
			seenParent[hyp] = struct{}{}
			recentHypotheses = append(recentHypotheses, hyp)
		}
	}

	if !hasAccepted {
		return StallState{
			RecentChildHypotheses: recentHypotheses,
		}
	}

	return StallState{
		Stalled:                roundsSinceImprovement >= window,
		RoundsSinceImprovement: roundsSinceImprovement,
		BestTotalPassed:        bestTotalPassed,
		RecentChildHypotheses:  recentHypotheses,
	}
}

const (
	defaultRepoURL      = "https://github.com/azylman/aerial.git"
	defaultBaseRef      = "main"
	engineClaude        = "claude"
	engineAgy           = "agy"
	defaultProposerEng  = engineClaude
	defaultAuthorName   = "Aerial Evolve"
	defaultAuthorEmail  = "aerial-evolve@users.noreply.github.com"
	proposalMetaFile    = ".evolve-proposal.json"
	maxPromptExcerptLen = 4000
)

// GitRunner executes git commands in a working directory with optional extra environment variables.
type GitRunner interface {
	Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error)
}

// AgentRunner executes a coding agent CLI with a prompt on stdin.
type AgentRunner interface {
	Run(ctx context.Context, dir, bin string, args []string, stdin []byte) ([]byte, error)
}

// ProposerConfig configures the built-in AgentProposer.
type ProposerConfig struct {
	RepoURL         string
	BaseRef         string
	Engine          string
	Model           string
	GitHubPAT       string
	MaxAddedLines   int
	ForbiddenTokens []string
	AuthorName      string
	AuthorEmail     string
}

// AgentProposer clones the repository into an ephemeral scratch directory, invokes a coding
// agent CLI to edit a target skill, validates the resulting diff against RRSI rules, and
// commits and pushes an eval/<candidate-id> branch.
type AgentProposer struct {
	cfg     ProposerConfig
	git     GitRunner
	agent   AgentRunner
	tempDir func() (string, error)
	now     func() time.Time
}

// NewAgentProposer constructs an AgentProposer backed by real git and agent CLI subprocesses.
func NewAgentProposer(cfg ProposerConfig) *AgentProposer {
	return NewAgentProposerWithRunners(cfg, execGitRunner{}, execAgentRunner{})
}

// NewAgentProposerWithRunners constructs an AgentProposer with injected GitRunner and AgentRunner.
func NewAgentProposerWithRunners(cfg ProposerConfig, git GitRunner, agent AgentRunner) *AgentProposer {
	return &AgentProposer{
		cfg:   cfg,
		git:   git,
		agent: agent,
		tempDir: func() (string, error) {
			return os.MkdirTemp("", "eval-evolve-propose-*")
		},
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

type proposalMeta struct {
	ParentID       string   `json:"parent_id,omitempty"`
	Hypothesis     string   `json:"hypothesis"`
	TargetFailures []string `json:"target_failures,omitempty"`
	DiffSummary    string   `json:"diff_summary,omitempty"`
}

// Propose generates, validates, commits, and pushes a candidate skill branch.
func (p *AgentProposer) Propose(ctx context.Context, input ProposalInput) (out ProposalOutput, err error) {
	if err = p.validateProposePrereqs(input); err != nil {
		return ProposalOutput{}, err
	}

	cfg := p.resolvedConfig()

	candID := fmt.Sprintf("cand-%d", p.now().UnixNano())
	branch := "eval/" + candID

	scratchDir, err := p.tempDir()
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("create scratch directory: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(scratchDir); rmErr != nil && err == nil {
			err = oops.In(errDomain).Errorf("remove scratch directory: %w", rmErr)
		}
	}()

	authEnv := githubAuthEnv(cfg.GitHubPAT)
	baseRef, resolvedParentID := resolveBaseRefAndParentID(input, cfg.BaseRef)
	if _, err = p.git.Run(ctx, "", authEnv, "clone", "--depth", "20", "--single-branch", "--branch", baseRef, cfg.RepoURL, scratchDir); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("clone repository: %w", err)
	}
	if _, err = p.git.Run(ctx, scratchDir, nil, "checkout", "-b", branch); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("create candidate branch %s: %w", branch, err)
	}

	agentBin, agentArgs, agentStdin, err := buildProposalCommand(cfg.Engine, cfg.Model, input, proposalMetaFile)
	if err != nil {
		return ProposalOutput{}, err
	}
	if _, err = p.agent.Run(ctx, scratchDir, agentBin, agentArgs, agentStdin); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("run %s proposer agent: %w", cfg.Engine, err)
	}

	meta, err := readAndRemoveProposalMeta(filepath.Join(scratchDir, proposalMetaFile))
	if err != nil {
		return ProposalOutput{}, err
	}

	allowedPrefix := ".agents/skills/discord/" + input.SkillName + "/"
	statusOut, err := p.git.Run(ctx, scratchDir, nil, "status", "--porcelain")
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("check git status: %w", err)
	}
	if err = validatePorcelainStatus(string(statusOut), allowedPrefix); err != nil {
		return ProposalOutput{}, err
	}

	if _, err = p.git.Run(ctx, scratchDir, nil, "add", "--", allowedPrefix); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("stage skill changes: %w", err)
	}
	diffBytes, err := p.git.Run(ctx, scratchDir, nil, "diff", "--cached", "--", allowedPrefix)
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("capture staged diff: %w", err)
	}
	diffText := string(diffBytes)
	if strings.TrimSpace(diffText) == "" {
		return ProposalOutput{}, oops.In(errDomain).New("no staged changes under skill directory")
	}

	violations := ValidateSkillDiff(diffText, DiffGuardConfig{
		SkillName:       input.SkillName,
		ForbiddenTokens: cfg.ForbiddenTokens,
		MaxAddedLines:   cfg.MaxAddedLines,
	})
	if len(violations) > 0 {
		return ProposalOutput{}, oops.In(errDomain).Errorf("candidate diff failed RRSI guard: %s", formatDiffViolations(violations))
	}

	commitSubject := fmt.Sprintf("eval(%s): %s", input.SkillName, singleLine(meta.Hypothesis))
	if _, err = p.git.Run(ctx, scratchDir, nil,
		"-c", "user.name="+cfg.AuthorName,
		"-c", "user.email="+cfg.AuthorEmail,
		"commit", "-m", commitSubject,
	); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("commit candidate changes: %w", err)
	}

	skillBytes, err := measureSkillDirBytes(filepath.Join(scratchDir, allowedPrefix))
	if err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("measure skill directory bytes: %w", err)
	}

	// Refresh baseRef immediately before pushing so git push has the server's
	// current advertised tip and its ancestry back to the cloned commit,
	// preventing whole-tree packing if baseRef advanced while the agent ran.
	if _, fetchErr := p.git.Run(ctx, scratchDir, authEnv, "fetch", "--no-tags", "origin", baseRef); fetchErr != nil {
		// Best-effort: if baseRef was deleted meanwhile, proceed with the push
		// (transient auth/network errors will still surface on push).
		slog.WarnContext(ctx, "best-effort baseRef fetch before candidate push failed", "base_ref", baseRef, "error", fetchErr)
	}

	if _, err = p.git.Run(ctx, scratchDir, authEnv, "push", "origin", branch); err != nil {
		return ProposalOutput{}, oops.In(errDomain).Errorf("push candidate branch %s: %w", branch, err)
	}

	return ProposalOutput{
		CandidateID:    candID,
		ParentID:       coalesceTrimmed(meta.ParentID, resolvedParentID),
		Hypothesis:     strings.TrimSpace(meta.Hypothesis),
		TargetFailures: meta.TargetFailures,
		GitRef:         branch,
		Diff:           diffText,
		DiffSummary:    strings.TrimSpace(meta.DiffSummary),
		SkillBytes:     skillBytes,
	}, nil
}

func measureSkillDirBytes(dir string) (int, error) {
	var total int
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += int(info.Size())
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (p *AgentProposer) validateProposePrereqs(input ProposalInput) error {
	if !isValidSkillName(input.SkillName) {
		return oops.In(errDomain).Errorf("invalid skill name %q", input.SkillName)
	}
	if p.git == nil {
		return oops.In(errDomain).New("git runner is required")
	}
	if p.agent == nil {
		return oops.In(errDomain).New("agent runner is required")
	}
	return nil
}

func coalesceTrimmed(primary, fallback string) string {
	if trimmed := strings.TrimSpace(primary); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(fallback)
}

func (p *AgentProposer) resolvedConfig() ProposerConfig {
	cfg := p.cfg
	if strings.TrimSpace(cfg.RepoURL) == "" {
		cfg.RepoURL = defaultRepoURL
	}
	if strings.TrimSpace(cfg.BaseRef) == "" {
		cfg.BaseRef = defaultBaseRef
	}
	if strings.TrimSpace(cfg.Engine) == "" {
		cfg.Engine = defaultProposerEng
	}
	if strings.TrimSpace(cfg.GitHubPAT) == "" {
		cfg.GitHubPAT = strings.TrimSpace(os.Getenv("GITHUB_PAT"))
	}
	if strings.TrimSpace(cfg.AuthorName) == "" {
		cfg.AuthorName = defaultAuthorName
	}
	if strings.TrimSpace(cfg.AuthorEmail) == "" {
		cfg.AuthorEmail = defaultAuthorEmail
	}
	return cfg
}

func buildAgentCommand(engine, model, prompt string) (string, []string, []byte, error) {
	bin, args, err := buildCLICommand(engine, model, []string{"-p", "--dangerously-skip-permissions"}, []string{"--dangerously-skip-permissions"})
	if err != nil {
		return "", nil, nil, err
	}
	if bin == engineAgy {
		return bin, append(args, "-p", prompt), nil, nil
	}
	return bin, args, []byte(prompt), nil
}

func buildCLICommand(engine, model string, claudeBaseArgs, agyBaseArgs []string) (string, []string, error) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	model = strings.TrimSpace(model)
	switch eng {
	case engineClaude:
		args := append([]string(nil), claudeBaseArgs...)
		if model != "" {
			args = append(args, "--model", model)
		}
		return engineClaude, args, nil
	case engineAgy:
		args := append([]string(nil), agyBaseArgs...)
		if model != "" {
			args = append(args, "--model", model)
		}
		return engineAgy, args, nil
	default:
		return "", nil, oops.In(errDomain).Errorf("unsupported engine %q (expected claude or agy)", engine)
	}
}

func githubAuthEnv(token string) []string {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return nil
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + trimmed))
	return []string{
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic " + encoded,
	}
}

func scrubGitHubEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "GITHUB_PAT", "GH_TOKEN", "GITHUB_TOKEN":
			continue
		default:
			out = append(out, kv)
		}
	}
	return out
}

func readAndRemoveProposalMeta(metaPath string) (proposalMeta, error) {
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return proposalMeta{}, oops.In(errDomain).Errorf("read %s: %w", filepath.Base(metaPath), err)
	}
	if err := os.Remove(metaPath); err != nil {
		return proposalMeta{}, oops.In(errDomain).Errorf("remove %s: %w", filepath.Base(metaPath), err)
	}

	var meta proposalMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return proposalMeta{}, oops.In(errDomain).Errorf("parse %s: %w", filepath.Base(metaPath), err)
	}
	if strings.TrimSpace(meta.Hypothesis) == "" {
		return proposalMeta{}, oops.In(errDomain).Errorf("%s missing required hypothesis", filepath.Base(metaPath))
	}
	return meta, nil
}

func validatePorcelainStatus(statusText, allowedPrefix string) error {
	lines := strings.Split(strings.TrimRight(statusText, "\r\n"), "\n")
	changedCount := 0
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 4 {
			continue
		}
		changedCount++
		pathPart := strings.TrimSpace(line[3:])
		paths := []string{pathPart}
		if before, after, ok := strings.Cut(pathPart, " -> "); ok {
			paths = []string{strings.TrimSpace(before), strings.TrimSpace(after)}
		}
		for _, p := range paths {
			p = strings.Trim(p, `"`)
			if !isAllowedSkillPath(p, allowedPrefix) {
				return oops.In(errDomain).Errorf("out-of-scope file change %q (must be under %q)", p, allowedPrefix)
			}
		}
	}
	if changedCount == 0 {
		return oops.In(errDomain).New("proposer made no file changes")
	}
	return nil
}

// SelectFrontierParent deterministically selects the highest-scoring accepted candidate
// on the current Pareto frontier that has a non-empty GitRef.
func SelectFrontierParent(records []CandidateRecord, frontier ParetoResult) (CandidateRecord, bool) {
	if len(records) == 0 || len(frontier.FrontierIDs) == 0 {
		return CandidateRecord{}, false
	}
	frontierSet := make(map[string]struct{}, len(frontier.FrontierIDs))
	for _, id := range frontier.FrontierIDs {
		frontierSet[id] = struct{}{}
	}

	var (
		best  CandidateRecord
		found bool
	)
	for _, rec := range records {
		if !rec.Accepted || strings.TrimSpace(rec.GitRef) == "" {
			continue
		}
		if _, inFrontier := frontierSet[rec.ID]; !inFrontier {
			continue
		}
		if !found || isBetterFrontierParent(rec, best) {
			best = rec
			found = true
		}
	}
	return best, found
}

func isBetterFrontierParent(a, b CandidateRecord) bool {
	aPassed, aReplay, aSkill := summarizeCandidateScores(a.EngineScores)
	bPassed, bReplay, bSkill := summarizeCandidateScores(b.EngineScores)
	if aPassed != bPassed {
		return aPassed > bPassed
	}
	if aReplay != bReplay {
		return aReplay > bReplay
	}
	if aSkill != bSkill {
		return aSkill > bSkill
	}
	aHasSize, bHasSize := a.SkillBytes > 0, b.SkillBytes > 0
	if aHasSize != bHasSize {
		return aHasSize
	}
	if aHasSize && a.SkillBytes != b.SkillBytes {
		return a.SkillBytes < b.SkillBytes
	}
	aTokens := sumCandidateTokens(a.EngineScores)
	bTokens := sumCandidateTokens(b.EngineScores)
	aHasTokens, bHasTokens := aTokens > 0, bTokens > 0
	if aHasTokens != bHasTokens {
		return aHasTokens
	}
	if aHasTokens && aTokens != bTokens {
		return aTokens < bTokens
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID < b.ID
}

func sumCandidateTokens(scores map[string]EngineScore) int64 {
	var total int64
	for _, sc := range scores {
		total += sc.InputTokens + sc.OutputTokens
	}
	return total
}

func summarizeCandidateScores(scores map[string]EngineScore) (passed, replayCount, skillCount int) {
	for _, sc := range scores {
		passed += sc.PassedCount
		if sc.ReplayPassed {
			replayCount++
		}
		if sc.SkillLoaded {
			skillCount++
		}
	}
	return passed, replayCount, skillCount
}

func resolveBaseRefAndParentID(input ProposalInput, fallbackBaseRef string) (baseRef, parentID string) {
	parentID = strings.TrimSpace(input.ParentID)
	parent, hasParent := SelectFrontierParent(input.Ledger, input.Frontier)
	if parentID == "" && hasParent {
		parentID = parent.ID
	}
	if ref := strings.TrimSpace(input.ParentGitRef); ref != "" {
		return ref, parentID
	}
	if hasParent {
		return strings.TrimSpace(parent.GitRef), parentID
	}
	return fallbackBaseRef, parentID
}

func resolvePromptParent(input ProposalInput) (CandidateRecord, bool) {
	if pid := strings.TrimSpace(input.ParentID); pid != "" {
		for _, rec := range input.Ledger {
			if rec.ID == pid {
				return rec, true
			}
		}
	}
	return SelectFrontierParent(input.Ledger, input.Frontier)
}

func buildProposalCommand(engine, model string, input ProposalInput, metaFilename string) (string, []string, []byte, error) {
	var (
		prompt string
		err    error
	)
	if strings.EqualFold(engine, engineAgy) {
		prompt, err = buildAgyProposalPrompt(input, metaFilename, maxAgyPromptArgBytes)
		if err != nil {
			return "", nil, nil, err
		}
	} else {
		prompt = BuildProposalPrompt(input, metaFilename)
	}
	return buildAgentCommand(engine, model, prompt)
}

func buildAgyProposalPrompt(input ProposalInput, metaFilename string, maxBytes int) (string, error) {
	parent, hasParent := resolvePromptParent(input)
	prompt := buildProposalPromptWithParent(input, metaFilename, parent, hasParent)
	if len(prompt) <= maxBytes {
		return prompt, nil
	}
	trimmed := input
	trimmed.Ledger = nil
	basePrompt := buildProposalPromptWithParent(trimmed, metaFilename, parent, hasParent)
	if len(basePrompt) > maxBytes {
		return "", oops.In(errDomain).Errorf("agy proposal prompt exceeds %d byte argv limit (%d bytes without ledger)", maxBytes, len(basePrompt))
	}
	return fitAgyPromptLedger(len(input.Ledger), maxBytes, basePrompt, func(keep int) string {
		trimmed.Ledger = input.Ledger[len(input.Ledger)-keep:]
		return buildProposalPromptWithParent(trimmed, metaFilename, parent, hasParent)
	}), nil
}

// BuildProposalPrompt constructs a concise, structured prompt for the coding agent proposer.
func BuildProposalPrompt(input ProposalInput, metaFilename string) string {
	parent, hasParent := resolvePromptParent(input)
	return buildProposalPromptWithParent(input, metaFilename, parent, hasParent)
}

func buildProposalPromptWithParent(input ProposalInput, metaFilename string, parent CandidateRecord, hasParent bool) string {
	var b strings.Builder
	allowedPrefix := ".agents/skills/discord/" + input.SkillName + "/"

	fmt.Fprintf(&b, "You are improving the agent skill `%s` based on evaluation results.\n\n", input.SkillName)
	fmt.Fprintf(&b, "## Hard Constraints (RRSI Anti-Leakage)\n")
	fmt.Fprintf(&b, "- Edit ONLY files under `%s`.\n", allowedPrefix)
	fmt.Fprintf(&b, "- NEVER mention evaluation spec names, grader names, benchmark names, or scenario IDs (e.g. C1, D9, R10) in the skill files.\n")
	fmt.Fprintf(&b, "- Write general, reusable engineering guidance that addresses the root cause of failures.\n")
	fmt.Fprintf(&b, "- Write a JSON metadata file `%s` in the repository root with fields: `hypothesis` (required string), `target_failures` (string array), `diff_summary` (string), and optional `parent_id` (string).\n\n", metaFilename)

	var parentBytes int
	if hasParent {
		parentBytes = parent.SkillBytes
		writePromptActiveParent(&b, parent)
	}

	if input.Stall.Stalled {
		writePromptStallRedirection(&b, input.Stall)
	}

	fmt.Fprintf(&b, "## Baseline Summary\n")
	writePromptTrials(&b, input.BaselineSummary.Trials)

	if len(input.Frontier.FrontierIDs) > 0 {
		fmt.Fprintf(&b, "## Current Pareto Frontier\n")
		fmt.Fprintf(&b, "Frontier candidate IDs: %s\n\n", strings.Join(input.Frontier.FrontierIDs, ", "))
	}

	if len(input.Ledger) > 0 {
		fmt.Fprintf(&b, "## Prior Ledger History\n")
		for _, rec := range input.Ledger {
			writePromptLedgerRecord(&b, rec, parentBytes)
		}
		fmt.Fprintf(&b, "\n")
	}

	return b.String()
}

func writePromptStallRedirection(b *strings.Builder, stall StallState) {
	fmt.Fprintf(b, "## Stalled-Run Redirection\n")
	fmt.Fprintf(b, "Progress has stalled for %d consecutive accepted rounds without improving on the best total passed count (%d).\n",
		stall.RoundsSinceImprovement, stall.BestTotalPassed)
	fmt.Fprintf(b, "- Target a completely untouched failure class OR run a Prune & Simplify pass deleting redundant, noisy, or conflicting rules to reduce skill size while preserving passing behavior.\n")
	if len(stall.RecentChildHypotheses) > 0 {
		fmt.Fprintf(b, "- Do NOT repeat or rephrase any of the recently attempted child hypotheses below:\n")
		for _, hyp := range stall.RecentChildHypotheses {
			fmt.Fprintf(b, "  - %s\n", hyp)
		}
	}
	fmt.Fprintf(b, "\n")
}

func writePromptActiveParent(b *strings.Builder, parent CandidateRecord) {
	fmt.Fprintf(b, "## Active Parent Candidate\n")
	fmt.Fprintf(b, "The working tree is already checked out at parent branch `%s`. Build incrementally on its existing skill files and target its remaining failures.\n", strings.TrimSpace(parent.GitRef))
	fmt.Fprintf(b, "- Parent ID: `%s`\n", parent.ID)
	fmt.Fprintf(b, "- GitRef: `%s`\n", strings.TrimSpace(parent.GitRef))
	if parent.SkillBytes > 0 {
		fmt.Fprintf(b, "- Skill Size: %d bytes\n", parent.SkillBytes)
	}
	if diffSummary := strings.TrimSpace(parent.DiffSummary); diffSummary != "" {
		fmt.Fprintf(b, "- Diff Summary: %s\n", diffSummary)
	}
	engines := make([]string, 0, len(parent.EngineScores))
	for eng := range parent.EngineScores {
		engines = append(engines, eng)
	}
	slices.Sort(engines)
	for _, eng := range engines {
		sc := parent.EngineScores[eng]
		fmt.Fprintf(b, "- Engine `%s`: %d/%d passed, skill_loaded=%t, replay_passed=%t\n",
			eng, sc.PassedCount, sc.TotalScenarios, sc.SkillLoaded, sc.ReplayPassed)
		if len(sc.FailedScenarioIDs) > 0 {
			fmt.Fprintf(b, "  - Failed scenarios: %s\n", strings.Join(sc.FailedScenarioIDs, ", "))
		}
	}
	fmt.Fprintf(b, "\n")
}

func writePromptLedgerRecord(b *strings.Builder, rec CandidateRecord, parentBytes int) {
	status := "accepted"
	if !rec.Accepted {
		status = "rejected: " + rec.RejectionReason
	}
	if len(rec.EngineScores) > 0 {
		var passed, total int
		for _, sc := range rec.EngineScores {
			passed += sc.PassedCount
			total += sc.TotalScenarios
		}
		status = fmt.Sprintf("%s, %d/%d passed", status, passed, total)
	}
	if rec.SkillBytes > 0 {
		if parentBytes > 0 {
			status = fmt.Sprintf("%s, %d bytes (%+d vs parent)", status, rec.SkillBytes, rec.SkillBytes-parentBytes)
		} else {
			status = fmt.Sprintf("%s, %d bytes", status, rec.SkillBytes)
		}
	}
	if diffSummary := strings.TrimSpace(rec.DiffSummary); diffSummary != "" {
		fmt.Fprintf(b, "- %s (%s): %s [diff: %s]\n", rec.ID, status, rec.Hypothesis, diffSummary)
		return
	}
	fmt.Fprintf(b, "- %s (%s): %s\n", rec.ID, status, rec.Hypothesis)
}

func writePromptTrials(b *strings.Builder, trials []TrialSummary) {
	if len(trials) == 0 {
		fmt.Fprintf(b, "No baseline trials provided.\n\n")
		return
	}
	for _, trial := range trials {
		fmt.Fprintf(b, "- Engine `%s` (%s): %d/%d passed, skill_loaded=%t, replay_passed=%t\n",
			trial.Engine, trial.Mode, trial.Score.PassedCount, trial.Score.TotalScenarios,
			trial.Score.SkillLoaded, trial.Score.ReplayPassed)
		if len(trial.Score.FailedScenarioIDs) > 0 {
			fmt.Fprintf(b, "  - Failed scenarios: %s\n", strings.Join(trial.Score.FailedScenarioIDs, ", "))
		}
		writePromptTrialFailures(b, trial.Grade)
		if trial.DesignDoc != "" {
			fmt.Fprintf(b, "  - DESIGN.md excerpt:\n```\n%s\n```\n", truncateText(trial.DesignDoc, maxPromptExcerptLen))
		}
		if trial.TranscriptExcerpt != "" {
			fmt.Fprintf(b, "  - Transcript excerpt:\n```\n%s\n```\n", truncateText(trial.TranscriptExcerpt, maxPromptExcerptLen))
		}
	}
	fmt.Fprintf(b, "\n")
}

func writePromptTrialFailures(b *strings.Builder, grade *GradeReport) {
	if grade == nil {
		return
	}
	for _, sc := range grade.Scenarios {
		if !sc.Passed {
			fmt.Fprintf(b, "  - Failure detail (%s - %s): %s\n", sc.ID, sc.Name, truncateText(sc.Detail, 300))
		}
	}
}

func truncateText(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if maxLen <= 0 || len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[:maxLen] + "..."
}

func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

type execGitRunner struct{}

func (execGitRunner) Run(ctx context.Context, dir string, extraEnv []string, args ...string) ([]byte, error) {
	env := os.Environ()
	if len(extraEnv) > 0 {
		env = append(env, extraEnv...)
	}
	return runCommandWithStdin(ctx, dir, env, "git", args, nil)
}

type execAgentRunner struct{}

func (execAgentRunner) Run(ctx context.Context, dir, bin string, args []string, stdin []byte) ([]byte, error) {
	return runCommandWithStdin(ctx, dir, scrubGitHubEnv(os.Environ()), bin, args, stdin)
}

func runCommandWithStdin(ctx context.Context, dir string, env []string, bin string, args []string, stdin []byte) ([]byte, error) {
	//nolint:gosec // bin is fixed to "git" or allowlisted by buildAgentCommand ("claude" / "agy").
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, formatExecError(err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func formatExecError(err error, stderr string) error {
	if errText := strings.TrimSpace(stderr); errText != "" {
		return oops.In(errDomain).Errorf("%w: %s", err, errText)
	}
	return err
}
