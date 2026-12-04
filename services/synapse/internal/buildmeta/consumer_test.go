package buildmeta

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

const (
	tRepo   = "example/aerial"
	tPath   = ".github/workflows/docker-publish.yml"
	tHead   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tBase   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tMerge  = "cccccccccccccccccccccccccccccccccccccccc"
	tTree   = "dddddddddddddddddddddddddddddddddddddddd"
	tOther  = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	tDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	tRunID  = 77
)

func tRun(attempt int, status, conclusion string) MetadataWorkflowRun {
	r := MetadataWorkflowRun{ID: tRunID, RunNumber: 8, RunAttempt: attempt, Path: tPath, Event: model.BuildEventPush, HeadSHA: tHead, HeadBranch: "main", Status: status, Conclusion: conclusion}
	r.Repository.FullName = tRepo
	return r
}

func tPRRun(attempt int, status, conclusion string) MetadataWorkflowRun {
	r := tRun(attempt, status, conclusion)
	r.Path = ".github/workflows/ci.yml"
	r.Event, r.HeadBranch = model.GHEventPullRequest, "feature"
	return r
}

func tSelected(services ...string) []prwire.BuildSelection {
	out := make([]prwire.BuildSelection, 0, len(services))
	for _, svc := range services {
		out = append(out, prwire.BuildSelection{Service: svc, ImageName: "aerial-" + svc})
	}
	return out
}

func tMeta(attempt int, services ...string) prwire.BuildMetadata {
	return prwire.BuildMetadata{Version: 1, Kind: prwire.BuildMetadataManifest, Repository: tRepo, WorkflowPath: tPath, RunID: tRunID, RunNumber: 8, RunAttempt: attempt, Event: model.BuildEventPush, SourceSHA: tHead, ExecutionSHA: tHead, Selected: tSelected(services...)}
}

func tPRMeta(attempt int, services ...string) prwire.BuildMetadata {
	m := tMeta(attempt, services...)
	pr := 42
	m.WorkflowPath = ".github/workflows/ci.yml"
	m.Event, m.ExecutionSHA, m.PRNumber = model.GHEventPullRequest, tMerge, &pr
	return m
}

func tImageResult(svc, state string, pushed bool, sourceAttempt int) prwire.BuildResult {
	r := prwire.BuildResult{Service: svc, ImageName: "aerial-" + svc, State: state, Pushed: pushed, SourceAttempt: sourceAttempt}
	if pushed {
		r.ImageRefs, r.Digest = []string{"ghcr.io/example/aerial-" + svc + ":tree-" + tTree}, tDigest
	}
	return r
}

func tResultOf(m prwire.BuildMetadata, svc, state string, pushed bool) prwire.BuildMetadata {
	r := tImageResult(svc, state, pushed, m.RunAttempt)
	m.Kind, m.Service, m.ImageName, m.State, m.Pushed, m.SourceAttempt, m.ImageRefs, m.Digest = prwire.BuildMetadataResult, r.Service, r.ImageName, r.State, r.Pushed, r.SourceAttempt, r.ImageRefs, r.Digest
	return m
}

func tFinalOf(m prwire.BuildMetadata, results ...prwire.BuildResult) prwire.BuildMetadata {
	m.Kind, m.Results = prwire.BuildMetadataFinal, append([]prwire.BuildResult{}, results...)
	return m
}

func tCheck(m prwire.BuildMetadata) model.GitHubMetadataCheck {
	raw, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	c := model.GitHubMetadataCheck{ID: 100 + int64(m.RunAttempt), Name: model.BuildMetadataCheckName, HeadSHA: m.SourceSHA, ExternalID: MetadataExternalID(m), Status: "completed", Conclusion: "neutral"}
	if m.Kind == prwire.BuildMetadataResult {
		c.Name = model.BuildMetadataResultCheckName
	}
	c.App.ID = BuildMetadataActionsAppID
	c.CheckSuite.ID = 999
	c.Output.Text = string(raw)
	return c
}

func withApp(c model.GitHubMetadataCheck, app int64) model.GitHubMetadataCheck {
	c.App.ID = app
	return c
}

func withExternalID(c model.GitHubMetadataCheck, id string) model.GitHubMetadataCheck {
	c.ExternalID = id
	return c
}

func withHead(c model.GitHubMetadataCheck, sha string) model.GitHubMetadataCheck {
	c.HeadSHA = sha
	return c
}

func withText(c model.GitHubMetadataCheck, text string) model.GitHubMetadataCheck {
	c.Output.Text = text
	return c
}

func withName(c model.GitHubMetadataCheck, name string) model.GitHubMetadataCheck {
	c.Name = name
	return c
}

func withStatus(c model.GitHubMetadataCheck, status, conclusion string) model.GitHubMetadataCheck {
	c.Status, c.Conclusion = status, conclusion
	return c
}

func withSuite(c model.GitHubMetadataCheck, suite int64) model.GitHubMetadataCheck {
	c.CheckSuite.ID = suite
	return c
}

func withRunNumber(m prwire.BuildMetadata, n int64) prwire.BuildMetadata {
	m.RunNumber = n
	return m
}

func withRunID(m prwire.BuildMetadata, id int64) prwire.BuildMetadata {
	m.RunID = id
	return m
}

func withSelected(m prwire.BuildMetadata, sel []prwire.BuildSelection) prwire.BuildMetadata {
	m.Selected = sel
	return m
}

func withRefs(m prwire.BuildMetadata, refs ...string) prwire.BuildMetadata {
	m.ImageRefs = refs
	return m
}

func withDigest(m prwire.BuildMetadata, digest string) prwire.BuildMetadata {
	m.Digest = digest
	return m
}

func withPRNumber(m prwire.BuildMetadata, pr *int) prwire.BuildMetadata {
	m.PRNumber = pr
	return m
}

func withExecution(m prwire.BuildMetadata, sha string) prwire.BuildMetadata {
	m.ExecutionSHA = sha
	return m
}

func checks(cs ...model.GitHubMetadataCheck) []model.GitHubMetadataCheck { return cs }

func TestCurrentMetadataSnapshot(t *testing.T) {
	t.Parallel()
	m1, m2 := tMeta(1, "engine", "worker"), tMeta(2, "engine", "worker")
	ok1, ok2 := tResultOf(m1, "engine", model.ConclusionSuccess, true), tResultOf(m1, "worker", model.ConclusionSuccess, true)
	failWorker := tResultOf(m1, "worker", model.BuildResultFailure, false)
	retryWorker := tResultOf(m2, "worker", model.ConclusionSuccess, true)
	retryRunning := tResultOf(m2, "worker", model.BuildResultRunning, false)
	final1 := tFinalOf(m1, tImageResult("engine", model.ConclusionSuccess, true, 1), tImageResult("worker", model.ConclusionSuccess, true, 1))
	final2 := tFinalOf(m2, tImageResult("engine", model.ConclusionSuccess, true, 1), tImageResult("worker", model.ConclusionSuccess, true, 2))
	empty := tFinalOf(tMeta(1))
	otherRun := withRunID(tMeta(1, "engine"), 76)
	sidecarSuite := withSuite(tCheck(final1), 1234)
	tests := []struct {
		name        string
		records     []model.GitHubMetadataCheck
		run         MetadataWorkflowRun
		wantFound   bool
		wantKind    string
		wantResults map[string]string
		wantErr     bool
	}{
		{"no records", nil, tRun(1, "completed", model.ConclusionSuccess), false, "", nil, false},
		{"manifest only", checks(tCheck(m1)), tRun(1, "in_progress", ""), true, prwire.BuildMetadataManifest, nil, false},
		{"concurrent matrix progress", checks(tCheck(m1), tCheck(failWorker), tCheck(ok1)), tRun(1, "in_progress", ""), true, prwire.BuildMetadataProgress, map[string]string{"engine": model.ConclusionSuccess, "worker": model.BuildResultFailure}, false},
		{"result before manifest", checks(tCheck(ok1)), tRun(1, "in_progress", ""), true, prwire.BuildMetadataProgress, map[string]string{"engine": model.ConclusionSuccess}, false},
		{"final aggregate", checks(tCheck(m1), tCheck(ok1), tCheck(ok2), tCheck(final1)), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"custom suite differs from actions suite", checks(tCheck(m1), tCheck(ok1), tCheck(ok2), sidecarSuite), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"explicit empty selection", checks(tCheck(tMeta(1)), tCheck(empty)), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{}, false},
		{"identical rerun replicas deduplicate", checks(tCheck(m1), tCheck(ok1), tCheck(ok1), tCheck(ok2), tCheck(final1)), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"rerun-failed retains prior success", checks(tCheck(m1), tCheck(ok1), tCheck(failWorker), tCheck(retryWorker), tCheck(final2)), tRun(2, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"rerun pending hides prior final", checks(tCheck(m1), tCheck(ok1), tCheck(ok2), tCheck(final1)), tRun(2, "queued", ""), true, prwire.BuildMetadataManifest, nil, false},
		{"rerun progress shows only current attempt", checks(tCheck(m1), tCheck(ok1), tCheck(failWorker), tCheck(retryRunning)), tRun(2, "in_progress", ""), true, prwire.BuildMetadataProgress, map[string]string{"worker": model.BuildResultRunning}, false},
		{"final disagrees with newer result", checks(tCheck(m1), tCheck(ok1), tCheck(ok2), tCheck(retryRunning), tCheck(final2)), tRun(2, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"final claims missing transport", checks(tCheck(m1), tCheck(ok1), tCheck(final1)), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"single-job final without result records", checks(tCheck(m1), tCheck(final1)), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"single-job final only", checks(tCheck(final1)), tRun(1, "completed", model.ConclusionSuccess), true, prwire.BuildMetadataFinal, map[string]string{"engine": model.ConclusionSuccess, "worker": model.ConclusionSuccess}, false},
		{"direct final with zero source attempt", checks(tCheck(tFinalOf(m1, tImageResult("engine", model.ConclusionSuccess, true, 0), tImageResult("worker", model.ConclusionSuccess, true, 1)))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"direct final with future source attempt", checks(tCheck(tFinalOf(m1, tImageResult("engine", model.ConclusionSuccess, true, 2), tImageResult("worker", model.ConclusionSuccess, true, 1)))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"other run on same commit ignored", checks(tCheck(otherRun), tCheck(m1)), tRun(1, "in_progress", ""), true, prwire.BuildMetadataManifest, nil, false},
		{"foreign app ignored", checks(withApp(tCheck(m1), 9)), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, false},
		{"conflicting replica", checks(tCheck(ok1), withText(tCheck(ok1), strings.Replace(tCheck(ok1).Output.Text, tDigest, strings.ReplaceAll(tDigest, "1", "2"), 1))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"conflicting selection", checks(tCheck(m1), tCheck(tResultOf(withSelected(m1, tSelected("engine")), "engine", model.BuildResultRunning, false))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"malformed record", checks(withText(tCheck(m1), "```json\n{}\n```")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"unattributable external id", checks(withExternalID(tCheck(m1), "build-metadata:v2:example/aerial")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"external id names another repository", checks(withExternalID(tCheck(m1), "build-metadata:v1:other/aerial:77:1:manifest")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"external id disagrees with kind", checks(withExternalID(tCheck(m1), "build-metadata:v1:example/aerial:77:1:final")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"record claims another run", checks(withExternalID(tCheck(otherRun), MetadataExternalID(m1))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"wrong check name", checks(withName(tCheck(m1), "build-metadata-result")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"in-progress custom check", checks(withStatus(tCheck(m1), "in_progress", "")), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"failed custom check", checks(withStatus(tCheck(m1), "completed", model.BuildResultFailure)), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"check on wrong commit", checks(withHead(tCheck(m1), tOther)), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"wrong run number", checks(tCheck(withRunNumber(m1, 9))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"future attempt", checks(tCheck(m2)), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"branch build with PR number", checks(tCheck(withPRNumber(m1, new(int)))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"branch build with distinct execution", checks(tCheck(withExecution(m1, tMerge))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"PR record on branch run", checks(tCheck(tPRMeta(1))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"PR merge identity", checks(tCheck(tPRMeta(1, "engine"))), tPRRun(1, "in_progress", ""), true, prwire.BuildMetadataManifest, nil, false},
		{"PR without merge revision", checks(tCheck(withExecution(tPRMeta(1), tHead))), tPRRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"service maps to foreign image", checks(tCheck(withSelected(m1, []prwire.BuildSelection{{Service: "engine", ImageName: "other-engine"}}))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"none sentinel never a service", checks(tCheck(withSelected(m1, []prwire.BuildSelection{{Service: "none", ImageName: "aerial-none"}}))), tRun(1, "completed", model.ConclusionSuccess), false, "", nil, true},
		{"image ref wrong owner", checks(tCheck(withRefs(ok1, "ghcr.io/other/aerial-engine:"+tHead))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"image ref wrong image", checks(tCheck(withRefs(ok1, "ghcr.io/example/aerial-worker:"+tHead))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"image ref mutable tag", checks(tCheck(withRefs(ok1, "ghcr.io/example/aerial-engine:latest"))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"pushed without image ref", checks(tCheck(withRefs(ok1))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"invalid digest", checks(tCheck(withDigest(ok1, "sha256:123"))), tRun(1, "in_progress", ""), false, "", nil, true},
		{"result outside selection", checks(tCheck(withSelected(ok1, tSelected("worker")))), tRun(1, "in_progress", ""), false, "", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			records, err := CollectMetadataRecords(tc.records, tRepo, tc.run)
			var got prwire.BuildMetadata
			found := false
			if err == nil {
				got, found, err = CurrentMetadataSnapshot(records, tc.run.RunAttempt)
			}
			require.Equal(t, tc.wantErr, err != nil, "err")
			require.Equal(t, tc.wantFound, found, "found")
			if !found {
				return
			}
			states := map[string]string{}
			for _, r := range got.Results {
				states[r.Service] = r.State
			}
			require.Equal(t, tc.wantKind, got.Kind, "snapshot kind")
			require.Equal(t, tc.run.RunAttempt, got.RunAttempt, "snapshot attempt")
			if tc.wantResults != nil {
				require.Equal(t, tc.wantResults, states, "snapshot results")
			} else {
				require.Empty(t, got.Results, "snapshot results")
			}
		})
	}
}

func TestMetadataPublishable(t *testing.T) {
	t.Parallel()
	m := tMeta(2, "engine")
	tests := []struct {
		name     string
		snapshot prwire.BuildMetadata
		run      MetadataWorkflowRun
		want     bool
	}{
		{"successful final", tFinalOf(m, tImageResult("engine", model.ConclusionSuccess, true, 1)), tRun(2, "completed", model.ConclusionSuccess), true},
		{"explicit empty final", tFinalOf(tMeta(2)), tRun(2, "completed", model.ConclusionSuccess), true},
		{"prior attempt final", tFinalOf(tMeta(1, "engine"), tImageResult("engine", model.ConclusionSuccess, true, 1)), tRun(2, "completed", model.ConclusionSuccess), false},
		{"manifest", m, tRun(2, "completed", model.ConclusionSuccess), false},
		{"failed separate promotion", tFinalOf(m, tImageResult("engine", model.ConclusionSuccess, true, 1)), tRun(2, "completed", model.BuildResultFailure), false},
		{"skipped separate promotion", tFinalOf(m, tImageResult("engine", model.ConclusionSuccess, true, 1)), tRun(2, "completed", "skipped"), false},
		{"workflow still running", tFinalOf(m, tImageResult("engine", model.ConclusionSuccess, true, 1)), tRun(2, "in_progress", ""), false},
		{"compiled without push", tFinalOf(m, tImageResult("engine", model.ConclusionSuccess, false, 2)), tRun(2, "completed", model.ConclusionSuccess), false},
		{"partial failure", tFinalOf(m, tImageResult("engine", model.BuildResultFailure, false, 2)), tRun(2, "completed", model.ConclusionSuccess), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, MetadataPublishable(tc.snapshot, tc.run), "publishable")
		})
	}
}

func TestSingleJobFinalMetadataPublishable(t *testing.T) {
	t.Parallel()
	m1 := tMeta(1, "engine", "worker")
	final1 := tFinalOf(m1, tImageResult("engine", model.ConclusionSuccess, true, 1), tImageResult("worker", model.ConclusionSuccess, true, 1))
	run := tRun(1, "completed", model.ConclusionSuccess)
	records, err := CollectMetadataRecords(checks(tCheck(m1), tCheck(final1)), tRepo, run)
	require.NoError(t, err, "CollectMetadataRecords")
	snapshot, found, err := CurrentMetadataSnapshot(records, run.RunAttempt)
	require.NoError(t, err, "CurrentMetadataSnapshot")
	require.True(t, found, "CurrentMetadataSnapshot found")
	require.True(t, MetadataPublishable(snapshot, run), "expected single-job final snapshot to be publishable")
}

func tIdentityRun(repo, path, event string) MetadataWorkflowRun {
	r := tRun(1, "completed", model.ConclusionSuccess)
	r.Repository.FullName = repo
	r.Path = path
	r.Event = event
	if event == model.GHEventPullRequest {
		r.HeadBranch = "feature"
	}
	return r
}

func TestValidateMetadataRunIdentity(t *testing.T) {
	t.Parallel()
	const (
		sidecarsRepo   = "example/aerial-sidecars"
		mirrormereRepo = "example/mirrormere"
		ciPath         = ".github/workflows/ci.yml"
	)
	branch := tRun(1, "completed", model.ConclusionSuccess)
	branch.HeadBranch = "release"
	scheduled := tRun(1, "completed", model.ConclusionSuccess)
	scheduled.Event = "schedule"
	wrongRepo := tRun(1, "completed", model.ConclusionSuccess)
	wrongRepo.Repository.FullName = "other/aerial"
	badSHA := tRun(1, "completed", model.ConclusionSuccess)
	badSHA.HeadSHA = "sha123"
	tests := []struct {
		name    string
		repo    string
		run     MetadataWorkflowRun
		wantErr bool
	}{
		{"aerial push on main", tRepo, tRun(1, "completed", model.ConclusionSuccess), false},
		{"aerial manual dispatch on main", tRepo, tIdentityRun(tRepo, tPath, model.BuildEventDispatch), false},
		{"aerial pull request", tRepo, tPRRun(1, "completed", model.ConclusionSuccess), false},
		{"aerial pull request docker-publish rejected", tRepo, tIdentityRun(tRepo, tPath, model.GHEventPullRequest), true},
		{"aerial push ci workflow rejected", tRepo, tIdentityRun(tRepo, ciPath, model.BuildEventPush), true},
		{"sidecars push on main", sidecarsRepo, tIdentityRun(sidecarsRepo, tPath, model.BuildEventPush), false},
		{"sidecars manual dispatch on main", sidecarsRepo, tIdentityRun(sidecarsRepo, tPath, model.BuildEventDispatch), false},
		{"sidecars pull request", sidecarsRepo, tIdentityRun(sidecarsRepo, ciPath, model.GHEventPullRequest), false},
		{"sidecars pull request docker-publish rejected", sidecarsRepo, tIdentityRun(sidecarsRepo, tPath, model.GHEventPullRequest), true},
		{"sidecars push ci workflow rejected", sidecarsRepo, tIdentityRun(sidecarsRepo, ciPath, model.BuildEventPush), true},
		{"mirrormere push on main docker-publish", mirrormereRepo, tIdentityRun(mirrormereRepo, tPath, model.BuildEventPush), false},
		{"mirrormere dispatch on main docker-publish", mirrormereRepo, tIdentityRun(mirrormereRepo, tPath, model.BuildEventDispatch), false},
		{"mirrormere push on main ci fallback", mirrormereRepo, tIdentityRun(mirrormereRepo, ciPath, model.BuildEventPush), false},
		{"mirrormere dispatch on main ci fallback", mirrormereRepo, tIdentityRun(mirrormereRepo, ciPath, model.BuildEventDispatch), false},
		{"mirrormere pull request", mirrormereRepo, tIdentityRun(mirrormereRepo, ciPath, model.GHEventPullRequest), false},
		{"mirrormere pull request docker-publish rejected", mirrormereRepo, tIdentityRun(mirrormereRepo, tPath, model.GHEventPullRequest), true},
		{"push off main", tRepo, branch, true},
		{"unsupported event", tRepo, scheduled, true},
		{"wrong workflow", tRepo, tIdentityRun(tRepo, ".github/workflows/other.yml", model.BuildEventPush), true},
		{"wrong repository", tRepo, wrongRepo, true},
		{"invalid head", tRepo, badSHA, true},
		{"zero attempt", tRepo, tRun(0, "completed", model.ConclusionSuccess), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.wantErr, (ValidateMetadataRunIdentity(tc.run, tc.repo, tRunID) != nil))
		})
	}
}

func TestIsMetadataWorkflowPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo, path, event string
		want                    bool
	}{
		{"aerial pr ci workflow", "azylman/aerial", ".github/workflows/ci.yml", model.GHEventPullRequest, true},
		{"aerial pr docker-publish rejected", "azylman/aerial", ".github/workflows/docker-publish.yml", model.GHEventPullRequest, false},
		{"aerial main push docker-publish", "azylman/aerial", ".github/workflows/docker-publish.yml", model.BuildEventPush, true},
		{"aerial main dispatch docker-publish", "azylman/aerial", ".github/workflows/docker-publish.yml", model.BuildEventDispatch, true},
		{"aerial main push ci rejected", "azylman/aerial", ".github/workflows/ci.yml", model.BuildEventPush, false},
		{"aerial dispatch ci rejected", "azylman/aerial", ".github/workflows/ci.yml", model.BuildEventDispatch, false},
		{"unqualified aerial pr ci", "aerial", ".github/workflows/ci.yml", model.GHEventPullRequest, true},
		{"sidecars pr ci workflow", "azylman/aerial-sidecars", ".github/workflows/ci.yml", model.GHEventPullRequest, true},
		{"sidecars pr docker-publish rejected", "azylman/aerial-sidecars", ".github/workflows/docker-publish.yml", model.GHEventPullRequest, false},
		{"sidecars main push docker-publish", "azylman/aerial-sidecars", ".github/workflows/docker-publish.yml", model.BuildEventPush, true},
		{"sidecars main dispatch docker-publish", "azylman/aerial-sidecars", ".github/workflows/docker-publish.yml", model.BuildEventDispatch, true},
		{"sidecars main push ci rejected", "azylman/aerial-sidecars", ".github/workflows/ci.yml", model.BuildEventPush, false},
		{"sidecars dispatch ci rejected", "azylman/aerial-sidecars", ".github/workflows/ci.yml", model.BuildEventDispatch, false},
		{"mirrormere pr ci workflow", "azylman/mirrormere", ".github/workflows/ci.yml", model.GHEventPullRequest, true},
		{"mirrormere pr docker-publish rejected", "azylman/mirrormere", ".github/workflows/docker-publish.yml", model.GHEventPullRequest, false},
		{"mirrormere main push docker-publish", "azylman/mirrormere", ".github/workflows/docker-publish.yml", model.BuildEventPush, true},
		{"mirrormere main dispatch docker-publish", "azylman/mirrormere", ".github/workflows/docker-publish.yml", model.BuildEventDispatch, true},
		{"mirrormere main push ci fallback", "azylman/mirrormere", ".github/workflows/ci.yml", model.BuildEventPush, true},
		{"mirrormere main dispatch ci fallback", "azylman/mirrormere", ".github/workflows/ci.yml", model.BuildEventDispatch, true},
		{"non-producer repo", "azylman/aerial-config", ".github/workflows/ci.yml", model.GHEventPullRequest, false},
		{"empty path", "azylman/aerial", "", model.GHEventPullRequest, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsMetadataWorkflowPath(tc.repo, tc.path, tc.event))
		})
	}
}

func TestParseMetadataExternalRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, id string
		wantRepo string
		wantRun  int64
		wantOK   bool
	}{
		{"result", "build-metadata:v1:example/aerial:77:2:engine", "example/aerial", 77, true},
		{"final", "build-metadata:v1:example/aerial:77:1:final", "example/aerial", 77, true},
		{"wrong version", "build-metadata:v2:example/aerial:77:1:final", "", 0, false},
		{"missing suffix", "build-metadata:v1:example/aerial:77:1:", "", 0, false},
		{"bad run", "build-metadata:v1:example/aerial:x:1:final", "", 0, false},
		{"bad attempt", "build-metadata:v1:example/aerial:77:0:final", "", 0, false},
		{"extra part", "build-metadata:v1:example/aerial:77:1:final:x", "", 0, false},
		{"empty", "", "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, run, ok := ParseMetadataExternalRun(tc.id)
			require.Equal(t, tc.wantRepo, repo)
			require.Equal(t, tc.wantRun, run)
			require.Equal(t, tc.wantOK, ok)
		})
	}
}

func TestPRBuildRevision(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, status, head, merge, sha string
		wantPR, wantOK                 bool
	}{
		{"open head", "open", tHead, "", tHead, true, true},
		{"ci failed head", "ci_failed", tHead, "", tHead, true, true},
		{"conflict head", "conflict", tHead, "", tHead, true, true},
		{"stale PR revision", "open", tOther, "", tHead, true, false},
		{"merged follows merge commit", "merged", tOther, tHead, tHead, false, true},
		{"synced follows merge commit", "synced", tOther, tHead, tHead, false, true},
		{"merged ignores PR head", "merged", tHead, tOther, tHead, false, false},
		{"deploying is terminal for builds", "deploying", tHead, tHead, tHead, false, false},
		{"unregistered", "", "", "", tHead, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr, ok := PRBuildRevision(model.PRBuildLifecycle{Status: tc.status, HeadSHA: tc.head, MergeSHA: tc.merge}, tc.sha)
			require.Equal(t, tc.wantPR, pr)
			require.Equal(t, tc.wantOK, ok)
		})
	}
}

func TestReadinessFixtureContracts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, fixture, repo string
		wantSelected        int
		wantPublishable     bool
		wantExecutionSHA    string
	}{
		{"aerial push with separate promotion", "aerial-push-44221983780", "azylman/aerial", 6, true, "21cf1e08dae2e2b641901bce84bdd8a0db382969"},
		{"aerial PR merge revision", "aerial-pr-44221326112", "azylman/aerial", 6, true, "ca65104a24f394d9de0aef6b14e306553d847a53"},
		{"aerial push with explicit empty selection", "aerial-push-44235493552", "azylman/aerial", 0, true, "b1fe25c11a45dfa6c721b0109f32e14a6a01fe46"},
		{"mirrormere manual dispatch with sibling run", "mirrormere-dispatch-44213767225", "azylman/mirrormere", 8, true, "62d0d57b408cdb273684d6440d77eada1d9d75d7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var run MetadataWorkflowRun
			var resp model.GitHubCheckRunsResponse
			readJSONFixture(t, "testdata/readiness/"+tc.fixture+".run.json", &run)
			readJSONFixture(t, "testdata/readiness/"+tc.fixture+".checks.json", &resp)
			require.NoError(t, ValidateMetadataRunIdentity(run, tc.repo, run.ID))
			records, err := CollectMetadataRecords(resp.CheckRuns, tc.repo, run)
			require.NoError(t, err)
			m, found, err := CurrentMetadataSnapshot(records, run.RunAttempt)
			require.NoError(t, err)
			require.True(t, found, "found")
			require.Len(t, m.Selected, tc.wantSelected, "selected")
			require.Equal(t, tc.wantPublishable, MetadataPublishable(m, run), "publishable")
			require.Equal(t, tc.wantExecutionSHA, m.ExecutionSHA, "execution")
		})
	}
}

func readJSONFixture(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		raw, err = os.ReadFile(filepath.Join("..", "..", path))
	}
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, v))
}
