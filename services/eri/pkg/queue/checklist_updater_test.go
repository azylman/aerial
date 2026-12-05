package queue

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type fakeCardUpsert struct {
	cardKey string
	req     cardwire.UpsertCardRequest
}

type fakeCardPatch struct {
	cardKey string
	stepKey string
	req     cardwire.PatchCardStepRequest
}

type fakeCardClient struct {
	mu           sync.Mutex
	upserts      []fakeCardUpsert
	patches      []fakeCardPatch
	upsertErr    error
	patchErr     error
	messageID    string
	onUpsert     func(cardKey string, req cardwire.UpsertCardRequest)
	patchEnter   chan struct{}
	patchRelease chan struct{}
}

func newFakeCardClient() *fakeCardClient {
	return &fakeCardClient{messageID: "msg-card-1"}
}

func (f *fakeCardClient) UpsertCard(_ context.Context, cardKey string, req cardwire.UpsertCardRequest) (CardAPIResponse, error) {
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

func (f *fakeCardClient) PatchCardStep(_ context.Context, cardKey, stepKey string, req cardwire.PatchCardStepRequest) (CardAPIResponse, error) {
	f.mu.Lock()
	enter := f.patchEnter
	release := f.patchRelease
	f.mu.Unlock()
	if enter != nil {
		enter <- struct{}{}
	}
	if release != nil {
		<-release
	}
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

func (f *fakeCardClient) lastUpsert() (cardwire.UpsertCardRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.upserts) == 0 {
		return cardwire.UpsertCardRequest{}, false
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
	assert.Equal(t, "turn:t-1", checklistCardKey(u))

	req, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "aerial", req.Agent)
	assert.Equal(t, "chan-1", req.ChannelID)
	assert.Equal(t, "## Deploy fix", req.Header)
	assert.True(t, req.ReplaceSteps)
	require.Len(t, req.Steps, 2)
	assert.Equal(t, "prep:0", req.Steps[0].StepKey)
	assert.Equal(t, cardwire.CardStageInProgress, req.Steps[0].Stage)
	assert.Equal(t, "prep:1", req.Steps[1].StepKey)
	assert.Equal(t, cardwire.CardStagePending, req.Steps[1].Stage)

	// Set both prose and tool lines; async coalesced PATCH sends both simultaneously.
	u.SetStatusLine("Reading handler code")
	u.SetFallbackStatusLine("⚡ Reading `handlers.go`...")
	require.Eventually(t, func() bool {
		p, hasPatch := client.lastPatch()
		return hasPatch && p.req.ProseLine != nil && *p.req.ProseLine == "Reading handler code" &&
			p.req.ToolLine != nil && *p.req.ToolLine == "⚡ Reading `handlers.go`..."
	}, time.Second, 5*time.Millisecond)
	patch, ok := client.lastPatch()
	require.True(t, ok)
	assert.Equal(t, "turn:t-1", patch.cardKey)
	assert.Equal(t, "prep:0", patch.stepKey)

	// Finalizing clears prose/tool lines and marks header Done when all completed.
	_, err = u.Apply(ChecklistInput{Done: []int{1, 2}})
	require.NoError(t, err)
	u.FlushAndStop(ChecklistOutcomeCompleted)
	finalReq, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "## Deploy fix", finalReq.Header)
	assert.Equal(t, progresscard.ColorDone, finalReq.AccentColor)
	assert.NotNil(t, finalReq.CompletedAt)
	for _, s := range finalReq.Steps {
		assert.Empty(t, s.ProseLine)
		assert.Empty(t, s.ToolLine)
	}
}

func TestChecklistUpdater_ToolLatchAndThinkingFallback(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	u := NewChecklistUpdater("chan-latch", nil,
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-latch"),
	)
	u.toolLatchDuration = 50 * time.Millisecond
	defer u.FlushAndStop(ChecklistOutcomeCompleted)

	_, err := u.Apply(ChecklistInput{
		Title: "Latch test",
		Steps: []string{"Step 1", "Step 2"},
		Start: 1,
	})
	require.NoError(t, err)

	// SetThinkingIfIdle sets thinking indicator when no tool is active or latched.
	u.SetThinkingIfIdle()
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == thinkingStatusLine
	}, time.Second, 5*time.Millisecond)

	// Starting a tool replaces thinking, and FinishToolActivity latches it before expiring to thinkingStatusLine.
	u.SetFallbackStatusLine("⚡ Reading `sink.go`...")
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == "⚡ Reading `sink.go`..."
	}, time.Second, 5*time.Millisecond)

	finishedAt := time.Now()
	u.FinishToolActivity()
	// Immediately after FinishToolActivity, tool remains latched with a deadline set.
	u.mu.Lock()
	assert.Equal(t, "⚡ Reading `sink.go`...", u.fallbackStatusLine)
	assert.False(t, u.toolLatchUntil.IsZero())
	u.mu.Unlock()

	// After latch expiry, tool line automatically transitions to thinkingStatusLine (and not before the latch elapses).
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == thinkingStatusLine
	}, time.Second, 5*time.Millisecond)
	assert.GreaterOrEqual(t, time.Since(finishedAt), 40*time.Millisecond)

	// Starting a new tool before latch expiry cancels the pending latch.
	u.SetFallbackStatusLine("⚡ Executing `go test`...")
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == "⚡ Executing `go test`..."
	}, time.Second, 5*time.Millisecond)
	u.FinishToolActivity()
	u.SetFallbackStatusLine("⚡ Editing `status_updater.go`...")
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == "⚡ Editing `status_updater.go`..."
	}, time.Second, 5*time.Millisecond)
	assert.Never(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.req.ToolLine != nil && *p.req.ToolLine == thinkingStatusLine
	}, 80*time.Millisecond, 10*time.Millisecond)

	// Space falling exactly at the truncation cut preserves the whole preceding word.
	assert.Equal(t, "hello…", truncateWordRunes("hello world", 6))

	// Pre-activation calls do not leak thinking state into the initial upsert; zero latch switches immediately.
	uZero := NewChecklistUpdater("chan-zero", nil,
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-zero"),
	)
	uZero.toolLatchDuration = 0
	defer uZero.FlushAndStop(ChecklistOutcomeCompleted)
	uZero.FinishToolActivity()
	uZero.SetThinkingIfIdle()
	_, err = uZero.Apply(ChecklistInput{Title: "Zero latch", Steps: []string{"A", "B"}, Start: 1})
	require.NoError(t, err)
	initialUpsert, ok := client.lastUpsert()
	require.True(t, ok)
	require.NotEmpty(t, initialUpsert.Steps)
	assert.Empty(t, initialUpsert.Steps[0].ToolLine)

	uZero.SetFallbackStatusLine("⚡ Reading `a.go`...")
	uZero.FinishToolActivity()
	require.Eventually(t, func() bool {
		p, ok := client.lastPatch()
		return ok && p.cardKey == "turn:t-zero" && p.req.ToolLine != nil && *p.req.ToolLine == thinkingStatusLine
	}, time.Second, 5*time.Millisecond)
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
	var gotPatch cardwire.PatchCardStepRequest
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
	te.statusUpdater.Stop()
	te.statusUpdater.SetStatusLine("Running tests")
	te.statusUpdater.HandleStep(&runner.StepUpdateEvent{
		Event:      eventStepUpdate,
		State:      "RUNNING",
		Type:       stepTypeToolCall,
		ToolName:   "run_command",
		ToolDetail: "go test",
	})
	te.statusUpdater.flush()

	livePatch, ok := client.lastPatch()
	require.True(t, ok)
	assert.Equal(t, "turn:t-handoff", livePatch.cardKey)
	assert.Equal(t, "chunk:chunk-alpha", livePatch.stepKey)
	require.NotNil(t, livePatch.req.ProseLine)
	require.NotNil(t, livePatch.req.ToolLine)
	assert.Equal(t, "Running tests", *livePatch.req.ProseLine)
	assert.Equal(t, "Executing `go test`...", *livePatch.req.ToolLine)

	stop()

	clearPatch, ok := client.lastPatch()
	require.True(t, ok)
	assert.Equal(t, "turn:t-handoff", clearPatch.cardKey)
	assert.Equal(t, "chunk:chunk-alpha", clearPatch.stepKey)
	require.NotNil(t, clearPatch.req.ProseLine)
	require.NotNil(t, clearPatch.req.ToolLine)
	assert.Empty(t, *clearPatch.req.ProseLine)
	assert.Empty(t, *clearPatch.req.ToolLine)

	// Without CardKey, startIndicators is a no-op.
	teNoCard := &turnExecution{
		pool:    pool,
		turnCtx: context.Background(),
		dispatch: &db.Dispatch{
			ID:             "disp-no-card",
			Source:         "vanadis",
			TargetID:       "build-no-card-1",
			VanadisChunkID: "chunk-no-card",
		},
	}
	stopNoCard := dispatchSubject{pool: pool}.startIndicators(teNoCard)
	assert.Nil(t, teNoCard.statusUpdater)
	stopNoCard()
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
	resp, err := client.UpsertCard(context.Background(), "turn:ok", cardwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.NoError(t, err)
	assert.Equal(t, "m-1", resp.MessageID)

	_, err = client.UpsertCard(context.Background(), "turn:badjson", cardwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.Error(t, err)

	_, err = client.UpsertCard(context.Background(), "turn:fail", cardwire.UpsertCardRequest{ChannelID: "ch-1"})
	require.Error(t, err)

	// Default eriHTTPClient sends ServiceAccount Bearer token from SATokenPath.
	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("sa-secret-token"), 0o600))
	var gotAuth string
	var authCalls atomic.Int32
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCalls.Add(1)
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, wErr := w.Write([]byte(`{"status":"ok","card_key":"turn:auth"}`))
		assert.NoError(t, wErr)
	}))
	defer authSrv.Close()

	var nilPool *WorkerPool
	assert.NoError(t, nilPool.PatchCardStepLines(context.Background(), "turn:ok", "chunk:1", "p", "t"))
	authPool := NewWorkerPool(WorkerPoolConfig{EriURL: authSrv.URL, SATokenPath: tokenPath})
	require.NoError(t, authPool.PatchCardStepLines(context.Background(), "turn:auth", "chunk:1", "p", "t"))
	assert.Equal(t, "Bearer sa-secret-token", gotAuth)
	assert.Equal(t, int32(1), authCalls.Load())
	assert.NoError(t, authPool.PatchCardStepLines(context.Background(), "", "chunk:1", "p", "t"))
	assert.Equal(t, int32(1), authCalls.Load())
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
	assert.Nil(t, nilU.Snapshot())
	assert.False(t, nilU.Detach())
	assert.Nil(t, nilU.StopWithoutFinalize())
	nilU.FlushAndStop(ChecklistOutcomeCompleted)

	client := newFakeCardClient()
	client.patchErr = errors.New("patch fail")
	u := NewChecklistUpdater("chan-edge", nil, WithChecklistCardClient(client))
	_, err = u.Apply(ChecklistInput{Title: "Edge", Steps: []string{"A", "B"}, Start: 1, Done: []int{1}})
	require.NoError(t, err)
	reply, err = u.Apply(ChecklistInput{
		Add:   []string{"C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M"},
		Start: 1,
		Done:  []int{99},
	})
	require.NoError(t, err)
	assert.Contains(t, reply, "ignored")

	// Failed patches are attempted without breaking the updater; repeated lines queue no extra notification.
	// Hold the patch loop inside PatchCardStep so an un-deduplicated repeat would stay buffered in patchNotify.
	client.mu.Lock()
	client.patchEnter = make(chan struct{}, 1)
	client.patchRelease = make(chan struct{})
	client.mu.Unlock()

	u.SetStatusLine("prose")
	<-client.patchEnter
	u.SetStatusLine("prose")
	assert.Empty(t, u.patchNotify)
	client.patchRelease <- struct{}{}

	require.Eventually(t, func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return len(client.patches) >= 1
	}, time.Second, 5*time.Millisecond)
	client.mu.Lock()
	patchesAfterProse := len(client.patches)
	client.mu.Unlock()

	u.SetFallbackStatusLine("tool")
	<-client.patchEnter
	u.SetFallbackStatusLine("tool")
	assert.Empty(t, u.patchNotify)
	client.patchRelease <- struct{}{}

	require.Eventually(t, func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return len(client.patches) > patchesAfterProse
	}, time.Second, 5*time.Millisecond)
	client.mu.Lock()
	patchesAfterTool := len(client.patches)
	client.patchEnter = nil
	client.patchRelease = nil
	client.mu.Unlock()

	snap := u.StopWithoutFinalize()
	require.NotNil(t, snap)
	client.mu.Lock()
	// StopWithoutFinalize sends one explicit clearing patch when live lines were active.
	assert.Equal(t, patchesAfterTool+1, len(client.patches))
	lastClear := client.patches[len(client.patches)-1]
	client.mu.Unlock()
	require.NotNil(t, lastClear.req.ProseLine)
	require.NotNil(t, lastClear.req.ToolLine)
	assert.Empty(t, *lastClear.req.ProseLine)
	assert.Empty(t, *lastClear.req.ToolLine)
	reply, err = u.Apply(ChecklistInput{Done: []int{2}})
	require.NoError(t, err)
	assert.Contains(t, reply, "already finalized")

	// Long title is capped at MaxChecklistTitleRunes; blank steps/add are rejected.
	u2 := NewChecklistUpdater("chan-edge-2", nil, WithChecklistCardClient(client))
	_, err = u2.Apply(ChecklistInput{Title: "A very long title that exceeds eighty runes so capChecklistRunes truncates it cleanly here", Steps: []string{"One", "Two"}})
	require.NoError(t, err)
	lastUpsert, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Len(t, []rune(lastUpsert.Header), len([]rune("## "))+MaxChecklistTitleRunes)

	rSteps, err := u2.Apply(ChecklistInput{Steps: []string{"   "}})
	require.NoError(t, err)
	assert.Equal(t, "rejected: steps cannot be all empty", rSteps)
	rAdd, err := u2.Apply(ChecklistInput{Add: []string{"   "}})
	require.NoError(t, err)
	assert.Equal(t, "rejected: add items cannot be all empty", rAdd)
	assert.True(t, u2.Detach())
	assert.Nil(t, u2.StopWithoutFinalize())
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
	assert.Equal(t, "## Prep", last.Header)
	assert.Equal(t, "aerial", last.Agent)
	assert.Equal(t, progresscard.ColorError, last.AccentColor)
	require.Len(t, last.Steps, 2)
	assert.Equal(t, cardwire.CardStageFailed, last.Steps[0].Stage)
	assert.NotNil(t, last.Steps[0].CompletedAt)
	assert.Equal(t, cardwire.CardStagePending, last.Steps[1].Stage)
	assert.Nil(t, last.Steps[1].CompletedAt)
}

func TestChecklistUpdater_FlushAndStop_InProgressTransition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		outcome       ChecklistOutcome
		wantColor     int
		wantWireStage string
		wantSyncStage progresscard.Stage
		wantCompleted bool
	}{
		{
			name:          "completed outcome demotes in-progress to pending",
			outcome:       ChecklistOutcomeCompleted,
			wantColor:     progresscard.ColorWarning,
			wantWireStage: cardwire.CardStagePending,
			wantSyncStage: progresscard.StagePending,
			wantCompleted: false,
		},
		{
			name:          "error outcome transitions in-progress to failed",
			outcome:       ChecklistOutcomeError,
			wantColor:     progresscard.ColorError,
			wantWireStage: cardwire.CardStageFailed,
			wantSyncStage: progresscard.StageFailed,
			wantCompleted: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := newFakeCardClient()
			var syncMu sync.Mutex
			var lastSync ChecklistSyncSnapshot
			u := NewChecklistUpdater("chan-finalize-transition", nil,
				WithChecklistCardClient(client),
				WithChecklistCardKey("turn:t-finalize"),
				WithChecklistOnSync(func(s ChecklistSyncSnapshot) {
					syncMu.Lock()
					lastSync = s
					syncMu.Unlock()
				}),
			)

			_, err := u.Apply(ChecklistInput{
				Title: "Mixed steps",
				Steps: []string{"Done step", "Active step", "Pending step"},
				Done:  []int{1},
				Start: 2,
			})
			require.NoError(t, err)

			u.FlushAndStop(tc.outcome)

			finalReq, ok := client.lastUpsert()
			require.True(t, ok)
			assert.Equal(t, tc.wantColor, finalReq.AccentColor)
			require.Len(t, finalReq.Steps, 3)
			assert.Equal(t, cardwire.CardStageDone, finalReq.Steps[0].Stage)
			assert.NotNil(t, finalReq.Steps[0].CompletedAt)
			assert.Equal(t, tc.wantWireStage, finalReq.Steps[1].Stage)
			if tc.wantCompleted {
				assert.NotNil(t, finalReq.Steps[1].CompletedAt)
			} else {
				assert.Nil(t, finalReq.Steps[1].CompletedAt)
			}
			assert.Equal(t, cardwire.CardStagePending, finalReq.Steps[2].Stage)
			assert.Nil(t, finalReq.Steps[2].CompletedAt)

			syncMu.Lock()
			snap := lastSync
			syncMu.Unlock()
			assert.True(t, snap.Finished)
			require.Len(t, snap.Steps, 3)
			assert.Equal(t, progresscard.StageDone, snap.Steps[0].Stage)
			assert.False(t, snap.Steps[0].CompletedAt.IsZero())
			assert.Equal(t, tc.wantSyncStage, snap.Steps[1].Stage)
			assert.Equal(t, tc.wantCompleted, !snap.Steps[1].CompletedAt.IsZero())
			assert.Equal(t, progresscard.StagePending, snap.Steps[2].Stage)
			assert.True(t, snap.Steps[2].CompletedAt.IsZero())
		})
	}
}

func TestChecklistUpdater_StopWithoutFinalize_PreservesInProgress(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	u := NewChecklistUpdater("chan-pause", nil,
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-pause"),
	)
	_, err := u.Apply(ChecklistInput{
		Title: "Paused",
		Steps: []string{"Done step", "Active step", "Pending step"},
		Done:  []int{1},
		Start: 2,
	})
	require.NoError(t, err)

	snap := u.StopWithoutFinalize()
	require.NotNil(t, snap)
	require.Len(t, snap.Items, 3)
	assert.Equal(t, ChecklistStatusCompleted, snap.Items[0].Status)
	assert.Equal(t, ChecklistStatusInProgress, snap.Items[1].Status)
	assert.Equal(t, ChecklistStatusPending, snap.Items[2].Status)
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
	assert.Equal(t, "## Partial", last.Header)

	// Setting lines on an all-completed checklist does not send any patch.
	uDone := NewChecklistUpdater("chan-done", nil, WithChecklistCardClient(client))
	_, err = uDone.Apply(ChecklistInput{Title: "AllDone", Steps: []string{"A", "B"}, Done: []int{1, 2}})
	require.NoError(t, err)
	client.mu.Lock()
	patchesBefore := len(client.patches)
	client.mu.Unlock()
	uDone.SetStatusLine("ignored when all done")
	uDone.SetFallbackStatusLine("ignored when all done")
	uDone.syncActiveStepLines(context.Background())
	client.mu.Lock()
	assert.Equal(t, patchesBefore, len(client.patches))
	client.mu.Unlock()
	uDone.FlushAndStop(ChecklistOutcomeCompleted)

	// Nil pool / dispatch turn checklistSyncOption returns nil; nil-snapshot finalize records zero upserts.
	var nilPool *WorkerPool
	assert.Nil(t, nilPool.checklistSyncOption("th-1", "t-1"))
	var nilTE *turnExecution
	assert.Nil(t, nilTE.checklistSyncOption())
	nilSnapClient := newFakeCardClient()
	dispTE := &turnExecution{pool: NewWorkerPool(WorkerPoolConfig{RestateIngressURL: "http://restate", CardClient: nilSnapClient}), dispatch: &db.Dispatch{ID: "d-1"}}
	assert.Nil(t, dispTE.checklistSyncOption())
	dispTE.pool.FinalizeChecklistError("th-1", "t-1", nil)
	assert.Empty(t, nilSnapClient.upserts)

	// Failed final flush attempts one terminal upsert and does not fire onSync as a successful sync.
	errClient := newFakeCardClient()
	var syncCount atomic.Int32
	uErrFin := NewChecklistUpdater("chan-err-fin", nil,
		WithChecklistCardClient(errClient),
		WithChecklistOnSync(func(ChecklistSyncSnapshot) { syncCount.Add(1) }),
	)
	_, err = uErrFin.Apply(ChecklistInput{Title: "ErrFin", Steps: []string{"A", "B"}})
	require.NoError(t, err)
	assert.Equal(t, int32(1), syncCount.Load())
	errClient.upsertErr = errors.New("503")
	uErrFin.FlushAndStop(ChecklistOutcomeError)
	assert.Len(t, errClient.upserts, 2)
	assert.Equal(t, "## ErrFin", errClient.upserts[1].req.Header)
	assert.Equal(t, int32(1), syncCount.Load())

	// When initial UpsertCard returns empty MessageID, a subsequent PatchCardStep discovering MessageID fires onSync.
	lateClient := &fakeCardClient{messageID: ""}
	var syncedMsg atomic.Pointer[string]
	uLate := NewChecklistUpdater("chan-late", nil,
		WithChecklistCardClient(lateClient),
		WithChecklistCardKey("turn:t-late"),
		WithChecklistOnSync(func(s ChecklistSyncSnapshot) {
			if s.MessageID != "" {
				m := s.MessageID
				syncedMsg.Store(&m)
			}
		}),
	)
	_, err = uLate.Apply(ChecklistInput{Title: "LateMsg", Steps: []string{"A", "B"}, Start: 1})
	require.NoError(t, err)
	lateClient.mu.Lock()
	lateClient.messageID = "msg-discovered-1"
	lateClient.mu.Unlock()
	uLate.SetStatusLine("discovering message id")
	require.Eventually(t, func() bool {
		p := syncedMsg.Load()
		return p != nil && *p == "msg-discovered-1"
	}, time.Second, 5*time.Millisecond)
	uLate.FlushAndStop(ChecklistOutcomeCompleted)

	// Verify onSync reports pending step stage for unstarted steps.
	var lastSync ChecklistSyncSnapshot
	uSync := NewChecklistUpdater("chan-sync-stage", nil,
		WithChecklistCardClient(newFakeCardClient()),
		WithChecklistCardKey("turn:t-sync-stage"),
		WithChecklistOnSync(func(s ChecklistSyncSnapshot) { lastSync = s }),
	)
	_, err = uSync.Apply(ChecklistInput{Title: "Stages", Steps: []string{"Active", "Waiting"}, Start: 1})
	require.NoError(t, err)
	require.Len(t, lastSync.Steps, 2)
	assert.Equal(t, progresscard.StageInProgress, lastSync.Steps[0].Stage)
	assert.Equal(t, progresscard.StagePending, lastSync.Steps[1].Stage)
	uSync.FlushAndStop(ChecklistOutcomeCompleted)

	// Restoring a snapshot with CardKey activates immediately and preserves CardKey.
	var snapActivated atomic.Bool
	uSnap := NewChecklistUpdater("chan-snap", func() { snapActivated.Store(true) },
		WithChecklistCardClient(newFakeCardClient()),
		WithChecklistSnapshot(&ChecklistSnapshot{
			CardKey: "turn:restored-1",
			Items:   []ChecklistItem{{Subject: "Resume", Status: ChecklistStatusInProgress}},
		}),
	)
	assert.True(t, snapActivated.Load())
	assert.Equal(t, "turn:restored-1", checklistCardKey(uSnap))
	uSnap.FlushAndStop(ChecklistOutcomeCompleted)

	// Adding items before any checklist exists requires a title.
	uNoTitle := NewChecklistUpdater("chan-notitle", nil, WithChecklistCardClient(newFakeCardClient()))
	noTitleReply, err := uNoTitle.Apply(ChecklistInput{Add: []string{"Orphan"}})
	require.NoError(t, err)
	assert.Equal(t, "rejected: title is required when starting a checklist", noTitleReply)

	// Stalled card client does not block SetStatusLine, and FlushAndStop cancels the in-flight patch.
	stalled := make(chan struct{}, 1)
	stallClient := &stallingCardClient{entered: stalled}
	uStall := NewChecklistUpdater("chan-stall", nil, WithChecklistCardClient(stallClient), WithChecklistCardKey("turn:t-stall"))
	_, err = uStall.Apply(ChecklistInput{Title: "Stall", Steps: []string{"A", "B"}, Start: 1})
	require.NoError(t, err)
	uStall.SetStatusLine("non-blocking line")
	select {
	case <-stalled:
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for stalled patch to start")
	}
	uStall.FlushAndStop(ChecklistOutcomeCompleted)
	assert.True(t, stallClient.cancelled.Load())
}

type stallingCardClient struct {
	entered   chan struct{}
	cancelled atomic.Bool
}

func (*stallingCardClient) UpsertCard(_ context.Context, cardKey string, _ cardwire.UpsertCardRequest) (CardAPIResponse, error) {
	return CardAPIResponse{Status: "ok", CardKey: cardKey}, nil
}

func (s *stallingCardClient) PatchCardStep(ctx context.Context, cardKey, _ string, _ cardwire.PatchCardStepRequest) (CardAPIResponse, error) {
	select {
	case s.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	s.cancelled.Store(true)
	return CardAPIResponse{}, ctx.Err()
}

func checklistCardKey(u *ChecklistUpdater) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cardKey
}
