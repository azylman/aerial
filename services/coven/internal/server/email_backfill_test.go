package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type backfillStubEmailClient struct {
	mu           sync.Mutex
	searchFunc   func(query, pageToken string) ([]EmailMessageHeader, string, error)
	threads      map[string]*EmailThread
	threadErrs   map[string]error
	searchCalls  []string
	searchTokens []string
}

func (c *backfillStubEmailClient) SearchMessages(_ context.Context, _, query string, _ int, pageToken string) ([]EmailMessageHeader, string, error) {
	c.mu.Lock()
	c.searchCalls = append(c.searchCalls, query)
	c.searchTokens = append(c.searchTokens, pageToken)
	fn := c.searchFunc
	c.mu.Unlock()
	if fn != nil {
		return fn(query, pageToken)
	}
	return nil, "", nil
}

func (c *backfillStubEmailClient) GetThreadContent(_ context.Context, _, threadID string) (*EmailThread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.threadErrs != nil {
		if err, ok := c.threadErrs[threadID]; ok {
			return nil, err
		}
	}
	if c.threads != nil {
		if th, ok := c.threads[threadID]; ok {
			return th, nil
		}
	}
	return nil, errors.New("thread not found")
}

func (*backfillStubEmailClient) Close() error { return nil }

func newBackfillHarness(t *testing.T, key string, opts ...restatetest.Option) *restatetest.ObjectHarness {
	t.Helper()
	h := restatetest.NewObjectHarness(t, key, opts...)
	h.Context.On("RandUUID").Return(uuid.MustParse("11111111-1111-1111-1111-111111111111")).Maybe()
	return h
}

func TestCovenEmailBackfill_StartValidationAndDefaults(t *testing.T) {
	t.Parallel()

	bf := NewCovenEmailBackfill(NewWorker(WorkerConfig{}))

	invalidCases := []struct {
		name string
		req  StartBackfillRequest
	}{
		{name: "negative_days", req: StartBackfillRequest{Days: -1}},
		{name: "too_many_days", req: StartBackfillRequest{Days: 366}},
		{name: "negative_window_days", req: StartBackfillRequest{WindowDays: -1}},
		{name: "too_many_window_days", req: StartBackfillRequest{WindowDays: 15}},
		{name: "negative_batch_limit", req: StartBackfillRequest{BatchLimit: -1}},
		{name: "too_large_batch_limit", req: StartBackfillRequest{BatchLimit: 11}},
		{name: "too_small_pace_seconds", req: StartBackfillRequest{PaceSeconds: 4}},
		{name: "too_large_pace_seconds", req: StartBackfillRequest{PaceSeconds: 3601}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newBackfillHarness(t, "aerial")
			_, err := bf.Start(h.ObjCtx, tc.req)
			require.Error(t, err)
			assert.Equal(t, http.StatusBadRequest, restatetest.TerminalCode(err))
		})
	}

	// Defaults applied when fields omitted.
	h := newBackfillHarness(t, "aerial")
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, status.Active)
	assert.Equal(t, backfillPhaseSent, status.Phase)
	assert.True(t, status.IncludePrimary)
	assert.Equal(t, defaultBackfillDays, int((status.EndUnix-status.StartUnix)/secondsPerDay))
	assert.Equal(t, defaultBackfillWindowDays, status.WindowDays)
	assert.Equal(t, defaultBackfillBatchLimit, status.BatchLimit)
	assert.Equal(t, defaultBackfillPaceSeconds, status.PaceSeconds)
	assert.NotEmpty(t, status.RunID)
	_, parseErr := uuid.Parse(status.RunID)
	assert.NoError(t, parseErr)

	sends := h.Sends()
	require.Len(t, sends, 1)
	assert.Equal(t, "CovenEmailBackfill", sends[0].Service)
	assert.Equal(t, "Step", sends[0].Method)
	assert.Equal(t, StepBackfillRequest{RunID: status.RunID}, sends[0].Input)

	// Starting while already active returns terminal 412.
	_, err = bf.Start(h.ObjCtx, StartBackfillRequest{})
	require.Error(t, err)
	assert.Equal(t, http.StatusPreconditionFailed, restatetest.TerminalCode(err))
}

func TestCovenEmailBackfill_TwoPhaseSentToPrimaryAndCompletion(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)

	require.NoError(t, sqlStore.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Acme Corp", Kind: "organization", Summary: "Vendor"},
		},
	}))

	now := time.Now().UTC()
	emailClient := &backfillStubEmailClient{
		searchFunc: func(query, _ string) ([]EmailMessageHeader, string, error) {
			if strings.Contains(query, "in:sent") {
				return []EmailMessageHeader{
					{MessageID: "m-sent-1", ThreadID: "th-sent", From: "user@example.com", Date: now},
				}, "", nil
			}
			return []EmailMessageHeader{
				{MessageID: "m-in-1", ThreadID: "th-inbound", From: "billing@acme.example", Date: now},
			}, "", nil
		},
		threads: map[string]*EmailThread{
			"th-sent": {
				ThreadID: "th-sent",
				Subject:  "Kickoff",
				Messages: []EmailThreadMessage{
					{From: "user@example.com", To: "jordan@example.com", Body: "Working with Jordan on Atlas."},
				},
			},
			"th-inbound": {
				ThreadID: "th-inbound",
				Subject:  "Renewal",
				Messages: []EmailThreadMessage{
					{From: "billing@acme.example", To: "user@example.com", Body: "Acme Corp renewed the plan."},
				},
			},
		},
	}

	worker := NewWorker(WorkerConfig{
		Store:       sqlStore,
		Ollama:      &MockOllamaClient{embedding: emb},
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(ctx)
			if strings.Contains(key, "th-sent") {
				return `{
					"facts": [{"action":"ADD","fact_text":"User collaborates with Jordan on Atlas","confidence":0.95,"durability":"high","specificity":"high"}],
					"entity_updates": [{"canonical_name":"Jordan","kind":"person","summary":"Atlas teammate","facts":["Works on Atlas"]}]
				}`, nil
			}
			return `{
				"facts": [{"action":"ADD","fact_text":"Acme Corp renewed the annual plan","confidence":0.95,"durability":"high","specificity":"high"}],
				"entity_updates": [
					{"canonical_name":"Acme Corp","kind":"person","facts":["Renewed annual plan"]},
					{"canonical_name":"Unknown Sender","kind":"person","facts":["Must not be created"]}
				]
			}`, nil
		},
	})
	bf := NewCovenEmailBackfill(worker)

	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{Days: 3, WindowDays: 3, BatchLimit: 3, PaceSeconds: 10})
	require.NoError(t, err)
	require.Equal(t, backfillPhaseSent, status.Phase)

	// Step 1: drains the single 3-day sent window and transitions to primary phase.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))

	midStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, midStatus.Active)
	assert.Equal(t, backfillPhasePrimary, midStatus.Phase)
	assert.Equal(t, 1, midStatus.ThreadsProcessed)
	assert.Equal(t, 1, midStatus.SeenThreadCount)
	assert.Equal(t, midStatus.EndUnix, midStatus.CursorUnix)

	// Step 2: drains the single 3-day primary window and completes, clearing seen threads.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))

	finalStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, finalStatus.Active)
	assert.Equal(t, 2, finalStatus.ThreadsProcessed)
	assert.Equal(t, 0, finalStatus.SeenThreadCount)

	// Verify entity graph invariants.
	matchedJordan, err := sqlStore.MatchEntitiesInText(t.Context(), "Jordan")
	require.NoError(t, err)
	require.Len(t, matchedJordan, 1)
	assert.Equal(t, "person", matchedJordan[0].Kind)

	matchedAcme, err := sqlStore.MatchEntitiesInText(t.Context(), "Acme Corp")
	require.NoError(t, err)
	require.Len(t, matchedAcme, 1)
	assert.Equal(t, "organization", matchedAcme[0].Kind)

	matchedUnknown, err := sqlStore.MatchEntitiesInText(t.Context(), "Unknown Sender")
	require.NoError(t, err)
	assert.Empty(t, matchedUnknown)
}

func TestCovenEmailBackfill_FastForwardsEmptyWindows(t *testing.T) {
	t.Parallel()

	emailClient := &backfillStubEmailClient{}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	bf := NewCovenEmailBackfill(worker)

	includePrimary := false
	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{
		Days:           15,
		WindowDays:     3,
		IncludePrimary: &includePrimary,
		PaceSeconds:    10,
	})
	require.NoError(t, err)

	// 15 days / 3-day windows = 5 empty windows -> all 5 fast-forwarded in a single Step and completed.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))

	finalStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, finalStatus.Active)
	assert.Equal(t, 5, finalStatus.WindowsCompleted)
	assert.Len(t, emailClient.searchCalls, 5)
}

func TestCovenEmailBackfill_PageTokenResume(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)
	now := time.Now().UTC()

	emailClient := &backfillStubEmailClient{
		searchFunc: func(_, pageToken string) ([]EmailMessageHeader, string, error) {
			if pageToken == "" {
				return []EmailMessageHeader{
					{MessageID: "m1", ThreadID: "th-1", From: "user@example.com", Date: now},
				}, "tok-page-2", nil
			}
			return []EmailMessageHeader{
				{MessageID: "m2", ThreadID: "th-2", From: "user@example.com", Date: now},
			}, "", nil
		},
		threads: map[string]*EmailThread{
			"th-1": {ThreadID: "th-1", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Page 1"}}},
			"th-2": {ThreadID: "th-2", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Page 2"}}},
		},
	}

	worker := NewWorker(WorkerConfig{
		Store:       sqlStore,
		Ollama:      &MockOllamaClient{embedding: emb},
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(_ context.Context, _ string) (string, error) {
			return `{"facts":[]}`, nil
		},
	})
	bf := NewCovenEmailBackfill(worker)

	includePrimary := false
	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{
		Days:           3,
		WindowDays:     3,
		IncludePrimary: &includePrimary,
		PaceSeconds:    10,
	})
	require.NoError(t, err)

	// Step 1 processes page 1 and persists tok-page-2 without advancing the window.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))
	midStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, midStatus.Active)
	assert.Equal(t, "tok-page-2", midStatus.PageToken)
	assert.Equal(t, 1, midStatus.ThreadsProcessed)

	// Step 2 passes tok-page-2, processes page 2, and completes.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))
	finalStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, finalStatus.Active)
	assert.Equal(t, 2, finalStatus.ThreadsProcessed)
	assert.Equal(t, []string{"", "tok-page-2"}, emailClient.searchTokens)
}

func TestCovenEmailBackfill_StaleRunIDFencingAndCancel(t *testing.T) {
	t.Parallel()

	emailClient := &backfillStubEmailClient{}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	bf := NewCovenEmailBackfill(worker)

	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{})
	require.NoError(t, err)

	// Stale RunID is a clean no-op.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: "stale-run-id"}))
	assert.Empty(t, emailClient.searchCalls)

	// Cancel deactivates and clears seen threads.
	h.SetState(backfillSeenThreadsKey, map[string]string{"th-1": "m1"})
	cancelled, err := bf.Cancel(h.ObjCtx, CancelBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, cancelled.Active)
	assert.Equal(t, 0, cancelled.SeenThreadCount)

	// Step after Cancel is a clean no-op.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))
	assert.Empty(t, emailClient.searchCalls)
}

func TestCovenEmailBackfill_RateLimitDeferral(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	now := time.Now().UTC()

	emailClient := &backfillStubEmailClient{
		searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
			return []EmailMessageHeader{
				{MessageID: "m1", ThreadID: "th-1", From: "user@example.com", Date: now},
			}, "", nil
		},
		threads: map[string]*EmailThread{
			"th-1": {ThreadID: "th-1", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Hello"}}},
		},
	}

	worker := NewWorker(WorkerConfig{
		Store:          sqlStore,
		EmailClient:    emailClient,
		RateLimitDelay: 5 * time.Minute,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(_ context.Context, _ string) (string, error) {
			return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
		},
	})
	bf := NewCovenEmailBackfill(worker)

	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{Days: 3, WindowDays: 3, PaceSeconds: 10})
	require.NoError(t, err)

	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))

	afterStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, afterStatus.Active)
	assert.Equal(t, 1, afterStatus.RLAttempt)
	assert.Equal(t, 0, afterStatus.ThreadsProcessed)

	sends := h.Sends()
	require.Len(t, sends, 2)
	assert.True(t, sends[1].Delayed)
	assert.Equal(t, StepBackfillRequest{RunID: status.RunID}, sends[1].Input)
}

func TestCovenEmailBackfill_NonTransientMCPErrorIsolation(t *testing.T) {
	t.Parallel()

	emailClient := &backfillStubEmailClient{
		searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
			return nil, "", errors.New("oauth token revoked")
		},
	}
	worker := NewWorker(WorkerConfig{
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	})
	bf := NewCovenEmailBackfill(worker)

	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	status, err := bf.Start(h.ObjCtx, StartBackfillRequest{})
	require.NoError(t, err)

	// Non-transient search error deactivates cleanly with LastError, clears seen threads, and returns nil.
	h.SetState(backfillSeenThreadsKey, map[string]string{"th-old": "m-old"})
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: status.RunID}))

	afterStatus, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, afterStatus.Active)
	assert.Equal(t, 0, afterStatus.SeenThreadCount)
	assert.Contains(t, afterStatus.LastError, "oauth token revoked")

	// Transient search error returns retryable error and keeps backfill active.
	transientClient := &backfillStubEmailClient{
		searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
			return nil, "", errors.New("upstream 503 service unavailable")
		},
	}
	transientBF := NewCovenEmailBackfill(NewWorker(WorkerConfig{
		EmailClient: transientClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	}))
	th := newBackfillHarness(t, "aerial")
	tStatus, err := transientBF.Start(th.ObjCtx, StartBackfillRequest{})
	require.NoError(t, err)
	stepErr := transientBF.Step(th.ObjCtx, StepBackfillRequest{RunID: tStatus.RunID})
	require.Error(t, stepErr)
	assert.Equal(t, 0, restatetest.TerminalCode(stepErr))
	stillActive, err := transientBF.Status(th.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, stillActive.Active)
}

func TestCovenEmailBackfill_MultiPageExceedingBatchLimitProcessesAllThreads(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)
	now := time.Now().UTC()

	emailClient := &backfillStubEmailClient{
		searchFunc: func(_, pageToken string) ([]EmailMessageHeader, string, error) {
			if pageToken == "" {
				return []EmailMessageHeader{
					{MessageID: "m1", ThreadID: "th-1", From: "user@example.com", Date: now},
					{MessageID: "m2", ThreadID: "th-2", From: "user@example.com", Date: now.Add(-time.Minute)},
					{MessageID: "m3", ThreadID: "th-3", From: "user@example.com", Date: now.Add(-2 * time.Minute)},
				}, "tok-page-2", nil
			}
			return []EmailMessageHeader{
				{MessageID: "m4", ThreadID: "th-4", From: "user@example.com", Date: now.Add(-3 * time.Minute)},
			}, "", nil
		},
		threads: map[string]*EmailThread{
			"th-1": {ThreadID: "th-1", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Thread 1"}}},
			"th-2": {ThreadID: "th-2", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Thread 2"}}},
			"th-3": {ThreadID: "th-3", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Thread 3"}}},
			"th-4": {ThreadID: "th-4", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Thread 4"}}},
		},
	}

	var processed []string
	worker := NewWorker(WorkerConfig{
		Store:       sqlStore,
		Ollama:      &MockOllamaClient{embedding: emb},
		EmailClient: emailClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			processed = append(processed, eriwire.LLMKeyFrom(ctx))
			return `{"facts":[]}`, nil
		},
	})
	bf := NewCovenEmailBackfill(worker)

	includePrimary := false
	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	st, err := bf.Start(h.ObjCtx, StartBackfillRequest{
		Days:           3,
		WindowDays:     3,
		BatchLimit:     2,
		IncludePrimary: &includePrimary,
		PaceSeconds:    10,
	})
	require.NoError(t, err)

	// Step 1: processes th-1 and th-2; keeps PageToken "" because th-3 remains on page 1.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: st.RunID}))
	s1, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, s1.Active)
	assert.Equal(t, "", s1.PageToken)
	assert.Equal(t, 2, s1.ThreadsProcessed)

	// Step 2: re-queries page 1, processes th-3, and advances PageToken to tok-page-2.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: st.RunID}))
	s2, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, s2.Active)
	assert.Equal(t, "tok-page-2", s2.PageToken)
	assert.Equal(t, 3, s2.ThreadsProcessed)

	// Step 3: queries tok-page-2, processes th-4, and completes.
	require.NoError(t, bf.Step(h.ObjCtx, StepBackfillRequest{RunID: st.RunID}))
	s3, err := bf.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, s3.Active)
	assert.Equal(t, 4, s3.ThreadsProcessed)
	assert.Len(t, processed, 4)
	assert.Equal(t, []string{"", "", "tok-page-2"}, emailClient.searchTokens)
}

func TestCovenEmailBackfill_BatchLimitAndUnconfiguredGuards(t *testing.T) {
	t.Parallel()

	// Nil worker/client and disabled config return FatalError cleanly.
	var nilBF *CovenEmailBackfill
	res, err := nilBF.searchBackfillWindow(t.Context(), EmailBackfillState{CursorUnix: 100}, nil)
	require.NoError(t, err)
	assert.Contains(t, res.FatalError, "not configured")

	disabledBF := NewCovenEmailBackfill(NewWorker(WorkerConfig{
		EmailClient:    &backfillStubEmailClient{},
		EmailIngestion: config.EmailIngestionConfig{Enabled: false},
	}))
	res, err = disabledBF.searchBackfillWindow(t.Context(), EmailBackfillState{CursorUnix: 100}, nil)
	require.NoError(t, err)
	assert.Contains(t, res.FatalError, "disabled")

	// All candidates on page already seen with a nextToken returns nextToken without advancing window.
	now := time.Now().UTC()
	seenPageClient := &backfillStubEmailClient{
		searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
			return []EmailMessageHeader{{MessageID: "m1", ThreadID: "th-1", From: "user@example.com", Date: now}}, "tok-next", nil
		},
	}
	seenPageBF := NewCovenEmailBackfill(NewWorker(WorkerConfig{
		EmailClient: seenPageClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
	}))
	res, err = seenPageBF.searchBackfillWindow(t.Context(), EmailBackfillState{
		Phase:      backfillPhaseSent,
		StartUnix:  1,
		CursorUnix: 100000,
		WindowDays: 3,
		BatchLimit: 3,
	}, map[string]string{"th-1": "m1"})
	require.NoError(t, err)
	assert.Equal(t, "tok-next", res.NextPageToken)
	assert.Empty(t, res.Candidates)

	// BatchLimit=1 with a permanently failing first thread makes progress to the second thread and completes.
	batchClient := &backfillStubEmailClient{
		searchFunc: func(_, _ string) ([]EmailMessageHeader, string, error) {
			return []EmailMessageHeader{
				{MessageID: "m1", ThreadID: "th-fail", From: "user@example.com", Date: now},
				{MessageID: "m2", ThreadID: "th-second", From: "user@example.com", Date: now.Add(-time.Minute)},
			}, "", nil
		},
		threadErrs: map[string]error{"th-fail": errors.New("permanent fetch failure")},
		threads: map[string]*EmailThread{
			"th-second": {ThreadID: "th-second", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Second thread"}}},
		},
	}
	batchBF := NewCovenEmailBackfill(NewWorker(WorkerConfig{
		Store:       store.NewSQLStore(newTestDB(t)),
		EmailClient: batchClient,
		EmailIngestion: config.EmailIngestionConfig{
			Enabled:   true,
			MCPURL:    "http://google-mcp.aerial/mcp",
			UserEmail: "user@example.com",
		},
		LLMClient: func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil },
	}))
	includePrimary := false
	h := newBackfillHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	st, err := batchBF.Start(h.ObjCtx, StartBackfillRequest{
		Days:           3,
		WindowDays:     3,
		BatchLimit:     1,
		IncludePrimary: &includePrimary,
		PaceSeconds:    10,
	})
	require.NoError(t, err)

	// Step 1: th-fail fails, is recorded in seen so it doesn't stall the page.
	require.NoError(t, batchBF.Step(h.ObjCtx, StepBackfillRequest{RunID: st.RunID}))
	after1, err := batchBF.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.True(t, after1.Active)
	assert.Equal(t, 0, after1.ThreadsProcessed)
	assert.Equal(t, 1, after1.SeenThreadCount)

	// Step 2: skips th-fail, processes th-second, and completes cleanly.
	require.NoError(t, batchBF.Step(h.ObjCtx, StepBackfillRequest{RunID: st.RunID}))
	after2, err := batchBF.Status(h.ObjCtx, StatusBackfillRequest{})
	require.NoError(t, err)
	assert.False(t, after2.Active)
	assert.Equal(t, 1, after2.ThreadsProcessed)
	assert.Equal(t, 0, after2.SeenThreadCount)

	// Seen-cap eviction keeps map bounded at maxBackfillSeenThreads while never evicting current-page threads.
	fullSeen := make(map[string]string, maxBackfillSeenThreads)
	for i := range maxBackfillSeenThreads {
		fullSeen[fmt.Sprintf("th-%05d", i)] = "m"
	}
	pageProtected := map[string]struct{}{"aa-page-1": {}, "aa-page-2": {}}
	recordBackfillSeenThread(fullSeen, "aa-page-1", "m-p1", pageProtected)
	recordBackfillSeenThread(fullSeen, "aa-page-2", "m-p2", pageProtected)
	assert.Len(t, fullSeen, maxBackfillSeenThreads)
	assert.Equal(t, "m-p1", fullSeen["aa-page-1"])
	assert.Equal(t, "m-p2", fullSeen["aa-page-2"])
	assert.NotContains(t, fullSeen, "th-00000")
	assert.NotContains(t, fullSeen, "th-00001")
}

func TestBuildBackfillGmailQuery_ExcludedSentDomains(t *testing.T) {
	t.Parallel()

	sentQuery := buildBackfillGmailQuery(backfillPhaseSent, 1000, 2000, []string{"frames.example.com"})
	assert.Equal(t, "in:sent after:1000 before:2000 -in:drafts -to:frames.example.com", sentQuery)

	primaryQuery := buildBackfillGmailQuery(backfillPhasePrimary, 1000, 2000, []string{"frames.example.com"})
	assert.NotContains(t, primaryQuery, "-to:frames.example.com")
	assert.Contains(t, primaryQuery, "in:inbox category:primary after:1000 before:2000")
}
