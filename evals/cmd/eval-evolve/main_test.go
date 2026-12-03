package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/azylman/aerial/evals/pkg/evolve"
)

func TestRun_UsageAndUnknownSubcommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr string
	}{
		{name: "no_args", args: nil, wantCode: 2, wantStderr: "usage:"},
		{name: "unknown_subcommand", args: []string{"bogus"}, wantCode: 2, wantStderr: "unknown subcommand"},
		{name: "summarize_missing_dir", args: []string{"summarize"}, wantCode: 2, wantStderr: "-dir is required"},
		{name: "summarize_bad_flag", args: []string{"summarize", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "check_diff_missing_skill", args: []string{"check-diff"}, wantCode: 2, wantStderr: "-skill is required"},
		{name: "check_diff_bad_flag", args: []string{"check-diff", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "frontier_missing_ledger", args: []string{"frontier"}, wantCode: 2, wantStderr: "-ledger is required"},
		{name: "frontier_bad_flag", args: []string{"frontier", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "record_missing_ledger", args: []string{"record"}, wantCode: 2, wantStderr: "-ledger is required"},
		{name: "record_bad_flag", args: []string{"record", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "propose_bad_flag", args: []string{"propose", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "run_round_bad_flag", args: []string{"run-round", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "run_round_missing_launcher", args: []string{"run-round"}, wantCode: 2, wantStderr: "-launcher-url is required"},
		{name: "run_round_missing_ledger", args: []string{"run-round", "-launcher-url", "http://x"}, wantCode: 2, wantStderr: "-ledger is required"},
		{name: "run_round_missing_spec", args: []string{"run-round", "-launcher-url", "http://x", "-ledger", "l"}, wantCode: 2, wantStderr: "-spec is required"},
		{name: "run_round_missing_skill", args: []string{"run-round", "-launcher-url", "http://x", "-ledger", "l", "-spec", "s"}, wantCode: 2, wantStderr: "-skill is required"},
		{name: "run_round_missing_proposer", args: []string{"run-round", "-launcher-url", "http://x", "-ledger", "l", "-spec", "s", "-skill", "k"}, wantCode: 2, wantStderr: "-proposer-cmd is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := run(tc.args, strings.NewReader(""), &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("code=%d, want %d (stderr=%q)", code, tc.wantCode, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr=%q, want substring %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestRun_Summarize(t *testing.T) {
	t.Parallel()

	runDir := t.TempDir()
	trialDir := filepath.Join(runDir, "agy-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":1000,"skill_loaded":true}`), 0o644); err != nil {
		t.Fatalf("write trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"),
		[]byte(`{"passed_count":1,"failed_count":1,"scenarios":[{"id":"D1","passed":true},{"id":"D2","passed":false}]}`), 0o644); err != nil {
		t.Fatalf("write grade: %v", err)
	}

	// JSON format.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"summarize", "-dir", runDir, "-format", "json"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("summarize json failed: code=%d stderr=%q", code, stderr.String())
	}
	var summary evolve.RunGroupSummary
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if len(summary.Trials) != 1 || summary.Trials[0].Engine != "agy" {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// Markdown format.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", runDir, "-format", "markdown"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("summarize markdown failed: code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "**agy**") || !strings.Contains(stdout.String(), "failed: D2") {
		t.Fatalf("unexpected markdown output: %q", stdout.String())
	}

	// Unsupported format.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", runDir, "-format", "xml"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Fatalf("expected exit 2 for unsupported format, got %d", code)
	}

	// Missing directory.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", filepath.Join(runDir, "missing")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for missing dir, got %d", code)
	}

	// Prefix aggregation via -baseline-prefix.
	prefixRoot := t.TempDir()
	prefixedTrial := filepath.Join(prefixRoot, "crucible-2026-agy", "agy-treatment")
	if err := os.MkdirAll(prefixedTrial, 0o755); err != nil {
		t.Fatalf("mkdir prefixed trial: %v", err)
	}
	if err := os.WriteFile(filepath.Join(prefixedTrial, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":500,"skill_loaded":true}`), 0o644); err != nil {
		t.Fatalf("write prefixed trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(prefixedTrial, "grade.json"),
		[]byte(`{"passed_count":2,"failed_count":0,"scenarios":[{"id":"C1","passed":true},{"id":"C2","passed":true}]}`), 0o644); err != nil {
		t.Fatalf("write prefixed grade: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", prefixRoot, "-baseline-prefix", "crucible-2026"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("summarize with -baseline-prefix failed: code=%d stderr=%q", code, stderr.String())
	}
	var prefixSummary evolve.RunGroupSummary
	if err := json.Unmarshal(stdout.Bytes(), &prefixSummary); err != nil {
		t.Fatalf("unmarshal prefix summary: %v", err)
	}
	if len(prefixSummary.Trials) != 1 || prefixSummary.EngineScores["agy"].PassedCount != 2 {
		t.Fatalf("unexpected prefix summary: %+v", prefixSummary)
	}
}

func TestRun_CheckDiff(t *testing.T) {
	t.Parallel()

	cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean line.\n"
	badDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Mentions forge-chaos.\n"

	diffFile := filepath.Join(t.TempDir(), "cand.diff")
	if err := os.WriteFile(diffFile, []byte(badDiff), 0o644); err != nil {
		t.Fatalf("write diff: %v", err)
	}

	// Clean diff from stdin.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"check-diff", "-skill", "demo"}, strings.NewReader(cleanDiff), &stdout, &stderr); code != 0 {
		t.Fatalf("expected exit 0 for clean diff, got %d (stderr=%q)", code, stderr.String())
	}

	// Violating diff from file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"check-diff", "-skill", "demo", "-diff", diffFile}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for violating diff, got %d", code)
	}
	if !strings.Contains(stdout.String(), "forbidden_token") {
		t.Fatalf("expected forbidden_token in stdout, got %q", stdout.String())
	}

	// Missing diff file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"check-diff", "-skill", "demo", "-diff", filepath.Join(t.TempDir(), "nope.diff")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for missing diff file, got %d", code)
	}
}

func TestRun_RecordAndFrontier(t *testing.T) {
	t.Parallel()

	ledgerPath := filepath.Join(t.TempDir(), "ledger.jsonl")

	recJSON := `{"id":"c1","git_ref":"eval/c1","skill_name":"demo","hypothesis":"init","accepted":true,"engine_scores":{"agy":{"engine":"agy","passed_count":9,"skill_loaded":true,"replay_passed":true}}}`

	var stdout, stderr bytes.Buffer
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(recJSON), &stdout, &stderr); code != 0 {
		t.Fatalf("record failed: code=%d stderr=%q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"frontier", "-ledger", ledgerPath, "-engines", "agy,claude"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("frontier failed: code=%d stderr=%q", code, stderr.String())
	}
	var res evolve.ParetoResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal frontier: %v", err)
	}
	if len(res.FrontierIDs) != 1 || res.FrontierIDs[0] != "c1" {
		t.Fatalf("unexpected frontier: %+v", res)
	}

	// Invalid JSON to record.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader("{bad"), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for invalid json, got %d", code)
	}

	// Unknown field in record JSON is rejected strictly.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(`{"id":"c2","git_ref":"eval/c2","skill_name":"demo","acepted":true}`), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for unknown field, got %d", code)
	}

	// Trailing data after record JSON is rejected.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(recJSON+` {"extra":1}`), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for trailing json data, got %d", code)
	}

	// Invalid candidate to record (missing id).
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(`{"git_ref":"eval/c2","skill_name":"demo"}`), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for invalid candidate, got %d", code)
	}

	// Missing record file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath, "-record", filepath.Join(t.TempDir(), "missing.json")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for missing record file, got %d", code)
	}

	// Malformed ledger for frontier.
	badLedger := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(badLedger, []byte("{bad\n"), 0o644); err != nil {
		t.Fatalf("write bad ledger: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"frontier", "-ledger", badLedger}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for malformed ledger, got %d", code)
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, os.ErrClosed
}

func TestRun_StdoutWriteErrors(t *testing.T) {
	t.Parallel()

	runDir := t.TempDir()
	var stderr bytes.Buffer
	if code := run([]string{"summarize", "-dir", runDir, "-format", "markdown"}, strings.NewReader(""), errWriter{}, &stderr); code != 1 {
		t.Fatalf("expected exit 1 on markdown write error, got %d", code)
	}
	if code := run([]string{"check-diff", "-skill", "demo"}, strings.NewReader(""), errWriter{}, &stderr); code != 1 {
		t.Fatalf("expected exit 1 on check-diff json write error, got %d", code)
	}
}

type stubProposer struct {
	out evolve.ProposalOutput
}

func (s stubProposer) Propose(context.Context, evolve.ProposalInput) (evolve.ProposalOutput, error) {
	return s.out, nil
}

type stubCritic struct {
	verdict evolve.CriticVerdict
	err     error
}

func (s stubCritic) Review(context.Context, evolve.CriticInput) (evolve.CriticVerdict, error) {
	return s.verdict, s.err
}

func TestRun_RunRound(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	candDir := filepath.Join(tmp, "cand")
	trialDir := filepath.Join(candDir, "agy-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":100,"skill_loaded":true}`), 0o644); err != nil {
		t.Fatalf("write trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"),
		[]byte(`{"passed_count":3,"failed_count":0,"scenarios":[{"id":"D1","passed":true}]}`), 0o644); err != nil {
		t.Fatalf("write grade: %v", err)
	}

	var (
		postedReq   evolve.LauncherRunRequest
		proposerBin string
		proposerArg []string
		criticCfg   evolve.CriticConfig
		criticCalls int
	)
	srv := newRunRoundTestServer(t, trialDir, &postedReq)

	ledgerPath := filepath.Join(tmp, "ledger.jsonl")
	var stdout, stderr bytes.Buffer
	code := runRoundWith([]string{
		"-launcher-url", srv.URL,
		"-artifacts-dir", candDir,
		"-ledger", ledgerPath,
		"-spec", "evals/specs/demo.md",
		"-skill", "demo",
		"-engines", "agy",
		"-proposer-cmd", "fake-proposer --flag",
		"-critic-engine", "agy",
		"-critic-model", "gemini-2.5-pro",
		"-stall-window", "3",
		"-timeout", "600",
	}, &stdout, &stderr, func(cmd string, args ...string) evolve.Proposer {
		proposerBin = cmd
		proposerArg = args
		return stubProposer{out: evolve.ProposalOutput{
			CandidateID: "c1",
			Hypothesis:  "improve clarity",
			GitRef:      "eval/c1",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Be clear.\n",
			SkillBytes:  1024,
		}}
	}, func(cfg evolve.CriticConfig) evolve.Critic {
		criticCalls++
		criticCfg = cfg
		return stubCritic{verdict: evolve.CriticVerdict{Approved: true, Reason: "looks good"}}
	})
	if code != 0 {
		t.Fatalf("runRoundWith failed: code=%d stderr=%q", code, stderr.String())
	}
	assertRunRoundWiring(t, proposerBin, proposerArg, postedReq)
	if criticCalls != 1 || criticCfg.Engine != "agy" || criticCfg.Model != "gemini-2.5-pro" {
		t.Fatalf("unexpected critic wiring: calls=%d cfg=%+v", criticCalls, criticCfg)
	}

	var res evolve.RoundResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal RoundResult: %v", err)
	}
	if !res.Candidate.Accepted || res.Candidate.ID != "c1" || res.Candidate.SkillBytes != 1024 {
		t.Fatalf("unexpected RoundResult: %+v", res)
	}
	if res.CriticVerdict == nil || !res.CriticVerdict.Approved {
		t.Fatalf("expected approved CriticVerdict, got %+v", res.CriticVerdict)
	}

	// Empty -critic-engine disables the critic factory.
	stdout.Reset()
	stderr.Reset()
	disabledCalls := 0
	code = runRoundWith([]string{
		"-launcher-url", srv.URL,
		"-artifacts-dir", candDir,
		"-ledger", filepath.Join(tmp, "ledger-nocritic.jsonl"),
		"-spec", "evals/specs/demo.md",
		"-skill", "demo",
		"-engines", "agy",
		"-proposer-cmd", "fake-proposer",
		"-critic-engine", "",
	}, &stdout, &stderr, func(cmd string, args ...string) evolve.Proposer {
		return stubProposer{out: evolve.ProposalOutput{
			CandidateID: "c2",
			Hypothesis:  "improve clarity",
			GitRef:      "eval/c2",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Be clear.\n",
		}}
	}, func(cfg evolve.CriticConfig) evolve.Critic {
		disabledCalls++
		return stubCritic{verdict: evolve.CriticVerdict{Approved: false, Reason: "should not run"}}
	})
	if code != 0 || disabledCalls != 0 {
		t.Fatalf("expected critic disabled (code=0, calls=0), got code=%d calls=%d stderr=%q", code, disabledCalls, stderr.String())
	}

	// Error path through top-level run() with nonexistent proposer binary.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{
		"run-round",
		"-launcher-url", srv.URL,
		"-ledger", ledgerPath,
		"-spec", "evals/specs/demo.md",
		"-skill", "demo",
		"-proposer-cmd", "/nonexistent-proposer-binary-xyz",
	}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for failing proposer command, got %d", code)
	}
	if !strings.Contains(stderr.String(), "run-round failed") || !strings.Contains(stderr.String(), "run proposer command") {
		t.Fatalf("expected run-round failed and run proposer command in stderr, got %q", stderr.String())
	}
}

func TestRun_Propose(t *testing.T) {
	t.Parallel()

	var capturedCfg evolve.ProposerConfig
	var stdout, stderr bytes.Buffer
	inJSON := `{"skill_name":"demo","spec":"evals/specs/demo.md","engines":["claude"]}`

	code := runProposeWith(
		[]string{"-engine", "agy", "-model", "gemini-2.5-pro", "-repo-url", "https://example.com/repo.git", "-base-ref", "develop", "-max-added-lines", "50", "-forbidden", "tokA,tokB"},
		strings.NewReader(inJSON),
		&stdout,
		&stderr,
		func(cfg evolve.ProposerConfig) evolve.Proposer {
			capturedCfg = cfg
			return stubProposer{out: evolve.ProposalOutput{
				CandidateID: "cand-1",
				Hypothesis:  "improve clarity",
				GitRef:      "eval/cand-1",
				Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clear.\n",
			}}
		},
	)
	if code != 0 {
		t.Fatalf("runProposeWith failed: code=%d stderr=%q", code, stderr.String())
	}
	if capturedCfg.Engine != "agy" || capturedCfg.Model != "gemini-2.5-pro" || capturedCfg.RepoURL != "https://example.com/repo.git" ||
		capturedCfg.BaseRef != "develop" || capturedCfg.MaxAddedLines != 50 || len(capturedCfg.ForbiddenTokens) != 2 {
		t.Fatalf("unexpected ProposerConfig: %+v", capturedCfg)
	}

	var out evolve.ProposalOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal ProposalOutput: %v", err)
	}
	if out.CandidateID != "cand-1" || out.GitRef != "eval/cand-1" {
		t.Fatalf("unexpected ProposalOutput: %+v", out)
	}

	// Invalid JSON on stdin.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"propose"}, strings.NewReader("{bad"), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for invalid json, got %d", code)
	}

	// Top-level run() error path with invalid skill name.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"propose"}, strings.NewReader(`{"skill_name":"../bad"}`), &stdout, &stderr); code != 1 {
		t.Fatalf("expected exit 1 for invalid skill name, got %d", code)
	}
	if !strings.Contains(stderr.String(), "propose failed") {
		t.Fatalf("expected propose failed in stderr, got %q", stderr.String())
	}
}

func assertRunRoundWiring(t *testing.T, proposerBin string, proposerArg []string, postedReq evolve.LauncherRunRequest) {
	t.Helper()
	if proposerBin != "fake-proposer" || len(proposerArg) != 1 || proposerArg[0] != "--flag" {
		t.Fatalf("unexpected proposer cmd=%q args=%v", proposerBin, proposerArg)
	}
	if postedReq.Engine != "agy" || postedReq.Spec != "evals/specs/demo.md" || postedReq.Skill != "demo" ||
		postedReq.GitRef != "eval/c1" || postedReq.TimeoutSec != 600 {
		t.Fatalf("unexpected posted LauncherRunRequest: %+v", postedReq)
	}
}

func newRunRoundTestServer(t *testing.T, trialDir string, dst any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(evolve.LauncherRunStatus{ID: "r1", Phase: "Succeeded", ArtifactsDir: trialDir})
		case r.Method == http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(evolve.LauncherRunStatus{ID: "r1", Phase: "Succeeded", ArtifactsDir: trialDir})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func setupBrownfieldTrialDir(t *testing.T, tmp string) (string, string) {
	t.Helper()
	candDir := filepath.Join(tmp, "cand")
	trialDir := filepath.Join(candDir, "agy-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":100,"skill_loaded":true}`), 0o644); err != nil {
		t.Fatalf("write trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"),
		[]byte(`{"passed_count":3,"failed_count":0,"scenarios":[{"id":"D1","passed":true}]}`), 0o644); err != nil {
		t.Fatalf("write grade: %v", err)
	}
	return candDir, trialDir
}

func TestRun_RunRound_BrownfieldFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		extraFlags     []string
		wantSeedDir    string
		wantHasSeed    bool
		wantPromptFile string
		wantHasPrompt  bool
	}{
		{
			name:           "with_seed_dir_and_prompt_file",
			extraFlags:     []string{"-seed-dir", "evals/specs/06-ledgerline/seed", "-prompt-file", "evals/specs/06-ledgerline/prompt.md"},
			wantSeedDir:    "evals/specs/06-ledgerline/seed",
			wantHasSeed:    true,
			wantPromptFile: "evals/specs/06-ledgerline/prompt.md",
			wantHasPrompt:  true,
		},
		{
			name:          "omitted_when_unset",
			extraFlags:    nil,
			wantHasSeed:   false,
			wantHasPrompt: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tmp := t.TempDir()
			candDir, trialDir := setupBrownfieldTrialDir(t, tmp)

			var postedMap map[string]any
			srv := newRunRoundTestServer(t, trialDir, &postedMap)

			args := append([]string{
				"-launcher-url", srv.URL,
				"-artifacts-dir", candDir,
				"-ledger", filepath.Join(tmp, "ledger.jsonl"),
				"-spec", "evals/specs/06-ledgerline/spec.md",
				"-skill", "demo",
				"-engines", "agy",
				"-proposer-cmd", "fake-proposer",
			}, tc.extraFlags...)

			var stdout, stderr bytes.Buffer
			code := runRoundWith(args, &stdout, &stderr, func(cmd string, args ...string) evolve.Proposer {
				return stubProposer{out: evolve.ProposalOutput{
					CandidateID: "c1",
					Hypothesis:  "improve clarity",
					GitRef:      "eval/c1",
					Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Be clear.\n",
				}}
			}, nil)
			if code != 0 {
				t.Fatalf("runRoundWith failed: code=%d stderr=%q", code, stderr.String())
			}

			gotSeed, hasSeed := postedMap["seed_dir"]
			if hasSeed != tc.wantHasSeed || (tc.wantHasSeed && gotSeed != tc.wantSeedDir) {
				t.Fatalf("seed_dir = (%v, %v), want (%v, %q)", gotSeed, hasSeed, tc.wantHasSeed, tc.wantSeedDir)
			}
			gotPrompt, hasPrompt := postedMap["prompt_file"]
			if hasPrompt != tc.wantHasPrompt || (tc.wantHasPrompt && gotPrompt != tc.wantPromptFile) {
				t.Fatalf("prompt_file = (%v, %v), want (%v, %q)", gotPrompt, hasPrompt, tc.wantHasPrompt, tc.wantPromptFile)
			}
		})
	}
}
