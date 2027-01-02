package tools

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/testutil"
)

func TestToolHandler_ProactivePreferences(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	ctx := t.Context()

	upRes, err := h.UpsertProactivePreference(ctx, UpsertProactivePreferenceArgs{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Batch non-urgent alerts",
		Source:   model.SourceUserExplicit,
	})
	require.NoError(t, err)
	assert.Equal(t, "created", upRes.Status)
	assert.Positive(t, upRes.Preference.ID)

	// dream_inferred cannot overwrite user_explicit.
	inactive := false
	skipRes, err := h.UpsertProactivePreference(ctx, UpsertProactivePreferenceArgs{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Batch non-urgent alerts",
		Source:   model.SourceDreamInferred,
		Active:   &inactive,
	})
	require.NoError(t, err)
	assert.Equal(t, "skipped", skipRes.Status)
	assert.Contains(t, skipRes.Message, "preserved")

	listRes, err := h.ListProactivePreferences(ctx, ListProactivePreferencesArgs{
		Agent: "aerial",
		Scope: "global",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, listRes.Count)
	assert.Equal(t, upRes.Preference.ID, listRes.Preferences[0].ID)

	delRes, err := h.DeleteProactivePreference(ctx, DeleteProactivePreferenceArgs{
		Agent: "aerial",
		ID:    upRes.Preference.ID,
	})
	require.NoError(t, err)
	assert.Equal(t, model.StatusSuccess, delRes.Status)

	_, err = h.DeleteProactivePreference(ctx, DeleteProactivePreferenceArgs{
		Agent: "aerial",
		ID:    upRes.Preference.ID,
	})
	require.Error(t, err)
}

func TestToolHandler_SetWatchStateAndUpdate(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	ctx := t.Context()

	cron := model.CronSchedule{
		ID:        "cron-tool-ws",
		Agent:     "aerial",
		TargetID:  "123456789012345678",
		CronExpr:  "0 * * * *",
		Prompt:    "Check",
		Timezone:  "UTC",
		NextRunAt: time.Now().UTC().Add(time.Hour),
		Enabled:   true,
	}
	_, _, err := store.InsertOrGetCronSchedule(ctx, db, cron)
	require.NoError(t, err)

	out, err := h.SetWatchState(ctx, SetWatchStateArgs{
		ScheduleID: cron.ID,
		WatchState: map[string]any{"step": 1},
	})
	require.NoError(t, err)
	assert.Equal(t, model.ScheduleTypeCron, out.ScheduleType)

	_, err = h.UpdateCronSchedule(ctx, UpdateCronScheduleArgs{
		ScheduleID: cron.ID,
		WatchState: map[string]any{"step": 2},
	})
	require.NoError(t, err)

	gotCron, err := store.GetCronSchedule(ctx, db, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"step": json.Number("2")}, gotCron.WatchState)

	trig := model.EventTrigger{
		ID:         "watch-tool-ws",
		Agent:      "aerial",
		ChannelID:  "123456789012345678",
		Source:     "github",
		Target:     "azylman/aerial",
		EventType:  "pr_merged",
		Prompt:     "Notify",
		Effort:     "low",
		Persistent: true,
	}
	require.NoError(t, store.InsertEventTrigger(ctx, db, trig))

	wOut, err := h.SetWatchState(ctx, SetWatchStateArgs{
		ScheduleID: trig.ID,
		WatchState: map[string]any{"last_sha": "abc"},
	})
	require.NoError(t, err)
	assert.Equal(t, model.ScheduleTypeEventWatch, wOut.ScheduleType)

	_, err = h.UpdateEventWatch(ctx, UpdateEventWatchArgs{
		WatchID:    trig.ID,
		WatchState: map[string]any{"last_sha": "def"},
	})
	require.NoError(t, err)

	gotTrig, err := store.GetEventTrigger(ctx, db, trig.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"last_sha": "def"}, gotTrig.WatchState)

	_, err = h.SetWatchState(ctx, SetWatchStateArgs{ScheduleID: ""})
	require.Error(t, err)

	_, err = h.SetWatchState(ctx, SetWatchStateArgs{ScheduleID: "nonexistent", WatchState: map[string]any{}})
	require.Error(t, err)

	closedH := NewToolHandler(&config.Config{Timezone: "UTC"}, testutil.NewClosedDB(t))
	_, err = closedH.ListProactivePreferences(ctx, ListProactivePreferencesArgs{})
	require.Error(t, err)
	_, err = closedH.UpsertProactivePreference(ctx, UpsertProactivePreferenceArgs{RuleText: "x"})
	require.Error(t, err)
	_, err = closedH.DeleteProactivePreference(ctx, DeleteProactivePreferenceArgs{ID: 1})
	require.Error(t, err)
	_, err = closedH.SetWatchState(ctx, SetWatchStateArgs{ScheduleID: "x", WatchState: map[string]any{"a": 1}})
	require.Error(t, err)
}
