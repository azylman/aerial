package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/db"
)

func TestHandleDispatch_DuplicateIdempotency(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		seed       *db.Dispatch
		closeDB    bool
		body       string
		wantStatus int
		wantSubstr string
	}{
		{name: "lookup error before active gate", closeDB: true, body: `{"id":"new","source":"heartbeat","prompt":"test","skip_if_active":true}`, wantStatus: 500, wantSubstr: "Failed to check existing dispatch"},
		{name: "pending replay", seed: &db.Dispatch{ID: "existing", SessionID: "session", Status: db.StatusPending, Prompt: "original"}, body: `{"id":"existing","session_id":"session","source":"vanadis","prompt":"replacement","skip_if_active":true}`, wantStatus: 200, wantSubstr: `"status":"already_exists"`},
		{name: "processing replay", seed: &db.Dispatch{ID: "existing", SessionID: "session", Status: db.StatusProcessing, Prompt: "original"}, body: `{"id":"existing","session_id":"session","source":"vanadis","prompt":"replacement","skip_if_active":true}`, wantStatus: 200, wantSubstr: `"status":"already_exists"`},
		{name: "terminal replay with competing active session", seed: &db.Dispatch{ID: "existing", SessionID: "session", Status: db.StatusCompleted, Prompt: "original"}, body: `{"id":"existing","session_id":"session","source":"vanadis","prompt":"replacement","skip_if_active":true}`, wantStatus: 200, wantSubstr: `"status":"already_exists"`},
		{name: "validation before replay", seed: &db.Dispatch{ID: "existing", Status: db.StatusPending}, body: `{"id":"existing","source":"vanadis","prompt":"","skip_if_active":true}`, wantStatus: 400, wantSubstr: "Invalid payload"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			// GetDispatch is the handler's first store call, so a closed
			// handle is the narrowest sabotage for the lookup-error row.
			var store *db.SQLStore
			if tc.closeDB {
				store = newClosedTestStore(t)
			} else {
				store = newTestStore(t)
				seedReplayStore(ctx, t, store, tc.seed)
			}
			w := runHTTP(handleDispatch(store), http.MethodPost, "/dispatch", strings.NewReader(tc.body))
			require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
			require.Contains(t, w.Body.String(), tc.wantSubstr)
			verifyReplaySeed(ctx, t, store, tc.seed)
		})
	}
}

func verifyReplaySeed(ctx context.Context, t *testing.T, store db.Store, seed *db.Dispatch) {
	t.Helper()
	if seed == nil {
		return
	}
	got, err := store.GetDispatch(ctx, seed.ID)
	require.NoError(t, err, "seed changed")
	require.NotNil(t, got, "seed changed")
	require.Equal(t, seed.Status, got.Status, "seed changed")
	require.Equal(t, seed.Prompt, got.Prompt, "seed changed")
}

func seedReplayStore(ctx context.Context, t *testing.T, store db.Store, seed *db.Dispatch) {
	t.Helper()
	if seed != nil {
		_, err := store.InsertDispatch(ctx, *seed)
		require.NoError(t, err)
		if seed.Status == db.StatusCompleted {
			_, err := store.InsertDispatch(ctx, db.Dispatch{ID: "other", SessionID: "session", Status: db.StatusPending})
			require.NoError(t, err)
		}
	}
}
