package db

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

func mustOK(t *testing.T, err error, desc string) {
	t.Helper()
	require.NoError(t, err, "%s failed", desc)
}

func assertErr(t *testing.T, err error, desc string) {
	t.Helper()
	assert.Error(t, err, "expected error on %s", desc)
}

// pgtestDatabaseDSN returns a DSN on this package's pgtest server naming
// database instead of the private clone.
func pgtestDatabaseDSN(t *testing.T, database string) string {
	t.Helper()
	u, err := url.Parse(pgtest.NewDSN(t))
	require.NoError(t, err, "parse pgtest DSN")
	u.Path = "/" + database
	return u.String()
}

func TestDBInitAndDSN(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  *config.Config
		// pgtestDatabase, when set, points the config at that database on the
		// package's real Postgres server instead of cfg.
		pgtestDatabase string
		errSub         string
	}{
		{name: "nil_config", cfg: nil, errSub: "config cannot be nil"},
		{name: "zero_config_has_no_url", cfg: &config.Config{}, errSub: "database URL cannot be empty"},
		{name: "empty_url", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "  "}), errSub: "database URL cannot be empty"},
		{name: "mysql_scheme", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "mysql://user:pass@localhost/db"}), errSub: "only postgres://"},
		{name: "sqlite_scheme", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "sqlite:///tmp/aerial.db"}), errSub: "only postgres://"},
		{name: "sqlite_memory", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: ":memory:"}), errSub: "only postgres://"},
		{name: "bad_syntax", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "postgres://invalid user@localhost:5432/aerial"}), errSub: "failed to ping postgres database"},
		{name: "invalid_percent", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "postgres://%zz"}), errSub: "failed to ping postgres database"},
		{name: "unreachable_host", cfg: config.NewFromData(&config.ConfigData{DatabaseURL: "postgresql://user:pass@127.0.0.1:1/nonexistent?sslmode=disable&connect_timeout=1"}), errSub: "failed to ping postgres database"},
		{name: "missing_database_fails_ping", pgtestDatabase: "pgtest_missing_database", errSub: "failed to ping postgres database"},
		{name: "existing_database_opens", pgtestDatabase: "postgres"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := tc.cfg
			if tc.pgtestDatabase != "" {
				cfg = config.NewFromData(&config.ConfigData{DatabaseURL: pgtestDatabaseDSN(t, tc.pgtestDatabase)})
			}
			database, err := New(cfg)
			if tc.errSub == "" {
				require.NoError(t, err, "New")
				assert.NoError(t, database.PingContext(context.Background()), "ping opened database")
				assert.NoError(t, database.Close(), "close opened database")
				return
			}
			require.ErrorContains(t, err, tc.errSub, "New")
			assert.Nil(t, database, "New returned a database alongside error %v", err)
		})
	}
}

func TestStoreUnavailableContract(t *testing.T) {
	t.Parallel()
	assertStoreUnavailable(t, closedTestStore(t))
	assertStoreUnavailable(t, &SQLStore{})
	closeWarn(nil, "test")
}

func assertMessageQueries(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	mustOK(t, store.InsertMessage(ctx, Message{ID: "msg-2", ThreadID: "th-1", Content: "Message 2", Status: StatusPending}), "InsertMessage msg-2")
	recent, err := store.GetRecentThreadMessages(ctx, "th-1", 10)
	assert.NoError(t, err, "GetRecentThreadMessages")
	assert.Len(t, recent, 2, "GetRecentThreadMessages")
	tasks, err := store.GetActiveTasks(ctx)
	assert.NoError(t, err, "GetActiveTasks")
	if assert.Len(t, tasks, 1, "GetActiveTasks") {
		assert.Equal(t, "msg-2", tasks[0].ID, "GetActiveTasks")
	}
}

func assertMessageEmptyIDGuards(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	assertErr(t, store.InsertMessage(ctx, Message{ID: ""}), "InsertMessage empty ID")
	assertErr(t, store.UpdateMessageStatus(ctx, "", StatusCompleted, ""), "UpdateMessageStatus empty ID")
	assertErr(t, store.UpdateMessageCompleted(ctx, "", "resp", ""), "UpdateMessageCompleted empty ID")
	m, err := store.GetMessage(ctx, "")
	assert.NoError(t, err, "empty ID GetMessage")
	assert.Nil(t, m, "empty ID GetMessage")
	claimed, err := store.ClaimPendingMessage(ctx, "")
	assert.NoError(t, err, "empty ID ClaimPendingMessage")
	assert.False(t, claimed, "empty ID ClaimPendingMessage")
}

func assertMessageUpdatesAndTelemetry(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	mustOK(t, store.UpdateMessageStatus(ctx, "msg-1", StatusProcessing, "working"), "UpdateMessageStatus")
	gotWorking, err := store.GetMessage(ctx, "msg-1")
	mustOK(t, err, "GetMessage msg-1 working")
	assert.Equal(t, "turn-msg-1", gotWorking.TurnID, "UpdateMessageStatus wiped TurnID")

	mustOK(t, store.UpdateMessageStatus(ctx, "msg-1", StatusProcessing, "working", TurnTelemetry{DurationMs: 50}), "UpdateMessageStatus empty turn_id telemetry")
	gotWorking2, err := store.GetMessage(ctx, "msg-1")
	mustOK(t, err, "GetMessage msg-1 working2")
	assert.Equal(t, "turn-msg-1", gotWorking2.TurnID, "UpdateMessageStatus empty TurnID wiped TurnID")

	mustOK(t, store.UpdateMessageCompleted(ctx, "msg-1", "Task complete", "conv-msg-1", TurnTelemetry{
		TurnID:          "turn-msg-completed",
		DurationMs:      1200,
		InputTokens:     100,
		OutputTokens:    50,
		ThinkingTokens:  10,
		CacheReadTokens: 5,
		TotalTokens:     165,
	}), "UpdateMessageCompleted")
	got, err := store.GetMessage(ctx, "msg-1")
	mustOK(t, err, "GetMessage msg-1")
	assert.Equal(t, StatusCompleted, got.Status, "completed mismatch")
	assert.Equal(t, "Task complete", got.ResponseText, "completed mismatch")
	assert.Equal(t, "conv-msg-1", got.ConversationID, "completed mismatch")
	assert.Equal(t, int64(1200), got.DurationMs, "completed mismatch")
	assert.Equal(t, 165, got.TotalTokens, "completed mismatch")
	assert.Equal(t, "turn-msg-completed", got.TurnID, "completed mismatch")
}

func TestMessageLifecycle(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	msg := Message{
		ID: "msg-1", ThreadID: "th-1", GuildID: "guild-1", AuthorID: "author-1", AuthorName: "Alice", Content: "Hello Aerial", Status: StatusPending,
		Mentions: []string{"@aerial"}, MentionUserIDs: []string{"1001"}, MentionRoleIDs: []string{"2001"}, Attachments: []string{"https://example.com/file.png"}, IsAdmin: true,
	}

	mustOK(t, store.InsertMessage(ctx, msg), "InsertMessage")
	mustOK(t, store.InsertMessage(ctx, msg), "Duplicate InsertMessage")

	got, err := store.GetMessage(ctx, "msg-1")
	mustOK(t, err, "GetMessage msg-1")
	require.NotNil(t, got, "GetMessage")
	require.Equal(t, "Hello Aerial", got.Content, "GetMessage unexpected: %+v", got)
	require.True(t, got.IsAdmin, "GetMessage unexpected: %+v", got)
	require.Len(t, got.Mentions, 1, "GetMessage unexpected: %+v", got)

	gotNone, gotNoneErr := store.GetMessage(ctx, "msg-none")
	assert.NoError(t, gotNoneErr, "GetMessage(msg-none)")
	assert.Nil(t, gotNone, "GetMessage(msg-none)")

	claimed1, claimErr1 := store.ClaimPendingMessage(ctx, "msg-1", "turn-msg-1")
	require.NoError(t, claimErr1, "ClaimPendingMessage")
	require.True(t, claimed1, "ClaimPendingMessage")
	gotClaimed, err := store.GetMessage(ctx, "msg-1")
	mustOK(t, err, "GetMessage msg-1 claimed")
	assert.Equal(t, "turn-msg-1", gotClaimed.TurnID, "GetMessage TurnID")

	claimed2, claimErr2 := store.ClaimPendingMessage(ctx, "msg-1", "turn-msg-2")
	assert.NoError(t, claimErr2, "ClaimPendingMessage already claimed")
	assert.False(t, claimed2, "ClaimPendingMessage already claimed")

	// Verify crash-replay backfill: if row is already PROCESSING with empty turn_id, ClaimPendingMessage with non-empty turnID backfills turn_id without reporting a new claim.
	mustOK(t, store.InsertMessage(ctx, Message{ID: "msg-replay", ThreadID: "th-replay", Content: "Crash test", Status: StatusProcessing}), "InsertMessage msg-replay")
	claimedReplay, claimReplayErr := store.ClaimPendingMessage(ctx, "msg-replay", "turn-backfill")
	assert.NoError(t, claimReplayErr, "ClaimPendingMessage on processing row")
	assert.False(t, claimedReplay, "ClaimPendingMessage on processing row")
	gotReplay, err := store.GetMessage(ctx, "msg-replay")
	mustOK(t, err, "GetMessage msg-replay")
	assert.Equal(t, "turn-backfill", gotReplay.TurnID, "GetMessage TurnID")
	mustOK(t, store.UpdateMessageCompleted(ctx, "msg-replay", "Done replay", "conv-replay"), "UpdateMessageCompleted msg-replay")

	assertMessageUpdatesAndTelemetry(ctx, t, store)
	assertMessageQueries(ctx, t, store)
	assertMessageEmptyIDGuards(ctx, t, store)
}

func assertSessionTurnCountAndRotation(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	id, err := store.GetSessionID(ctx, "th-1")
	assert.NoError(t, err, "GetSessionID before save")
	assert.Empty(t, id, "expected empty session ID")
	mustOK(t, store.SaveSessionID(ctx, "th-1", "sess-1"), "SaveSessionID")
	id, err = store.GetSessionID(ctx, "th-1")
	assert.NoError(t, err, "GetSessionID after save")
	assert.Equal(t, "sess-1", id, "GetSessionID after save")

	cnt, err := store.IncrementSessionTurnCount(ctx, "th-1")
	assert.NoError(t, err, "IncrementSessionTurnCount")
	assert.Equal(t, 1, cnt, "IncrementSessionTurnCount")
	_, err = store.IncrementSessionTurnCount(ctx, "th-1")
	require.NoError(t, err, "IncrementSessionTurnCount")
	cnt, err = store.GetSessionTurnCount(ctx, "th-1")
	assert.NoError(t, err, "GetSessionTurnCount")
	assert.Equal(t, 2, cnt, "GetSessionTurnCount")

	mustOK(t, store.RotateSessionID(ctx, "th-1", "sess-2"), "RotateSessionID")
	curr, errCurr := store.GetSessionID(ctx, "th-1")
	mustOK(t, errCurr, "GetSessionID")
	prev, errPrev := store.GetPreviousSessionID(ctx, "th-1")
	mustOK(t, errPrev, "GetPreviousSessionID")
	turns, errTurns := store.GetSessionTurnCount(ctx, "th-1")
	mustOK(t, errTurns, "GetSessionTurnCount")
	assert.Equal(t, "sess-2", curr, "post-rotation curr")
	assert.Equal(t, "sess-1", prev, "post-rotation prev")
	assert.Equal(t, 0, turns, "post-rotation turns")

	mustOK(t, store.SaveSessionID(ctx, "th-1", "sess-1"), "SaveSessionID stale previous session")
	currStale, errCurrStale := store.GetSessionID(ctx, "th-1")
	mustOK(t, errCurrStale, "GetSessionID stale")
	prevStale, errPrevStale := store.GetPreviousSessionID(ctx, "th-1")
	mustOK(t, errPrevStale, "GetPreviousSessionID stale")
	turnsStale, errTurnsStale := store.GetSessionTurnCount(ctx, "th-1")
	mustOK(t, errTurnsStale, "GetSessionTurnCount stale")
	assert.Equal(t, "sess-2", currStale, "post-stale-save curr")
	assert.Equal(t, "sess-1", prevStale, "post-stale-save prev")
	assert.Equal(t, 0, turnsStale, "post-stale-save turns")

	mustOK(t, store.SaveSessionID(ctx, "th-1", ""), "SaveSessionID clear empty")
	cleared, errCleared := store.GetSessionID(ctx, "th-1")
	mustOK(t, errCleared, "GetSessionID cleared")
	prevAfterClear, errPrevAfterClear := store.GetPreviousSessionID(ctx, "th-1")
	mustOK(t, errPrevAfterClear, "GetPreviousSessionID preserved")
	assert.Empty(t, cleared, "post-clear cleared")
	assert.Equal(t, "sess-1", prevAfterClear, "post-clear prevAfterClear")
	mustOK(t, store.SaveSessionID(ctx, "th-1", "sess-2"), "SaveSessionID restore sess-2")
}

func assertSessionEmptyKeyGuards(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	id, err := store.GetSessionID(ctx, "")
	assert.NoError(t, err, "empty GetSessionID")
	assert.Empty(t, id, "empty GetSessionID")
	require.NoError(t, store.SaveSessionID(ctx, "", "s1"), "unexpected error on empty key guard")
	_, errEmptyTurn := store.IncrementSessionTurnCount(ctx, "")
	assertErr(t, errEmptyTurn, "IncrementSessionTurnCount empty key")
	cnt, err := store.GetSessionTurnCount(ctx, "")
	assert.NoError(t, err, "GetSessionTurnCount empty key")
	assert.Equal(t, 0, cnt, "GetSessionTurnCount empty key")
	cnt, err = store.GetSessionTurnCount(ctx, "nonexistent-thread")
	assert.NoError(t, err, "GetSessionTurnCount nonexistent")
	assert.Equal(t, 0, cnt, "GetSessionTurnCount nonexistent")
	assertErr(t, store.RotateSessionID(ctx, "", "s2"), "RotateSessionID empty key")
	prev, err := store.GetPreviousSessionID(ctx, "")
	assert.NoError(t, err, "GetPreviousSessionID empty key")
	assert.Empty(t, prev, "GetPreviousSessionID empty key")
	require.NoError(t, store.SaveThreadSummary(ctx, "", "sum", "mid"), "unexpected error on empty key guard")
	sum, last, err := store.GetThreadSummary(ctx, "")
	assert.NoError(t, err, "GetThreadSummary empty thread")
	assert.Empty(t, sum, "GetThreadSummary empty thread summary")
	assert.Empty(t, last, "GetThreadSummary empty thread watermark")
}

func TestSessionLifecycle(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	// 1. Session turn count and rotation
	assertSessionTurnCountAndRotation(ctx, t, store)

	// 2. Thread summary
	sum, wm, err := store.GetThreadSummary(ctx, "th-1")
	assert.NoError(t, err, "GetThreadSummary empty")
	assert.Empty(t, sum, "GetThreadSummary empty summary")
	assert.Empty(t, wm, "GetThreadSummary empty watermark")
	mustOK(t, store.SaveThreadSummary(ctx, "th-1", "Thread summary", "msg-100"), "SaveThreadSummary")
	sum, wm, err = store.GetThreadSummary(ctx, "th-1")
	assert.NoError(t, err, "GetThreadSummary")
	assert.Equal(t, "Thread summary", sum, "GetThreadSummary summary")
	assert.Equal(t, "msg-100", wm, "GetThreadSummary watermark")

	// 3. External conversation mapping
	mustOK(t, store.SaveSessionID(ctx, "ext-1", "int-1"), "SaveSessionID ext-1")

	// 4. Empty key validations
	assertSessionEmptyKeyGuards(ctx, t, store)
}

func TestCleanTaskSummary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, input, want, wantSuffix string
	}{
		{name: "plain", input: "Fix bug in auth service", want: "Fix bug in auth service"},
		{name: "markdown_heading", input: "# Deploy service\nNow deploy", want: "Deploy service Now deploy"},
		{name: "tag_fallback", input: "<tag>@mention</tag>", want: "Agent Task"},
		{name: "whitespace_fallback", input: "   ", want: "Agent Task"},
		{name: "long_text_truncated", input: "This is a very long prompt string " + strings.Repeat("with lots of extra words ", 10), wantSuffix: "..."},
		{name: "empty", input: "", want: "Agent Task"},
		{name: "role_and_channel_mentions", input: "Alert <@!12345> and notify <@&67890> in <#1122334455>!", want: "Alert and notify in !"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := CleanTaskSummary(tc.input)
			if tc.wantSuffix != "" {
				assert.True(t, strings.HasSuffix(got, tc.wantSuffix), "CleanTaskSummary(%q) = %q, want ending %q", tc.input, got, tc.wantSuffix)
				assert.LessOrEqual(t, len([]rune(got)), 140, "CleanTaskSummary(%q) = %q, want <=140 runes", tc.input, got)
				return
			}
			assert.Equal(t, tc.want, got, "CleanTaskSummary(%q)", tc.input)
		})
	}
}

func TestInferTriggerType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, authorID, want string
	}{
		{name: "dispatch_prefix", authorID: "dispatch:heartbeat", want: "heartbeat"},
		{name: "http_client", authorID: "http-client", want: "http"},
		{name: "user_message", authorID: "user-1", want: "discord"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, InferTriggerType(tc.authorID), "InferTriggerType(%q)", tc.authorID)
		})
	}
}

// activeTaskWant is the observable projection of one ActiveTask row.
type activeTaskWant struct {
	ID, ThreadID, SessionID, PreviousSessionID, ThreadSummary string
	Summary, ResponseText, TriggerType, TurnID                string
	DurationMs                                                int64
	TotalTokens                                               int
}

var taskBase = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

// filterSessionSQL maps thread th-filter to a session with a previous
// conversation and summary; rows insert under the default agent tenant.
const filterSessionSQL = `INSERT INTO sessions (session_id, conversation_id, previous_conversation_id, summary) VALUES ('discord-th-filter', 'int-sess-1', 'prev-sess-0', 'Summary of thread filter')`

// Seeded in order, so row_id is 1, 2, 3 in each private database.
var filterMessages = []Message{
	{ID: "msg-f1", ThreadID: "th-filter", Content: "Prompt 1", Summary: "Summary 1", ResponseText: "Response 1", Status: StatusCompleted, IsAdmin: true, CreatedAt: taskBase.Add(-3 * time.Minute), UpdatedAt: taskBase.Add(-3 * time.Minute)},
	{ID: "msg-f2", ThreadID: "th-filter", Content: "Prompt 2", Summary: "Summary 2", ResponseText: "Response 2", Status: StatusPending, Effort: "medium", CreatedAt: taskBase.Add(-2 * time.Minute), UpdatedAt: taskBase.Add(-2 * time.Minute)},
	{ID: "msg-f3", ThreadID: "th-other", Content: "Prompt 3", Summary: "Summary 3", ResponseText: "Response 3", Status: StatusProcessing, IsAdmin: true, CreatedAt: taskBase.Add(-1 * time.Minute), UpdatedAt: taskBase.Add(-1 * time.Minute)},
}

var (
	taskF1 = activeTaskWant{ID: "msg-f1", ThreadID: "th-filter", SessionID: "int-sess-1", PreviousSessionID: "prev-sess-0", ThreadSummary: "Summary of thread filter", Summary: "Summary 1", ResponseText: "Response 1", TriggerType: "discord"}
	taskF2 = activeTaskWant{ID: "msg-f2", ThreadID: "th-filter", SessionID: "int-sess-1", PreviousSessionID: "prev-sess-0", ThreadSummary: "Summary of thread filter", Summary: "Summary 2", ResponseText: "Response 2", TriggerType: "discord"}
	taskF3 = activeTaskWant{ID: "msg-f3", ThreadID: "th-other", Summary: "Summary 3", ResponseText: "Response 3", TriggerType: "discord"}
)

var unionMessages = []Message{
	{ID: "msg-live-1", ThreadID: "123456", Content: "Discord user prompt", Status: StatusPending, TurnID: "turn-live-1", DurationMs: 1500, InputTokens: 120, OutputTokens: 60, ThinkingTokens: 15, CacheReadTokens: 10, TotalTokens: 205, CreatedAt: taskBase.Add(-2 * time.Minute), UpdatedAt: taskBase.Add(-2 * time.Minute)},
}

var unionDispatches = []Dispatch{
	{ID: "disp-live-stateful", Source: "heartbeat", SessionID: "heartbeat-hb-1", Prompt: "Heartbeat prompt", Status: StatusPending, TurnID: "turn-live-2", DurationMs: 3000, InputTokens: 250, OutputTokens: 100, ThinkingTokens: 30, CacheReadTokens: 20, TotalTokens: 400, CreatedAt: taskBase.Add(-1 * time.Minute), UpdatedAt: taskBase.Add(-1 * time.Minute)},
	{ID: "disp-live-ephem", Source: "webhook", Prompt: "Webhook prompt", Status: StatusPending, CreatedAt: taskBase, UpdatedAt: taskBase},
	{ID: "disp-live-done", Source: "webhook", Prompt: "Finished prompt", Status: StatusCompleted, CreatedAt: taskBase, UpdatedAt: taskBase},
}

var (
	taskLiveMsg      = activeTaskWant{ID: "msg-live-1", ThreadID: "123456", Summary: "Discord user prompt", TriggerType: "discord", TurnID: "turn-live-1", DurationMs: 1500, TotalTokens: 205}
	taskLiveStateful = activeTaskWant{ID: "disp-live-stateful", ThreadID: "heartbeat-hb-1", Summary: "Heartbeat prompt", TriggerType: "heartbeat", TurnID: "turn-live-2", DurationMs: 3000, TotalTokens: 400}
	taskLiveEphem    = activeTaskWant{ID: "disp-live-ephem", ThreadID: "dispatch-disp-live-ephem", Summary: "Webhook prompt", TriggerType: "webhook"}
)

func TestGetActiveTasks(t *testing.T) {
	t.Parallel()
	adminTrue, adminFalse := true, false
	tests := []struct {
		name           string
		seedSQL        string
		seedMessages   []Message
		seedDispatches []Dispatch
		filter         TasksFilter
		sabotageSQL    string
		closeDB        bool
		wantErr        string
		want           []activeTaskWant
	}{
		{name: "thread_id filter and session join", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{ThreadID: "th-filter", Statuses: []string{"COMPLETED"}}, want: []activeTaskWant{taskF1}},
		{name: "is_admin false filter matches thread session", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{IsAdmin: &adminFalse}, want: []activeTaskWant{taskF2}},
		{name: "is_admin true filter with status", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{IsAdmin: &adminTrue, Statuses: []string{"processing"}}, want: []activeTaskWant{taskF3}},
		{name: "multiple statuses filter skips blanks", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Statuses: []string{"PENDING", " ", "PROCESSING"}}, want: []activeTaskWant{taskF3, taskF2}},
		{name: "clamped limit above 200", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Limit: 250}, want: []activeTaskWant{taskF3, taskF2, taskF1}},
		{name: "explicit limit", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Limit: 1}, want: []activeTaskWant{taskF3}},
		{name: "after_row_id orders asc", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{AfterRowID: 1}, want: []activeTaskWant{taskF2, taskF3}},
		{name: "since filter matches recent", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Since: taskBase.Add(-90 * time.Second)}, want: []activeTaskWant{taskF3}},
		{name: "before_row_id filter", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{BeforeRowID: 1}, want: []activeTaskWant{taskF1}},
		{name: "explicit order asc", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Order: TasksOrderAsc}, want: []activeTaskWant{taskF1, taskF2, taskF3}},
		{name: "explicit order desc", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{Order: TasksOrderDesc}, want: []activeTaskWant{taskF3, taskF2, taskF1}},
		{name: "explicit order desc overrides after_row_id asc", seedSQL: filterSessionSQL, seedMessages: filterMessages, filter: TasksFilter{AfterRowID: 1, Order: TasksOrderDesc}, want: []activeTaskWant{taskF3, taskF2}},
		{name: "unfiltered returns active messages oldest first", seedSQL: filterSessionSQL, seedMessages: filterMessages, want: []activeTaskWant{taskF2, taskF3}},
		{name: "unfiltered unions active messages and dispatches", seedMessages: unionMessages, seedDispatches: unionDispatches, want: []activeTaskWant{taskLiveMsg, taskLiveStateful, taskLiveEphem}},
		{name: "filtered query excludes dispatches", seedMessages: unionMessages, seedDispatches: unionDispatches, filter: TasksFilter{Statuses: []string{"PENDING"}}, want: []activeTaskWant{taskLiveMsg}},
		{
			name:    "empty stored summary falls back to cleaned prompt",
			seedSQL: `INSERT INTO messages (id, thread_id, content, summary, status, created_at, updated_at) VALUES ('m-empty-summ', 't-task', 'Prompt from task content', '', 'PENDING', now(), now())`,
			want:    []activeTaskWant{{ID: "m-empty-summ", ThreadID: "t-task", Summary: "Prompt from task content", TriggerType: "discord"}},
		},
		{name: "empty database", want: []activeTaskWant{}},
		{name: "closed handle fails the query", closeDB: true, wantErr: "query active tasks"},
		{name: "null created_at fails the scan", seedMessages: filterMessages, sabotageSQL: `ALTER TABLE messages ALTER COLUMN created_at DROP NOT NULL; UPDATE messages SET created_at = NULL`, wantErr: "scan active task"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, database := newTestStore(t)
			store.WithAgent(DefaultAgent)
			execSQL(t, database, tc.seedSQL)
			seedMessages(t, store, tc.seedMessages)
			seedDispatches(t, store, tc.seedDispatches)
			execSQL(t, database, tc.sabotageSQL)
			if tc.closeDB {
				mustOK(t, database.Close(), "close database")
			}
			tasks, err := store.GetActiveTasks(context.Background(), tc.filter)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "GetActiveTasks")
				return
			}
			require.NoError(t, err, "GetActiveTasks")
			got := make([]activeTaskWant, 0, len(tasks))
			for _, task := range tasks {
				got = append(got, activeTaskWant{
					ID: task.ID, ThreadID: task.ThreadID, SessionID: task.SessionID, PreviousSessionID: task.PreviousSessionID, ThreadSummary: task.ThreadSummary,
					Summary: task.Summary, ResponseText: task.ResponseText, TriggerType: task.TriggerType, TurnID: task.TurnID, DurationMs: task.DurationMs, TotalTokens: task.TotalTokens,
				})
			}
			assert.Equal(t, tc.want, got, "GetActiveTasks")
		})
	}
}

func TestSchemaContainsVoiceTables(t *testing.T) {
	t.Parallel()
	schemaBytes, err := os.ReadFile("schema.sql")
	require.NoError(t, err, "failed to read schema.sql")
	schema := string(schemaBytes)

	tests := []struct {
		name       string
		targetText string
	}{
		{name: "voice_calls table", targetText: "CREATE TABLE IF NOT EXISTS voice_calls"},
		{name: "voice_messages table", targetText: "CREATE TABLE IF NOT EXISTS voice_messages"},
		{name: "idx_voice_calls_to_started", targetText: "idx_voice_calls_to_started"},
		{name: "idx_voice_calls_state", targetText: "idx_voice_calls_state"},
		{name: "idx_voice_messages_created", targetText: "idx_voice_messages_created"},
		{name: "e164 regex check", targetText: "CHECK (from_number ~ '^\\+[1-9][0-9]{1,14}$')"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Contains(t, schema, tc.targetText, "schema.sql missing expected definition")
		})
	}
}

func TestSchemaContainsSelfImprovementAndIdeasTables(t *testing.T) {
	t.Parallel()
	schemaBytes, err := os.ReadFile("schema.sql")
	require.NoError(t, err, "failed to read schema.sql")
	schema := string(schemaBytes)

	tests := []struct {
		name       string
		targetText string
	}{
		{name: "entities closeness_score", targetText: "closeness_score DOUBLE PRECISION NOT NULL DEFAULT 0.0"},
		{name: "entities last_mentioned_at", targetText: "last_mentioned_at TIMESTAMPTZ NOT NULL DEFAULT NOW()"},
		{name: "idx_entities_closeness", targetText: "idx_entities_closeness"},
		{name: "alignment_repairs table", targetText: "CREATE TABLE IF NOT EXISTS alignment_repairs"},
		{name: "idx_alignment_repairs_agent_status_created_at", targetText: "idx_alignment_repairs_agent_status_created_at"},
		{name: "alignment_synthesis table", targetText: "CREATE TABLE IF NOT EXISTS alignment_synthesis"},
		{name: "skill_calibration_records table", targetText: "CREATE TABLE IF NOT EXISTS skill_calibration_records"},
		{name: "idx_skill_calibration_records_agent_status_created_at", targetText: "idx_skill_calibration_records_agent_status_created_at"},
		{name: "curated_ideas table", targetText: "CREATE TABLE IF NOT EXISTS curated_ideas"},
		{name: "idx_curated_ideas_agent_dedup_hash", targetText: "idx_curated_ideas_agent_dedup_hash"},
		{name: "idx_curated_ideas_agent_status_expires_at", targetText: "idx_curated_ideas_agent_status_expires_at"},
		{name: "idx_transcript_steps_agent_created_at", targetText: "idx_transcript_steps_agent_created_at"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Contains(t, schema, tc.targetText, "schema.sql missing expected definition")
		})
	}
}

func TestDiscordSessionID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, input, want string
	}{
		{name: "empty", input: "", want: ""},
		{name: "whitespace", input: "   ", want: ""},
		{name: "numeric snowflake", input: "123456789012345678", want: "discord-123456789012345678"},
		{name: "numeric with spaces", input: "  987654321  ", want: "discord-987654321"},
		{name: "already discord prefixed", input: "discord-123456", want: "discord-123456"},
		{name: "heartbeat prefixed", input: "heartbeat-test-id", want: "heartbeat-test-id"},
		{name: "dispatch prefixed", input: "dispatch-disp-1", want: "dispatch-disp-1"},
		{name: "non-numeric slug", input: "general-chat", want: "general-chat"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, DiscordSessionID(tc.input), "DiscordSessionID(%q)", tc.input)
		})
	}
}

func mustInsertDispatch(ctx context.Context, t *testing.T, store Store, d Dispatch, msg string) {
	t.Helper()
	_, err := store.InsertDispatch(ctx, d)
	mustOK(t, err, msg)
}

func assertDispatchValidationGuards(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	_, errEmptyDisp := store.InsertDispatch(ctx, Dispatch{})
	assertErr(t, errEmptyDisp, "InsertDispatch empty ID")
	assertErr(t, store.UpdateDispatchStatus(ctx, "", "PROCESSING", ""), "UpdateDispatchStatus empty ID")

	gotEmpty, err := store.GetDispatch(ctx, "")
	assert.NoError(t, err, "empty dispatch id")
	assert.Nil(t, gotEmpty, "empty dispatch id")
	claimedEmpty, err := store.ClaimPendingDispatch(ctx, "")
	assert.NoError(t, err, "empty dispatch id claim")
	assert.False(t, claimedEmpty, "empty dispatch id claim")
	recentEmpty, err := store.GetRecentSessionDispatches(ctx, "", 10)
	assert.NoError(t, err, "empty session id in GetRecentSessionDispatches")
	assert.Nil(t, recentEmpty, "empty session id in GetRecentSessionDispatches")
	scannedNil, err := scanDispatches(nil)
	assert.NoError(t, err, "scanDispatches(nil)")
	assert.Nil(t, scannedNil, "scanDispatches(nil)")
}

func assertDispatchClaim(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	claimed, err := store.ClaimPendingDispatch(ctx, "disp-1", "turn-disp-1")
	mustOK(t, err, "ClaimPendingDispatch disp-1")
	assert.True(t, claimed, "expected claimed=true")
	gotClaimed, err := store.GetDispatch(ctx, "disp-1")
	mustOK(t, err, "GetDispatch disp-1 claimed")
	assert.Equal(t, "turn-disp-1", gotClaimed.TurnID, "GetDispatch TurnID")

	claimedAgain, err := store.ClaimPendingDispatch(ctx, "disp-1", "turn-disp-2")
	mustOK(t, err, "ClaimPendingDispatch again")
	assert.False(t, claimedAgain, "expected claimed=false for already processing dispatch")

	mustOK(t, store.UpdateDispatchStatus(ctx, "disp-1", "PROCESSING", "in flight"), "UpdateDispatchStatus")
	got, err := store.GetDispatch(ctx, "disp-1")
	mustOK(t, err, "GetDispatch disp-1")
	assert.Equal(t, StatusProcessing, got.Status, "unexpected processing state")
	assert.Equal(t, "in flight", got.ErrorMessage, "unexpected processing state")
	assert.Equal(t, "turn-disp-1", got.TurnID, "unexpected processing state")

	mustOK(t, store.UpdateDispatchStatus(ctx, "disp-1", "PROCESSING", "in flight", TurnTelemetry{DurationMs: 100}), "UpdateDispatchStatus telemetry without TurnID")
	got, err = store.GetDispatch(ctx, "disp-1")
	mustOK(t, err, "GetDispatch disp-1 after empty telemetry TurnID")
	assert.Equal(t, "turn-disp-1", got.TurnID, "expected TurnID preserved")

	// Crash-replay backfill test for dispatches:
	mustInsertDispatch(ctx, t, store, Dispatch{ID: "disp-replay", Source: "test", Status: StatusProcessing}, "InsertDispatch disp-replay")
	claimedReplay, err := store.ClaimPendingDispatch(ctx, "disp-replay", "turn-disp-backfill")
	mustOK(t, err, "ClaimPendingDispatch disp-replay")
	assert.False(t, claimedReplay, "expected claimed=false for already processing dispatch")
	gotReplay, err := store.GetDispatch(ctx, "disp-replay")
	mustOK(t, err, "GetDispatch disp-replay")
	assert.Equal(t, "turn-disp-backfill", gotReplay.TurnID, "expected backfilled turn_id")
	mustOK(t, store.UpdateDispatchCompleted(ctx, "disp-replay", "Done replay", "conv-replay"), "UpdateDispatchCompleted disp-replay")
}

func assertDispatchStoreLifecycleTransitions(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	d1 := Dispatch{
		ID:          "disp-1",
		Source:      "heartbeat",
		SessionID:   "heartbeat-hb-1",
		Prompt:      "Prompt for dispatch 1",
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}
	mustInsertDispatch(ctx, t, store, d1, "InsertDispatch disp-1")

	got, err := store.GetDispatch(ctx, "disp-1")
	mustOK(t, err, "GetDispatch disp-1")
	require.NotNil(t, got, "GetDispatch disp-1")
	require.Equal(t, "disp-1", got.ID, "unexpected dispatch retrieved: %+v", got)
	require.Equal(t, StatusPending, got.Status, "unexpected dispatch retrieved: %+v", got)
	require.NotEmpty(t, got.Summary, "unexpected dispatch retrieved: %+v", got)
	require.Equal(t, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", got.Traceparent, "unexpected dispatch retrieved: %+v", got)

	assertDispatchClaim(ctx, t, store)

	dispTel := TurnTelemetry{TurnID: "turn-disp-done", DurationMs: 2500, InputTokens: 200, OutputTokens: 80, ThinkingTokens: 20, CacheReadTokens: 10, TotalTokens: 310}
	mustOK(t, store.UpdateDispatchCompleted(ctx, "disp-1", "Result text", "conv-uuid-123", dispTel), "UpdateDispatchCompleted")
	got, err = store.GetDispatch(ctx, "disp-1")
	mustOK(t, err, "GetDispatch disp-1")
	assert.Equal(t, StatusCompleted, got.Status, "unexpected completed state")
	assert.Equal(t, "Result text", got.ResponseText, "unexpected completed state")
	assert.Equal(t, "conv-uuid-123", got.ConversationID, "unexpected completed state")
	assert.Equal(t, "turn-disp-done", got.TurnID, "unexpected completed state")
	assert.Equal(t, TurnTelemetry{DurationMs: 2500, InputTokens: 200, OutputTokens: 80, ThinkingTokens: 20, CacheReadTokens: 10, TotalTokens: 310},
		TurnTelemetry{DurationMs: got.DurationMs, InputTokens: got.InputTokens, OutputTokens: got.OutputTokens, ThinkingTokens: got.ThinkingTokens, CacheReadTokens: got.CacheReadTokens, TotalTokens: got.TotalTokens},
		"unexpected telemetry on dispatch")
}

func assertDispatchRecent(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	d2 := Dispatch{
		ID:        "disp-2",
		Source:    "heartbeat",
		SessionID: "heartbeat-hb-1",
		Prompt:    "Prompt for dispatch 2",
	}
	mustInsertDispatch(ctx, t, store, d2, "InsertDispatch disp-2")
	mustOK(t, store.UpdateDispatchCompleted(ctx, "disp-2", "Result 2", ""), "UpdateDispatchCompleted disp-2")

	recent, err := store.GetRecentSessionDispatches(ctx, "heartbeat-hb-1", 10)
	mustOK(t, err, "GetRecentSessionDispatches")
	ids := make([]string, 0, len(recent))
	for _, d := range recent {
		ids = append(ids, d.ID)
	}
	assert.Equal(t, []string{"disp-1", "disp-2"}, ids, "unexpected recent session dispatches")
}

func assertDispatchPendingAndMessageCompleted(ctx context.Context, t *testing.T, store Store) {
	t.Helper()
	d4 := Dispatch{
		ID:        "disp-4-pending",
		Source:    "heartbeat",
		SessionID: "heartbeat-hb-2",
		Prompt:    "Prompt 4",
		Status:    StatusPending,
	}
	mustInsertDispatch(ctx, t, store, d4, "InsertDispatch disp-4-pending")

	mustOK(t, store.UpdateDispatchCompleted(ctx, "disp-4-pending", "Done 4", ""), "UpdateDispatchCompleted without conv")
	got, err := store.GetDispatch(ctx, "disp-4-pending")
	mustOK(t, err, "GetDispatch disp-4-pending")
	assert.Equal(t, StatusCompleted, got.Status, "unexpected completed state without conv")
	assert.Equal(t, "Done 4", got.ResponseText, "unexpected completed state without conv")

	mustOK(t, store.InsertMessage(ctx, Message{ID: "msg-cov-1", Content: "Coverage"}), "InsertMessage")
	mustOK(t, store.UpdateMessageCompleted(ctx, "msg-cov-1", "Done without conv", ""), "UpdateMessageCompleted without conv")
	covMsg, err := store.GetMessage(ctx, "msg-cov-1")
	mustOK(t, err, "GetMessage msg-cov-1")
	assert.Equal(t, "Done without conv", covMsg.ResponseText, "unexpected response text")
	mustOK(t, store.UpdateMessageCompleted(ctx, "msg-cov-1", "Done with conv", "conv-cov-uuid"), "UpdateMessageCompleted with conv")
	covMsg, err = store.GetMessage(ctx, "msg-cov-1")
	mustOK(t, err, "GetMessage msg-cov-1")
	assert.Equal(t, "Done with conv", covMsg.ResponseText, "unexpected response text")
	assert.Equal(t, "conv-cov-uuid", covMsg.ConversationID, "unexpected conversation ID")
}

func TestDispatchLifecycle(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	assertDispatchStoreLifecycleTransitions(ctx, t, store)
	assertDispatchRecent(ctx, t, store)
	assertDispatchPendingAndMessageCompleted(ctx, t, store)
	assertDispatchValidationGuards(ctx, t, store)
}
