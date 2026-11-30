package queue

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

type fakeCardUpsert struct {
	cardKey string
	req     eriwire.UpsertCardRequest
}

type fakeCardPatch struct {
	cardKey string
	stepKey string
	req     eriwire.PatchCardStepRequest
}

type fakeCardClient struct {
	mu        sync.Mutex
	upserts   []fakeCardUpsert
	patches   []fakeCardPatch
	upsertErr error
	patchErr  error
	messageID string
	onUpsert  func(cardKey string, req eriwire.UpsertCardRequest)
}

func newFakeCardClient() *fakeCardClient {
	return &fakeCardClient{messageID: "msg-card-1"}
}

func (f *fakeCardClient) UpsertCard(_ context.Context, cardKey string, req eriwire.UpsertCardRequest) (CardAPIResponse, error) {
	f.mu.Lock()
	f.upserts = append(f.upserts, fakeCardUpsert{cardKey: cardKey, req: req})
	err := f.upsertErr
	msgID := f.messageID
	cb := f.onUpsert
	f.mu.Unlock()
	if cb != nil {
		cb(cardKey, req)
	}
	if err != nil {
		return CardAPIResponse{}, err
	}
	return CardAPIResponse{Status: "ok", CardKey: cardKey, MessageID: msgID}, nil
}

func (f *fakeCardClient) PatchCardStep(_ context.Context, cardKey, stepKey string, req eriwire.PatchCardStepRequest) (CardAPIResponse, error) {
	f.mu.Lock()
	f.patches = append(f.patches, fakeCardPatch{cardKey: cardKey, stepKey: stepKey, req: req})
	err := f.patchErr
	msgID := f.messageID
	f.mu.Unlock()
	if err != nil {
		return CardAPIResponse{}, err
	}
	return CardAPIResponse{Status: "ok", CardKey: cardKey, MessageID: msgID}, nil
}

func (f *fakeCardClient) lastUpsert() (eriwire.UpsertCardRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.upserts) == 0 {
		return eriwire.UpsertCardRequest{}, false
	}
	return f.upserts[len(f.upserts)-1].req, true
}

func (f *fakeCardClient) lastPatch() (fakeCardPatch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.patches) == 0 {
		return fakeCardPatch{}, false
	}
	return f.patches[len(f.patches)-1], true
}

func TestChecklistUpdater_ApplyAndDualLinePatch(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	var activated atomic.Bool
	u := NewChecklistUpdater("chan-1", func() { activated.Store(true) },
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-1"),
		WithChecklistAgent("aerial"),
	)

	reply, err := u.Apply(ChecklistInput{
		Title: "Deploy fix",
		Steps: []string{"Inspect logs", "Patch bug"},
		Start: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", reply)
	assert.True(t, activated.Load())
	assert.Equal(t, "turn:t-1", u.CardKey())

	req, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "aerial", req.Agent)
	assert.Equal(t, "chan-1", req.ChannelID)
	assert.Equal(t, "### ⚡ Deploy fix", req.Header)
	assert.True(t, req.ReplaceSteps)
	require.Len(t, req.Steps, 2)
	assert.Equal(t, "prep:0", req.Steps[0].StepKey)
	assert.Equal(t, eriwire.CardStageInProgress, req.Steps[0].Stage)
	assert.Equal(t, "prep:1", req.Steps[1].StepKey)
	assert.Equal(t, eriwire.CardStagePending, req.Steps[1].Stage)

	// Set both prose and tool lines; PATCH sends both simultaneously.
	u.SetStatusLine("Reading handler code")
	u.SetFallbackStatusLine("⚡ Reading `handlers.go`...")
	patch, ok := client.lastPatch()
	require.True(t, ok)
	assert.Equal(t, "turn:t-1", patch.cardKey)
	assert.Equal(t, "prep:0", patch.stepKey)
	require.NotNil(t, patch.req.ProseLine)
	require.NotNil(t, patch.req.ToolLine)
	assert.Equal(t, "Reading handler code", *patch.req.ProseLine)
	assert.Equal(t, "⚡ Reading `handlers.go`...", *patch.req.ToolLine)

	// Finalizing clears prose/tool lines and marks header Done when all completed.
	_, err = u.Apply(ChecklistInput{Done: []int{1, 2}})
	require.NoError(t, err)
	u.FlushAndStop(ChecklistOutcomeCompleted)
	finalReq, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "### ✅ Deploy fix", finalReq.Header)
	assert.Equal(t, progresscard.ColorDone, finalReq.AccentColor)
	assert.NotNil(t, finalReq.CompletedAt)
	for _, s := range finalReq.Steps {
		assert.Empty(t, s.ProseLine)
		assert.Empty(t, s.ToolLine)
	}
}

func TestChecklistUpdater_SurfacesCardAPIErrors(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	client.upsertErr = errors.New("503 jetstream unavailable")
	u := NewChecklistUpdater("chan-1", nil,
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-err"),
	)

	_, err := u.Apply(ChecklistInput{
		Title: "Failing card",
		Steps: []string{"Step 1", "Step 2"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "503 jetstream unavailable")
}

func TestChecklistUpdater_Validation(t *testing.T) {
	t.Parallel()

	u := NewChecklistUpdater("chan-1", nil, WithChecklistCardClient(newFakeCardClient()))
	cases := []struct {
		name  string
		input ChecklistInput
		want  string
	}{
		{name: "empty", input: ChecklistInput{}, want: "rejected:"},
		{name: "too_few_steps", input: ChecklistInput{Title: "One", Steps: []string{"Only one"}}, want: "rejected:"},
		{name: "missing_title", input: ChecklistInput{Steps: []string{"A", "B"}}, want: "rejected:"},
		{name: "start_without_items", input: ChecklistInput{Start: 1}, want: "rejected:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reply, err := u.Apply(tc.input)
			require.NoError(t, err)
			assert.Contains(t, reply, tc.want)
		})
	}
}

func TestHTTPCardClient_AndPatchCardStepLines(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotMethod, gotPath string
	var gotPatch eriwire.PatchCardStepRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotMethod = r.Method
		gotPath = r.URL.Path
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotPatch))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, writeErr := w.Write([]byte(`{"status":"ok","card_key":"turn:t-9","message_id":"msg-9"}`))
		assert.NoError(t, writeErr)
	}))
	defer srv.Close()

	pool := NewWorkerPool(WorkerPoolConfig{
		EriURL:        srv.URL,
		EriHTTPClient: srv.Client(),
	})
	err := pool.PatchCardStepLines(context.Background(), "turn:t-9", "chunk:c-1", "Running tests", "⚡ Executing `go test`...")
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, http.MethodPatch, gotMethod)
	assert.Equal(t, "/internal/cards/turn:t-9/steps/chunk:c-1", gotPath)
	require.NotNil(t, gotPatch.ProseLine)
	require.NotNil(t, gotPatch.ToolLine)
	assert.Equal(t, "Running tests", *gotPatch.ProseLine)
	assert.Equal(t, "⚡ Executing `go test`...", *gotPatch.ToolLine)
}

func TestDispatchSubjectStartIndicators_DirectEriPatchWhenCardKeyPresent(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	pool := NewWorkerPool(WorkerPoolConfig{CardClient: client})
	te := &turnExecution{
		pool:    pool,
		turnCtx: context.Background(),
		dispatch: &db.Dispatch{
			ID:             "disp-1",
			Source:         "vanadis",
			VanadisChunkID: "chunk-alpha",
			CardKey:        "turn:t-handoff",
		},
	}

	stop := dispatchSubject{pool: pool}.startIndicators(te)
	require.NotNil(t, te.statusUpdater)
	assert.NotNil(t, te.statusUpdater.dualFlushFunc)
	stop()

	patch, ok := client.lastPatch()
	require.True(t, ok)
	assert.Equal(t, "turn:t-handoff", patch.cardKey)
	assert.Equal(t, "chunk:chunk-alpha", patch.stepKey)
	require.NotNil(t, patch.req.ProseLine)
	require.NotNil(t, patch.req.ToolLine)
	assert.Empty(t, *patch.req.ProseLine)
	assert.Empty(t, *patch.req.ToolLine)
}

func TestHTTPCardClient_UpsertAndErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/cards/turn:ok":
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`{"status":"ok","card_key":"turn:ok","message_id":"m-1"}`))
			assert.NoError(t, err)
		case "/internal/cards/turn:badjson":
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`{invalid`))
			assert.NoError(t, err)
		default:
			http.Error(w, "boom", http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	client := NewHTTPCardClient(srv.URL, nil)
	resp, err := client.UpsertCard(context.Background(), "turn:ok", eriwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.NoError(t, err)
	assert.Equal(t, "m-1", resp.MessageID)

	_, err = client.UpsertCard(context.Background(), "turn:badjson", eriwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.Error(t, err)

	_, err = client.UpsertCard(context.Background(), "turn:fail", eriwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.Error(t, err)

	// Nil/empty PatchCardStepLines and default eriHTTPClient paths.
	var nilPool *WorkerPool
	assert.NoError(t, nilPool.PatchCardStepLines(context.Background(), "turn:ok", "chunk:1", "p", "t"))
	emptyPool := NewWorkerPool(WorkerPoolConfig{EriURL: srv.URL})
	assert.NotNil(t, emptyPool.eriHTTPClient())
	assert.NoError(t, emptyPool.PatchCardStepLines(context.Background(), "", "chunk:1", "p", "t"))
}

func TestChecklistUpdater_LifecycleAndBounds(t *testing.T) {
	t.Parallel()

	var nilU *ChecklistUpdater
	reply, err := nilU.Apply(ChecklistInput{})
	require.NoError(t, err)
	assert.Contains(t, reply, "unavailable")
	nilU.SetStatusLine("x")
	nilU.SetFallbackStatusLine("y")
	assert.False(t, nilU.IsActive())
	assert.Empty(t, nilU.CardKey())
	assert.Nil(t, nilU.Snapshot())
	assert.False(t, nilU.Detach())
	assert.Nil(t, nilU.StopWithoutFinalize())
	nilU.FlushAndStop(ChecklistOutcomeCompleted)

	client := newFakeCardClient()
	client.patchErr = errors.New("patch fail")
	u := NewChecklistUpdater("chan-edge", nil, WithChecklistCardClient(client))
	_, err = u.Apply(ChecklistInput{Title: "Edge", Steps: []string{"A", "B"}, Start: 1, Done: []int{1}})
	require.NoError(t, err)
	// Restart completed item, add excess items, and pass out-of-range start/done.
	reply, err = u.Apply(ChecklistInput{
		Add:   []string{"C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M"},
		Start: 1,
		Done:  []int{99},
	})
	require.NoError(t, err)
	assert.Contains(t, reply, "ignored")
	u.SetStatusLine("prose")
	u.SetStatusLine("prose") // unchanged no-op
	u.SetFallbackStatusLine("tool")
	u.SetFallbackStatusLine("tool") // unchanged no-op

	snap := u.StopWithoutFinalize()
	require.NotNil(t, snap)
	reply, err = u.Apply(ChecklistInput{Done: []int{2}})
	require.NoError(t, err)
	assert.Contains(t, reply, "already finalized")

	// StopWithoutFinalize after Detach returns nil.
	u2 := NewChecklistUpdater("chan-edge-2", nil, WithChecklistCardClient(client))
	_, err = u2.Apply(ChecklistInput{Title: "A very long title that exceeds eighty runes so capChecklistRunes truncates it cleanly here", Steps: []string{"One", "Two"}})
	require.NoError(t, err)
	assert.True(t, u2.Detach())
	assert.Nil(t, u2.StopWithoutFinalize())
	_, err = u2.Apply(ChecklistInput{Steps: []string{"   "}})
	require.NoError(t, err)
	_, err = u2.Apply(ChecklistInput{Add: []string{"   "}})
	require.NoError(t, err)
}

func TestWorkerPool_FinalizeChecklistError(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	pool := NewWorkerPool(WorkerPoolConfig{AgentName: "aerial", CardClient: client})
	pool.FinalizeChecklistError("thread-1", "turn-err-1", &ChecklistSnapshot{
		Title: "Prep",
		Items: []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}, {Subject: "Step 2", Status: ChecklistStatusPending}},
	})
	last, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "### ❌ Prep", last.Header)
	assert.Equal(t, "aerial", last.Agent)
}

func TestChecklistUpdater_OutcomesAndPoolSyncOptions(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	u := NewChecklistUpdater("chan-out", nil,
		WithChecklistCardClient(client),
		WithChecklistSnapshot(nil),
	)
	_, err := u.Apply(ChecklistInput{Title: "Partial", Steps: []string{"A", "B"}, Done: []int{1}})
	require.NoError(t, err)
	u.FlushAndStop(ChecklistOutcomeCompleted)
	last, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "### 🏁 Partial", last.Header)

	// syncActiveStepLines no-op when all steps completed.
	uDone := NewChecklistUpdater("chan-done", nil, WithChecklistCardClient(client))
	_, err = uDone.Apply(ChecklistInput{Title: "AllDone", Steps: []string{"A", "B"}, Done: []int{1, 2}})
	require.NoError(t, err)
	uDone.SetStatusLine("ignored when all done")
	uDone.SetFallbackStatusLine("ignored when all done")

	// Nil pool / dispatch turn checklistSyncOption returns nil.
	var nilPool *WorkerPool
	assert.Nil(t, nilPool.checklistSyncOption("th-1", "t-1"))
	var nilTE *turnExecution
	assert.Nil(t, nilTE.checklistSyncOption())
	dispTE := &turnExecution{pool: NewWorkerPool(WorkerPoolConfig{RestateIngressURL: "http://restate"}), dispatch: &db.Dispatch{ID: "d-1"}}
	assert.Nil(t, dispTE.checklistSyncOption())

	// FinalizeChecklistError with nil snapshot is a no-op; FlushAndStop with card API error logs cleanly.
	dispTE.pool.FinalizeChecklistError("th-1", "t-1", nil)
	errClient := newFakeCardClient()
	uErrFin := NewChecklistUpdater("chan-err-fin", nil, WithChecklistCardClient(errClient))
	_, err = uErrFin.Apply(ChecklistInput{Title: "ErrFin", Steps: []string{"A", "B"}})
	require.NoError(t, err)
	errClient.upsertErr = errors.New("503")
	uErrFin.FlushAndStop(ChecklistOutcomeError)
	assert.Empty(t, capChecklistRunes("abc", 0))
	assert.Nil(t, checklistItemsToProgressSteps(nil))
	assert.False(t, allChecklistItemsCompleted(nil))
	assert.Equal(t, progresscard.StagePending, checklistRowStage(ChecklistStatusPending))
}
