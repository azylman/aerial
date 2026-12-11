package prstate

import (
	"net/http"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestPRObjectService_HandleCheckRollout_ValidationAndFencing(t *testing.T) {
	t.Parallel()
	t.Run("zero generation or poll_seq returns terminal 400", func(t *testing.T) {
		t.Parallel()
		mc := mocks.NewMockContext(t)
		err := NewPRObjectService().HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 0, PollSeq: 1})
		require.Error(t, err)
		assert.True(t, restate.IsTerminalError(err))
		assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
	})

	t.Run("stale poll_seq is a no-op", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.GateGeneration = 2
		seed.RolloutPollSeq = 5
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		err := NewPRObjectService().HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 2, PollSeq: 4})
		require.NoError(t, err)
		assert.Empty(t, rec.sends.snapshot())
	})
}

func TestPRObjectService_HandleCheckRollout_Outcomes(t *testing.T) {
	t.Parallel()
	t.Run("transient kube error releases lock and schedules next poll", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{obsErr: errKubeDown}
		err := NewPRObjectService().WithKube(kube).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.PRHandlerCheckRollout, sends[0].method)
		assert.True(t, sends[0].delayed)
	})

	t.Run("kustomization failure transitions to deploy_failed and stops polling", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{obs: KustomizationObservation{
			Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
			LastHandledReconcileAt: "2026-01-01T00:00:01Z",
			Conditions:             []FluxCondition{{Type: "Ready", Status: "False", Reason: "ReconciliationFailed", Message: "boom"}},
		}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithFactPublisher(pub).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeployFailed, rec.saved.Status)
		assert.False(t, rec.saved.RolloutPollActive)
	})

	t.Run("kustomization ready and workloads complete marks deployed and stops polling", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{obs: KustomizationObservation{
			Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
			LastHandledReconcileAt: "2026-01-01T00:00:01Z",
			Conditions:             []FluxCondition{{Type: "Ready", Status: "True", Reason: "ReconciliationSucceeded"}},
		}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithFactPublisher(pub).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeployed, rec.saved.Status)
		assert.False(t, rec.saved.RolloutPollActive)
	})

	t.Run("lost reconcile re-patches once and schedules next poll", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:05Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{obs: KustomizationObservation{
			Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
			RequestedAt:            "2026-01-01T00:00:01Z",
			LastHandledReconcileAt: "2026-01-01T00:00:01Z",
		}}
		err := NewPRObjectService().WithKube(kube).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		assert.Contains(t, kube.Calls(), "reconcile flux-system/core@2026-01-01T00:00:05Z")
		sends := rec.sends.snapshot()
		require.Len(t, sends, 1)
		assert.Equal(t, prwire.PRHandlerCheckRollout, sends[0].method)
	})
}

func TestPRObjectService_HandleCheckRollout_Workloads(t *testing.T) {
	t.Parallel()
	t.Run("workload progress deadline exceeded fails rollout", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"eri", "core"}
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{
			obs: KustomizationObservation{
				Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
				LastHandledReconcileAt: "2026-01-01T00:00:01Z",
				Conditions:             []FluxCondition{{Type: "Ready", Status: "True"}},
			},
			workloads: []WorkloadRollout{{
				Kind:                     "Deployment",
				Namespace:                "default",
				Name:                     "eri",
				Images:                   []string{"ghcr.io/azylman/aerial-eri:m1"},
				Replicas:                 1,
				Generation:               2,
				ObservedGeneration:       2,
				ProgressDeadlineExceeded: true,
			}},
		}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithFactPublisher(pub).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Equal(t, RegistryStatusDeployFailed, rec.saved.Status)
		assert.False(t, rec.saved.RolloutPollActive)
	})

	t.Run("kustomization wait and progressing workloads emit rollout_updated and reschedule", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"eri", "haro", "core"}
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{
			"apps": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"},
			"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"},
		}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{
			obs: KustomizationObservation{
				Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
				LastHandledReconcileAt: "2026-01-01T00:00:01Z",
				Conditions:             []FluxCondition{{Type: "Ready", Status: "True"}},
			},
			workloads: []WorkloadRollout{
				{
					Kind: "Deployment", Namespace: "default", Name: "eri",
					Images: []string{"ghcr.io/azylman/aerial-eri:m1"}, Replicas: 1,
					Generation: 2, ObservedGeneration: 2, UpdatedReplicas: 1, AvailableReplicas: 1, StatusReplicas: 1,
				},
				{
					Kind: "Deployment", Namespace: "default", Name: "haro",
					Images: []string{"ghcr.io/azylman/aerial-haro:other-tag"}, Replicas: 1,
					Generation: 2, ObservedGeneration: 1,
				},
			},
		}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithGitHub(&fakeGitHub{}).WithFactPublisher(pub).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Contains(t, rec.saved.DeployedJobs, "eri")
		assert.True(t, rec.saved.RolloutPollActive)
	})

	t.Run("completed kustomization records DeployedJobs and emits rollout_updated while release workflow is pending", func(t *testing.T) {
		t.Parallel()
		seed := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		seed.TargetID = "123456789012345678"
		seed.Jobs = []string{"core", "local-vm-image"}
		seed.ReleaseWorkflows = []string{"local-vm-image"}
		seed.GateGeneration = 1
		seed.RolloutPollSeq = 1
		seed.RolloutPollActive = true
		seed.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:00Z"}}
		mc, rec := newStateMock(t, seed)
		stubRun(mc, true)
		kube := &fakeKube{obs: KustomizationObservation{
			Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
			LastHandledReconcileAt: "2026-01-01T00:00:01Z",
			Conditions:             []FluxCondition{{Type: "Ready", Status: "True", Reason: "ReconciliationSucceeded"}},
		}}
		pub := &fakeFactPublisher{}
		err := NewPRObjectService().WithKube(kube).WithFactPublisher(pub).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1})
		require.NoError(t, err)
		require.NotNil(t, rec.saved)
		assert.Contains(t, rec.saved.DeployedJobs, "core")
		assert.Contains(t, rec.saved.DeployedKustomizations, "core")
		assert.Equal(t, RegistryStatusDeploying, rec.saved.Status)
		assert.True(t, rec.saved.RolloutPollActive)
		published := pub.Calls()
		require.Len(t, published, 1)
		assert.Equal(t, "rollout_updated", published[0].fact.Event)
		assert.Equal(t, "core", published[0].fact.JobName)
	})
}

func TestPRObjectService_HandleCheckRollout_WaitAndReadErrors(t *testing.T) {
	t.Parallel()
	seed := func() *PRState {
		st := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
		st.GateGeneration = 1
		st.RolloutPollSeq = 1
		st.RolloutPollActive = true
		st.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:05Z"}}
		return st
	}

	// KustomizationWait (requestedAt handled by Flux, not yet lastHandledReconcileAt)
	mc, rec := newStateMock(t, seed())
	stubRun(mc, true)
	kubeWait := &fakeKube{obs: KustomizationObservation{
		Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
		RequestedAt:            "2026-01-01T00:00:05Z",
		LastHandledReconcileAt: "2026-01-01T00:00:01Z",
	}}
	require.NoError(t, NewPRObjectService().WithKube(kubeWait).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1}))
	require.Len(t, rec.sends.snapshot(), 1)
	assert.Equal(t, prwire.PRHandlerCheckRollout, rec.sends.snapshot()[0].method)

	// Already deployed kustomization is skipped cleanly.
	stDone := seed()
	stDone.DeployedKustomizations = []string{"core"}
	mcDone, recDone := newStateMock(t, stDone)
	stubRun(mcDone, true)
	require.NoError(t, NewPRObjectService().WithKube(kubeWait).HandleCheckRollout(restate.WithMockContext(mcDone), CheckRolloutRequest{Generation: 1, PollSeq: 1}))
	require.Len(t, recDone.sends.snapshot(), 1)
}

func TestPRObjectService_HandleCheckRollout_KubeReadErrors(t *testing.T) {
	t.Parallel()
	readyObs := KustomizationObservation{
		Ref:                    FluxKustomizationRef{Namespace: "flux-system", Name: "core"},
		LastHandledReconcileAt: "2026-01-01T00:00:05Z",
		Conditions:             []FluxCondition{{Type: "Ready", Status: "True"}},
	}
	for _, tc := range []struct {
		name string
		kube *fakeKube
	}{
		{name: "workloads error reschedules", kube: &fakeKube{obs: readyObs, workloadsErr: errKubeDown}},
		{name: "configmaps error reschedules", kube: &fakeKube{obs: readyObs, configMapsErr: errKubeDown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := svcRow("h1", "m1", RegistryStatusDeploying, TerminalMerged)
			st.GateGeneration = 1
			st.RolloutPollSeq = 1
			st.RolloutPollActive = true
			st.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "2026-01-01T00:00:01Z"}}
			mc, rec := newStateMock(t, st)
			stubRun(mc, true)
			require.NoError(t, NewPRObjectService().WithKube(tc.kube).HandleCheckRollout(restate.WithMockContext(mc), CheckRolloutRequest{Generation: 1, PollSeq: 1}))
			require.Len(t, rec.sends.snapshot(), 1)
			assert.Equal(t, prwire.PRHandlerCheckRollout, rec.sends.snapshot()[0].method)
		})
	}

	// DiscoverRepoKustomizations error suppresses alert without publishing.
	st := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	mc, rec := newStateMock(t, st)
	stubRun(mc, true)
	require.NoError(t, NewPRObjectService().WithKube(&fakeKube{discoverErr: errKubeDown}).HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
		Event: "deploy_started", SourceKind: "Kustomization", Repo: "azylman/other-repo", PRNumber: 101, CommitSHA: "m1",
	}))
	assert.Empty(t, rec.sends.snapshot())
}
