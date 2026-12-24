package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/githubapitest"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/eritest"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

var errDelegation = errors.New("eri unavailable")

type mockStoreForLaunch struct {
	store.VanadisStore

	reserveErr error
	reserved   []string
}

func (m *mockStoreForLaunch) ReserveChunkForLaunch(_ context.Context, chunkID string) error {
	m.reserved = append(m.reserved, chunkID)
	return m.reserveErr
}

type mockBusExecutor struct {
	pubsub.Bus

	lastSubj string
}

func (m *mockBusExecutor) Publish(_ context.Context, subject, _ string, _ any) error {
	m.lastSubj = subject
	return nil
}

// TestExecutorEriDelegation drives every thin eri delegation method with the
// same arguments (remediation first, so the silent wake is the recorded last
// dispatch); a nil eri row exercises the no-client guards.
func TestExecutorEriDelegation(t *testing.T) {
	t.Parallel()
	silent := &eriwire.BrainDispatchRequest{
		ID: "vanadis-deploy-fail-c1-94f73a41fd9c6e67", Source: "vanadis-restate", SessionID: "vanadis-c1", TargetID: "th1",
		VanadisChunkID: "c1", VanadisBuildID: "b1", CardKey: "turn:t-1", Prompt: "silent wake", Effort: "medium", SkipIfActive: true,
	}
	recorded := eritest.Client{LastCancel: "c1", LastThreadID: "th2", LastPrompt: "wake-keyed", LastPromptKey: "k1", PromptKeys: []string{"k1"}, LastDispatch: silent, LastMsgChan: "ch1", LastMsgCont: "msg"}
	failing := eritest.Client{CancelErr: errDelegation, PromptErr: errDelegation, DispatchErr: errDelegation, MessageErr: errDelegation}
	failingRecorded := failing
	failingRecorded.LastCancel, failingRecorded.LastThreadID, failingRecorded.LastPrompt = "c1", "th2", "wake-keyed"
	failingRecorded.LastPromptKey, failingRecorded.PromptKeys = "k1", []string{"k1"}
	failingRecorded.LastDispatch, failingRecorded.LastMsgChan, failingRecorded.LastMsgCont = silent, "ch1", "msg"
	tests := []struct {
		name     string
		eri      *eritest.Client
		wantErrs []string
		want     eritest.Client
	}{
		{"nil eri skips notifications and rejects remediation", nil, []string{"executor or eri client is nil", "", "", "", "", ""}, eritest.Client{}},
		{"fake records every call", &eritest.Client{}, []string{"", "", "", "", "", ""}, recorded},
		{"eri errors propagate", &failing, []string{"eri unavailable", "eri unavailable", "eri unavailable", "eri unavailable", "eri unavailable", "eri unavailable"}, failingRecorded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var client EriClient
			var eri eritest.Client
			if tc.eri != nil {
				eri = *tc.eri
				client = &eri
			}
			exec := NewExecutor("", client, nil, "", "example-owner", nil)
			ctx := context.Background()
			remediation := eriwire.BrainDispatchRequest{ID: "d1", Source: "test"}
			remediationErr := exec.DispatchChunkRemediation(ctx, remediation)
			if tc.eri != nil {
				assert.Equal(t, &remediation, eri.LastDispatch)
			}
			wakeErr := exec.DispatchWakePrompt(ctx, "th1", "wake")
			if tc.eri != nil {
				assert.Equal(t, "th1", eri.LastThreadID)
				assert.Equal(t, "wake", eri.LastPrompt)
			}
			errs := []error{
				remediationErr,
				exec.CancelChunkDispatch(ctx, "c1"),
				wakeErr,
				exec.DispatchWakePromptKeyed(ctx, "th2", "wake-keyed", "k1"),
				exec.DispatchSilentWakePrompt(ctx, model.VanadisBuild{ID: "b1", ThreadID: "th1", CardKey: "turn:t-1"}, "c1", "silent wake", ""),
				exec.DispatchDirectMessage(ctx, "ch1", "msg"),
			}
			got := make([]string, len(errs))
			for i, err := range errs {
				if err != nil {
					got[i] = err.Error()
				}
			}
			assert.Equal(t, tc.wantErrs, got)
			assert.Equal(t, tc.want, eri)
		})
	}
}

func TestExecutorDispatchWakePromptKeyedWithContext(t *testing.T) {
	t.Parallel()

	t.Run("nil client is a noop", func(t *testing.T) {
		t.Parallel()
		exec := NewExecutor("", nil, nil, "", "example-owner", nil)
		assert.NoError(t, exec.DispatchWakePromptKeyedWithContext(context.Background(), "th1", "summary", "details", "k1"))
	})

	t.Run("delegates separately to PromptKeyedWithContext", func(t *testing.T) {
		t.Parallel()
		eri := &eritest.Client{}
		exec := NewExecutor("", eri, nil, "", "example-owner", nil)
		require.NoError(t, exec.DispatchWakePromptKeyedWithContext(context.Background(), "th1", "summary", "  details  ", "k1"))
		assert.Equal(t, "th1", eri.LastThreadID)
		assert.Equal(t, "summary", eri.LastPrompt)
		assert.Equal(t, "details", eri.LastPromptContext)
		assert.Equal(t, "k1", eri.LastPromptKey)
	})
}

func TestExecutorFormatChunkPrompt(t *testing.T) {
	t.Parallel()
	build := model.VanadisBuild{ID: "b1", Title: "Build 1", Objective: "Make everything awesome", ThreadID: "th-1"}
	chunks := []model.VanadisChunk{
		{ID: "c1", Title: "Chunk 1", Repo: "aerial", Instructions: "Do step 1", Effort: "high"},
		{ID: "c2", Title: "Chunk 2", Repo: "aerial", Instructions: "Do step 2", Mode: chunkModeAction},
		{ID: "c3", Title: "Chunk 3", Mode: "pr", Repo: "aerial", TargetFiles: []string{"main.go"}, TargetSymbols: []string{"MySpecialSym"}},
	}
	tests := []struct {
		name     string
		idx      int
		want     string
		wantErr  string
		wantNots []string
	}{
		{name: "pr chunk", idx: 0, want: "Chunk 1", wantNots: []string{"Target Symbol Spans:"}},
		{name: "action chunk", idx: 1, want: "Chunk 2"},
		{name: "target symbols render spans from share root", idx: 2, want: "Target Symbol Spans:"},
		{name: "out of bounds index", idx: 9, wantErr: "active chunk index 9 out of range [0, 3)"},
	}
	shareRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(shareRoot, "aerial"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(shareRoot, "aerial", "main.go"), []byte("package main\n\nfunc MySpecialSym() {\n}\n"), 0o644))
	exec := NewExecutor(shareRoot, &eritest.Client{}, nil, "", "example-owner", nil)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := exec.FormatChunkPrompt(build, chunks, tc.idx)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, tc.want)
			for _, not := range tc.wantNots {
				assert.NotContains(t, got, not)
			}
		})
	}
}

func TestExecutorHasActiveActionTurn(t *testing.T) {
	t.Parallel()
	chunk := model.VanadisChunk{ID: "c1", Mode: chunkModeAction, StallNudges: 1}
	tests := []struct {
		name      string
		nilExec   bool
		nilEri    bool
		active    bool
		itemID    string
		statusErr error
		want      bool
		wantErr   error
	}{
		{name: "nil executor returns false", nilExec: true},
		{name: "nil eri client returns false", nilEri: true},
		{name: "inactive session returns false"},
		{name: "status error propagates", statusErr: errDelegation, wantErr: errDelegation},
		{name: "active non-action item returns false", active: true, itemID: "vanadis-c1-cifail-abc-1"},
		{name: "active stale generation item returns false", active: true, itemID: "vanadis-c1-turn-0-resume-1"},
		{name: "active matching launch turn returns true", active: true, itemID: "vanadis-c1-turn-1", want: true},
		{name: "active matching resume turn returns true", active: true, itemID: "vanadis-c1-turn-1-resume-2", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var exec *Executor
			if !tc.nilExec {
				var cli EriClient
				if !tc.nilEri {
					cli = &statusFaultEriClient{
						Client:    &eritest.Client{SimulateActive: tc.active, ActiveDispatchID: tc.itemID},
						statusErr: tc.statusErr,
					}
				}
				exec = NewExecutor("", cli, nil, "", "example-owner", nil)
			}
			got, err := exec.HasActiveActionTurn(context.Background(), chunk)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				assert.False(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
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

func TestExecutorPublishExternalEvent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		bus      pubsub.Bus
		wantErr  string
		wantSubj string
	}{
		{"nil bus publishes nothing", nil, "", ""},
		{"publishes to source event subject", &mockBusExecutor{}, "", "aerial.events.source.type"},
		{"publish error propagates", &pubsubtest.FaultBus{PublishErr: errDelegation}, "eri unavailable", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := NewExecutor("", nil, tc.bus, "", "example-owner", nil).PublishExternalEvent(context.Background(), "source", "type", []string{"t1"}, "ctx")
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			if rec, ok := tc.bus.(*mockBusExecutor); ok {
				assert.Equal(t, tc.wantSubj, rec.lastSubj)
			}
		})
	}
}

// TestExecutorResolveCIFailureDetailsChecked covers the coordinator's
// delegation to cilog; cilog's own tables own the log and RoboRev parsing.
func TestExecutorResolveCIFailureDetailsChecked(t *testing.T) {
	t.Parallel()
	const jobURL = "https://github.com/o/r/actions/runs/1/job/42"
	routes := map[string][]githubapitest.Response{"GET /repos/example-owner/aerial/actions/jobs/42/logs": {{Body: "--- FAIL: TestDelegated (0.01s)\n"}}}
	tests := []struct {
		name         string
		nilExec      bool
		noHTTPClient bool
		want         string
		wantPaths    []string
	}{
		{name: "nil executor returns details", nilExec: true, want: "failure", wantPaths: []string{}},
		{name: "missing http client returns details", noHTTPClient: true, want: "failure", wantPaths: []string{}},
		{name: "job log fetched through coordinator", want: "FAIL: TestDelegated", wantPaths: []string{"/repos/example-owner/aerial/actions/jobs/42/logs"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, routes)
			exec := NewExecutor("", nil, nil, "token", "example-owner", api.Client())
			exec.GitHubAPIURL = api.URL()
			if tc.noHTTPClient {
				exec.HTTPClient = nil
			}
			if tc.nilExec {
				exec = nil
			}
			got, err := exec.ResolveCIFailureDetailsChecked(context.Background(), "aerial", 0, "unit", "abc", jobURL, "failure")
			require.NoError(t, err)
			assert.Contains(t, got, tc.want)
			requests := api.Requests()
			paths := make([]string, 0, len(requests))
			for _, req := range requests {
				paths = append(paths, req.Path)
			}
			assert.Equal(t, tc.wantPaths, paths)
		})
	}
}

func TestExecutorResolveCIFailureChecked(t *testing.T) {
	t.Parallel()
	const jobURL = "https://github.com/o/r/actions/runs/1/job/42"
	routes := map[string][]githubapitest.Response{
		"GET /repos/example-owner/aerial/actions/runs/1/jobs?filter=latest&per_page=100": {{Body: `{"jobs":[{"id":42,"name":"unit","status":"completed","conclusion":"failure"}]}`}},
		"GET /repos/example-owner/aerial/actions/jobs/42/logs":                           {{Body: "--- FAIL: TestDelegated (0.01s)\n"}},
	}
	tests := []struct {
		name         string
		nilExec      bool
		noHTTPClient bool
		wantDetails  string
		wantChecks   []string
		wantPaths    []string
	}{
		{name: "nil executor returns details", nilExec: true, wantDetails: "failure", wantChecks: []string{"unit"}, wantPaths: []string{}},
		{name: "missing http client returns details", noHTTPClient: true, wantDetails: "failure", wantChecks: []string{"unit"}, wantPaths: []string{}},
		{name: "job log fetched through coordinator", wantDetails: "FAIL: TestDelegated", wantChecks: []string{"unit"}, wantPaths: []string{
			"/repos/example-owner/aerial/actions/runs/1/jobs?filter=latest&per_page=100",
			"/repos/example-owner/aerial/actions/jobs/42/logs",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, routes)
			exec := NewExecutor("", nil, nil, "token", "example-owner", api.Client())
			exec.GitHubAPIURL = api.URL()
			if tc.noHTTPClient {
				exec.HTTPClient = nil
			}
			if tc.nilExec {
				exec = nil
			}
			res, err := exec.ResolveCIFailureChecked(context.Background(), "aerial", 0, "unit", "abc", jobURL, "failure")
			require.NoError(t, err)
			assert.Contains(t, res.Details, tc.wantDetails)
			assert.Equal(t, tc.wantChecks, res.FailedChecks)
			requests := api.Requests()
			paths := make([]string, 0, len(requests))
			for _, req := range requests {
				paths = append(paths, req.Path)
			}
			assert.Equal(t, tc.wantPaths, paths)
		})
	}
}

func TestExecutor_SyncBuildWidget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nilExec     bool
		eri         eritest.Client
		build       model.VanadisBuild
		withTimeout time.Duration
		wantID      string
		wantCardKey string
		wantErr     string
	}{
		{name: "nil executor is a no-op", nilExec: true, build: model.VanadisBuild{ID: "b1"}},
		{name: "empty card key is a no-op", build: model.VanadisBuild{}},
		{name: "upserts build card with default build:ID key", eri: eritest.Client{WidgetID: "msg-1"}, build: model.VanadisBuild{ID: "b1", Title: "Build 1", Status: "running", ThreadID: "th-1", StatusMessageID: "old"}, wantID: "msg-1", wantCardKey: "build:b1"},
		{name: "upserts build card with handed-off turn card_key", eri: eritest.Client{WidgetID: "msg-2"}, build: model.VanadisBuild{ID: "b1", CardKey: "turn:t-1", Title: "Build 1", Status: "running", ThreadID: "th-1"}, wantID: "msg-2", wantCardKey: "turn:t-1"},
		{name: "with widget timeout propagates bounded context to eri", withTimeout: 10 * time.Second, eri: eritest.Client{WidgetID: "msg-3"}, build: model.VanadisBuild{ID: "b1", Title: "Build 1", Status: "running", ThreadID: "th-1"}, wantID: "msg-3", wantCardKey: "build:b1"},
		{name: "upsert error propagates", eri: eritest.Client{UpsertCardErr: errors.New("eri card failure")}, build: model.VanadisBuild{ID: "b1", Title: "Build 1", Status: "running", ThreadID: "th-1"}, wantCardKey: "build:b1", wantErr: "sync card to eri: eri card failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := tc.eri
			exec := NewExecutor("", &eri, nil, "", "example-owner", nil)
			if tc.nilExec {
				exec = nil
			}
			chunks := []model.VanadisChunk{{ID: "c1", ChunkIndex: 0, Title: "Chunk 1", Status: "running"}}
			ctx := context.Background()
			if tc.withTimeout > 0 {
				ctx = ericlient.WithWidgetTimeout(ctx, tc.withTimeout)
			}
			got, err := exec.SyncBuildWidget(ctx, nil, tc.build, chunks, "Notice!")
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.wantErr)
			}
			assert.Equal(t, tc.wantID, got)
			if tc.wantCardKey != "" {
				assert.Equal(t, tc.wantCardKey, eri.LastCardKey)
				require.NotNil(t, eri.LastUpsertCard)
				assert.Empty(t, eri.LastUpsertCard.Banner)
				assert.False(t, eri.LastUpsertCard.ReplaceSteps)
				assert.Equal(t, tc.build.StatusMessageID, eri.LastUpsertCard.LegacyMessageID)
				require.Len(t, eri.LastUpsertCard.Steps, 1)
				assert.Equal(t, "chunk:c1", eri.LastUpsertCard.Steps[0].StepKey)
				assert.Equal(t, 1000, eri.LastUpsertCard.Steps[0].Position)
			}
			if tc.withTimeout > 0 && !tc.nilExec {
				require.NotNil(t, eri.LastWidgetCtx)
				deadline, ok := eri.LastWidgetCtx.Deadline()
				assert.True(t, ok)
				assert.LessOrEqual(t, time.Until(deadline), tc.withTimeout)
				assert.Positive(t, time.Until(deadline))
			}
		})
	}
}

func TestExecutor_ForceSinkBuildWidget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nilExec     bool
		eri         eritest.Client
		build       model.VanadisBuild
		wantID      string
		wantCardKey string
		wantErr     string
	}{
		{name: "nil executor is a no-op", nilExec: true, build: model.VanadisBuild{ID: "b1"}},
		{name: "routes to sink card endpoint", eri: eritest.Client{WidgetID: "new"}, build: model.VanadisBuild{ID: "b1", CardKey: "turn:t-1"}, wantID: "new", wantCardKey: "turn:t-1"},
		{name: "sink error propagates", eri: eritest.Client{SinkCardErr: errors.New("sink down")}, build: model.VanadisBuild{ID: "b1"}, wantCardKey: "build:b1", wantErr: "sink card to eri: sink down"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := tc.eri
			exec := NewExecutor("", &eri, nil, "", "example-owner", nil)
			if tc.nilExec {
				exec = nil
			}
			got, err := exec.ForceSinkBuildWidget(context.Background(), nil, tc.build, nil)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.wantErr)
			}
			assert.Equal(t, tc.wantID, got)
			if tc.wantCardKey != "" {
				assert.Equal(t, tc.wantCardKey, eri.LastSinkCardKey)
				require.NotNil(t, eri.LastSinkCard)
				assert.Equal(t, "vanadis-restate", eri.LastSinkCard.Source)
			}
		})
	}
}

func TestDispatchSilentWakePrompt_OccurrenceDistinguishesFailures(t *testing.T) {
	t.Parallel()
	eri := &eritest.Client{}
	exec := NewExecutor(t.TempDir(), eri, nil, "test-token", "example-owner", nil)
	ctx := context.Background()
	dispatch := func(occurrence string) string {
		t.Helper()
		require.NoError(t, exec.DispatchSilentWakePrompt(ctx, model.VanadisBuild{ID: "b1", ThreadID: "th1"}, "c1", "Deployment failed", occurrence))
		return eri.LastDispatch.ID
	}
	first := dispatch("2026-11-19T00:00:00Z")
	assert.Equal(t, first, dispatch("2026-11-19T00:00:00Z"), "redelivery ID must stay stable")
	assert.NotEqual(t, first, dispatch("2026-11-19T00:00:01Z"), "distinct occurrence reused dispatch ID")
}

func TestExecuteLaunchChunk_Errors(t *testing.T) {
	t.Parallel()
	chunk := []model.VanadisChunk{{ID: "c1", Title: "Chunk 1", Mode: "pr", Repo: "aerial"}}
	tests := []struct {
		name         string
		nilExec      bool
		store        *mockStoreForLaunch
		chunks       []model.VanadisChunk
		idx          int
		wantErr      string
		wantDispatch bool
	}{
		{name: "nil executor", nilExec: true, wantErr: "executor or eri client is nil"},
		{name: "no chunks", wantErr: "chunk index 0 out of bounds"},
		{name: "negative index", chunks: chunk, idx: -1, wantErr: "chunk index -1 out of bounds"},
		{name: "index past end", chunks: chunk, idx: 2, wantErr: "chunk index 2 out of bounds"},
		{name: "reserve error only warns", store: &mockStoreForLaunch{reserveErr: errors.New("database locked")}, chunks: chunk, wantDispatch: true},
		{name: "nil store dispatches without reservation", chunks: chunk, wantDispatch: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &eritest.Client{}
			exec := NewExecutor("", eri, nil, "", "example-owner", nil)
			if tc.nilExec {
				exec = nil
			}
			var st store.VanadisStore
			if tc.store != nil {
				st = tc.store
			}
			err := exec.ExecuteLaunchChunk(context.Background(), st, model.VanadisBuild{ID: "b1"}, tc.chunks, tc.idx, "")
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantDispatch, eri.LastDispatch != nil)
		})
	}
}

func TestExecuteLaunchChunk_RetryReservation(t *testing.T) {
	t.Parallel()
	unavailable := errors.New("unavailable")
	tests := []struct {
		name         string
		nudges       int
		dispatchErr  error
		reserveErr   error
		wantErr      error
		wantReserved []string
	}{
		{name: "accepted then reserved", nudges: 1, wantReserved: []string{"c"}},
		{name: "retry reservation unavailable after acceptance", nudges: 1, reserveErr: unavailable, wantErr: unavailable, wantReserved: []string{"c"}},
		{name: "retry reservation missing chunk after acceptance", nudges: 1, reserveErr: store.ErrChunkNotFound, wantErr: store.ErrChunkNotFound, wantReserved: []string{"c"}},
		{name: "initial reservation failure only warns", nudges: 0, reserveErr: unavailable, wantReserved: []string{"c"}},
		{name: "deferred launch keeps pre-launch status", nudges: 0, dispatchErr: eriwire.ErrDispatchActive, wantErr: eriwire.ErrDispatchActive},
		{name: "rejected launch keeps pre-launch status", nudges: 1, dispatchErr: unavailable, wantErr: unavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eri := &eritest.Client{DispatchErr: tc.dispatchErr}
			st := &mockStoreForLaunch{reserveErr: tc.reserveErr}
			executor := NewExecutor(t.TempDir(), eri, nil, "", "example-owner", nil)
			err := executor.ExecuteLaunchChunk(context.Background(), st, model.VanadisBuild{ID: "b"}, []model.VanadisChunk{{ID: "c", Mode: "action", Status: "pending", StallNudges: tc.nudges}}, 0, "")
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			require.NotNil(t, eri.LastDispatch)
			assert.Equal(t, "c", eri.LastDispatch.VanadisChunkID)
			assert.Equal(t, "b", eri.LastDispatch.VanadisBuildID)
			assert.Equal(t, "build:b", eri.LastDispatch.CardKey)
			assert.Equal(t, tc.wantReserved, st.reserved)
		})
	}
}

func TestIsSteerDispatchID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		chunkID    string
		dispatchID string
		want       bool
	}{
		{name: "empty chunk id", chunkID: "", dispatchID: "vanadis-c1-steer-abc", want: false},
		{name: "empty dispatch id", chunkID: "c1", dispatchID: "", want: false},
		{name: "exact prefix without suffix", chunkID: "c1", dispatchID: "vanadis-c1-steer-", want: false},
		{name: "valid steer dispatch id", chunkID: "c1", dispatchID: "vanadis-c1-steer-123456789012", want: true},
		{name: "mismatched chunk id", chunkID: "c1", dispatchID: "vanadis-c2-steer-123456789012", want: false},
		{name: "chunk id containing steer false-match guard", chunkID: "my-steer-chunk", dispatchID: "vanadis-my-steer-chunk-cifail-1", want: false},
		{name: "chunk id containing steer valid steer dispatch", chunkID: "my-steer-chunk", dispatchID: "vanadis-my-steer-chunk-steer-123456789012", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := IsSteerDispatchID(tc.chunkID, tc.dispatchID)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCIRemediationSteerDispatchID(t *testing.T) {
	t.Parallel()
	id1 := CIRemediationSteerDispatchID("c1", "AbCdEf1234", "RoboRev Code Review")
	id2 := CIRemediationSteerDispatchID(" c1 ", "abcdef1234", "roborev")
	id3 := CIRemediationSteerDispatchID("c1", "abcdef1234", "Verify & Build")

	assert.Equal(t, id1, id2, "normalized headSHA and canonicalized RoboRev check name should match")
	assert.NotEqual(t, id1, id3, "distinct checks must produce distinct steer dispatch IDs")
	assert.True(t, IsSteerDispatchID("c1", id1))
	assert.True(t, IsSteerDispatchID("c1", id3))
	assert.Contains(t, id1, "vanadis-c1-steer-cifail-")
}

func TestDispatchChunkSteer(t *testing.T) {
	t.Parallel()
	errDispatch := errors.New("dispatch rejected")
	tests := []struct {
		name        string
		nilExec     bool
		nilEri      bool
		dispatchErr error
		build       model.VanadisBuild
		chunk       model.VanadisChunk
		prompt      string
		seed        string
		wantErr     string
		wantPrefix  string
	}{
		{
			name:    "nil executor",
			nilExec: true,
			build:   model.VanadisBuild{ID: "b1"},
			chunk:   model.VanadisChunk{ID: "c1"},
			prompt:  "fix it",
			wantErr: "executor or eri client is nil",
		},
		{
			name:    "nil eri client",
			nilEri:  true,
			build:   model.VanadisBuild{ID: "b1"},
			chunk:   model.VanadisChunk{ID: "c1"},
			prompt:  "fix it",
			wantErr: "executor or eri client is nil",
		},
		{
			name:        "eri dispatch error propagates",
			dispatchErr: errDispatch,
			build:       model.VanadisBuild{ID: "b1", Agent: "aerial", ThreadID: "th-1"},
			chunk:       model.VanadisChunk{ID: "c1", Effort: "high"},
			prompt:      "steer prompt",
			wantErr:     "dispatch rejected",
		},
		{
			name:       "successful dispatch",
			build:      model.VanadisBuild{ID: "b1", Agent: "custom-agent", ThreadID: "th-1"},
			chunk:      model.VanadisChunk{ID: "c1", Effort: "high"},
			prompt:     "steer prompt",
			seed:       "seed-123",
			wantPrefix: "vanadis-c1-steer-",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var exec *Executor
			eri := &eritest.Client{DispatchErr: tc.dispatchErr}
			if !tc.nilExec {
				var client EriClient
				if !tc.nilEri {
					client = eri
				}
				exec = NewExecutor("", client, nil, "tok", "owner", nil)
			}
			dispatchID, err := exec.DispatchChunkSteer(context.Background(), tc.build, tc.chunk, tc.prompt, tc.seed)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				assert.Empty(t, dispatchID)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, dispatchID)
			assert.True(t, strings.HasPrefix(dispatchID, tc.wantPrefix))
			require.NotNil(t, eri.LastDispatch)
			assert.Equal(t, tc.build.Agent, eri.LastDispatch.Agent)
			assert.Equal(t, dispatchID, eri.LastDispatch.ID)
			assert.Equal(t, "vanadis", eri.LastDispatch.Source)
			assert.Equal(t, "vanadis-c1", eri.LastDispatch.SessionID)
			assert.Equal(t, tc.build.ThreadID, eri.LastDispatch.TargetID)
			assert.Equal(t, "medium", eri.LastDispatch.Effort)
			assert.False(t, eri.LastDispatch.SkipIfActive)
			assert.Contains(t, eri.LastDispatch.Prompt, tc.prompt)
		})
	}
}
