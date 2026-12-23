//go:build restateintegration

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
	"github.com/azylman/aerial/services/eri/pkg/restatetest"
)

func TestHindsightWorkers_AlwaysReplay(t *testing.T) {
	db := newTestDB(t)
	at := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ('hm-1', 10, 'aerial', 'th-hs-1', 'ch-eng', 'status?', 'all green', 'COMPLETED', true, $1, $1)`, at)

	var (
		mu       sync.Mutex
		paths    []string
		idemKeys []string
		rateOnce atomic.Bool
	)
	rateOnce.Store(true)

	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		idemKeys = append(idemKeys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		if rateOnce.CompareAndSwap(true, false) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	}))
	defer hindsightSrv.Close()

	worker := NewWorker(WorkerConfig{
		Store:      store.NewSQLStore(db),
		Stack:      "aerial",
		HTTPClient: hindsightSrv.Client(),
		Hindsight: config.HindsightConfig{
			Enabled:               true,
			URL:                   hindsightSrv.URL,
			BankID:                "aerial-personal",
			EngineeringBankID:     "aerial-eng",
			EngineeringChannelIDs: []string{"ch-eng"},
		},
	})

	retainSvc := NewHindsightRetainService(worker)
	threadObj := NewHindsightThread(worker)
	ingestObj := NewHindsightIngest(worker)

	h := restatetest.StartWithOptions(t, restatetest.Options{
		Env: []string{"RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m"},
	},
		restate.Reflect(retainSvc, restate.WithInactivityTimeout(10*time.Minute), restate.WithAbortTimeout(10*time.Minute)),
		restate.Reflect(threadObj, restate.WithInactivityTimeout(10*time.Minute), restate.WithAbortTimeout(10*time.Minute)),
		restate.Reflect(ingestObj, restate.WithInactivityTimeout(1*time.Hour), restate.WithAbortTimeout(1*time.Hour)),
	)

	status := h.Call("HindsightThread", "aerial/th-hs-1", "Extract", ExtractJobRequest{
		ThreadID: "th-hs-1",
		Agent:    "aerial",
	}, nil)
	require.Equal(t, http.StatusOK, status)

	h.Eventually("hindsight retain retries after 429 and succeeds under always-replay", 15*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(paths) == 2
	})

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{
		"/v1/default/banks/aerial-eng/memories",
		"/v1/default/banks/aerial-eng/memories",
	}, paths)
	assert.Equal(t, []string{
		"discord:aerial:th-hs-1:10-10",
		"discord:aerial:th-hs-1:10-10",
	}, idemKeys)
}
