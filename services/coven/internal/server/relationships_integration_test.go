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
