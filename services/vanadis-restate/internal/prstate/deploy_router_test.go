package prstate

import (
	"context"
	"net/http"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
)

type fakeFluxTriggerPub struct {
	subjects []string
	events   []pubsub.ExternalEvent
	err      error
}

func (f *fakeFluxTriggerPub) PublishFluxTrigger(_ context.Context, subject, _ string, ev pubsub.ExternalEvent) error {
	f.subjects = append(f.subjects, subject)
	f.events = append(f.events, ev)
	return f.err
}

func TestPRDeployRouterService_HandleDeployAlert_Validation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		ev   DeployAlertEvent
	}{
		{name: "missing event", ev: DeployAlertEvent{Repo: "azylman/aerial", PRNumber: 101}},
		{name: "missing repo and involved object", ev: DeployAlertEvent{Event: "sync_success"}},
		{name: "empty involved object name", ev: DeployAlertEvent{Event: "sync_success", InvolvedObject: &FluxInvolvedObject{Kind: "Kustomization", Namespace: "flux-system"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			err := NewPRDeployRouterService().HandleDeployAlert(restate.WithMockContext(mc), tc.ev)
			require.Error(t, err)
			assert.True(t, restate.IsTerminalError(err))
			assert.Equal(t, restate.Code(http.StatusBadRequest), restate.AsTerminalError(err).Code())
		})
	}
}

func TestPRDeployRouterService_HandleDeployAlert_RoutingAndTriggers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		ev           DeployAlertEvent
		resolvedRepo string
		resolveErr   *KubeError
		wantSubjects []string
		wantSends    []sentCall
	}{
		{
			name:         "direct repo with PR forwards to PRObject and emits sync_success trigger",
			ev:           DeployAlertEvent{Event: "sync_success", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "abc123", Details: "synced"},
			wantSubjects: []string{"aerial.events.flux.sync_success"},
			wantSends: []sentCall{{
				service: prwire.PRObjectServiceName,
				key:     "azylman/aerial#101",
				method:  prwire.PRHandlerDeployAlert,
				input:   DeployAlertEvent{Event: "sync_success", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "abc123", Details: "synced"},
			}},
		},
		{
			name:         "involved object resolves repo and forwards SHA to RepoObject",
			ev:           DeployAlertEvent{Event: "sync_failed", CommitSHA: "def456", InvolvedObject: &FluxInvolvedObject{Kind: "Kustomization", Namespace: "flux-system", Name: "aerial"}},
			resolvedRepo: "azylman/aerial",
			wantSubjects: []string{"aerial.events.flux.sync_failed"},
			wantSends: []sentCall{{
				service: prwire.RepoObjectServiceName,
				key:     "azylman/aerial",
				method:  prwire.RepoHandlerDeployAlertBySHA,
				input:   DeployAlertEvent{Event: "sync_failed", Repo: "azylman/aerial", CommitSHA: "def456", InvolvedObject: &FluxInvolvedObject{Kind: "Kustomization", Namespace: "flux-system", Name: "aerial"}},
			}},
		},
		{
			name:       "resolve error returns nil without forwarding",
			ev:         DeployAlertEvent{Event: "sync_success", CommitSHA: "def456", InvolvedObject: &FluxInvolvedObject{Kind: "Kustomization", Namespace: "flux-system", Name: "aerial"}},
			resolveErr: errKubeDown,
		},
		{
			name: "non-sync event skips haro trigger and forwards to PRObject",
			ev:   DeployAlertEvent{Event: "deploy_started", Repo: "azylman/aerial", PRNumber: 101, JobName: "eri"},
			wantSends: []sentCall{{
				service: prwire.PRObjectServiceName,
				key:     "azylman/aerial#101",
				method:  prwire.PRHandlerDeployAlert,
				input:   DeployAlertEvent{Event: "deploy_started", Repo: "azylman/aerial", PRNumber: 101, JobName: "eri"},
			}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			sends := captureSends(t, mc)
			stubRun(mc, true)
			kube := &fakeKube{resolvedRepo: tc.resolvedRepo, resolveErr: tc.resolveErr}
			pub := &fakeFluxTriggerPub{}
			svc := NewPRDeployRouterService().WithKube(kube).WithFluxTriggerPublisher(pub)
			require.NoError(t, svc.HandleDeployAlert(restate.WithMockContext(mc), tc.ev))
			assert.Equal(t, tc.wantSubjects, pub.subjects)
			assert.Equal(t, tc.wantSends, sends.snapshot())
		})
	}
}

func TestBusFactPublisher_PublishFluxTrigger(t *testing.T) {
	t.Parallel()
	var nilPub *BusFactPublisher
	assert.ErrorIs(t, nilPub.PublishFluxTrigger(context.Background(), "aerial.events.flux.sync_success", "id1", pubsub.ExternalEvent{}), errFactPublisherUnconfigured)

	bus := &recordingBus{}
	pub := NewBusFactPublisher(bus)
	wantEv := pubsub.ExternalEvent{Source: "flux", EventType: "sync_success", Targets: []string{"azylman/aerial"}}
	require.NoError(t, pub.PublishFluxTrigger(context.Background(), "aerial.events.flux.sync_success", "id1", wantEv))
	assert.Equal(t, "aerial.events.flux.sync_success", bus.subject)
	assert.Equal(t, "id1", bus.msgID)
	assert.Equal(t, wantEv, bus.data)
}

func TestCompareKustomizationRefs(t *testing.T) {
	t.Parallel()
	assert.Less(t, compareKustomizationRefs(FluxKustomizationRef{Namespace: "a", Name: "x"}, FluxKustomizationRef{Namespace: "b", Name: "x"}), 0)
	assert.Less(t, compareKustomizationRefs(FluxKustomizationRef{Namespace: "a", Name: "x"}, FluxKustomizationRef{Namespace: "a", Name: "y"}), 0)
	assert.Equal(t, 0, compareKustomizationRefs(FluxKustomizationRef{Namespace: "a", Name: "x"}, FluxKustomizationRef{Namespace: "a", Name: "x"}))
}

func TestPRDeployRouterService_TriggerErrorAndSystemChannelFallback(t *testing.T) {
	t.Parallel()
	mc := mocks.NewMockContext(t)
	sends := captureSends(t, mc)
	stubRun(mc, true)
	pub := &fakeFluxTriggerPub{err: errFactPublisherUnconfigured}
	svc := NewPRDeployRouterService().WithFluxTriggerPublisher(pub)
	require.NoError(t, svc.HandleDeployAlert(restate.WithMockContext(mc), DeployAlertEvent{
		Event: "sync_success", Repo: "azylman/aerial", PRNumber: 101, CommitSHA: "abc",
	}))
	assert.Len(t, sends.snapshot(), 1)

	// SystemChannelID fallback on deploy_failed when PR has no TargetID.
	seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
	seed.Repo = "azylman/other-repo"
	seed.TargetID = ""
	mc2, rec2 := newStateMock(t, seed)
	stubRun(mc2, true)
	require.NoError(t, NewPRObjectService().WithFactPublisher(&fakeFactPublisher{}).HandleDeployAlert(restate.WithMockContext(mc2), DeployAlertEvent{
		Event: "deploy_failed", Repo: "azylman/other-repo", PRNumber: 101, CommitSHA: "m1",
		SystemChannelID: "123456789012345678", Details: "boom",
	}))
	require.NotNil(t, rec2.saved)
	assert.Equal(t, RegistryStatusDeployFailed, rec2.saved.Status)
}
