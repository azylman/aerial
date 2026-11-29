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
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

func TestChecklistUpdater_HandoffAndDetach_Inactive(t *testing.T) {
	t.Parallel()

	spy := newChecklistTransportSpy()
	inactive := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
	defer inactive.FlushAndStop(ChecklistOutcomeCompleted)
	if inactive.HandoffSnapshot(context.Background()) != nil {
		t.Fatal("inactive HandoffSnapshot() != nil")
	}
	if inactive.Detach() {
		t.Fatal("inactive Detach() = true, want false")
	}
	if inactive.AbortHandoff() {
		t.Fatal("inactive AbortHandoff() = true, want false")
	}
}

func TestChecklistUpdater_HandoffAndDetach_SyncFlushAndNoOps(t *testing.T) {
	t.Parallel()

	startedAt := time.Unix(1700000100, 0).UTC()
	var sendCalls atomic.Int32
	var editCalls atomic.Int32
	// Seed via WithChecklistSnapshot with empty MessageID so runLoop starts without marking dirty
	// or triggering a send; only HandoffSnapshot can perform the initial send.
	u := NewChecklistUpdater(nil, "chan-handoff", nil,
		WithChecklistCoalesceDelay(time.Hour),
		WithChecklistNowFunc(func() time.Time { return startedAt }),
		WithChecklistSnapshot(&ChecklistSnapshot{
			Title: "Prep build",
			Items: []ChecklistItem{
				{Subject: "Inspect code", Status: ChecklistStatusInProgress},
				{Subject: "Write plan", Status: ChecklistStatusPending},
			},
			StartedAt: startedAt,
		}),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			sendCalls.Add(1)
			return "msg-handoff-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, _ []discordgo.MessageComponent) error {
			editCalls.Add(1)
			return nil
		}),
	)

	snap := u.HandoffSnapshot(context.Background())
	if snap == nil {
		t.Fatal("expected non-nil HandoffSnapshot")
	}
	if got := sendCalls.Load(); got != 1 {
		t.Fatalf("sendCalls = %d, want exactly 1 from HandoffSnapshot", got)
	}
	if snap.ChannelID != "chan-handoff" || snap.MessageID != "msg-handoff-1" {
		t.Errorf("ChannelID/MessageID = (%q, %q), want (chan-handoff, msg-handoff-1)", snap.ChannelID, snap.MessageID)
	}
	if snap.Title != "Prep build" || len(snap.Items) != 2 || !snap.StartedAt.Equal(startedAt) {
		t.Errorf("unexpected snapshot: %+v", snap)
	}

	sendsBefore := sendCalls.Load()
	editsBefore := editCalls.Load()

	// Detach is idempotent and leaves the Discord message untouched.
	if !u.Detach() {
		t.Fatal("first Detach() = false, want true")
	}
	if u.Detach() {
		t.Fatal("second Detach() = true, want false")
	}
	if u.HandoffSnapshot(context.Background()) != nil {
		t.Fatal("HandoffSnapshot() after Detach() != nil")
	}
	if u.AbortHandoff() {
		t.Fatal("AbortHandoff() after Detach() = true, want false")
	}

	// Subsequent lifecycle and mutation calls must be strict no-ops.
	if reply, err := u.Apply(ChecklistInput{Done: []int{1}}); err != nil || reply != "checklist already finalized" {
		t.Errorf("Apply after Detach = (%q, %v), want (checklist already finalized, nil)", reply, err)
	}
	u.SetStatusLine("should be ignored")
	u.SetFallbackStatusLine("should also be ignored")
	if got := u.StopWithoutFinalize(); got != nil {
		t.Errorf("StopWithoutFinalize after Detach = %+v, want nil", got)
	}
	u.FlushAndStop(ChecklistOutcomeCompleted)

	if sendCalls.Load() != sendsBefore {
		t.Errorf("sendCalls changed after Detach: %d -> %d", sendsBefore, sendCalls.Load())
	}
	if editCalls.Load() != editsBefore {
		t.Errorf("editCalls changed after Detach: %d -> %d", editsBefore, editCalls.Load())
	}
}

func TestChecklistUpdater_HandoffSnapshot_SerializesWithInFlightSend(t *testing.T) {
	t.Parallel()

	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	secondSendStarted := make(chan struct{}, 1)
	var sendCalls atomic.Int32
	u := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(0),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			if sendCalls.Add(1) == 1 {
				close(sendEntered)
				<-releaseSend
			} else {
				select {
				case secondSendStarted <- struct{}{}:
				default:
				}
			}
			return "msg-inflight-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, _ []discordgo.MessageComponent) error { return nil }),
	)
	defer u.Detach()

	if _, err := u.Apply(ChecklistInput{Title: "Slow send", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	<-sendEntered

	snapCh := make(chan *ChecklistSnapshot, 1)
	go func() {
		snapCh <- u.HandoffSnapshot(context.Background())
	}()
	select {
	case <-secondSendStarted:
		t.Fatal("HandoffSnapshot started a duplicate send while first send was in flight")
	case unexpected := <-snapCh:
		t.Fatalf("HandoffSnapshot returned before in-flight send completed: %+v", unexpected)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseSend)

	snap := <-snapCh
	if snap == nil || snap.MessageID != "msg-inflight-1" {
		t.Fatalf("HandoffSnapshot = %+v, want MessageID msg-inflight-1", snap)
	}
	if got := sendCalls.Load(); got != 1 {
		t.Errorf("sendCalls = %d, want 1 (serialized with in-flight send)", got)
	}
}

func TestChecklistUpdater_HandoffSnapshot_CancelledContextDoesNotPause(t *testing.T) {
	t.Parallel()

	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	var editCalls atomic.Int32
	var lastEditedTitle string
	var mu sync.Mutex
	u := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(0),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			close(sendEntered)
			<-releaseSend
			return "msg-timeout-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, comps []discordgo.MessageComponent) error {
			editCalls.Add(1)
			mu.Lock()
			lastEditedTitle = extractChecklistCard(t, comps).title
			mu.Unlock()
			return nil
		}),
	)

	if _, err := u.Apply(ChecklistInput{Title: "Timed out handoff", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	<-sendEntered

	ctx, cancel := context.WithCancel(context.Background())
	snapCh := make(chan *ChecklistSnapshot, 1)
	go func() {
		snapCh <- u.HandoffSnapshot(ctx)
	}()
	select {
	case unexpected := <-snapCh:
		t.Fatalf("HandoffSnapshot returned before ctx cancel while send was in flight: %+v", unexpected)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()

	if snap := <-snapCh; snap != nil {
		t.Fatalf("expected nil HandoffSnapshot after ctx cancel, got %+v", snap)
	}
	close(releaseSend)

	// Because the claim timed out/cancelled, the updater must NOT be paused and must still finalize.
	if _, err := u.Apply(ChecklistInput{Done: []int{1, 2}}); err != nil {
		t.Fatalf("Apply after cancelled handoff error: %v", err)
	}
	u.FlushAndStop(ChecklistOutcomeCompleted)
	if editCalls.Load() == 0 {
		t.Fatal("expected subsequent edits/finalization after cancelled HandoffSnapshot")
	}
	mu.Lock()
	defer mu.Unlock()
	if lastEditedTitle != "✅ Timed out handoff" {
		t.Errorf("finalized title = %q, want ✅ Timed out handoff", lastEditedTitle)
	}
}

func TestChecklistUpdater_HandoffSnapshot_CancelledDuringFlushDoesNotPause(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	var editCalls atomic.Int32
	var lastEditedTitle string
	var mu sync.Mutex
	u := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(time.Hour),
		WithChecklistSnapshot(&ChecklistSnapshot{
			Title: "Timed out during flush",
			Items: []ChecklistItem{
				{Subject: "Step 1", Status: ChecklistStatusInProgress},
				{Subject: "Step 2", Status: ChecklistStatusPending},
			},
		}),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			cancel()
			return "msg-timeout-2", nil
		}),
		WithChecklistEditFunc(func(_, _ string, comps []discordgo.MessageComponent) error {
			editCalls.Add(1)
			mu.Lock()
			lastEditedTitle = extractChecklistCard(t, comps).title
			mu.Unlock()
			return nil
		}),
	)

	if snap := u.HandoffSnapshot(ctx); snap != nil {
		t.Fatalf("expected nil HandoffSnapshot when ctx cancelled during flush, got %+v", snap)
	}

	if _, err := u.Apply(ChecklistInput{Done: []int{1, 2}}); err != nil {
		t.Fatalf("Apply after cancelled handoff error: %v", err)
	}
	u.FlushAndStop(ChecklistOutcomeCompleted)
	if editCalls.Load() == 0 {
		t.Fatal("expected subsequent edits/finalization after post-flush cancelled HandoffSnapshot")
	}
	mu.Lock()
	defer mu.Unlock()
	if lastEditedTitle != "✅ Timed out during flush" {
		t.Errorf("finalized title = %q, want ✅ Timed out during flush", lastEditedTitle)
	}
}

func TestChecklistUpdater_HandoffPauseAbortAndUnknownFinalize(t *testing.T) {
	t.Parallel()

	t.Run("pauses writes until AbortHandoff resumes and flushes", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
		if _, err := u.Apply(ChecklistInput{Title: "Pause test", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		waitForSpyEvent(t, spy.notifyCh)

		if snap := u.HandoffSnapshot(context.Background()); snap == nil || snap.MessageID == "" {
			t.Fatalf("expected active handoff snapshot, got %+v", snap)
		}
		sendsBefore, editsBefore := spy.counts()

		// While paused, updates accumulate in memory without hitting Discord even on forced flush.
		u.SetStatusLine("Running enqueue")
		if _, err := u.Apply(ChecklistInput{Done: []int{1}}); err != nil {
			t.Fatalf("Apply while paused error: %v", err)
		}
		u.flushOnce(true)
		sendsMid, editsMid := spy.counts()
		if sendsMid != sendsBefore || editsMid != editsBefore {
			t.Fatalf("writes occurred while handoffPaused: sends %d->%d, edits %d->%d", sendsBefore, sendsMid, editsBefore, editsMid)
		}

		// Aborting resumes writes and flushes accumulated state, allowing finalization.
		if !u.AbortHandoff() {
			t.Fatal("AbortHandoff() = false, want true")
		}
		waitForSpyEvent(t, spy.notifyCh)
		u.FlushAndStop(ChecklistOutcomeCompleted)
		if got := extractChecklistCard(t, spy.lastComponents()).title; got != "🏁 Pause test" {
			t.Errorf("finalized title after AbortHandoff = %q, want 🏁 Pause test", got)
		}
	})

	t.Run("FlushAndStop while handoffPaused leaves Discord card untouched", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
		if _, err := u.Apply(ChecklistInput{Title: "Unknown acceptance", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		waitForSpyEvent(t, spy.notifyCh)

		if snap := u.HandoffSnapshot(context.Background()); snap == nil || snap.MessageID == "" {
			t.Fatalf("expected active handoff snapshot, got %+v", snap)
		}
		sendsBefore, editsBefore := spy.counts()

		u.FlushAndStop(ChecklistOutcomeCompleted)
		sendsAfter, editsAfter := spy.counts()
		if sendsAfter != sendsBefore || editsAfter != editsBefore {
			t.Errorf("FlushAndStop while handoffPaused mutated Discord: sends %d->%d, edits %d->%d", sendsBefore, sendsAfter, editsBefore, editsAfter)
		}
	})
}

func TestChecklistHandlerAdapter_Handoff(t *testing.T) {
	t.Parallel()

	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-adapter", nil, spy.options(0)...)
	adapter := checklistHandlerAdapter{updater: u}

	if _, ok := adapter.HandoffChecklist(context.Background()); ok {
		t.Fatal("inactive adapter.HandoffChecklist() = true, want false")
	}
	if _, err := adapter.HandleChecklist(ChecklistInput{Title: "Adapter", Steps: []string{"One", "Two"}, Start: 1}); err != nil {
		t.Fatalf("HandleChecklist error: %v", err)
	}
	waitForSpyEvent(t, spy.notifyCh)

	snap, ok := adapter.HandoffChecklist(context.Background())
	if !ok || snap.ChannelID != "chan-adapter" || snap.MessageID == "" || len(snap.Items) != 2 {
		t.Fatalf("adapter.HandoffChecklist() = (%+v, %v), want active snapshot", snap, ok)
	}
	if !adapter.AbortChecklistHandoff() {
		t.Fatal("adapter.AbortChecklistHandoff() = false, want true")
	}
	if _, ok := adapter.HandoffChecklist(context.Background()); !ok {
		t.Fatal("re-claimed adapter.HandoffChecklist() = false, want true")
	}
	if !adapter.DetachChecklist() {
		t.Fatal("adapter.DetachChecklist() = false, want true")
	}
	if adapter.DetachChecklist() {
		t.Fatal("second adapter.DetachChecklist() = true, want false")
	}
}

func TestChecklistUpdater_OnSync(t *testing.T) {
	t.Parallel()

	t.Run("fires on send, edit, and FlushAndStop finalization", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		var mu sync.Mutex
		var synced []ChecklistSyncSnapshot
		opts := append(spy.options(0), WithChecklistOnSync(func(snap ChecklistSyncSnapshot) {
			mu.Lock()
			synced = append(synced, snap)
			mu.Unlock()
		}))
		u := NewChecklistUpdater(nil, "chan-sync", nil, opts...)

		_, err := u.Apply(ChecklistInput{Title: "Sync test", Steps: []string{"Step 1", "Step 2"}, Start: 1})
		require.NoError(t, err)
		waitForSpyEvent(t, spy.notifyCh)

		_, err = u.Apply(ChecklistInput{Done: []int{1}, Start: 2})
		require.NoError(t, err)
		waitForSpyEvent(t, spy.notifyCh)

		u.FlushAndStop(ChecklistOutcomeCompleted)

		mu.Lock()
		defer mu.Unlock()
		require.GreaterOrEqual(t, len(synced), 2)
		assert.False(t, synced[0].Finished)
		assert.NotEmpty(t, synced[0].MessageID)
		assert.Equal(t, []string{"Step 1", "Step 2"}, synced[0].Items)
		last := synced[len(synced)-1]
		assert.True(t, last.Finished)
		assert.Equal(t, synced[0].MessageID, last.MessageID)
	})

	t.Run("does not fire on FlushAndStop after Detach", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		var mu sync.Mutex
		var synced []ChecklistSyncSnapshot
		opts := append(spy.options(0), WithChecklistOnSync(func(snap ChecklistSyncSnapshot) {
			mu.Lock()
			synced = append(synced, snap)
			mu.Unlock()
		}))
		u := NewChecklistUpdater(nil, "chan-detach", nil, opts...)

		_, err := u.Apply(ChecklistInput{Title: "Detach test", Steps: []string{"Step 1", "Step 2"}, Start: 1})
		require.NoError(t, err)
		waitForSpyEvent(t, spy.notifyCh)

		require.True(t, u.Detach())
		mu.Lock()
		countBeforeStop := len(synced)
		mu.Unlock()

		u.FlushAndStop(ChecklistOutcomeCompleted)
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, countBeforeStop, len(synced))
	})

	t.Run("fires Finished=true on FlushAndStop even when final edit fails or updater is disabled", func(t *testing.T) {
		t.Parallel()
		var editErr error
		var mu sync.Mutex
		var synced []ChecklistSyncSnapshot
		u := NewChecklistUpdater(nil, "chan-err-fin", nil,
			WithChecklistCoalesceDelay(0),
			WithChecklistSnapshot(&ChecklistSnapshot{
				ChannelID: "chan-err-fin",
				Title:     "Err finalize",
				Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
				MessageID: "msg-err-1",
			}),
			WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
				return "msg-err-1", nil
			}),
			WithChecklistEditFunc(func(_, _ string, _ []discordgo.MessageComponent) error {
				return editErr
			}),
			WithChecklistOnSync(func(snap ChecklistSyncSnapshot) {
				mu.Lock()
				synced = append(synced, snap)
				mu.Unlock()
			}),
		)

		editErr = errors.New("discord 500")
		u.FlushAndStop(ChecklistOutcomeError)

		mu.Lock()
		require.Len(t, synced, 1)
		assert.True(t, synced[0].Finished)
		assert.Equal(t, "msg-err-1", synced[0].MessageID)
		mu.Unlock()

		// Disabled updater with existing messageID also fires Finished=true on FlushAndStop.
		var disMu sync.Mutex
		var disSynced []ChecklistSyncSnapshot
		uDis := NewChecklistUpdater(nil, "chan-dis-fin", nil,
			WithChecklistCoalesceDelay(0),
			WithChecklistSnapshot(&ChecklistSnapshot{
				ChannelID: "chan-dis-fin",
				Title:     "Disabled finalize",
				Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
				MessageID: "msg-dis-1",
			}),
			WithChecklistOnSync(func(snap ChecklistSyncSnapshot) {
				disMu.Lock()
				disSynced = append(disSynced, snap)
				disMu.Unlock()
			}),
		)
		uDis.mu.Lock()
		uDis.disabled = true
		uDis.mu.Unlock()
		uDis.FlushAndStop(ChecklistOutcomeError)

		disMu.Lock()
		require.Len(t, disSynced, 1)
		assert.True(t, disSynced[0].Finished)
		assert.Equal(t, "msg-dis-1", disSynced[0].MessageID)
		disMu.Unlock()
	})
}

func TestTurnExecution_ChecklistSyncToRestate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		useIngressURL bool
		dispatch      *db.Dispatch
		wantCalled    bool
	}{
		{
			name:          "thread turn with ingress URL posts RecordChecklist",
			useIngressURL: true,
			wantCalled:    true,
		},
		{
			name:          "empty ingress URL skips RecordChecklist",
			useIngressURL: false,
			wantCalled:    false,
		},
		{
			name:          "dispatch turn skips RecordChecklist",
			useIngressURL: true,
			dispatch:      &db.Dispatch{ID: "disp-1"},
			wantCalled:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var gotPath string
			var gotReq eriwire.ChecklistHandoffRecordRequest
			var ingressURL string
			if tc.useIngressURL {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					gotPath = r.URL.Path
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
					mu.Unlock()
					w.WriteHeader(http.StatusOK)
				}))
				defer srv.Close()
				ingressURL = srv.URL
			}

			pool := &WorkerPool{cfg: WorkerPoolConfig{RestateIngressURL: ingressURL, AgentName: "aerial"}}
			te := &turnExecution{
				pool:     pool,
				threadID: "th-sync-1",
				turnID:   "turn-sync-1",
				dispatch: tc.dispatch,
			}
			opt := te.checklistSyncOption()
			if !tc.wantCalled {
				assert.Nil(t, opt)
				return
			}
			require.NotNil(t, opt)
			u := NewChecklistUpdater(nil, "th-sync-1", nil, opt)
			u.onSync(ChecklistSyncSnapshot{
				ChannelID: "th-sync-1",
				MessageID: "msg-sync-1",
				Items:     []string{"Step 1", "Step 2"},
				Finished:  true,
			})

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, "/ThreadSession/th-sync-1/RecordChecklist/send", gotPath)
			assert.Equal(t, "turn-sync-1", gotReq.TurnID)
			assert.Equal(t, "msg-sync-1", gotReq.MessageID)
			assert.True(t, gotReq.Finished)
		})
	}
}

func TestWorkerPool_FinalizeChecklistError_SyncsFinished(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotPath string
	var gotReq eriwire.ChecklistHandoffRecordRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	sessFin, reqsFin, muFin := newRecordingDiscordSession(t)
	pool := NewWorkerPool(WorkerPoolConfig{
		DiscordSession:    sessFin,
		RestateIngressURL: srv.URL,
		AgentName:         "aerial",
	})
	pool.FinalizeChecklistError("thread-fin-1", "turn-fin-1", &ChecklistSnapshot{
		ChannelID: "thread-fin-1",
		MessageID: "msg-fin-1",
		Items: []ChecklistItem{
			{Subject: "Step 1", Status: ChecklistStatusInProgress},
		},
	})
	assertSingleInterruptedEdit(t, muFin, reqsFin, "thread-fin-1", "msg-fin-1")

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/ThreadSession/thread-fin-1/RecordChecklist/send", gotPath)
	assert.Equal(t, "turn-fin-1", gotReq.TurnID)
	assert.Equal(t, "msg-fin-1", gotReq.MessageID)
	assert.True(t, gotReq.Finished)
}

func TestWorkerPool_ChecklistHandlerByTurnIDAndSyncErrors(t *testing.T) {
	t.Parallel()

	var nilPool *WorkerPool
	assert.Nil(t, nilPool.ChecklistHandlerByTurnID("t1"))

	reg := runner.NewActiveTurnRegistry()
	p := &WorkerPool{cfg: WorkerPoolConfig{ActiveTurns: reg}}
	assert.Nil(t, p.ChecklistHandlerByTurnID("t1"))

	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-reg", nil, spy.options(0)...)
	defer u.FlushAndStop(ChecklistOutcomeCompleted)
	h := checklistHandlerAdapter{updater: u}
	reg.Set(runner.ActiveTurn{DaemonID: "d1", TurnID: "t1"}, trace.SpanContext{})
	reg.SetChecklistHandler("d1", h)
	assert.Equal(t, h, p.ChecklistHandlerByTurnID("t1"))

	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reqCount.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, writeErr := w.Write([]byte("boom"))
		assert.NoError(t, writeErr)
	}))
	defer srv.Close()

	// Empty MessageID no-ops without sending an HTTP request.
	syncChecklistToRestate(srv.URL, "aerial", "th-1", "turn-1", ChecklistSyncSnapshot{})
	assert.Equal(t, int32(0), reqCount.Load())

	// Non-2xx response logs a warning without panicking.
	syncChecklistToRestate(srv.URL, "aerial", "th-1", "turn-1", ChecklistSyncSnapshot{MessageID: "msg-1"})
	assert.Equal(t, int32(1), reqCount.Load())

	// Malformed URL fails request construction and logs a warning without panicking.
	syncChecklistToRestate("://bad-url", "aerial", "th-1", "turn-1", ChecklistSyncSnapshot{MessageID: "msg-1"})
	assert.Equal(t, int32(1), reqCount.Load())
}
