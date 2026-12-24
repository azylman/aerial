package prflow

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/eritest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

func TestFlow_HandleDeployFailureEvent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		details        string
		cardKey        string
		execNil        bool
		storeNil       bool
		getBuildErr    error
		nilBuild       bool
		dispatchErr    error
		wantErr        string
		wantNotFound   bool
		wantDispatch   bool
		wantWidgetSync bool
		wantDispatchID string
		wantCardKey    string
	}{
		{name: "success dispatches silent wake with build fallback card key", wantDispatch: true, wantWidgetSync: true, wantCardKey: "build:b1"},
		{name: "success dispatches silent wake with explicit build card key", cardKey: "turn:t-wake", wantDispatch: true, wantWidgetSync: true, wantCardKey: "turn:t-wake"},
		{name: "nil executor skips silent wake", execNil: true},
		{name: "nil store skips banner and silent wake", storeNil: true},
		{name: "read error propagates", getBuildErr: errLifecycleDB, wantErr: "db error"},
		{name: "missing build reports not found", nilBuild: true, wantErr: "not found", wantNotFound: true},
		{name: "silent wake error propagates", dispatchErr: errLifecycleDB, wantErr: "db error", wantDispatch: true, wantCardKey: "build:b1"},
		{name: "active dispatch treated as handled", dispatchErr: eriwire.ErrDispatchActive, wantDispatch: true, wantWidgetSync: true, wantCardKey: "build:b1"},
		// Redeliveries of one occurrence reuse the ID; a distinct failure gets its own.
		{name: "first occurrence dispatch id is stable across redelivery", details: "crashloop-1", wantDispatch: true, wantWidgetSync: true, wantDispatchID: "vanadis-deploy-fail-c1-6036eca51e3809fa", wantCardKey: "build:b1"},
		{name: "distinct occurrence gets a distinct dispatch id", details: "crashloop-2", wantDispatch: true, wantWidgetSync: true, wantDispatchID: "vanadis-deploy-fail-c1-86465ab6c9979e95", wantCardKey: "build:b1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &checkStatusSpyStore{getBuildErr: tc.getBuildErr, nilBuild: tc.nilBuild, cardKey: tc.cardKey}
			eri := &eritest.Client{DispatchErr: tc.dispatchErr}
			var st store.VanadisStore = spy
			if tc.storeNil {
				st = nil
			}
			var exec *executor.Executor
			if !tc.execNil {
				exec = newLifecycleExecutor(t, eri, nil, 0, "")
			}
			err := NewFlow(st, exec).HandleDeployFailureEvent(context.Background(), "b1", "c1", prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse", Details: tc.details})
			assertLifecycleErr(t, tc.wantErr, err)
			if tc.getBuildErr != nil {
				assert.Empty(t, spy.banners, "lookup error must retry before mutating chunk status or banner")
			}
			if tc.wantNotFound {
				assert.ErrorIs(t, err, store.ErrBuildNotFound)
			}
			assert.Empty(t, eri.LastPrompt)
			if !tc.wantDispatch {
				assert.Nil(t, eri.LastDispatch)
				return
			}
			require.NotNil(t, eri.LastDispatch)
			assert.Contains(t, eri.LastDispatch.Prompt, "Deployment failed")
			assert.Equal(t, tc.wantCardKey, eri.LastDispatch.CardKey)
			if tc.wantDispatchID != "" {
				assert.Equal(t, tc.wantDispatchID, eri.LastDispatch.ID)
			}
			if tc.wantWidgetSync {
				require.NotNil(t, eri.LastUpsertCard)
				assert.Equal(t, tc.wantCardKey, eri.LastCardKey)
			} else {
				assert.Nil(t, eri.LastUpsertCard)
			}
		})
	}
}

type actionDeployFailSpy struct {
	checkStatusSpyStore

	markCalls     []bool
	markErr       error
	getCalls      int
	failSecondGet bool
}

func (s *actionDeployFailSpy) GetBuild(ctx context.Context, buildID string) (*model.VanadisBuild, []model.VanadisChunk, error) {
	s.getCalls++
	if s.failSecondGet && s.getCalls >= 2 {
		return nil, nil, errLifecycleDB
	}
	return s.checkStatusSpyStore.GetBuild(ctx, buildID)
}

func (s *actionDeployFailSpy) MarkActionDeployFailed(_ context.Context, _, _ string, bump bool) error {
	s.markCalls = append(s.markCalls, bump)
	if s.markErr != nil {
		return s.markErr
	}
	if bump && len(s.chunks) > 0 && s.chunks[0].Status != statusDeployFailed {
		s.chunks[0].StallNudges++
	}
	if len(s.chunks) > 0 {
		s.chunks[0].Status = statusDeployFailed
	}
	return nil
}

type dispatchStatusErrClient struct {
	eritest.Client

	statusErr error
}

func (c *dispatchStatusErrClient) DispatchStatus(context.Context, string) (ericlient.DispatchSessionStatus, error) {
	return ericlient.DispatchSessionStatus{}, c.statusErr
}

func TestFlow_HandleDeployFailureEvent_ActionChunk(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		activeID       string
		status         string
		agent          string
		effort         string
		wantBump       bool
		wantDispatchID string
	}{
		{name: "inactive deploying chunk bumps and dispatches counted generation", status: statusDeploying, agent: "calibarn", effort: "bogus", wantBump: true, wantDispatchID: "vanadis-c1-turn-1"},
		{name: "active non-action turn still bumps and dispatches counted generation", activeID: "vanadis-c1-cifail-abc-1", status: statusDeploying, wantBump: true, wantDispatchID: "vanadis-c1-turn-1"},
		{name: "active action turn keeps generation without duplicate dispatch", activeID: "vanadis-c1-turn-0-resume-1", status: statusDeploying, wantBump: false},
		{name: "redelivered deploy_failed reuses current generation", status: statusDeployFailed, wantBump: false, wantDispatchID: "vanadis-c1-turn-0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := &actionDeployFailSpy{}
			spy.agent = tc.agent
			spy.chunks = []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: tc.status, Effort: tc.effort}}
			eri := &eritest.Client{}
			if tc.activeID != "" {
				eri.SimulateActive = true
				eri.ActiveDispatchID = tc.activeID
			}
			exec := newLifecycleExecutor(t, eri, nil, 0, "")
			err := NewFlow(spy, exec).HandleDeployFailureEvent(context.Background(), "b1", "c1", prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse", Repo: "owner/repo", PRNumber: 7})
			require.NoError(t, err)
			require.Equal(t, []bool{tc.wantBump}, spy.markCalls)
			if tc.wantDispatchID == "" {
				assert.Nil(t, eri.LastDispatch)
				return
			}
			require.NotNil(t, eri.LastDispatch)
			assert.Equal(t, tc.wantDispatchID, eri.LastDispatch.ID)
			if tc.agent != "" {
				assert.Equal(t, tc.agent, eri.LastDispatch.Agent)
			}
			if tc.effort == "bogus" {
				assert.Equal(t, effortMedium, eri.LastDispatch.Effort)
			}
			assert.Contains(t, eri.LastDispatch.Prompt, "[VANADIS ACTION REPAIR DEPLOY FAILED]")
		})
	}
}

func TestFlow_HandleDeployFailureEvent_ActionChunkEdges(t *testing.T) {
	t.Parallel()
	ev := prwire.PRLifecycleEvent{Event: "deploy_failed", JobName: "synapse", Repo: "owner/repo", PRNumber: 7}
	newSpy := func() *actionDeployFailSpy {
		s := &actionDeployFailSpy{}
		s.chunks = []model.VanadisChunk{{ID: "c1", BuildID: "b1", Mode: chunkModeAction, Repo: "owner/repo", PRNumber: 7, Status: statusDeploying}}
		return s
	}

	nilExecSpy := newSpy()
	require.NoError(t, NewFlow(nilExecSpy, nil).HandleDeployFailureEvent(context.Background(), "b1", "c1", ev))
	assert.Equal(t, []bool{true}, nilExecSpy.markCalls)

	statusErrSpy := newSpy()
	statusErrExec := executor.NewExecutor(t.TempDir(), &dispatchStatusErrClient{statusErr: errLifecycleDB}, nil, "token", "example-owner", nil)
	require.ErrorIs(t, NewFlow(statusErrSpy, statusErrExec).HandleDeployFailureEvent(context.Background(), "b1", "c1", ev), errLifecycleDB)
	assert.Empty(t, statusErrSpy.markCalls)

	tests := []struct {
		name          string
		markErr       error
		failSecondGet bool
		dispatchErr   error
	}{
		{name: "mark action deploy failed error propagates", markErr: errLifecycleDB},
		{name: "refresh lookup error after bump propagates", failSecondGet: true},
		{name: "dispatch error propagates", dispatchErr: errLifecycleDB},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := newSpy()
			spy.markErr = tc.markErr
			spy.failSecondGet = tc.failSecondGet
			exec := newLifecycleExecutor(t, &eritest.Client{DispatchErr: tc.dispatchErr}, nil, 0, "")
			err := NewFlow(spy, exec).HandleDeployFailureEvent(context.Background(), "b1", "c1", ev)
			require.ErrorIs(t, err, errLifecycleDB)
		})
	}
}
