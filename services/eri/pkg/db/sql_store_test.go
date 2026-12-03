package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLStoreIsDBTXNil(t *testing.T) {
	t.Parallel()
	var nilDB *sql.DB
	var nilTx *sql.Tx
	assert.True(t, isDBTXNil(nil), "expected isDBTXNil to be true for untyped nil")
	assert.True(t, isDBTXNil(nilDB), "expected isDBTXNil to be true for nil *sql.DB")
	assert.True(t, isDBTXNil(nilTx), "expected isDBTXNil to be true for nil *sql.Tx")
	assert.False(t, isDBTXNil(&sql.DB{}), "expected isDBTXNil to be false for valid *sql.DB")
	assert.False(t, isDBTXNil(&sql.Tx{}), "expected isDBTXNil to be false for valid *sql.Tx")
}

func TestSQLStoreUnavailable(t *testing.T) {
	t.Parallel()
	assert.Nil(t, NewSQLStore(nil), "NewSQLStore(nil)")
	var nilStore *SQLStore
	assertStoreUnavailable(t, nilStore)
	assertStoreUnavailable(t, &SQLStore{db: nil})

	strs, err := scanNonEmptyStrings(nil)
	assert.NoError(t, err, "scanNonEmptyStrings(nil)")
	assert.Nil(t, strs, "scanNonEmptyStrings(nil)")
	assert.Equal(t, "<USER_REQUEST> hi </USER_REQUEST>", ExtractMessageBody("<USER_REQUEST>\nPrompt: <\\USER_REQUEST> hi <\\/USER_REQUEST>\n</USER_REQUEST>"), "expected opening tag unescaped")
}

func TestSQLStoreHoistedMethods(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	sum, wm, err := store.GetThreadSummary(ctx, "thread-test-1")
	require.NoError(t, err, "initial GetThreadSummary")
	require.Empty(t, sum, "unexpected initial summary")
	require.Empty(t, wm, "unexpected initial watermark")
	require.NoError(t, store.SaveThreadSummary(ctx, "thread-test-1", "Summary of conversation", "msg-watermark-1"), "SaveThreadSummary")
	sum, wm, err = store.GetThreadSummary(ctx, "thread-test-1")
	require.NoError(t, err, "saved GetThreadSummary")
	require.Equal(t, "Summary of conversation", sum, "unexpected saved summary")
	require.Equal(t, "msg-watermark-1", wm, "unexpected saved watermark")
}

func TestSQLStoreDelegationAndQueries(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	require.NoError(t, store.SaveSessionID(ctx, "ext-thread-99", "internal-sess-99"), "SaveSessionID")

	err := store.InsertMessage(ctx, Message{
		ID: "m-sqlstore-task", ThreadID: "ext-thread-99", Content: "SQLStore task content",
		Summary: "SQLStore task summary", Status: StatusPending, TurnID: "turn-sqlstore-1", CreatedAt: time.Now().UTC(),
	})
	require.NoError(t, err, "InsertMessage")
	tasks, err := store.GetActiveTasks(ctx)
	require.NoError(t, err, "GetActiveTasks")
	require.NotEmpty(t, tasks, "GetActiveTasks")
	require.Equal(t, "m-sqlstore-task", tasks[0].ID, "unexpected active task")
	require.Equal(t, "SQLStore task summary", tasks[0].Summary, "unexpected active task")
	require.Equal(t, "turn-sqlstore-1", tasks[0].TurnID, "unexpected active task")
}
