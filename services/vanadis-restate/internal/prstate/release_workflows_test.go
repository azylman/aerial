package prstate

import (
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestReleaseWorkflowJobName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		repo         string
		workflowPath string
		wantJob      string
		wantOK       bool
	}{
		{
			name:         "desktop macos release",
			repo:         "azylman/aerial",
			workflowPath: ".github/workflows/desktop-macos-release.yml",
			wantJob:      "desktop-macos-release",
			wantOK:       true,
		},
		{
			name:         "local vm image",
			repo:         "azylman/aerial",
			workflowPath: ".github/workflows/local-vm-image.yml",
			wantJob:      "local-vm-image",
			wantOK:       true,
		},
		{
			name:         "base images",
			repo:         "azylman/aerial",
			workflowPath: ".github/workflows/base-images.yml",
			wantJob:      "base-images",
			wantOK:       true,
		},
		{
			name:         "case insensitive repo with whitespace",
			repo:         "  AZYLMAN/AERIAL  ",
			workflowPath: " .github/workflows/base-images.yml ",
			wantJob:      "base-images",
			wantOK:       true,
		},
		{
			name:         "other repo ignored",
			repo:         "azylman/aerial-config",
			workflowPath: ".github/workflows/base-images.yml",
			wantJob:      "",
			wantOK:       false,
		},
		{
			name:         "non release workflow ignored",
			repo:         "azylman/aerial",
			workflowPath: ".github/workflows/ci.yml",
			wantJob:      "",
			wantOK:       false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := releaseWorkflowJobName(tc.repo, tc.workflowPath)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.wantJob, got)
		})
	}
}

func TestHandleMainWorkflowRun_ReleaseWorkflowStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		status       string
		workflowPath string
		wantJob      string
		wantTracked  bool
	}{
		{
			name:         "queued base-images transitions to deploying",
			status:       "queued",
			workflowPath: ".github/workflows/base-images.yml",
			wantJob:      "base-images",
			wantTracked:  true,
		},
		{
			name:         "requested desktop-macos-release transitions to deploying",
			status:       "requested",
			workflowPath: ".github/workflows/desktop-macos-release.yml",
			wantJob:      "desktop-macos-release",
			wantTracked:  true,
		},
		{
			name:         "in_progress local-vm-image transitions to deploying",
			status:       "in_progress",
			workflowPath: ".github/workflows/local-vm-image.yml",
			wantJob:      "local-vm-image",
			wantTracked:  true,
		},
		{
			name:         "non-matching workflow queued is ignored",
			status:       "queued",
			workflowPath: ".github/workflows/ci.yml",
			wantJob:      "",
			wantTracked:  false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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
				WorkflowPath: tc.workflowPath,
				Status:       tc.status,
				DefaultOwner: true,
			})
			require.NoError(t, err)
			if !tc.wantTracked {
				assert.Nil(t, rec.saved)
				assert.Empty(t, pub.calls)
				return
			}
			require.NotNil(t, rec.saved)
			assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
			assert.Contains(t, rec.saved.Jobs, tc.wantJob)
			assert.Contains(t, rec.saved.ReleaseWorkflows, tc.wantJob)
			require.Len(t, pub.calls, 1)
			assert.Equal(t, deployEventStarted, pub.calls[0].fact.Event)
			assert.Equal(t, tc.wantJob, pub.calls[0].fact.JobName)
		})
	}
}

func TestHandleMainWorkflowRun_ReleaseWorkflowCompletion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		observedWorkflows  []string
		completedWorkflows []string
		kustomizations     map[string]KustomizationRequest
		deployedKusts      []string
		workflowPath       string
		wantJob            string
		wantDeploySuccess  bool
		wantStatus         string
	}{
		{
			name:              "single base-images workflow completes PR",
			observedWorkflows: []string{"base-images"},
			workflowPath:      ".github/workflows/base-images.yml",
			wantJob:           "base-images",
			wantDeploySuccess: true,
			wantStatus:        RegistryStatusDeployed,
		},
		{
			name:              "multi-workflow holds until second completes",
			observedWorkflows: []string{"base-images", "desktop-macos-release"},
			workflowPath:      ".github/workflows/base-images.yml",
			wantJob:           "base-images",
			wantDeploySuccess: false,
			wantStatus:        RegistryStatusDeploying,
		},
		{
			name:               "multi-workflow completes when final workflow finishes",
			observedWorkflows:  []string{"base-images", "desktop-macos-release"},
			completedWorkflows: []string{"base-images"},
			workflowPath:       ".github/workflows/desktop-macos-release.yml",
			wantJob:            "desktop-macos-release",
			wantDeploySuccess:  true,
			wantStatus:         RegistryStatusDeployed,
		},
		{
			name:              "base-images alongside pending kustomization holds deploy_success",
			observedWorkflows: []string{"base-images"},
			kustomizations: map[string]KustomizationRequest{
				"aerial": {Namespace: "flux-system"},
			},
			workflowPath:      ".github/workflows/base-images.yml",
			wantJob:           "base-images",
			wantDeploySuccess: false,
			wantStatus:        RegistryStatusDeploying,
		},
		{
			name:              "base-images alongside deployed kustomization completes PR",
			observedWorkflows: []string{"base-images"},
			kustomizations: map[string]KustomizationRequest{
				"aerial": {Namespace: "flux-system"},
			},
			deployedKusts:     []string{"aerial"},
			workflowPath:      ".github/workflows/base-images.yml",
			wantJob:           "base-images",
			wantDeploySuccess: true,
			wantStatus:        RegistryStatusDeployed,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
			seed.TargetID = "123456789012345678"
			seed.ReleaseWorkflows = tc.observedWorkflows
			seed.CompletedReleaseWorkflows = tc.completedWorkflows
			seed.KustomizationRequests = tc.kustomizations
			seed.DeployedKustomizations = tc.deployedKusts
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			pub := &fakeFactPublisher{}
			err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
				Repo:         "azylman/aerial",
				PRNumber:     101,
				HeadSHA:      "m1",
				WorkflowPath: tc.workflowPath,
				Status:       "completed",
				Conclusion:   "success",
				DefaultOwner: true,
			})
			require.NoError(t, err)
			require.NotNil(t, rec.saved)
			assert.Contains(t, rec.saved.CompletedReleaseWorkflows, tc.wantJob)
			assert.Equal(t, tc.wantStatus, rec.saved.Status)
			if tc.wantDeploySuccess {
				require.Len(t, pub.calls, 2)
				assert.Equal(t, "rollout_updated", pub.calls[0].fact.Event)
				assert.Equal(t, deployEventSuccess, pub.calls[1].fact.Event)
			} else {
				require.Len(t, pub.calls, 1)
				assert.Equal(t, "rollout_updated", pub.calls[0].fact.Event)
			}
		})
	}
}

func TestHandleMainWorkflowRun_ReleaseWorkflowFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		conclusion     string
		runAttempt     int
		wantRerunSend  bool
		wantFailStatus bool
	}{
		{
			name:           "attempt 1 failure triggers rerun",
			conclusion:     "failure",
			runAttempt:     1,
			wantRerunSend:  true,
			wantFailStatus: false,
		},
		{
			name:           "attempt 2 timed_out marks deploy_failed",
			conclusion:     "timed_out",
			runAttempt:     2,
			wantRerunSend:  false,
			wantFailStatus: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
			seed.TargetID = "123456789012345678"
			seed.ReleaseWorkflows = []string{"base-images"}
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			pub := &fakeFactPublisher{}
			err := NewPRObjectService().WithFactPublisher(pub).HandleMainWorkflowRun(restate.WithMockContext(mc), MainWorkflowRunEvent{
				Repo:         "azylman/aerial",
				PRNumber:     101,
				HeadSHA:      "m1",
				WorkflowName: "Base Images",
				WorkflowPath: ".github/workflows/base-images.yml",
				Status:       "completed",
				Conclusion:   tc.conclusion,
				RunID:        555,
				RunAttempt:   tc.runAttempt,
				DefaultOwner: true,
			})
			require.NoError(t, err)
			sends := rec.sends.snapshot()
			if tc.wantRerunSend {
				require.Len(t, sends, 1)
				assert.Equal(t, prwire.RepoHandlerWorkflowRerun, sends[0].method)
				assert.Empty(t, pub.calls)
				return
			}
			assert.Empty(t, sends)
			require.NotNil(t, rec.saved)
			assert.Equal(t, RegistryStatusDeployFailed, rec.saved.Status)
			require.Len(t, pub.calls, 1)
			assert.Equal(t, deployEventFailed, pub.calls[0].fact.Event)
		})
	}
}

func TestHandleDeploySuccess_SweepHeldByIncompleteReleaseWorkflow(t *testing.T) {
	t.Parallel()
	seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
	seed.TargetID = "123456789012345678"
	seed.ReleaseWorkflows = []string{"local-vm-image"}
	seed.KustomizationRequests = map[string]KustomizationRequest{
		"aerial-core": {Namespace: "flux-system", RequestedAt: "t1"},
	}
	seed.RolloutPollActive = true

	mc, rec := newStateMock(t, seed)
	stubRun(mc, true)
	pub := &fakeFactPublisher{}
	svc := NewPRObjectService().WithFactPublisher(pub)

	dec, err := svc.HandleDeploySuccess(restate.WithMockContext(mc), PREvent{
		Event:    deployEventSuccess,
		Repo:     "azylman/aerial",
		PRNumber: 101,
		HeadSHA:  "h1",
		MergeSHA: "m1",
		JobName:  "aerial-core",
		Sweep:    true,
		Facts: []prwire.PRLifecycleEvent{{
			Event:    deployEventSuccess,
			Repo:     "azylman/aerial",
			PRNumber: 101,
			JobName:  "aerial-core",
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, DispositionApply, dec.Disposition)
	assert.False(t, dec.ShouldPublish)
	assert.Empty(t, pub.calls)
	require.NotNil(t, rec.saved)
	assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
	assert.Contains(t, rec.saved.DeployedKustomizations, "aerial-core")
	assert.False(t, rec.saved.RolloutPollActive)

	mc2, rec2 := newStateMock(t, rec.saved)
	stubRun(mc2, true)
	err = svc.HandleMainWorkflowRun(restate.WithMockContext(mc2), MainWorkflowRunEvent{
		Repo:         "azylman/aerial",
		PRNumber:     101,
		HeadSHA:      "m1",
		WorkflowPath: ".github/workflows/local-vm-image.yml",
		Status:       "completed",
		Conclusion:   "success",
		DefaultOwner: true,
	})
	require.NoError(t, err)
	require.NotNil(t, rec2.saved)
	assert.Equal(t, RegistryStatusDeployed, rec2.saved.Status)
	assert.Contains(t, rec2.saved.CompletedReleaseWorkflows, "local-vm-image")
	require.Len(t, pub.calls, 2)
	assert.Equal(t, "rollout_updated", pub.calls[0].fact.Event)
	assert.Equal(t, deployEventSuccess, pub.calls[1].fact.Event)
}
