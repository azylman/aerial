package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

func TestFormatChunkPromptWithShareRoot(t *testing.T) {
	t.Parallel()
	b := model.VanadisBuild{
		ID:            "b-1",
		Title:         "Build Title",
		Objective:     "Build Objective",
		SharedContext: "Shared Context",
		Tier:          2,
	}
	chunks := []model.VanadisChunk{
		{
			ID:           "c-1",
			Title:        "Chunk 1",
			Mode:         "pr",
			Repo:         "aerial",
			Instructions: "Do chunk 1",
			TargetFiles:  []string{"services/vanadis-restate/main.go"},
		},
		{
			ID:           "c-2",
			Title:        "Action Chunk 2",
			Mode:         "action",
			Instructions: "Verify deployment",
		},
	}

	tests := []struct {
		name      string
		chunks    []model.VanadisChunk
		activeIdx int
		wantErr   bool
		wantPart  string
	}{
		{name: "empty chunks error", chunks: nil, activeIdx: 0, wantErr: true},
		{name: "negative index error", chunks: chunks, activeIdx: -1, wantErr: true},
		{name: "out of range index error", chunks: chunks, activeIdx: 5, wantErr: true},
		{name: "first chunk prompt", chunks: chunks, activeIdx: 0, wantPart: "=== Active Chunk (Chunk 1 of 2) ==="},
		{name: "action chunk prompt", chunks: chunks, activeIdx: 1, wantPart: "=== Active Chunk (Chunk 2 of 2) ==="},
		{name: "action chunk states verdict contract", chunks: chunks, activeIdx: 1, wantPart: `This chunk completes ONLY when you call complete_chunk(chunk_id="c-2", dispatch_id="vanadis-c-2-turn-0", summary="<PASS evidence>")`},
		{name: "action chunk states resume cap", chunks: chunks, activeIdx: 1, wantPart: "Vanadis resumes it automatically (up to 12 times) and then fails it as RESUMABLE."},
		{name: "action chunk states turn budget", chunks: chunks, activeIdx: 1, wantPart: "Turns stop at about 1h. Wait at most 45 min per turn"},
		{name: "action chunk states repair pr step", chunks: chunks, activeIdx: 1, wantPart: "is a step, not the verdict: after it deploys, re-verify live and then call complete_chunk."},
		{name: "action chunk states resumable failure", chunks: chunks, activeIdx: 1, wantPart: `call fail_chunk(chunk_id="c-2", dispatch_id="vanadis-c-2-turn-0", reason="RESUMABLE: <blocker>")`},
		{name: "action chunk contract finishes with verdict", chunks: chunks, activeIdx: 1, wantPart: "3. Finish only with complete_chunk(chunk_id=\"c-2\", dispatch_id=\"vanadis-c-2-turn-0\", summary=\"<PASS evidence>\").\n"},
		{name: "pr chunk contract submits pr", chunks: chunks, activeIdx: 0, wantPart: "3. Submit via `/share/aerial/scripts/aerial-pr.sh submit \"$SCRATCH_DIR\" \"<commit_msg>\" --vanadis-chunk c-1`.\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := FormatChunkPromptWithShareRoot(b, tc.chunks, tc.activeIdx, "/tmp")
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, tc.wantPart)
		})
	}
}

func TestIsBoundedIdent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		line  string
		start int
		end   int
		want  bool
	}{
		{name: "middle bounded", line: " foo ", start: 1, end: 4, want: true},
		{name: "prefixed", line: "afoo ", start: 1, end: 5, want: false},
		{name: "suffixed", line: " fooa", start: 1, end: 4, want: false},
		{name: "start of line", line: "foo ", start: 0, end: 3, want: true},
		{name: "end of line", line: " foo", start: 1, end: 4, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := isBoundedIdent(tc.line, tc.start, tc.end)
			assert.Equal(t, tc.want, got, "isBoundedIdent(%q, %d, %d)", tc.line, tc.start, tc.end)
		})
	}
}

func TestContainsIdent(t *testing.T) {
	t.Parallel()
	assert.False(t, containsIdent("any", ""), "expected false for empty ident")
	assert.True(t, containsIdent("xfoo foo", "foo"), "expected true when second occurrence matches")
}

func TestRepoCheckoutDir_Cases(t *testing.T) {
	t.Parallel()
	tests := []struct {
		repo     string
		wantPath string
		wantOK   bool
	}{
		{repo: "", wantOK: false},
		{repo: ".", wantOK: false},
		{repo: "..", wantOK: false},
		{repo: "aerial", wantPath: "/share/aerial", wantOK: true},
		{repo: "acme/aerial", wantPath: "/share/aerial", wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.repo, func(t *testing.T) {
			t.Parallel()
			path, ok := repoCheckoutDir("/share", tc.repo)
			require.Equal(t, tc.wantOK, ok, "repoCheckoutDir(%q) ok", tc.repo)
			if ok {
				assert.Equal(t, tc.wantPath, path, "repoCheckoutDir(%q) path", tc.repo)
			}
		})
	}
}

func TestStripLineComment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		line string
		want string
	}{
		{line: "func Foo() { // comment", want: "func Foo() { "},
		{line: "func Foo() {}", want: "func Foo() {}"},
	}
	for _, tc := range tests {
		t.Run(tc.line, func(t *testing.T) {
			t.Parallel()
			got := stripLineComment(tc.line)
			assert.Equal(t, tc.want, got, "stripLineComment(%q)", tc.line)
		})
	}
}

func TestFindSymbolSpan_Cases(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		content   string
		symbol    string
		wantStart int
		wantEnd   int
		wantFound bool
	}{
		{name: "empty symbol", content: "func Foo() {}", symbol: "", wantFound: false},
		{name: "empty content", content: "", symbol: "Foo", wantFound: false},
		{name: "not found", content: "func Foo() {}", symbol: "Bar", wantFound: false},
		{name: "decl prefix with closing brace", content: "func Foo() {\n\treturn\n}", symbol: "Foo", wantStart: 1, wantEnd: 3, wantFound: true},
		{name: "decl prefix without closing brace", content: "type Foo struct {\n\tX int", symbol: "Foo", wantStart: 1, wantEnd: 1, wantFound: true},
		{name: "fallback non-decl line", content: "\n\tFoo := 123", symbol: "Foo", wantStart: 2, wantEnd: 2, wantFound: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start, end, found := FindSymbolSpan(tc.content, tc.symbol)
			assert.Equal(t, tc.wantFound, found, "FindSymbolSpan(%q, %q) found", tc.content, tc.symbol)
			assert.Equal(t, tc.wantStart, start, "FindSymbolSpan(%q, %q) start", tc.content, tc.symbol)
			assert.Equal(t, tc.wantEnd, end, "FindSymbolSpan(%q, %q) end", tc.content, tc.symbol)
		})
	}
}

func TestResolveSymbolSpans(t *testing.T) {
	t.Parallel()
	shareRoot := t.TempDir()
	repoDir := filepath.Join(shareRoot, "aerial")
	require.NoError(t, os.MkdirAll(repoDir, 0o755))
	for name, content := range map[string]string{
		"test.go":    "package main\n\nfunc MyTargetFunc() {\n}\n",
		"awesome.go": "package test\n\nfunc DoAwesomeThing() {\n\tprintln(\"awesome\")\n}\n\ntype AwesomeStruct struct {\n\tField int\n}\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, name), []byte(content), 0o644))
	}

	tests := []struct {
		name         string
		repo         string
		files        []string
		symbols      []string
		want         []string
		wantResolved bool
	}{
		{name: "invalid repo path", repo: ".", files: []string{"test.go"}, symbols: []string{"MyTargetFunc"}},
		{name: "nonexistent file", repo: "aerial", files: []string{"nonexistent.go"}, symbols: []string{"MyTargetFunc"}},
		{name: "file exists symbol missing", repo: "aerial", files: []string{"test.go"}, symbols: []string{"MissingSymbol"}},
		{
			name: "success resolving symbol", repo: "aerial", files: []string{"./test.go"}, symbols: []string{"MyTargetFunc"},
			want: []string{"- test.go: MyTargetFunc (L3-L4)"}, wantResolved: true,
		},
		{
			name: "multiple symbols in one file", repo: "aerial", files: []string{"awesome.go"}, symbols: []string{"DoAwesomeThing", "AwesomeStruct"},
			want: []string{"- awesome.go: DoAwesomeThing (L3-L5), AwesomeStruct (L7-L9)"}, wantResolved: true,
		},
		{
			name: "partial resolution keeps found spans", repo: "aerial", files: []string{"test.go", "awesome.go"}, symbols: []string{"MyTargetFunc"},
			want: []string{"- test.go: MyTargetFunc (L3-L4)"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spans, ok := ResolveSymbolSpans(shareRoot, tc.repo, tc.files, tc.symbols)
			assert.Equal(t, tc.wantResolved, ok)
			assert.Equal(t, tc.want, spans)
		})
	}
}

func TestNormalizeSymbolName(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "FooBar", normalizeSymbolName("pkg.FooBar()"))
	assert.Equal(t, "MyFunc", normalizeSymbolName("  MyFunc  "))
}

func TestFormatCIFailurePrompt(t *testing.T) {
	t.Parallel()
	const failChunk = `call fail_chunk(chunk_id=chunk-a, dispatch_id=vanadis-chunk-a-cifail-abcdef1-1, reason="BLOCKED: <reason and the decision needed>") and then end the turn`
	tests := []struct {
		name         string
		ev           prwire.PRLifecycleEvent
		details      string
		wantContains []string
		wantMissing  []string
	}{
		{
			name:    "ci check uses fail_chunk and loopback fallback",
			ev:      prwire.PRLifecycleEvent{Repo: "acme/aerial", PRNumber: 123, CheckName: "test-unit", Branch: "feat/test", HeadSHA: "abcdef1"},
			details: "extracted failure details",
			wantContains: []string{
				"PR #123", "extracted failure details", "[VANADIS CI REMEDIATION — MANDATORY]",
				"must end in exactly one machine-visible outcome: (1) a fix pushed", failChunk,
				"git fetch origin main && git merge origin/main",
				"pauses the chunk for human review automatically", "smallest boundary-crossing fix",
				"http://egress-proxy.default.svc.cluster.local:4029/internal/github-api/repos/<owner>/<repo>/actions/runs/<run_id>/jobs",
			},
			wantMissing: []string{"critically evaluate each RoboRev finding", "REMEDIATION BLOCKED"},
		},
		{
			name: "roborev check uses fail_chunk without loopback fallback",
			ev: prwire.PRLifecycleEvent{
				Repo: "aerial", PRNumber: 101, CheckName: "roborev", HeadSHA: "abcdef1", Branch: "feat/test",
				CheckURL: "https://github.com/acme/aerial/actions/runs/123/job/456789",
			},
			details: "details",
			wantContains: []string{
				"critically evaluate each RoboRev finding", "[VANADIS CI REMEDIATION — MANDATORY]",
				"(2) a technical rebuttal recorded via", "(3) when genuinely blocked, " + failChunk,
				"git fetch origin main && git merge origin/main",
				"pauses the chunk for human review automatically",
			},
			wantMissing: []string{"REMEDIATION BLOCKED", "egress-proxy.default.svc.cluster.local:4029"},
		},
		{
			name: "coalesced roborev and deterministic failure instructs combined remediation",
			ev: prwire.PRLifecycleEvent{
				Repo: "aerial", PRNumber: 101, CheckName: "lint, roborev", HeadSHA: "abcdef1", Branch: "feat/test",
				CheckURL: "https://github.com/acme/aerial/actions/runs/123/job/456789",
			},
			details: "details",
			wantContains: []string{
				"Both deterministic CI jobs and RoboRev code review failed",
				"critically evaluate each RoboRev finding",
				"git fetch origin main && git merge origin/main",
				"override-roborev",
				failChunk,
				"[VANADIS CI REMEDIATION — MANDATORY]",
			},
			wantMissing: []string{"REMEDIATION BLOCKED"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatCIFailurePrompt(tc.ev, tc.details, "chunk-a", "vanadis-chunk-a-cifail-abcdef1-1")
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			for _, missing := range tc.wantMissing {
				assert.NotContains(t, got, missing)
			}
		})
	}
}

func TestFormatAdditionalCIFailurePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		ev           prwire.PRLifecycleEvent
		details      string
		wantContains []string
		wantMissing  []string
	}{
		{
			name: "deterministic additional failure steers active remediation",
			ev: prwire.PRLifecycleEvent{
				Repo: "aerial", PRNumber: 101, CheckName: "Verify & Build", HeadSHA: "abcdef1", Branch: "feat/test",
				CheckURL: "https://github.com/acme/aerial/actions/runs/123/job/456789",
			},
			details: "test failed",
			wantContains: []string{
				"[VANADIS CI REMEDIATION — ADDITIONAL FAILURE]",
				`Additional CI check "Verify & Build" failed for PR #101`,
				"chunk: chunk-a, steer dispatch: vanadis-chunk-a-steer-cifail-1234567890ab",
				"Address this additional failure alongside the earlier failure",
				"git fetch origin main && git merge origin/main",
				"test failed",
			},
			wantMissing: []string{"override-roborev"},
		},
		{
			name: "roborev additional failure includes override-roborev option",
			ev: prwire.PRLifecycleEvent{
				Repo: "aerial", PRNumber: 101, CheckName: "RoboRev Code Review", HeadSHA: "abcdef1", Branch: "feat/test",
			},
			details: "roborev finding",
			wantContains: []string{
				"[VANADIS CI REMEDIATION — ADDITIONAL FAILURE]",
				`Additional CI check "RoboRev Code Review" failed for PR #101`,
				"Critically evaluate each RoboRev finding",
				"git fetch origin main && git merge origin/main",
				"/share/aerial/scripts/aerial-pr.sh --repo aerial override-roborev 101 '<technical_rebuttal>'",
			},
		},
		{
			name: "coalesced deterministic and roborev additional failure",
			ev: prwire.PRLifecycleEvent{
				Repo: "aerial", PRNumber: 101, CheckName: "lint, roborev", HeadSHA: "abcdef1", Branch: "feat/test",
			},
			details: "mixed findings",
			wantContains: []string{
				"[VANADIS CI REMEDIATION — ADDITIONAL FAILURE]",
				"additional deterministic CI and RoboRev checks also failed",
				"git fetch origin main && git merge origin/main",
				"override-roborev 101",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatAdditionalCIFailurePrompt(tc.ev, tc.details, "chunk-a", "vanadis-chunk-a-steer-cifail-1234567890ab")
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			for _, missing := range tc.wantMissing {
				assert.NotContains(t, got, missing)
			}
		})
	}
}

func TestFormatInlineCapRemediationPromptParts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		ev          prwire.PRLifecycleEvent
		details     string
		chunkID     string
		failCount   int
		maxAttempts int
		wantSummary string
		wantContext []string
		wantMissing []string
	}{
		{
			name:        "ci check cap reached instructs source thread remediation",
			ev:          prwire.PRLifecycleEvent{Repo: "acme/aerial", PRNumber: 123, CheckName: "test-unit", Branch: "feat/test", HeadSHA: "abcdef1", CheckURL: "https://ci.example.com/build/1"},
			details:     "extracted failure details",
			chunkID:     "chunk-a",
			failCount:   5,
			maxAttempts: 5,
			wantSummary: `CI check "test-unit" failed 5 times for PR #123 on acme/aerial (chunk: chunk-a, head commit: abcdef1; worker remediation cap 5/5 reached).`,
			wantContext: []string{
				"Branch: feat/test",
				"Check URL: https://ci.example.com/build/1",
				"extracted failure details",
				"[VANADIS INLINE THREAD CI REMEDIATION — MANDATORY]",
				"source-thread agent running in-line on the thread's high-effort model with full thread context",
				"/share/aerial/scripts/aerial-pr.sh init aerial --branch feat/test",
				"git fetch origin main && git merge origin/main",
				`/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>"`,
				"recovers the paused chunk to pr_opened and resumes the build",
			},
			wantMissing: []string{"critically evaluate each RoboRev finding", "override-roborev"},
		},
		{
			name:        "roborev check cap reached includes rebuttal directive",
			ev:          prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, CheckName: "roborev", HeadSHA: "abcdef1"},
			details:     "roborev finding",
			chunkID:     "chunk-b",
			failCount:   5,
			maxAttempts: 5,
			wantSummary: `CI check "roborev" failed 5 times for PR #101 on aerial (chunk: chunk-b, head commit: abcdef1; worker remediation cap 5/5 reached).`,
			wantContext: []string{
				"[VANADIS INLINE THREAD CI REMEDIATION — MANDATORY]",
				"critically evaluating each RoboRev finding against codebase reality and full thread context",
				"git fetch origin main && git merge origin/main",
				"/share/aerial/scripts/aerial-pr.sh --repo aerial override-roborev 101 '<technical_rebuttal>'",
				"recovers the paused chunk to pr_opened and resumes the build",
			},
			wantMissing: []string{"Branch:", "Check URL:"},
		},
		{
			name:        "coalesced roborev and deterministic cap reached instructs combined remediation",
			ev:          prwire.PRLifecycleEvent{Repo: "aerial", PRNumber: 101, CheckName: "lint, roborev", HeadSHA: "abcdef1"},
			details:     "coalesced finding",
			chunkID:     "chunk-c",
			failCount:   5,
			maxAttempts: 5,
			wantSummary: `CI check "lint, roborev" failed 5 times for PR #101 on aerial (chunk: chunk-c, head commit: abcdef1; worker remediation cap 5/5 reached).`,
			wantContext: []string{
				"[VANADIS INLINE THREAD CI REMEDIATION — MANDATORY]",
				"fixing all deterministic CI failures and critically evaluating each RoboRev finding",
				"git fetch origin main && git merge origin/main",
				"/share/aerial/scripts/aerial-pr.sh --repo aerial override-roborev 101 '<technical_rebuttal>'",
				"recovers the paused chunk to pr_opened and resumes the build",
			},
			wantMissing: []string{"Branch:", "Check URL:"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			summary, promptCtx := FormatInlineCapRemediationPromptParts(tc.ev, tc.details, tc.chunkID, tc.failCount, tc.maxAttempts)
			assert.Equal(t, tc.wantSummary, summary)
			for _, want := range tc.wantContext {
				assert.Contains(t, promptCtx, want)
			}
			for _, missing := range tc.wantMissing {
				assert.NotContains(t, promptCtx, missing)
			}
		})
	}
}

func TestHasCoalescedRoboRevCheck(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		checkName string
		want      bool
	}{
		{name: "single roborev check is false", checkName: "roborev", want: false},
		{name: "single roborev code review is false", checkName: "RoboRev Code Review", want: false},
		{name: "coalesced lint and roborev is true", checkName: "lint, roborev", want: true},
		{name: "coalesced roborev and lint is true", checkName: "roborev, lint", want: true},
		{name: "coalesced multiple deterministic is false", checkName: "lint, test", want: false},
		{name: "empty check name is false", checkName: "", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, hasCoalescedRoboRevCheck(tc.checkName))
		})
	}
}

func TestFormatConflictPrompt(t *testing.T) {
	t.Parallel()
	const tail = ", merge origin/main to resolve conflicts, verify locally, and push to update the PR via " +
		`'/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>"' ` +
		"(PR_DESCRIPTION.md is not required when updating an existing PR; never run bare 'git push'). " +
		"If the PR is superseded or the conflict cannot be resolved, call fail_chunk with the reason instead of ending the turn silently."
	tests := []struct {
		name string
		ev   prwire.PRLifecycleEvent
		want string
	}{
		{
			name: "qualified repo and branch",
			ev:   prwire.PRLifecycleEvent{Repo: "acme/aerial", PRNumber: 123, Branch: "refs/heads/feat/test", HeadSHA: "abcdef1"},
			want: "Merge conflict detected on PR #123 on acme/aerial (branch: feat/test, head: abcdef1). " +
				"Please check out the branch via '/share/aerial/scripts/aerial-pr.sh init aerial --branch feat/test'" + tail,
		},
		{
			name: "missing repo and branch fall back to placeholders",
			ev:   prwire.PRLifecycleEvent{PRNumber: 101, HeadSHA: "abcdef1"},
			want: "Merge conflict detected on PR #101 on  (branch: <branch>, head: abcdef1). " +
				"Please check out the branch via '/share/aerial/scripts/aerial-pr.sh init aerial --branch <branch>'" + tail,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatConflictPrompt(tc.ev))
		})
	}
}

func TestFormatDeployFailureBanner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		event      prwire.PRLifecycleEvent
		wantBanner string
	}{
		{
			name:       "sync failed without details",
			event:      prwire.PRLifecycleEvent{Event: "sync_failed"},
			wantBanner: "Git sync failed",
		},
		{
			name:       "deploy failed with job name",
			event:      prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "eri"},
			wantBanner: "Deployment failed for eri",
		},
		{
			name:       "deploy failed with job name and details",
			event:      prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "eri", Details: "crash loop"},
			wantBanner: "Deployment failed for eri: crash loop",
		},
		{
			name:       "deploy failed without job name",
			event:      prwire.PRLifecycleEvent{Event: "deploy_failed"},
			wantBanner: "Deployment failed",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatDeployFailureBanner(tc.event)
			assert.Equal(t, tc.wantBanner, got)
		})
	}
}

func TestFormatDeployFailurePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		event        prwire.PRLifecycleEvent
		wantContains []string
	}{
		{
			name:         "sync failed on pr",
			event:        prwire.PRLifecycleEvent{Event: "sync_failed", Repo: "aerial", PRNumber: 101, MergeSHA: "msha1", Branch: "feat/foo", Details: "failed to sync"},
			wantContains: []string{"Git sync failed for PR #101 on aerial (commit: msha1)", "Error details:\n```\nfailed to sync\n```", "Branch: feat/foo", "Please investigate and fix the git sync failure."},
		},
		{
			name:         "deploy failed with job on pr",
			event:        prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse", Repo: "aerial", PRNumber: 202, MergeSHA: "msha2", Details: "pod failed"},
			wantContains: []string{"Deployment failed for job synapse on aerial (PR #202, commit: msha2)", "Error details:\n```\npod failed\n```", "Please investigate and fix the deployment failure."},
		},
		{
			name:         "deploy failed without job on pr",
			event:        prwire.PRLifecycleEvent{Event: "deploy_failed", Repo: "aerial", PRNumber: 303, HeadSHA: "hsha3"},
			wantContains: []string{"Deployment failed for PR #303 on aerial (commit: hsha3)", "Please investigate and fix the deployment failure."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatDeployFailurePrompt(tc.event)
			for _, exp := range tc.wantContains {
				assert.Contains(t, got, exp)
			}
		})
	}
}

func TestFormatCIRemediationResumePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		chunk           model.VanadisChunk
		headSHA         string
		branch          string
		dispatchID      string
		wantContains    []string
		wantNotContains []string
	}{
		{
			name: "includes pr context failing summary and all three outcomes",
			chunk: model.VanadisChunk{
				ID:       "c1",
				Repo:     "example-owner/aerial",
				PRNumber: 42,
				Banner:   `CI check "unit-tests" failed`,
				CIChecks: map[string]string{
					"_meta":      "failed",
					"lint":       "failed",
					"unit-tests": "failed",
					"build":      "passed",
				},
			},
			headSHA:    "abcdef123456",
			branch:     "refs/heads/feat/aerial-pr-c1-123456",
			dispatchID: "vanadis-c1-cifail-abcdef123456-2-resume-1",
			wantContains: []string{
				"[VANADIS CI REMEDIATION AUTOMATIC RESUME]",
				"PR: #42 on example-owner/aerial (branch: feat/aerial-pr-c1-123456, head commit: abcdef123456)",
				"Chunk ID: c1",
				"Dispatch ID: vanadis-c1-cifail-abcdef123456-2-resume-1",
				`CI check "unit-tests" failed`,
				"Failed checks: lint, unit-tests",
				"/share/aerial/scripts/aerial-pr.sh init aerial --branch feat/aerial-pr-c1-123456",
				"git fetch origin main && git merge origin/main",
				"Run verification in the foreground and wait for it to finish (never end the turn while a background command is still running).",
				`/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>"`,
				`/share/aerial/scripts/aerial-pr.sh --repo aerial override-roborev 42 '<technical_rebuttal>'`,
				`fail_chunk(chunk_id=c1, dispatch_id=vanadis-c1-cifail-abcdef123456-2-resume-1, reason="BLOCKED: <reason and the decision needed>")`,
			},
			wantNotContains: []string{"_meta", "build"},
		},
		{
			name: "falls back to chunk head sha lookup instructions and default summary",
			chunk: model.VanadisChunk{
				ID:       " c2 ",
				PRNumber: 7,
				HeadSHA:  "deadbeef",
			},
			dispatchID: "vanadis-c2-cifail-deadbeef-1-resume-1",
			wantContains: []string{
				"PR: #7 on aerial (head commit: deadbeef)",
				"Chunk ID: c2",
				"Dispatch ID: vanadis-c2-cifail-deadbeef-1-resume-1",
				"See failing PR checks on GitHub.",
				"http://egress-proxy.default.svc.cluster.local:4029/internal/github-api/repos/<owner>/aerial/pulls/7",
				"/share/aerial/scripts/aerial-pr.sh init aerial --branch <head_ref>",
				"git fetch origin main && git merge origin/main",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatCIRemediationResumePrompt(tc.chunk, tc.headSHA, tc.branch, tc.dispatchID)
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			for _, forbid := range tc.wantNotContains {
				assert.NotContains(t, got, forbid)
			}
		})
	}
}

func TestFormatConflictRemediationResumePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		chunk        model.VanadisChunk
		headSHA      string
		branch       string
		dispatchID   string
		wantContains []string
	}{
		{
			name: "includes pr context branch and both outcomes",
			chunk: model.VanadisChunk{
				ID:       "c1",
				Repo:     "example-owner/aerial",
				PRNumber: 42,
			},
			headSHA:    "abcdef123456",
			branch:     "refs/heads/feat/aerial-pr-c1-123456",
			dispatchID: "vanadis-conflict-c1-abcdef1-resume-1",
			wantContains: []string{
				"[VANADIS CONFLICT REMEDIATION AUTOMATIC RESUME]",
				"PR: #42 on example-owner/aerial (branch: feat/aerial-pr-c1-123456, head commit: abcdef123456)",
				"Chunk ID: c1",
				"Dispatch ID: vanadis-conflict-c1-abcdef1-resume-1",
				"/share/aerial/scripts/aerial-pr.sh init aerial --branch feat/aerial-pr-c1-123456",
				`/share/aerial/scripts/aerial-pr.sh submit <scratch_dir> "<commit_msg>"`,
				"superseded/obsolete on main",
				`fail_chunk(chunk_id=c1, dispatch_id=vanadis-conflict-c1-abcdef1-resume-1, reason="BLOCKED: <reason and the decision needed>")`,
			},
		},
		{
			name: "falls back to chunk head sha and branch lookup instructions",
			chunk: model.VanadisChunk{
				ID:       " c2 ",
				PRNumber: 7,
				HeadSHA:  "deadbeef",
			},
			dispatchID: "vanadis-conflict-c2-deadbee-resume-1",
			wantContains: []string{
				"PR: #7 on aerial (head commit: deadbeef)",
				"Chunk ID: c2",
				"Dispatch ID: vanadis-conflict-c2-deadbee-resume-1",
				"http://egress-proxy.default.svc.cluster.local:4029/internal/github-api/repos/<owner>/aerial/pulls/7",
				"/share/aerial/scripts/aerial-pr.sh init aerial --branch <head_ref>",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatConflictRemediationResumePrompt(tc.chunk, tc.headSHA, tc.branch, tc.dispatchID)
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestFormatNoPRResumePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		chunk        model.VanadisChunk
		chunkPrompt  string
		wantContains []string
	}{
		{
			name:        "includes recovery steps and original prompt",
			chunk:       model.VanadisChunk{ID: "c1"},
			chunkPrompt: "ORIGINAL CHUNK PROMPT",
			wantContains: []string{
				"[VANADIS AUTOMATIC RESUME]\nYour previous turn for chunk c1 ended without opening a PR.",
				"check whether a PR already exists for this chunk's branch (branch name contains \"vanadis-c1\")",
				"--vanadis-chunk c1",
				"Call fail_chunk with a reason only if genuinely blocked.",
				"Never end the turn while a background command is still needed for the next step",
				"The original chunk instructions follow.\n\nORIGINAL CHUNK PROMPT",
			},
		},
		{
			name:         "trims chunk id",
			chunk:        model.VanadisChunk{ID: " c2 "},
			chunkPrompt:  "P",
			wantContains: []string{"for chunk c2 ended", "--vanadis-chunk c2'"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatNoPRResumePrompt(tc.chunk, tc.chunkPrompt)
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestFormatActionResumePrompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		chunk        model.VanadisChunk
		chunkPrompt  string
		k            int
		wantPrefix   string
		wantContains []string
		wantExcludes []string
	}{
		{
			name:        "first resume",
			chunk:       model.VanadisChunk{ID: "c1", StallNudges: 1},
			chunkPrompt: "ORIGINAL CHUNK PROMPT",
			k:           1,
			wantPrefix:  "[VANADIS AUTOMATIC RESUME 1/12]\nYour previous turn for action chunk c1 ended without calling complete_chunk. Dispatch ID for this turn: vanadis-c1-turn-1-resume-1 ",
			wantContains: []string{
				"Continue from your checkpoint (/tmp/vanadis-c1/checkpoint.md",
				`complete_chunk(chunk_id="c1", dispatch_id="vanadis-c1-turn-1-resume-1", summary="<PASS evidence>")`,
				"Wait at most 45 min per turn",
				"is a step, not the verdict",
				`fail_chunk(chunk_id="c1", dispatch_id="vanadis-c1-turn-1-resume-1", reason="RESUMABLE: <blocker>")`,
				"The original chunk instructions follow.\n\nORIGINAL CHUNK PROMPT",
			},
			wantExcludes: []string{"[VANADIS ACTION REPAIR DEPLOY FAILED]"},
		},
		{
			name:         "trims chunk id on last resume",
			chunk:        model.VanadisChunk{ID: " c2 "},
			chunkPrompt:  "P",
			k:            12,
			wantPrefix:   "[VANADIS AUTOMATIC RESUME 12/12]\nYour previous turn for action chunk c2 ended",
			wantContains: []string{"Dispatch ID for this turn: vanadis-c2-turn-0-resume-12 ", "--vanadis-chunk c2)"},
			wantExcludes: []string{"[VANADIS ACTION REPAIR DEPLOY FAILED]"},
		},
		{
			name: "deploy_failed includes deadline banner without duplicating rollout json",
			chunk: model.VanadisChunk{
				ID:           "c3",
				Mode:         "action",
				Status:       "deploy_failed",
				Repo:         "owner/repo",
				PRNumber:     7,
				Banner:       `Deployment failed: Readiness remains unconfirmed after the 15-minute deployment deadline. Last persisted job/Kustomization evidence (not a fresh Kubernetes observation): {"started_jobs":["synapse"]}`,
				RolloutState: &prwire.PRRolloutState{StartedJobs: []string{"synapse"}},
			},
			chunkPrompt: "P",
			k:           1,
			wantPrefix:  "[VANADIS AUTOMATIC RESUME 1/12]\nYour previous turn for action chunk c3 ended",
			wantContains: []string{
				"[VANADIS ACTION REPAIR DEPLOY FAILED]",
				"Repair owner/repo#7 is in deploy_failed:",
				"Readiness remains unconfirmed after the 15-minute deployment deadline",
				`{"started_jobs":["synapse"]}`,
				"submit a fix-forward repair PR with --vanadis-chunk c3",
			},
			wantExcludes: []string{"Last recorded rollout state:"},
		},
		{
			name: "deploy_failed includes webhook banner and rollout state",
			chunk: model.VanadisChunk{
				ID:           "c4",
				Mode:         "action",
				Status:       "deploy_failed",
				PRNumber:     9,
				Banner:       "Deployment failed for synapse: crashloop",
				RolloutState: &prwire.PRRolloutState{JobStates: map[string]string{"synapse": "failed"}},
			},
			chunkPrompt: "P",
			k:           2,
			wantPrefix:  "[VANADIS AUTOMATIC RESUME 2/12]\nYour previous turn for action chunk c4 ended",
			wantContains: []string{
				"[VANADIS ACTION REPAIR DEPLOY FAILED]",
				"Repair PR #9 is in deploy_failed:",
				"Deployment failed for synapse: crashloop",
				`Last recorded rollout state: {"job_states":{"synapse":"failed"}}`,
			},
		},
		{
			name:         "deploy_failed with empty banner uses fallback",
			chunk:        model.VanadisChunk{ID: "c5", Mode: "action", Status: "deploy_failed", PRNumber: 11},
			chunkPrompt:  "P",
			k:            1,
			wantPrefix:   "[VANADIS AUTOMATIC RESUME 1/12]\nYour previous turn for action chunk c5 ended",
			wantContains: []string{"[VANADIS ACTION REPAIR DEPLOY FAILED]", "Repair PR #11 is in deploy_failed:\nDeployment failed."},
		},
		{
			name:         "running chunk with banner omits deploy failure section",
			chunk:        model.VanadisChunk{ID: "c6", Mode: "action", Status: "running", Banner: "stale banner"},
			chunkPrompt:  "P",
			k:            1,
			wantPrefix:   "[VANADIS AUTOMATIC RESUME 1/12]\nYour previous turn for action chunk c6 ended",
			wantExcludes: []string{"[VANADIS ACTION REPAIR DEPLOY FAILED]", "stale banner"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatActionResumePrompt(tc.chunk, tc.chunkPrompt, tc.k, 12)
			assert.True(t, strings.HasPrefix(got, tc.wantPrefix), got)
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			for _, excl := range tc.wantExcludes {
				assert.NotContains(t, got, excl)
			}
		})
	}
}

func TestFormatActionRepairDeployedNotice(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		chunk        model.VanadisChunk
		wantEmpty    bool
		wantContains []string
	}{
		{
			name:  "deployed repair includes PR, checkpoint, and complete_chunk",
			chunk: model.VanadisChunk{ID: "c1", Mode: "action", Status: "running", Repo: "owner/repo", PRNumber: 7, StallNudges: 1},
			wantContains: []string{
				"[VANADIS REPAIR PR DEPLOYED]",
				"owner/repo#7",
				"/tmp/vanadis-c1/checkpoint.md",
				"do not redo the repair or open a duplicate PR",
				`complete_chunk(chunk_id="c1", dispatch_id="vanadis-c1-turn-1", summary="<PASS evidence>")`,
			},
		},
		{
			name:         "deployed repair without repo uses PR number",
			chunk:        model.VanadisChunk{ID: "c1", Mode: "action", Status: "running", PRNumber: 9, StallNudges: 2},
			wantContains: []string{"Repair PR #9", `dispatch_id="vanadis-c1-turn-2"`},
		},
		{name: "first launch returns empty", chunk: model.VanadisChunk{ID: "c1", Mode: "action", Status: "running", StallNudges: 0, PRNumber: 7}, wantEmpty: true},
		{name: "retry_action_chunk launch returns empty", chunk: model.VanadisChunk{ID: "c1", Mode: "action", Status: "pending", StallNudges: 1, PRNumber: 0}, wantEmpty: true},
		{name: "pr chunk returns empty", chunk: model.VanadisChunk{ID: "c1", Mode: "pr", Status: "running", StallNudges: 1, PRNumber: 7}, wantEmpty: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatActionRepairDeployedNotice(tc.chunk)
			if tc.wantEmpty {
				assert.Empty(t, got)
				return
			}
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
		})
	}
}

func TestFormatActionDeployFailurePrompt(t *testing.T) {
	t.Parallel()
	got := FormatActionDeployFailurePrompt(
		model.VanadisChunk{ID: "c1", Mode: "action", Status: "deploy_failed", Repo: "owner/repo", PRNumber: 7, StallNudges: 1},
		prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse", Repo: "owner/repo", PRNumber: 7, Details: "crashloop"},
	)
	assert.Contains(t, got, "[VANADIS ACTION REPAIR DEPLOY FAILED]")
	assert.Contains(t, got, "Deployment failed for job synapse")
	assert.Contains(t, got, "/tmp/vanadis-c1/checkpoint.md")
	assert.Contains(t, got, "vanadis-c1-turn-1")
	assert.Contains(t, got, "--vanadis-chunk c1")
	assert.Contains(t, got, `complete_chunk(chunk_id="c1", dispatch_id="vanadis-c1-turn-1"`)
}
