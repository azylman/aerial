package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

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

func TestWatchEvent(t *testing.T) {
	newWatchVanadisServer(t)
	db := openToolsTestDB(t)
	ctx := context.Background()
	const ch = "1562847268833337377"
	trueVal := true

	tests := []struct {
		name           string
		args           WatchEventArgs
		extraSources   []string
		wantErr        bool
		wantPersistent bool
		wantNoTarget   string
	}{
		{
			name:    "missing channel_id",
			args:    WatchEventArgs{Source: "flux", Target: "aerial", EventType: "sync_success", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:    "non-numeric snowflake channel_id",
			args:    WatchEventArgs{ChannelID: "bad-id", Source: "flux", Target: "aerial", EventType: "sync_success", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:    "missing prompt",
			args:    WatchEventArgs{ChannelID: ch, Source: "flux", Target: "aerial", EventType: "sync_success"},
			wantErr: true,
		},
		{
			name:    "invalid effort",
			args:    WatchEventArgs{ChannelID: ch, Source: "flux", Target: "aerial", EventType: "sync_success", Prompt: "ok", Effort: "extreme"},
			wantErr: true,
		},
		{
			name: "hindsight valid",
			args: WatchEventArgs{ChannelID: ch, Source: "hindsight", Target: "aerial:active-projects", EventType: "mental_model.refreshed", Prompt: "ok"},
		},
		{
			name:    "hindsight invalid event type",
			args:    WatchEventArgs{ChannelID: ch, Source: "hindsight", Target: "aerial", EventType: "bogus", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:    "invalid spec",
			args:    WatchEventArgs{ChannelID: ch, Source: "unknown", Target: "aerial", EventType: "sync_success", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:    "live validation failure build not found",
			args:    WatchEventArgs{ChannelID: ch, Source: "vanadis_build", Target: "build-not-found", EventType: "completed", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:    "live validation failure build in terminal state",
			args:    WatchEventArgs{ChannelID: ch, Source: "vanadis_build", Target: "build-term-1", EventType: "completed", Prompt: "ok"},
			wantErr: true,
		},
		{
			name:         "terminal race after insert deletes the inserted row",
			args:         WatchEventArgs{ChannelID: ch, Source: "vanadis_build", Target: "build-toctou-1", EventType: "completed", Prompt: "racing build"},
			wantErr:      true,
			wantNoTarget: "build-toctou-1",
		},
		{
			name: "success with defaults",
			args: WatchEventArgs{ChannelID: ch, Source: "flux", Target: "aerial", EventType: "sync_success", Prompt: "deploy ready"},
		},
		{
			name: "success with explicit fields and vanadis chunk",
			args: WatchEventArgs{
				ChannelID: "1562847268833337378", Source: "vanadis_chunk", Target: "build-running-1-chunk-1",
				EventType: "merged", Prompt: "chunk 1 merged", Effort: "high",
			},
		},
		{
			name: "success with extra source and persistent true",
			args: WatchEventArgs{
				ChannelID: "1562847268833337378", Source: "camera", Target: "garage",
				EventType: "person_arrived", Prompt: "garage person detected", Persistent: &trueVal,
			},
			extraSources:   []string{"camera"},
			wantPersistent: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewToolHandler(&config.Config{Timezone: "UTC", ExtraEventSources: tc.extraSources}, db)
			out, err := h.WatchEvent(ctx, tc.args)
			if tc.wantErr {
				require.Error(t, err, "WatchEvent()")
			} else {
				require.NoError(t, err, "WatchEvent()")
			}
			if tc.wantNoTarget != "" {
				var count int
				require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM event_triggers WHERE target = $1", tc.wantNoTarget).Scan(&count))
				assert.Zero(t, count, "event triggers for %q, want 0 after race cleanup", tc.wantNoTarget)
			}
			if tc.wantErr {
				return
			}
			assert.Equal(t, model.StatusSuccess, out.Status)
			assert.NotEmpty(t, out.WatchID)
			if tc.wantPersistent {
				assert.True(t, out.Persistent)
			}
		})
	}
}

func TestEventWatchTools_MultiMatchersAndUpdate(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)

	trueVal := true
	falseVal := false

	// Reject ambiguous combination of matchers and scalar fields.
	_, err := h.WatchEvent(ctx, WatchEventArgs{
		ChannelID: "1562847268833337377",
		Source:    "bsky",
		Target:    "main",
		EventType: "mention",
		Matchers: []model.EventMatcher{
			{Source: "x", Target: "main", EventType: "reply"},
		},
		Prompt: "Ambiguous",
	})
	require.ErrorContains(t, err, "not both")

	// Register multi-matcher watch_event with deduplication.
	created, err := h.WatchEvent(ctx, WatchEventArgs{
		ChannelID: "1562847268833337377",
		Matchers: []model.EventMatcher{
			{Source: "bsky", Target: "main", EventType: "mention"},
			{Source: "X", Target: "main", EventType: "REPLY"},
			{Source: "BSKY", Target: "main", EventType: "MENTION"},
		},
		Prompt:     "Social watch",
		Persistent: &trueVal,
		Silent:     &trueVal,
	})
	require.NoError(t, err)
	require.NotEmpty(t, created.WatchID)
	assert.Equal(t, "bsky", created.Source)
	assert.Equal(t, "main", created.Target)
	assert.Equal(t, "mention", created.EventType)
	assert.True(t, created.Silent)

	// Verify GetSchedule and ListSchedules include the event watch.
	got, err := h.GetSchedule(ctx, GetScheduleArgs{ScheduleID: created.WatchID})
	require.NoError(t, err)
	assert.Equal(t, model.ScheduleTypeEventWatch, got.Type)
	require.NotNil(t, got.EventWatch)
	assert.Equal(t, "Social watch", got.EventWatch.Prompt)

	listed, err := h.ListSchedules(ctx, ListSchedulesArgs{Type: model.ScheduleTypeEventWatch})
	require.NoError(t, err)
	require.Len(t, listed.EventWatches, 1)
	assert.Empty(t, listed.EventWatches[0].Prompt)
	assert.Contains(t, listed.Summary, "[EVENT_WATCH]")

	// Toggle silent off via UpdateEventWatch.
	silentUpd, err := h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID: created.WatchID,
		Silent:  &falseVal,
	})
	require.NoError(t, err)
	assert.False(t, silentUpd.Silent)

	// Update in-place: prompt, effort, channel_id, persistent, and matchers.
	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:    created.WatchID,
		ChannelID:  "1562847268833337378",
		Prompt:     "Updated social watch",
		Effort:     "high",
		Persistent: &falseVal,
		Matchers: []model.EventMatcher{
			{Source: "x", Target: "main", EventType: "dm"},
			{Source: "bsky", Target: "main", EventType: "dm"},
		},
	})
	require.NoError(t, err)

	stored, err := store.GetEventTrigger(ctx, db, created.WatchID)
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
	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{})
	require.ErrorContains(t, err, "'watch_id' is required")

	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{WatchID: created.WatchID, ChannelID: "not-a-snowflake"})
	require.ErrorContains(t, err, "numeric snowflake")

	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{WatchID: created.WatchID, Effort: "invalid"})
	require.Error(t, err)

	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{WatchID: "non-existent", Prompt: "x"})
	require.Error(t, err)
}

func TestScheduleRecurring_SilentAndUpdate(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)

	// Silent recurring schedule defaults effort to "low".
	out, err := h.ScheduleRecurring(ctx, ScheduleRecurringArgs{
		ChannelID:      "1562847268833337377",
		CronExpression: "*/15 * * * *",
		Prompt:         "Monitor disk usage",
		TitlePrefix:    "Disk Alert",
		Silent:         true,
	})
	require.NoError(t, err)
	assert.Equal(t, model.EffortLow, out.Effort)
	assert.True(t, out.Silent)

	// Update enabled and silent flags via UpdateCronSchedule.
	enabledFalse := false
	silentFalse := false
	_, err = h.UpdateCronSchedule(ctx, UpdateCronScheduleArgs{
		ScheduleID: out.ScheduleID,
		Enabled:    &enabledFalse,
		Silent:     &silentFalse,
	})
	require.NoError(t, err)

	got, err := store.GetCronSchedule(ctx, db, out.ScheduleID)
	require.NoError(t, err)
	assert.False(t, got.Enabled)
	assert.False(t, got.Silent)

	// Backdate next_run_at while disabled, then re-enable and verify next_run_at refreshes into the future.
	stale := time.Now().UTC().Add(-2 * time.Hour)
	require.NoError(t, store.AdvanceCronNextRun(ctx, db, out.ScheduleID, stale))
	enabledTrue := true
	reEnabled, err := h.UpdateCronSchedule(ctx, UpdateCronScheduleArgs{
		ScheduleID: out.ScheduleID,
		Enabled:    &enabledTrue,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, reEnabled.NextRunAt)

	got, err = store.GetCronSchedule(ctx, db, out.ScheduleID)
	require.NoError(t, err)
	assert.True(t, got.Enabled)
	assert.True(t, got.NextRunAt.After(time.Now().UTC()), "expected next_run_at in the future, got %s", got.NextRunAt)
}

func TestUpdateEventWatch_ScalarFallbackAndClosedDBList(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)

	// Nil ToolHandler extraEventSources returns nil.
	var nilHandler *ToolHandler
	assert.Nil(t, nilHandler.extraEventSources())

	// Seed an event watch and update individual scalar fields (exercises fallback branches in resolveWatchMatchers).
	created, err := h.WatchEvent(ctx, WatchEventArgs{
		ChannelID: "1562847268833337377",
		Source:    "flux",
		Target:    "aerial",
		EventType: "sync_success",
		Prompt:    "initial",
	})
	require.NoError(t, err)

	upd, err := h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID: created.WatchID,
		Target:  "azylman/aerial-config",
	})
	require.NoError(t, err)
	assert.Equal(t, "flux", upd.Source)
	assert.Equal(t, "azylman/aerial-config", upd.Target)
	assert.Equal(t, "sync_success", upd.EventType)

	upd2, err := h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:   created.WatchID,
		EventType: "sync_failed",
	})
	require.NoError(t, err)
	assert.Equal(t, "sync_failed", upd2.EventType)

	// Invalid matchers in UpdateEventWatch.
	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:  created.WatchID,
		Matchers: []model.EventMatcher{{Source: "invalid", Target: "x", EventType: "y"}},
	})
	require.Error(t, err)

	// ListSchedules with closed DB on event_watch filter exercises error branch.
	require.NoError(t, db.Close())
	_, err = h.ListSchedules(ctx, ListSchedulesArgs{Type: model.ScheduleTypeEventWatch})
	require.Error(t, err)
}

func TestEventWatchTools_ToolProfile(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	ctx := t.Context()
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	trueVal := true

	// Reject invalid tool_profile on creation.
	_, err := h.WatchEvent(ctx, WatchEventArgs{
		ChannelID:   "1562847268833337377",
		Source:      "x",
		Target:      "main",
		EventType:   "mention",
		Prompt:      "triage",
		ToolProfile: "InvalidProfile!",
	})
	require.ErrorContains(t, err, "invalid tool_profile")

	// Create watch with valid tool_profile.
	created, err := h.WatchEvent(ctx, WatchEventArgs{
		ChannelID:   "1562847268833337377",
		Source:      "x",
		Target:      "main",
		EventType:   "mention",
		Prompt:      "triage",
		Silent:      &trueVal,
		ToolProfile: "readonly_social",
	})
	require.NoError(t, err)
	assert.Equal(t, "readonly_social", created.ToolProfile)

	// Reject invalid tool_profile on update.
	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:     created.WatchID,
		ToolProfile: "-bad",
	})
	require.ErrorContains(t, err, "invalid tool_profile")

	// Update watch without tool_profile preserves existing profile.
	preserved, err := h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID: created.WatchID,
		Prompt:  "triage updated",
	})
	require.NoError(t, err)
	assert.Equal(t, "readonly_social", preserved.ToolProfile)

	// Update watch with new valid tool_profile.
	updated, err := h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:     created.WatchID,
		ToolProfile: "readonly_x",
	})
	require.NoError(t, err)
	assert.Equal(t, "readonly_x", updated.ToolProfile)

	stored, err := store.GetEventTrigger(ctx, db, created.WatchID)
	require.NoError(t, err)
	assert.Equal(t, "readonly_x", stored.ToolProfile)
}
