//go:build restateintegration

package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
	"github.com/azylman/aerial/services/eri/pkg/restatetest"
)

func TestCovenRelationships_AlwaysReplay(t *testing.T) {
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	seedConvMsgs(t, db,
		testConvMsg{id: "ar-1", rowID: 10, threadID: "th-alpha", channelID: "ch-1", channelName: "lounge", authorID: "u-1", authorName: "alice", authorGlobalName: "Alice", content: "Bob built the monitoring stack", age: 2 * time.Hour},
		testConvMsg{id: "ar-2", rowID: 11, threadID: "th-beta", channelID: "ch-1", channelName: "lounge", authorID: "u-2", authorName: "bob", authorGlobalName: "Bob", content: "Thanks Alice", age: 1 * time.Hour},
	)

	var (
		mu         sync.Mutex
		calledKeys []string
		rateOnce   atomic.Bool
	)
	rateOnce.Store(true)

	worker := NewWorker(WorkerConfig{
		Store: s,
		Stack: "aerial",
		RelationshipExtraction: config.RelationshipExtractionConfig{
			Enabled:              true,
			IntervalMinutes:      60,
			MaxMessagesPerRun:    50,
			MaxThreadsPerRun:     10,
			InitialLookbackHours: 24,
			IncludeBotMessages:   true,
		},
		LLMClient: func(callCtx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(callCtx)
			mu.Lock()
			calledKeys = append(calledKeys, key)
			mu.Unlock()
			if strings.Contains(key, ":th-beta:") && rateOnce.CompareAndSwap(true, false) {
				return "", fmt.Errorf("rate limited: %w", eriwire.ErrRateLimited)
			}
			return `{"entity_updates":[{"canonical_name":"Bob","kind":"person","summary":"Builder"}]}`, nil
		},
	})

	rel := NewCovenRelationships(worker)
	h := restatetest.StartWithOptions(t, restatetest.Options{
		Env: []string{"RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m"},
	},
		restate.Reflect(rel,
			restate.WithInactivityTimeout(1*time.Hour),
			restate.WithAbortTimeout(1*time.Hour),
		),
	)

	status := h.Call("CovenRelationships", "aerial", "Arm", struct{}{}, nil)
	require.Equal(t, http.StatusOK, status)

	h.Eventually("first run halts before rate-limited thread", 15*time.Second, func() bool {
		wm, _, err := s.GetConversationFactWatermark(ctx, RelationshipsWatermarkThreadID, "aerial")
		return err == nil && wm == 10
	})

	mu.Lock()
	gotKeys := append([]string(nil), calledKeys...)
	mu.Unlock()
	assert.Equal(t, []string{
		"coven:relationships:aerial:th-alpha:10:a0",
		"coven:relationships:aerial:th-beta:11:a0",
	}, gotKeys)
	assert.False(t, rateOnce.Load())
}

func TestCovenRelationshipsBackfill_AlwaysReplay(t *testing.T) {
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	seedConvMsgs(t, db,
		testConvMsg{id: "rb-ar-1", rowID: 10, threadID: "th-alpha", channelID: "ch-1", channelName: "lounge", authorID: "u-1", authorName: "alice", authorGlobalName: "Alice", content: "Bob built the monitoring stack", age: 2 * time.Hour},
		testConvMsg{id: "rb-ar-2", rowID: 11, threadID: "th-beta", channelID: "ch-1", channelName: "lounge", authorID: "u-2", authorName: "bob", authorGlobalName: "Bob", content: "Thanks Alice", age: 1 * time.Hour},
	)

	var (
		mu         sync.Mutex
		calledKeys []string
		rateOnce   atomic.Bool
	)
	rateOnce.Store(true)

	worker := NewWorker(WorkerConfig{
		Store:          s,
		Stack:          "aerial",
		RateLimitDelay: 100 * time.Millisecond,
		RelationshipExtraction: config.RelationshipExtractionConfig{
			Enabled:            false,
			IncludeBotMessages: true,
		},
		LLMClient: func(callCtx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(callCtx)
			mu.Lock()
			calledKeys = append(calledKeys, key)
			mu.Unlock()
			if strings.Contains(key, ":th-beta:") && rateOnce.CompareAndSwap(true, false) {
				return "", fmt.Errorf("rate limited: %w", eriwire.ErrRateLimited)
			}
			return `{"entity_updates":[{"canonical_name":"Bob","kind":"person","summary":"Builder"}]}`, nil
		},
	})

	relBackfill := NewCovenRelationshipsBackfill(worker)
	h := restatetest.StartWithOptions(t, restatetest.Options{
		Env: []string{"RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT=0m"},
	},
		restate.Reflect(relBackfill,
			restate.WithInactivityTimeout(1*time.Hour),
			restate.WithAbortTimeout(1*time.Hour),
		),
	)

	var started RelationshipBackfillState
	status := h.Call("CovenRelationshipsBackfill", "aerial", "Start", StartRelationshipBackfillRequest{
		AfterRowID:          0,
		EndRowID:            11,
		MaxThreadsPerBatch:  5,
		MaxMessagesPerBatch: 10,
		PaceSeconds:         5,
	}, &started)
	require.Equal(t, http.StatusOK, status)
	require.True(t, started.Active)
	require.NotEmpty(t, started.RunID)

	var final RelationshipBackfillState
	h.Eventually("backfill retries after 429 and completes under always-replay", 15*time.Second, func() bool {
		code := h.Call("CovenRelationshipsBackfill", "aerial", "Status", StatusRelationshipBackfillRequest{}, &final)
		return code == http.StatusOK && !final.Active && final.CursorRowID == 11
	})

	assert.Equal(t, 2, final.ThreadsProcessed)
	assert.Equal(t, 2, final.MessagesProcessed)
	assert.Equal(t, 1, final.RLAttempt)
	assert.Equal(t, 1, final.BatchesCompleted)
	assert.Empty(t, final.LastError)

	mu.Lock()
	gotKeys := append([]string(nil), calledKeys...)
	mu.Unlock()
	assert.Equal(t, []string{
		fmt.Sprintf("coven:rel-backfill:aerial:%s:th-alpha:10:a0", started.RunID),
		fmt.Sprintf("coven:rel-backfill:aerial:%s:th-beta:11:a0", started.RunID),
		fmt.Sprintf("coven:rel-backfill:aerial:%s:th-beta:11:a1", started.RunID),
	}, gotKeys)
	assert.False(t, rateOnce.Load())

	wm, lastRunAt, err := s.GetConversationFactWatermark(ctx, RelationshipsWatermarkThreadID, "aerial")
	require.NoError(t, err)
	assert.Equal(t, int64(0), wm)
	assert.Nil(t, lastRunAt)
}
