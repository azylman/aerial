package prstate

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// fakeKube is the hermetic KubeEffector: canned failures per call kind
// (per image for promotions, per Kustomization for reconciles) and an
// ordered call log.
type fakeKube struct {
	mu            sync.Mutex
	pushErr       *KubeError
	promoteErrs   map[string]*KubeError
	reconcileErr  map[string]*KubeError
	calls         []string
	repoKusts     []FluxKustomizationRef
	imageKusts    []FluxKustomizationRef
	discoverErr   *KubeError
	obs           KustomizationObservation
	obsErr        *KubeError
	workloads     []WorkloadRollout
	workloadsErr  *KubeError
	configMaps    []ConfigMapChange
	configMapsErr *KubeError
	resolvedRepo  string
	resolveErr    *KubeError
}

func (f *fakeKube) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeKube) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeKube) DispatchGitPush(_ context.Context, req GitPushRequest) *KubeError {
	f.record("push " + req.Repo + " " + req.Ref + " " + req.Commit + " " + req.TargetID)
	return f.pushErr
}

func (f *fakeKube) PromoteImageTag(_ context.Context, req ImagePromotionRequest) (string, *KubeError) {
	f.record("promote " + req.Image + "@" + req.CommitSHA)
	if err := f.promoteErrs[req.Image]; err != nil {
		return "", err
	}
	return req.Image, nil
}

func (f *fakeKube) ReconcileKustomization(_ context.Context, namespace, name, requestedAt string) *KubeError {
	f.record("reconcile " + namespace + "/" + name + "@" + requestedAt)
	return f.reconcileErr[name]
}

func (f *fakeKube) DiscoverRepoKustomizations(context.Context, string) ([]FluxKustomizationRef, *KubeError) {
	return f.repoKusts, f.discoverErr
}

func (f *fakeKube) DiscoverImageKustomizations(context.Context, []string) ([]FluxKustomizationRef, *KubeError) {
	return f.imageKusts, f.discoverErr
}

func (f *fakeKube) GetKustomizationObservation(context.Context, FluxKustomizationRef) (KustomizationObservation, *KubeError) {
	return f.obs, f.obsErr
}

func (f *fakeKube) ListKustomizationWorkloads(context.Context, FluxKustomizationRef) ([]WorkloadRollout, *KubeError) {
	return f.workloads, f.workloadsErr
}

func (f *fakeKube) ListKustomizationConfigMaps(context.Context, FluxKustomizationRef) ([]ConfigMapChange, *KubeError) {
	return f.configMaps, f.configMapsErr
}

func (f *fakeKube) ResolveFluxSourceRepo(context.Context, prwire.FluxInvolvedObject) (string, *KubeError) {
	return f.resolvedRepo, f.resolveErr
}

var (
	errKubeDown      = &KubeError{Status: 503, Message: "unavailable"}
	errKubeForbidden = &KubeError{Status: 403, Message: "forbidden"}
)

func TestRepoHandlersHandleGitPush(t *testing.T) {
	t.Parallel()
	pushKey := EffectKey{Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "m1", Kind: prwire.EffectFluxGitPush}
	pushKeyStr := "azylman/aerial#7@m1:gen0:flux_git_push"
	push := func() RepoEvent {
		return RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", PRNumber: 7, Ref: "refs/heads/main", TargetID: "t1"}
	}
	tests := []struct {
		name        string
		ev          RepoEvent
		seed        *RepoState
		kube        *fakeKube
		noKube      bool
		wantErr     error
		wantOutcome RepoEffectOutcome
		wantCalls   []string
		wantEffects []string
	}{
		{
			name: "restate push dispatches once", ev: push(), kube: &fakeKube{},
			wantOutcome: RepoEffectOutcome{Key: pushKey, Executed: true},
			wantCalls:   []string{"push azylman/aerial refs/heads/main m1 t1"},
			wantEffects: []string{pushKeyStr},
		},
		{
			name: "direct commit with no pr still dispatches", ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", Ref: "refs/heads/main"}, kube: &fakeKube{},
			wantOutcome: RepoEffectOutcome{Key: EffectKey{Repo: "azylman/aerial", HeadSHA: "m2", Kind: prwire.EffectFluxGitPush}, Executed: true},
			wantCalls:   []string{"push azylman/aerial refs/heads/main m2 "},
			wantEffects: []string{"azylman/aerial#0@m2:gen0:flux_git_push"},
		},
		{
			name: "dispatched push dedupes", ev: push(), kube: &fakeKube{},
			seed:        &RepoState{Repo: "azylman/aerial", RepoEffects: []string{pushKeyStr}},
			wantOutcome: RepoEffectOutcome{Key: pushKey, Deduped: true},
			wantEffects: []string{pushKeyStr},
		},
		{
			name: "retryable receiver failure leaves the key open", ev: push(), kube: &fakeKube{pushErr: errKubeDown},
			wantOutcome: RepoEffectOutcome{Key: pushKey, Retry: true, Kube: errKubeDown},
			wantCalls:   []string{"push azylman/aerial refs/heads/main m1 t1"},
			wantEffects: []string{},
		},
		{
			name: "terminal receiver failure commits", ev: push(), kube: &fakeKube{pushErr: errKubeForbidden},
			wantOutcome: RepoEffectOutcome{Key: pushKey, Kube: errKubeForbidden},
			wantCalls:   []string{"push azylman/aerial refs/heads/main m1 t1"},
			wantEffects: []string{pushKeyStr},
		},
		{
			name: "missing kube client retries", ev: push(), noKube: true,
			wantOutcome: RepoEffectOutcome{Key: pushKey, Retry: true, Kube: errKubeUnconfigured},
			wantEffects: []string{},
		},
		{name: "non-main ref is invalid", ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", Ref: "refs/heads/feat"}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(&RepoState{Repo: "azylman/aerial", RepoEffects: []string{}})
			if tc.seed != nil {
				store.SaveRepo(tc.seed)
			}
			h := testRepoHandlers(t, store, &fakePRSender{}, nil)
			if !tc.noKube {
				h = h.WithKube(tc.kube)
			}
			out, err := h.HandleGitPush(context.Background(), tc.ev)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantOutcome, out)
			if tc.kube != nil {
				require.Equal(t, tc.wantCalls, tc.kube.Calls())
			}
			effects := storedRepoEffects(t, store)
			if tc.wantErr == nil {
				require.Equal(t, tc.wantEffects, effects)
			}
		})
	}
}

// untrackedReconcile is an untracked PR #9 commit u1 rolling out core and
// apps (the promotion fixture requests).
func untrackedReconcile() RepoEvent {
	return RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "u1", KustomizationRequests: promotionRequests}
}

func TestRepoHandlersHandleUntrackedReconcile(t *testing.T) {
	t.Parallel()
	key := EffectKey{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "u1", Kind: prwire.EffectFluxReconcile}
	keyStr := "azylman/aerial#9@u1:gen0:flux_reconcile"
	bothCalls := []string{"reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"}
	tests := []struct {
		name        string
		ev          RepoEvent
		seed        *RepoState
		kube        *fakeKube
		noKube      bool
		wantErr     error
		wantOutcome RepoEffectOutcome
		wantCalls   []string
		wantEffects []string
	}{
		{
			name: "patches every request in name order", ev: untrackedReconcile(), kube: &fakeKube{},
			wantOutcome: RepoEffectOutcome{Key: key, Executed: true}, wantCalls: bothCalls, wantEffects: []string{keyStr},
		},
		{
			name: "repeated commit dedupes", ev: untrackedReconcile(), kube: &fakeKube{},
			seed:        &RepoState{Repo: "azylman/aerial", RepoEffects: []string{keyStr}},
			wantOutcome: RepoEffectOutcome{Key: key, Deduped: true}, wantEffects: []string{keyStr},
		},
		{
			name: "retryable failure leaves the key open", ev: untrackedReconcile(), kube: &fakeKube{reconcileErr: map[string]*KubeError{"apps": errKubeDown}},
			wantOutcome: RepoEffectOutcome{Key: key, Retry: true, Kube: errKubeDown}, wantCalls: bothCalls, wantEffects: []string{},
		},
		{
			name: "terminal failure commits", ev: untrackedReconcile(), kube: &fakeKube{reconcileErr: map[string]*KubeError{"core": errKubeForbidden}},
			wantOutcome: RepoEffectOutcome{Key: key, Kube: errKubeForbidden}, wantCalls: bothCalls, wantEffects: []string{keyStr},
		},
		{
			name: "missing kube client retries", ev: untrackedReconcile(), noKube: true,
			wantOutcome: RepoEffectOutcome{Key: key, Retry: true, Kube: errKubeUnconfigured}, wantEffects: []string{},
		},
		{name: "missing pr is invalid", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "u1", KustomizationRequests: promotionRequests}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
		{name: "missing head sha is invalid", ev: RepoEvent{Repo: "azylman/aerial", PRNumber: 9, KustomizationRequests: promotionRequests}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
		{name: "zero head sha is invalid", ev: RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "0000000000000000000000000000000000000000", KustomizationRequests: promotionRequests}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
		{name: "missing requests are invalid", ev: RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "u1"}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
		{name: "blank request names are invalid", ev: RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "u1", KustomizationRequests: map[string]KustomizationRequest{" ": {Namespace: "flux-system"}}}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
		{name: "missing repo is invalid", ev: RepoEvent{PRNumber: 9, HeadSHA: "u1", KustomizationRequests: promotionRequests}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(&RepoState{Repo: "azylman/aerial", RepoEffects: []string{}})
			if tc.seed != nil {
				store.SaveRepo(tc.seed)
			}
			h := testRepoHandlers(t, store, &fakePRSender{}, nil)
			if !tc.noKube {
				h = h.WithKube(tc.kube)
			}
			out, err := h.HandleUntrackedReconcile(context.Background(), tc.ev)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantOutcome, out)
			if tc.kube != nil {
				require.Equal(t, tc.wantCalls, tc.kube.Calls())
			}
			require.Equal(t, tc.wantEffects, storedRepoEffects(t, store))
		})
	}
}

// Image promotion fixtures: core and apps requested at t1, the PR rollout's
// deploy_started fact, and the deploy_failed fact a failure fills in.
var (
	promotionRequests = map[string]KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}, "apps": {Namespace: "flux-system", RequestedAt: "t1"}}
	promotionStarted  = prwire.PRLifecycleEvent{Event: "deploy_started", Repo: "azylman/aerial", PRNumber: 7}
	promotionFailed   = prwire.PRLifecycleEvent{Event: "deploy_failed", Repo: "azylman/aerial", PRNumber: 7}
)

// prPromotion is a tracked PR #7 promotion of eri and haro at s1.
func prPromotion() RepoEvent {
	return RepoEvent{
		Repo: "azylman/aerial", HeadSHA: "s1", PRNumber: 7, Branch: "feat", TargetID: "t9", Images: []string{"eri", "haro"}, Jobs: []string{"eri"},
		KustomizationRequests: promotionRequests, Facts: []prwire.PRLifecycleEvent{promotionStarted}, DeployFailedFacts: []prwire.PRLifecycleEvent{promotionFailed},
	}
}

// mainPromotion is an untracked direct-commit promotion of eri at s2.
func mainPromotion() RepoEvent {
	return RepoEvent{Repo: "azylman/aerial", HeadSHA: "s2", Images: []string{"eri"}, KustomizationRequests: promotionRequests}
}

// promotionFailureForward is the HandleDeployAttemptFailed forward a failed
// PR #7 promotion sends.
func promotionFailureForward(kerr *KubeError) sentPR {
	fact := promotionFailed
	fact.Details = kerr.Error()
	return sentPR{handler: prwire.PRHandlerDeployAttemptFailed, ev: PREvent{
		Event: "deploy_attempt_failed", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "s1", MergeSHA: "s1", Branch: "feat",
		Banner: kerr.Error(), Facts: []prwire.PRLifecycleEvent{fact},
	}}
}

func TestRepoHandlersHandleImagePromotion(t *testing.T) {
	t.Parallel()
	requests := promotionRequests
	prKey := EffectKey{Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "s1", Kind: prwire.EffectImagePromote}
	prKeyStr := "azylman/aerial#7@s1:gen0:image_promote"
	mainKey := EffectKey{Repo: "azylman/aerial", HeadSHA: "s2", Kind: prwire.EffectImagePromote}
	mainKeyStr := "azylman/aerial#0@s2:gen0:image_promote"
	mainReconcileStr := "azylman/aerial#0@s2:gen0:flux_reconcile"
	rolloutForward := sentPR{handler: prwire.PRHandlerKustomizationRequested, ev: PREvent{
		Event: "kustomization_requested", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "s1", Branch: "feat", TargetID: "t9", Jobs: []string{"eri"},
		KustomizationRequests: requests, Facts: []prwire.PRLifecycleEvent{promotionStarted},
	}}
	failureForward := promotionFailureForward
	tests := []struct {
		name        string
		ev          RepoEvent
		seed        *RepoState
		kube        *fakeKube
		noKube      bool
		wantErr     error
		wantOutcome RepoEffectOutcome
		wantCalls   []string
		wantSent    []sentPR
		wantEffects []string
	}{
		{
			name: "restate pr promotion writes every tag then forwards the rollout", ev: prPromotion(), kube: &fakeKube{},
			wantOutcome: RepoEffectOutcome{Key: prKey, Executed: true, Forwards: 1, Promoted: []string{"eri", "haro"}},
			wantCalls:   []string{"promote eri@s1", "promote haro@s1"},
			wantSent:    []sentPR{rolloutForward},
			wantEffects: []string{prKeyStr},
		},
		{
			name: "restate direct commit promotes and reconciles with no pr", ev: mainPromotion(), kube: &fakeKube{},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Executed: true, Promoted: []string{"eri"}},
			wantCalls:   []string{"promote eri@s2", "reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"},
			wantEffects: []string{mainKeyStr, mainReconcileStr},
		},
		{
			name: "retryable reconcile failure retries only the reconcile", ev: mainPromotion(), kube: &fakeKube{reconcileErr: map[string]*KubeError{"apps": errKubeDown}},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Executed: true, Retry: true, Kube: errKubeDown, Promoted: []string{"eri"}},
			wantCalls:   []string{"promote eri@s2", "reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"},
			wantEffects: []string{mainKeyStr},
		},
		{
			name: "promotion retry after a promoted tag only reconciles", ev: mainPromotion(), kube: &fakeKube{},
			seed:        &RepoState{Repo: "azylman/aerial", RepoEffects: []string{mainKeyStr}},
			wantOutcome: RepoEffectOutcome{Key: mainKey},
			wantCalls:   []string{"reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"},
			wantEffects: []string{mainKeyStr, mainReconcileStr},
		},
		{
			name: "terminal reconcile failure commits", ev: mainPromotion(), kube: &fakeKube{reconcileErr: map[string]*KubeError{"core": errKubeForbidden}},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Executed: true, Kube: errKubeForbidden, Promoted: []string{"eri"}},
			wantCalls:   []string{"promote eri@s2", "reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"},
			wantEffects: []string{mainKeyStr, mainReconcileStr},
		},
		{
			name: "mixed reconcile failures retry", ev: mainPromotion(), kube: &fakeKube{reconcileErr: map[string]*KubeError{"apps": errKubeForbidden, "core": errKubeDown}},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Executed: true, Retry: true, Kube: &KubeError{Message: "forbidden"}, Promoted: []string{"eri"}},
			wantCalls:   []string{"promote eri@s2", "reconcile flux-system/apps@t1", "reconcile flux-system/core@t1"},
			wantEffects: []string{mainKeyStr},
		},
		{
			name: "fully promoted and reconciled dedupes", ev: mainPromotion(), kube: &fakeKube{},
			seed:        &RepoState{Repo: "azylman/aerial", RepoEffects: []string{mainKeyStr, mainReconcileStr}},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Deduped: true},
			wantEffects: []string{mainKeyStr, mainReconcileStr},
		},
		{
			name: "retryable promotion failure reports the attempt and retries", ev: prPromotion(), kube: &fakeKube{promoteErrs: map[string]*KubeError{"eri": errKubeDown}},
			wantOutcome: RepoEffectOutcome{Key: prKey, Retry: true, Kube: errKubeDown, Forwards: 1, Promoted: []string{"haro"}},
			wantCalls:   []string{"promote eri@s1", "promote haro@s1"},
			wantSent:    []sentPR{failureForward(errKubeDown)},
			wantEffects: []string{},
		},
		{
			name: "terminal promotion failure commits and reports", ev: prPromotion(), kube: &fakeKube{promoteErrs: map[string]*KubeError{"haro": errKubeForbidden}},
			wantOutcome: RepoEffectOutcome{Key: prKey, Kube: errKubeForbidden, Forwards: 1, Promoted: []string{"eri"}},
			wantCalls:   []string{"promote eri@s1", "promote haro@s1"},
			wantSent:    []sentPR{failureForward(errKubeForbidden)},
			wantEffects: []string{prKeyStr},
		},
		{
			name: "terminal untracked promotion failure commits the reconcile too", ev: mainPromotion(), kube: &fakeKube{promoteErrs: map[string]*KubeError{"eri": errKubeForbidden}},
			wantOutcome: RepoEffectOutcome{Key: mainKey, Kube: errKubeForbidden},
			wantCalls:   []string{"promote eri@s2"},
			wantEffects: []string{mainKeyStr, mainReconcileStr},
		},
		{
			name: "missing kube client retries and reports the attempt", ev: prPromotion(), noKube: true,
			wantOutcome: RepoEffectOutcome{Key: prKey, Retry: true, Kube: errKubeUnconfigured, Forwards: 1},
			wantSent:    []sentPR{failureForward(errKubeUnconfigured)},
			wantEffects: []string{},
		},
		{name: "missing images are invalid", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1"}, kube: &fakeKube{}, wantErr: ErrInvalidRepoEvent, wantEffects: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(&RepoState{Repo: "azylman/aerial", RepoEffects: []string{}})
			if tc.seed != nil {
				store.SaveRepo(tc.seed)
			}
			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil)
			if !tc.noKube {
				h = h.WithKube(tc.kube)
			}
			out, err := h.HandleImagePromotion(context.Background(), tc.ev)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantOutcome, out)
			if tc.kube != nil {
				require.Equal(t, tc.wantCalls, tc.kube.Calls())
			}
			require.Equal(t, tc.wantSent, prs.calls)
			effects := storedRepoEffects(t, store)
			require.Equal(t, tc.wantEffects, effects)
		})
	}
}

func TestRepoHandlersHandleImagePromotionLoadFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		wantErr error
	}{
		{name: "repo state load failure surfaces", wantErr: errFakeLoad},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.FailLoads(tc.wantErr)
			_, err := testRepoHandlers(t, store, nil, nil).HandleImagePromotion(context.Background(), RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1", Images: []string{"eri"}})
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestRepoHandlersHandleImagePromotion_Sweep(t *testing.T) {
	t.Parallel()
	seedMergedRepo := func(deploying101 bool) *RepoState {
		st := NewRepoState("azylman/aerial")
		st.RecordMainPushSHA("m1")
		st.RecordMainPushSHA("s1")
		st.RecordMainPushSHA("m9")
		st.ApplyPRIndex(idxActive(101, "h1", "feat-1", 0))
		st.ApplyPRIndex(idxMerged(101, "h1", "m1"))
		if deploying101 {
			st.ApplyPRIndex(idxDeploying(101, "m1", 1))
		}
		st.ApplyPRIndex(idxActive(102, "h2", "feat-2", 0))
		st.ApplyPRIndex(idxClosed(102, "h2"))
		st.ApplyPRIndex(idxActive(7, "h7", "feat", 0))
		st.ApplyPRIndex(idxMerged(7, "h7", "s1"))
		st.ApplyPRIndex(idxActive(109, "h9", "feat-9", 0))
		st.ApplyPRIndex(idxMerged(109, "h9", "m9"))
		return st
	}
	rolloutForward7 := sentPR{handler: prwire.PRHandlerKustomizationRequested, ev: PREvent{
		Event: "kustomization_requested", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "s1", Branch: "feat", TargetID: "t9", Jobs: []string{"eri"},
		KustomizationRequests: promotionRequests, Facts: []prwire.PRLifecycleEvent{promotionStarted},
	}}
	sweepKustForward101 := sentPR{handler: prwire.PRHandlerKustomizationRequested, ev: PREvent{
		Event: "kustomization_requested", Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Branch: "feat-1", Jobs: []string{"eri"},
		KustomizationRequests: promotionRequests,
		Facts:                 []prwire.PRLifecycleEvent{{Event: "deploy_started", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-1", MergeSHA: "m1"}},
	}}
	sweepImageOnly101 := sentPR{handler: prwire.PRHandlerDeploySuccess, ev: PREvent{
		Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Branch: "feat-1", JobName: "image-promote", Sweep: true,
		Facts: []prwire.PRLifecycleEvent{{Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-1", MergeSHA: "m1", JobName: "image-promote"}},
	}}
	imageOnlyEv := RepoEvent{
		Repo: "azylman/aerial", HeadSHA: "s1", PRNumber: 7, Branch: "feat", TargetID: "t9", Images: []string{"eri"},
	}
	tests := []struct {
		name     string
		ev       RepoEvent
		seed     *RepoState
		wantSent []sentPR
	}{
		{
			name:     "kustomization promotion sweeps earlier undeployed merged pr and skips closed and later prs",
			ev:       prPromotion(),
			seed:     seedMergedRepo(false),
			wantSent: []sentPR{rolloutForward7, sweepKustForward101},
		},
		{
			name:     "kustomization promotion skips earlier pr already deploying",
			ev:       prPromotion(),
			seed:     seedMergedRepo(true),
			wantSent: []sentPR{rolloutForward7},
		},
		{
			name:     "image-only promotion sweeps earlier undeployed merged pr as deploy success",
			ev:       imageOnlyEv,
			seed:     seedMergedRepo(false),
			wantSent: []sentPR{sweepImageOnly101},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(tc.seed)
			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil).WithKube(&fakeKube{})
			_, err := h.HandleImagePromotion(context.Background(), tc.ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantSent, prs.calls)
		})
	}
}

func TestRepoHandlersHandlePRIndex_DeploySweep(t *testing.T) {
	t.Parallel()
	seedRepo := func() *RepoState {
		st := NewRepoState("azylman/aerial")
		st.RecordMainPushSHA("m1")
		st.RecordMainPushSHA("m2")
		st.RecordMainPushSHA("m3")
		st.ApplyPRIndex(idxActive(101, "h1", "feat-1", 0))
		st.ApplyPRIndex(idxMerged(101, "h1", "m1"))
		st.ApplyPRIndex(idxDeploying(101, "m1", 1))
		st.ApplyPRIndex(idxActive(102, "h2", "feat-2", 0))
		st.ApplyPRIndex(idxClosed(102, "h2"))
		st.ApplyPRIndex(idxActive(103, "h3", "feat-3", 0))
		st.ApplyPRIndex(idxMerged(103, "h3", "m2"))
		st.ApplyPRIndex(idxActive(104, "h4", "feat-4", 0))
		st.ApplyPRIndex(idxMerged(104, "h4", "m3"))
		return st
	}
	wantSweep := func(job string) []sentPR {
		return []sentPR{{
			handler: prwire.PRHandlerDeploySuccess,
			ev: PREvent{
				Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 101, MergeSHA: "m1", Branch: "feat-1", JobName: job, Sweep: true,
				Facts: []prwire.PRLifecycleEvent{{Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-1", MergeSHA: "m1", JobName: job}},
			},
		}}
	}
	tests := []struct {
		name          string
		ev            PRIndexEvent
		wantSent      []sentPR
		want101Deploy bool
		want101Active bool
	}{
		{
			name:          "deployed index sweeps earlier merged pr and skips closed and later prs",
			ev:            PRIndexEvent{Repo: "azylman/aerial", PRNumber: 103, MergeSHA: "m2", Lifecycle: IndexDeployed, JobName: "core"},
			wantSent:      wantSweep("core"),
			want101Deploy: true,
		},
		{
			name:          "empty job name defaults to deploy-sweep",
			ev:            PRIndexEvent{Repo: "azylman/aerial", PRNumber: 103, MergeSHA: "m2", Lifecycle: IndexDeployed},
			wantSent:      wantSweep("deploy-sweep"),
			want101Deploy: true,
		},
		{
			name:          "git-sync deploy never triggers sweep",
			ev:            PRIndexEvent{Repo: "azylman/aerial", PRNumber: 103, MergeSHA: "m2", Lifecycle: IndexDeployed, JobName: "git-sync"},
			want101Active: true,
		},
		{
			name:          "from-sweep index never triggers recursive sweep",
			ev:            PRIndexEvent{Repo: "azylman/aerial", PRNumber: 103, MergeSHA: "m2", Lifecycle: IndexDeployed, JobName: "core", FromSweep: true},
			want101Active: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(seedRepo())
			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil)
			require.NoError(t, h.HandlePRIndex(context.Background(), tc.ev))
			require.Equal(t, tc.wantSent, prs.calls)
			st101, ok := loadRepoForTest(t, store).PRStatus(101)
			require.True(t, ok)
			require.Equal(t, tc.want101Deploy, st101.Deployed)
			require.Equal(t, tc.want101Active, st101.Deploying)
		})
	}
}
