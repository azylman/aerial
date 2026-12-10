package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

func TestGetMapString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args map[string]any
		keys []string
		want string
	}{
		{name: "nil map", args: nil, keys: []string{"a"}, want: ""},
		{name: "missing key", args: map[string]any{"b": "val"}, keys: []string{"a"}, want: ""},
		{name: "empty string", args: map[string]any{"a": "   "}, keys: []string{"a"}, want: ""},
		{name: "non string", args: map[string]any{"a": 123}, keys: []string{"a"}, want: ""},
		{name: "valid string trimmed", args: map[string]any{"a": "  hello  "}, keys: []string{"a"}, want: "hello"},
		{name: "fallback key", args: map[string]any{"b": "fallback"}, keys: []string{"a", "b"}, want: "fallback"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, getMapString(tc.args, tc.keys...), "getMapString()")
		})
	}
}

func TestGetMapBool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		args      map[string]any
		key       string
		wantVal   bool
		wantFound bool
	}{
		{name: "nil map", args: nil, key: "k", wantVal: false, wantFound: false},
		{name: "missing key", args: map[string]any{"other": true}, key: "k", wantVal: false, wantFound: false},
		{name: "bool true", args: map[string]any{"k": true}, key: "k", wantVal: true, wantFound: true},
		{name: "bool false", args: map[string]any{"k": false}, key: "k", wantVal: false, wantFound: true},
		{name: "string true", args: map[string]any{"k": "true"}, key: "k", wantVal: true, wantFound: true},
		{name: "string 1", args: map[string]any{"k": "1"}, key: "k", wantVal: true, wantFound: true},
		{name: "string false", args: map[string]any{"k": "false"}, key: "k", wantVal: false, wantFound: true},
		{name: "string 0", args: map[string]any{"k": "0"}, key: "k", wantVal: false, wantFound: true},
		{name: "string other", args: map[string]any{"k": "maybe"}, key: "k", wantVal: false, wantFound: false},
		{name: "non-bool type", args: map[string]any{"k": 123}, key: "k", wantVal: false, wantFound: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			valPtr, found := getMapBool(tc.args, tc.key)
			require.Equal(t, tc.wantFound, found, "getMapBool() found")
			if found && assert.NotNil(t, valPtr, "getMapBool() val") {
				assert.Equal(t, tc.wantVal, *valPtr, "getMapBool() val")
			}
		})
	}
}

// newWatchVanadisServer fakes Vanadis build/chunk status lookups and points the store at it until
// cleanup. build-toctou-1 reports running on the first lookup and completed afterwards.
func newWatchVanadisServer(t *testing.T) {
	t.Helper()
	builds := map[string]string{"build-running-1": "running", "build-term-1": "completed"}
	chunks := map[string]string{"chunk-pending-1": "pending", "chunk-term-1": "merged", "build-running-1-chunk-1": "pending"}
	var toctouCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/builds/"); ok {
			if id == "build-toctou-1" {
				status := "completed"
				if toctouCalls.Add(1) == 1 {
					status = "running"
				}
				httpkit.WriteJSON(w, http.StatusOK, map[string]any{"build": map[string]string{"status": status}})
				return
			}
			if st, ok := builds[id]; ok {
				httpkit.WriteJSON(w, http.StatusOK, map[string]any{"build": map[string]string{"status": st}})
				return
			}
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/chunks/"); ok {
			if st, ok := chunks[id]; ok {
				httpkit.WriteJSON(w, http.StatusOK, map[string]any{"chunk": map[string]string{"status": st}})
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(ts.Close)
	old := store.GetVanadisURL()
	store.SetVanadisURL(ts.URL)
	t.Cleanup(func() { store.SetVanadisURL(old) })
}

func TestHandleWatchEvent(t *testing.T) {
	newWatchVanadisServer(t)
	db := openToolsTestDB(t)
	ctx := context.Background()
	const ch = "1562847268833337377"
	tests := []struct {
		name           string
		args           map[string]any
		extraSources   []string
		wantErr        bool
		wantPersistent bool
		wantNoTarget   string
	}{
		{
			name: "missing channel_id",
			args: map[string]any{"source": "flux", "target": "aerial", "event_type": "sync_success", "prompt": "ok"}, wantErr: true,
		},
		{
			name:    "non-numeric snowflake channel_id",
			args:    map[string]any{"channel_id": "bad-id", "source": "flux", "target": "aerial", "event_type": "sync_success", "prompt": "ok"},
			wantErr: true,
		},
		{name: "missing prompt", args: map[string]any{"channel_id": ch, "source": "flux", "target": "aerial", "event_type": "sync_success"}, wantErr: true},
		{
			name:    "invalid effort",
			args:    map[string]any{"channel_id": ch, "source": "flux", "target": "aerial", "event_type": "sync_success", "prompt": "ok", "effort": "extreme"},
			wantErr: true,
		},
		{
			name:    "invalid spec",
			args:    map[string]any{"channel_id": ch, "source": "unknown", "target": "aerial", "event_type": "sync_success", "prompt": "ok"},
			wantErr: true,
		},
		{
			name:    "live validation failure build not found",
			args:    map[string]any{"channel_id": ch, "source": "vanadis_build", "target": "build-not-found", "event_type": "completed", "prompt": "ok"},
			wantErr: true,
		},
		{
			name:    "live validation failure build in terminal state",
			args:    map[string]any{"channel_id": ch, "source": "vanadis_build", "target": "build-term-1", "event_type": "completed", "prompt": "ok"},
			wantErr: true,
		},
		{
			name:         "terminal race after insert deletes the inserted row",
			args:         map[string]any{"channel_id": ch, "source": "vanadis_build", "target": "build-toctou-1", "event_type": "completed", "prompt": "racing build"},
			wantErr:      true,
			wantNoTarget: "build-toctou-1",
		},
		{
			name: "success with defaults",
			args: map[string]any{"channel_id": ch, "source": "flux", "target": "aerial", "event_type": "sync_success", "prompt": "deploy ready"},
		},
		{
			name: "success with explicit fields and vanadis chunk",
			args: map[string]any{
				"channel_id": "1562847268833337378", "source": "vanadis_chunk", "target": "build-running-1-chunk-1",
				"event_type": "merged", "prompt": "chunk 1 merged", "effort": "high",
			},
		},
		{
			name: "success with extra source and persistent true",
			args: map[string]any{
				"channel_id": "1562847268833337378", "source": "camera", "target": "garage",
				"event_type": "person_arrived", "prompt": "garage person detected", "persistent": true,
			},
			extraSources: []string{"camera"}, wantPersistent: true,
		},
		{
			name: "success with thread_id fallback",
			args: map[string]any{"thread_id": "1562847268833337379", "source": "flux", "target": "aerial", "event_type": "sync_success", "prompt": "thread fallback test"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := HandleWatchEvent(ctx, db, tc.args, tc.extraSources...)
			if tc.wantErr {
				require.Error(t, err, "HandleWatchEvent()")
			} else {
				require.NoError(t, err, "HandleWatchEvent()")
			}
			if tc.wantNoTarget != "" {
				var count int
				require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM event_triggers WHERE target = $1", tc.wantNoTarget).Scan(&count), "failed to count event triggers")
				assert.Zero(t, count, "event triggers for %q, want 0 after race cleanup", tc.wantNoTarget)
			}
			if tc.wantErr {
				return
			}
			require.NotNil(t, res, "expected non-empty CallToolResult")
			require.NotEmpty(t, res.Content, "expected non-empty CallToolResult")
			txt, isTxt := res.Content[0].(*mcp.TextContent)
			if tc.wantPersistent && assert.True(t, isTxt, "expected text content, got %v", res.Content[0]) {
				assert.Contains(t, txt.Text, `"persistent":true`, "expected persistent:true in output")
			}
		})
	}
}

func seedWatchTriggers(ctx context.Context, t *testing.T, db *sql.DB, triggers ...model.EventTrigger) {
	t.Helper()
	for _, trig := range triggers {
		require.NoError(t, store.InsertEventTrigger(ctx, db, trig), "InsertEventTrigger(%s)", trig.ID)
	}
}

func TestHandleListEventWatches(t *testing.T) {
	db := openToolsTestDB(t)
	ctx := context.Background()
	seedWatchTriggers(ctx, t, db,
		model.EventTrigger{ID: "watch-list-1", ChannelID: "1562847268833337377", Source: "flux", Target: "repo-alpha", EventType: "sync_success", Prompt: "p1"},
		model.EventTrigger{ID: "watch-list-2", ChannelID: "1562847268833337378", Source: "flux", Target: "repo-alpha", EventType: "sync_success", Prompt: "p2"},
	)
	tests := []struct {
		name      string
		args      map[string]any
		wantCount int
	}{
		{"list all watches", map[string]any{}, 2},
		{"list filtered channel", map[string]any{"channel_id": "1562847268833337377"}, 1},
		{"list filtered target_id alias", map[string]any{"target_id": "1562847268833337378"}, 1},
		{"list empty channel", map[string]any{"channel_id": "999999999999999999"}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := HandleListEventWatches(ctx, db, tc.args)
			require.NoError(t, err, "HandleListEventWatches")
			require.NotNil(t, res, "expected non-empty CallToolResult")
			require.NotEmpty(t, res.Content, "expected non-empty CallToolResult")
			text, ok := res.Content[0].(*mcp.TextContent)
			require.True(t, ok, "expected *mcp.TextContent")
			var out struct {
				EventWatches []model.EventTrigger `json:"event_watches"`
				Count        int                  `json:"count"`
			}
			require.NoError(t, json.Unmarshal([]byte(text.Text), &out), "failed to unmarshal output")
			assert.Len(t, out.EventWatches, tc.wantCount, "event watches")
		})
	}
}

func TestHandleCancelEventWatch(t *testing.T) {
	db := openToolsTestDB(t)
	ctx := context.Background()
	seedWatchTriggers(ctx, t, db,
		model.EventTrigger{ID: "watch-key-1", ChannelID: "1562847268833337377", Source: "flux", Target: "example-org/repo", EventType: "sync_success", Prompt: "p1"},
		model.EventTrigger{ID: "watch-key-2", ChannelID: "1562847268833337377", Source: "flux", Target: "example-org/repo", EventType: "sync_success", Prompt: "p2"},
		model.EventTrigger{ID: "watch-key-3", ChannelID: "1562847268833337377", Source: "flux", Target: "example-org/repo", EventType: "sync_success", Prompt: "p3"},
	)
	tests := []struct {
		name    string
		args    map[string]any
		wantErr bool
	}{
		{"missing watch_id", map[string]any{}, true},
		{"non-existent watch_id", map[string]any{"watch_id": "not-found-id"}, true},
		{"cancel via watch_id", map[string]any{"watch_id": "watch-key-1"}, false},
		{"cancel via id alias", map[string]any{"id": "watch-key-2"}, false},
		{"cancel via schedule_id alias", map[string]any{"schedule_id": "watch-key-3"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := HandleCancelEventWatch(ctx, db, tc.args)
			if tc.wantErr {
				require.Error(t, err, "HandleCancelEventWatch")
				return
			}
			require.NoError(t, err, "HandleCancelEventWatch")
			require.NotNil(t, res, "expected non-empty CallToolResult")
			require.NotEmpty(t, res.Content, "expected non-empty CallToolResult")
		})
	}
}

func TestArgs_ToMap_Table(t *testing.T) {
	t.Parallel()
	enabled := true
	persistent := true
	silent := true
	tests := []struct {
		name string
		got  map[string]any
		want map[string]any
	}{
		{
			"schedule heartbeat full",
			ScheduleHeartbeatArgs{ChannelID: "ch", TargetID: "t", TitlePrefix: "T", CronExpression: "0 * * * *", CronExpr: "*/5 * * * *", Prompt: "p", Timezone: "UTC", Effort: "high"}.ToMap(),
			map[string]any{"channel_id": "ch", "target_id": "t", "title_prefix": "T", "cron_expression": "0 * * * *", "cron_expr": "*/5 * * * *", "prompt": "p", "timezone": "UTC", "effort": "high"},
		},
		{"schedule heartbeat empty", ScheduleHeartbeatArgs{}.ToMap(), map[string]any{}},
		{
			"update heartbeat full",
			UpdateHeartbeatArgs{ScheduleID: "s", ID: "i", ChannelID: "ch", TargetID: "t", CronExpression: "0 * * * *", CronExpr: "*/5 * * * *", Prompt: "p", TitlePrefix: "T", Timezone: "UTC", Effort: "low", Enabled: &enabled}.ToMap(),
			map[string]any{"schedule_id": "s", "id": "i", "channel_id": "ch", "target_id": "t", "cron_expression": "0 * * * *", "cron_expr": "*/5 * * * *", "prompt": "p", "title_prefix": "T", "timezone": "UTC", "effort": "low", "enabled": true},
		},
		{"update heartbeat empty", UpdateHeartbeatArgs{}.ToMap(), map[string]any{}},
		{
			"watch event full",
			WatchEventArgs{ChannelID: "ch", TargetID: "t", ThreadID: "th", Source: "flux", Target: "aerial", EventType: "sync_success", Matchers: []model.EventMatcher{{Source: "bsky", Target: "main", EventType: "mention"}}, Prompt: "p", Effort: "high", Persistent: &persistent, Silent: &silent}.ToMap(),
			map[string]any{"channel_id": "ch", "target_id": "t", "thread_id": "th", "source": "flux", "target": "aerial", "event_type": "sync_success", "matchers": []model.EventMatcher{{Source: "bsky", Target: "main", EventType: "mention"}}, "prompt": "p", "effort": "high", "persistent": true, "silent": true},
		},
		{"watch event empty", WatchEventArgs{}.ToMap(), map[string]any{}},
		{
			"update event watch full",
			UpdateEventWatchArgs{WatchID: "w", ID: "i", ScheduleID: "s", ChannelID: "ch", TargetID: "t", ThreadID: "th", Source: "flux", Target: "aerial", EventType: "sync_success", Matchers: []model.EventMatcher{{Source: "x", Target: "main", EventType: "dm"}}, Prompt: "p", Effort: "low", Persistent: &persistent, Silent: &silent}.ToMap(),
			map[string]any{"watch_id": "w", "id": "i", "schedule_id": "s", "channel_id": "ch", "target_id": "t", "thread_id": "th", "source": "flux", "target": "aerial", "event_type": "sync_success", "matchers": []model.EventMatcher{{Source: "x", Target: "main", EventType: "dm"}}, "prompt": "p", "effort": "low", "persistent": true, "silent": true},
		},
		{"update event watch empty", UpdateEventWatchArgs{}.ToMap(), map[string]any{}},
		{
			"list watches channel filter",
			ListEventWatchesArgs{ChannelID: "ch", TargetID: "t"}.ToMap(),
			map[string]any{"channel_id": "ch", "target_id": "t"},
		},
		{"list watches empty", ListEventWatchesArgs{}.ToMap(), map[string]any{}},
		{
			"cancel watch aliases",
			CancelEventWatchArgs{WatchID: "w", ID: "i", ScheduleID: "s"}.ToMap(),
			map[string]any{"watch_id": "w", "id": "i", "schedule_id": "s"},
		},
		{"cancel watch empty", CancelEventWatchArgs{}.ToMap(), map[string]any{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Len(t, tc.got, len(tc.want), "ToMap() = %v", tc.got)
			for k, want := range tc.want {
				assert.Equal(t, want, tc.got[k], "ToMap()[%q]", k)
			}
		})
	}
}

func TestEventWatchTools_MultiMatchersAndUpdate(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()

	// Reject ambiguous combination of matchers and scalar fields.
	_, err := HandleWatchEvent(ctx, db, map[string]any{
		"channel_id": "1562847268833337377",
		"source":     "bsky",
		"target":     "main",
		"event_type": "mention",
		"matchers": []any{
			map[string]any{"source": "x", "target": "main", "event_type": "reply"},
		},
		"prompt": "Ambiguous",
	})
	require.ErrorContains(t, err, "not both")

	// Register multi-matcher watch_event with deduplication.
	res, err := HandleWatchEvent(ctx, db, map[string]any{
		"channel_id": "1562847268833337377",
		"matchers": []any{
			map[string]any{"source": "bsky", "target": "main", "event_type": "mention"},
			map[string]any{"source": "X", "target": "main", "event_type": "REPLY"},
			map[string]any{"source": "BSKY", "target": "main", "event_type": "MENTION"},
		},
		"prompt":     "Social watch",
		"persistent": true,
		"silent":     true,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	var created map[string]any
	createdText, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.NoError(t, json.Unmarshal([]byte(createdText.Text), &created))
	watchID, _ := created["watch_id"].(string)
	require.NotEmpty(t, watchID)
	assert.Equal(t, "bsky", created["source"])
	assert.Equal(t, "main", created["target"])
	assert.Equal(t, "mention", created["event_type"])
	assert.Equal(t, true, created["silent"])

	// Toggle silent off via HandleUpdateEventWatch.
	silentUpdRes, err := HandleUpdateEventWatch(ctx, db, map[string]any{
		"watch_id": watchID,
		"silent":   false,
	})
	require.NoError(t, err)
	require.NotNil(t, silentUpdRes)
	var silentUpdated map[string]any
	silentUpdText, ok := silentUpdRes.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.NoError(t, json.Unmarshal([]byte(silentUpdText.Text), &silentUpdated))
	assert.Equal(t, false, silentUpdated["silent"])

	// Update in-place: prompt, effort, channel_id, persistent, and matchers.
	updRes, err := HandleUpdateEventWatch(ctx, db, map[string]any{
		"watch_id":   watchID,
		"channel_id": "1562847268833337378",
		"prompt":     "Updated social watch",
		"effort":     "high",
		"persistent": false,
		"matchers": []model.EventMatcher{
			{Source: "x", Target: "main", EventType: "dm"},
			{Source: "bsky", Target: "main", EventType: "dm"},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, updRes)

	stored, err := store.GetEventTrigger(ctx, db, watchID)
	require.NoError(t, err)
	assert.Equal(t, "1562847268833337378", stored.ChannelID)
	assert.Equal(t, "Updated social watch", stored.Prompt)
	assert.Equal(t, "high", stored.Effort)
	assert.False(t, stored.Persistent)
	assert.Equal(t, "x", stored.Source)
	assert.Equal(t, []model.EventMatcher{
		{Source: "x", Target: "main", EventType: "dm"},
		{Source: "bsky", Target: "main", EventType: "dm"},
	}, stored.Matchers)

	// Validation errors on update_event_watch.
	_, err = HandleUpdateEventWatch(ctx, db, map[string]any{})
	require.ErrorContains(t, err, "'watch_id' is required")

	_, err = HandleUpdateEventWatch(ctx, db, map[string]any{"watch_id": watchID, "channel_id": "not-a-snowflake"})
	require.ErrorContains(t, err, "numeric snowflake")

	_, err = HandleUpdateEventWatch(ctx, db, map[string]any{"watch_id": watchID, "effort": "invalid"})
	require.Error(t, err)

	_, err = HandleUpdateEventWatch(ctx, db, map[string]any{"watch_id": "non-existent", "prompt": "x"})
	require.Error(t, err)
}

func TestHeartbeatTools_HandleScheduleHeartbeat(t *testing.T) {
	db := openToolsTestDB(t)
	ctx := context.Background()

	tests := []struct {
		name      string
		defaultTZ string
		args      map[string]any
		wantErr   bool
	}{
		{name: "missing channel_id", defaultTZ: "UTC", args: map[string]any{"cron_expr": "0 * * * *", "prompt": "check"}, wantErr: true},
		{
			name:      "non-numeric snowflake channel_id",
			defaultTZ: "UTC",
			args:      map[string]any{"channel_id": "invalid-snowflake", "cron_expr": "0 * * * *", "prompt": "check"},
			wantErr:   true,
		},
		{name: "missing cron_expr", defaultTZ: "UTC", args: map[string]any{"channel_id": "1562847268833337377", "prompt": "check"}, wantErr: true},
		{
			name:      "invalid cron_expr",
			defaultTZ: "UTC",
			args:      map[string]any{"channel_id": "1562847268833337377", "cron_expr": "not-a-cron", "prompt": "check"},
			wantErr:   true,
		},
		{name: "missing prompt", defaultTZ: "UTC", args: map[string]any{"channel_id": "1562847268833337377", "cron_expr": "0 * * * *"}, wantErr: true},
		{
			name:      "invalid effort",
			defaultTZ: "UTC",
			args:      map[string]any{"channel_id": "1562847268833337377", "cron_expr": "0 * * * *", "prompt": "check", "effort": "ultra"},
			wantErr:   true,
		},
		{
			name:      "success with defaults",
			defaultTZ: "UTC",
			args:      map[string]any{"channel_id": "1562847268833337377", "cron_expr": "0 0 * * *", "prompt": "Monitor system health"},
			wantErr:   false,
		},
		{
			name:      "success with explicit fields",
			defaultTZ: "America/Los_Angeles",
			args: map[string]any{
				"channel_id":   "1562847268833337378",
				"cron_expr":    "*/10 * * * *",
				"prompt":       "Check memory leaks",
				"title_prefix": "Memory Alert",
				"timezone":     "UTC",
				"effort":       "high",
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := HandleScheduleHeartbeat(ctx, db, tc.defaultTZ, tc.args)
			if tc.wantErr {
				require.Error(t, err, "HandleScheduleHeartbeat()")
			} else {
				require.NoError(t, err, "HandleScheduleHeartbeat()")
				require.NotNil(t, res, "expected non-empty CallToolResult content")
				require.NotEmpty(t, res.Content, "expected non-empty CallToolResult content")
				textContent, ok := res.Content[0].(*mcp.TextContent)
				require.True(t, ok, "expected TextContent, got %+v", res.Content[0])
				require.NotEmpty(t, textContent.Text, "expected TextContent, got %+v", res.Content[0])
			}
		})
	}
}

func TestHeartbeatTools_HandleUpdateHeartbeat(t *testing.T) {
	db := openToolsTestDB(t)
	ctx := context.Background()

	// Seed an existing heartbeat
	seedRes, err := HandleScheduleHeartbeat(ctx, db, "UTC", map[string]any{
		"channel_id": "1562847268833337377",
		"cron_expr":  "0 0 * * *",
		"prompt":     "Original Prompt",
		"effort":     "low",
	})
	require.NoError(t, err, "failed to seed heartbeat")
	var seedMap map[string]any
	tc, ok := seedRes.Content[0].(*mcp.TextContent)
	require.True(t, ok, "seed result content is %T, want *mcp.TextContent", seedRes.Content[0])
	require.NoError(t, json.Unmarshal([]byte(tc.Text), &seedMap), "unmarshal seed map")
	hbID, ok := seedMap["schedule_id"].(string)
	require.True(t, ok, "schedule_id is %T, want string", seedMap["schedule_id"])

	// Seed a heartbeat with a stored cron expression that no longer parses,
	// bypassing tool validation via direct insert.
	badCronHB := model.CronSchedule{ID: "hb-bad-cron", TargetID: "1562847268833337377", CronExpr: "bad cron", Prompt: "p", Timezone: "UTC", Effort: "low", NextRunAt: time.Now().UTC(), Enabled: true, Silent: true, CreatedAt: time.Now().UTC()}
	require.NoError(t, store.InsertCronSchedule(ctx, db, badCronHB), "failed to seed bad-cron heartbeat")

	tests := []struct {
		name    string
		args    map[string]any
		wantErr bool
	}{
		{name: "missing id", args: map[string]any{"prompt": "new prompt"}, wantErr: true},
		{name: "not found id", args: map[string]any{"id": "missing-uuid", "prompt": "new"}, wantErr: true},
		{name: "invalid channel snowflake", args: map[string]any{"id": hbID, "channel_id": "abc"}, wantErr: true},
		{name: "invalid cron_expr", args: map[string]any{"id": hbID, "cron_expr": "bad cron"}, wantErr: true},
		{name: "invalid timezone", args: map[string]any{"id": hbID, "timezone": "Invalid/Zone"}, wantErr: true},
		{name: "invalid effort", args: map[string]any{"id": hbID, "effort": "extreme"}, wantErr: true},
		{name: "recompute fails on stored invalid cron", args: map[string]any{"id": "hb-bad-cron", "timezone": "UTC"}, wantErr: true},
		{
			name: "valid full update",
			args: map[string]any{
				"id":           hbID,
				"channel_id":   "1562847268833337999",
				"cron_expr":    "*/30 * * * *",
				"prompt":       "Updated Prompt",
				"title_prefix": "New Prefix",
				"timezone":     "America/New_York",
				"effort":       "medium",
				"enabled":      true,
			},
			wantErr: false,
		},
		{
			name: "disable heartbeat",
			args: map[string]any{
				"id":      hbID,
				"enabled": false,
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := HandleUpdateHeartbeat(ctx, db, tc.args)
			if tc.wantErr {
				require.Error(t, err, "HandleUpdateHeartbeat()")
			} else {
				require.NoError(t, err, "HandleUpdateHeartbeat()")
				require.NotNil(t, res, "expected non-empty CallToolResult content")
				require.NotEmpty(t, res.Content, "expected non-empty CallToolResult content")
			}
		})
	}
}

func TestHeartbeatTools_RestateArming(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := context.Background()

	var captured []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = append(captured, r.URL.Path+" key="+r.Header.Get("Idempotency-Key"))
		// A failed arm or cancel is only logged; every tool call still succeeds.
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	// 1. Create heartbeat with restateIngressURL
	res, err := HandleScheduleHeartbeat(ctx, db, "UTC", map[string]any{
		"channel_id": "1562847268833337999",
		"cron_expr":  "*/15 * * * *",
		"prompt":     "Check heartbeat restate",
	}, srv.URL)
	require.NoError(t, err, "HandleScheduleHeartbeat")
	require.NotNil(t, res, "HandleScheduleHeartbeat result")

	var parsed map[string]any
	txtContent, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "expected *mcp.TextContent")
	require.NoError(t, json.Unmarshal([]byte(txtContent.Text), &parsed), "unmarshal text content")
	hbID, ok := parsed["schedule_id"].(string)
	require.True(t, ok, "expected schedule_id to be string")
	nextRunAt, ok := parsed["next_run_at"].(string)
	require.True(t, ok, "expected next_run_at to be string")

	// 2. Update heartbeat enabled=true with restateIngressURL
	_, err = HandleUpdateHeartbeat(ctx, db, map[string]any{
		"id":      hbID,
		"prompt":  "Updated heartbeat",
		"enabled": true,
	}, srv.URL)
	require.NoError(t, err, "HandleUpdateHeartbeat")

	// 3. Update heartbeat enabled=false with restateIngressURL
	_, err = HandleUpdateHeartbeat(ctx, db, map[string]any{
		"id":      hbID,
		"enabled": false,
	}, srv.URL)
	require.NoError(t, err, "HandleUpdateHeartbeat")

	tick := utcTick(t, nextRunAt)
	want := []string{
		"/HaroSchedule/" + hbID + "/Arm/send key=haro:arm:heartbeat:" + hbID + ":" + tick,
		"/HaroSchedule/" + hbID + "/Arm/send key=haro:arm:heartbeat:" + hbID + ":" + tick,
		"/HaroSchedule/" + hbID + "/Cancel/send key=haro:cancel:" + hbID + ":" + tick,
	}
	assert.Equal(t, strings.Join(want, "\n"), strings.Join(captured, "\n"), "ingress requests")
}

func TestHeartbeatTools_HandleUpdateHeartbeat_RejectsNonSilentCron(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()

	err := store.InsertCronSchedule(ctx, db, model.CronSchedule{
		ID:          "cron-normal-1",
		TargetID:    "1562847268833337999",
		TitlePrefix: "Daily",
		CronExpr:    "0 9 * * *",
		Prompt:      "original prompt",
		Timezone:    "UTC",
		NextRunAt:   time.Now().UTC().Add(time.Hour),
		Enabled:     true,
		Effort:      model.EffortMedium,
		Silent:      false,
	})
	require.NoError(t, err)

	_, err = HandleUpdateHeartbeat(ctx, db, map[string]any{
		"id":     "cron-normal-1",
		"prompt": "hijacked prompt",
	})
	require.ErrorContains(t, err, `heartbeat schedule "cron-normal-1" not found`)

	got, err := store.GetCronSchedule(ctx, db, "cron-normal-1")
	require.NoError(t, err)
	assert.False(t, got.Silent)
	assert.Equal(t, "original prompt", got.Prompt)
}
