package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/transcriptwire"
)

func TestSearchSessions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		stack     string
		query     string
		wantCount int
	}{
		{"empty stack searches all stacks", "", "debug", 1},
		{"scoped stack searches own stack", "aerial", "debug", 1},
		{"unknown stack returns nothing", "nope", "debug", 0},
		{"empty query returns nothing", "aerial", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			ctx := context.Background()
			epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
			_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
			require.NoError(t, err, "seed")
			_, err = store.db.ExecContext(ctx, `UPDATE session_summaries SET summary = 'debugged indexer' WHERE agent = 'aerial' AND session_id = 'sess-a'`)
			require.NoError(t, err, "seed summary text")
			got, err := store.SearchSessions(ctx, tc.stack, tc.query, 20)
			require.NoError(t, err, "SearchSessions()")
			assert.Len(t, got, tc.wantCount, "SearchSessions()")
		})
	}
}

func TestSearchSteps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		stack     string
		query     string
		session   string
		tool      string
		wantCount int
	}{
		{"empty stack matches all stacks", "", "", "sess-a", "", 3},
		{"scoped stack matches own steps", "aerial", "", "sess-a", "", 3},
		{"wrong stack matches nothing", "other", "", "sess-a", "", 0},
		{"content query matches", "", "content", "", "", 3},
		{"all empty returns nothing", "", "", "", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			ctx := context.Background()
			epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
			_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
			require.NoError(t, err, "seed")
			got, err := store.SearchSteps(ctx, tc.stack, tc.query, tc.session, tc.tool, 20)
			require.NoError(t, err, "SearchSteps()")
			assert.Len(t, got, tc.wantCount, "SearchSteps()")
		})
	}
}

func TestBuildStepsQuery(t *testing.T) {
	t.Parallel()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name           string
		stack          string
		query          string
		session        string
		tool           string
		limit          int
		since          time.Time
		wantContains   string
		wantNotContain string
		wantArgs       []any
	}{
		{"content uses fts index", "", "hello", "", "", 20, time.Time{}, "t.fts_tokens @@ websearch_to_tsquery('simple', $1)", "LIKE", []any{"hello", 20}},
		{"content order uses fts rank", "", "hello", "", "", 20, time.Time{}, "ORDER BY ts_rank_cd(t.fts_tokens, websearch_to_tsquery('simple', $1)) DESC, t.created_at DESC", "", []any{"hello", 20}},
		{"filters keep placeholders", "aerial", "hello", "sess-a", "bash", 10, time.Time{}, "t.agent = $2 AND t.session_id = $3", "LIKE", []any{"hello", "aerial", "sess-a", "bash", 10}},
		{"mcp tool filter uses like", "", "", "", "mcp", 20, time.Time{}, "t.tool_kind LIKE $1", "OR t.tool_name", []any{"mcp:%", 20}},
		{"comma-separated sessions in IN clause", "", "hello", "sess-a,sess-b", "", 20, time.Time{}, "t.session_id IN ($2, $3)", "LIKE", []any{"hello", "sess-a", "sess-b", 20}},
		{"since clause added", "", "hello", "", "", 20, epoch, "t.created_at >= $2", "LIKE", []any{"hello", epoch, 20}},
		{"since without query uses greater than and asc order", "", "", "", "", 20, epoch, "WHERE t.created_at > $1 ORDER BY t.created_at ASC, t.step_index ASC", "", []any{epoch, 20}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, args := buildStepsQuery(tc.stack, tc.query, tc.session, tc.tool, tc.limit, tc.since)
			assert.Contains(t, got, tc.wantContains, "buildStepsQuery()")
			if tc.wantNotContain != "" {
				assert.NotContains(t, got, tc.wantNotContain, "buildStepsQuery()")
			}
			assert.Equal(t, tc.wantArgs, args, "buildStepsQuery() args")
		})
	}
}

func TestSearchStepsNilDB(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		query   string
		session string
		tool    string
		wantErr bool
	}{
		{"nil db content query errors", "hello", "", "", true},
		{"nil db session filter errors", "", "sess-a", "", true},
		{"nil db tool filter errors", "", "", "bash", true},
		{"nil db empty filters returns nothing", "", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewStore(nil, "aerial")
			got, err := store.SearchSteps(context.Background(), "", tc.query, tc.session, tc.tool, 20)
			if tc.wantErr {
				assert.Error(t, err, "SearchSteps() want database nil error")
			} else {
				assert.NoError(t, err, "SearchSteps()")
				assert.Nil(t, got, "SearchSteps()")
			}
		})
	}
}

func TestGetSteps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		stack     string
		session   string
		start     int
		end       int
		wantCount int
	}{
		{"empty stack reads across stacks", "", "sess-a", 0, 10, 3},
		{"scoped stack reads own steps", "aerial", "sess-a", 0, 10, 3},
		{"range clips steps", "aerial", "sess-a", 1, 2, 2},
		{"empty session returns nothing", "aerial", "", 0, 10, 0},
		{"unknown session returns nothing", "aerial", "missing", 0, 10, 0},
		{"inverted range clamps to empty", "aerial", "sess-a", 5, 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			ctx := context.Background()
			epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
			_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
			require.NoError(t, err, "seed")
			got, err := store.GetSteps(ctx, tc.stack, tc.session, tc.start, tc.end)
			require.NoError(t, err, "GetSteps()")
			assert.Len(t, got, tc.wantCount, "GetSteps()")
		})
	}
}

func TestGetStatsAndWatermarks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		filter         string
		wantStacks     int
		wantWatermarks int
	}{
		{"empty stack covers all stacks", "", 1, 1},
		{"scoped stack covers one stack", "aerial", 1, 1},
		{"unknown stack covers nothing", "nope", 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			ctx := context.Background()
			epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
			_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
			require.NoError(t, err, "seed")
			stats, err := store.GetStats(ctx, tc.filter)
			require.NoError(t, err, "GetStats()")
			assert.Len(t, stats, tc.wantStacks, "GetStats()")
			if tc.wantStacks > 0 {
				assert.Equal(t, 3, stats[0].Steps, "stats steps")
			}
			marks, err := store.GetWatermarks(ctx, tc.filter)
			require.NoError(t, err, "GetWatermarks()")
			assert.Len(t, marks, tc.wantWatermarks, "GetWatermarks()")
			if tc.wantWatermarks > 0 {
				assert.Equal(t, 2, marks[0].LastIndexedStep, "watermark step")
			}
		})
	}
}

func TestRowScanErrors(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	_, err := store.ApplyBatch(ctx, testBatch("sess-a", time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC), 0, 1, false, false))
	require.NoError(t, err, "seed")
	badRows := func(t *testing.T) *sql.Rows {
		t.Helper()
		rows, queryErr := store.db.QueryContext(ctx, `SELECT 1`)
		require.NoError(t, queryErr, "bad rows query")
		return rows
	}
	_, err = scanSessionResult(badRows(t))
	assert.Error(t, err, "expected scan session")
	_, err = scanStepResult(badRows(t))
	assert.Error(t, err, "expected scan step")
	_, err = scanStackStat(badRows(t))
	assert.Error(t, err, "expected scan stats")
	_, err = scanSessionWatermark(badRows(t))
	assert.Error(t, err, "expected scan watermark")
	_, err = collectReadRows(ctx, NewStore(nil, "aerial"), "op", "SELECT 1", scanStackStat)
	assert.Error(t, err, "expected collect error on nil db")
}

func TestSearchStepsToolFilter(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-a", epoch, 0, 2, false, false)
	batch.Steps[0].ToolName = "bash"
	batch.Steps[1].ToolName = "read_file"
	_, err := store.ApplyBatch(ctx, batch)
	require.NoError(t, err, "seed")
	_, err = store.db.ExecContext(ctx, `UPDATE transcript_steps SET tool_kind = 'mcp:fs' WHERE agent = 'aerial' AND session_id = 'sess-a' AND step_index = 1`)
	require.NoError(t, err, "update tool_kind")
	got, err := store.SearchSteps(ctx, "", "", "", "bash", 20)
	require.NoError(t, err, "SearchSteps()")
	assert.Len(t, got, 1, "SearchSteps(tool=bash)")
	got, err = store.SearchSteps(ctx, "", "", "", "mcp", 20)
	require.NoError(t, err, "SearchSteps(tool=mcp)")
	assert.Len(t, got, 1, "SearchSteps(tool=mcp)")
	got, err = store.SearchSteps(ctx, "", "", "", "bash", 0)
	require.NoError(t, err, "SearchSteps()")
	assert.Len(t, got, 1, "SearchSteps(limit=0)")
}

func TestSearchSessionsDefaultLimit(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
	require.NoError(t, err, "seed")
	_, err = store.db.ExecContext(ctx, `UPDATE session_summaries SET summary = 'debugged' WHERE session_id = 'sess-a'`)
	require.NoError(t, err, "seed summary")
	got, err := store.SearchSessions(ctx, "", "debug", 0)
	require.NoError(t, err, "SearchSessions()")
	assert.Len(t, got, 1, "SearchSessions(limit=0)")
}

func TestGetStepsNegativeStart(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 2, false, false))
	require.NoError(t, err, "seed")
	got, err := store.GetSteps(ctx, "aerial", "sess-a", -5, 2)
	require.NoError(t, err, "GetSteps()")
	assert.Len(t, got, 3, "GetSteps(negative start)")
}

func failingRowScan(*sql.Rows) (StackStats, error) {
	return StackStats{}, errors.New("scan boom")
}

func TestCollectReadRowsScanError(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 0, false, false))
	require.NoError(t, err, "seed")
	_, err = collectReadRows(ctx, store, "op", `SELECT agent, session_id, last_indexed_step, last_mtime FROM session_summaries`, failingRowScan)
	assert.Error(t, err, "expected scan")
}

func TestGetWatermark(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	_, err := store.ApplyBatch(ctx, testBatch("sess-a", epoch, 0, 5, false, false))
	require.NoError(t, err, "seed")

	tests := []struct {
		name      string
		nilDB     bool
		stack     string
		sessionID string
		wantStep  int
		wantErr   bool
	}{
		{"existing session matching stack", false, "aerial", "sess-a", 5, false},
		{"existing session empty stack", false, "", "sess-a", 5, false},
		{"wrong stack returns not found", false, "other", "sess-a", -1, false},
		{"missing session returns not found", false, "aerial", "missing", -1, false},
		{"empty session returns not found", false, "aerial", "", -1, false},
		{"nil db returns error", true, "aerial", "sess-a", -1, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			target := store
			if tc.nilDB {
				target = NewStore(nil, "aerial")
			}
			got, err := target.GetWatermark(ctx, tc.stack, tc.sessionID)
			require.Equal(t, tc.wantErr, err != nil, "GetWatermark()")
			assert.Equal(t, tc.wantStep, got, "GetWatermark()")
		})
	}
}

func TestGetThreadTrajectory(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-traj", epoch, 0, 2, false, false)
	batch.ThreadID = "th-traj-1"
	batch.Steps = []transcriptwire.TranscriptStep{
		{
			StepIndex: 0,
			Type:      "USER_INPUT",
			Content:   "<retrieved_memory>\n- [id:42] User likes matcha\n</retrieved_memory>",
		},
		{
			StepIndex: 1,
			Type:      "PLANNER_RESPONSE",
			ToolName:  "read_file",
			Content:   `{"path": "/test/file.go"}`,
		},
		{
			StepIndex: 2,
			Type:      "TOOL",
			ToolName:  "read_file",
			Content:   "file contents",
		},
	}
	_, err := store.ApplyBatch(ctx, batch)
	require.NoError(t, err, "seed ApplyBatch")

	tests := []struct {
		name        string
		stack       string
		threadID    string
		limit       int
		wantFactSub string
		wantToolSub string
		wantFactLen int
		wantToolLen int
	}{
		{"trajectory extracted for thread", "aerial", "th-traj-1", 10, "[id:42] User likes matcha", "read_file", 1, 2},
		{"trajectory limit zero defaults", "aerial", "th-traj-1", 0, "[id:42] User likes matcha", "read_file", 1, 2},
		{"empty thread returns empty", "aerial", "", 10, "", "", 0, 0},
		{"missing thread returns empty", "aerial", "missing", 10, "", "", 0, 0},
		{"wrong stack returns empty", "other", "th-traj-1", 10, "", "", 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts, tools, err := store.GetThreadTrajectory(ctx, tc.stack, tc.threadID, tc.limit)
			require.NoError(t, err, "GetThreadTrajectory()")
			assert.Len(t, facts, tc.wantFactLen, "facts len")
			if tc.wantFactSub != "" && assert.NotEmpty(t, facts, "facts") {
				assert.Contains(t, facts[0], tc.wantFactSub, "facts[0]")
			}
			assert.Len(t, tools, tc.wantToolLen, "tools len")
			if tc.wantToolSub != "" && assert.NotEmpty(t, tools, "tools") {
				assert.Contains(t, tools[0], tc.wantToolSub, "tools[0]")
			}
		})
	}
}

func TestTrajectoryFormatting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		stepType string
		toolName string
		content  string
		want     string
	}{
		{"empty all", "", "", "", ""},
		{"tool only without content", "", "bash", "", "bash"},
		{"step type only without content", "PLANNER_RESPONSE", "", "", "PLANNER_RESPONSE"},
		{"tool and step type with content", "PLANNER_RESPONSE", "bash", "echo hi", "bash/PLANNER_RESPONSE: echo hi"},
		{"tool and content", "", "bash", "echo hi", "bash: echo hi"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatTrajectoryToolCall(tc.stepType, tc.toolName, tc.content), "formatTrajectoryToolCall(%q, %q, %q)", tc.stepType, tc.toolName, tc.content)
		})
	}
}

func TestTruncateSingleLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		s      string
		maxLen int
		want   string
	}{
		{"maxLen negative", "hello world", -1, "hello world"},
		{"longer than maxLen", "hello world", 5, "hello"},
		{"shorter than maxLen", "hello", 10, "hello"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, truncateSingleLine(tc.s, tc.maxLen), "truncateSingleLine(%q, %d)", tc.s, tc.maxLen)
		})
	}
}

func TestSearchClosedDBErrors(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	_ = store.db.Close()
	ctx := context.Background()

	_, err := store.SearchSessions(ctx, "aerial", "query", 10)
	assert.Error(t, err, "expected SearchSessions error on closed db")
	_, _, err = store.GetThreadTrajectory(ctx, "aerial", "thread-1", 10)
	assert.Error(t, err, "expected GetThreadTrajectory error on closed db")
	_, err = store.GetWatermark(ctx, "aerial", "sess-1")
	assert.Error(t, err, "expected GetWatermark error on closed db")
}

func TestSearchNilDBErrors(t *testing.T) {
	t.Parallel()
	store := NewStore(nil, "aerial")
	ctx := context.Background()

	_, err := store.SearchSessions(ctx, "aerial", "query", 10)
	assert.Error(t, err, "expected SearchSessions error on nil db")
	_, _, err = store.GetThreadTrajectory(ctx, "aerial", "thread-1", 10)
	assert.Error(t, err, "expected GetThreadTrajectory error on nil db")
}
