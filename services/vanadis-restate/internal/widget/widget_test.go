package widget

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

func TestFormatChunkActiveStep(t *testing.T) {
	t.Parallel()
	const flux = "https://flux.example.com"
	tests := []struct {
		name            string
		chunk           model.VanadisChunk
		fluxURL         string
		wantContains    []string
		wantNotContains []string
	}{
		{"open with passing and pending checks", model.VanadisChunk{ID: "c1", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "pending"}}, "", []string{"1/2 passed"}, nil},
		{"open with failed check shows passed and failed counts", model.VanadisChunk{ID: "c1-fail", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "failed"}}, "", []string{"Waiting on CI (1/2 passed · 1 failed)"}, nil},
		{"deploying without rollout state", model.VanadisChunk{ID: "c2", Status: "deploying"}, "", []string{"Deploying to cluster"}, nil},
		{"pending is empty", model.VanadisChunk{ID: "c3", Status: "pending"}, "", nil, nil},
		{"open without checks is empty", model.VanadisChunk{ID: "c-open", Status: "open"}, "", nil, nil},
		{"open with only blank checks is empty", model.VanadisChunk{ID: "c-blank", Status: "open", CIChecks: map[string]string{"lint": ""}}, "", nil, nil},
		{"merged with failing check is empty", model.VanadisChunk{ID: "c-fail", Status: "merged", CIChecks: map[string]string{"lint": "passed", "test": "failure"}}, "", nil, nil},
		{"merged with kustomizations but not deploying skips rollout", model.VanadisChunk{ID: "c-kust", Status: "merged", RolloutState: &prwire.PRRolloutState{KustomizationStatuses: map[string]string{"k1": "healthy"}}}, "", nil, nil},
		{"deploying with blank rollout candidates deploys", model.VanadisChunk{ID: "c-dep", Status: "deploying", RolloutState: &prwire.PRRolloutState{ExpectedJobs: []string{"", "  "}}}, "", []string{"Deploying to cluster"}, nil},
		{"case-insensitive duplicate build services dedupe", model.VanadisChunk{ID: "c-dupe", Status: "merged", CIChecks: map[string]string{"Build & Push Images (Eri)": "passed", "Build and Push Images (ERI)": "passed", "lint": ""}}, "", []string{"`ERI` · starting"}, nil},
		{"deploying with kustomizations", model.VanadisChunk{ID: "c-kust2", Status: statusDeploying, RolloutState: &prwire.PRRolloutState{KustomizationStatuses: map[string]string{"k1": statusDeployed}}}, flux, []string{" · rolled out"}, nil},
		{"deploying with jobs", model.VanadisChunk{ID: "c-jobs", Status: statusDeploying, RolloutState: &prwire.PRRolloutState{
			ExpectedJobs: []string{"svc-a", "svc-b", "svc-c", "svc-d"}, StartedJobs: []string{"svc-b", "svc-c"}, DeployedJobs: []string{"svc-a"},
			JobStates: map[string]string{"svc-c": "verifying_health"},
		}}, "", []string{"`svc-a` · healthy", "`svc-b` · starting", "`svc-c` · verifying health", "`svc-d` · building image"}, nil},
		{"merged with container image builds", model.VanadisChunk{ID: "c-images", Status: statusMerged, CIChecks: map[string]string{"build-check-1": "passed", "build-check-2": "passed"}}, "", []string{"Building container images (2/2 completed)"}, nil},
		{"merged with matched build job service", model.VanadisChunk{ID: "c-svc", Status: statusMerged, CIChecks: map[string]string{"Build & Push Images (eri)": "passed"}}, "", []string{"`eri` · starting"}, nil},
		{"open with merge queue pos 1 and all passed", model.VanadisChunk{ID: "c-mq1", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "passed", "_merge_queue": "1/3"}}, "", []string{"Updating branch with main (#1 of 3)"}, nil},
		{"open with merge queue pos 2 and all passed", model.VanadisChunk{ID: "c-mq2", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "passed", "_merge_queue": "2/3"}}, "", []string{"Waiting in merge queue (#2 of 3)"}, nil},
		{"open with merge queue and pending checks", model.VanadisChunk{ID: "c-mq-pend", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "pending", "_merge_queue": "2/4"}}, "", []string{"Waiting on CI (1/2 passed · #2 of 4 in merge queue)"}, nil},
		{"open with unqueued merge queue 1/1", model.VanadisChunk{ID: "c-mq-unqueued", Status: "open", CIChecks: map[string]string{"lint": "passed", "test": "pending", "_merge_queue": "1/1"}}, "", []string{"Waiting on CI (1/2 passed)"}, nil},
		{"open with failed check and merge queue shows counts", model.VanadisChunk{ID: "c-mq-fail", Status: "open", CIChecks: map[string]string{"lint": "failed", "_merge_queue": "1/2"}}, "", []string{"Waiting on CI (0/1 passed · 1 failed · #1 of 2 in merge queue)"}, nil},
		{"open with only underscore metadata is empty", model.VanadisChunk{ID: "c-mq-only", Status: "open", CIChecks: map[string]string{"_merge_queue": "1/2", "_head_sha": "abc"}}, "", nil, nil},
		{"merged with underscore keys not counted in image builds", model.VanadisChunk{ID: "c-mq-img", Status: statusMerged, CIChecks: map[string]string{"_merge_queue": "1/2", "build-check-1": "passed"}}, "", []string{"Building container images (1/1 completed)"}, nil},
		{"ci_failed without active step uses banner", model.VanadisChunk{ID: "c-cifail", Status: "ci_failed", Banner: "Lint failed"}, "", []string{"Lint failed — remediation in progress"}, nil},
		{"ci_failed with active step appends step", model.VanadisChunk{ID: "c-cifail-step", Status: "ci_failed", Banner: "Lint failed", ActiveStep: "Fixing formatting"}, "", []string{"Lint failed — remediation in progress", "Fixing formatting"}, nil},
		{"conflict without active step uses default banner", model.VanadisChunk{ID: "c-conf", Status: "conflict"}, "", []string{"Remediation in progress"}, nil},
		{"conflict with active step appends step", model.VanadisChunk{ID: "c-conf-step", Status: "conflict", Banner: "Merge conflict", ActiveStep: "Rebasing onto main"}, "", []string{"Merge conflict — remediation in progress", "Rebasing onto main"}, nil},
		{"ci_failed waiting for remaining CI jobs without active step", model.VanadisChunk{ID: "c-cifail-wait", Status: "ci_failed", Banner: `CI check "roborev" failed — waiting for remaining CI jobs to finish`}, "", []string{`CI check "roborev" failed — waiting for remaining CI jobs to finish`}, []string{"remediation in progress"}},
		{"ci_failed waiting for remaining CI jobs with active step", model.VanadisChunk{ID: "c-cifail-wait-step", Status: "ci_failed", Banner: `CI check "roborev" failed — waiting for remaining CI jobs to finish`, ActiveStep: "Waiting on sibling jobs"}, "", []string{`CI check "roborev" failed — waiting for remaining CI jobs to finish`, "Waiting on sibling jobs"}, []string{"remediation in progress"}},
		{"deploy_failed without active step uses banner", model.VanadisChunk{ID: "c-depfail", Status: "deploy_failed", Banner: "Deployment failed"}, "", []string{"Deployment failed — remediation in progress"}, nil},
		{"deploy_failed with active step appends step", model.VanadisChunk{ID: "c-depfail-step", Status: "deploy_failed", Banner: "Deployment failed", ActiveStep: "Patching readiness probe"}, "", []string{"Deployment failed — remediation in progress", "Patching readiness probe"}, nil},
		{"deploy_failed without banner uses default", model.VanadisChunk{ID: "c-depfail-default", Status: "deploy_failed"}, "", []string{"Remediation in progress"}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			if tc.fluxURL != "" {
				got = FormatChunkActiveStep(tc.chunk, tc.fluxURL)
			} else {
				got = FormatChunkActiveStep(tc.chunk)
			}
			if len(tc.wantContains) == 0 {
				assert.Empty(t, got)
			}
			for _, w := range tc.wantContains {
				assert.Contains(t, got, w)
			}
			for _, nw := range tc.wantNotContains {
				assert.NotContains(t, got, nw)
			}
		})
	}
}

func TestNormalizeWidgetStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{input: "coding", want: "running"},
		{input: "running", want: "running"},
		{input: "pr_opened", want: "open"},
		{input: "open", want: "open"},
		{input: "completed", want: "completed"},
		{input: "deployed", want: "completed"},
		{input: "merged", want: "merged"},
		{input: "failed", want: "failed"},
		{input: "crashed", want: "failed"},
		{input: "timeout", want: "failed"},
		{input: "cancelled", want: "cancelled"},
		{input: "custom_status", want: "custom_status"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			got := NormalizeWidgetStatus(tc.input)
			if got != tc.want {
				t.Errorf("NormalizeWidgetStatus(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestFormatDeployTargetLabel(t *testing.T) {
	t.Parallel()
	const flux = "https://flux.example.com/"
	tests := []struct {
		name, target, kind, fluxURL, want string
	}{
		{"no flux url", "default-svc", "job", "", "`default-svc`"},
		{"git-sync", "git-sync", "job", flux, "[`git-sync`](https://flux.example.com/c/main/flux/sources)"},
		{"github-runner", "github-runner", "job", flux, "[`github-runner`](https://flux.example.com/c/main/flux/helmreleases)"},
		{"deployment", "my-app", "job", flux, "[`my-app`](https://flux.example.com/c/main/deployments/default/my-app)"},
		{"kustomization", "kust-1", "kustomization", flux, "[`kust-1`](https://flux.example.com/c/main/flux/kustomize/kustomizations/flux-system/kust-1)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatDeployTargetLabel(tc.target, tc.kind, tc.fluxURL))
		})
	}
}

func TestFormatKustomizationRolloutStatus(t *testing.T) {
	t.Parallel()
	const flux = "https://flux.example.com"
	tests := []struct {
		name         string
		status       string
		kusts        map[string]string
		fluxURL      string
		wantOK       bool
		wantContains []string
	}{
		{"merged is not a rollout", statusMerged, map[string]string{"kust": "healthy"}, "", false, nil},
		{"deploying lists each kustomization", statusDeploying, map[string]string{"k1": statusDeployed, "k2": "progressing"}, flux, true, []string{
			"[`k1`](https://flux.example.com/c/main/flux/kustomize/kustomizations/flux-system/k1) · rolled out",
			"[`k2`](https://flux.example.com/c/main/flux/kustomize/kustomizations/flux-system/k2) · rolling out",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s string
			var ok bool
			if tc.fluxURL != "" {
				s, ok = FormatKustomizationRolloutStatus(tc.status, tc.kusts, tc.fluxURL)
			} else {
				s, ok = FormatKustomizationRolloutStatus(tc.status, tc.kusts)
			}
			assert.Equal(t, tc.wantOK, ok)
			if !tc.wantOK {
				assert.Empty(t, s)
			}
			for _, w := range tc.wantContains {
				assert.Contains(t, s, w)
			}
		})
	}
}

func TestBuildSyncWidgetRequest(t *testing.T) {
	t.Parallel()
	build := model.VanadisBuild{
		ID: "b1", Title: "Build 1", Objective: "Ship it", Status: "coding",
		ThreadID: "th-1", StatusMessageID: "msg-1", Tier: 2, Quiet: true,
		PrepSteps: []progresscard.Step{
			{Stage: progresscard.StageDone, Label: "Inspect schema"},
			{Stage: progresscard.StageDone, Label: "Draft plan"},
		},
	}
	chunks := []model.VanadisChunk{
		{ID: "c1", ChunkIndex: 1, Mode: "pr", Repo: "", Title: "Chunk 1", Status: "pending"},
		{ID: "c2", ChunkIndex: 2, Mode: "action", Title: "Chunk 2", Status: "running"},
	}
	req := BuildSyncWidgetRequest(build, chunks)
	assert.Equal(t, "th-1", req.ChannelID)
	assert.Equal(t, "msg-1", req.MessageID)
	assert.Equal(t, "b1", req.ID)
	assert.Equal(t, 2, req.Tier)
	assert.Equal(t, "Build 1", req.Title)
	assert.Equal(t, "running", req.Status)
	assert.Empty(t, req.Banner)
	assert.Equal(t, []progresscard.Step{
		{Stage: progresscard.StageDone, Label: "Inspect schema"},
		{Stage: progresscard.StageDone, Label: "Draft plan"},
	}, req.PrepSteps)
	assert.True(t, req.SkipSink)
	if len(req.Chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(req.Chunks))
	}
	// The running action chunk renders above the pending PR chunk.
	assert.Equal(t, "c2", req.Chunks[0].ID)
	assert.Equal(t, "", req.Chunks[0].Repo)
	assert.Equal(t, "c1", req.Chunks[1].ID)
	assert.Equal(t, "aerial", req.Chunks[1].Repo)
}

var widgetOrderBase = time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)

// orderChunk builds a fixture chunk; startedMin/completedMin < 0 leave the timestamp zero.
func orderChunk(id string, idx int, status string, startedMin, completedMin int, deps ...string) model.VanadisChunk {
	c := model.VanadisChunk{ID: id, ChunkIndex: idx, Status: status, DependsOn: deps}
	if startedMin >= 0 {
		c.StartedAt = widgetOrderBase.Add(time.Duration(startedMin) * time.Minute)
	}
	if completedMin >= 0 {
		c.CompletedAt = widgetOrderBase.Add(time.Duration(completedMin) * time.Minute)
	}
	return c
}

// regressionOrderChunks reproduces an appended-DAG build: 0-14 completed, 15 running,
// 16 pending verify (depends on 21), 17-20 completed later, 21 pending (depends on 15).
func regressionOrderChunks() []model.VanadisChunk {
	chunks := make([]model.VanadisChunk, 0, 22)
	for i := range 15 {
		chunks = append(chunks, orderChunk(fmt.Sprintf("c%02d", i), i, "completed", i, i+1))
	}
	chunks = append(chunks,
		orderChunk("c15", 15, "running", 30, -1),
		orderChunk("c16", 16, "pending", -1, -1, "c21"),
	)
	for i := 17; i <= 20; i++ {
		chunks = append(chunks, orderChunk(fmt.Sprintf("c%02d", i), i, "merged", i, i+20))
	}
	return append(chunks, orderChunk("c21", 21, "pending", -1, -1, "c15"))
}

func TestOrderWidgetChunks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		chunks []model.VanadisChunk
		want   []string
	}{
		{
			name:   "empty input",
			chunks: nil,
			want:   []string{},
		},
		{
			name:   "appended dag regression orders done by completion then running then pending by depth",
			chunks: regressionOrderChunks(),
			want: []string{
				"c00", "c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09",
				"c10", "c11", "c12", "c13", "c14", "c17", "c18", "c19", "c20",
				"c15", "c21", "c16",
			},
		},
		{
			name: "failed chunk stays in progress stage ahead of pending",
			chunks: []model.VanadisChunk{
				orderChunk("p", 0, "pending", -1, -1),
				orderChunk("f", 1, "failed", 5, -1),
				orderChunk("r", 2, "coding", 2, -1),
				orderChunk("d", 3, "deployed", 1, 3),
			},
			want: []string{"d", "r", "f", "p"},
		},
		{
			name: "cancelled closed synced and success are done",
			chunks: []model.VanadisChunk{
				orderChunk("open", 0, "pr_opened", 1, -1),
				orderChunk("cancel", 1, "cancelled", -1, 4),
				orderChunk("close", 2, "closed", -1, 3),
				orderChunk("sync", 3, "synced", -1, 2),
				orderChunk("ok", 4, "success", -1, 1),
			},
			want: []string{"ok", "sync", "close", "cancel", "open"},
		},
		{
			name: "pending dag depth beats chunk index",
			chunks: []model.VanadisChunk{
				orderChunk("deep", 0, "pending", -1, -1, "mid"),
				orderChunk("mid", 1, "pending", -1, -1, "root"),
				orderChunk("root", 2, "pending", -1, -1),
				orderChunk("blank", 3, "", -1, -1),
			},
			want: []string{"root", "blank", "mid", "deep"},
		},
		{
			name: "unknown depends on ids are treated as roots",
			chunks: []model.VanadisChunk{
				orderChunk("child", 0, "pending", -1, -1, "orphan-parent"),
				orderChunk("leaf", 1, "pending", -1, -1, "child"),
				orderChunk("root", 2, "pending", -1, -1, "missing"),
			},
			want: []string{"child", "root", "leaf"},
		},
		{
			name: "dependency cycle terminates and falls back to chunk index",
			chunks: []model.VanadisChunk{
				orderChunk("a", 0, "pending", -1, -1, "b"),
				orderChunk("b", 1, "pending", -1, -1, "a"),
			},
			want: []string{"b", "a"},
		},
		{
			name: "zero timestamps sort after set ones then fall back to chunk index",
			chunks: []model.VanadisChunk{
				orderChunk("done-zero-b", 1, "completed", -1, -1),
				orderChunk("done-zero-a", 0, "completed", -1, -1),
				orderChunk("done-set", 2, "completed", -1, 9),
				orderChunk("run-zero", 3, "running", -1, -1),
				orderChunk("run-set", 4, "running", 7, -1),
			},
			want: []string{"done-set", "done-zero-a", "done-zero-b", "run-set", "run-zero"},
		},
		{
			name: "identical keys tiebreak on id",
			chunks: []model.VanadisChunk{
				orderChunk("zeta", 0, "pending", -1, -1),
				orderChunk("alpha", 0, "pending", -1, -1),
			},
			want: []string{"alpha", "zeta"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := slices.Clone(tc.chunks)
			got := orderWidgetChunks(tc.chunks)
			ids := make([]string, 0, len(got))
			for _, c := range got {
				ids = append(ids, c.ID)
			}
			assert.Equal(t, tc.want, ids)
			assert.Equal(t, before, tc.chunks, "input slice must not be mutated")
		})
	}
}

func TestBuildStatusWidgetChunk(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		chunk            model.VanadisChunk
		wantMode         string
		wantRepo         string
		wantStepContain  string
		wantLive         bool
		wantRemediations int
	}{
		{"PRChunkKeepsRepo", model.VanadisChunk{ID: "c1", Mode: "pr", Repo: "aerial-config", Status: "pending"}, "pr", "aerial-config", "", false, 0},
		{"PRChunkWithoutRepoDefaultsToAerial", model.VanadisChunk{ID: "c2", Mode: "pr", Status: "pending"}, "pr", "aerial", "", false, 0},
		{"ActionChunkWithPRKeepsRepo", model.VanadisChunk{ID: "c4", Mode: "action", Repo: "aerial", PRNumber: 2431, Status: "running"}, "action", "aerial", "", false, 0},
		{"ActionChunkWithPRKeepsOtherRepo", model.VanadisChunk{ID: "c5", Mode: "action", Repo: "aerial-config", PRNumber: 7, Status: "running"}, "action", "aerial-config", "", false, 0},
		{"ActionChunkWithPRNoRepoDefaults", model.VanadisChunk{ID: "c6", Mode: "action", PRNumber: 7, Status: "running"}, "action", "aerial", "", false, 0},
		{"ActionChunkHasNoRepo", model.VanadisChunk{ID: "c3", Mode: "action", Status: "pending"}, "action", "", "", false, 0},
		{"CIFailedStaysLive", model.VanadisChunk{ID: "c7", Mode: "pr", Repo: "aerial", Status: "ci_failed", Banner: `CI check "lint" failed`}, "pr", "aerial", "remediation", true, 0},
		{"CIFailedWithActiveStep", model.VanadisChunk{ID: "c7-step", Mode: "pr", Repo: "aerial", Status: "ci_failed", Banner: `CI check "lint" failed`, ActiveStep: "Fixing linter error"}, "pr", "aerial", "Fixing linter error", true, 0},
		{"ConflictStaysLive", model.VanadisChunk{ID: "c8", Mode: "pr", Repo: "aerial", Status: "conflict", Banner: "Merge conflict detected"}, "pr", "aerial", "remediation", true, 0},
		{"ConflictWithActiveStep", model.VanadisChunk{ID: "c8-step", Mode: "pr", Repo: "aerial", Status: "conflict", Banner: "Merge conflict detected", ActiveStep: "Resolving git conflict"}, "pr", "aerial", "Resolving git conflict", true, 0},
		{"DeployFailedStaysLive", model.VanadisChunk{ID: "c11", Mode: "pr", Repo: "aerial", Status: "deploy_failed", Banner: "Deployment failed", DeployRemediationCount: 2}, "pr", "aerial", "remediation", true, 2},
		{"DeployFailedWithActiveStep", model.VanadisChunk{ID: "c11-step", Mode: "pr", Repo: "aerial", Status: "deploy_failed", Banner: "Deployment failed", ActiveStep: "Patching deployment", DeployRemediationCount: 1}, "pr", "aerial", "Patching deployment", true, 1},
		{"FailedIsTerminal", model.VanadisChunk{ID: "c9", Mode: "pr", Repo: "aerial", Status: "failed"}, "pr", "aerial", "", false, 0},
		{"ActiveStepOnLiveChunk", model.VanadisChunk{ID: "c10", Mode: "action", Status: "running", ActiveStep: "Compiling binary..."}, "action", "", "Compiling binary...", true, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := BuildStatusWidgetChunk(tc.chunk)
			assert.Equal(t, tc.wantMode, got.Mode)
			assert.Equal(t, tc.wantRepo, got.Repo)
			assert.Equal(t, tc.wantRemediations, got.DeployRemediationCount)
			assert.Contains(t, got.ActiveStep, tc.wantStepContain)
			if tc.wantStepContain != "" {
				assert.Equal(t, tc.wantLive, !isChunkTerminal(got.Status), "ci_failed/conflict are recoverable: remediation runs and the next head flips back to pr_opened")
			}
		})
	}
	assert.True(t, isChunkTerminal("failed"))
}

func TestNormalizeRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		owner     string
		repo      string
		wantFull  string
		wantShort string
	}{
		{name: "bare repo gets owner", owner: "acme", repo: "aerial", wantFull: "acme/aerial", wantShort: "aerial"},
		{name: "bare repo trimmed", owner: "acme", repo: " aerial/ ", wantFull: "acme/aerial", wantShort: "aerial"},
		{name: "qualified repo kept", owner: "acme", repo: "other/x", wantFull: "other/x", wantShort: "x"},
		{name: "empty repo", owner: "acme", repo: "  ", wantFull: "", wantShort: ""},
		{name: "empty owner keeps bare repo", owner: "", repo: "aerial", wantFull: "aerial", wantShort: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			full, short := NormalizeRepo(tc.owner, tc.repo)
			assert.Equal(t, tc.wantFull, full)
			assert.Equal(t, tc.wantShort, short)
		})
	}
}

func TestParseMergeQueuePosition(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		wantPos   int
		wantTotal int
		wantOK    bool
	}{
		{name: "empty", raw: "", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "missing slash", raw: "123", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "extra slash", raw: "1/2/3", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "non-numeric pos", raw: "a/2", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "non-numeric total", raw: "1/b", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "total less than two", raw: "1/1", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "pos less than one", raw: "0/2", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "pos greater than total", raw: "3/2", wantPos: 0, wantTotal: 0, wantOK: false},
		{name: "valid head of queue", raw: "1/2", wantPos: 1, wantTotal: 2, wantOK: true},
		{name: "valid tail of queue", raw: "3/3", wantPos: 3, wantTotal: 3, wantOK: true},
		{name: "valid with whitespace", raw: " 2 / 5 ", wantPos: 2, wantTotal: 5, wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pos, total, ok := parseMergeQueuePosition(tc.raw)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantPos, pos)
			assert.Equal(t, tc.wantTotal, total)
		})
	}
}

func TestBuildStatusWidgetComponents_PrepSteps(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	req := ericlient.StatusWidgetRequest{
		ID:     "b-prep",
		Tier:   2,
		Title:  "Handoff Build",
		Status: "running",
		Banner: "Unify cards",
		PrepSteps: []progresscard.Step{
			{Stage: progresscard.StageDone, Label: "Inspect schema"},
			{Stage: progresscard.StageDone, Label: "Author plan"},
		},
		Chunks: []ericlient.StatusWidgetChunk{
			{ID: "c1", Index: 0, Title: "Chunk 1", Status: "running"},
		},
		StartedAt: now.Add(-2 * time.Minute),
	}
	comps, err := BuildStatusWidgetComponents("example-owner", req, now)
	require.NoError(t, err)
	require.Len(t, comps, 1)
	container, ok := comps[0].(*discordgo.Container)
	require.True(t, ok)

	// Header, StatusSummary, PrepStep 1, PrepStep 2, Chunk 1, Footer (Banner is never rendered).
	var texts []string
	for _, c := range container.Components {
		switch v := c.(type) {
		case *discordgo.TextDisplay:
			texts = append(texts, v.Content)
		case *discordgo.Section:
			for _, child := range v.Components {
				if td, ok := child.(*discordgo.TextDisplay); ok {
					texts = append(texts, td.Content)
				}
			}
		}
	}
	require.GreaterOrEqual(t, len(texts), 6)
	assert.NotContains(t, texts, "Unify cards")
	assert.Equal(t, "✓ Inspect schema", texts[2])
	assert.Equal(t, "✓ Author plan", texts[3])
	assert.Contains(t, texts[4], "Chunk 1")
	assert.Contains(t, texts[1], "2 of 3 done")
	assert.NotContains(t, texts[len(texts)-1], "2 of 3 done")
}

func TestBuildUpsertCardRequest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	build := model.VanadisBuild{
		ID:              "b-1",
		Agent:           "aerial",
		ThreadID:        "th-1",
		Title:           "Normalized Cards",
		Status:          "running",
		StatusMessageID: "msg-legacy",
		CreatedAt:       now.Add(-time.Minute),
	}
	chunks := []model.VanadisChunk{
		{ID: "c1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Title: "Chunk 1", Status: "completed", PRNumber: 101, StartedAt: now.Add(-time.Minute), CompletedAt: now},
		{ID: "c2", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Title: "Chunk 2", Status: "running", StartedAt: now},
		{ID: "c3", ChunkIndex: 2, Mode: "action", Title: "Chunk 3", Status: "pending"},
		{ID: "c4", ChunkIndex: 3, Mode: "pr", Repo: "aerial", Title: "Chunk 4", Status: "failed", Banner: "CI check failed after max retries"},
	}
	req := BuildUpsertCardRequest("azylman", build, chunks, "Heads up", now)
	if req.ChannelID != "th-1" || req.LegacyMessageID != "msg-legacy" || req.Banner != "" || req.ReplaceSteps || !req.PruneMissingSteps {
		t.Fatalf("unexpected card metadata: %+v", req)
	}
	assert.Equal(t, "### Normalized Cards", req.Header)
	assert.Equal(t, progresscard.ColorActive, req.AccentColor)
	wantSteps := []struct {
		key       string
		pos       int
		stage     string
		badge     string
		proseLine string
	}{
		{key: "chunk:c1", pos: 1000, stage: "done", badge: progresscard.BadgeDone},
		{key: "chunk:c2", pos: 1001, stage: "in_progress", badge: progresscard.BadgeActive},
		{key: "chunk:c4", pos: 1003, stage: "failed", badge: progresscard.BadgeFailed, proseLine: "CI check failed after max retries"},
		{key: "chunk:c3", pos: 1002, stage: "pending", badge: progresscard.BadgeQueued},
	}
	if len(req.Steps) != len(wantSteps) {
		t.Fatalf("len(Steps) = %d, want %d", len(req.Steps), len(wantSteps))
	}
	for i, want := range wantSteps {
		got := req.Steps[i]
		if got.StepKey != want.key || got.Position != want.pos || got.Stage != want.stage || got.Badge != want.badge || got.ProseLine != want.proseLine {
			t.Errorf("step[%d] = (%q, %d, %q, %q, %q), want (%q, %d, %q, %q, %q)", i, got.StepKey, got.Position, got.Stage, got.Badge, got.ProseLine, want.key, want.pos, want.stage, want.badge, want.proseLine)
		}
	}
	if req.Steps[0].LinkLabel != "PR #101 ↗" {
		t.Errorf("step[0].LinkLabel = %q, want PR #101 ↗", req.Steps[0].LinkLabel)
	}

	deployBuild := build
	deployBuild.Status = "deploying"
	deployReq := BuildUpsertCardRequest("azylman", deployBuild, chunks, "", now)
	assert.Equal(t, progresscard.ColorDeploying, deployReq.AccentColor)
}

func TestFormatChunkActiveStep_TerminalFailure(t *testing.T) {
	t.Parallel()
	longReason := strings.Repeat("x", maxTerminalFailureStepRunes+50)
	tests := []struct {
		name   string
		status string
		banner string
		want   string
	}{
		{
			name:   "failed single line",
			status: "failed",
			banner: "Chunk 1 failed: ci_remediation_cap_reached",
			want:   "Chunk 1 failed: ci_remediation_cap_reached",
		},
		{
			name:   "error collapses multiline whitespace",
			status: "error",
			banner: "line 1\n  line 2\n\tline 3",
			want:   "line 1 line 2 line 3",
		},
		{
			name:   "overlong reason truncates by runes with ellipsis",
			status: "failed",
			banner: longReason,
			want:   strings.Repeat("x", maxTerminalFailureStepRunes-1) + "…",
		},
		{
			name:   "empty banner returns empty",
			status: "failed",
			banner: "   ",
			want:   "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatChunkActiveStep(model.VanadisChunk{Status: tc.status, Banner: tc.banner})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestBuildStatusWidgetComponents_MultiServiceDeploySublines(t *testing.T) {
	t.Parallel()
	const flux = "https://flux.example.com"
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	jobs := []string{"eri", "eri-restate", "haro", "coven", "vanadis", "vanadis-restate", "vanadis-nats", "synapse", "console", "docs", "agentsview"}
	chunk := model.VanadisChunk{
		ID:     "c-multi",
		Mode:   "pr",
		Repo:   "aerial",
		Title:  "Roll out services",
		Status: statusDeploying,
		RolloutState: &prwire.PRRolloutState{
			ExpectedJobs: jobs,
			StartedJobs:  []string{"vanadis-restate"},
			DeployedJobs: []string{"eri", "haro"},
			JobStates:    map[string]string{"vanadis-restate": "verifying_health"},
		},
	}
	wChunk := BuildStatusWidgetChunk(chunk, flux)
	comps, err := BuildStatusWidgetComponents("azylman", ericlient.StatusWidgetRequest{
		ID:     "build-multi-svc",
		Title:  "Multi-Service Deploy",
		Status: statusDeploying,
		Chunks: []ericlient.StatusWidgetChunk{wChunk},
	}, now)
	require.NoError(t, err)
	fullText := extractTestComponentsText(comps)
	for _, svc := range jobs {
		assert.Contains(t, fullText, fmt.Sprintf("-# [`%s`](%s/c/main/deployments/default/%s)", svc, flux, svc))
	}
}
