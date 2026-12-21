package prflow

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/githubapitest"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/eritest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

func newSpyChunk(chunk *model.VanadisChunk, failCount int) []model.VanadisChunk {
	if chunk == nil {
		return nil
	}
	c := *chunk
	c.ID, c.BuildID, c.CIFailCount = "c1", "b1", failCount
	if c.Effort == "" {
		c.Effort = effortMedium
	}
	return []model.VanadisChunk{c}
}

type prCheckResetCase struct {
	name        string
	event       string
	ev          prwire.PRLifecycleEvent
	execNil     bool
	storeNil    bool
	apiStatus   int
	apiBody     string
	chunk       *model.VanadisChunk
	checkErr    error
	getBuildErr error
	wantErr     string
	wantBanners []string
	wantResets  []string
	wantChecks  []string
}

func prCheckResetCases() []prCheckResetCase {
	headAPI := `{"state":"open","merged":false,"head":{"sha":"sha-2"}}`
	return []prCheckResetCase{
		{name: "opened resets check state", event: "opened", ev: prwire.PRLifecycleEvent{Event: "opened"}, execNil: true, wantResets: []string{"c1::"}},
		{name: "opened with executor and chunk resets check state for head sha", event: "opened", ev: prwire.PRLifecycleEvent{Repo: "owner/repo", PRNumber: 12, HeadSHA: "sha-2"}, chunk: &model.VanadisChunk{Repo: "owner/repo"}, apiStatus: http.StatusOK, apiBody: headAPI, wantResets: []string{"c1:sha-2:"}},
		{name: "opened with nil store and executor is a no-op", event: "opened", ev: prwire.PRLifecycleEvent{Event: "opened"}, execNil: true, storeNil: true},
		{name: "synchronize validates head against GitHub and resets check state", event: "synchronize", ev: prwire.PRLifecycleEvent{Repo: "owner/repo", PRNumber: 12, HeadSHA: "sha-2"}, apiStatus: http.StatusOK, apiBody: headAPI, wantResets: []string{"c1:sha-2:"}},
		{name: "synchronize superseded head rejected without reset", event: "synchronize", ev: prwire.PRLifecycleEvent{Repo: "owner/repo", PRNumber: 12, HeadSHA: "sha-1"}, apiStatus: http.StatusOK, apiBody: headAPI, wantErr: lifecycleSkipped},
		{name: "check_updated records check state", event: "check_updated", ev: prwire.PRLifecycleEvent{Event: "check_updated", HeadSHA: "sha-9", CheckName: "lint", CheckState: "passed"}, execNil: true, wantChecks: []string{"c1:sha-9:lint:passed"}},
		{name: "unknown event is ignored", event: "labeled", ev: prwire.PRLifecycleEvent{Event: "labeled"}, execNil: true, wantChecks: []string{}},
		{name: "check_failed skipped write with nil executor", event: "check_failed", ev: prwire.PRLifecycleEvent{HeadSHA: "new", CheckName: "lint"}, execNil: true, checkErr: ErrPRTransitionSkipped, getBuildErr: errLifecycleRead, wantErr: lifecycleSkipped},
		{name: "check_failed failed write with nil executor", event: "check_failed", ev: prwire.PRLifecycleEvent{HeadSHA: "new", CheckName: "lint"}, execNil: true, checkErr: errLifecycleDB, getBuildErr: errLifecycleRead, wantErr: "db error"},
		{name: "ci_failed with nil executor records banner only", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), execNil: true, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed with nil store and executor is a no-op", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), execNil: true, storeNil: true},
		{name: "ci_failed gate aggregator check is ignored", event: "ci_failed", ev: ciFailEv("CI Gate", "sha-1"), wantChecks: []string{}},
		{name: "ci_failed check with suffix gate is ignored", event: "ci_failed", ev: ciFailEv("Build Gate", "sha-1"), wantChecks: []string{}},
	}
}

func TestFlow_HandlePREventType_CheckAndHeadReset(t *testing.T) {
	t.Parallel()
	for _, tc := range prCheckResetCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{getBuildErr: tc.getBuildErr, err: tc.checkErr}
			spy.chunks = newSpyChunk(tc.chunk, 0)
			eri := &eritest.Client{SimulateActive: true}
			var st store.VanadisStore = spy
			if tc.storeNil {
				st = nil
			}
			var exec *executor.Executor
			if !tc.execNil {
				exec = newLifecycleExecutor(t, eri, nil, tc.apiStatus, tc.apiBody)
			}
			f := NewFlow(st, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", tc.event, tc.ev)
			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantBanners, spy.banners)
			assert.Equal(t, tc.wantResets, spy.resets)
			if tc.wantChecks != nil {
				assert.ElementsMatch(t, tc.wantChecks, spy.calls)
			}
			assert.Nil(t, eri.LastDispatch)
		})
	}
}

type prCIFailRemediationCase struct {
	name                 string
	ev                   prwire.PRLifecycleEvent
	extraEvents          []prwire.PRLifecycleEvent
	chunk                *model.VanadisChunk
	failCount            int
	apiRoutes            map[string][]githubapitest.Response
	dispatchErr          error
	activeDispatchID     string
	wantChecks           []string
	wantBanners          []string
	wantWidget           string
	wantDispatchID       string
	wantSkipActive       *bool
	wantSHA              string
	wantPrompt           string
	noFailCountIncrement bool
}

func prCIFailRemediationCases() []prCIFailRemediationCase {
	no := false
	sameHead := []prwire.PRLifecycleEvent{
		ciFailEv("check-2", "abcdef1234"), ciFailEv("check-3", "abcdef1234"),
		ciFailEv("check-4", "abcdef1234"), ciFailEv("check-5", "abcdef1234"), ciFailEv("check-6", "abcdef1234"),
	}
	sameHeadBanners := []string{
		`c1:ci_failed:CI check "check-1" failed`, `c1:ci_failed:CI check "check-2" failed`,
		`c1:ci_failed:CI check "check-3" failed`, `c1:ci_failed:CI check "check-4" failed`,
		`c1:ci_failed:CI check "check-5" failed`, `c1:ci_failed:CI check "check-6" failed`,
	}
	coalescedJobs := map[string][]githubapitest.Response{
		"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
			{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"},{"id":11,"name":"test","status":"completed","conclusion":"failure"}]}`},
		},
		"GET /repos/example-owner/aerial/actions/jobs/10/logs": {{Status: http.StatusOK, Body: "lint syntax error"}},
		"GET /repos/example-owner/aerial/actions/jobs/11/logs": {{Status: http.StatusOK, Body: "test panic"}},
	}

	return []prCIFailRemediationCase{
		{
			name: "ci_failed within cap dispatches background remediation, increments count and syncs widget", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 1,
			wantChecks: []string{"c1:abcdef1234:unit-tests:failed"}, wantBanners: []string{lifecycleCIBanner}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-2", wantSkipActive: &no, wantWidget: `CI check "unit-tests" failed — remediation in progress`,
		},
		{
			name: "six failing checks on same head start once and steer subsequent distinct failures without extra fail count", ev: ciFailEv("check-1", "abcdef1234"), extraEvents: sameHead,
			wantBanners: sameHeadBanners, wantDispatchID: executor.CIRemediationSteerDispatchID("c1", "abcdef1234", "check-6"), wantSkipActive: &no, wantPrompt: "[VANADIS CI REMEDIATION — ADDITIONAL FAILURE]",
		},
		{
			name: "ci_failed skipped_active dispatch on first attempt returns nil without consuming remediation attempt budget", ev: ciFailEv("unit-tests", "abcdef1234"),
			dispatchErr: eriwire.ErrDispatchActive,
			wantBanners: []string{lifecycleCIBanner}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-1", wantSkipActive: &no,
		},
		{
			name: "ci_failed on new head_sha dispatches with SkipIfActive false and records RemediatedSHA", ev: ciFailEv("unit-tests", "new-head-sha"), chunk: &model.VanadisChunk{RemediatedSHA: "old-head-sha"},
			wantBanners: []string{lifecycleCIBanner}, wantDispatchID: "vanadis-c1-cifail-new-head-sha-1", wantSkipActive: &no, wantSHA: "new-head-sha",
		},
		{
			name: "sibling pending job starts remediation immediately",
			ev:   prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "lint", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123/job/10", Details: "lint failed"},
			apiRoutes: map[string][]githubapitest.Response{
				"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
					{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"},{"id":11,"name":"test","status":"in_progress","conclusion":null}]}`},
				},
			},
			wantChecks: []string{"c1:abcdef1234:lint:failed"}, wantBanners: []string{`c1:ci_failed:CI check "lint" failed`}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-1", wantSkipActive: &no, wantWidget: `CI check "lint" failed — remediation in progress`,
		},
		{
			name: "duplicate check_run and trailing workflow_run on already-remediated SHA are ignored without extra dispatch",
			ev:   ciFailEv("lint", "abcdef1234"),
			extraEvents: []prwire.PRLifecycleEvent{
				ciFailEv("lint", "abcdef1234"),
				{Event: "ci_failed", CheckName: "CI", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123", Details: "workflow concluded with failure"},
			},
			apiRoutes: map[string][]githubapitest.Response{
				"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
					{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"}]}`},
				},
				"GET /repos/example-owner/aerial/actions/jobs/10/logs": {{Status: http.StatusOK, Body: "lint syntax error"}},
			},
			wantBanners:    []string{`c1:ci_failed:CI check "lint" failed`, `c1:ci_failed:CI check "lint" failed`, `c1:ci_failed:CI check "CI" failed`},
			wantDispatchID: "vanadis-c1-cifail-abcdef1234-1",
			wantSkipActive: &no,
			wantWidget:     `CI check "CI" failed — remediation in progress`,
		},
		{
			name: "second distinct check failing on same SHA at remediation cap steers without incrementing or failing chunk",
			ev:   ciFailEv("roborev", "abcdef1234"),
			chunk: &model.VanadisChunk{
				HeadSHA:       "abcdef1234",
				RemediatedSHA: "abcdef1234",
				CIChecks:      map[string]string{"lint": "failed"},
			},
			failCount:            executor.MaxCIRemediationAttempts,
			activeDispatchID:     "vanadis-c1-cifail-abcdef1234-5",
			wantChecks:           []string{"c1:abcdef1234:roborev:failed"},
			wantBanners:          []string{`c1:ci_failed:CI check "roborev" failed`},
			wantDispatchID:       executor.CIRemediationSteerDispatchID("c1", "abcdef1234", "roborev"),
			wantSkipActive:       &no,
			wantPrompt:           "[VANADIS CI REMEDIATION — ADDITIONAL FAILURE]",
			noFailCountIncrement: true,
		},
		{
			name:      "completed run with multiple failed jobs coalesces into single wake",
			ev:        prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "lint", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123/job/10", Details: "lint failure"},
			apiRoutes: coalescedJobs, failCount: 1,
			wantChecks: []string{"c1:abcdef1234:lint:failed", "c1:abcdef1234:test:failed"}, wantBanners: []string{`c1:ci_failed:CI check "lint" failed`, `c1:ci_failed:CI check "lint, test" failed`}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-2", wantSkipActive: &no, wantPrompt: "lint, test", wantWidget: `CI check "lint, test" failed — remediation in progress`,
		},
		{
			name: "workflow run failure does not record workflow name in ci checks",
			ev:   prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "Continuous Delivery", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123", Details: "workflow concluded with failure"},
			apiRoutes: map[string][]githubapitest.Response{
				"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
					{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"},{"id":12,"name":"CI Gate","status":"completed","conclusion":"failure"}]}`},
				},
				"GET /repos/example-owner/aerial/actions/jobs/10/logs": {{Status: http.StatusOK, Body: "lint syntax error"}},
			},
			failCount:  1,
			wantChecks: []string{"c1:abcdef1234:lint:failed"}, wantBanners: []string{`c1:ci_failed:CI check "Continuous Delivery" failed`, `c1:ci_failed:CI check "lint" failed`}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-2", wantSkipActive: &no, wantPrompt: "lint", wantWidget: `CI check "lint" failed — remediation in progress`,
		},
	}
}

func assertRemediationStoreResult(t *testing.T, spy *checkStatusSpyStore, tc prCIFailRemediationCase) {
	t.Helper()
	assert.Equal(t, tc.wantBanners, spy.banners)
	if tc.wantChecks != nil {
		var checkCalls []string
		for _, call := range spy.calls {
			if !strings.Contains(call, ":_steered:") {
				checkCalls = append(checkCalls, call)
			}
		}
		assert.ElementsMatch(t, tc.wantChecks, checkCalls)
	}
	wantFailCalls := 0
	if tc.wantDispatchID != "" && tc.dispatchErr == nil && !tc.noFailCountIncrement {
		wantFailCalls = 1
	}
	assert.Len(t, spy.failCountCalls, wantFailCalls)
	if tc.wantSHA != "" {
		assert.Equal(t, tc.wantSHA, spy.chunk("c1").RemediatedSHA)
	}
}

func assertRemediationEriResult(t *testing.T, eri *eritest.Client, tc prCIFailRemediationCase) {
	t.Helper()
	if tc.wantWidget != "" {
		assert.NotNil(t, eri.LastUpsertCard)
	}
	if tc.wantDispatchID == "" {
		assert.Nil(t, eri.LastDispatch)
		return
	}
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, "vanadis-c1", eri.LastDispatch.SessionID)
	assert.Equal(t, "c1", eri.LastDispatch.VanadisChunkID)
	assert.Equal(t, "th-1", eri.LastDispatch.TargetID)
	assert.Equal(t, tc.wantDispatchID, eri.LastDispatch.ID)
	if tc.wantSkipActive != nil {
		assert.Equal(t, *tc.wantSkipActive, eri.LastDispatch.SkipIfActive)
	}
	if tc.wantPrompt != "" {
		assert.Contains(t, eri.LastDispatch.Prompt, tc.wantPrompt)
	}
}

func TestFlow_HandlePREventType_CIFailedRemediation(t *testing.T) {
	t.Parallel()
	for _, tc := range prCIFailRemediationCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{failCount: tc.failCount}
			spy.chunks = newSpyChunk(tc.chunk, tc.failCount)
			eri := &eritest.Client{DispatchErr: tc.dispatchErr, SimulateActive: true, ActiveDispatchID: tc.activeDispatchID}
			exec := newLifecycleExecutor(t, eri, nil, 0, "", tc.apiRoutes)
			f := NewFlow(spy, exec)
			ctx := context.Background()

			err := f.HandlePREventType(ctx, "b1", "c1", "ci_failed", tc.ev)
			for _, extra := range tc.extraEvents {
				if err != nil {
					break
				}
				err = f.HandlePREventType(ctx, "b1", "c1", extra.Event, extra)
			}
			require.NoError(t, err)
			assertRemediationStoreResult(t, spy, tc)
			assertRemediationEriResult(t, eri, tc)
		})
	}
}

func TestFlow_HandleCIFailureEvent_SteerRetryAfterTransientDispatchError(t *testing.T) {
	t.Parallel()
	spy := &checkStatusSpyStore{}
	spy.chunks = newSpyChunk(nil, 0)
	eri := &eritest.Client{SimulateActive: true}
	exec := newLifecycleExecutor(t, eri, nil, 0, "")
	f := NewFlow(spy, exec)
	ctx := context.Background()

	// First check fails and starts initial remediation.
	require.NoError(t, f.HandlePREventType(ctx, "b1", "c1", "ci_failed", ciFailEv("lint", "abcdef1234")))
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, "vanadis-c1-cifail-abcdef1234-1", eri.LastDispatch.ID)

	// Second distinct check fails on the same SHA while the initial turn is active:
	// SkipIfActive tracked dispatch returns ErrDispatchActive, then the non-skip steer fails transiently.
	eri.LastDispatch = nil
	eri.NonSkipDispatchErr = errors.New("transient eri error")
	err := f.HandlePREventType(ctx, "b1", "c1", "ci_failed", ciFailEv("test", "abcdef1234"))
	require.Error(t, err)
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, executor.CIRemediationSteerDispatchID("c1", "abcdef1234", "test"), eri.LastDispatch.ID)
	assert.False(t, eri.LastDispatch.SkipIfActive)

	// Redelivery of the second check must still dispatch the steer.
	eri.LastDispatch = nil
	eri.NonSkipDispatchErr = nil
	require.NoError(t, f.HandlePREventType(ctx, "b1", "c1", "ci_failed", ciFailEv("test", "abcdef1234")))
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, executor.CIRemediationSteerDispatchID("c1", "abcdef1234", "test"), eri.LastDispatch.ID)
	assert.False(t, eri.LastDispatch.SkipIfActive)
	assert.Len(t, spy.failCountCalls, 1)
}

func TestFlow_HandleCIFailureEvent_AtCapIdleSessionTriggersCapReached(t *testing.T) {
	t.Parallel()
	spy := &checkStatusSpyStore{failCount: executor.MaxCIRemediationAttempts}
	spy.chunks = newSpyChunk(&model.VanadisChunk{
		HeadSHA:       "abcdef1234",
		RemediatedSHA: "abcdef1234",
		SteeredChecks: []string{"roborev"},
		CIChecks:      map[string]string{"roborev": "failed"},
	}, executor.MaxCIRemediationAttempts)
	eri := &eritest.Client{SimulateActive: false}
	exec := newLifecycleExecutor(t, eri, nil, 0, "")
	f := NewFlow(spy, exec)

	require.NoError(t, f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", ciFailEv("lint", "abcdef1234")))
	assert.Nil(t, eri.LastDispatch, "idle session at cap must not start an untracked steer turn")
	assert.Equal(t, []string{lifecycleCapFail}, spy.failed)
	assert.Len(t, spy.failCountCalls, 1)
	assert.Contains(t, eri.LastPrompt, "lint")
	assert.Equal(t, "c1", eri.LastCancel)
}

func TestFlow_HandleCIFailureEvent_StandaloneRetryAfterFailedIncrement(t *testing.T) {
	t.Parallel()
	spy := &checkStatusSpyStore{failCount: 1, failCountErr: errLifecycleDB}
	spy.chunks = newSpyChunk(&model.VanadisChunk{
		HeadSHA:       "abcdef1234",
		RemediatedSHA: "abcdef1234",
		SteeredChecks: []string{"roborev"},
		CIChecks:      map[string]string{"roborev": "failed"},
	}, 1)
	eri := &eritest.Client{SimulateActive: true}
	exec := newLifecycleExecutor(t, eri, nil, 0, "")
	f := NewFlow(spy, exec)
	ctx := context.Background()

	// First delivery starts the tracked standalone turn, then fails incrementing count.
	err := f.HandlePREventType(ctx, "b1", "c1", "ci_failed", ciFailEv("lint", "abcdef1234"))
	require.ErrorIs(t, err, errLifecycleDB)
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, "vanadis-c1-cifail-abcdef1234-2", eri.LastDispatch.ID)
	assert.Equal(t, 1, spy.chunk("c1").CIFailCount)
	assert.Equal(t, []string{"roborev"}, spy.chunk("c1").SteeredChecks, "check key must not be recorded before increment succeeds")

	// Redelivery sees trackedID already active in eri, completes the increment, and does not steer.
	spy.failCountErr = nil
	require.NoError(t, f.HandlePREventType(ctx, "b1", "c1", "ci_failed", ciFailEv("lint", "abcdef1234")))
	assert.Equal(t, 2, spy.chunk("c1").CIFailCount)
	assert.Equal(t, "vanadis-c1-cifail-abcdef1234-2", eri.LastDispatch.ID)
	assert.Contains(t, spy.chunk("c1").SteeredChecks, "lint")
}

func TestFlow_HandleCIFailureEvent_LateFailureWhenNoTurnActiveStartsTrackedTurn(t *testing.T) {
	t.Parallel()
	spy := &checkStatusSpyStore{failCount: 1}
	spy.chunks = newSpyChunk(&model.VanadisChunk{
		HeadSHA:       "abcdef1234",
		RemediatedSHA: "abcdef1234",
		SteeredChecks: []string{"roborev"},
		CIChecks:      map[string]string{"roborev": "failed"},
	}, 1)
	// SimulateActive=false models no active turn (initial turn already ended).
	eri := &eritest.Client{SimulateActive: false}
	exec := newLifecycleExecutor(t, eri, nil, 0, "")
	f := NewFlow(spy, exec)

	require.NoError(t, f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", ciFailEv("lint", "abcdef1234")))
	require.NotNil(t, eri.LastDispatch)
	assert.Equal(t, "vanadis-c1-cifail-abcdef1234-2", eri.LastDispatch.ID)
	assert.True(t, eri.LastDispatch.SkipIfActive)
	assert.Len(t, spy.failCountCalls, 1)
}

type statusFaultEriClient struct {
	*eritest.Client

	statusErr error
}

func (c *statusFaultEriClient) DispatchStatus(ctx context.Context, chunkID string) (ericlient.DispatchSessionStatus, error) {
	if c.statusErr != nil {
		return ericlient.DispatchSessionStatus{}, c.statusErr
	}
	return c.Client.DispatchStatus(ctx, chunkID)
}

func TestFlow_HandleCIFailureEvent_SameSHAReFailureOnAlreadyFailedCheck(t *testing.T) {
	t.Parallel()
	statusErr := errors.New("eri status unavailable")
	tests := []struct {
		name             string
		failCount        int
		simulateActive   bool
		activeDispatchID string
		dispatchErr      error
		statusErr        error
		wantErr          error
		wantDispatchID   string
		wantFailCalls    int
		wantFailed       []string
		wantPromptSubstr string
		wantWidget       bool
	}{
		{
			name:             "active dispatch remains dedup no-op without consuming attempt budget",
			failCount:        1,
			simulateActive:   true,
			activeDispatchID: "vanadis-c1-cifail-abcdef1234-1",
			wantWidget:       true,
		},
		{
			name:           "inactive dispatch below cap starts fresh tracked remediation and increments count",
			failCount:      1,
			simulateActive: false,
			wantDispatchID: "vanadis-c1-cifail-abcdef1234-2",
			wantFailCalls:  1,
			wantWidget:     true,
		},
		{
			name:           "concurrent turn becoming active during dispatch falls back to widget sync",
			failCount:      1,
			simulateActive: false,
			dispatchErr:    eriwire.ErrDispatchActive,
			wantDispatchID: "vanadis-c1-cifail-abcdef1234-2",
			wantWidget:     true,
		},
		{
			name:             "inactive dispatch at cap triggers cap reached and wakes thread",
			failCount:        executor.MaxCIRemediationAttempts,
			simulateActive:   false,
			wantFailCalls:    1,
			wantFailed:       []string{lifecycleCapFail},
			wantPromptSubstr: "roborev",
		},
		{
			name:      "chunk dispatch status error propagates for retry",
			failCount: 1,
			statusErr: statusErr,
			wantErr:   statusErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{failCount: tc.failCount}
			spy.chunks = newSpyChunk(&model.VanadisChunk{
				HeadSHA:       "abcdef1234",
				RemediatedSHA: "abcdef1234",
				SteeredChecks: []string{"roborev"},
				CIChecks:      map[string]string{"roborev": "failed"},
			}, tc.failCount)
			baseEri := &eritest.Client{
				DispatchErr:      tc.dispatchErr,
				SimulateActive:   tc.simulateActive,
				ActiveDispatchID: tc.activeDispatchID,
			}
			eri := &statusFaultEriClient{Client: baseEri, statusErr: tc.statusErr}
			exec := executor.NewExecutor(t.TempDir(), eri, nil, "token", "example-owner", nil)
			f := NewFlow(spy, exec)

			err := f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", ciFailEv("roborev", "abcdef1234"))
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.Nil(t, baseEri.LastDispatch)
				assert.Empty(t, spy.failCountCalls)
				return
			}
			require.NoError(t, err)
			assert.Len(t, spy.failCountCalls, tc.wantFailCalls)
			assert.Equal(t, tc.wantFailed, spy.failed)
			if tc.wantDispatchID != "" {
				require.NotNil(t, baseEri.LastDispatch)
				assert.Equal(t, tc.wantDispatchID, baseEri.LastDispatch.ID)
				assert.True(t, baseEri.LastDispatch.SkipIfActive)
			} else {
				assert.Nil(t, baseEri.LastDispatch)
			}
			if tc.wantPromptSubstr != "" {
				assert.Contains(t, baseEri.LastPrompt, tc.wantPromptSubstr)
				assert.Equal(t, "c1", baseEri.LastCancel)
			}
			if tc.wantWidget {
				assert.NotNil(t, baseEri.LastUpsertCard)
			}
		})
	}
}

func TestDispatchedCheckKeysForHeadAndRecord(t *testing.T) {
	t.Parallel()
	// Mismatched head SHA returns nil.
	assert.Nil(t, dispatchedCheckKeysForHead(model.VanadisChunk{
		HeadSHA:       "old-sha",
		SteeredChecks: []string{"lint"},
		CIChecks:      map[string]string{"lint": "failed"},
	}, "new-sha"))

	// _steered keys round-tripped through ApplyRawChunkCIChecks survive store reads
	// and take precedence over raw failed keys without leaking into CIChecks.
	var roundTripped model.VanadisChunk
	buildplan.ApplyRawChunkCIChecks(&roundTripped, []byte(`{"_head_sha":"abc","_steered:lint":"sent","test":"failed"}`))
	assert.Equal(t, []string{"lint"}, roundTripped.SteeredChecks)
	assert.Equal(t, map[string]string{"test": "failed"}, roundTripped.CIChecks)
	assert.Equal(t, map[string]struct{}{"lint": {}}, dispatchedCheckKeysForHead(roundTripped, "abc"))

	// Legacy chunk without _steered keys falls back to non-internal failed keys.
	legacy := dispatchedCheckKeysForHead(model.VanadisChunk{
		HeadSHA:  "abc",
		CIChecks: map[string]string{"_meta": "failed", "pass": "passed", "RoboRev Code Review": "failed"},
	}, "abc")
	assert.Equal(t, map[string]struct{}{"roborev": {}}, legacy)

	// recordDispatchedCheckKeys handles nil store, deduplication, blank names, and store errors.
	NewFlow(nil, nil).recordDispatchedCheckKeys(context.Background(), "c1", "abc", []string{"lint"})
	spy := &checkStatusSpyStore{err: errLifecycleDB}
	NewFlow(spy, nil).recordDispatchedCheckKeys(context.Background(), "c1", "abc", []string{"", "lint", "lint"})
	assert.Equal(t, []string{"c1:abc:_steered:lint:sent"}, spy.calls)
}

type prCIFailRemediationErrorCase struct {
	name           string
	ev             prwire.PRLifecycleEvent
	apiStatus      int
	apiRoutes      map[string][]githubapitest.Response
	dispatchErr    error
	bannerErr      error
	checkErr       error
	getBuildErr    error
	failCountErr   error
	wantErr        string
	wantBanners    []string
	wantChecks     []string
	wantDispatchID string
	wantFailCalls  int
}

func prCIFailRemediationErrorCases() []prCIFailRemediationErrorCase {
	cdRoutes := map[string][]githubapitest.Response{
		"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
			{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"}]}`},
		},
		"GET /repos/example-owner/aerial/actions/jobs/10/logs": {{Status: http.StatusOK, Body: "lint syntax error"}},
	}

	return []prCIFailRemediationErrorCase{
		{
			name: "ci_failed dispatch transport error propagates without consuming remediation attempt budget", ev: ciFailEv("unit-tests", "abcdef1234"), dispatchErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleCIBanner}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-1", wantFailCalls: 0,
		},
		{
			name: "ci_failed details API error propagates before dispatch", ev: prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "roborev", HeadSHA: "abc123", Repo: "aerial", PRNumber: 42, Details: "failure"}, apiStatus: http.StatusInternalServerError,
			wantErr: "500", wantBanners: []string{`c1:ci_failed:CI check "roborev" failed`},
		},
		{
			name: "ci_failed banner update error propagates", ev: ciFailEv("unit-tests", "abcdef1234"), bannerErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleCIBanner},
		},
		{
			name: "ci_failed get build error propagates", ev: ciFailEv("unit-tests", "abcdef1234"), getBuildErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleCIBanner},
		},
		{
			name: "ci_failed increment count error after accepted dispatch propagates", ev: ciFailEv("unit-tests", "abcdef1234"), failCountErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleCIBanner}, wantDispatchID: "vanadis-c1-cifail-abcdef1234-1", wantFailCalls: 1,
		},
		{
			name:      "coalesced check record error propagates",
			ev:        prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "Continuous Delivery", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123", Details: "workflow concluded with failure"},
			apiRoutes: cdRoutes, checkErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{`c1:ci_failed:CI check "Continuous Delivery" failed`},
		},
		{
			name:      "coalesced banner update error propagates",
			ev:        prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "Continuous Delivery", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123", Details: "workflow concluded with failure"},
			apiRoutes: cdRoutes, bannerErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{`c1:ci_failed:CI check "Continuous Delivery" failed`}, wantChecks: []string{},
		},
	}
}

func TestFlow_HandlePREventType_CIFailedRemediationErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range prCIFailRemediationErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{
				getBuildErr:  tc.getBuildErr,
				bannerErr:    tc.bannerErr,
				err:          tc.checkErr,
				failCountErr: tc.failCountErr,
			}
			spy.chunks = newSpyChunk(nil, 0)
			eri := &eritest.Client{DispatchErr: tc.dispatchErr, SimulateActive: true}
			exec := newLifecycleExecutor(t, eri, nil, tc.apiStatus, "", tc.apiRoutes)
			f := NewFlow(spy, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", tc.ev)
			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantBanners, spy.banners)
			if tc.wantChecks != nil {
				assert.ElementsMatch(t, tc.wantChecks, spy.calls)
			}
			assert.Len(t, spy.failCountCalls, tc.wantFailCalls)
			if tc.wantDispatchID != "" {
				require.NotNil(t, eri.LastDispatch)
				assert.Equal(t, "vanadis-c1", eri.LastDispatch.SessionID)
				assert.Equal(t, "c1", eri.LastDispatch.VanadisChunkID)
				assert.Equal(t, "th-1", eri.LastDispatch.TargetID)
				assert.Equal(t, tc.wantDispatchID, eri.LastDispatch.ID)
				assert.False(t, eri.LastDispatch.SkipIfActive)
			} else {
				assert.Nil(t, eri.LastDispatch)
			}
		})
	}
}

type prCIFailCapCase struct {
	name              string
	ev                prwire.PRLifecycleEvent
	extraEvents       []prwire.PRLifecycleEvent
	chunk             *model.VanadisChunk
	failCount         int
	agent             string
	apiRoutes         map[string][]githubapitest.Response
	wantFailed        []string
	wantBanners       []string
	wantChecks        []string
	wantFailCalls     int
	wantCIFailCount   int
	wantRemediatedSHA string
	wantDispatch      bool
	wantPromptKey     string
	wantPromptKeys    []string
}

func prCIFailCapReachedCases() []prCIFailCapCase {
	trailing := []prwire.PRLifecycleEvent{ciFailEv("unit-tests", "abcdef1234")}
	trailingThenNewHead := append(append([]prwire.PRLifecycleEvent{}, trailing...), ciFailEv("unit-tests", "feeedd9876"))
	newHeadRetry := append(append([]prwire.PRLifecycleEvent{}, trailingThenNewHead...), ciFailEv("unit-tests", "feeedd9876"))

	return []prCIFailCapCase{
		{
			name: "ci_failed exceeding cap marks chunk failed and sends alert message", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
			wantPromptKey: "vanadis-ci-cap:c1:abcdef1234:6",
		},
		{
			name: "ci_failed tripping cap increments fail count without overwriting RemediatedSHA", ev: ciFailEv("unit-tests", "new-failing-sha"), failCount: 5, chunk: &model.VanadisChunk{RemediatedSHA: "attempt5-active-sha"},
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1, wantRemediatedSHA: "attempt5-active-sha",
			wantPromptKey: "vanadis-ci-cap:c1:new-failing-sha:6",
		},
		{
			name: "ci_failed retry with failCount 6 skips increment and completes cap reached", ev: ciFailEv("unit-tests", "new-failing-sha"), failCount: 6, chunk: &model.VanadisChunk{RemediatedSHA: "attempt5-active-sha"},
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantRemediatedSHA: "attempt5-active-sha",
			wantPromptKey: "vanadis-ci-cap:c1:new-failing-sha:6",
		},
		{
			name: "trailing same-SHA failure at cap neither increments, fails nor cancels the active remediation", ev: ciFailEv("unit-tests", "abcdef1234"), extraEvents: trailing, failCount: 4,
			wantBanners: []string{lifecycleCIBanner, lifecycleCIBanner}, wantFailCalls: 1, wantCIFailCount: 5, wantDispatch: true,
		},
		{
			name: "new head after trailing same-SHA failure trips cap and keeps RemediatedSHA", ev: ciFailEv("unit-tests", "abcdef1234"), extraEvents: trailingThenNewHead, failCount: 4,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner, lifecycleCIBanner, lifecycleCIBanner}, wantFailCalls: 2, wantCIFailCount: 6, wantDispatch: true, wantRemediatedSHA: "abcdef1234",
			wantPromptKey: "vanadis-ci-cap:c1:feeedd9876:6",
		},
		{
			name: "retry of the cap-tripping head does not increment again", ev: ciFailEv("unit-tests", "abcdef1234"), extraEvents: newHeadRetry, failCount: 4,
			wantFailed: []string{lifecycleCapFail, lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner, lifecycleCIBanner, lifecycleCIBanner, lifecycleCIBanner}, wantFailCalls: 2, wantCIFailCount: 6, wantDispatch: true,
			wantPromptKey:  "vanadis-ci-cap:c1:feeedd9876:6",
			wantPromptKeys: []string{"vanadis-ci-cap:c1:feeedd9876:6", "vanadis-ci-cap:c1:feeedd9876:6"},
		},
		{
			name: "ci_failed exceeding cap dispatches with build agent", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, agent: "reviewer-bot",
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
			wantPromptKey: "vanadis-ci-cap:c1:abcdef1234:6",
		},
		{
			name: "ci_failed exceeding cap with mixed-case head SHA lowercases wake key", ev: ciFailEv("unit-tests", "AbCdEf1234"), failCount: 5,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
			wantPromptKey: "vanadis-ci-cap:c1:abcdef1234:6",
		},
		{
			name: "ci_failed exceeding cap with run jobs marks chunk failed and alerts",
			ev:   prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "lint", HeadSHA: "abcdef1234", Repo: "aerial", PRNumber: 42, CheckURL: "https://github.com/example-owner/aerial/actions/runs/123/job/10", Details: "lint failure"},
			apiRoutes: map[string][]githubapitest.Response{
				"GET /repos/example-owner/aerial/actions/runs/123/jobs?filter=latest&per_page=100": {
					{Status: http.StatusOK, Body: `{"jobs":[{"id":10,"name":"lint","status":"completed","conclusion":"failure"},{"id":11,"name":"test","status":"completed","conclusion":"failure"}]}`},
				},
				"GET /repos/example-owner/aerial/actions/jobs/10/logs": {{Status: http.StatusOK, Body: "lint syntax error"}},
				"GET /repos/example-owner/aerial/actions/jobs/11/logs": {{Status: http.StatusOK, Body: "test panic"}},
			},
			failCount:  5,
			wantChecks: []string{"c1:abcdef1234:lint:failed", "c1:abcdef1234:test:failed"}, wantBanners: []string{`c1:ci_failed:CI check "lint" failed`, `c1:ci_failed:CI check "lint, test" failed`}, wantFailed: []string{lifecycleCapFail}, wantFailCalls: 1,
			wantPromptKey: "vanadis-ci-cap:c1:abcdef1234:6",
		},
	}
}

func assertCapReachedStore(t *testing.T, spy *checkStatusSpyStore, tc prCIFailCapCase) {
	t.Helper()
	assert.Equal(t, tc.wantFailed, spy.failed)
	assert.Equal(t, tc.wantBanners, spy.banners)
	if tc.wantChecks != nil {
		assert.ElementsMatch(t, tc.wantChecks, spy.calls)
	}
	assert.Len(t, spy.failCountCalls, tc.wantFailCalls)
	if tc.wantCIFailCount != 0 {
		assert.Equal(t, tc.wantCIFailCount, spy.chunk("c1").CIFailCount)
	}
	if tc.wantRemediatedSHA != "" {
		assert.Equal(t, tc.wantRemediatedSHA, spy.chunk("c1").RemediatedSHA)
	}
}

func assertCapReachedEri(t *testing.T, eri *eritest.Client, tc prCIFailCapCase, capPrompt string) {
	t.Helper()
	if len(tc.wantFailed) > 0 {
		assert.Contains(t, eri.LastPrompt, "failed")
		assert.NotContains(t, eri.LastPrompt, capPrompt)
		assert.Contains(t, eri.LastPromptContext, capPrompt)
		assert.Equal(t, "th-1", eri.LastThreadID)
		assert.Equal(t, tc.wantPromptKey, eri.LastPromptKey)
		if tc.wantPromptKeys != nil {
			assert.Equal(t, tc.wantPromptKeys, eri.PromptKeys)
		}
		assert.Equal(t, "c1", eri.LastCancel)
		if tc.agent != "" {
			assert.Equal(t, tc.agent, eri.CancelAgent)
		}
		assert.NotNil(t, eri.LastUpsertCard)
	} else {
		assert.Empty(t, eri.LastPrompt)
		assert.Empty(t, eri.LastPromptContext)
		assert.Empty(t, eri.LastPromptKey)
		assert.Empty(t, eri.LastCancel)
	}
	if tc.wantDispatch {
		require.NotNil(t, eri.LastDispatch)
	} else {
		assert.Nil(t, eri.LastDispatch)
	}
}

func TestFlow_HandlePREventType_CIFailedCapReached(t *testing.T) {
	t.Parallel()
	capPrompt := "[VANADIS INLINE THREAD CI REMEDIATION — MANDATORY]"
	for _, tc := range prCIFailCapReachedCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{failCount: tc.failCount, agent: tc.agent}
			spy.chunks = newSpyChunk(tc.chunk, tc.failCount)
			eri := &eritest.Client{SimulateActive: true}
			exec := newLifecycleExecutor(t, eri, nil, 0, "", tc.apiRoutes)
			f := NewFlow(spy, exec)
			ctx := context.Background()

			err := f.HandlePREventType(ctx, "b1", "c1", "ci_failed", tc.ev)
			for _, extra := range tc.extraEvents {
				if err != nil {
					break
				}
				err = f.HandlePREventType(ctx, "b1", "c1", extra.Event, extra)
			}
			require.NoError(t, err)
			assertCapReachedStore(t, spy, tc)
			assertCapReachedEri(t, eri, tc, capPrompt)
		})
	}
}

func TestFlow_HandleCIRemediationCapReached_DistinctKeysAcrossReopen(t *testing.T) {
	t.Parallel()
	t1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	spy := &checkStatusSpyStore{failCount: 6}
	spy.chunks = newSpyChunk(&model.VanadisChunk{HeadSHA: "abcdef1234", CompletedAt: t1}, 6)
	eri := &eritest.Client{SimulateActive: true}
	exec := newLifecycleExecutor(t, eri, nil, 0, "")
	f := NewFlow(spy, exec)
	ev := ciFailEv("unit-tests", "abcdef1234")

	// First cap failure and a replay/resume of the same failure keep the same key.
	require.NoError(t, f.HandleCIRemediationCapReached(context.Background(), "c1", 6, ev))
	require.NoError(t, f.HandleCIRemediationCapReached(context.Background(), "c1", 6, ev))

	// A second cap failure on the same head after reopen gets a new CompletedAt and a distinct key.
	spy.chunk("c1").CompletedAt = t2
	require.NoError(t, f.HandleCIRemediationCapReached(context.Background(), "c1", 6, ev))

	assert.Equal(t, []string{
		"vanadis-ci-cap:c1:abcdef1234:6:2026-11-30T10:00:00Z",
		"vanadis-ci-cap:c1:abcdef1234:6:2026-11-30T10:00:00Z",
		"vanadis-ci-cap:c1:abcdef1234:6:2026-11-30T10:01:00Z",
	}, eri.PromptKeys)
}

type prCIFailCapErrorCase struct {
	name          string
	ev            prwire.PRLifecycleEvent
	chunk         *model.VanadisChunk
	failCount     int
	unapplied     bool
	apiStatus     int
	checkErr      error
	getBuildErr   error
	failCountErr  error
	failErr       error
	wantErr       string
	wantFailed    []string
	wantBanners   []string
	wantFailCalls int
}

func prCIFailCapErrorCases() []prCIFailCapErrorCase {
	return []prCIFailCapErrorCase{
		{
			name: "ci_failed increment count error at cap propagates", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, failCountErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed record check skipped with stale head does not re-notify", ev: ciFailEv("unit-tests", "stale-sha"),
			chunk: &model.VanadisChunk{Status: "failed", Banner: lifecycleCapText, HeadSHA: "current-sha"}, checkErr: ErrPRTransitionSkipped,
			wantErr: lifecycleSkipped,
		},
		{
			name: "ci_failed record check skipped with lookup error propagates", ev: ciFailEv("unit-tests", "abcdef1234"), checkErr: ErrPRTransitionSkipped, getBuildErr: errLifecycleDB,
			wantErr: "db error",
		},
		{
			name: "ci_failed exceeding cap fail chunk error propagates", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, failErr: errLifecycleDB,
			wantErr: "db error", wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed at cap with unapplied fail chunk skips cap without cancelling", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, unapplied: true,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed exceeding cap failure details error propagates", ev: prwire.PRLifecycleEvent{Event: "ci_failed", CheckName: "roborev", HeadSHA: "abc123", Repo: "aerial", PRNumber: 42, Details: "failure"}, failCount: 5, apiStatus: http.StatusInternalServerError,
			wantErr: "500", wantFailed: []string{lifecycleCapFail}, wantBanners: []string{`c1:ci_failed:CI check "roborev" failed`}, wantFailCalls: 1,
		},
	}
}

func TestFlow_HandlePREventType_CIFailedCapErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range prCIFailCapErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{
				getBuildErr:   tc.getBuildErr,
				failErr:       tc.failErr,
				failCount:     tc.failCount,
				failCountErr:  tc.failCountErr,
				skipFailApply: tc.unapplied,
				err:           tc.checkErr,
			}
			spy.chunks = newSpyChunk(tc.chunk, tc.failCount)
			eri := &eritest.Client{SimulateActive: true}
			exec := newLifecycleExecutor(t, eri, nil, tc.apiStatus, "")
			f := NewFlow(spy, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", tc.ev)

			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantFailed, spy.failed)
			assert.Equal(t, tc.wantBanners, spy.banners)
			assert.Len(t, spy.failCountCalls, tc.wantFailCalls)
			assert.Empty(t, eri.LastCancel)
			assert.Empty(t, eri.LastThreadID)
			assert.Empty(t, eri.LastPrompt)
			assert.Nil(t, eri.LastUpsertCard)
			assert.Nil(t, eri.LastDispatch)
		})
	}
}

type prCIFailCapResumeCase struct {
	name          string
	ev            prwire.PRLifecycleEvent
	chunk         *model.VanadisChunk
	failCount     int
	failBanner    string
	checkErr      error
	bannerErr     error
	notifyErr     error
	cancelErr     error
	widgetErr     error
	wantErr       string
	wantFailed    []string
	wantBanners   []string
	wantFailCalls int
}

func prCIFailCapResumeCases() []prCIFailCapResumeCase {
	return []prCIFailCapResumeCase{
		{
			name: "ci_failed record check skipped on already failed chunk resumes cap reached notifications", ev: ciFailEv("unit-tests", "abcdef1234"),
			chunk: &model.VanadisChunk{Status: "failed", Banner: lifecycleCapText, HeadSHA: "abcdef1234"}, failBanner: lifecycleCapText, checkErr: ErrPRTransitionSkipped,
			wantFailed: []string{lifecycleCapFail},
		},
		{
			name: "ci_failed update banner skipped on already failed chunk resumes cap reached notifications", ev: ciFailEv("unit-tests", "abcdef1234"),
			chunk: &model.VanadisChunk{Status: "failed", Banner: lifecycleCapText, HeadSHA: "abcdef1234"}, failBanner: lifecycleCapText, bannerErr: ErrPRTransitionSkipped,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner},
		},
		{
			name: "ci_failed exceeding cap retry with matching banner completes notifications", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, failBanner: lifecycleCapText,
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed exceeding cap preserves chunk failure and propagates notification error", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, notifyErr: errLifecycleDB,
			wantErr: "db error", wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed exceeding cap cancel warning logged and continues", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, cancelErr: errors.New("cancel down"),
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
		{
			name: "ci_failed exceeding cap widget warning logged and continues", ev: ciFailEv("unit-tests", "abcdef1234"), failCount: 5, widgetErr: errors.New("widget down"),
			wantFailed: []string{lifecycleCapFail}, wantBanners: []string{lifecycleCIBanner}, wantFailCalls: 1,
		},
	}
}

func TestFlow_HandlePREventType_CIFailedCapResumedNotifications(t *testing.T) {
	t.Parallel()
	capPrompt := "[VANADIS INLINE THREAD CI REMEDIATION — MANDATORY]"
	for _, tc := range prCIFailCapResumeCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{
				bannerErr:     tc.bannerErr,
				failCount:     tc.failCount,
				skipFailApply: tc.failBanner != "",
				failBanner:    tc.failBanner,
				err:           tc.checkErr,
			}
			spy.chunks = newSpyChunk(tc.chunk, tc.failCount)
			eri := &eritest.Client{
				SimulateActive: true,
				CancelErr:      tc.cancelErr,
				MessageErr:     tc.notifyErr,
				WidgetErr:      tc.widgetErr,
				PromptErr:      tc.notifyErr,
			}
			exec := newLifecycleExecutor(t, eri, tc.notifyErr, 0, "")
			f := NewFlow(spy, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", "ci_failed", tc.ev)

			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantFailed, spy.failed)
			assert.Equal(t, tc.wantBanners, spy.banners)
			assert.Len(t, spy.failCountCalls, tc.wantFailCalls)
			assert.Equal(t, "c1", eri.LastCancel)
			assert.Equal(t, "th-1", eri.LastThreadID)
			assert.Contains(t, eri.LastPrompt, "failed")
			assert.NotContains(t, eri.LastPrompt, capPrompt)
			assert.Contains(t, eri.LastPromptContext, capPrompt)
			if tc.notifyErr == nil {
				assert.NotNil(t, eri.LastUpsertCard)
			}
			assert.Nil(t, eri.LastDispatch)
		})
	}
}

type prWakeEventCase struct {
	name             string
	event            string
	ev               prwire.PRLifecycleEvent
	chunk            *model.VanadisChunk
	execNil          bool
	storeNil         bool
	getBuildErr      error
	dispatchErr      error
	bannerErr        error
	wantErr          string
	wantBanners      []string
	wantDispatch     bool
	wantSkipIfActive bool
	wantDispatchID   string
	wantPrompt       string
}

func prConflictAndDeployCases() []prWakeEventCase {
	return []prWakeEventCase{
		{
			name: "conflict updates chunk banner and dispatches background remediation", event: "conflict", ev: conflictEv("abcdef1234"),
			wantBanners: []string{lifecycleConflict}, wantDispatch: true,
		},
		{
			name: "conflict on failed chunk transitions to conflict and dispatches remediation", event: "conflict", ev: conflictEv("abcdef1234"), chunk: &model.VanadisChunk{Status: "failed"},
			wantBanners: []string{lifecycleConflict}, wantDispatch: true,
		},
		{name: "conflict with nil executor records banner only", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abc"}, execNil: true, wantBanners: []string{lifecycleConflict}},
		{name: "conflict with nil store and executor is a no-op", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict"}, execNil: true, storeNil: true},
		{name: "conflict on superseded head skipped", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "superseded-sha"}, chunk: &model.VanadisChunk{HeadSHA: "current-sha"}, wantErr: lifecycleSkipped},
		{name: "conflict get build error propagates", event: "conflict", ev: conflictEv("abcdef1234"), getBuildErr: errLifecycleDB, wantErr: "db error"},
		{
			name: "conflict skipped_active dispatch returns nil", event: "conflict", ev: conflictEv("abcdef1234"), dispatchErr: eriwire.ErrDispatchActive,
			wantBanners: []string{lifecycleConflict}, wantDispatch: true,
		},
		{
			name: "conflict with empty head skips when active and returns nil", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict"}, dispatchErr: eriwire.ErrDispatchActive,
			wantBanners: []string{lifecycleConflict}, wantDispatch: true, wantSkipIfActive: true, wantDispatchID: "vanadis-conflict-c1",
		},
		{
			name: "conflict dispatch transport error propagates", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234"}, dispatchErr: errLifecycleDB,
			wantErr: "db error", wantBanners: []string{lifecycleConflict}, wantDispatch: true,
		},
		{name: "conflict update banner error propagates", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234"}, bannerErr: errLifecycleDB, wantErr: "db error", wantBanners: []string{lifecycleConflict}},
		{name: "conflict on merged chunk skipped", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234"}, chunk: &model.VanadisChunk{Status: "merged"}, wantErr: lifecycleSkipped},
		{name: "conflict on deployed chunk skipped", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234"}, chunk: &model.VanadisChunk{Status: "deployed"}, wantErr: lifecycleSkipped},
		{name: "conflict on chunk with merge_sha skipped", event: "conflict", ev: prwire.PRLifecycleEvent{Event: "conflict", HeadSHA: "abcdef1234"}, chunk: &model.VanadisChunk{MergeSHA: "merged-sha"}, wantErr: lifecycleSkipped},
		{
			name: "deploy_failed sets status banner and dispatches silent wake", event: "deploy_failed", ev: prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "eri", Details: "crashloop", PRNumber: 101, Repo: "aerial"},
			wantBanners: []string{"c1:deploy_failed:Deployment failed for eri: crashloop"}, wantDispatch: true, wantSkipIfActive: true, wantPrompt: "Deployment failed for job eri on aerial (PR #101",
		},
		{
			name: "sync_failed sets status banner and dispatches silent wake", event: "sync_failed", ev: prwire.PRLifecycleEvent{Event: "sync_failed", Details: "git pull conflict", PRNumber: 102, Repo: "aerial"},
			wantBanners: []string{"c1:deploy_failed:Git sync failed: git pull conflict"}, wantDispatch: true, wantSkipIfActive: true, wantPrompt: "Git sync failed for PR #102 on aerial",
		},
		{name: "deploy_failed banner update error propagates", event: "deploy_failed", ev: prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse"}, bannerErr: errLifecycleDB, wantErr: "db error", wantBanners: []string{"c1:deploy_failed:Deployment failed for synapse"}},
		{name: "deploy_failed on completed chunk skips wake prompt", event: "deploy_failed", ev: prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse"}, bannerErr: ErrPRTransitionSkipped, wantErr: lifecycleSkipped, wantBanners: []string{"c1:deploy_failed:Deployment failed for synapse"}},
	}
}

func TestFlow_HandlePREventType_ConflictAndDeployFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range prConflictAndDeployCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{
				getBuildErr: tc.getBuildErr,
				bannerErr:   tc.bannerErr,
			}
			spy.chunks = newSpyChunk(tc.chunk, 0)
			eri := &eritest.Client{DispatchErr: tc.dispatchErr, SimulateActive: true}
			var st store.VanadisStore = spy
			if tc.storeNil {
				st = nil
			}
			var exec *executor.Executor
			if !tc.execNil {
				exec = newLifecycleExecutor(t, eri, nil, 0, "")
			}
			f := NewFlow(st, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", tc.event, tc.ev)
			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantBanners, spy.banners)
			assert.Empty(t, eri.LastCancel)
			assert.Empty(t, spy.failed)
			assert.Empty(t, spy.resets)
			assert.Empty(t, spy.lifecycleStatus)
			if !tc.wantDispatch {
				assert.Nil(t, eri.LastDispatch)
				return
			}
			require.NotNil(t, eri.LastDispatch)
			assert.Equal(t, tc.wantSkipIfActive, eri.LastDispatch.SkipIfActive)
			if tc.wantDispatchID != "" {
				assert.Equal(t, tc.wantDispatchID, eri.LastDispatch.ID)
			} else if tc.event == "conflict" {
				assert.Equal(t, "vanadis-conflict-c1-abcdef1", eri.LastDispatch.ID)
			}
			if tc.wantPrompt != "" {
				assert.Contains(t, eri.LastDispatch.Prompt, tc.wantPrompt)
			}
		})
	}
}

type prTerminalStateCase struct {
	name          string
	event         string
	ev            prwire.PRLifecycleEvent
	chunk         *model.VanadisChunk
	execNil       bool
	storeNil      bool
	resetErr      error
	statusErr     error
	notifyErr     error
	wantErr       string
	wantLifecycle string
	wantResets    []string
	wantBanners   []string
}

func prTerminalStateCases() []prTerminalStateCase {
	merged := prwire.PRLifecycleEvent{Event: "merged", HeadSHA: "head-sha", MergeSHA: "merge-sha"}
	mergedHead := prwire.PRLifecycleEvent{HeadSHA: "head", MergeSHA: "merge-event"}
	mergedChunk := &model.VanadisChunk{Status: "merged", HeadSHA: "head"}

	return []prTerminalStateCase{
		{
			name: "merged cancels chunk dispatch and resets check state", event: "merged", ev: merged,
			wantLifecycle: "merged", wantResets: []string{"c1:head-sha:merge-sha"},
		},
		{
			name: "merged action chunk preserves chunk dispatch", event: "merged", ev: merged, chunk: &model.VanadisChunk{Mode: "action"},
			wantLifecycle: "merged", wantResets: []string{"c1:head-sha:merge-sha"},
		},
		{
			name: "merged swallows cancel and publish errors", event: "merged", ev: prwire.PRLifecycleEvent{HeadSHA: "head", MergeSHA: "merge"}, notifyErr: errors.New("notify unavailable"),
			wantLifecycle: "merged", wantResets: []string{"c1:head:merge"},
		},
		{name: "merged without optional merge SHA skips reset", event: "merged", ev: prwire.PRLifecycleEvent{HeadSHA: "head"}, execNil: true, chunk: mergedChunk, resetErr: ErrPRTransitionSkipped, wantLifecycle: "merged"},
		{name: "merged rejected merge reset reloads lifecycle", event: "merged", ev: mergedHead, execNil: true, chunk: mergedChunk, resetErr: ErrPRTransitionSkipped, wantErr: lifecycleSkipped, wantLifecycle: "merged", wantResets: []string{"c1:head:merge-event"}},
		{name: "merged failed merge reset retries", event: "merged", ev: mergedHead, execNil: true, chunk: mergedChunk, resetErr: errLifecycleDB, wantErr: "db error", wantLifecycle: "merged", wantResets: []string{"c1:head:merge-event"}},
		{name: "merged lifecycle status error propagates", event: "merged", ev: mergedHead, execNil: true, chunk: mergedChunk, statusErr: errLifecycleDB, wantErr: "db error", wantLifecycle: "merged"},
		{name: "merged with nil store and executor is a no-op", event: "merged", ev: mergedHead, execNil: true, storeNil: true},
		{name: "closed_unmerged fails chunk and leaves the wake to reconcile", event: "closed_unmerged", ev: prwire.PRLifecycleEvent{Event: "closed_unmerged"}},
		{name: "ci_failed on merged chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "merged"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on deployed chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "deployed"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on synced chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "synced"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on deploying chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "deploying"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on deploy_failed chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "deploy_failed"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on completed chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "completed"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on cancelled chunk skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{Status: "cancelled"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on chunk with merge_sha skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "abcdef1234"), chunk: &model.VanadisChunk{MergeSHA: "merged-sha"}, wantErr: lifecycleSkipped, wantBanners: []string{lifecycleCIBanner}},
		{name: "ci_failed on superseded head skipped", event: "ci_failed", ev: ciFailEv("unit-tests", "superseded-sha"), chunk: &model.VanadisChunk{HeadSHA: "current-sha"}, wantErr: lifecycleSkipped, wantBanners: []string{`c1:ci_failed:CI check "unit-tests" failed`}},
	}
}

func TestFlow_HandlePREventType_MergedClosedAndTerminalSkips(t *testing.T) {
	t.Parallel()
	for _, tc := range prTerminalStateCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{
				resetErr:  tc.resetErr,
				statusErr: tc.statusErr,
			}
			spy.chunks = newSpyChunk(tc.chunk, 0)
			eri := &eritest.Client{
				SimulateActive: true,
				CancelErr:      tc.notifyErr,
				MessageErr:     tc.notifyErr,
				PromptErr:      tc.notifyErr,
			}
			var st store.VanadisStore = spy
			if tc.storeNil {
				st = nil
			}
			var exec *executor.Executor
			if !tc.execNil {
				exec = newLifecycleExecutor(t, eri, tc.notifyErr, 0, "")
			}
			f := NewFlow(st, exec)
			err := f.HandlePREventType(context.Background(), "b1", "c1", tc.event, tc.ev)
			assertLifecycleErr(t, tc.wantErr, err)
			assert.Equal(t, tc.wantBanners, spy.banners)
			assert.Equal(t, tc.wantResets, spy.resets)
			assert.Equal(t, tc.wantLifecycle, spy.lifecycleStatus)

			wantCancel := ""
			wantFailed := []string(nil)
			if tc.event == "closed_unmerged" {
				wantFailed = []string{"c1:pr_closed_unmerged"}
				wantCancel = "c1"
			} else if tc.event == "merged" && (tc.chunk == nil || tc.chunk.Mode != "action") && !tc.execNil {
				wantCancel = "c1"
			}
			assert.Equal(t, wantFailed, spy.failed)
			assert.Equal(t, wantCancel, eri.LastCancel)
			assert.Nil(t, eri.LastDispatch)
		})
	}
}
