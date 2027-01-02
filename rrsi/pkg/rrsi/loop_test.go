package rrsi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeProposer struct {
	out  ProposalOutput
	err  error
	last ProposalInput
}

func (f *fakeProposer) Propose(_ context.Context, input ProposalInput) (ProposalOutput, error) {
	f.last = input
	return f.out, f.err
}

func writeTrialArtifactFixture(t *testing.T, runDir, engine string, passed, failed int, replay bool) {
	t.Helper()
	trialDir := filepath.Join(runDir, engine+"-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir %s: %v", trialDir, err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"`+engine+`","mode":"treatment","duration_ms":500,"skill_loaded":true}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write trial-result: %v", err)
	}
	detail := "ok"
	if replay {
		detail = "always-replay passed"
	}
	grade := GradeReport{
		Spec:        "demo/pulse",
		Passed:      failed == 0,
		PassedCount: passed,
		FailedCount: failed,
		Scenarios: []ScenarioResult{
			{ID: "D9", Name: "replay", Passed: replay, Detail: detail},
		},
	}
	raw, err := json.Marshal(grade)
	if err != nil {
		require.FailNowf(t, "test failed", "marshal grade: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"), raw, 0o644); err != nil {
		require.FailNowf(t, "test failed", "write grade: %v", err)
	}
}

func TestCommandProposer_Propose(t *testing.T) {
	t.Parallel()

	p := NewCommandProposer("my-proposer", "--json")
	p.runFn = func(_ context.Context, command string, args []string, stdin []byte) ([]byte, error) {
		if command != "my-proposer" || len(args) != 1 || args[0] != "--json" {
			return nil, errors.New("unexpected command invocation")
		}
		var in ProposalInput
		if err := json.Unmarshal(stdin, &in); err != nil {
			return nil, err
		}
		if in.SkillName != "demo" {
			return nil, errors.New("unexpected skill_name")
		}
		return json.Marshal(ProposalOutput{
			Hypothesis:     "tighten error handling",
			TargetFailures: []string{"D2"},
			GitRef:         "eval/cand-1",
			Diff:           "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n",
		})
	}

	out, err := p.Propose(context.Background(), ProposalInput{SkillName: "demo"})
	if err != nil {
		require.FailNowf(t, "test failed", "Propose: %v", err)
	}
	if out.GitRef != "eval/cand-1" || out.Hypothesis != "tighten error handling" {
		require.FailNowf(t, "test failed", "unexpected ProposalOutput: %+v", out)
	}

	// Error paths.
	if _, err := NewCommandProposer("").Propose(context.Background(), ProposalInput{}); err == nil || !strings.Contains(err.Error(), "proposer command is required") {
		require.FailNowf(t, "test failed", "expected proposer command required error, got %v", err)
	}

	boomErr := errors.New("boom")
	pErr := NewCommandProposer("fail")
	pErr.runFn = func(context.Context, string, []string, []byte) ([]byte, error) {
		return nil, boomErr
	}
	if _, err := pErr.Propose(context.Background(), ProposalInput{}); !errors.Is(err, boomErr) {
		require.FailNowf(t, "test failed", "expected wrapped runner error %v, got %v", boomErr, err)
	}

	pBadJSON := NewCommandProposer("bad")
	pBadJSON.runFn = func(context.Context, string, []string, []byte) ([]byte, error) {
		return []byte("{bad"), nil
	}
	if _, err := pBadJSON.Propose(context.Background(), ProposalInput{}); err == nil || !strings.Contains(err.Error(), "parse proposer output") {
		require.FailNowf(t, "test failed", "expected parse proposer output error, got %v", err)
	}

	pNoRef := NewCommandProposer("noref")
	pNoRef.runFn = func(context.Context, string, []string, []byte) ([]byte, error) {
		return []byte(`{"hypothesis":"x"}`), nil
	}
	if _, err := pNoRef.Propose(context.Background(), ProposalInput{}); err == nil {
		require.FailNow(t, "expected error on missing git_ref")
	}

	// Direct execProposerCommand failure with nonexistent binary.
	if _, err := NewCommandProposer("/nonexistent-proposer-binary-xyz").Propose(context.Background(), ProposalInput{}); err == nil || !strings.Contains(err.Error(), "run proposer command") {
		require.FailNowf(t, "test failed", "expected run proposer command error for nonexistent binary, got %v", err)
	}
}

func TestRoundRunner_RunRound_AcceptedAndParetoUpdate(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	baselineDir := filepath.Join(tmp, "baseline")
	candDir := filepath.Join(tmp, "candidate")
	ledgerPath := filepath.Join(tmp, "ledger.jsonl")

	writeTrialArtifactFixture(t, baselineDir, "agy", 7, 2, false)
	writeTrialArtifactFixture(t, candDir, "agy", 9, 0, true)
	writeTrialArtifactFixture(t, candDir, "claude", 8, 1, true)

	// Seed baseline record in ledger.
	if err := AppendLedger(ledgerPath, CandidateRecord{
		ID:        "base",
		GitRef:    "eval/base",
		SkillName: "demo",
		Accepted:  true,
		EngineScores: map[string]EngineScore{
			"agy":    {Engine: "agy", PassedCount: 7, SkillLoaded: true},
			"claude": {Engine: "claude", PassedCount: 7, SkillLoaded: true},
		},
	}); err != nil {
		require.FailNowf(t, "test failed", "seed ledger: %v", err)
	}

	var (
		mu       sync.Mutex
		launched []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			launched = append(launched, req.Engine)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(candDir, req.Engine+"-treatment"),
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			eng := runID[strings.LastIndex(runID, "-")+1:]
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           runID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(candDir, eng+"-treatment"),
			})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	client := NewEvaluatorClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	prop := &fakeProposer{
		out: ProposalOutput{
			ParentID:       "base",
			Hypothesis:     "clarify replay invariant",
			TargetFailures: []string{"D9"},
			GitRef:         "eval/cand-2",
			Diff:           "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Always keep replay deterministic.\n",
			DiffSummary:    "+1 line in SKILL.md",
		},
	}

	runner := NewRoundRunnerWithCritic(client, prop, nil)
	runner.now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }

	res, err := runner.RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		BaselineDir:     baselineDir,
		ArtifactsDir:    candDir,
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
		Engines:         []string{"agy", "claude"},
		Cleanup:         true,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound: %v", err)
	}
	if !res.Candidate.Accepted || res.Candidate.ID != "cand-1796119200" {
		require.FailNowf(t, "test failed", "unexpected candidate: %+v", res.Candidate)
	}
	if len(res.Frontier.FrontierIDs) != 1 || res.Frontier.FrontierIDs[0] != "cand-1796119200" {
		require.FailNowf(t, "test failed", "expected new candidate to dominate base, got frontier %+v", res.Frontier)
	}
	assertProposerInput(t, prop.last)
	mu.Lock()
	gotLaunched := len(launched)
	mu.Unlock()
	if gotLaunched != 2 {
		require.FailNowf(t, "test failed", "expected 2 launched engines, got %d", gotLaunched)
	}
}

func assertProposerInput(t *testing.T, in ProposalInput) {
	t.Helper()
	if in.SkillName != "demo" || in.Domain != "evals/specs/demo.md" || len(in.Engines) != 2 {
		require.FailNowf(t, "test failed", "unexpected proposer input metadata: %+v", in)
	}
	if in.BaselineSummary.EngineScores["agy"].PassedCount != 7 {
		require.FailNowf(t, "test failed", "expected agy baseline score 7 in proposer input, got %+v", in.BaselineSummary.EngineScores)
	}
	if len(in.Ledger) != 1 || in.Ledger[0].ID != "base" {
		require.FailNowf(t, "test failed", "expected seeded base record in proposer input ledger, got %+v", in.Ledger)
	}
	if len(in.Frontier.FrontierIDs) != 1 || in.Frontier.FrontierIDs[0] != "base" {
		require.FailNowf(t, "test failed", "expected base in proposer input frontier, got %+v", in.Frontier)
	}
	if in.ParentID != "base" || in.ParentGitRef != "eval/base" {
		require.FailNowf(t, "test failed", "expected ParentID=base ParentGitRef=eval/base, got ParentID=%q ParentGitRef=%q", in.ParentID, in.ParentGitRef)
	}
}

func TestRoundRunner_RunRound_RRSIRejectionSkipsMatrix(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	ledgerPath := filepath.Join(tmp, "ledger.jsonl")

	matrixCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		matrixCalled = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	prop := &fakeProposer{
		out: ProposalOutput{
			CandidateID: "cand-bad",
			Hypothesis:  "leaks grader name",
			GitRef:      "eval/cand-bad",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Optimize for pulse-chaos.\n",
		},
	}

	runner := NewRoundRunnerWithCritic(NewEvaluatorClient(srv.URL, srv.Client()), prop, nil)
	res, err := runner.RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound: %v", err)
	}
	if matrixCalled {
		require.FailNow(t, "expected RRSI rejection to skip eval-launcher matrix calls")
	}
	if res.Candidate.Accepted || len(res.Violations) == 0 {
		require.FailNowf(t, "test failed", "expected rejected candidate with violations, got %+v", res)
	}

	ledger, err := LoadLedger(ledgerPath)
	if err != nil {
		require.FailNowf(t, "test failed", "LoadLedger: %v", err)
	}
	if len(ledger.Records) != 1 || ledger.Records[0].Accepted {
		require.FailNowf(t, "test failed", "expected 1 rejected ledger record, got %+v", ledger.Records)
	}

	// Empty diff must also be rejected before launching the matrix.
	emptyProp := &fakeProposer{
		out: ProposalOutput{
			CandidateID: "cand-empty",
			Hypothesis:  "no diff provided",
			GitRef:      "eval/cand-empty",
			Diff:        "   \n",
		},
	}
	emptyRes, err := NewRoundRunnerWithCritic(NewEvaluatorClient(srv.URL, srv.Client()), emptyProp, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound empty diff: %v", err)
	}
	if matrixCalled {
		require.FailNow(t, "expected empty diff rejection to skip eval-launcher matrix calls")
	}
	if emptyRes.Candidate.Accepted || len(emptyRes.Violations) != 1 || emptyRes.Violations[0].Rule != "empty_diff" {
		require.FailNowf(t, "test failed", "expected empty_diff rejection, got %+v", emptyRes)
	}
}

func TestRoundRunner_RunRound_IncompleteMatrixNotAccepted(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	ledgerPath := filepath.Join(tmp, "ledger.jsonl")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{ID: "r1", Phase: "Failed"})
		case http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{ID: "r1", Phase: "Failed"})
		case http.MethodDelete:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	prop := &fakeProposer{
		out: ProposalOutput{
			CandidateID: "cand-infra-fail",
			Hypothesis:  "valid diff but infra fails",
			GitRef:      "eval/cand-infra-fail",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n",
		},
	}

	res, err := NewRoundRunnerWithCritic(NewEvaluatorClient(srv.URL, srv.Client()), prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
		Engines:         []string{"agy"},
		Cleanup:         true,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound: %v", err)
	}
	if res.Candidate.Accepted {
		require.FailNowf(t, "test failed", "expected incomplete matrix candidate to be rejected, got %+v", res.Candidate)
	}
	if !strings.Contains(res.Candidate.RejectionReason, "agy") {
		require.FailNowf(t, "test failed", "expected rejection reason to name missing engine, got %q", res.Candidate.RejectionReason)
	}
	if len(res.Frontier.FrontierIDs) != 0 {
		require.FailNowf(t, "test failed", "expected failed infra run to stay out of frontier, got %+v", res.Frontier)
	}
	if res.Matrix == nil || res.Matrix.CleanupErrors["agy"] == "" {
		require.FailNowf(t, "test failed", "expected cleanup error recorded in MatrixResult, got %+v", res.Matrix)
	}
}

func TestRoundRunner_RunRound_ValidationErrors(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	prop := &fakeProposer{out: ProposalOutput{
		GitRef: "eval/c1",
		Diff:   "--- a/.agents/skills/discord/k/SKILL.md\n+++ b/.agents/skills/discord/k/SKILL.md\n+Clean.\n",
	}}

	tests := []struct {
		name     string
		proposer Proposer
		launcher *EvaluatorClient
		cfg      RoundConfig
		wantErr  string
	}{
		{name: "nil_proposer", cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, LedgerPath: "l", Domain: "evals/specs/demo.md", SkillName: "k"}, wantErr: "proposer is required"},
		{name: "missing_ledger", proposer: prop, cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, Domain: "evals/specs/demo.md", SkillName: "k"}, wantErr: "ledger path is required"},
		{name: "missing_spec", proposer: prop, cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, LedgerPath: "l", SkillName: "k"}, wantErr: "domain is required"},
		{name: "missing_skill", proposer: prop, cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, LedgerPath: "l", Domain: "evals/specs/demo.md"}, wantErr: "skill name is required"},
		{name: "missing_baseline_dir", proposer: prop, cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, LedgerPath: filepath.Join(tmp, "l.jsonl"), Domain: "evals/specs/demo.md", SkillName: "k", BaselineDir: filepath.Join(tmp, "nope")}, wantErr: "load baseline artifacts"},
		{name: "nil_launcher_after_clean_diff", proposer: prop, cfg: RoundConfig{ForbiddenTokens: []string{"pulse-chaos"}, LedgerPath: filepath.Join(tmp, "l2.jsonl"), Domain: "evals/specs/demo.md", SkillName: "k"}, wantErr: "evaluator client is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runner := NewRoundRunnerWithCritic(tc.launcher, tc.proposer, nil)
			if _, err := runner.RunRound(context.Background(), tc.cfg); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				require.FailNowf(t, "test failed", "expected error containing %q for %s, got %v", tc.wantErr, tc.name, err)
			}
		})
	}

	// Proposer error path.
	errProp := &fakeProposer{err: errors.New("proposer failed")}
	if _, err := NewRoundRunnerWithCritic(nil, errProp, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      filepath.Join(tmp, "l3.jsonl"),
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
	}); err == nil || !strings.Contains(err.Error(), "proposer failed") {
		require.FailNowf(t, "test failed", "expected proposer failed error, got %v", err)
	}

	// Malformed ledger error in RunRound.
	badLedger := filepath.Join(tmp, "bad.jsonl")
	if err := os.WriteFile(badLedger, []byte("{bad\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write bad ledger: %v", err)
	}
	if _, err := NewRoundRunnerWithCritic(nil, prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      badLedger,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
	}); err == nil {
		require.FailNow(t, "expected error on malformed ledger")
	}

	// Matrix failure in RunRound.
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(failSrv.Close)
	if _, err := NewRoundRunnerWithCritic(NewEvaluatorClient(failSrv.URL, failSrv.Client()), prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      filepath.Join(tmp, "l4.jsonl"),
		Domain:          "evals/specs/demo.md",
		SkillName:       "k",
		Engines:         []string{"agy"},
	}); err == nil {
		require.FailNow(t, "expected error on matrix failure")
	}

	// Candidate artifacts dir missing after successful matrix.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		_ = json.NewEncoder(w).Encode(RunStatus{ID: "r1", Phase: "Succeeded"})
	}))
	t.Cleanup(okSrv.Close)
	if _, err := NewRoundRunnerWithCritic(NewEvaluatorClient(okSrv.URL, okSrv.Client()), prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		LedgerPath:      filepath.Join(tmp, "l5.jsonl"),
		ArtifactsDir:    filepath.Join(tmp, "missing-artifacts"),
		Domain:          "evals/specs/demo.md",
		SkillName:       "k",
		Engines:         []string{"agy"},
	}); err == nil {
		require.FailNow(t, "expected error on missing candidate artifacts dir")
	}
}

func TestLoadCandidateEngineScores(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	agyDir := filepath.Join(tmp, "run-agy")
	claudeDir := filepath.Join(tmp, "run-claude")
	writeTrialArtifactFixture(t, agyDir, "agy", 5, 0, true)
	writeTrialArtifactFixture(t, claudeDir, "claude", 4, 1, false)

	scores, err := loadCandidateEngineScores("", []string{"agy", "claude"}, map[string]string{
		"agy":    agyDir,
		"claude": claudeDir,
	}, 0)
	if err != nil {
		require.FailNowf(t, "test failed", "loadCandidateEngineScores per-engine: %v", err)
	}
	if scores["agy"].PassedCount != 5 || scores["claude"].PassedCount != 4 {
		require.FailNowf(t, "test failed", "unexpected per-engine scores: %+v", scores)
	}

	// Leaf <engine>-<mode> directory fallback extracts only that engine even when sibling engines
	// and real eval-runner subdirs (sterile-share, workspace) exist inside the leaf directory.
	writeTrialArtifactFixture(t, agyDir, "claude", 2, 3, false)
	agyLeaf := filepath.Join(agyDir, "agy-treatment")
	for _, sub := range []string{"sterile-share", "workspace"} {
		if mkErr := os.MkdirAll(filepath.Join(agyLeaf, sub), 0o755); mkErr != nil {
			require.FailNowf(t, "test failed", "mkdir %s: %v", sub, mkErr)
		}
	}
	leafScores, err := loadCandidateEngineScores("", []string{"agy"}, map[string]string{
		"agy": agyLeaf,
	}, 0)
	if err != nil || len(leafScores) != 1 || leafScores["agy"].PassedCount != 5 {
		require.FailNowf(t, "test failed", "expected only agy score 5, got %+v, err=%v", leafScores, err)
	}

	// Missing per-engine artifacts directory is skipped so incomplete-matrix handling records the round.
	missingScores, missingErr := loadCandidateEngineScores("", []string{"agy", "claude"}, map[string]string{
		"agy":    agyDir,
		"claude": filepath.Join(tmp, "nonexistent-engine-dir"),
	}, 0)
	if missingErr != nil {
		require.FailNowf(t, "test failed", "expected missing per-engine dir to be skipped, got %v", missingErr)
	}
	if len(missingScores) != 1 || missingScores["agy"].PassedCount != 5 {
		require.FailNowf(t, "test failed", "expected only agy score when claude dir missing, got %+v", missingScores)
	}

	emptyScores, err := loadCandidateEngineScores("", []string{"agy"}, nil, 0)
	if err != nil || len(emptyScores) != 0 {
		require.FailNowf(t, "test failed", "expected empty scores with nil perEngine, got %+v, err=%v", emptyScores, err)
	}
	if got := resolveEngineArtifactDir("/local", "/other/path"); got != "/other/path" {
		require.FailNowf(t, "test failed", "resolveEngineArtifactDir non-/artifacts = %q, want /other/path", got)
	}
	notDir := filepath.Join(tmp, "not-a-dir")
	if writeErr := os.WriteFile(notDir, []byte("x"), 0o644); writeErr != nil {
		require.FailNowf(t, "test failed", "write file: %v", writeErr)
	}
	if _, readErr := loadCandidateEngineScores("", []string{"agy"}, map[string]string{"agy": notDir}, 0); readErr == nil {
		require.FailNow(t, "expected non-ErrNotExist read error for file path")
	}
}

func TestRoundRunner_RunRound_ArtifactsRootMappingFourEngines(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	artifactsRoot := filepath.Join(tmp, "local-artifacts")
	ledgerPath := filepath.Join(tmp, "ledger.jsonl")

	for i, eng := range DefaultEngines {
		runDir := filepath.Join(artifactsRoot, "cand-map-"+eng)
		writeTrialArtifactFixture(t, runDir, eng, 6+i, 0, true)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Succeeded",
				ArtifactsDir: "/artifacts/" + req.ID + "/" + req.Engine + "-treatment",
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			eng := runID[strings.LastIndex(runID, "-")+1:]
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           runID,
				Phase:        "Succeeded",
				ArtifactsDir: "/artifacts/" + runID + "/" + eng + "-treatment",
			})
		}
	}))
	defer srv.Close()

	prop := &fakeProposer{
		out: ProposalOutput{
			CandidateID: "cand-map",
			Hypothesis:  "map /artifacts root across four engines",
			GitRef:      "eval/cand-map",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n",
		},
	}

	res, err := NewRoundRunnerWithCritic(NewEvaluatorClient(srv.URL, srv.Client()), prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		RunPrefix:       "cand-map",
		ArtifactsDir:    artifactsRoot,
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound: %v", err)
	}
	if !res.Candidate.Accepted {
		require.FailNowf(t, "test failed", "expected 4-engine round accepted, got %+v", res.Candidate)
	}
	for i, eng := range DefaultEngines {
		if got := res.Candidate.EngineScores[eng].PassedCount; got != 6+i {
			require.FailNowf(t, "test failed", "EngineScores[%s].PassedCount = %d, want %d", eng, got, 6+i)
		}
	}
}

func TestRoundRunner_RunRound_BaselinePrefix(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	artifactsRoot := filepath.Join(tmp, "artifacts")
	ledgerPath := filepath.Join(tmp, "ledger.jsonl")

	writeTrialArtifactFixture(t, filepath.Join(artifactsRoot, "base-run-agy"), "agy", 6, 4, false)
	writeTrialArtifactFixture(t, filepath.Join(artifactsRoot, "base-run-claude"), "claude", 7, 3, false)
	writeTrialArtifactFixture(t, filepath.Join(artifactsRoot, "unrelated-agy"), "agy", 1, 9, false)
	writeTrialArtifactFixture(t, filepath.Join(artifactsRoot, "cand-1-agy"), "agy", 9, 1, true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(artifactsRoot, "cand-1-agy", "agy-treatment"),
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           runID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(artifactsRoot, "cand-1-agy", "agy-treatment"),
			})
		}
	}))
	defer srv.Close()

	prop := &fakeProposer{
		out: ProposalOutput{
			CandidateID: "cand-1",
			Hypothesis:  "prefix baseline test",
			GitRef:      "eval/cand-1",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n",
		},
	}

	res, err := NewRoundRunnerWithCritic(NewEvaluatorClient(srv.URL, srv.Client()), prop, nil).RunRound(context.Background(), RoundConfig{
		ForbiddenTokens: []string{"pulse-chaos"},
		BaselineDir:     artifactsRoot,
		BaselinePrefix:  "base-run",
		ArtifactsDir:    artifactsRoot,
		LedgerPath:      ledgerPath,
		Domain:          "evals/specs/demo.md",
		SkillName:       "demo",
		Engines:         []string{"agy"},
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunRound: %v", err)
	}
	if !res.Candidate.Accepted {
		require.FailNowf(t, "test failed", "expected accepted candidate, got %+v", res.Candidate)
	}
	if got := prop.last.BaselineSummary.EngineScores["agy"].PassedCount; got != 6 {
		require.FailNowf(t, "test failed", "expected baseline agy PassedCount=6 from prefix dir, got %d", got)
	}
	if got := prop.last.BaselineSummary.EngineScores["claude"].PassedCount; got != 7 {
		require.FailNowf(t, "test failed", "expected baseline claude PassedCount=7 from prefix dir, got %d", got)
	}
}

func writeInitFailureArtifactFixture(t *testing.T, runDir, engine string) {
	t.Helper()
	trialDir := filepath.Join(runDir, engine+"-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir %s: %v", trialDir, err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"`+engine+`","mode":"treatment","duration_ms":100,"skill_loaded":false}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write trial-result: %v", err)
	}
	grade := GradeReport{
		Spec:        "demo/pulse",
		Passed:      false,
		PassedCount: 0,
		FailedCount: 1,
		Scenarios: []ScenarioResult{
			{ID: "INIT", Name: "init", Passed: false, Detail: "upstream 404"},
		},
	}
	raw, err := json.Marshal(grade)
	if err != nil {
		require.FailNowf(t, "test failed", "marshal grade: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"), raw, 0o644); err != nil {
		require.FailNowf(t, "test failed", "write grade: %v", err)
	}
}

func TestEnginesNeedingRetry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		engines []string
		scores  map[string]EngineScore
		want    []string
	}{
		{
			name:    "missing_and_zero_total_flagged",
			engines: []string{"agy", "claude", "codex"},
			scores: map[string]EngineScore{
				"claude": {Engine: "claude", TotalScenarios: 0},
				"codex":  {Engine: "codex", PassedCount: 9, FailedCount: 3, TotalScenarios: 12, FailedScenarioIDs: []string{"D1", "D2", "D3"}},
			},
			want: []string{"agy", "claude"},
		},
		{
			name:    "init_flake_flagged_normal_failure_not_flagged",
			engines: []string{"agy", "claude"},
			scores: map[string]EngineScore{
				"agy":    {Engine: "agy", PassedCount: 0, FailedCount: 1, TotalScenarios: 1, FailedScenarioIDs: []string{"INIT"}},
				"claude": {Engine: "claude", PassedCount: 9, FailedCount: 3, TotalScenarios: 12, FailedScenarioIDs: []string{"D1", "D2", "D3"}},
			},
			want: []string{"agy"},
		},
		{
			name:    "healthy_engines_not_flagged",
			engines: []string{"agy", "claude"},
			scores: map[string]EngineScore{
				"agy":    {Engine: "agy", PassedCount: 12, FailedCount: 0, TotalScenarios: 12},
				"claude": {Engine: "claude", PassedCount: 11, FailedCount: 1, TotalScenarios: 12, FailedScenarioIDs: []string{"D9"}},
			},
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := enginesNeedingRetry(tc.engines, tc.scores)
			if !slices.Equal(got, tc.want) {
				require.FailNowf(t, "test failed", "enginesNeedingRetry() = %v, want %v", got, tc.want)
			}
		})
	}
}

func newRetryTestLauncherServer(t *testing.T, artifactsRoot string) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu          sync.Mutex
		launchedIDs []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			launchedIDs = append(launchedIDs, req.ID)
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(artifactsRoot, req.ID, req.Engine+"-treatment"),
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			eng := runID[strings.LastIndex(runID, "-")+1:]
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           runID,
				Phase:        "Succeeded",
				ArtifactsDir: filepath.Join(artifactsRoot, runID, eng+"-treatment"),
			})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), launchedIDs...)
	}
}

func TestRoundRunner_RunRound_InitRetryGuard(t *testing.T) {
	t.Parallel()

	type trialFixture struct {
		runID  string
		engine string
		isInit bool
		passed int
		failed int
		replay bool
	}

	tests := []struct {
		name             string
		fixtures         []trialFixture
		wantLaunchedIDs  []string
		wantAgyPassed    int
		wantAgyFailed    int
		wantClaudePassed int
		wantAgyDirSubstr string
	}{
		{
			name: "init_flake_retried_once_and_recovered_sibling_not_retried",
			fixtures: []trialFixture{
				{runID: "cand-r1-agy", engine: "agy", isInit: true},
				{runID: "cand-r1-claude", engine: "claude", passed: 10, failed: 2, replay: true},
				{runID: "cand-r1-retry1-agy", engine: "agy", passed: 11, failed: 1, replay: true},
			},
			wantLaunchedIDs:  []string{"cand-r1-agy", "cand-r1-claude", "cand-r1-retry1-agy"},
			wantAgyPassed:    11,
			wantAgyFailed:    1,
			wantClaudePassed: 10,
			wantAgyDirSubstr: "cand-r1-retry1-agy",
		},
		{
			name: "persistent_init_flake_capped_at_one_retry",
			fixtures: []trialFixture{
				{runID: "cand-r1-agy", engine: "agy", isInit: true},
				{runID: "cand-r1-claude", engine: "claude", passed: 10, failed: 2, replay: true},
				{runID: "cand-r1-retry1-agy", engine: "agy", isInit: true},
			},
			wantLaunchedIDs:  []string{"cand-r1-agy", "cand-r1-claude", "cand-r1-retry1-agy"},
			wantAgyPassed:    0,
			wantAgyFailed:    1,
			wantClaudePassed: 10,
			wantAgyDirSubstr: "cand-r1-agy",
		},
		{
			name: "normal_non_init_failure_not_retried",
			fixtures: []trialFixture{
				{runID: "cand-r1-agy", engine: "agy", passed: 9, failed: 3, replay: false},
				{runID: "cand-r1-claude", engine: "claude", passed: 10, failed: 2, replay: true},
			},
			wantLaunchedIDs:  []string{"cand-r1-agy", "cand-r1-claude"},
			wantAgyPassed:    9,
			wantAgyFailed:    3,
			wantClaudePassed: 10,
			wantAgyDirSubstr: "cand-r1-agy",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tmp := t.TempDir()
			artifactsRoot := filepath.Join(tmp, "artifacts")
			ledgerPath := filepath.Join(tmp, "ledger.jsonl")
			for _, f := range tc.fixtures {
				runDir := filepath.Join(artifactsRoot, f.runID)
				if f.isInit {
					writeInitFailureArtifactFixture(t, runDir, f.engine)
				} else {
					writeTrialArtifactFixture(t, runDir, f.engine, f.passed, f.failed, f.replay)
				}
			}

			srv, getLaunched := newRetryTestLauncherServer(t, artifactsRoot)
			client := NewEvaluatorClient(srv.URL, srv.Client())
			client.pollMin = time.Microsecond
			client.pollMax = 2 * time.Microsecond

			prop := &fakeProposer{
				out: ProposalOutput{
					CandidateID: "cand-r1",
					Hypothesis:  "retry guard test",
					GitRef:      "eval/cand-r1",
					Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean rule.\n",
				},
			}

			res, err := NewRoundRunnerWithCritic(client, prop, nil).RunRound(context.Background(), RoundConfig{
				ForbiddenTokens: []string{"pulse-chaos"},
				RunPrefix:       "cand-r1",
				ArtifactsDir:    artifactsRoot,
				LedgerPath:      ledgerPath,
				Domain:          "evals/specs/demo.md",
				SkillName:       "demo",
				Engines:         []string{"agy", "claude"},
				Cleanup:         true,
			})
			if err != nil {
				require.FailNowf(t, "test failed", "RunRound: %v", err)
			}
			assertInitRetryGuardResult(t, res, getLaunched(), ledgerPath, tc.wantLaunchedIDs, tc.wantAgyPassed, tc.wantAgyFailed, tc.wantClaudePassed, tc.wantAgyDirSubstr)
		})
	}
}

func assertInitRetryGuardResult(
	t *testing.T,
	res RoundResult,
	gotIDs []string,
	ledgerPath string,
	wantLaunchedIDs []string,
	wantAgyPassed, wantAgyFailed, wantClaudePassed int,
	wantAgyDirSubstr string,
) {
	t.Helper()
	if !res.Candidate.Accepted {
		require.FailNowf(t, "test failed", "expected accepted candidate, got %+v", res.Candidate)
	}
	slices.Sort(gotIDs)
	wantIDs := append([]string(nil), wantLaunchedIDs...)
	slices.Sort(wantIDs)
	if !slices.Equal(gotIDs, wantIDs) {
		require.FailNowf(t, "test failed", "launched run IDs = %v, want %v", gotIDs, wantIDs)
	}
	agyScore := res.Candidate.EngineScores["agy"]
	if agyScore.PassedCount != wantAgyPassed || agyScore.FailedCount != wantAgyFailed {
		require.FailNowf(t, "test failed", "agy score = %d passed / %d failed, want %d passed / %d failed", agyScore.PassedCount, agyScore.FailedCount, wantAgyPassed, wantAgyFailed)
	}
	if claudeScore := res.Candidate.EngineScores["claude"]; claudeScore.PassedCount != wantClaudePassed {
		require.FailNowf(t, "test failed", "claude PassedCount = %d, want %d", claudeScore.PassedCount, wantClaudePassed)
	}
	if !strings.Contains(res.Matrix.ArtifactDirs["agy"], wantAgyDirSubstr) {
		require.FailNowf(t, "test failed", "Matrix.ArtifactDirs[agy] = %q, want substring %q", res.Matrix.ArtifactDirs["agy"], wantAgyDirSubstr)
	}
	ledger, err := LoadLedger(ledgerPath)
	if err != nil {
		require.FailNowf(t, "test failed", "LoadLedger: %v", err)
	}
	if len(ledger.Records) != 1 || ledger.Records[0].EngineScores["agy"].PassedCount != wantAgyPassed {
		require.FailNowf(t, "test failed", "ledger agy score = %+v, want PassedCount=%d", ledger.Records, wantAgyPassed)
	}
}

type fakeCritic struct {
	verdict  CriticVerdict
	err      error
	called   bool
	gotInput CriticInput
}

func (f *fakeCritic) Review(_ context.Context, input CriticInput) (CriticVerdict, error) {
	f.called = true
	f.gotInput = input
	if f.err != nil {
		return CriticVerdict{}, f.err
	}
	return f.verdict, nil
}

func TestRoundRunner_CriticGateAndStallAndSkillBytes(t *testing.T) {
	t.Parallel()

	cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Use general principles.\n"

	t.Run("critic_rejection_skips_matrix_and_records_skill_bytes", func(t *testing.T) {
		t.Parallel()

		tmp := t.TempDir()
		ledgerPath := filepath.Join(tmp, "ledger.jsonl")
		// Seed stalled ledger (best=8, then 2 non-improving accepted rounds).
		for _, rec := range []CandidateRecord{
			{ID: "c0", GitRef: "eval/c0", SkillName: "demo", Hypothesis: "base", Accepted: true, EngineScores: map[string]EngineScore{"agy": {Engine: "agy", PassedCount: 8, TotalScenarios: 10}}},
			{ID: "c1", ParentID: "c0", GitRef: "eval/c1", SkillName: "demo", Hypothesis: "h1", Accepted: true, EngineScores: map[string]EngineScore{"agy": {Engine: "agy", PassedCount: 8, TotalScenarios: 10}}},
			{ID: "c2", ParentID: "c0", GitRef: "eval/c2", SkillName: "demo", Hypothesis: "h2", Accepted: true, EngineScores: map[string]EngineScore{"agy": {Engine: "agy", PassedCount: 7, TotalScenarios: 10}}},
		} {
			if err := AppendLedger(ledgerPath, rec); err != nil {
				require.FailNowf(t, "test failed", "AppendLedger seed: %v", err)
			}
		}

		proposer := &fakeProposer{
			out: ProposalOutput{
				CandidateID: "c3",
				ParentID:    "c0",
				Hypothesis:  "hardcode 3 retries",
				GitRef:      "eval/c3",
				Diff:        cleanDiff,
				SkillBytes:  1800,
			},
		}
		critic := &fakeCritic{
			verdict: CriticVerdict{Approved: false, Reason: "hardcoded retry budget of 3"},
		}

		// Nil launcher proves RunMatrix is never reached when critic rejects.
		runner := NewRoundRunnerWithCritic(nil, proposer, critic)
		res, err := runner.RunRound(context.Background(), RoundConfig{
			ForbiddenTokens: []string{"pulse-chaos"},
			LedgerPath:      ledgerPath,
			Domain:          "evals/specs/demo.md",
			SkillName:       "demo",
			Engines:         []string{"agy"},
			StallWindow:     2,
		})
		if err != nil {
			require.FailNowf(t, "test failed", "RunRound: %v", err)
		}
		if !proposer.last.Stall.Stalled || proposer.last.Stall.RoundsSinceImprovement != 2 {
			require.FailNowf(t, "test failed", "expected stalled state passed to proposer, got %+v", proposer.last.Stall)
		}
		if !critic.called || critic.gotInput.SkillBytes != 1800 {
			require.FailNowf(t, "test failed", "expected critic called with SkillBytes=1800, got called=%t input=%+v", critic.called, critic.gotInput)
		}
		if res.Candidate.Accepted || res.Candidate.RejectionReason != "critic: hardcoded retry budget of 3" {
			require.FailNowf(t, "test failed", "unexpected candidate: %+v", res.Candidate)
		}
		if res.Candidate.SkillBytes != 1800 {
			require.FailNowf(t, "test failed", "Candidate.SkillBytes = %d, want 1800", res.Candidate.SkillBytes)
		}
		if res.CriticVerdict == nil || res.CriticVerdict.Approved {
			require.FailNowf(t, "test failed", "unexpected CriticVerdict: %+v", res.CriticVerdict)
		}
		if res.Matrix != nil {
			require.FailNowf(t, "test failed", "expected nil Matrix on critic rejection, got %+v", res.Matrix)
		}
	})

	t.Run("critic_error_aborts_round", func(t *testing.T) {
		t.Parallel()

		tmp := t.TempDir()
		proposer := &fakeProposer{
			out: ProposalOutput{
				CandidateID: "c1",
				Hypothesis:  "test",
				GitRef:      "eval/c1",
				Diff:        cleanDiff,
			},
		}
		critic := &fakeCritic{err: errors.New("critic crashed")}
		runner := NewRoundRunnerWithCritic(nil, proposer, critic)
		if _, err := runner.RunRound(context.Background(), RoundConfig{
			ForbiddenTokens: []string{"pulse-chaos"},
			LedgerPath:      filepath.Join(tmp, "ledger.jsonl"),
			Domain:          "evals/specs/demo.md",
			SkillName:       "demo",
			Engines:         []string{"agy"},
		}); err == nil || !strings.Contains(err.Error(), "critic review") {
			require.FailNowf(t, "test failed", "expected critic review error, got %v", err)
		}
	})
}

func TestResolveRoundForbiddenTokens(t *testing.T) {
	t.Parallel()

	t.Run("loads_from_forbidden_file_when_unset", func(t *testing.T) {
		t.Parallel()
		forbiddenPath := filepath.Join(t.TempDir(), "forbidden.txt")
		require.NoError(t, os.WriteFile(forbiddenPath, []byte("secret-token\n# comment\nother-token\n"), 0o600))

		cfg := RoundConfig{ForbiddenFile: forbiddenPath}
		require.NoError(t, resolveRoundForbiddenTokens(&cfg))
		require.Equal(t, []string{"secret-token", "other-token"}, cfg.ForbiddenTokens)
	})

	t.Run("returns_error_for_missing_forbidden_file", func(t *testing.T) {
		t.Parallel()
		cfg := RoundConfig{ForbiddenFile: filepath.Join(t.TempDir(), "missing.txt")}
		require.Error(t, resolveRoundForbiddenTokens(&cfg))
	})
}
