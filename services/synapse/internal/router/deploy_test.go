package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

const (
	cfgPRKey   = "/PRObject/azylman%2Faerial-config%2342/"
	cfgRepoKey = "/RepoObject/azylman%2Faerial-config/"
	ownedReqAt = "2026-11-20T00:00:00Z"
)

// deployViewBody renders a PRObject deploy view for azylman/<repo>#42.
func deployViewBody(repo, status, extra string) string {
	return fmt.Sprintf(`{"found":true,"repo":"azylman/%s","pr_number":42,"status":%q,"branch":"feat","head_sha":%q,"merge_sha":%q,"target_id":%q%s}`,
		repo, status, ownedHead, ownedMerge, ownedThread, extra)
}

// trackedView is a deploying view recording one core request.
func trackedView(repo string) string {
	return deployViewBody(repo, statusDeploying, `,"kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"`+ownedReqAt+`"}}`)
}

// assertOwnedDeploy checks the exact Restate sends and the stateless system-alert effects a PR-less alert performs.
func assertOwnedDeploy(t *testing.T, h *ownedHarness, wantPaths, wantBodies []string, wantEffects int) {
	t.Helper()
	paths, bodies := h.ingress.sends()
	require.Equal(t, strings.Join(wantPaths, ","), strings.Join(paths, ","), "sends = %v, want %v", paths, wantPaths)
	for i, sub := range wantBodies {
		assert.Contains(t, bodies[i], sub, "send %d body = %s, want substring %s", i, bodies[i], sub)
	}
	assert.Equal(t, wantEffects, h.effectCount())
}

// processDeployEventOwnedCase is one deploy alert and the exact Restate sends
// and synapse effects it must produce.
type processDeployEventOwnedCase struct {
	name        string
	evt         DeployEvent
	bodies      map[string]string
	callCode    int
	repoRefs    map[string][]fluxKustomizationRef
	ghBody      string
	wantPaths   []string
	wantBodies  []string
	wantEffects int
	wantErr     bool
	// wantBusEvent is the exact "source:event_type" trigger list fired on
	// the event bus ("" when no trigger fires).
	wantBusEvent string
}

func processDeployEventOwnedCases() []processDeployEventOwnedCase {
	cfgRepo := "azylman/aerial-config"
	const routerPath = "/PRDeployRouter/HandleDeployAlert/send"
	return []processDeployEventOwnedCase{
		{
			name: "flux kustomization alert forwards raw to PRDeployRouter",
			evt: DeployEvent{
				Event: eventDeploySuccess, SourceKind: kindKustomization, JobName: "aerial-config",
				Repo: cfgRepo, PRNumber: 42, CommitSHA: ownedMerge,
				InvolvedObject: &FluxInvolvedObject{Kind: kindKustomization, Name: "aerial-config", Namespace: "flux-system"},
			},
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"involved_object":{"kind":"Kustomization","name":"aerial-config","namespace":"flux-system"}`},
		},
		{
			name:       "pr failure carries details and system_channel_id",
			evt:        DeployEvent{Event: eventDeployFailed, SourceKind: "Deployment", JobName: "eri", Repo: cfgRepo, PRNumber: 42, CommitSHA: ownedMerge, Details: "crashloop"},
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"system_channel_id":"` + ownedSystem + `"`},
		},
		{
			name:       "expected jobs are deduped on forward",
			evt:        DeployEvent{Event: eventSyncSuccess, Repo: cfgRepo, PRNumber: 42, CommitSHA: ownedMerge, ExpectedJobs: []string{"eri", "eri", "haro"}},
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"expected_jobs":["eri","haro"]`},
		},
		{
			name:       "commit resolves PR through restate sha index before forward",
			evt:        DeployEvent{Event: eventDeployFailed, SourceKind: "Deployment", JobName: "eri", Repo: cfgRepo, CommitSHA: ownedMerge},
			bodies:     map[string]string{"ResolvePRBySHA": `{"pr_number":42,"branch":"feat","found":true}`},
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"pr_number":42`},
		},
		{
			name:       "pr-less alert with empty repo forwards InvolvedObject for router resolution",
			evt:        DeployEvent{Event: eventSyncSuccess, SourceKind: kindKustomization, InvolvedObject: &FluxInvolvedObject{Kind: kindKustomization, Name: "aerial-core", Namespace: "flux-system"}},
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"involved_object":{"kind":"Kustomization","name":"aerial-core","namespace":"flux-system"}`},
		},
		{
			name:   "sha index failure falls back to github lookup and still forwards",
			evt:    DeployEvent{Event: eventDeployFailed, SourceKind: "Deployment", JobName: "eri", Repo: cfgRepo, CommitSHA: ownedMerge},
			bodies: map[string]string{"ResolvePRBySHA": `nope`}, ghBody: "[]",
			wantPaths:  []string{routerPath},
			wantBodies: []string{`"commit_sha":"` + ownedMerge + `"`},
		},
	}
}

// TestProcessDeployEventRestateOwned proves restate-owned deploy alerts are
// a Postgres-free edge: PR state comes from PRObject.GetDeployView, every PR
// outcome is a PRObject send carrying its fact, and only PR-less alerts keep
// the stateless system-alert effects.
func TestProcessDeployEventRestateOwned(t *testing.T) {
	t.Parallel()
	tests := processDeployEventOwnedCases()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.callCode
			if code == 0 {
				code = http.StatusOK
			}
			ghBody := tc.ghBody
			if ghBody == "" {
				ghBody = "{}"
			}
			h := newOwnedHarness(t, Config{SystemChannelID: ownedSystem}, &ownedIngress{sendCode: http.StatusAccepted, callCode: code, callBody: "{}", handlerBodies: tc.bodies}, ghBody)
			h.disp.repoKustomizations = tc.repoRefs
			if _, broken := tc.repoRefs["discover-error"]; broken {
				h.disp.repoDiscoverErr = fmt.Errorf("kube down")
			}
			_, err := h.srv.ProcessDeployEvent(ownedCtx(), tc.evt)
			require.Equal(t, tc.wantErr, err != nil, "ProcessDeployEvent() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, tc.wantEffects)
			assert.Equal(t, tc.wantBusEvent, h.triggerEvents())
		})
	}
}

// TestApplyKustomizationStatusRestateOwned proves the restate-owned watcher
// reads its rollouts from the Restate index and reports each gate outcome
// to PRObject with zero registry calls and zero synapse effects.
func TestApplyKustomizationStatusRestateOwned(t *testing.T) {
	t.Parallel()
	ready := []model.FluxCondition{{Type: "Ready", Status: "True"}}
	core := fluxKustomizationRef{Namespace: "flux-system", Name: "core"}
	list := `{"rollouts":[{"repo":"azylman/aerial-config","pr_number":42}]}`
	tests := []struct {
		name         string
		obs          kustomizationObservation
		bodies       map[string]string
		callCode     int
		sourceRepo   string
		workloads    []workloadRollout
		workloadsErr bool
		ghBody       string
		wantPaths    []string
		wantBodies   []string
		wantErr      bool
	}{
		{
			name: "live change completes the kustomization", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies:     map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")},
			wantPaths:  []string{cfgPRKey + "HandleRolloutProgress/send", cfgPRKey + "HandleDeploySuccess/send"},
			wantBodies: []string{`"deployed_jobs":["core"],"deployed_kustomizations":["core"]`, `"facts":[{"event":"deploy_success"`},
		},
		{
			name: "suspended kustomization fails the rollout", obs: kustomizationObservation{Ref: core, Suspended: true},
			bodies:     map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")},
			wantPaths:  []string{cfgPRKey + "HandleDeployFailed/send"},
			wantBodies: []string{`"details":"Kustomization suspended"`},
		},
		{
			name: "lost request re-patches through PRObject", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: "2026-11-19T00:00:00Z", RequestedAt: "2026-11-19T00:00:00Z"},
			bodies:     map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")},
			wantPaths:  []string{cfgPRKey + "HandleReconcileLost/send"},
			wantBodies: []string{`"job_name":"core"`},
		},
		{
			name: "unready kustomization waits", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")},
		},
		{
			name: "view no longer deploying is skipped", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": deployViewBody("aerial-config", "deployed", "")},
		},
		{
			name: "own-repo source waits until the merge commit is applied", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}, sourceRepo: "azylman/aerial-config",
		},
		{
			name: "own-repo source that applied the merge commit completes", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, LastAppliedRevision: "main@sha1:" + ownedMerge, Conditions: ready},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}, sourceRepo: "azylman/aerial-config",
			wantPaths: []string{cfgPRKey + "HandleRolloutProgress/send", cfgPRKey + "HandleDeploySuccess/send"},
		},
		{
			name: "workload list failure surfaces for the watcher retry", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}, workloadsErr: true, wantErr: true,
		},
		{
			name: "merge time failure surfaces for the watcher retry", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}, ghBody: `{}`, wantErr: true,
		},
		{
			name: "rollout index failure surfaces for the watcher retry", obs: kustomizationObservation{Ref: core},
			callCode: http.StatusInternalServerError, wantErr: true,
		},
		{
			name: "deploy view failure surfaces for the watcher retry", obs: kustomizationObservation{Ref: core},
			bodies: map[string]string{"ListRollouts": list, "GetDeployView": `nope`}, wantErr: true,
		},
		{
			name: "pr with expected jobs completes even when unrelated workload fails", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{
				"ListRollouts":  list,
				"GetDeployView": deployViewBody("aerial-config", statusDeploying, `,"jobs":["eri-restate"],"kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"`+ownedReqAt+`"}}`),
			},
			workloads: []workloadRollout{
				{
					Name: "eri-restate", Kind: "Deployment", Namespace: "default",
					Generation: 1, ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, StatusReplicas: 1,
					Images: []string{"ghcr.io/azylman/eri-restate:" + ownedMerge},
				},
				{
					Name: "unrelated-app", Kind: "Deployment", Namespace: "default",
					Generation: 1, ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 0,
					ProgressDeadlineExceeded: true,
					Images:                   []string{"ghcr.io/azylman/unrelated:latest"},
				},
			},
			wantPaths:  []string{cfgPRKey + "HandleRolloutProgress/send", cfgPRKey + "HandleDeploySuccess/send"},
			wantBodies: []string{`"deployed_jobs":["eri-restate","core"],"deployed_kustomizations":["core"]`, `"facts":[{"event":"deploy_success"`},
		},
		{
			name: "pr with expected jobs accepts ahead descendant image tag", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{
				"ListRollouts":  list,
				"GetDeployView": deployViewBody("aerial-config", statusDeploying, `,"jobs":["eri-restate"],"kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"`+ownedReqAt+`"}}`),
			},
			ghBody: `{"committer":{"date":"2026-11-20T00:00:00Z"},"status":"ahead"}`,
			workloads: []workloadRollout{
				{
					Name: "eri-restate", Kind: "Deployment", Namespace: "default",
					Generation: 1, ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, StatusReplicas: 1,
					Images: []string{"ghcr.io/azylman/eri-restate:descendant123"},
				},
			},
			wantPaths:  []string{cfgPRKey + "HandleRolloutProgress/send", cfgPRKey + "HandleDeploySuccess/send"},
			wantBodies: []string{`"deployed_jobs":["eri-restate","core"],"deployed_kustomizations":["core"]`, `"facts":[{"event":"deploy_success"`},
		},
		{
			name: "compare error on candidate descendant tag surfaces for watcher retry", obs: kustomizationObservation{Ref: core, LastHandledReconcileAt: ownedReqAt, Conditions: ready},
			bodies: map[string]string{
				"ListRollouts":  list,
				"GetDeployView": deployViewBody("aerial-config", statusDeploying, `,"jobs":["eri-restate"],"kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"`+ownedReqAt+`"}}`),
			},
			ghBody: `{"committer":{"date":"2026-11-20T00:00:00Z"},"status":123}`,
			workloads: []workloadRollout{
				{
					Name: "eri-restate", Kind: "Deployment", Namespace: "default",
					Generation: 1, ObservedGeneration: 1, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, StatusReplicas: 1,
					Images: []string{"ghcr.io/azylman/eri-restate:descendant123"},
				},
			},
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.callCode
			if code == 0 {
				code = http.StatusOK
			}
			ghBody := tc.ghBody
			if ghBody == "" {
				ghBody = `{"committer":{"date":"2026-11-20T00:00:00Z"}}`
			}
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted, callCode: code, handlerBodies: tc.bodies}, ghBody)
			h.disp.sourceRepo = tc.sourceRepo
			h.disp.workloads = tc.workloads
			if tc.workloadsErr {
				h.disp.workloadsErr = errors.New("kube down")
			}
			err := h.srv.ApplyKustomizationStatus(ownedCtx(), tc.obs)
			require.Equal(t, tc.wantErr, err != nil, "ApplyKustomizationStatus() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, 0)
		})
	}
}

// TestApplyKustomizationListRestateOwned proves a full LIST applies every
// observation and fails a rollout whose pending Kustomization is gone from
// its namespace.
func TestApplyKustomizationListRestateOwned(t *testing.T) {
	t.Parallel()
	list := `{"rollouts":[{"repo":"azylman/aerial-config","pr_number":42}]}`
	core := fluxKustomizationRef{Namespace: "flux-system", Name: "core"}
	tests := []struct {
		name         string
		namespace    string
		observations []kustomizationObservation
		callCode     int
		wantPaths    []string
		wantBodies   []string
		wantErr      bool
	}{
		{
			name: "pending kustomization missing from the list fails the rollout", namespace: "flux-system",
			wantPaths: []string{cfgPRKey + "HandleDeployFailed/send"}, wantBodies: []string{`"details":"Kustomization deleted"`},
		},
		{name: "listed unready kustomization waits", namespace: "flux-system", observations: []kustomizationObservation{{Ref: core, LastHandledReconcileAt: ownedReqAt}}},
		{name: "another namespace's list leaves the rollout alone", namespace: "apps"},
		{name: "rollout index failure surfaces for the watcher retry", namespace: "flux-system", callCode: http.StatusInternalServerError, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.callCode
			if code == 0 {
				code = http.StatusOK
			}
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted, callCode: code, handlerBodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}}, "{}")
			err := h.srv.ApplyKustomizationList(ownedCtx(), tc.namespace, tc.observations)
			require.Equal(t, tc.wantErr, err != nil, "ApplyKustomizationList() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, 0)
		})
	}
}

// TestApplyKustomizationDeletedRestateOwned proves a deleted Kustomization
// fails every rollout still waiting on it.
func TestApplyKustomizationDeletedRestateOwned(t *testing.T) {
	t.Parallel()
	list := `{"rollouts":[{"repo":"azylman/aerial-config","pr_number":42}]}`
	tests := []struct {
		name       string
		ref        fluxKustomizationRef
		callCode   int
		wantPaths  []string
		wantBodies []string
		wantErr    bool
	}{
		{
			name: "deleted pending kustomization fails the rollout", ref: fluxKustomizationRef{Namespace: "flux-system", Name: "core"},
			wantPaths: []string{cfgPRKey + "HandleDeployFailed/send"}, wantBodies: []string{`"details":"Kustomization deleted"`},
		},
		{name: "deleted unrelated kustomization changes nothing", ref: fluxKustomizationRef{Namespace: "flux-system", Name: "other"}},
		{name: "rollout index failure surfaces for the watcher retry", ref: fluxKustomizationRef{Namespace: "flux-system", Name: "core"}, callCode: http.StatusInternalServerError, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.callCode
			if code == 0 {
				code = http.StatusOK
			}
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted, callCode: code, handlerBodies: map[string]string{"ListRollouts": list, "GetDeployView": trackedView("aerial-config")}}, "{}")
			err := h.srv.ApplyKustomizationDeleted(ownedCtx(), tc.ref)
			require.Equal(t, tc.wantErr, err != nil, "ApplyKustomizationDeleted() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, 0)
		})
	}
}

// TestSendOwnedRolloutProgress pins the gate outcome sends: progress with
// the rollout_updated fact, then HandleDeploySuccess with the deploy_success
// fact for a completed Kustomization; an empty outcome sends nothing.
func TestSendOwnedRolloutProgress(t *testing.T) {
	t.Parallel()
	pr := DeployingPR{Repo: "azylman/aerial-config", PRNumber: 42, Branch: "dependabot/go/x", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread}
	tests := []struct {
		name       string
		ready      []string
		done       bool
		wantPaths  []string
		wantBodies []string
	}{
		{name: "ready jobs ride with the progress fact", ready: []string{"eri"}, wantPaths: []string{cfgPRKey + "HandleRolloutProgress/send"}, wantBodies: []string{`"deployed_jobs":["eri"],"facts":[{"event":"rollout_updated"`}},
		{name: "completion follows with the deploy_success verdict", ready: []string{"core"}, done: true, wantPaths: []string{cfgPRKey + "HandleRolloutProgress/send", cfgPRKey + "HandleDeploySuccess/send"}, wantBodies: []string{`"deployed_kustomizations":["core"]`, `"facts":[{"event":"deploy_success","repo":"azylman/aerial-config","pr_number":42,"head_sha":"` + ownedHead + `","merge_sha":"` + ownedMerge + `","target_id":"` + ownedThread + `","status":"deployed","job_name":"core","quiet":true`}},
		{name: "nothing ready sends nothing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted}, "{}")
			require.NoError(t, h.srv.sendOwnedRolloutProgress(ownedCtx(), pr, "core", tc.ready, tc.done), "sendOwnedRolloutProgress() err")
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, 0)
		})
	}
}

// TestHasPendingRolloutsRestateOwned pins the recheck gate on the Restate
// rollout index.
func TestHasPendingRolloutsRestateOwned(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		bodies  map[string]string
		noURL   bool
		want    bool
		wantErr bool
	}{
		{name: "pending request keeps rechecking", bodies: map[string]string{"ListRollouts": `{"rollouts":[{"repo":"azylman/aerial-config","pr_number":42}]}`, "GetDeployView": trackedView("aerial-config")}, want: true},
		{name: "empty index stops rechecking", bodies: map[string]string{"ListRollouts": `{"rollouts":[]}`}},
		{name: "no restate url fails", noURL: true, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress := &ownedIngress{callCode: http.StatusOK, handlerBodies: tc.bodies}
			cfg := Config{}
			if !tc.noURL {
				cfg.RestateURL = ingress.serve(t)
			}
			srv := NewRouterServer(fixedConfig(cfg), nil)
			got, err := srv.HasPendingRollouts(ownedCtx())
			require.Equal(t, tc.wantErr, err != nil, "HasPendingRollouts() = %v, %v; want %v, err %v", got, err, tc.want, tc.wantErr)
			require.Equal(t, tc.want, got, "HasPendingRollouts() = %v, %v; want %v, err %v", got, err, tc.want, tc.wantErr)
		})
	}
}

// mainRunPayload renders a main-branch workflow_run on azylman/aerial-config.
func mainRunPayload(action, conclusion string, attempt int) []byte {
	return fmt.Appendf(nil, `{"action":%q,"workflow_run":{"id":7,"run_attempt":%d,"name":"CI","head_sha":%q,"head_branch":"main","status":"completed","conclusion":%q,"html_url":"https://ci/wf","pull_requests":[]},"repository":{"full_name":"azylman/aerial-config"}}`,
		action, attempt, ownedMerge, conclusion)
}

// TestProcessOwnedMainWorkflowRun proves main-branch workflow runs forward raw
// MainWorkflowRunEvent payloads to PRObject or RepoObject.
func TestProcessOwnedMainWorkflowRun(t *testing.T) {
	t.Parallel()
	resolved := `{"pr_number":42,"branch":"feat","found":true}`
	tests := []struct {
		name       string
		notOwner   bool
		sendCode   int
		body       []byte
		bodies     map[string]string
		wantPaths  []string
		wantBodies []string
		wantErr    bool
	}{
		{
			name: "resolved completed failure forwards to PRObject.HandleMainWorkflowRun",
			body: mainRunPayload("completed", "failure", 1), bodies: map[string]string{"ResolvePRBySHA": resolved},
			wantPaths:  []string{cfgPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"conclusion":"failure"`},
		},
		{
			name: "unresolved completed failure forwards to RepoObject.HandleMainWorkflowRunBySHA",
			body: mainRunPayload("completed", "timed_out", 2), bodies: map[string]string{"ResolvePRBySHA": `{"found":false}`},
			wantPaths:  []string{cfgRepoKey + "HandleMainWorkflowRunBySHA/send"},
			wantBodies: []string{`"conclusion":"timed_out"`},
		},
		{
			name: "in-progress run forwards raw with status",
			body: mainRunPayload("in_progress", "", 1), bodies: map[string]string{"ResolvePRBySHA": resolved},
			wantPaths:  []string{cfgPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"default_owner":true`},
		},
		{
			name: "non-default owner leaves main runs alone", notOwner: true,
			body: mainRunPayload("completed", "failure", 1), bodies: map[string]string{"ResolvePRBySHA": resolved},
		},
		{
			name: "failed send retries the job", sendCode: http.StatusServiceUnavailable,
			body: mainRunPayload("completed", "failure", 1), bodies: map[string]string{"ResolvePRBySHA": resolved},
			wantPaths: []string{cfgPRKey + "HandleMainWorkflowRun/send"}, wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.sendCode
			if code == 0 {
				code = http.StatusAccepted
			}
			h := newOwnedHarness(t, Config{Bots: map[string]BotConfig{"aerial": {DefaultOwner: !tc.notOwner}}}, &ownedIngress{sendCode: code, callCode: http.StatusOK, callBody: "{}", handlerBodies: tc.bodies}, "[]")
			_, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventWorkflowRun, "d1", tc.body)
			require.Equal(t, tc.wantErr, err != nil, "ProcessGitHubEvent() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, 0)
		})
	}
}

// TestRolloutFromView pins which deploy views the watcher tracks.
func TestRolloutFromView(t *testing.T) {
	t.Parallel()
	reqs := map[string]prwire.KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: ownedReqAt}}
	tests := []struct {
		name   string
		view   prwire.DeployView
		wantOK bool
		want   trackedRollout
	}{
		{
			name: "deploying view with requests is tracked", wantOK: true,
			view: prwire.DeployView{Found: true, Repo: "azylman/aerial", PRNumber: 42, Status: statusDeploying, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread, KustomizationRequests: reqs, DeployedKustomizations: []string{"web"}},
			want: trackedRollout{PR: DeployingPR{Repo: "azylman/aerial", PRNumber: 42, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread}, Requests: reqs, Deployed: []string{"web"}},
		},
		{
			name: "service jobs are preserved while kustomization requests are filtered out", wantOK: true,
			view: prwire.DeployView{Found: true, Repo: "azylman/aerial", PRNumber: 42, Status: statusDeploying, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread, Jobs: []string{"eri-restate", "core", "synapse"}, KustomizationRequests: reqs},
			want: trackedRollout{PR: DeployingPR{Repo: "azylman/aerial", PRNumber: 42, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread, Jobs: []string{"eri-restate", "synapse"}}, Requests: reqs},
		},
		{
			name: "kustomization-only jobs leave pr jobs empty", wantOK: true,
			view: prwire.DeployView{Found: true, Repo: "azylman/aerial", PRNumber: 42, Status: statusDeploying, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread, Jobs: []string{"core"}, KustomizationRequests: reqs},
			want: trackedRollout{PR: DeployingPR{Repo: "azylman/aerial", PRNumber: 42, Branch: "feat", HeadSHA: ownedHead, MergeSHA: ownedMerge, TargetID: ownedThread}, Requests: reqs},
		},
		{name: "unknown pr is skipped", view: prwire.DeployView{}},
		{name: "deployed view is skipped", view: prwire.DeployView{Found: true, PRNumber: 42, Status: "deployed", KustomizationRequests: reqs}},
		{name: "deploying view without requests is skipped", view: prwire.DeployView{Found: true, PRNumber: 42, Status: statusDeploying}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := rolloutFromView(tc.view)
			require.Equal(t, tc.wantOK, ok, "rolloutFromView() = %+v, %v; want %+v, %v", got, ok, tc.want, tc.wantOK)
			require.Equal(t, fmt.Sprint(tc.want), fmt.Sprint(got), "rolloutFromView() = %+v, %v; want %+v, %v", got, ok, tc.want, tc.wantOK)
		})
	}
}

func TestDeployEventIdempotencyKey(t *testing.T) {
	t.Parallel()

	// Nonce uniqueness across empty events
	k1 := deployEventIdempotencyKey(DeployEvent{}, "")
	k2 := deployEventIdempotencyKey(DeployEvent{}, "")
	assert.NotEqual(t, k2, k1)

	base := DeployEvent{
		Event:     "deploy_success",
		Repo:      "azylman/aerial",
		JobName:   "eri",
		CommitSHA: "abcdef123456",
	}

	// Determinism: same input yields identical key
	baseKey := deployEventIdempotencyKey(base, "flux")
	assert.Equal(t, baseKey, deployEventIdempotencyKey(base, "flux"), "expected deterministic idempotency key for identical inputs")

	// Field distinctness: altering any field or prefix must yield a different key
	cases := []struct {
		name string
		evt  DeployEvent
		pfx  string
	}{
		{name: "different prefix", evt: base, pfx: "other"},
		{name: "empty prefix", evt: base, pfx: ""},
		{name: "different event", evt: DeployEvent{Event: "deploy_failed", Repo: base.Repo, JobName: base.JobName, CommitSHA: base.CommitSHA}, pfx: "flux"},
		{name: "different repo", evt: DeployEvent{Event: base.Event, Repo: "azylman/mirrormere", JobName: base.JobName, CommitSHA: base.CommitSHA}, pfx: "flux"},
		{name: "different job", evt: DeployEvent{Event: base.Event, Repo: base.Repo, JobName: "synapse", CommitSHA: base.CommitSHA}, pfx: "flux"},
		{name: "different sha", evt: DeployEvent{Event: base.Event, Repo: base.Repo, JobName: base.JobName, CommitSHA: "fedcba654321"}, pfx: "flux"},
	}

	for _, tc := range cases {
		assert.NotEqual(t, baseKey, deployEventIdempotencyKey(tc.evt, tc.pfx), "case %q collided with base idempotency key %q", tc.name, baseKey)
	}
}

func TestOwnedDeployViewFailureClassification(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		noURL        bool
		callCode     int
		callBody     string
		wantFailed   bool
		wantTerminal bool
		wantErrSub   string
	}{
		{name: "server error is retryable", callCode: http.StatusServiceUnavailable, callBody: "unavailable", wantFailed: true, wantErrSub: "restate deploy view azylman/aerial#42:"},
		{name: "no restate url is retryable", noURL: true, wantFailed: true},
		{name: "client error is terminal", callCode: http.StatusNotFound, callBody: `{"message":"not found"}`, wantFailed: true, wantTerminal: true, wantErrSub: "restate deploy view azylman/aerial#42:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress := &ownedIngress{sendCode: http.StatusAccepted, callCode: tc.callCode, callBody: tc.callBody}
			cfg := Config{}
			if !tc.noURL {
				cfg.RestateURL = ingress.serve(t)
			}
			srv := NewRouterServer(fixedConfig(cfg), nil)
			_, err := srv.ownedDeployView(ownedCtx(), "azylman/aerial", 42)
			require.Error(t, err)
			failed, terminal := restateSendFailure(err)
			assert.Equal(t, tc.wantFailed, failed)
			assert.Equal(t, tc.wantTerminal, terminal)
			if tc.wantErrSub != "" {
				assert.ErrorContains(t, err, tc.wantErrSub)
			}
		})
	}
}

func TestHandleDeployJobRestateReadClassification(t *testing.T) {
	t.Parallel()
	payload, err := json.Marshal(DeployWebhookArgs{
		Event: DeployEvent{
			Event:      eventDeploySuccess,
			SourceKind: "Deployment",
			JobName:    "eri",
			Repo:       "azylman/aerial",
			PRNumber:   42,
			CommitSHA:  ownedMerge,
		},
	})
	require.NoError(t, err)

	tests := []struct {
		name         string
		delivered    uint64
		callCode     int
		callBody     string
		wantErr      bool
		wantTerm     bool
		wantNak      bool
		wantNakDelay time.Duration
	}{
		{name: "transient 503 uses restate retry budget past 5 deliveries", delivered: maxDeliverDeployWebhook, callCode: http.StatusServiceUnavailable, callBody: "unavailable", wantErr: true, wantNak: true, wantNakDelay: 16 * time.Second},
		{name: "terminal 404 drops job immediately", delivered: 1, callCode: http.StatusNotFound, callBody: `{"message":"not found"}`, wantTerm: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: tc.callCode, callCode: tc.callCode, callBody: tc.callBody}, "{}")
			msg := &pubsubtest.Message{Payload: payload, Subj: "aerial.jobs.synapse.deploy", Delivered: tc.delivered}
			err := h.srv.HandleDeployJob(context.Background(), msg)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantTerm, msg.Termed())
			nakDelay, naked := msg.NakDelay()
			assert.Equal(t, tc.wantNak, naked)
			assert.Equal(t, tc.wantNakDelay, nakDelay)
		})
	}
}

func TestProcessOwnedMainWorkflowRunReleaseWorkflows(t *testing.T) {
	t.Parallel()
	const aerialPRKey = "/PRObject/azylman%2Faerial%2342/"
	tests := []struct {
		name       string
		action     string
		status     string
		conclusion string
		path       string
		wantPaths  []string
		wantBodies []string
	}{
		{
			name:       "desktop release requested forwards raw to HandleMainWorkflowRun",
			action:     "requested",
			status:     "queued",
			path:       ".github/workflows/desktop-macos-release.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/desktop-macos-release.yml"`, `"status":"queued"`},
		},
		{
			name:       "local vm image in_progress forwards raw to HandleMainWorkflowRun",
			action:     "in_progress",
			status:     "in_progress",
			path:       ".github/workflows/local-vm-image.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/local-vm-image.yml"`, `"status":"in_progress"`},
		},
		{
			name:       "desktop release completed success forwards raw to HandleMainWorkflowRun",
			action:     ghStatusCompleted,
			status:     ghStatusCompleted,
			conclusion: conclusionSuccess,
			path:       ".github/workflows/desktop-macos-release.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/desktop-macos-release.yml"`, `"conclusion":"success"`},
		},
		{
			name:       "base images completed success forwards raw to HandleMainWorkflowRun",
			action:     ghStatusCompleted,
			status:     ghStatusCompleted,
			conclusion: conclusionSuccess,
			path:       ".github/workflows/base-images.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/base-images.yml"`, `"conclusion":"success"`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress := &ownedIngress{sendCode: http.StatusAccepted}
			h := newOwnedHarness(t, Config{Bots: map[string]BotConfig{"aerial": {DefaultOwner: true}}}, ingress, "{}")
			p := GitHubWorkflowRunPayload{Action: tc.action}
			p.Repository.FullName = "azylman/aerial"
			p.WorkflowRun.ID = 99
			p.WorkflowRun.Path = tc.path
			p.WorkflowRun.HeadSHA = ownedMerge
			p.WorkflowRun.HeadBranch = "main"
			p.WorkflowRun.Status = tc.status
			p.WorkflowRun.Conclusion = tc.conclusion
			res := &ResolvedGitHubEvent{
				Repo:       "azylman/aerial",
				PRNumber:   42,
				HeadSHA:    ownedMerge,
				Branch:     "main",
				Conclusion: tc.conclusion,
			}
			require.NoError(t, h.srv.processOwnedMainWorkflowRun(ownedCtx(), p, res, "feat/release"))
			paths, bodies := h.ingress.sends()
			require.Equal(t, tc.wantPaths, paths)
			for _, sub := range tc.wantBodies {
				assert.Contains(t, bodies[0], sub)
			}
		})
	}
}
