package prstate

import (
	"context"
	"errors"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestJournalKube(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		kube         *fakeKube
		wantWorkload string
		wantStatus   int
		wantRetry    bool
		wantNilErr   bool
	}{
		{name: "success replays the value", kube: &fakeKube{}, wantWorkload: "eri", wantNilErr: true},
		{name: "server error exhausts step retries", kube: &fakeKube{promoteErrs: map[string]*KubeError{"eri": errKubeDown}}, wantRetry: true},
		{name: "terminal 4xx keeps its status", kube: &fakeKube{promoteErrs: map[string]*KubeError{"eri": errKubeForbidden}}, wantStatus: 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			stubRun(mc, true)
			j := journaledKubeFor(restate.WithMockContext(mc), tc.kube)
			workload, kerr := j.PromoteImageTag(context.Background(), ImagePromotionRequest{Image: "eri", CommitSHA: "s1"})
			require.Equal(t, tc.wantWorkload, workload)
			if tc.wantNilErr {
				require.Nil(t, kerr)
				return
			}
			require.Equal(t, tc.wantStatus, kerr.Status)
			require.Equal(t, tc.wantRetry, kerr.Retryable())
		})
	}
}

func TestJournaledKubeCalls(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		kube      *fakeKube
		wantNil   bool
		wantCalls []string
		wantPush  bool
		wantRecon bool
	}{
		{name: "nil client wires no journaled boundary", wantNil: true},
		{name: "push and reconcile journal through the client", kube: &fakeKube{}, wantCalls: []string{"push azylman/aerial refs/heads/main m1 ", "reconcile flux-system/core@t1"}},
		{name: "failures surface from both calls", kube: &fakeKube{pushErr: errKubeForbidden, reconcileErr: map[string]*KubeError{"core": errKubeForbidden}}, wantCalls: []string{"push azylman/aerial refs/heads/main m1 ", "reconcile flux-system/core@t1"}, wantPush: true, wantRecon: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			stubRun(mc, true)
			var kube KubeEffector // a nil *fakeKube would be a non-nil interface
			if tc.kube != nil {
				kube = tc.kube
			}
			j := journaledKubeFor(restate.WithMockContext(mc), kube)
			require.Equal(t, tc.wantNil, j == nil)
			if j == nil {
				return
			}
			pushErr := j.DispatchGitPush(context.Background(), GitPushRequest{Repo: "azylman/aerial", Ref: "refs/heads/main", Commit: "m1"})
			reconErr := j.ReconcileKustomization(context.Background(), "flux-system", "core", "t1")
			require.Equal(t, tc.wantPush, pushErr != nil)
			require.Equal(t, tc.wantRecon, reconErr != nil)
			require.Equal(t, tc.wantCalls, tc.kube.Calls())
		})
	}
}

func TestKubeStepError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantRetry  bool
	}{
		{name: "terminal forbidden stays terminal", err: restate.ToTerminalError(errors.New("rbac"), restate.WithErrorCode(403)), wantStatus: 403},
		{name: "terminal conflict stays retryable", err: restate.ToTerminalError(errors.New("race"), restate.WithErrorCode(409)), wantStatus: 409, wantRetry: true},
		{name: "exhausted step is retryable", err: restate.TerminalErrorf("exhausted"), wantRetry: true},
		{name: "plain error is retryable", err: errors.New("boom"), wantRetry: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := kubeStepError(tc.err)
			require.Equal(t, tc.wantStatus, got.Status)
			require.Equal(t, tc.wantRetry, got.Retryable())
		})
	}
}

func TestRepoObjectServiceHandleGitPush(t *testing.T) {
	t.Parallel()
	push := func(attempt int) RepoEvent {
		return RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", Ref: "refs/heads/main", Attempt: attempt}
	}
	tests := []struct {
		name      string
		ev        RepoEvent
		kube      *fakeKube
		wantErr   bool
		wantSet   bool
		wantRun   bool
		wantSends []sentCall
	}{
		{name: "restate push dispatches", ev: push(0), kube: &fakeKube{}, wantSet: true, wantRun: true},
		{
			name: "retryable failure schedules a delayed retry", ev: push(1), kube: &fakeKube{pushErr: errKubeDown}, wantRun: true,
			wantSends: []sentCall{{service: "RepoObject", key: "azylman/aerial", method: prwire.RepoHandlerGitPush, input: push(2), delayed: true}},
		},
		{name: "non-main ref fails terminally", ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", Ref: "refs/tags/v1"}, kube: &fakeKube{}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock[*RepoState](t, nil)
			run := stubRun(mc, true)
			err := NewRepoObjectService().WithKube(tc.kube).HandleGitPush(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantRun, run.ran)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
		})
	}
}

// requireRepoFluxOutcome checks one RepoObjectService Flux handler call:
// its error, state write, journaled step, kube calls and self-sends.
func requireRepoFluxOutcome(t *testing.T, err error, rec *stateCapture[*RepoState], run *runCapture, kube *fakeKube, wantErr, wantSet, wantRun bool, wantCalls []string, wantSends []sentCall) {
	t.Helper()
	require.Equal(t, wantErr, err != nil)
	require.Equal(t, wantSet, rec.setCalled)
	require.Equal(t, wantRun, run.ran)
	require.Equal(t, wantCalls, kube.Calls())
	require.Equal(t, wantSends, rec.sends.snapshot())
}

func TestRepoObjectServiceHandleUntrackedReconcile(t *testing.T) {
	t.Parallel()
	requests := map[string]KustomizationRequest{"gateway-api-crds": {Namespace: "flux-system", RequestedAt: "t1"}}
	untracked := func(attempt int) RepoEvent {
		return RepoEvent{Repo: "kubernetes-sigs/gateway-api", PRNumber: 5433, HeadSHA: "u1", KustomizationRequests: requests, Attempt: attempt}
	}
	tests := []struct {
		name      string
		ev        RepoEvent
		kube      *fakeKube
		wantErr   bool
		wantSet   bool
		wantRun   bool
		wantCalls []string
		wantSends []sentCall
	}{
		{name: "untracked pr commit reconciles", ev: untracked(0), kube: &fakeKube{}, wantSet: true, wantRun: true, wantCalls: []string{"reconcile flux-system/gateway-api-crds@t1"}},
		{
			name: "retryable failure schedules a delayed retry", ev: untracked(1), kube: &fakeKube{reconcileErr: map[string]*KubeError{"gateway-api-crds": errKubeDown}}, wantRun: true,
			wantCalls: []string{"reconcile flux-system/gateway-api-crds@t1"},
			wantSends: []sentCall{{service: "RepoObject", key: "kubernetes-sigs/gateway-api", method: prwire.RepoHandlerUntrackedReconcile, input: untracked(2), delayed: true}},
		},
		{name: "missing pr fails terminally", ev: RepoEvent{Repo: "kubernetes-sigs/gateway-api", HeadSHA: "u1", KustomizationRequests: requests}, kube: &fakeKube{}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock[*RepoState](t, nil)
			run := stubRun(mc, true)
			err := NewRepoObjectService().WithKube(tc.kube).HandleUntrackedReconcile(restate.WithMockContext(mc), tc.ev)
			requireRepoFluxOutcome(t, err, rec, run, tc.kube, tc.wantErr, tc.wantSet, tc.wantRun, tc.wantCalls, tc.wantSends)
		})
	}
}

func TestRepoObjectServiceHandleImagePromotion(t *testing.T) {
	t.Parallel()
	requests := map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}
	tests := []struct {
		name      string
		ev        RepoEvent
		kube      *fakeKube
		wantErr   bool
		wantSet   bool
		wantRun   bool
		wantCalls []string
		wantSends []sentCall
	}{
		{
			name: "untracked promotion promotes and reconciles", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s2", Images: []string{"eri"}, KustomizationRequests: requests}, kube: &fakeKube{},
			wantSet: true, wantRun: true, wantCalls: []string{"promote eri@s2", "reconcile flux-system/core@t1"},
		},
		{
			name: "restate pr promotion forwards the rollout", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1", PRNumber: 7, Images: []string{"eri"}, KustomizationRequests: requests},
			kube: &fakeKube{}, wantSet: true, wantRun: true, wantCalls: []string{"promote eri@s1"},
			wantSends: []sentCall{{service: "PRObject", key: "azylman/aerial#7", method: prwire.PRHandlerKustomizationRequested, input: PREvent{
				Event: "kustomization_requested", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "s1", KustomizationRequests: requests,
			}}},
		},
		{name: "missing images fail terminally", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1"}, kube: &fakeKube{}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock[*RepoState](t, nil)
			run := stubRun(mc, true)
			err := NewRepoObjectService().WithKube(tc.kube).HandleImagePromotion(restate.WithMockContext(mc), tc.ev)
			requireRepoFluxOutcome(t, err, rec, run, tc.kube, tc.wantErr, tc.wantSet, tc.wantRun, tc.wantCalls, tc.wantSends)
		})
	}
}

// coreRequests is the single recorded reconcile request the PR rows use.
var coreRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}

// deployedRollout seeds a merged PR whose generation-2 rollout of core
// deployed.
func deployedRollout() *PRState {
	st := svcRow("h1", "m1", RegistryStatusDeployed, TerminalMerged)
	st.Agent = "agent-alpha"
	st.GateGeneration = 2
	st.KustomizationRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}
	st.DeployedKustomizations = []string{"core"}
	st.DeployedJobs = []string{"eri"}
	return st
}

func TestPRObjectServiceHandleKustomizationRequestedReconcile(t *testing.T) {
	t.Parallel()
	gen1Key := EffectKey{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", GateGeneration: 1, Kind: prwire.EffectFluxReconcile}
	indexSend := prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", MergeSHA: "m1", Generation: 1, Lifecycle: IndexDeploying})
	retrySend := sentCall{service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerRetryFluxReconcile, input: FluxReconcileRetryRequest{Generation: 1, HeadSHA: "m1", Attempt: 1}, delayed: true}
	ev := func(requests map[string]KustomizationRequest) PREvent {
		return PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", KustomizationRequests: requests}
	}
	tests := []struct {
		name           string
		ev             PREvent
		kube           *fakeKube
		wantCalls      []string
		wantDispatched bool
		wantErr        bool
		wantSends      []sentCall
	}{
		{
			name: "restate request patches after the commit", ev: ev(coreRequests), kube: &fakeKube{},
			wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true, wantSends: []sentCall{indexSend},
		},
		{
			name: "retryable patch failure schedules a delayed retry", ev: ev(coreRequests), kube: &fakeKube{reconcileErr: map[string]*KubeError{"core": errKubeDown}},
			wantCalls: []string{"reconcile flux-system/core@t1"}, wantSends: []sentCall{indexSend, retrySend},
		},
		{name: "request without kustomizations patches nothing", ev: ev(nil), kube: &fakeKube{}, wantSends: []sentCall{indexSend}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := svcRow("h1", "m1", RegistryStatusMerged, TerminalMerged)
			seed.Agent = "agent-alpha"
			mc, rec := newStateMock(t, seed)
			stubRun(mc, true)
			err := NewPRObjectService().WithKube(tc.kube).HandleKustomizationRequested(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, restate.IsTerminalError(err), "err = %v", err)
			require.Equal(t, tc.wantCalls, tc.kube.Calls())
			require.Equal(t, tc.wantDispatched, rec.saved.WasEffectDispatched(gen1Key))
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
		})
	}
}

func TestPRObjectServiceRetryReadiness(t *testing.T) {
	t.Parallel()
	readinessKey := "azylman/aerial#101@m1:gen2:flux_reconcile:job=readiness-1"
	indexSend := prIndexSend(PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", MergeSHA: "m1", Generation: 2, Lifecycle: IndexDeploying})
	pollSend := sentCall{service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerCheckRollout, input: CheckRolloutRequest{Generation: 2, PollSeq: 1}, delayed: true}
	tests := []struct {
		name           string
		seed           *PRState
		req            RetryReadinessRequest
		kube           *fakeKube
		want           RetryReadinessResponse
		wantErr        bool
		wantSet        bool
		wantStatus     string
		wantCalls      []string
		wantDispatched bool
		wantSends      []sentCall
	}{
		{name: "unknown pr has no gate", req: RetryReadinessRequest{MergeSHA: "m1"}, kube: &fakeKube{}, want: RetryReadinessResponse{Status: 409}},
		{name: "mismatched merge sha has no gate", seed: deployedRollout(), req: RetryReadinessRequest{MergeSHA: "m9"}, kube: &fakeKube{}, want: RetryReadinessResponse{Status: 409}},
		{
			name: "retry re-requests the original reconcile", seed: deployedRollout(), req: RetryReadinessRequest{MergeSHA: "m1"}, kube: &fakeKube{},
			want:    RetryReadinessResponse{Status: 202, Requests: coreRequests, EffectKey: readinessKey},
			wantSet: true, wantStatus: RegistryStatusDeploying, wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true, wantSends: []sentCall{indexSend, pollSend},
		},
		{
			name: "restate retry re-requests the original reconcile", seed: deployedRollout(), req: RetryReadinessRequest{MergeSHA: "m1"}, kube: &fakeKube{},
			want:    RetryReadinessResponse{Status: 202, Requests: coreRequests, EffectKey: readinessKey},
			wantSet: true, wantStatus: RegistryStatusDeploying, wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true, wantSends: []sentCall{indexSend, pollSend},
		},
		{name: "missing merge sha fails terminally", req: RetryReadinessRequest{}, kube: &fakeKube{}, wantErr: true},
		{name: "fenced caller for another owner fails terminally", seed: deployedRollout(), req: RetryReadinessRequest{MergeSHA: "m1", EnforceOwner: true, ExpectedOwner: "agent-beta"}, kube: &fakeKube{}, wantErr: true},
		{
			name: "fenced caller for the stored owner is accepted", seed: deployedRollout(), req: RetryReadinessRequest{MergeSHA: "m1", EnforceOwner: true, ExpectedOwner: "agent-alpha"}, kube: &fakeKube{},
			want:    RetryReadinessResponse{Status: 202, Requests: coreRequests, EffectKey: readinessKey},
			wantSet: true, wantStatus: RegistryStatusDeploying, wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true, wantSends: []sentCall{indexSend, pollSend},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.seed)
			stubRun(mc, true)
			got, err := NewPRObjectService().WithKube(tc.kube).RetryReadiness(restate.WithMockContext(mc), tc.req)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantCalls, tc.kube.Calls())
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if !tc.wantSet {
				return
			}
			require.Equal(t, tc.wantStatus, rec.saved.Status)
			require.Empty(t, rec.saved.DeployedKustomizations)
			require.Equal(t, uint64(2), rec.saved.GateGeneration)
			require.Equal(t, tc.wantDispatched, rec.saved.WasEffectDispatched(EffectKey{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", GateGeneration: 2, Kind: prwire.EffectFluxReconcile, JobName: "readiness-1"}))
		})
	}
}

func TestPRObjectServiceRetryFluxReconcile(t *testing.T) {
	t.Parallel()
	deploying := func() *PRState {
		st := deployedRollout()
		st.Status = RegistryStatusDeploying
		return st
	}
	tests := []struct {
		name           string
		seed           *PRState
		req            FluxReconcileRetryRequest
		kube           *fakeKube
		noKube         bool
		wantSet        bool
		wantCalls      []string
		wantDispatched bool
		wantSends      []sentCall
	}{
		{name: "unknown pr does nothing", req: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1"}, kube: &fakeKube{}},
		{name: "moved generation does nothing", seed: deploying(), req: FluxReconcileRetryRequest{Generation: 1, HeadSHA: "m1"}, kube: &fakeKube{}},
		{
			name: "current generation re-requests", seed: deploying(), req: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1", JobName: "readiness-1", Attempt: 2}, kube: &fakeKube{},
			wantSet: true, wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true,
		},
		{
			name: "spent retry budget drops", seed: deploying(), req: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1", JobName: "readiness-1", Attempt: maxRepoEffectRetries},
			kube: &fakeKube{reconcileErr: map[string]*KubeError{"core": errKubeDown}}, wantCalls: []string{"reconcile flux-system/core@t1"},
		},
		{
			name: "missing kube client reschedules", seed: deploying(), req: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1", JobName: "readiness-1", Attempt: 1}, noKube: true,
			wantSends: []sentCall{{service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerRetryFluxReconcile, input: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1", JobName: "readiness-1", Attempt: 2}, delayed: true}},
		},
		{
			name: "terminal failure commits", seed: deploying(), req: FluxReconcileRetryRequest{Generation: 2, HeadSHA: "m1", JobName: "readiness-1", Attempt: 1},
			kube: &fakeKube{reconcileErr: map[string]*KubeError{"core": errKubeForbidden}}, wantSet: true, wantCalls: []string{"reconcile flux-system/core@t1"}, wantDispatched: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.seed)
			stubRun(mc, true)
			svc := NewPRObjectService()
			if !tc.noKube {
				svc = svc.WithKube(tc.kube)
			}
			require.NoError(t, svc.RetryFluxReconcile(restate.WithMockContext(mc), tc.req))
			if tc.kube != nil {
				require.Equal(t, tc.wantCalls, tc.kube.Calls())
			}
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if tc.seed != nil {
				require.Equal(t, tc.wantDispatched, tc.seed.WasEffectDispatched(EffectKey{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", GateGeneration: 2, Kind: prwire.EffectFluxReconcile, JobName: "readiness-1"}))
			}
		})
	}
}

type stubReadKube struct {
	fakeKube

	refs      []FluxKustomizationRef
	obs       KustomizationObservation
	workloads []WorkloadRollout
	cms       []ConfigMapChange
	repo      string
	readErr   *KubeError
}

func (s *stubReadKube) DiscoverRepoKustomizations(context.Context, string) ([]FluxKustomizationRef, *KubeError) {
	return s.refs, s.readErr
}

func (s *stubReadKube) DiscoverImageKustomizations(context.Context, []string) ([]FluxKustomizationRef, *KubeError) {
	return s.refs, s.readErr
}

func (s *stubReadKube) GetKustomizationObservation(context.Context, FluxKustomizationRef) (KustomizationObservation, *KubeError) {
	return s.obs, s.readErr
}

func (s *stubReadKube) ListKustomizationWorkloads(context.Context, FluxKustomizationRef) ([]WorkloadRollout, *KubeError) {
	return s.workloads, s.readErr
}

func (s *stubReadKube) ListKustomizationConfigMaps(context.Context, FluxKustomizationRef) ([]ConfigMapChange, *KubeError) {
	return s.cms, s.readErr
}

func (s *stubReadKube) ResolveFluxSourceRepo(context.Context, prwire.FluxInvolvedObject) (string, *KubeError) {
	return s.repo, s.readErr
}

type stubReadGitHub struct {
	fakeGitHub

	commitSHA string
	parents   []string
	prFiles   []string
	run       MetadataWorkflowRun
	checks    []GitHubMetadataCheck
	included  bool
	readErr   *GitHubError
}

func (s *stubReadGitHub) RevisionIncludes(context.Context, string, string, string) (bool, *GitHubError) {
	return s.included, s.readErr
}

func (s *stubReadGitHub) FetchWorkflowRun(context.Context, string, int64) (MetadataWorkflowRun, *GitHubError) {
	return s.run, s.readErr
}

func (s *stubReadGitHub) ListCommitCheckRuns(context.Context, string, string) ([]GitHubMetadataCheck, *GitHubError) {
	return s.checks, s.readErr
}

func (s *stubReadGitHub) ListWorkflowRunsBySHA(context.Context, string, string) ([]MetadataWorkflowRun, *GitHubError) {
	return []MetadataWorkflowRun{s.run}, s.readErr
}

func (s *stubReadGitHub) GetCommitParents(context.Context, string, string) (string, []string, *GitHubError) {
	return s.commitSHA, s.parents, s.readErr
}

func (s *stubReadGitHub) ListPRChangedFiles(context.Context, string, int) ([]string, *GitHubError) {
	return s.prFiles, s.readErr
}

func TestJournaledKubeAndGitHubReads(t *testing.T) {
	t.Parallel()
	mc := mocks.NewMockContext(t)
	stubRun(mc, true)
	rctx := restate.WithMockContext(mc)

	wantRefs := []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial"}}
	wantObs := KustomizationObservation{Ref: wantRefs[0], LastAppliedRevision: "main@sha1:abc"}
	wantWorkloads := []WorkloadRollout{{Kind: "Deployment", Namespace: "default", Name: "eri"}}
	wantCMs := []ConfigMapChange{{Namespace: "default", Name: "cfg"}}
	fk := &stubReadKube{refs: wantRefs, obs: wantObs, workloads: wantWorkloads, cms: wantCMs, repo: "azylman/aerial"}
	jk := journaledKubeFor(rctx, fk)

	gotRefs, kerr := jk.DiscoverRepoKustomizations(context.Background(), "azylman/aerial")
	require.Nil(t, kerr)
	require.Equal(t, wantRefs, gotRefs)
	gotImgRefs, kerr := jk.DiscoverImageKustomizations(context.Background(), []string{"aerial-eri"})
	require.Nil(t, kerr)
	require.Equal(t, wantRefs, gotImgRefs)
	gotObs, kerr := jk.GetKustomizationObservation(context.Background(), wantRefs[0])
	require.Nil(t, kerr)
	require.Equal(t, wantObs, gotObs)
	gotWorkloads, kerr := jk.ListKustomizationWorkloads(context.Background(), wantRefs[0])
	require.Nil(t, kerr)
	require.Equal(t, wantWorkloads, gotWorkloads)
	gotCMs, kerr := jk.ListKustomizationConfigMaps(context.Background(), wantRefs[0])
	require.Nil(t, kerr)
	require.Equal(t, wantCMs, gotCMs)
	gotRepo, kerr := jk.ResolveFluxSourceRepo(context.Background(), prwire.FluxInvolvedObject{Kind: "Kustomization", Name: "aerial"})
	require.Nil(t, kerr)
	require.Equal(t, "azylman/aerial", gotRepo)

	fk.readErr = errKubeDown
	_, kerr = jk.ResolveFluxSourceRepo(context.Background(), prwire.FluxInvolvedObject{Kind: "Kustomization", Name: "aerial"})
	require.Equal(t, errKubeDown, kerr)

	fg := &stubReadGitHub{
		commitSHA: "sha1",
		parents:   []string{"p1", "p2"},
		prFiles:   []string{"k8s/deployment.yaml"},
		run:       MetadataWorkflowRun{ID: 42},
		checks:    []GitHubMetadataCheck{{ID: 7}},
		included:  true,
	}
	jg := journaled(rctx, fg)
	_, gerr := jg.GetCommitTime(context.Background(), "azylman/aerial", "sha1")
	require.Nil(t, gerr)
	gotInc, gerr := jg.RevisionIncludes(context.Background(), "azylman/aerial", "a", "b")
	require.Nil(t, gerr)
	require.True(t, gotInc)
	gotRun, gerr := jg.FetchWorkflowRun(context.Background(), "azylman/aerial", 42)
	require.Nil(t, gerr)
	require.Equal(t, int64(42), gotRun.ID)
	gotChecks, gerr := jg.ListCommitCheckRuns(context.Background(), "azylman/aerial", "sha1")
	require.Nil(t, gerr)
	require.Len(t, gotChecks, 1)
	gotRuns, gerr := jg.ListWorkflowRunsBySHA(context.Background(), "azylman/aerial", "sha1")
	require.Nil(t, gerr)
	require.Len(t, gotRuns, 1)
	gotSHA, gotParents, gerr := jg.GetCommitParents(context.Background(), "azylman/aerial", "sha1")
	require.Nil(t, gerr)
	require.Equal(t, "sha1", gotSHA)
	require.Equal(t, []string{"p1", "p2"}, gotParents)
	gotFiles, gerr := jg.ListPRChangedFiles(context.Background(), "azylman/aerial", 42)
	require.Nil(t, gerr)
	require.Equal(t, []string{"k8s/deployment.yaml"}, gotFiles)

	fg.readErr = &GitHubError{Status: 503, Message: "down"}
	_, _, gerr = jg.GetCommitParents(context.Background(), "azylman/aerial", "sha1")
	require.Equal(t, fg.readErr, gerr)
}
