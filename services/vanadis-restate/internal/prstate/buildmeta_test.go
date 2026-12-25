package prstate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestMetadataWorkflowPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		repo string
		want string
	}{
		{repo: "azylman/aerial", want: ".github/workflows/docker-publish.yml"},
		{repo: "azylman/aerial-sidecars", want: ".github/workflows/docker-publish.yml"},
		{repo: "azylman/mirrormere", want: ".github/workflows/docker-publish.yml"},
		{repo: "azylman/aerial-config", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.repo, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, MetadataWorkflowPath(tc.repo))
		})
	}
}

func TestIsMetadataWorkflowPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		repo  string
		path  string
		event string
		want  bool
	}{
		{name: "main push docker-publish", repo: "azylman/aerial", path: ".github/workflows/docker-publish.yml", event: "push", want: true},
		{name: "pr ci.yml", repo: "azylman/aerial", path: ".github/workflows/ci.yml", event: "pull_request", want: true},
		{name: "config repo rejected", repo: "azylman/aerial-config", path: ".github/workflows/docker-publish.yml", event: "push", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsMetadataWorkflowPath(tc.repo, tc.path, tc.event))
		})
	}
}

func TestPRBuildRevision(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		lc     PRBuildLifecycle
		sha    string
		wantPR bool
		wantOK bool
	}{
		{name: "open matches head", lc: PRBuildLifecycle{Status: "open", HeadSHA: "h1"}, sha: "h1", wantPR: true, wantOK: true},
		{name: "open ignores stale", lc: PRBuildLifecycle{Status: "open", HeadSHA: "h1"}, sha: "h0", wantPR: true, wantOK: false},
		{name: "merged matches merge", lc: PRBuildLifecycle{Status: "merged", MergeSHA: "m1"}, sha: "m1", wantPR: false, wantOK: true},
		{name: "closed ignored", lc: PRBuildLifecycle{Status: "closed", HeadSHA: "h1"}, sha: "h1", wantPR: false, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr, ok := PRBuildRevision(tc.lc, tc.sha)
			assert.Equal(t, tc.wantPR, pr)
			assert.Equal(t, tc.wantOK, ok)
		})
	}
}

func TestCollectAndResolveBuildMetadata(t *testing.T) {
	t.Parallel()
	sha := "0123456789abcdef0123456789abcdef01234567"
	digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	run := MetadataWorkflowRun{
		ID:           42,
		RunNumber:    7,
		RunAttempt:   1,
		Path:         ".github/workflows/docker-publish.yml",
		Event:        "push",
		HeadSHA:      sha,
		HeadBranch:   "main",
		Status:       "completed",
		Conclusion:   "success",
		RepoFullName: "azylman/aerial",
	}

	finalMeta := prwire.BuildMetadata{
		Version:      1,
		Kind:         prwire.BuildMetadataFinal,
		Repository:   "azylman/aerial",
		WorkflowPath: ".github/workflows/docker-publish.yml",
		RunID:        42,
		RunNumber:    7,
		RunAttempt:   1,
		Event:        "push",
		SourceSHA:    sha,
		ExecutionSHA: sha,
		Selected:     []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
		Results: []prwire.BuildResult{{
			Service:       "eri",
			ImageName:     "aerial-eri",
			State:         "success",
			Pushed:        true,
			SourceAttempt: 1,
			ImageRefs:     []string{"ghcr.io/azylman/aerial-eri:" + sha},
			Digest:        digest,
		}},
	}
	raw, err := json.Marshal(finalMeta)
	require.NoError(t, err)

	check := GitHubMetadataCheck{
		ID:         100,
		HeadSHA:    sha,
		ExternalID: MetadataExternalID(finalMeta),
		AppID:      BuildMetadataActionsAppID,
		OutputText: string(raw),
		Name:       buildMetadataCheckName,
		Status:     "completed",
		Conclusion: "neutral",
	}

	records, err := CollectMetadataRecords([]GitHubMetadataCheck{check}, "azylman/aerial", run)
	require.NoError(t, err)

	snap, found, err := CurrentMetadataSnapshot(records, 1)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, MetadataPublishable(snap, run))

	gh := &metaFakeGitHub{run: run, checks: []GitHubMetadataCheck{check}}
	images, gotMeta, gerr, err := ResolveWorkflowRunImages(context.Background(), gh, "azylman/aerial", WorkflowRunEvent{
		ID:      42,
		Attempt: 1,
		HeadSHA: sha,
	})
	require.NoError(t, err)
	require.Nil(t, gerr)
	assert.Equal(t, []string{"ghcr.io/azylman/aerial-eri:latest"}, images)
	assert.Equal(t, prwire.BuildMetadataFinal, gotMeta.Kind)
}

type metaFakeGitHub struct {
	fakeGitHub

	run        MetadataWorkflowRun
	fetchCalls int
	checks     []GitHubMetadataCheck
	commitSHA  string
	parents    []string
}

func (m *metaFakeGitHub) FetchWorkflowRun(context.Context, string, int64) (MetadataWorkflowRun, *GitHubError) {
	m.fetchCalls++
	return m.run, nil
}

func (m *metaFakeGitHub) ListCommitCheckRuns(context.Context, string, string) ([]GitHubMetadataCheck, *GitHubError) {
	return m.checks, nil
}

func (m *metaFakeGitHub) GetCommitParents(context.Context, string, string) (string, []string, *GitHubError) {
	return m.commitSHA, m.parents, nil
}

func TestParseBuildMetadataErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "duplicate key", raw: `{"version":1,"version":1}`},
		{name: "unknown field", raw: `{"version":1,"bogus":true}`},
		{name: "trailing data", raw: `{"version":1}{}`},
		{name: "invalid identity", raw: `{"version":2}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseBuildMetadata([]byte(tc.raw))
			assert.Error(t, err)
		})
	}
}

func TestBuildMetadataProgressAndValidation(t *testing.T) {
	t.Parallel()
	sha := "0123456789abcdef0123456789abcdef01234567"
	execSHA := "fedcba9876543210fedcba9876543210fedcba98"
	prNum := 7
	prRun := MetadataWorkflowRun{
		ID:           99,
		RunNumber:    3,
		RunAttempt:   1,
		Path:         ".github/workflows/ci.yml",
		Event:        "pull_request",
		HeadSHA:      sha,
		Status:       "in_progress",
		RepoFullName: "azylman/aerial",
	}

	manifest := prwire.BuildMetadata{
		Version:      1,
		Kind:         prwire.BuildMetadataManifest,
		Repository:   "azylman/aerial",
		WorkflowPath: ".github/workflows/ci.yml",
		RunID:        99,
		RunNumber:    3,
		RunAttempt:   1,
		Event:        "pull_request",
		SourceSHA:    sha,
		ExecutionSHA: execSHA,
		PRNumber:     &prNum,
		Selected:     []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
	}
	resultRec := prwire.BuildMetadata{
		Version:       1,
		Kind:          prwire.BuildMetadataResult,
		Repository:    "azylman/aerial",
		WorkflowPath:  ".github/workflows/ci.yml",
		RunID:         99,
		RunNumber:     3,
		RunAttempt:    1,
		Event:         "pull_request",
		SourceSHA:     sha,
		ExecutionSHA:  execSHA,
		PRNumber:      &prNum,
		Selected:      []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
		Service:       "eri",
		ImageName:     "aerial-eri",
		State:         "success",
		SourceAttempt: 1,
	}
	rawManifest, err := json.Marshal(manifest)
	require.NoError(t, err)
	rawResult, err := json.Marshal(resultRec)
	require.NoError(t, err)

	checks := []GitHubMetadataCheck{
		{ID: 1, HeadSHA: sha, ExternalID: MetadataExternalID(manifest), AppID: BuildMetadataActionsAppID, OutputText: string(rawManifest), Name: buildMetadataCheckName, Status: "completed", Conclusion: "neutral"},
		{ID: 2, HeadSHA: sha, ExternalID: MetadataExternalID(resultRec), AppID: BuildMetadataActionsAppID, OutputText: string(rawResult), Name: buildMetadataResultCheckName, Status: "completed", Conclusion: "neutral"},
	}

	gh := &metaFakeGitHub{
		run:       prRun,
		checks:    checks,
		commitSHA: execSHA,
		parents:   []string{"base000000000000000000000000000000000000", sha},
	}

	snap, src, gerr, err := ResolveRunBuildMetadata(context.Background(), gh, "azylman/aerial", prRun)
	require.Nil(t, gerr)
	require.NoError(t, err)
	assert.Equal(t, MetadataStructured, src)
	assert.Equal(t, prwire.BuildMetadataProgress, snap.Kind)
	assert.False(t, MetadataPublishable(snap, prRun))

	// Stale attempt error in ResolveWorkflowRunImages
	mainRun := prRun
	mainRun.Event = "push"
	mainRun.Path = ".github/workflows/docker-publish.yml"
	mainRun.HeadBranch = "main"
	mainRun.RunAttempt = 2
	gh.run = mainRun
	_, _, gerr, err = ResolveWorkflowRunImages(context.Background(), gh, "azylman/aerial", WorkflowRunEvent{ID: 99, Attempt: 1, HeadSHA: sha})
	require.Nil(t, gerr)
	assert.ErrorIs(t, err, ErrStaleWorkflowEvent)
}

func TestBuildMetadataMissingAndInvalidProvenance(t *testing.T) {
	t.Parallel()
	sha := "0123456789abcdef0123456789abcdef01234567"
	run := MetadataWorkflowRun{
		ID:           42,
		RunNumber:    7,
		RunAttempt:   1,
		Path:         ".github/workflows/docker-publish.yml",
		Event:        "push",
		HeadSHA:      sha,
		HeadBranch:   "main",
		Status:       "completed",
		Conclusion:   "success",
		RepoFullName: "azylman/aerial",
	}

	// Missing metadata on completed successful run -> ErrBuildMetadataMissing
	ghEmpty := &metaFakeGitHub{run: run}
	_, _, gerr, err := ResolveRunBuildMetadata(context.Background(), ghEmpty, "azylman/aerial", run)
	require.Nil(t, gerr)
	assert.ErrorIs(t, err, ErrBuildMetadataMissing)

	// Non-image repo returns nil images without error
	imgs, _, gerr, err := ResolveWorkflowRunImages(context.Background(), ghEmpty, "azylman/aerial-config", WorkflowRunEvent{ID: 42, Attempt: 1, HeadSHA: sha})
	require.Nil(t, gerr)
	require.NoError(t, err)
	assert.Nil(t, imgs)

	// Invalid external ID and provenance checks
	_, _, ok := ParseMetadataExternalRun("bad-id")
	assert.False(t, ok)
	_, _, ok = ParseMetadataExternalRun("build-metadata:v1:azylman/aerial:0:1:final")
	assert.False(t, ok)
	_, _, ok = ParseMetadataExternalRun("build-metadata:v1:azylman/aerial:42:0:final")
	assert.False(t, ok)

	// Unattributable check
	_, err = CollectMetadataRecords([]GitHubMetadataCheck{{ID: 5, Name: buildMetadataCheckName, AppID: BuildMetadataActionsAppID, ExternalID: "bad"}}, "azylman/aerial", run)
	assert.Error(t, err)
	// Other run ID is skipped
	recs, err := CollectMetadataRecords([]GitHubMetadataCheck{{ID: 6, Name: buildMetadataCheckName, AppID: BuildMetadataActionsAppID, ExternalID: "build-metadata:v1:azylman/aerial:99:1:final"}}, "azylman/aerial", run)
	require.NoError(t, err)
	assert.Nil(t, recs.Identity)
	// Malformed JSON check
	_, err = CollectMetadataRecords([]GitHubMetadataCheck{{ID: 7, Name: buildMetadataCheckName, AppID: BuildMetadataActionsAppID, ExternalID: "build-metadata:v1:azylman/aerial:42:1:final", OutputText: "{bad"}}, "azylman/aerial", run)
	assert.Error(t, err)
	// Provenance mismatch on check
	_, err = CollectMetadataRecords([]GitHubMetadataCheck{{
		ID: 8, Name: buildMetadataCheckName, AppID: BuildMetadataActionsAppID,
		ExternalID: "build-metadata:v1:azylman/aerial:42:1:final", Status: "in_progress",
		OutputText: `{"version":1,"kind":"final","repository":"azylman/aerial","workflow_path":".github/workflows/docker-publish.yml","run_id":42,"run_number":7,"run_attempt":1,"event":"push","source_sha":"` + sha + `","execution_sha":"` + sha + `","selected":[]}`,
	}}, "azylman/aerial", run)
	assert.Error(t, err)
	// Service-to-image mapping mismatch in ValidateMetadataProvenance
	badMap := prwire.BuildMetadata{
		Version: 1, Kind: prwire.BuildMetadataFinal, Repository: "azylman/aerial",
		WorkflowPath: ".github/workflows/docker-publish.yml", RunID: 42, RunNumber: 7, RunAttempt: 1,
		Event: "push", SourceSHA: sha, ExecutionSHA: sha,
		Selected: []prwire.BuildSelection{{Service: "eri", ImageName: "wrong-image"}},
	}
	assert.Error(t, ValidateMetadataProvenance(GitHubMetadataCheck{
		ID: 9, Name: buildMetadataCheckName, ExternalID: MetadataExternalID(badMap),
		Status: "completed", Conclusion: "neutral", HeadSHA: sha,
	}, badMap, "azylman/aerial", run))

	// Empty records snapshot
	_, found, err := CurrentMetadataSnapshot(MetadataRecords{}, 1)
	require.NoError(t, err)
	assert.False(t, found)

	// ValidateMetadataRunIdentity mismatches
	assert.Error(t, ValidateMetadataRunIdentity(run, "other/repo", 42))
	badPath := run
	badPath.Path = ".github/workflows/other.yml"
	assert.Error(t, ValidateMetadataRunIdentity(badPath, "azylman/aerial", 42))
	badAttempt := run
	badAttempt.RunAttempt = 0
	assert.Error(t, ValidateMetadataRunIdentity(badAttempt, "azylman/aerial", 42))
	prRun := run
	prRun.Event = ghEventPullRequest
	prRun.Path = ".github/workflows/ci.yml"
	assert.NoError(t, ValidateMetadataRunIdentity(prRun, "azylman/aerial", 42))
	badBranch := run
	badBranch.HeadBranch = "feat"
	assert.Error(t, ValidateMetadataRunIdentity(badBranch, "azylman/aerial", 42))
}

func TestBuildMetadataTransportAndImageValidation(t *testing.T) {
	t.Parallel()
	sha := "0123456789abcdef0123456789abcdef01234567"
	run := MetadataWorkflowRun{
		ID:           42,
		RunNumber:    7,
		RunAttempt:   1,
		Path:         ".github/workflows/docker-publish.yml",
		Event:        "push",
		HeadSHA:      sha,
		HeadBranch:   "main",
		Status:       "completed",
		Conclusion:   "success",
		RepoFullName: "azylman/aerial",
	}
	validMeta := prwire.BuildMetadata{
		Version:      1,
		Kind:         prwire.BuildMetadataFinal,
		Repository:   "azylman/aerial",
		WorkflowPath: ".github/workflows/docker-publish.yml",
		RunID:        42,
		RunNumber:    7,
		RunAttempt:   1,
		Event:        "push",
		SourceSHA:    sha,
		ExecutionSHA: sha,
		Selected:     []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
		Results: []prwire.BuildResult{{
			Service:       "eri",
			ImageName:     "aerial-eri",
			State:         "success",
			Pushed:        true,
			SourceAttempt: 1,
			ImageRefs:     []string{"ghcr.io/azylman/aerial-eri:" + sha},
		}},
	}

	// Transport errors
	assert.Error(t, ValidateMetadataTransport(GitHubMetadataCheck{ID: 0}, validMeta, run))
	assert.Error(t, ValidateMetadataTransport(GitHubMetadataCheck{ID: 1, Name: buildMetadataCheckName, ExternalID: MetadataExternalID(validMeta), Status: "in_progress"}, validMeta, run))
	assert.Error(t, ValidateMetadataTransport(GitHubMetadataCheck{ID: 1, Name: buildMetadataCheckName, ExternalID: MetadataExternalID(validMeta), Status: "completed", Conclusion: "neutral", HeadSHA: "other"}, validMeta, run))

	// Revision errors
	badSource := validMeta
	badSource.SourceSHA = "0000000000000000000000000000000000000000"
	assert.Error(t, ValidateMetadataRevisions(badSource, "azylman/aerial", run))
	badRun := validMeta
	badRun.RunID = 999
	assert.Error(t, ValidateMetadataRevisions(badRun, "azylman/aerial", run))
	badBranch := validMeta
	badBranch.ExecutionSHA = "1111111111111111111111111111111111111111"
	assert.Error(t, ValidateMetadataRevisions(badBranch, "azylman/aerial", run))

	// Image errors
	noRef := validMeta
	noRef.Results = []prwire.BuildResult{{Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1}}
	assert.Error(t, ValidateMetadataImages(noRef))
	badRef := validMeta
	badRef.Results = []prwire.BuildResult{{Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1, ImageRefs: []string{"docker.io/evil/img:latest"}}}
	assert.Error(t, ValidateMetadataImages(badRef))
	badDigest := validMeta
	badDigest.Results = []prwire.BuildResult{{Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1, ImageRefs: []string{"ghcr.io/azylman/aerial-eri:" + sha}, Digest: "md5:bad"}}
	assert.Error(t, ValidateMetadataImages(badDigest))

	// Final snapshot verification against per-service transport record
	rs := MetadataRecords{Snapshots: map[int]prwire.BuildMetadata{}, Results: map[string]prwire.BuildMetadata{}}
	resRec := validMeta
	resRec.Kind = prwire.BuildMetadataResult
	resRec.Results = nil
	resRec.Service = "eri"
	resRec.ImageName = "aerial-eri"
	resRec.State = "success"
	resRec.Pushed = true
	resRec.SourceAttempt = 1
	resRec.ImageRefs = []string{"ghcr.io/azylman/aerial-eri:" + sha}
	require.NoError(t, rs.Add(resRec))
	require.NoError(t, rs.Add(validMeta))
	snap, found, err := CurrentMetadataSnapshot(rs, 1)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, prwire.BuildMetadataFinal, snap.Kind)

	// Conflicting identity on Add
	conflict := validMeta
	conflict.SourceSHA = "1111111111111111111111111111111111111111"
	assert.Error(t, rs.Add(conflict))
}

func TestResolveWorkflowRunImages_ShortCircuitNonImageWorkflow(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name         string
		workflowPath string
		event        string
	}{
		{name: "dynamic codeql workflow", workflowPath: "dynamic/github-code-scanning/codeql", event: "dynamic"},
		{name: "ci yaml without event", workflowPath: ".github/workflows/ci.yml", event: ""},
		{name: "pull_request ci yaml", workflowPath: ".github/workflows/ci.yml", event: "pull_request"},
		{name: "pull_request without workflow path", workflowPath: "", event: "pull_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &metaFakeGitHub{}
			imgs, meta, gerr, err := ResolveWorkflowRunImages(context.Background(), gh, "azylman/aerial", WorkflowRunEvent{
				ID:           51827868338,
				Attempt:      1,
				HeadSHA:      sha,
				WorkflowPath: tc.workflowPath,
				Event:        tc.event,
			})
			assert.Nil(t, imgs)
			assert.Empty(t, meta.Kind)
			assert.Nil(t, gerr)
			assert.ErrorIs(t, err, ErrNotImageWorkflow)
			assert.Zero(t, gh.fetchCalls, "FetchWorkflowRun must not be called for non-image workflows")
		})
	}
}

func TestResolveWorkflowRunImages_PendingVsTerminalConclusion(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	baseRun := MetadataWorkflowRun{
		ID:           42,
		RunNumber:    7,
		RunAttempt:   1,
		Path:         ".github/workflows/docker-publish.yml",
		Event:        "push",
		HeadSHA:      sha,
		HeadBranch:   "main",
		RepoFullName: "azylman/aerial",
	}
	tests := []struct {
		name        string
		runAttempt  int
		evAttempt   int
		headSHA     string
		status      string
		conclusion  string
		wantPending bool
		wantErrSub  string
	}{
		{name: "in_progress lag is pending", runAttempt: 1, evAttempt: 1, headSHA: sha, status: "in_progress", conclusion: "", wantPending: true, wantErrSub: "in_progress/"},
		{name: "queued lag is pending", runAttempt: 1, evAttempt: 1, headSHA: sha, status: "queued", conclusion: "", wantPending: true, wantErrSub: "queued/"},
		{name: "older attempt lag is pending", runAttempt: 1, evAttempt: 2, headSHA: sha, status: "completed", conclusion: "failure", wantPending: true, wantErrSub: "attempt 1/2"},
		{name: "completed failure is terminal", runAttempt: 1, evAttempt: 1, headSHA: sha, status: "completed", conclusion: "failure", wantPending: false, wantErrSub: "completed/failure"},
		{name: "head sha mismatch on same attempt is terminal", runAttempt: 1, evAttempt: 1, headSHA: "1111111111111111111111111111111111111111", status: "completed", conclusion: "success", wantPending: false, wantErrSub: "disagrees with webhook"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := baseRun
			run.RunAttempt = tc.runAttempt
			run.HeadSHA = tc.headSHA
			run.Status = tc.status
			run.Conclusion = tc.conclusion
			gh := &metaFakeGitHub{run: run}
			_, _, gerr, err := ResolveWorkflowRunImages(context.Background(), gh, "azylman/aerial", WorkflowRunEvent{
				ID:           42,
				Attempt:      tc.evAttempt,
				HeadSHA:      sha,
				WorkflowPath: ".github/workflows/docker-publish.yml",
				Event:        "push",
			})
			assert.Nil(t, gerr)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErrSub)
			assert.Equal(t, tc.wantPending, errors.Is(err, ErrWorkflowRunPending))
			assert.Equal(t, 1, gh.fetchCalls)
		})
	}
}
