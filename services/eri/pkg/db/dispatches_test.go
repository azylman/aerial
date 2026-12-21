package db

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type dispatchPersistenceCase struct {
	name                 string
	dispatch             Dispatch
	wantTargetID         string
	wantVanadisChunkID   string
	wantTurnID           string
	wantToolProfile      string
	wantProactiveContext string
}

func runDispatchPersistenceCase(ctx context.Context, t *testing.T, store Store, tc dispatchPersistenceCase) {
	t.Helper()
	_, err := store.InsertDispatch(ctx, tc.dispatch)
	require.NoError(t, err, "InsertDispatch")

	got, err := store.GetDispatch(ctx, tc.dispatch.ID)
	require.NoError(t, err, "GetDispatch")
	require.NotNil(t, got, "GetDispatch returned nil for id %q", tc.dispatch.ID)
	assert.Equal(t, tc.wantTargetID, got.TargetID, "GetDispatch TargetID")
	assert.Equal(t, tc.wantVanadisChunkID, got.VanadisChunkID, "GetDispatch VanadisChunkID")
	assert.Equal(t, tc.wantTurnID, got.TurnID, "GetDispatch TurnID")
	assert.Equal(t, tc.wantToolProfile, got.ToolProfile, "GetDispatch ToolProfile")
	assert.Equal(t, tc.wantProactiveContext, got.ProactiveContext, "GetDispatch ProactiveContext")
}

func TestDispatchPersistence_TargetAndChunkID(t *testing.T) {
	t.Parallel()

	tests := []dispatchPersistenceCase{
		{
			name: "persists target_id, vanadis_chunk_id, and turn_id",
			dispatch: Dispatch{
				ID:             "disp-target-chunk-1",
				Source:         "vanadis",
				SessionID:      "vanadis-build-1-chunk-1",
				TargetID:       "123456789012345678",
				VanadisChunkID: "build-1-chunk-1",
				TurnID:         "turn-dispatch-test-1",
				Prompt:         "Execute build chunk 1",
				Status:         StatusPending,
			},
			wantTargetID:       "123456789012345678",
			wantVanadisChunkID: "build-1-chunk-1",
			wantTurnID:         "turn-dispatch-test-1",
			wantToolProfile:    "",
		},
		{
			name: "persists tool_profile",
			dispatch: Dispatch{
				ID:          "disp-tool-profile-1",
				Source:      "haro",
				SessionID:   "event-x-1",
				TargetID:    "987654321098765432",
				ToolProfile: "readonly_social",
				TurnID:      "turn-dispatch-test-2",
				Prompt:      "Triage inbound event",
				Status:      StatusPending,
			},
			wantTargetID:    "987654321098765432",
			wantTurnID:      "turn-dispatch-test-2",
			wantToolProfile: "readonly_social",
		},
		{
			name: "persists proactive_context",
			dispatch: Dispatch{
				ID:               "disp-proactive-1",
				Source:           "haro",
				SessionID:        "cron-1",
				TargetID:         "987654321098765432",
				Prompt:           "Check cluster health",
				ProactiveContext: "<PROACTIVE_PREFERENCES>\n- [global] Quiet hours\n</PROACTIVE_PREFERENCES>",
				Status:           StatusPending,
			},
			wantTargetID:         "987654321098765432",
			wantProactiveContext: "<PROACTIVE_PREFERENCES>\n- [global] Quiet hours\n</PROACTIVE_PREFERENCES>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewSQLStore(newTestDB(t))
			runDispatchPersistenceCase(context.Background(), t, store, tc)
		})
	}
}

func TestInsertDispatch_IdempotentDuplicate(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	d := Dispatch{
		ID:     "disp-idempotent-1",
		Source: "vanadis",
		Prompt: "chunk execution",
		Status: StatusPending,
	}

	inserted, err := store.InsertDispatch(ctx, d)
	require.NoError(t, err, "first InsertDispatch")
	require.True(t, inserted, "first InsertDispatch returned inserted=false, want true")

	// Re-inserting the same dispatch ID must succeed idempotently (ON CONFLICT DO NOTHING) and report inserted=false
	insertedAgain, err := store.InsertDispatch(ctx, d)
	require.NoError(t, err, "second InsertDispatch with duplicate ID")
	require.False(t, insertedAgain, "second InsertDispatch returned inserted=true, want false")
}
