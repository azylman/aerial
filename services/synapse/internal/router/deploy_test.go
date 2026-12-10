package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsubtest"
)

const (
	cfgPRKey   = "/PRObject/azylman%2Faerial-config%2342/"
	cfgRepoKey = "/RepoObject/azylman%2Faerial-config/"
)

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
			_, err := h.srv.ProcessDeployEvent(ownedCtx(), tc.evt)
			require.Equal(t, tc.wantErr, err != nil, "ProcessDeployEvent() err = %v, wantErr %v", err, tc.wantErr)
			assertOwnedDeploy(t, h, tc.wantPaths, tc.wantBodies, tc.wantEffects)
			assert.Equal(t, tc.wantBusEvent, h.triggerEvents())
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

func TestHandleFluxWebhook(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		body       string
		busErr     error
		wantStatus int
		wantJobs   int
		wantRepo   string
	}{
		{
			name:       "invalid json returns 400",
			body:       `{invalid`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unhandled alert returns 200 ignored",
			body:       `{"involvedObject":{"kind":"GitRepository","name":"aerial","namespace":"flux-system"},"reason":"Progressing","severity":"info"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "kustomization alert without payload repo leaves repo empty for router resolution",
			body:       `{"involvedObject":{"kind":"Kustomization","name":"aerial-core","namespace":"flux-system"},"reason":"ReconciliationSucceeded","severity":"info","metadata":{"revision":"main@sha1:abc123"}}`,
			wantStatus: http.StatusAccepted,
			wantJobs:   1,
			wantRepo:   "",
		},
		{
			name:       "kustomization alert with bare payload repo qualifies with github owner",
			body:       `{"repo":"aerial","involvedObject":{"kind":"Kustomization","name":"aerial-core","namespace":"flux-system"},"reason":"ReconciliationSucceeded","severity":"info"}`,
			wantStatus: http.StatusAccepted,
			wantJobs:   1,
			wantRepo:   "azylman/aerial",
		},
		{
			name:       "bus publish error returns 500",
			body:       `{"involvedObject":{"kind":"Kustomization","name":"aerial-core","namespace":"flux-system"},"reason":"ReconciliationSucceeded","severity":"info"}`,
			busErr:     fmt.Errorf("nats down"),
			wantStatus: http.StatusInternalServerError,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := &mockEventBus{err: tc.busErr}
			srv := newTestRouter(Config{GitHubOwner: "azylman"}, nil, nil, bus)
			rec := doHTTPRequest(srv.Routes(), http.MethodPost, "/webhooks/flux", strings.NewReader(tc.body), nil)
			require.Equal(t, tc.wantStatus, rec.Code)
			require.Len(t, bus.insertedDeployJobs, tc.wantJobs)
			if tc.wantJobs > 0 {
				assert.Equal(t, tc.wantRepo, bus.insertedDeployJobs[0].Event.Repo)
				assert.NotNil(t, bus.insertedDeployJobs[0].Event.InvolvedObject)
			}
		})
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
			name:       "release workflow requested forwards raw with status",
			action:     "requested",
			status:     "queued",
			path:       ".github/workflows/desktop-macos-release.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/desktop-macos-release.yml"`, `"status":"queued"`},
		},
		{
			name:       "release workflow completed success forwards raw with conclusion",
			action:     ghStatusCompleted,
			status:     ghStatusCompleted,
			conclusion: conclusionSuccess,
			path:       ".github/workflows/desktop-macos-release.yml",
			wantPaths:  []string{aerialPRKey + "HandleMainWorkflowRun/send"},
			wantBodies: []string{`"workflow_path":".github/workflows/desktop-macos-release.yml"`, `"conclusion":"success"`},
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
