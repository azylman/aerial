package prflow

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/eritest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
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
				assert.Contains(t, eri.LastUpsertCard.Banner, "remediation in progress")
			} else {
				assert.Nil(t, eri.LastUpsertCard)
			}
		})
	}
}
