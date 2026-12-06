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
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/rrsi/pkg/rrsi"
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
		{name: "run_round_missing_evaluator", args: []string{"run-round", "-evaluator-url", ""}, wantCode: 2, wantStderr: "-evaluator-url is required"},
		{name: "run_round_missing_ledger", args: []string{"run-round", "-evaluator-url", "http://x"}, wantCode: 2, wantStderr: "-ledger is required"},
		{name: "run_round_missing_spec", args: []string{"run-round", "-evaluator-url", "http://x", "-ledger", "l"}, wantCode: 2, wantStderr: "-domain is required"},
		{name: "run_round_missing_skill", args: []string{"run-round", "-evaluator-url", "http://x", "-ledger", "l", "-domain", "s"}, wantCode: 2, wantStderr: "-skill is required"},
		{name: "run_round_missing_proposer", args: []string{"run-round", "-evaluator-url", "http://x", "-ledger", "l", "-domain", "s", "-skill", "k"}, wantCode: 2, wantStderr: "-proposer-cmd is required"},
		{name: "run_matrix_bad_flag", args: []string{"run-matrix", "-nope"}, wantCode: 2, wantStderr: "-nope"},
		{name: "run_matrix_missing_evaluator", args: []string{"run-matrix", "-evaluator-url", ""}, wantCode: 2, wantStderr: "-evaluator-url is required"},
		{name: "run_matrix_missing_domain", args: []string{"run-matrix", "-evaluator-url", "http://x"}, wantCode: 2, wantStderr: "-domain is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			code := run(tc.args, strings.NewReader(""), &stdout, &stderr)
			if code != tc.wantCode {
				require.FailNowf(t, "test failed", "code=%d, want %d (stderr=%q)", code, tc.wantCode, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				require.FailNowf(t, "test failed", "stderr=%q, want substring %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestRun_Summarize(t *testing.T) {
	t.Parallel()

	runDir := t.TempDir()
	trialDir := filepath.Join(runDir, "agy-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":1000,"skill_loaded":true}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"),
		[]byte(`{"passed_count":1,"failed_count":1,"scenarios":[{"id":"D1","passed":true},{"id":"D2","passed":false}]}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write grade: %v", err)
	}

	// JSON format.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"summarize", "-dir", runDir, "-format", "json"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "summarize json failed: code=%d stderr=%q", code, stderr.String())
	}
	var summary rrsi.RunGroupSummary
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		require.FailNowf(t, "test failed", "unmarshal summary: %v", err)
	}
	if len(summary.Trials) != 1 || summary.Trials[0].Engine != "agy" {
		require.FailNowf(t, "test failed", "unexpected summary: %+v", summary)
	}

	// Markdown format.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", runDir, "-format", "markdown"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "summarize markdown failed: code=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "**agy**") || !strings.Contains(stdout.String(), "failed: D2") {
		require.FailNowf(t, "test failed", "unexpected markdown output: %q", stdout.String())
	}

	// Unsupported format.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", runDir, "-format", "xml"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		require.FailNowf(t, "test failed", "expected exit 2 for unsupported format, got %d", code)
	}

	// Missing directory.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", filepath.Join(runDir, "missing")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for missing dir, got %d", code)
	}

	// Prefix aggregation via -baseline-prefix.
	prefixRoot := t.TempDir()
	prefixedTrial := filepath.Join(prefixRoot, "crucible-2026-agy", "agy-treatment")
	if err := os.MkdirAll(prefixedTrial, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir prefixed trial: %v", err)
	}
	if err := os.WriteFile(filepath.Join(prefixedTrial, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":500,"skill_loaded":true}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prefixed trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(prefixedTrial, "grade.json"),
		[]byte(`{"passed_count":2,"failed_count":0,"scenarios":[{"id":"C1","passed":true},{"id":"C2","passed":true}]}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write prefixed grade: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"summarize", "-dir", prefixRoot, "-baseline-prefix", "crucible-2026"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "summarize with -baseline-prefix failed: code=%d stderr=%q", code, stderr.String())
	}
	var prefixSummary rrsi.RunGroupSummary
	if err := json.Unmarshal(stdout.Bytes(), &prefixSummary); err != nil {
		require.FailNowf(t, "test failed", "unmarshal prefix summary: %v", err)
	}
	if len(prefixSummary.Trials) != 1 || prefixSummary.EngineScores["agy"].PassedCount != 2 {
		require.FailNowf(t, "test failed", "unexpected prefix summary: %+v", prefixSummary)
	}
}

func TestRun_CheckDiff(t *testing.T) {
	t.Parallel()

	cleanDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clean line.\n"
	badDiff := "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Mentions forge-chaos.\n"

	diffFile := filepath.Join(t.TempDir(), "cand.diff")
	if err := os.WriteFile(diffFile, []byte(badDiff), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write diff: %v", err)
	}

	// Clean diff from stdin.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"check-diff", "-skill", "demo", "-forbidden-file", writeForbiddenFile(t)}, strings.NewReader(cleanDiff), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "expected exit 0 for clean diff, got %d (stderr=%q)", code, stderr.String())
	}

	// Violating diff from file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"check-diff", "-skill", "demo", "-forbidden-file", writeForbiddenFile(t), "-diff", diffFile}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for violating diff, got %d", code)
	}
	if !strings.Contains(stdout.String(), "forbidden_token") {
		require.FailNowf(t, "test failed", "expected forbidden_token in stdout, got %q", stdout.String())
	}

	// Missing diff file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"check-diff", "-skill", "demo", "-forbidden-file", writeForbiddenFile(t), "-diff", filepath.Join(t.TempDir(), "nope.diff")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for missing diff file, got %d", code)
	}
}

func TestRun_RecordAndFrontier(t *testing.T) {
	t.Parallel()

	ledgerPath := filepath.Join(t.TempDir(), "ledger.jsonl")

	recJSON := `{"id":"c1","git_ref":"eval/c1","skill_name":"demo","hypothesis":"init","accepted":true,"engine_scores":{"agy":{"engine":"agy","passed_count":9,"skill_loaded":true,"replay_passed":true}}}`

	var stdout, stderr bytes.Buffer
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(recJSON), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "record failed: code=%d stderr=%q", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"frontier", "-ledger", ledgerPath, "-engines", "agy,claude"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		require.FailNowf(t, "test failed", "frontier failed: code=%d stderr=%q", code, stderr.String())
	}
	var res rrsi.ParetoResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		require.FailNowf(t, "test failed", "unmarshal frontier: %v", err)
	}
	if len(res.FrontierIDs) != 1 || res.FrontierIDs[0] != "c1" {
		require.FailNowf(t, "test failed", "unexpected frontier: %+v", res)
	}

	// Invalid JSON to record.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader("{bad"), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for invalid json, got %d", code)
	}

	// Unknown field in record JSON is rejected strictly.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(`{"id":"c2","git_ref":"eval/c2","skill_name":"demo","acepted":true}`), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for unknown field, got %d", code)
	}

	// Trailing data after record JSON is rejected.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(recJSON+` {"extra":1}`), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for trailing json data, got %d", code)
	}

	// Invalid candidate to record (missing id).
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath}, strings.NewReader(`{"git_ref":"eval/c2","skill_name":"demo"}`), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for invalid candidate, got %d", code)
	}

	// Missing record file.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"record", "-ledger", ledgerPath, "-record", filepath.Join(t.TempDir(), "missing.json")}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for missing record file, got %d", code)
	}

	// Malformed ledger for frontier.
	badLedger := filepath.Join(t.TempDir(), "bad.jsonl")
	if err := os.WriteFile(badLedger, []byte("{bad\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write bad ledger: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"frontier", "-ledger", badLedger}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for malformed ledger, got %d", code)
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
		require.FailNowf(t, "test failed", "expected exit 1 on markdown write error, got %d", code)
	}
	if code := run([]string{"check-diff", "-skill", "demo", "-forbidden-file", writeForbiddenFile(t)}, strings.NewReader(""), errWriter{}, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 on check-diff json write error, got %d", code)
	}
}

type stubProposer struct {
	out rrsi.ProposalOutput
}

func (s stubProposer) Propose(context.Context, rrsi.ProposalInput) (rrsi.ProposalOutput, error) {
	return s.out, nil
}

type stubCritic struct {
	verdict rrsi.CriticVerdict
	err     error
}

func (s stubCritic) Review(context.Context, rrsi.CriticInput) (rrsi.CriticVerdict, error) {
	return s.verdict, s.err
}

func TestRun_RunRound(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	candDir := filepath.Join(tmp, "cand")
	trialDir := filepath.Join(candDir, "agy-treatment")
	if err := os.MkdirAll(trialDir, 0o755); err != nil {
		require.FailNowf(t, "test failed", "mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
		[]byte(`{"engine":"agy","mode":"treatment","duration_ms":100,"skill_loaded":true}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write trial-result: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trialDir, "grade.json"),
		[]byte(`{"passed_count":3,"failed_count":0,"scenarios":[{"id":"D1","passed":true}]}`), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write grade: %v", err)
	}

	var (
		postedReq   rrsi.RunRequest
		proposerBin string
		proposerArg []string
		criticCfg   rrsi.CriticConfig
		criticCalls int
	)
	srv := newRunRoundTestServer(t, trialDir, &postedReq)

	ledgerPath := filepath.Join(tmp, "ledger.jsonl")
	var stdout, stderr bytes.Buffer
	code := runRoundWith([]string{
		"-evaluator-url", srv.URL, "-forbidden-file", writeForbiddenFile(t),
		"-artifacts-dir", candDir,
		"-ledger", ledgerPath,
		"-domain", "evals/specs/demo.md",
		"-skill", "demo",
		"-engines", "agy",
		"-proposer-cmd", "fake-proposer --flag",
		"-critic-engine", "agy",
		"-critic-model", "gemini-2.5-pro",
		"-stall-window", "3",
		"-timeout", "600",
	}, &stdout, &stderr, func(cmd string, args ...string) rrsi.Proposer {
		proposerBin = cmd
		proposerArg = args
		return stubProposer{out: rrsi.ProposalOutput{
			CandidateID: "c1",
			Hypothesis:  "improve clarity",
			GitRef:      "eval/c1",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Be clear.\n",
			SkillBytes:  1024,
		}}
	}, func(cfg rrsi.CriticConfig) rrsi.Critic {
		criticCalls++
		criticCfg = cfg
		return stubCritic{verdict: rrsi.CriticVerdict{Approved: true, Reason: "looks good"}}
	})
	if code != 0 {
		require.FailNowf(t, "test failed", "runRoundWith failed: code=%d stderr=%q", code, stderr.String())
	}
	assertRunRoundWiring(t, proposerBin, proposerArg, postedReq)
	if criticCalls != 1 || criticCfg.Engine != "agy" || criticCfg.Model != "gemini-2.5-pro" {
		require.FailNowf(t, "test failed", "unexpected critic wiring: calls=%d cfg=%+v", criticCalls, criticCfg)
	}

	var res rrsi.RoundResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		require.FailNowf(t, "test failed", "unmarshal RoundResult: %v", err)
	}
	if !res.Candidate.Accepted || res.Candidate.ID != "c1" || res.Candidate.SkillBytes != 1024 {
		require.FailNowf(t, "test failed", "unexpected RoundResult: %+v", res)
	}
	if res.CriticVerdict == nil || !res.CriticVerdict.Approved {
		require.FailNowf(t, "test failed", "expected approved CriticVerdict, got %+v", res.CriticVerdict)
	}

	// Empty -critic-engine disables the critic factory.
	stdout.Reset()
	stderr.Reset()
	disabledCalls := 0
	code = runRoundWith([]string{
		"-evaluator-url", srv.URL, "-forbidden-file", writeForbiddenFile(t),
		"-artifacts-dir", candDir,
		"-ledger", filepath.Join(tmp, "ledger-nocritic.jsonl"),
		"-domain", "evals/specs/demo.md",
		"-skill", "demo",
		"-engines", "agy",
		"-proposer-cmd", "fake-proposer",
		"-critic-engine", "",
	}, &stdout, &stderr, func(cmd string, args ...string) rrsi.Proposer {
		return stubProposer{out: rrsi.ProposalOutput{
			CandidateID: "c2",
			Hypothesis:  "improve clarity",
			GitRef:      "eval/c2",
			Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Be clear.\n",
		}}
	}, func(cfg rrsi.CriticConfig) rrsi.Critic {
		disabledCalls++
		return stubCritic{verdict: rrsi.CriticVerdict{Approved: false, Reason: "should not run"}}
	})
	if code != 0 || disabledCalls != 0 {
		require.FailNowf(t, "test failed", "expected critic disabled (code=0, calls=0), got code=%d calls=%d stderr=%q", code, disabledCalls, stderr.String())
	}

	// Error path through top-level run() with nonexistent proposer binary.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{
		"run-round",
		"-evaluator-url", srv.URL, "-forbidden-file", writeForbiddenFile(t),
		"-ledger", ledgerPath,
		"-domain", "evals/specs/demo.md",
		"-skill", "demo",
		"-proposer-cmd", "/nonexistent-proposer-binary-xyz",
	}, strings.NewReader(""), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for failing proposer command, got %d", code)
	}
	if !strings.Contains(stderr.String(), "run-round failed") || !strings.Contains(stderr.String(), "run proposer command") {
		require.FailNowf(t, "test failed", "expected run-round failed and run proposer command in stderr, got %q", stderr.String())
	}
}

func TestRun_Propose(t *testing.T) {
	t.Parallel()

	var capturedCfg rrsi.ProposerConfig
	var stdout, stderr bytes.Buffer
	inJSON := `{"skill_name":"demo","spec":"evals/specs/demo.md","engines":["claude"]}`

	forbFile := writeForbiddenFile(t)
	code := runProposeWith(
		[]string{"-forbidden-file", forbFile, "-engine", "agy", "-model", "gemini-2.5-pro", "-repo-url", "https://example.com/repo.git", "-base-ref", "develop", "-max-added-lines", "50", "-forbidden", "tokA,tokB"},
		strings.NewReader(inJSON),
		&stdout,
		&stderr,
		func(cfg rrsi.ProposerConfig) rrsi.Proposer {
			capturedCfg = cfg
			return stubProposer{out: rrsi.ProposalOutput{
				CandidateID: "cand-1",
				Hypothesis:  "improve clarity",
				GitRef:      "eval/cand-1",
				Diff:        "--- a/.agents/skills/discord/demo/SKILL.md\n+++ b/.agents/skills/discord/demo/SKILL.md\n+Clear.\n",
			}}
		},
	)
	if code != 0 {
		require.FailNowf(t, "test failed", "runProposeWith failed: code=%d stderr=%q", code, stderr.String())
	}
	if capturedCfg.Engine != "agy" || capturedCfg.Model != "gemini-2.5-pro" || capturedCfg.RepoURL != "https://example.com/repo.git" ||
		capturedCfg.BaseRef != "develop" || capturedCfg.MaxAddedLines != 50 {
		require.FailNowf(t, "test failed", "unexpected ProposerConfig: %+v", capturedCfg)
	}
	require.Equal(t, []string{"pulse-chaos", "forge-chaos", "ForgeBuild", "BUILD_EVENTS", "tokA", "tokB"}, capturedCfg.ForbiddenTokens)

	var out rrsi.ProposalOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		require.FailNowf(t, "test failed", "unmarshal ProposalOutput: %v", err)
	}
	if out.CandidateID != "cand-1" || out.GitRef != "eval/cand-1" {
		require.FailNowf(t, "test failed", "unexpected ProposalOutput: %+v", out)
	}

	// Missing denylist source fails closed with exit 2.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"propose"}, strings.NewReader(inJSON), &stdout, &stderr); code != 2 {
		require.FailNowf(t, "test failed", "expected exit 2 when denylist missing, got %d", code)
	}

	// Invalid JSON on stdin.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"propose", "-forbidden-file", forbFile}, strings.NewReader("{bad"), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for invalid json, got %d", code)
	}

	// Top-level run() error path with invalid skill name.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"propose", "-forbidden-file", forbFile}, strings.NewReader(`{"skill_name":"../bad"}`), &stdout, &stderr); code != 1 {
		require.FailNowf(t, "test failed", "expected exit 1 for invalid skill name, got %d", code)
	}
	if !strings.Contains(stderr.String(), "propose failed") {
		require.FailNowf(t, "test failed", "expected propose failed in stderr, got %q", stderr.String())
	}
}

func assertRunRoundWiring(t *testing.T, proposerBin string, proposerArg []string, postedReq rrsi.RunRequest) {
	t.Helper()
	if proposerBin != "fake-proposer" || len(proposerArg) != 1 || proposerArg[0] != "--flag" {
		require.FailNowf(t, "test failed", "unexpected proposer cmd=%q args=%v", proposerBin, proposerArg)
	}
	if postedReq.Engine != "agy" || postedReq.Domain != "evals/specs/demo.md" ||
		postedReq.GitRef != "eval/c1" || postedReq.TimeoutSec != 600 {
		require.FailNowf(t, "test failed", "unexpected posted RunRequest: %+v", postedReq)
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
			_ = json.NewEncoder(w).Encode(rrsi.RunStatus{ID: "r1", Phase: "Succeeded", ArtifactsDir: trialDir})
		case r.Method == http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(rrsi.RunStatus{ID: "r1", Phase: "Succeeded", ArtifactsDir: trialDir})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeForbiddenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "forbidden.txt")
	if err := os.WriteFile(p, []byte("pulse-chaos\nforge-chaos\nForgeBuild\nBUILD_EVENTS\n"), 0o644); err != nil {
		require.FailNowf(t, "test failed", "write forbidden file: %v", err)
	}
	return p
}

func newRunMatrixTestServer(t *testing.T, posted map[string]rrsi.RunRequest, deletedIDs *[]string, failRequest *bool, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if *failRequest {
			http.Error(w, "evaluator boom", http.StatusInternalServerError)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req rrsi.RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			posted[req.Engine] = req
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(rrsi.RunStatus{
				ID:           req.ID,
				Phase:        "Succeeded",
				ArtifactsDir: "/artifacts/" + req.ID,
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			id := strings.TrimPrefix(r.URL.Path, "/runs/")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(rrsi.RunStatus{
				ID:           id,
				Phase:        "Succeeded",
				ArtifactsDir: "/artifacts/" + id,
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/runs/"):
			*deletedIDs = append(*deletedIDs, strings.TrimPrefix(r.URL.Path, "/runs/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRun_RunMatrix(t *testing.T) {
	t.Parallel()

	t.Run("two_engine_matrix_with_cleanup", func(t *testing.T) {
		t.Parallel()

		var (
			mu          sync.Mutex
			posted      = make(map[string]rrsi.RunRequest)
			deletedIDs  []string
			failRequest bool
		)
		srv := newRunMatrixTestServer(t, posted, &deletedIDs, &failRequest, &mu)

		var stdout, stderr bytes.Buffer
		code := run([]string{
			"run-matrix",
			"-evaluator-url", srv.URL,
			"-domain", "demo/pulse",
			"-run-prefix", "bench",
			"-engines", "agy,claude",
			"-mode", "control",
			"-model", "sonnet-4",
			"-git-ref", "feat/test",
			"-domains-ref", "main",
			"-runner-image", "ghcr.io/example/runner:v1",
			"-timeout", "900",
			"-max-concurrency", "2",
			"-cleanup=true",
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, 0, code, "stderr=%q", stderr.String())

		var out runMatrixOutput
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &out))
		require.Nil(t, out.Summary)
		require.Len(t, out.Matrix.Statuses, 2)
		require.Equal(t, "Succeeded", out.Matrix.Statuses["agy"].Phase)
		require.Equal(t, "Succeeded", out.Matrix.Statuses["claude"].Phase)
		require.Len(t, out.Matrix.ArtifactDirs, 2)

		mu.Lock()
		require.Len(t, posted, 2)
		require.Equal(t, "control", posted["agy"].Mode)
		require.Equal(t, "sonnet-4", posted["agy"].Model)
		require.Equal(t, "feat/test", posted["agy"].GitRef)
		require.Equal(t, "main", posted["agy"].DomainsRef)
		require.Equal(t, "ghcr.io/example/runner:v1", posted["agy"].RunnerImage)
		require.Equal(t, 900, posted["agy"].TimeoutSec)
		require.Len(t, deletedIDs, 2)
		failRequest = true
		mu.Unlock()

		// Evaluator error propagates as exit code 1.
		stdout.Reset()
		stderr.Reset()
		errCode := run([]string{
			"run-matrix",
			"-evaluator-url", srv.URL,
			"-domain", "demo/pulse",
			"-engines", "agy",
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, 1, errCode)
		require.Contains(t, stderr.String(), "run-matrix failed")
	})

	t.Run("artifacts_dir_summary_attachment", func(t *testing.T) {
		t.Parallel()

		rootDir := t.TempDir()
		trialDir := filepath.Join(rootDir, "my-suite-agy", "agy-treatment")
		require.NoError(t, os.MkdirAll(trialDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(trialDir, "trial-result.json"),
			[]byte(`{"engine":"agy","mode":"treatment","duration_ms":250,"skill_loaded":true}`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(trialDir, "grade.json"),
			[]byte(`{"passed_count":2,"failed_count":0,"scenarios":[{"id":"S1","passed":true},{"id":"S2","passed":true}]}`), 0o644))

		// Unrelated sibling runs sharing the prefix must be ignored (no duplicate arm or extra engine).
		staleAgyDir := filepath.Join(rootDir, "my-suite-old-agy", "agy-treatment")
		require.NoError(t, os.MkdirAll(staleAgyDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(staleAgyDir, "trial-result.json"),
			[]byte(`{"engine":"agy","mode":"treatment","duration_ms":999,"skill_loaded":false}`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(staleAgyDir, "grade.json"),
			[]byte(`{"passed_count":0,"failed_count":2,"scenarios":[{"id":"S1","passed":false}]}`), 0o644))

		staleClaudeDir := filepath.Join(rootDir, "my-suite-old-claude", "claude-treatment")
		require.NoError(t, os.MkdirAll(staleClaudeDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(staleClaudeDir, "trial-result.json"),
			[]byte(`{"engine":"claude","mode":"treatment","duration_ms":500,"skill_loaded":true}`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(staleClaudeDir, "grade.json"),
			[]byte(`{"passed_count":1,"failed_count":0,"scenarios":[{"id":"S1","passed":true}]}`), 0o644))

		var (
			mu          sync.Mutex
			posted      = make(map[string]rrsi.RunRequest)
			deletedIDs  []string
			failRequest bool
		)
		srv := newRunMatrixTestServer(t, posted, &deletedIDs, &failRequest, &mu)

		var stdout, stderr bytes.Buffer
		code := run([]string{
			"run-matrix",
			"-evaluator-url", srv.URL,
			"-domain", "demo/pulse",
			"-run-prefix", "My_Suite",
			"-engines", "agy,claude",
			"-artifacts-dir", rootDir,
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, 0, code, "stderr=%q", stderr.String())

		var out runMatrixOutput
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &out))
		require.NotNil(t, out.Summary)
		require.Len(t, out.Matrix.Statuses, 2)
		require.Len(t, out.Summary.Trials, 1)
		require.Equal(t, "agy", out.Summary.Trials[0].Engine)
		require.Equal(t, 2, out.Summary.Trials[0].Score.PassedCount)

		// Missing artifacts dir fails with exit code 1 while preserving MatrixResult on stdout.
		stdout.Reset()
		stderr.Reset()
		errCode := run([]string{
			"run-matrix",
			"-evaluator-url", srv.URL,
			"-domain", "demo/pulse",
			"-run-prefix", "My_Suite",
			"-engines", "agy",
			"-artifacts-dir", filepath.Join(rootDir, "does-not-exist"),
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, 1, errCode)
		require.Contains(t, stderr.String(), "run-matrix summarize failed")
		var errOut runMatrixOutput
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &errOut))
		require.Nil(t, errOut.Summary)
		require.Equal(t, "Succeeded", errOut.Matrix.Statuses["agy"].Phase)
	})
}
