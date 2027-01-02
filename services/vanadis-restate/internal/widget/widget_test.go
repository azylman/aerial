package widget

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/prwire"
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
		{"deploying with blank rollout candidates deploys", model.VanadisChunk{ID: "c-dep", Status: "deploying", RolloutState: &prwire.PRRolloutState{ExpectedJobs: []string{"", "  "}}}, "", []string{"Deploying to cluster"}, nil},
		{"case-insensitive duplicate build services dedupe", model.VanadisChunk{ID: "c-dupe", Status: "merged", CIChecks: map[string]string{"Build & Push Images (Eri)": "passed", "Build and Push Images (ERI)": "passed", "lint": ""}}, "", []string{"`ERI` · starting"}, nil},
		{"deploying with jobs", model.VanadisChunk{ID: "c-jobs", Status: statusDeploying, RolloutState: &prwire.PRRolloutState{
			ExpectedJobs: []string{"svc-a", "svc-b", "svc-c", "svc-d"}, StartedJobs: []string{"svc-b", "svc-c"}, DeployedJobs: []string{"svc-a"},
			JobStates: map[string]string{"svc-c": "verifying_health"},
		}}, flux, []string{"[`svc-a`](https://flux.example.com/c/main/deployments/default/svc-a) · healthy", "[`svc-b`](https://flux.example.com/c/main/deployments/default/svc-b) · starting", "[`svc-c`](https://flux.example.com/c/main/deployments/default/svc-c) · verifying health", "[`svc-d`](https://flux.example.com/c/main/deployments/default/svc-d) · building image"}, nil},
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
			assert.Equal(t, tc.want, got, "NormalizeWidgetStatus(%q)", tc.input)
		})
	}
}

func TestFormatDeployTargetLabel(t *testing.T) {
	t.Parallel()
	const flux = "https://flux.example.com/"
	tests := []struct {
		name, target, fluxURL, want string
	}{
		{"no flux url", "default-svc", "", "`default-svc`"},
		{"git-sync", "git-sync", flux, "[`git-sync`](https://flux.example.com/c/main/flux/sources)"},
		{"github-runner", "github-runner", flux, "[`github-runner`](https://flux.example.com/c/main/flux/helmreleases)"},
		{"deployment", "my-app", flux, "[`my-app`](https://flux.example.com/c/main/deployments/default/my-app)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatDeployTargetLabel(tc.target, tc.fluxURL))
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
	require.Len(t, req.Chunks, 2)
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
		{"ActiveStepOnPendingChunk", model.VanadisChunk{ID: "c12", Mode: "pr", Repo: "aerial", Status: "pending", ActiveStep: "Waiting for worker slot (6/6 busy)"}, "pr", "aerial", "Waiting for worker slot (6/6 busy)", true, 0},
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
	require.Equal(t, "th-1", req.ChannelID, "unexpected card metadata: %+v", req)
	require.Equal(t, "msg-legacy", req.LegacyMessageID, "unexpected card metadata: %+v", req)
	require.Empty(t, req.Banner, "unexpected card metadata: %+v", req)
	require.False(t, req.ReplaceSteps, "unexpected card metadata: %+v", req)
	require.True(t, req.PruneMissingSteps, "unexpected card metadata: %+v", req)
	assert.Equal(t, "## Normalized Cards", req.Header)
	assert.Equal(t, progresscard.ColorActive, req.AccentColor)
	type stepWant struct {
		key       string
		pos       int
		stage     string
		badge     string
		proseLine string
	}
	wantSteps := []stepWant{
		{key: "chunk:c1", pos: 1000, stage: "done", badge: progresscard.BadgeDone},
		{key: "chunk:c2", pos: 1001, stage: "in_progress", badge: progresscard.BadgeActive},
		{key: "chunk:c4", pos: 1003, stage: "failed", badge: progresscard.BadgeFailed, proseLine: "CI check failed after max retries"},
		{key: "chunk:c3", pos: 1002, stage: "pending", badge: progresscard.BadgeQueued},
	}
	require.Len(t, req.Steps, len(wantSteps))
	for i, want := range wantSteps {
		got := req.Steps[i]
		assert.Equal(t, want, stepWant{key: got.StepKey, pos: got.Position, stage: got.Stage, badge: got.Badge, proseLine: got.ProseLine}, "step[%d]", i)
	}
	assert.Equal(t, "PR #101 ↗", req.Steps[0].LinkLabel, "step[0].LinkLabel")

	deployBuild := build
	deployBuild.Status = "deploying"
	deployReq := BuildUpsertCardRequest("azylman", deployBuild, chunks, "", now)
	assert.Equal(t, progresscard.ColorDeploying, deployReq.AccentColor)
}

func TestBuildUpsertCardRequest_PendingWorkerSlotWait(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	build := model.VanadisBuild{
		ID:        "b-wait",
		Agent:     "aerial",
		ThreadID:  "th-1",
		Title:     "Queued Build",
		Status:    "running",
		CreatedAt: now,
	}
	chunks := []model.VanadisChunk{
		{ID: "c-ready", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Title: "Ready", Status: "pending", ActiveStep: "Waiting for worker slot (6/6 busy)"},
		{ID: "c-blocked", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Title: "Blocked", Status: "pending"},
	}
	req := BuildUpsertCardRequest("azylman", build, chunks, "", now)
	require.Len(t, req.Steps, 2)
	assert.Equal(t, "Waiting for worker slot (6/6 busy)", req.Steps[0].ProseLine)
	assert.False(t, req.Steps[0].ClearLines)
	assert.Empty(t, req.Steps[1].ProseLine)
	assert.True(t, req.Steps[1].ClearLines)
}

func TestBuildUpsertCardRequest_CancelledBuild(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	c1Start := now.Add(-2 * time.Minute)
	c1End := now.Add(-time.Minute)
	c2Start := now.Add(-30 * time.Second)
	c3Start := now.Add(-15 * time.Second)

	build := model.VanadisBuild{
		ID:        "b-cancel",
		Agent:     "aerial",
		ThreadID:  "th-cancel",
		Title:     "Cancelled Build",
		Status:    "cancelled",
		CreatedAt: now.Add(-3 * time.Minute),
	}
	chunks := []model.VanadisChunk{
		{ID: "c1", ChunkIndex: 0, Mode: "pr", Repo: "aerial", Title: "Completed Chunk", Status: "completed", PRNumber: 201, StartedAt: c1Start, CompletedAt: c1End},
		{ID: "c2", ChunkIndex: 1, Mode: "pr", Repo: "aerial", Title: "Running Chunk", Status: "running", ActiveStep: "Editing widget.go", StartedAt: c2Start},
		{ID: "c3", ChunkIndex: 2, Mode: "pr", Repo: "aerial", Title: "Open Chunk", Status: "open", PRNumber: 202, ActiveStep: "Waiting on CI", StartedAt: c3Start},
		{ID: "c4", ChunkIndex: 3, Mode: "pr", Repo: "aerial", Title: "Failed Chunk", Status: "failed", Banner: "CI check failed"},
		{ID: "c5", ChunkIndex: 4, Mode: "action", Title: "Pending Chunk", Status: "pending"},
	}

	req := BuildUpsertCardRequest("azylman", build, chunks, "", now)
	assert.Equal(t, progresscard.ColorCancelled, req.AccentColor)
	require.Len(t, req.Steps, 5)

	byKey := make(map[string]cardwire.UpsertCardStep, len(req.Steps))
	for _, s := range req.Steps {
		byKey[s.StepKey] = s
	}

	doneStep := byKey["chunk:c1"]
	assert.Equal(t, cardwire.CardStageDone, doneStep.Stage)
	assert.Equal(t, progresscard.BadgeDone, doneStep.Badge)
	require.NotNil(t, doneStep.StartedAt)
	require.NotNil(t, doneStep.CompletedAt)
	assert.Equal(t, c1Start, *doneStep.StartedAt)
	assert.Equal(t, c1End, *doneStep.CompletedAt)

	failedStep := byKey["chunk:c4"]
	assert.Equal(t, cardwire.CardStageFailed, failedStep.Stage)
	assert.Equal(t, progresscard.BadgeFailed, failedStep.Badge)
	assert.Equal(t, "CI check failed", failedStep.ProseLine)

	for _, key := range []string{"chunk:c2", "chunk:c3", "chunk:c5"} {
		s := byKey[key]
		assert.Equal(t, cardwire.CardStagePending, s.Stage, "key=%s", key)
		assert.Equal(t, progresscard.BadgeCancelled, s.Badge, "key=%s", key)
		assert.Empty(t, s.ProseLine, "key=%s", key)
		assert.True(t, s.ClearLines, "key=%s", key)
		assert.Nil(t, s.StartedAt, "key=%s", key)
		assert.Nil(t, s.CompletedAt, "key=%s", key)
	}
}

func TestBuildUpsertCardRequestTiming(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	prepStart := time.Date(2026, 11, 30, 8, 59, 0, 0, time.UTC)
	prepEnd := time.Date(2026, 11, 30, 8, 59, 30, 0, time.UTC)
	chunkEnd := time.Date(2026, 11, 30, 9, 30, 0, 0, time.UTC)
	chunkUpdated := time.Date(2026, 11, 30, 9, 45, 0, 0, time.UTC)
	prep := []progresscard.Step{
		{Stage: progresscard.StageDone, Label: "Inspect", StartedAt: prepStart, CompletedAt: prepEnd},
		{Stage: progresscard.StageDone, Label: "  "},
		{Stage: progresscard.StageDone, Label: "Enqueue"},
	}
	tests := []struct {
		name          string
		status        string
		chunk         model.VanadisChunk
		wantStepKeys  []string
		wantStarted   time.Time
		wantCompleted *time.Time
	}{
		{
			name: "completed build ends at latest chunk completion", status: "completed",
			chunk:        model.VanadisChunk{ID: "c1", Mode: "pr", Repo: "aerial", Title: "C1", Status: "completed", StartedAt: created, CompletedAt: chunkEnd},
			wantStepKeys: []string{"prep:0", "prep:2", "chunk:c1"}, wantStarted: created, wantCompleted: &chunkEnd,
		},
		{
			name: "failed build without completion falls back to chunk update", status: "failed",
			chunk:        model.VanadisChunk{ID: "c1", Mode: "pr", Repo: "aerial", Title: "C1", Status: "failed", StartedAt: created, UpdatedAt: chunkUpdated},
			wantStepKeys: []string{"prep:0", "prep:2", "chunk:c1"}, wantStarted: created, wantCompleted: &chunkUpdated,
		},
		{
			name: "cancelled build without chunk times ends now", status: "cancelled",
			chunk:        model.VanadisChunk{ID: "c1", Mode: "action", Title: "C1", Status: "cancelled"},
			wantStepKeys: []string{"prep:0", "prep:2", "chunk:c1"}, wantStarted: created, wantCompleted: &now,
		},
		{
			name: "running build has no completion", status: "running",
			chunk:        model.VanadisChunk{ID: "c1", Mode: "pr", Repo: "aerial", Title: "C1", Status: "running", StartedAt: created},
			wantStepKeys: []string{"prep:0", "prep:2", "chunk:c1"}, wantStarted: created,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			build := model.VanadisBuild{ID: "b-time", ThreadID: "th-1", Title: "Timing", Status: tc.status, CreatedAt: created, PrepSteps: prep}
			req := BuildUpsertCardRequest("example-owner", build, []model.VanadisChunk{tc.chunk}, "", now)
			keys := make([]string, 0, len(req.Steps))
			for _, st := range req.Steps {
				keys = append(keys, st.StepKey)
			}
			assert.Equal(t, tc.wantStepKeys, keys)
			require.NotNil(t, req.Steps[0].StartedAt)
			require.NotNil(t, req.Steps[0].CompletedAt)
			assert.Equal(t, prepStart, *req.Steps[0].StartedAt)
			assert.Equal(t, prepEnd, *req.Steps[0].CompletedAt)
			assert.Nil(t, req.Steps[1].StartedAt)
			require.NotNil(t, req.StartedAt)
			assert.Equal(t, tc.wantStarted, *req.StartedAt)
			assert.Equal(t, tc.wantCompleted, req.CompletedAt)
		})
	}
}

func TestFormatChunkActiveStep_TerminalFailure(t *testing.T) {
	t.Parallel()
	longReason := strings.Repeat("é", maxTerminalFailureStepRunes+50)
	tests := []struct {
		name   string
		status string
		banner string
		want   string
	}{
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
			want:   strings.Repeat("é", maxTerminalFailureStepRunes-1) + "…",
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

func TestBuildUpsertCardRequest_MultiServiceDeployProse(t *testing.T) {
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
	build := model.VanadisBuild{ID: "build-multi-svc", ThreadID: "th-1", Title: "Multi-Service Deploy", Status: statusDeploying}
	req := BuildUpsertCardRequest("example-owner", build, []model.VanadisChunk{chunk}, "", now, flux)
	require.Len(t, req.Steps, 1)
	for _, svc := range jobs {
		assert.Contains(t, req.Steps[0].ProseLine, fmt.Sprintf("[`%s`](%s/c/main/deployments/default/%s)", svc, flux, svc))
	}
}
