package queue

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
)

func TestChecklistUpdater_DetachAndSnapshot(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	u := NewChecklistUpdater("chan-handoff", nil,
		WithChecklistCardClient(client),
		WithChecklistCardKey("turn:t-detach"),
	)
	_, err := u.Apply(ChecklistInput{Title: "Handoff", Steps: []string{"Inspect", "Build"}, Start: 1})
	require.NoError(t, err)

	snap := u.Snapshot()
	require.NotNil(t, snap)
	assert.Equal(t, "turn:t-detach", snap.CardKey)
	assert.Equal(t, "msg-card-1", snap.MessageID)

	assert.True(t, u.Detach())
	assert.False(t, u.Detach()) // idempotent
	assert.Nil(t, u.Snapshot())

	upsertsBefore := len(client.upserts)
	u.FlushAndStop(ChecklistOutcomeCompleted)
	assert.Equal(t, upsertsBefore, len(client.upserts))
}

func TestChecklistSyncOption_PostsRecordChecklistWithCardKey(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotPath string
	var gotReq cardwire.ChecklistHandoffRecordRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotPath = r.URL.Path
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
	}))
	defer srv.Close()

	pool := NewWorkerPool(WorkerPoolConfig{RestateIngressURL: srv.URL})
	te := &turnExecution{pool: pool, threadID: "th-sync-1", turnID: "turn-sync-1"}
	opt := te.checklistSyncOption()
	require.NotNil(t, opt)

	u := NewChecklistUpdater("th-sync-1", nil,
		WithChecklistCardClient(newFakeCardClient()),
		WithChecklistCardKey("turn:turn-sync-1"),
		opt,
	)
	_, err := u.Apply(ChecklistInput{Title: "Prep", Steps: []string{"Step 1", "Step 2"}, Start: 1})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/ThreadSession/th-sync-1/RecordChecklist/send", gotPath)
	assert.Equal(t, "turn-sync-1", gotReq.TurnID)
	assert.Equal(t, "turn:turn-sync-1", gotReq.CardKey)
	assert.Equal(t, "Prep", gotReq.Title)
	assert.Equal(t, "msg-card-1", gotReq.MessageID)
}

func TestChecklistHandlerAdapter_DetachAndSnapshotFlush(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	u := NewChecklistUpdater("chan-adapter", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-ad"))
	adapter := checklistHandlerAdapter{updater: u}
	reply, err := adapter.HandleChecklist(ChecklistInput{Title: "Adapter", Steps: []string{"S1", "S2"}, Start: 1})
	require.NoError(t, err)
	assert.Equal(t, "ok", reply)
	assert.True(t, adapter.DetachChecklist())
	assert.False(t, adapter.DetachChecklist())

	// syncChecklistToRestate skips empty identifiers and sends a single request for CardKey-only snapshots.
	var syncCalls atomic.Int32
	syncSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		syncCalls.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
	}))
	defer syncSrv.Close()
	syncChecklistToRestate(syncSrv.URL, "aerial", "th-1", "t-1", ChecklistSyncSnapshot{})
	assert.Equal(t, int32(0), syncCalls.Load())
	syncChecklistToRestate(syncSrv.URL, "aerial", "th-1", "t-1", ChecklistSyncSnapshot{CardKey: "turn:t-1"})
	assert.Equal(t, int32(1), syncCalls.Load())

	// Invalid URL, unreachable host, and non-2xx responses do not panic.
	syncChecklistToRestate("://bad-url", "aerial", "th-1", "t-1", ChecklistSyncSnapshot{CardKey: "turn:t-1"})
	syncChecklistToRestate("http://127.0.0.1:1", "aerial", "th-1", "t-1", ChecklistSyncSnapshot{CardKey: "turn:t-1"})
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	syncChecklistToRestate(errSrv.URL, "aerial", "th-1", "t-1", ChecklistSyncSnapshot{CardKey: "turn:t-1"})

	// flushChecklist with carried snapshot but no live updater finalizes via CardClient.
	pool := NewWorkerPool(WorkerPoolConfig{AgentName: "aerial", CardClient: client})
	te := &turnExecution{
		pool:     pool,
		threadID: "th-snap",
		turnID:   "t-snap",
		checklistSnapshot: &ChecklistSnapshot{
			Title: "Carried",
			Items: []ChecklistItem{{Subject: "A", Status: ChecklistStatusCompleted}, {Subject: "B", Status: ChecklistStatusInProgress}},
		},
	}
	te.flushChecklist(ChecklistOutcomeError)
	last, ok := client.lastUpsert()
	require.True(t, ok)
	assert.Equal(t, "## Carried", last.Header)
}
