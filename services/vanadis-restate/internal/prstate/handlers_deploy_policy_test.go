package prstate

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

type fakeMetaGitHub struct {
	*fakeGitHub

	run        MetadataWorkflowRun
	runErr     *GitHubError
	fetchCalls int
	checks     []GitHubMetadataCheck
}

func (f *fakeMetaGitHub) FetchWorkflowRun(context.Context, string, int64) (MetadataWorkflowRun, *GitHubError) {
	f.fetchCalls++
	return f.run, f.runErr
}

func (f *fakeMetaGitHub) ListCommitCheckRuns(context.Context, string, string) ([]GitHubMetadataCheck, *GitHubError) {
	return f.checks, nil
}

func TestDeployPolicyHandlers_Terminal400Validation(t *testing.T) {
	t.Parallel()
	t.Run("PRObject HandleDeployAlert missing fields", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			ev   DeployAlertEvent
		}{
			{name: "missing repo", ev: DeployAlertEvent{PRNumber: 101, Event: "sync_success"}},
			{name: "missing pr", ev: DeployAlertEvent{Repo: "azylman/aerial", Event: "sync_success"}},
			{name: "missing event", ev: DeployAlertEvent{Repo: "azylman/aerial", PRNumber: 101}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				mc := mocks.NewMockContext(t)
				err := NewPRObjectService().HandleDeployAlert(restate.WithMockContext(mc), tc.ev)
				require.Error(t, err)
				assert.True(t, restate.IsTerminalError(err))
				assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
			})
		}
	})

	t.Run("PRObject HandleMainWorkflowRun missing fields", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			ev   MainWorkflowRunEvent
		}{
			{name: "missing repo", ev: MainWorkflowRunEvent{PRNumber: 101, HeadSHA: "abc"}},
			{name: "missing pr", ev: MainWorkflowRunEvent{Repo: "azylman/aerial", HeadSHA: "abc"}},
			{name: "zero sha", ev: MainWorkflowRunEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "0000000"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				mc := mocks.NewMockContext(t)
				err := NewPRObjectService().HandleMainWorkflowRun(restate.WithMockContext(mc), tc.ev)
				require.Error(t, err)
				assert.True(t, restate.IsTerminalError(err))
				assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
			})
		}
	})

	t.Run("PRObject HandleBuildMetadataRefresh missing fields", func(t *testing.T) {
		t.Parallel()
		mc := mocks.NewMockContext(t)
		err := NewPRObjectService().HandleBuildMetadataRefresh(restate.WithMockContext(mc), BuildMetadataRefreshEvent{Repo: "azylman/aerial", PRNumber: 101})
		require.Error(t, err)
		assert.True(t, restate.IsTerminalError(err))
		assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
	})

	t.Run("RepoObject HandleDeployAlertBySHA missing fields", func(t *testing.T) {
		t.Parallel()
		mc := mocks.NewMockContext(t)
		err := NewRepoObjectService().HandleDeployAlertBySHA(restate.WithMockContext(mc), DeployAlertEvent{Repo: "azylman/aerial"})
		require.Error(t, err)
		assert.True(t, restate.IsTerminalError(err))
		assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
	})

	t.Run("RepoObject HandleMainWorkflowRunBySHA missing fields", func(t *testing.T) {
		t.Parallel()
		mc := mocks.NewMockContext(t)
		err := NewRepoObjectService().HandleMainWorkflowRunBySHA(restate.WithMockContext(mc), MainWorkflowRunEvent{Repo: "azylman/aerial"})
		require.Error(t, err)
		assert.True(t, restate.IsTerminalError(err))
		assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
	})
}

func TestPRObjectService_HandleDeployAlert_DeferAndDirect(t *testing.T) {
	t.Parallel()
	t.Run("untracked kustomization alert forwards untracked reconcile", func(t *testing.T) {
		t.Parallel()
		mc, rec := newStateMock[*PRState](t, nil)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial"}}}
		err := NewPRObjectService().WithKube(kube).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:      "deploy_started",
			SourceKind: "Kustomization",
			Repo:       "azylman/other-repo",
			PRNumber:   42,
			CommitSHA:  "abc123",
		})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.RepoHandlerUntrackedReconcile, sends[0].method)
	})

	t.Run("tracked PR sync_success defers to kustomization rollout and arms poll", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: []FluxKustomizationRef{{Namespace: "flux-system", Name: "core"}}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:     "sync_success",
			Repo:      "azylman/other-repo",
			PRNumber:  101,
			CommitSHA: "m1",
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
		assert.True(t, rec.saved.RolloutPollActive)
		assert.Equal(t, uint64(1), rec.saved.RolloutPollSeq)
	})
}

func TestPRObjectService_HandleMainWorkflowRun_Attempt1RerunAndLaterFailure(t *testing.T) {
	t.Parallel()
	t.Run("attempt 1 failure sends RepoObject.HandleWorkflowRerun", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		err := NewPRObjectService().HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowName: "Build Images",
			Status:       "completed",
			Conclusion:   "failure",
			RunID:        99,
			RunAttempt:   1,
			DefaultOwner: true,
		})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.RepoHandlerWorkflowRerun, sends[0].method)
	})

	t.Run("attempt 2 failure marks deploy_failed and publishes fact", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowName: "Build Images",
			Status:       "completed",
			Conclusion:   "failure",
			RunID:        99,
			RunAttempt:   2,
			DefaultOwner: true,
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeployFailed, rec.saved.Status)
	})
}

func TestRepoObjectService_BySHA_HitAndHold(t *testing.T) {
	t.Parallel()
	t.Run("HandleDeployAlertBySHA forwards on index hit", func(t *testing.T) {
		t.Parallel()
		st := NewRepoState("azylman/aerial")
		st.ApplyPRIndex(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Lifecycle: IndexMerged})
		mc, rec := newStateMock(t, st)
		err := NewRepoObjectService().HandleDeployAlertBySHA(restate.WithMockContext(mc), DeployAlertEvent{
			Event:     "sync_success",
			Repo:      "azylman/aerial",
			CommitSHA: "m1",
		})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.PRHandlerDeployAlert, sends[0].method)
	})

	t.Run("HandleMainWorkflowRunBySHA holds on miss and schedules expiry", func(t *testing.T) {
		t.Parallel()
		st := NewRepoState("azylman/aerial")
		mc, rec := newStateMock(t, st)
		err := NewRepoObjectService().HandleMainWorkflowRunBySHA(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:    "azylman/aerial",
			HeadSHA: "unknown123",
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		require.Len(t, rec.saved.Held, 1)
		assert.NotNil(t, rec.saved.Held[0].MainWorkflowRun)
	})
}

func TestPRObjectService_HandleDeployAlert_DirectOutcomes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		event      string
		jobName    string
		expected   []string
		wantSaved  bool
		wantStatus string
		wantFact   string
	}{
		{name: "deploy_started records job", event: "deploy_started", jobName: "eri", expected: []string{"eri"}, wantSaved: true, wantStatus: RegistryStatusDeploying, wantFact: "deploy_started"},
		{name: "deploy_success marks deployed", event: "deploy_success", jobName: "git-sync", wantSaved: true, wantStatus: RegistryStatusMerged, wantFact: "deploy_success"},
		{name: "deploy_failed marks failed", event: "deploy_failed", wantSaved: true, wantStatus: RegistryStatusDeployFailed, wantFact: "deploy_failed"},
		{name: "sync_success with expected jobs stays merged", event: "sync_success", expected: []string{"eri"}, wantSaved: true, wantStatus: RegistryStatusMerged, wantFact: "sync_success"},
		{name: "sync_failed publishes fact", event: "sync_failed", wantSaved: true, wantStatus: RegistryStatusMerged, wantFact: "sync_failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
			seed.Repo = "azylman/other-repo"
			seed.TargetID = "123456789012345678"
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			pub := &fakeFactPublisher{}
			err := NewPRObjectService().WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
				Event:        tc.event,
				Repo:         "azylman/other-repo",
				PRNumber:     101,
				CommitSHA:    "m1",
				JobName:      tc.jobName,
				ExpectedJobs: tc.expected,
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantSaved, rec.saved != nil)
			assert.Equal(t, tc.wantStatus, rec.saved.Status)
			published := pub.Calls()
			require.Len(t, published, 1)
			assert.Equal(t, tc.wantFact, published[0].fact.Event)
		})
	}
}

func TestPRObjectService_HandleMainWorkflowRun_ReleaseWorkflowAndNoDeploy(t *testing.T) {
	t.Parallel()
	t.Run("release workflow in_progress starts deploying", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowPath: ".github/workflows/desktop-macos-release.yml",
			Status:       "in_progress",
			DefaultOwner: true,
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
		assert.Contains(t, rec.saved.ReleaseWorkflows, "desktop-macos-release")
	})

	t.Run("release workflow success completes deploy", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"desktop-macos-release"}
		seed.ReleaseWorkflows = []string{"desktop-macos-release"}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowPath: ".github/workflows/desktop-macos-release.yml",
			Status:       "completed",
			Conclusion:   "success",
			DefaultOwner: true,
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Contains(t, rec.saved.CompletedReleaseWorkflows, "desktop-macos-release")
	})

	t.Run("resolveImagesWorkloadsAndNames extracts workload names", func(t *testing.T) {
		t.Parallel()
		names, workloads := resolveImagesWorkloadsAndNames([]string{"ghcr.io/azylman/aerial-eri:sha123"})
		assert.Equal(t, []string{"aerial-eri"}, names)
		assert.Equal(t, []string{"eri"}, workloads)
	})

	t.Run("completeNoDeploy completes with git-merge deploy_success", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		NewPRObjectService().WithFactPublisher(pub).completeNoDeploy(restate.WithMockContext(mc), seed, "m1", journalNow(restate.WithMockContext(mc)))
		require.NotNil(t, rec.saved)
		published := pub.Calls()
		require.Len(t, published, 1)
		assert.Equal(t, "deploy_success", published[0].fact.Event)
		assert.Equal(t, jobGitMerge, published[0].fact.JobName)
	})

	t.Run("HandleBuildMetadataRefresh ignores non-metadata workflow and handles nil github", func(t *testing.T) {
		t.Parallel()
		mc := newStateMockContext[*PRState](t, nil)
		err := NewPRObjectService().HandleBuildMetadataRefresh(restate.WithMockContext(mc), BuildMetadataRefreshEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "h1",
			WorkflowPath: ".github/workflows/other.yml",
			RunID:        55,
		})
		require.NoError(t, err)
	})

	t.Run("HandleBuildMetadataRefresh fetches workflow run and handles github error", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "", RegistryStatusOpen, TerminalNone)
		mc := newStateMockContext(t, seed)
		stubRun(mc, true)
		gh := &fakeGitHub{}
		err := NewPRObjectService().WithGitHub(gh).HandleBuildMetadataRefresh(restate.WithMockContext(mc), BuildMetadataRefreshEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "h1",
			WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
			Event:        "push",
			RunID:        55,
			RunAttempt:   1,
		})
		require.NoError(t, err)
	})
}

func TestPRObjectService_HandleMainWorkflowRun_ReleaseWorkflowCancelled(t *testing.T) {
	t.Parallel()
	t.Run("cancelled local-vm-image release workflow completes deploy when kustomizations are done", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"core", "local-vm-image"}
		seed.ReleaseWorkflows = []string{"local-vm-image"}
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		seed.DeployedKustomizations = []string{"core"}
		seed.DeployedJobs = []string{"core"}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowPath: ".github/workflows/local-vm-image.yml",
			Status:       "completed",
			Conclusion:   "cancelled",
			DefaultOwner: true,
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Contains(t, rec.saved.CompletedReleaseWorkflows, "local-vm-image")
		assert.Contains(t, rec.saved.DeployedJobs, "local-vm-image")
		assert.Equal(t, RegistryStatusDeployed, rec.saved.Status)
		published := pub.Calls()
		events := make([]string, 0, len(published))
		for _, c := range published {
			events = append(events, c.fact.Event)
		}
		assert.Contains(t, events, "rollout_updated")
		assert.Contains(t, events, "deploy_success")
	})

	t.Run("cancelled non-release workflow is a no-op", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"ci"}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      "m1",
			WorkflowPath: ".github/workflows/ci.yml",
			Status:       "completed",
			Conclusion:   "cancelled",
			DefaultOwner: true,
		})
		require.NoError(t, err)
		assert.Nil(t, rec.saved)
		assert.Empty(t, pub.Calls())
	})
}

func TestPRObjectService_HandleMainWorkflowRun_ImagePromotionAndRefresh(t *testing.T) {
	t.Parallel()
	t.Run("HandleMainWorkflowRun success promotes resolved images and records build metadata", func(t *testing.T) {
		t.Parallel()
		const sha40 = "0123456789abcdef0123456789abcdef01234567"
		const digest64 = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		meta := prwire.BuildMetadata{
			Version:      1,
			Kind:         prwire.BuildMetadataFinal,
			Repository:   "azylman/aerial",
			WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
			RunID:        77,
			RunNumber:    10,
			RunAttempt:   1,
			Event:        "push",
			SourceSHA:    sha40,
			ExecutionSHA: sha40,
			Selected:     []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
			Results: []prwire.BuildResult{{
				Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1,
				ImageRefs: []string{"ghcr.io/azylman/aerial-eri:" + sha40}, Digest: digest64,
			}},
		}
		rawMeta, err := json.Marshal(meta)
		require.NoError(t, err)
		gh := &fakeMetaGitHub{
			fakeGitHub: &fakeGitHub{},
			run: MetadataWorkflowRun{
				ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
				Path: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "success",
				RepoFullName: "azylman/aerial",
			},
			checks: []GitHubMetadataCheck{{
				ID: 100, AppID: BuildMetadataActionsAppID, ExternalID: MetadataExternalID(meta),
				HeadSHA: sha40, OutputText: string(rawMeta), Name: buildMetadataCheckName, Status: "completed", Conclusion: "neutral",
			}},
		}
		seed := svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged)
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{imageKusts: []FluxKustomizationRef{{Namespace: "flux-system", Name: "core"}}}
		err = NewPRObjectService().WithGitHub(gh).WithKube(kube).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:         "azylman/aerial",
			PRNumber:     101,
			HeadSHA:      sha40,
			WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
			Status:       "completed",
			Conclusion:   "success",
			RunID:        77,
			RunAttempt:   1,
			DefaultOwner: true,
		})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.RepoHandlerImagePromotion, sends[0].method)

		// Also exercise HandleBuildMetadataRefresh with valid metadata and CheckUpdatedFact.
		seed2 := svcRow(sha40, sha40, RegistryStatusOpen, TerminalNone)
		mc2, rec2 := newStateMock(t, seed2)
		stubRun(mc2, true)
		fact := prwire.PRLifecycleEvent{Event: "check_updated", Repo: "azylman/aerial", PRNumber: 101, HeadSHA: sha40}
		err = NewPRObjectService().WithGitHub(gh).WithFactPublisher(&fakeFactPublisher{}).HandleBuildMetadataRefresh(restate.WithMockContext(mc2), BuildMetadataRefreshEvent{
			Repo: "azylman/aerial", PRNumber: 101, HeadSHA: sha40,
			WorkflowPath: MetadataWorkflowPath("azylman/aerial"), Event: "push", RunID: 77, RunAttempt: 1,
			CheckUpdatedFact: &fact,
		})
		require.NoError(t, err)
		require.NotNil(t, rec2.saved)
		assert.NotNil(t, rec2.saved.BuildMetadata)
		assert.True(t, seed.isWaitingForImageBuild())
	})

	t.Run("HandleMainWorkflowRun failure to fetch run arms deploy failure deadline after retry exhaustion", func(t *testing.T) {
		t.Parallel()
		gh := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, runErr: &GitHubError{Status: 500, Message: "github down"}}
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		err := NewPRObjectService().WithGitHub(gh).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1",
			WorkflowPath: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "success",
			RunID: 77, RunAttempt: 1, ResolveAttempt: maxWorkflowResolveRetries, DefaultOwner: true,
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.NotNil(t, rec.saved.PendingDeployFailure)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.PRHandlerDeployFailureDeadline, sends[0].method)
	})

	t.Run("HandleMainWorkflowRunBySHA forwards on hit and ReplayHeld replays held deploy alert and workflow run", func(t *testing.T) {
		t.Parallel()
		st := NewRepoState("azylman/aerial")
		st.ApplyPRIndex(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Branch: "feat/x", Lifecycle: IndexMerged})
		mc, rec := newStateMock(t, st)
		err := NewRepoObjectService().HandleMainWorkflowRunBySHA(restate.WithMockContext(mc), MainWorkflowRunEvent{
			Repo:    "azylman/aerial",
			HeadSHA: "m1",
		})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.PRHandlerMainWorkflowRun, sends[0].method)

		// ReplayHeld with held DeployAlert and MainWorkflowRun
		st2 := NewRepoState("azylman/aerial")
		st2.HoldSHAEvent(shaKindDeployAlert, SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: prwire.PRHandlerDeployAlert})
		st2.Held[0].DeployAlert = &DeployAlertEvent{Event: "sync_success", Repo: "azylman/aerial", CommitSHA: "m2"}
		st2.HoldSHAEvent(shaKindMainWorkflowRun, SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: prwire.PRHandlerMainWorkflowRun})
		st2.Held[1].MainWorkflowRun = &MainWorkflowRunEvent{Repo: "azylman/aerial", HeadSHA: "m2"}
		st2.ApplyPRIndex(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 102, MergeSHA: "m2", Branch: "feat/y", Lifecycle: IndexMerged})
		mc2, rec2 := newStateMock(t, st2)
		mc2.On("Key").Return("azylman/aerial").Maybe()
		require.NoError(t, NewRepoObjectService().HandleHeldReplay(restate.WithMockContext(mc2), HeldReplayRequest{SHA: "m2"}))
		assert.Len(t, rec2.sends.snapshot(), 2)
	})
}

func TestPRObjectService_HandleDeployAlert_TrackedAndWaiting(t *testing.T) {
	t.Parallel()
	seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
	seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}
	mc, rec := newStateMock(t, seed)
	stubRun(mc, true)
	err := NewPRObjectService().HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
		Event: "deploy_success", SourceKind: "Kustomization", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "m1",
	})
	require.NoError(t, err)
	assert.Empty(t, rec.sends.snapshot())

	seedWait := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	seedWait.TargetID = "123456789012345678"
	mcWait, recWait := newStateMock(t, seedWait)
	stubRun(mcWait, true)
	err = NewPRObjectService().WithKube(&fakeKube{}).WithFactPublisher(&fakeFactPublisher{}).HandleDeployAlert(restate.WithMockContext(mcWait), DeployAlertEvent{
		Event: "deploy_started", SourceKind: "Kustomization", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "m1", JobName: "core",
	})
	require.NoError(t, err)
	assert.Empty(t, recWait.sends.snapshot())

	mcWait2 := newStateMockContext(t, seedWait)
	stubRun(mcWait2, true)
	err = NewPRObjectService().WithKube(&fakeKube{}).WithFactPublisher(&fakeFactPublisher{}).HandleDeployAlert(restate.WithMockContext(mcWait2), DeployAlertEvent{
		Event: "deploy_success", SourceKind: "Kustomization", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "m1", JobName: "core",
	})
	require.NoError(t, err)
}

func TestDeployPolicy_StaleAttemptAndRateLimit(t *testing.T) {
	t.Parallel()
	job, ok := releaseWorkflowJobName("azylman/aerial", ".github/workflows/local-vm-image.yml")
	assert.True(t, ok)
	assert.Equal(t, "local-vm-image", job)
	_, ok = releaseWorkflowJobName("azylman/other", ".github/workflows/local-vm-image.yml")
	assert.False(t, ok)
	assert.Equal(t, DefaultRolloutPollInterval, (&PRObjectService{}).pollInterval())

	// HandleDeployAlertBySHA miss holds event.
	st := NewRepoState("azylman/aerial")
	mc, rec := newStateMock(t, st)
	require.NoError(t, NewRepoObjectService().HandleDeployAlertBySHA(restate.WithMockContext(mc), DeployAlertEvent{
		Event: "sync_success", Repo: "azylman/aerial", CommitSHA: "miss1",
	}))
	require.NotNil(t, rec.saved)
	assert.Len(t, rec.saved.Held, 1)

	// HandleBuildMetadataRefresh supersedes stale attempt and handles github error.
	seed := svcRow("h1", "m1", RegistryStatusOpen, TerminalNone)
	mcStale := newStateMockContext(t, seed)
	stubRun(mcStale, true)
	ghStale := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, run: MetadataWorkflowRun{ID: 77, RunAttempt: 3}}
	require.NoError(t, NewPRObjectService().WithGitHub(ghStale).HandleBuildMetadataRefresh(restate.WithMockContext(mcStale), BuildMetadataRefreshEvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1",
		WorkflowPath: MetadataWorkflowPath("azylman/aerial"), Event: "push", RunID: 77, RunAttempt: 1,
	}))

	mcErr := newStateMockContext(t, seed)
	stubRun(mcErr, true)
	ghErr := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, runErr: &GitHubError{Status: 429, RateLimited: true, Message: "rate limit"}}
	require.NoError(t, NewPRObjectService().WithGitHub(ghErr).HandleBuildMetadataRefresh(restate.WithMockContext(mcErr), BuildMetadataRefreshEvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1",
		WorkflowPath: MetadataWorkflowPath("azylman/aerial"), Event: "push", RunID: 77, RunAttempt: 1,
	}))

	// Rate-limited resolveAndPromoteWorkflowImages does not arm deploy failure.
	seedMerged := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	mcRL, recRL := newStateMock(t, seedMerged)
	stubRun(mcRL, true)
	require.NoError(t, NewPRObjectService().WithGitHub(ghErr).HandleMainWorkflowRun(restate.WithMockContext(mcRL), MainWorkflowRunEvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1",
		WorkflowPath: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "success",
		RunID: 77, RunAttempt: 1, DefaultOwner: true,
	}))
	assert.Nil(t, recRL.saved)
}

func TestPRObjectService_HandleMainWorkflowRun_NoOpAndDiscoveryFallback(t *testing.T) {
	t.Parallel()
	seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	seed.TargetID = "123456789012345678"

	// Non-default owner, non-completed status, and gate aggregator failure are no-ops.
	for _, ev := range []MainWorkflowRunEvent{
		{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", DefaultOwner: false},
		{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", Status: "queued", DefaultOwner: true},
		{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", WorkflowName: "ci-gate", Status: "completed", Conclusion: "failure", DefaultOwner: true},
	} {
		mc := newStateMockContext(t, seed)
		stubRun(mc, true)
		require.NoError(t, NewPRObjectService().HandleMainWorkflowRun(restate.WithMockContext(mc), ev))
	}

	// DiscoverImageKustomizations error returns cleanly without promoting.
	const sha40 = "0123456789abcdef0123456789abcdef01234567"
	const digest64 = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	meta := prwire.BuildMetadata{
		Version: 1, Kind: prwire.BuildMetadataFinal, Repository: "azylman/aerial",
		WorkflowPath: MetadataWorkflowPath("azylman/aerial"), RunID: 77, RunNumber: 10, RunAttempt: 1,
		Event: "push", SourceSHA: sha40, ExecutionSHA: sha40,
		Selected: []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
		Results: []prwire.BuildResult{{
			Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1,
			ImageRefs: []string{"ghcr.io/azylman/aerial-eri:" + sha40}, Digest: digest64,
		}},
	}
	rawMeta, err := json.Marshal(meta)
	require.NoError(t, err)
	gh := &fakeMetaGitHub{
		fakeGitHub: &fakeGitHub{},
		run: MetadataWorkflowRun{
			ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
			Path: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "success", RepoFullName: "azylman/aerial",
		},
		checks: []GitHubMetadataCheck{{
			ID: 100, AppID: BuildMetadataActionsAppID, ExternalID: MetadataExternalID(meta),
			HeadSHA: sha40, OutputText: string(rawMeta), Name: buildMetadataCheckName, Status: "completed", Conclusion: "neutral",
		}},
	}
	mcErr, recErr := newStateMock(t, svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged))
	stubRun(mcErr, true)
	require.NoError(t, NewPRObjectService().WithGitHub(gh).WithKube(&fakeKube{discoverErr: errKubeDown}).HandleMainWorkflowRun(restate.WithMockContext(mcErr), MainWorkflowRunEvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: sha40, WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
		Status: "completed", Conclusion: "success", RunID: 77, RunAttempt: 1, DefaultOwner: true,
	}))
	assert.Empty(t, recErr.sends.snapshot())

	// Zero image kustomizations promotes and falls through to completeNoDeploy.
	mcNoKust, recNoKust := newStateMock(t, svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged))
	stubRun(mcNoKust, true)
	require.NoError(t, NewPRObjectService().WithGitHub(gh).WithKube(&fakeKube{}).WithFactPublisher(&fakeFactPublisher{}).HandleMainWorkflowRun(restate.WithMockContext(mcNoKust), MainWorkflowRunEvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: sha40, WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
		Status: "completed", Conclusion: "success", RunID: 77, RunAttempt: 1, DefaultOwner: true,
	}))
	require.NotEmpty(t, recNoKust.sends.snapshot())
	assert.Equal(t, prwire.RepoHandlerImagePromotion, recNoKust.sends.snapshot()[0].method)
}

func TestPRObjectService_HandleDeployAlert_WaitingGuardsAndNoDeploySkip(t *testing.T) {
	t.Parallel()
	stDeployed := svcRow("h1", "m1", RegistryStatusDeployed, TerminalMerged)
	assert.False(t, stDeployed.isWaitingForImageBuild())
	stStarted := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	stStarted.StartedJobs = []string{"eri"}
	assert.False(t, stStarted.isWaitingForImageBuild())

	// completeNoDeploy returns early when expected jobs already exist.
	stExp := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
	stExp.Jobs = []string{"eri"}
	mc, rec := newStateMock(t, stExp)
	stubRun(mc, true)
	NewPRObjectService().completeNoDeploy(restate.WithMockContext(mc), stExp, "m1", journalNow(restate.WithMockContext(mc)))
	assert.Nil(t, rec.saved)

	// HandleDeployAlert with sync_success and existing expected jobs emits sync_success.
	stExp2 := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
	stExp2.Repo = "azylman/other-repo"
	stExp2.Jobs = []string{"eri"}
	stExp2.TargetID = "123456789012345678"
	mc2 := newStateMockContext(t, stExp2)
	stubRun(mc2, true)
	require.NoError(t, NewPRObjectService().WithFactPublisher(&fakeFactPublisher{}).HandleDeployAlert(restate.WithMockContext(mc2), DeployAlertEvent{
		Event: "sync_success", Repo: "azylman/other-repo", PRNumber: 101, CommitSHA: "m1",
	}))

	// Stale PR-phase final empty BuildMetadata keeps isWaitingForImageBuild true
	// and causes HandleDeployAlert(sync_success) for a non-k8s PR in azylman/aerial
	// to emit sync_success rather than premature deploy_success.
	stStale := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	stStale.TargetID = "123456789012345678"
	stStale.BuildMetadata = &BuildMetadata{
		Repository:   "azylman/aerial",
		Kind:         prwire.BuildMetadataFinal,
		Event:        "pull_request",
		WorkflowPath: ".github/workflows/ci.yml",
		SourceSHA:    "h1",
		ExecutionSHA: "h1",
	}
	assert.True(t, stStale.isWaitingForImageBuild())
	mcStale, recStale := newStateMock(t, stStale)
	stubRun(mcStale, true)
	pubStale := &fakeFactPublisher{}
	ghStale := &stubReadGitHub{prFiles: []string{"docs/guide.md"}}
	require.NoError(t, NewPRObjectService().WithKube(&fakeKube{}).WithGitHub(ghStale).WithFactPublisher(pubStale).HandleDeployAlert(restate.WithMockContext(mcStale), DeployAlertEvent{
		Event: "sync_success", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "m1",
	}))
	require.NotNil(t, recStale.saved)
	assert.Equal(t, RegistryStatusMerged, recStale.saved.Status)
	calls := pubStale.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, "sync_success", calls[0].fact.Event)
}

func TestPRState_IsWaitingForImageBuild_MetadataFencing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		headSHA  string
		mergeSHA string
		meta     *BuildMetadata
		want     bool
	}{
		{
			name:     "stale PR-phase final empty metadata with HeadSHA != MergeSHA stays waiting",
			headSHA:  "h1",
			mergeSHA: "m1",
			meta: &BuildMetadata{
				Repository:   "azylman/aerial",
				Kind:         prwire.BuildMetadataFinal,
				Event:        "pull_request",
				WorkflowPath: ".github/workflows/ci.yml",
				SourceSHA:    "h1",
				ExecutionSHA: "h1",
			},
			want: true,
		},
		{
			name:     "fast-forward merge with PR-phase ci.yml final empty metadata stays waiting",
			headSHA:  "m1",
			mergeSHA: "m1",
			meta: &BuildMetadata{
				Repository:   "azylman/aerial",
				Kind:         prwire.BuildMetadataFinal,
				Event:        "pull_request",
				WorkflowPath: ".github/workflows/ci.yml",
				SourceSHA:    "m1",
				ExecutionSHA: "m1",
			},
			want: true,
		},
		{
			name:     "main push docker-publish final empty metadata matching MergeSHA clears wait",
			headSHA:  "h1",
			mergeSHA: "m1",
			meta: &BuildMetadata{
				Repository:   "azylman/aerial",
				Kind:         prwire.BuildMetadataFinal,
				Event:        "push",
				WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
				SourceSHA:    "m1",
				ExecutionSHA: "m1",
			},
			want: false,
		},
		{
			name:     "main push docker-publish final metadata with selected images stays waiting",
			headSHA:  "h1",
			mergeSHA: "m1",
			meta: &BuildMetadata{
				Repository:   "azylman/aerial",
				Kind:         prwire.BuildMetadataFinal,
				Event:        "push",
				WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
				SourceSHA:    "m1",
				ExecutionSHA: "m1",
				Selected:     []BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
			},
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := svcRow(tc.headSHA, tc.mergeSHA, RegistryStatusMerged, TerminalMerged)
			st.BuildMetadata = tc.meta
			assert.Equal(t, tc.want, st.isWaitingForImageBuild())
		})
	}
}

func TestRepoHandlers_ReplayHeld_UnsupportedRawSenderReturnsError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		ev   HeldSHAEvent
	}{
		{name: "deploy alert", ev: HeldSHAEvent{Kind: shaKindDeployAlert, Event: SHAEvent{Repo: "azylman/aerial", SHA: "m1"}, DeployAlert: &DeployAlertEvent{Event: "sync_success"}}},
		{name: "main workflow run", ev: HeldSHAEvent{Kind: shaKindMainWorkflowRun, Event: SHAEvent{Repo: "azylman/aerial", SHA: "m1"}, MainWorkflowRun: &MainWorkflowRunEvent{Repo: "azylman/aerial", HeadSHA: "m1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := testRepoHandlers(t, NewMemRepoStore(), noopPRSender{}, noopSelfScheduler{})
			err := h.replayOneHeld(t.Context(), NewRepoState("azylman/aerial"), "azylman/aerial", SHAIndexEntry{PRNumber: 101}, tc.ev)
			require.Error(t, err)
		})
	}
}

func TestPRObjectService_ScopeKustomizationsByPRChangedFiles(t *testing.T) {
	t.Parallel()
	allKusts := []FluxKustomizationRef{
		{Namespace: "flux-system", Name: "aerial", Path: "./k8s"},
		{Namespace: "flux-system", Name: "prospera", Path: "./k8s/addons/prospera"},
	}

	t.Run("non-k8s PR suppresses irrelevant kustomization alert", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: allKusts}
		gh := &stubReadGitHub{prFiles: []string{"apps/desktop/index.ts", "docs/guide.md"}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithGitHub(gh).WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:      deployEventSuccess,
			SourceKind: deploySourceKustomization,
			Repo:       "azylman/other-repo",
			PRNumber:   101,
			CommitSHA:  "m1",
			TargetID:   "123456789012345678",
		})
		require.NoError(t, err)
		assert.Nil(t, rec.saved)
		assert.Empty(t, rec.sends.snapshot())
	})

	t.Run("non-k8s PR does not defer sync_success to kustomizations", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: allKusts}
		gh := &stubReadGitHub{prFiles: []string{"apps/desktop/index.ts"}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithGitHub(gh).WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:     "sync_success",
			Repo:      "azylman/other-repo",
			PRNumber:  101,
			CommitSHA: "m1",
			TargetID:  "123456789012345678",
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Empty(t, rec.saved.KustomizationRequests)
		assert.False(t, rec.saved.RolloutPollActive)
	})

	t.Run("k8s/addons/prospera PR tracks only matching kustomizations", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: []FluxKustomizationRef{
			{Namespace: "flux-system", Name: "prospera", Path: "./k8s/addons/prospera"},
			{Namespace: "flux-system", Name: "other", Path: "./k8s/addons/other"},
		}}
		gh := &stubReadGitHub{prFiles: []string{"k8s/addons/prospera/service.yaml"}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithGitHub(gh).WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:     "sync_success",
			Repo:      "azylman/other-repo",
			PRNumber:  101,
			CommitSHA: "m1",
			TargetID:  "123456789012345678",
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
		require.Len(t, rec.saved.KustomizationRequests, 1)
		assert.Contains(t, rec.saved.KustomizationRequests, "prospera")
	})

	t.Run("fail open to all repo kustomizations when ListPRChangedFiles errors", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
		seed.Repo = "azylman/other-repo"
		seed.TargetID = "123456789012345678"
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{repoKusts: allKusts}
		gh := &stubReadGitHub{readErr: errGHServer}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithGitHub(gh).WithFactPublisher(pub).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
			Event:     "sync_success",
			Repo:      "azylman/other-repo",
			PRNumber:  101,
			CommitSHA: "m1",
			TargetID:  "123456789012345678",
		})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
		require.Len(t, rec.saved.KustomizationRequests, 2)
	})
}

func TestPRObjectService_HandleMerged_ConfigOnlyRolloutPoll(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		repo           string
		repoKusts      []FluxKustomizationRef
		withKube       bool
		wantStatus     string
		wantKustNames  []string
		wantPollArmed  bool
		wantReconciled bool
	}{
		{
			name:           "config-only repo with matching kustomization arms rollout poll",
			repo:           "azylman/aerial-config",
			repoKusts:      []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial-config", Path: "./k8s"}},
			withKube:       true,
			wantStatus:     RegistryStatusDeploying,
			wantKustNames:  []string{"aerial-config"},
			wantPollArmed:  true,
			wantReconciled: true,
		},
		{
			name:           "image-building repo does not proactively arm rollout poll",
			repo:           "azylman/aerial",
			repoKusts:      []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial", Path: "./k8s"}},
			withKube:       true,
			wantStatus:     RegistryStatusMerged,
			wantKustNames:  nil,
			wantPollArmed:  false,
			wantReconciled: false,
		},
		{
			name:           "config-only repo with no matching kustomizations stays merged",
			repo:           "azylman/aerial-config",
			repoKusts:      nil,
			withKube:       true,
			wantStatus:     RegistryStatusMerged,
			wantKustNames:  nil,
			wantPollArmed:  false,
			wantReconciled: false,
		},
		{
			name:           "config-only repo with nil kube stays merged",
			repo:           "azylman/aerial-config",
			repoKusts:      nil,
			withKube:       false,
			wantStatus:     RegistryStatusMerged,
			wantKustNames:  nil,
			wantPollArmed:  false,
			wantReconciled: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", "", RegistryStatusOpen, TerminalNone)
			seed.Repo = tc.repo
			seed.TargetID = "123456789012345678"
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			svc := NewPRObjectService().WithFactPublisher(&fakeFactPublisher{})
			var kube *fakeKube
			if tc.withKube {
				kube = &fakeKube{repoKusts: tc.repoKusts}
				svc = svc.WithKube(kube)
			}

			err := svc.HandleMerged(restate.WithMockContext(mc), PREvent{
				Repo:     tc.repo,
				PRNumber: 101,
				HeadSHA:  "h1",
				MergeSHA: "m1",
			})
			require.NoError(t, err)
			require.NotNil(t, rec.saved)
			assert.Equal(t, tc.wantStatus, rec.saved.Status)
			assert.Equal(t, tc.wantPollArmed, rec.saved.RolloutPollActive)
			if len(tc.wantKustNames) == 0 {
				assert.Empty(t, rec.saved.KustomizationRequests)
			} else {
				require.Len(t, rec.saved.KustomizationRequests, len(tc.wantKustNames))
				for _, name := range tc.wantKustNames {
					assert.Contains(t, rec.saved.KustomizationRequests, name)
				}
			}

			var hasPollSend bool
			for _, send := range rec.sends.snapshot() {
				if send.method == prwire.PRHandlerCheckRollout {
					hasPollSend = true
					break
				}
			}
			assert.Equal(t, tc.wantPollArmed, hasPollSend)
			if kube != nil {
				assert.Equal(t, tc.wantReconciled, len(kube.Calls()) > 0)
			}
		})
	}
}

func TestPRObjectService_HandleMerged_SubsequentDeployAlertDeferred(t *testing.T) {
	t.Parallel()
	seed := svcRow("h1", "", RegistryStatusOpen, TerminalNone)
	seed.Repo = "azylman/aerial-config"
	seed.TargetID = "123456789012345678"
	mc, rec := newStateMock(t, seed)
	stubRun(mc, true)
	kube := &fakeKube{repoKusts: []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial-config", Path: "./k8s"}}}
	pub := &fakeFactPublisher{}
	svc := NewPRObjectService().WithKube(kube).WithFactPublisher(pub)

	err := svc.HandleMerged(restate.WithMockContext(mc), PREvent{
		Repo:     "azylman/aerial-config",
		PRNumber: 101,
		HeadSHA:  "h1",
		MergeSHA: "m1",
	})
	require.NoError(t, err)
	require.NotNil(t, rec.saved)
	require.Equal(t, RegistryStatusDeploying, rec.saved.Status)
	require.True(t, rec.saved.RolloutPollActive)
	require.Len(t, rec.saved.KustomizationRequests, 1)
	reconcilesAfterMerge := len(kube.Calls())
	factsAfterMerge := len(pub.Calls())

	mc2, rec2 := newStateMock(t, rec.saved)
	stubRun(mc2, true)
	err = svc.HandleDeployAlert(restate.WithMockContext(mc2), DeployAlertEvent{
		Event:      deployEventSuccess,
		SourceKind: deploySourceKustomization,
		Repo:       "azylman/aerial-config",
		PRNumber:   101,
		CommitSHA:  "m1",
		TargetID:   "123456789012345678",
	})
	require.NoError(t, err)
	assert.Nil(t, rec2.saved)
	assert.Empty(t, rec2.sends.snapshot())
	assert.Len(t, kube.Calls(), reconcilesAfterMerge)
	assert.Len(t, pub.Calls(), factsAfterMerge)
}

func TestPRObjectService_HandleMainWorkflowRun_ShortCircuitNonImage(t *testing.T) {
	t.Parallel()
	const sha40 = "0123456789abcdef0123456789abcdef01234567"
	gh := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, runErr: &GitHubError{Status: 0, Message: "context deadline exceeded"}}
	seed := svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged)
	seed.TargetID = "123456789012345678"
	mc, rec := newStateMock(t, seed)
	stubRun(mc, true)

	err := NewPRObjectService().WithGitHub(gh).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
		Repo:         "azylman/aerial",
		PRNumber:     101,
		HeadSHA:      sha40,
		WorkflowPath: "dynamic/github-code-scanning/codeql",
		Event:        "dynamic",
		Status:       "completed",
		Conclusion:   "success",
		RunID:        51827868338,
		RunAttempt:   1,
		DefaultOwner: true,
	})
	require.NoError(t, err)
	assert.Zero(t, gh.fetchCalls)
	assert.Nil(t, rec.saved)
	assert.Empty(t, rec.sends.snapshot())
}

func TestPRObjectService_HandleMainWorkflowRun_IgnoreDynamicWorkflows(t *testing.T) {
	t.Parallel()
	const sha40 = "0123456789abcdef0123456789abcdef01234567"

	tests := []struct {
		name         string
		event        string
		workflowPath string
		status       string
		conclusion   string
		runAttempt   int
	}{
		{
			name:         "event dynamic failure attempt 1",
			event:        "dynamic",
			workflowPath: ".github/workflows/codeql.yml",
			status:       "completed",
			conclusion:   "failure",
			runAttempt:   1,
		},
		{
			name:         "event dynamic failure attempt 2",
			event:        "DYNAMIC",
			workflowPath: "",
			status:       "completed",
			conclusion:   "failure",
			runAttempt:   2,
		},
		{
			name:         "event dynamic timed_out attempt 1",
			event:        "dynamic",
			workflowPath: "",
			status:       "completed",
			conclusion:   "timed_out",
			runAttempt:   1,
		},
		{
			name:         "event dynamic timed_out attempt 2",
			event:        "dynamic",
			workflowPath: "",
			status:       "completed",
			conclusion:   "timed_out",
			runAttempt:   2,
		},
		{
			name:         "dynamic path failure attempt 1",
			event:        "push",
			workflowPath: "dynamic/github-code-scanning/codeql",
			status:       "completed",
			conclusion:   "failure",
			runAttempt:   1,
		},
		{
			name:         "dynamic path failure attempt 2",
			event:        "push",
			workflowPath: "DYNAMIC/github-code-scanning/codeql",
			status:       "completed",
			conclusion:   "failure",
			runAttempt:   2,
		},
		{
			name:         "dynamic path timed_out attempt 1",
			event:        "schedule",
			workflowPath: "dynamic/github-code-scanning/codeql",
			status:       "completed",
			conclusion:   "timed_out",
			runAttempt:   1,
		},
		{
			name:         "dynamic path timed_out attempt 2",
			event:        "schedule",
			workflowPath: "dynamic/github-code-scanning/codeql",
			status:       "completed",
			conclusion:   "timed_out",
			runAttempt:   2,
		},
		{
			name:         "dynamic path in_progress",
			event:        "dynamic",
			workflowPath: "dynamic/github-code-scanning/codeql",
			status:       "in_progress",
			conclusion:   "",
			runAttempt:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, runErr: &GitHubError{Status: 403, Message: "This workflow run cannot be retried"}}
			pub := &fakeFactPublisher{}
			seed := svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged)
			seed.TargetID = "123456789012345678"
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)

			err := NewPRObjectService().WithGitHub(gh).WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
				Repo:         "azylman/aerial",
				PRNumber:     101,
				HeadSHA:      sha40,
				WorkflowName: "CodeQL",
				WorkflowPath: tc.workflowPath,
				Event:        tc.event,
				Status:       tc.status,
				Conclusion:   tc.conclusion,
				RunID:        51827868338,
				RunAttempt:   tc.runAttempt,
				DefaultOwner: true,
			})
			require.NoError(t, err)
			assert.Zero(t, gh.fetchCalls)
			assert.Nil(t, rec.saved)
			assert.Empty(t, rec.sends.snapshot())
			assert.Empty(t, pub.Calls())
		})
	}
}

func TestPRObjectService_HandleMainWorkflowRun_TransientRetryAndRecovery(t *testing.T) {
	t.Parallel()
	const sha40 = "0123456789abcdef0123456789abcdef01234567"
	const digest64 = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	completedMeta := prwire.BuildMetadata{
		Version:      1,
		Kind:         prwire.BuildMetadataFinal,
		Repository:   "azylman/aerial",
		WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
		RunID:        77,
		RunNumber:    10,
		RunAttempt:   1,
		Event:        "push",
		SourceSHA:    sha40,
		ExecutionSHA: sha40,
		Selected:     []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
		Results: []prwire.BuildResult{{
			Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: 1,
			ImageRefs: []string{"ghcr.io/azylman/aerial-eri:" + sha40}, Digest: digest64,
		}},
	}
	completedRun := MetadataWorkflowRun{
		ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
		Path: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "success",
		RepoFullName: "azylman/aerial",
	}

	tests := []struct {
		name      string
		run       MetadataWorkflowRun
		runErr    *GitHubError
		evAttempt int
	}{
		{
			name: "in_progress lag",
			run: MetadataWorkflowRun{
				ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
				Path: MetadataWorkflowPath("azylman/aerial"), Status: "in_progress", Conclusion: "",
				RepoFullName: "azylman/aerial",
			},
			evAttempt: 1,
		},
		{
			name: "older attempt lag on rerun",
			run: MetadataWorkflowRun{
				ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
				Path: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "failure",
				RepoFullName: "azylman/aerial",
			},
			evAttempt: 2,
		},
		{
			name:      "client timeout",
			runErr:    &GitHubError{Status: 0, Message: "context deadline exceeded (Client.Timeout exceeded while awaiting headers)"},
			evAttempt: 1,
		},
		{
			name:      "502 bad gateway",
			runErr:    &GitHubError{Status: http.StatusBadGateway, Message: "bad gateway"},
			evAttempt: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged)
			seed.TargetID = "123456789012345678"
			mc1, rec1 := newStateMock(t, seed)
			stubRun(mc1, true)
			gh1 := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, run: tc.run, runErr: tc.runErr}
			ev := MainWorkflowRunEvent{
				Repo:         "azylman/aerial",
				PRNumber:     101,
				HeadSHA:      sha40,
				WorkflowPath: MetadataWorkflowPath("azylman/aerial"),
				Event:        "push",
				Status:       "completed",
				Conclusion:   "success",
				RunID:        77,
				RunAttempt:   tc.evAttempt,
				DefaultOwner: true,
			}
			require.NoError(t, NewPRObjectService().WithGitHub(gh1).HandleMainWorkflowRun(restate.WithMockContext(mc1), ev))
			assert.Nil(t, rec1.saved, "retryable error must not arm deploy failure")
			sends1 := rec1.sends.snapshot()
			require.Len(t, sends1, 1)
			assert.Equal(t, prwire.PRHandlerMainWorkflowRun, sends1[0].method)
			assert.True(t, sends1[0].delayed)
			retryEv, ok := sends1[0].input.(MainWorkflowRunEvent)
			require.True(t, ok)
			assert.Equal(t, 1, retryEv.ResolveAttempt)

			// Retry invocation succeeds once GitHub reports the matching completed/success attempt.
			attemptMeta := completedMeta
			attemptMeta.RunAttempt = tc.evAttempt
			attemptMeta.Results = []prwire.BuildResult{{
				Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true, SourceAttempt: tc.evAttempt,
				ImageRefs: []string{"ghcr.io/azylman/aerial-eri:" + sha40}, Digest: digest64,
			}}
			rawAttemptMeta, marshalErr := json.Marshal(attemptMeta)
			require.NoError(t, marshalErr)
			attemptRun := completedRun
			attemptRun.RunAttempt = tc.evAttempt
			attemptChecks := []GitHubMetadataCheck{{
				ID: 100, AppID: BuildMetadataActionsAppID, ExternalID: MetadataExternalID(attemptMeta),
				HeadSHA: sha40, OutputText: string(rawAttemptMeta), Name: buildMetadataCheckName, Status: "completed", Conclusion: "neutral",
			}}
			mc2, rec2 := newStateMock(t, seed)
			stubRun(mc2, true)
			gh2 := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, run: attemptRun, checks: attemptChecks}
			kube := &fakeKube{imageKusts: []FluxKustomizationRef{{Namespace: "flux-system", Name: "core"}}}
			require.NoError(t, NewPRObjectService().WithGitHub(gh2).WithKube(kube).HandleMainWorkflowRun(restate.WithMockContext(mc2), retryEv))
			require.NotNil(t, rec2.saved)
			assert.NotNil(t, rec2.saved.BuildMetadata)
			assert.Nil(t, rec2.saved.PendingDeployFailure)
			sends2 := rec2.sends.snapshot()
			require.Len(t, sends2, 1)
			assert.Equal(t, prwire.RepoHandlerImagePromotion, sends2[0].method)
		})
	}
}

func TestPRObjectService_HandleMainWorkflowRun_RetryExhaustionAndTerminal(t *testing.T) {
	t.Parallel()
	const sha40 = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name           string
		run            MetadataWorkflowRun
		runErr         *GitHubError
		resolveAttempt int
		wantArm        bool
	}{
		{
			name: "in_progress lag exhausted",
			run: MetadataWorkflowRun{
				ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
				Path: MetadataWorkflowPath("azylman/aerial"), Status: "in_progress",
				RepoFullName: "azylman/aerial",
			},
			resolveAttempt: maxWorkflowResolveRetries,
			wantArm:        true,
		},
		{
			name: "completed failure is immediately terminal",
			run: MetadataWorkflowRun{
				ID: 77, RunNumber: 10, RunAttempt: 1, Event: "push", HeadSHA: sha40, HeadBranch: "main",
				Path: MetadataWorkflowPath("azylman/aerial"), Status: "completed", Conclusion: "failure",
				RepoFullName: "azylman/aerial",
			},
			resolveAttempt: 0,
			wantArm:        true,
		},
		{
			name:           "http 404 is immediately terminal",
			runErr:         &GitHubError{Status: http.StatusNotFound, Message: "not found"},
			resolveAttempt: 0,
			wantArm:        true,
		},
		{
			name:           "rate limit returns without retry or deadline",
			runErr:         &GitHubError{Status: http.StatusTooManyRequests, RateLimited: true, Message: "rate limited"},
			resolveAttempt: 0,
			wantArm:        false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", sha40, RegistryStatusMerged, TerminalMerged)
			seed.TargetID = "123456789012345678"
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			gh := &fakeMetaGitHub{fakeGitHub: &fakeGitHub{}, run: tc.run, runErr: tc.runErr}
			require.NoError(t, NewPRObjectService().WithGitHub(gh).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
				Repo:           "azylman/aerial",
				PRNumber:       101,
				HeadSHA:        sha40,
				WorkflowPath:   MetadataWorkflowPath("azylman/aerial"),
				Event:          "push",
				Status:         "completed",
				Conclusion:     "success",
				RunID:          77,
				RunAttempt:     1,
				ResolveAttempt: tc.resolveAttempt,
				DefaultOwner:   true,
			}))
			if !tc.wantArm {
				assert.Nil(t, rec.saved)
				assert.Empty(t, rec.sends.snapshot())
				return
			}
			require.NotNil(t, rec.saved)
			assert.NotNil(t, rec.saved.PendingDeployFailure)
			sends := rec.sends.snapshot()
			require.Len(t, sends, 1)
			assert.Equal(t, prwire.PRHandlerDeployFailureDeadline, sends[0].method)
			assert.True(t, sends[0].delayed)
		})
	}
}

func TestWorkflowResolveRetryDelay(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 5*time.Second, workflowResolveRetryDelay(0))
	assert.Equal(t, 5*time.Second, workflowResolveRetryDelay(1))
	assert.Equal(t, 10*time.Second, workflowResolveRetryDelay(2))
	assert.Equal(t, 20*time.Second, workflowResolveRetryDelay(3))
	assert.Equal(t, 40*time.Second, workflowResolveRetryDelay(4))
	assert.Equal(t, 60*time.Second, workflowResolveRetryDelay(5))
	assert.Equal(t, 60*time.Second, workflowResolveRetryDelay(9))
}
