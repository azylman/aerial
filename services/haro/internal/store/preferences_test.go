package store

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
)

func openPrefTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := OpenDB(t.Context(), &config.Config{DatabaseURL: pgtest.NewDSN(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestProactivePreferences_CRUDAndGuardrail(t *testing.T) {
	t.Parallel()
	db := openPrefTestDB(t)
	ctx := t.Context()

	// Create user_explicit preference.
	created, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Never ping between 11pm and 7am",
		Source:   model.SourceUserExplicit,
		Active:   true,
	})
	require.NoError(t, err)
	assert.Equal(t, "created", created.Status)
	assert.Positive(t, created.Preference.ID)
	assert.Equal(t, model.SourceUserExplicit, created.Preference.Source)
	assert.True(t, created.Preference.Active)

	// Guardrail: dream_inferred MUST NEVER overwrite or deactivate user_explicit.
	skipped, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "never ping between 11pm and 7am",
		Source:   model.SourceDreamInferred,
		Active:   false,
	})
	require.NoError(t, err)
	assert.Equal(t, "skipped", skipped.Status)
	assert.Equal(t, created.Preference.ID, skipped.Preference.ID)
	assert.Equal(t, model.SourceUserExplicit, skipped.Preference.Source)
	assert.True(t, skipped.Preference.Active)

	// dream_inferred by ID also skipped.
	skippedByID, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{
		ID:       created.Preference.ID,
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Changed by dream",
		Source:   model.SourceDreamInferred,
		Active:   false,
	})
	require.NoError(t, err)
	assert.Equal(t, "skipped", skippedByID.Status)
	assert.Equal(t, "Never ping between 11pm and 7am", skippedByID.Preference.RuleText)

	// user_explicit CAN update user_explicit.
	updated, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{
		ID:       created.Preference.ID,
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Never ping between 10pm and 7am",
		Source:   model.SourceUserExplicit,
		Active:   true,
	})
	require.NoError(t, err)
	assert.Equal(t, "updated", updated.Status)
	assert.Equal(t, "Never ping between 10pm and 7am", updated.Preference.RuleText)

	// Add a scoped dream_inferred preference.
	scoped, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "sched-1",
		RuleText: "Summarize weather in one sentence",
		Source:   model.SourceDreamInferred,
		Active:   true,
	})
	require.NoError(t, err)
	assert.Equal(t, "created", scoped.Status)

	// List all active preferences for aerial.
	all, err := ListProactivePreferences(ctx, db, "aerial")
	require.NoError(t, err)
	require.Len(t, all, 2)

	// List filtered by scopes.
	filtered, err := ListProactivePreferences(ctx, db, "aerial", "sched-1")
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, scoped.Preference.ID, filtered[0].ID)

	// Delete preference.
	deleted, err := DeleteProactivePreference(ctx, db, "aerial", scoped.Preference.ID)
	require.NoError(t, err)
	assert.True(t, deleted)

	deletedAgain, err := DeleteProactivePreference(ctx, db, "aerial", scoped.Preference.ID)
	require.NoError(t, err)
	assert.False(t, deletedAgain)
}

func TestProactivePreferences_ValidationErrors(t *testing.T) {
	t.Parallel()
	db := openPrefTestDB(t)
	ctx := t.Context()

	_, err := UpsertProactivePreference(ctx, db, model.ProactivePreference{RuleText: "   "})
	require.Error(t, err)

	_, err = UpsertProactivePreference(ctx, db, model.ProactivePreference{RuleText: "ok", Source: "invalid"})
	require.Error(t, err)

	_, err = DeleteProactivePreference(ctx, db, "aerial", 0)
	require.Error(t, err)

	_, err = ListProactivePreferences(ctx, nil, "aerial")
	require.Error(t, err)

	_, err = UpsertProactivePreference(ctx, nil, model.ProactivePreference{RuleText: "ok"})
	require.Error(t, err)

	_, err = DeleteProactivePreference(ctx, nil, "aerial", 1)
	require.Error(t, err)

	err = UpdateCronWatchState(ctx, db, "", map[string]any{})
	require.Error(t, err)

	err = UpdateEventWatchState(ctx, db, "", map[string]any{})
	require.Error(t, err)

	closedDB := openPrefTestDB(t)
	require.NoError(t, closedDB.Close())

	_, err = ListProactivePreferences(ctx, closedDB, "aerial")
	require.Error(t, err)

	_, err = UpsertProactivePreference(ctx, closedDB, model.ProactivePreference{RuleText: "ok"})
	require.Error(t, err)

	_, err = UpsertProactivePreference(ctx, closedDB, model.ProactivePreference{ID: 1, RuleText: "ok"})
	require.Error(t, err)

	_, err = DeleteProactivePreference(ctx, closedDB, "aerial", 1)
	require.Error(t, err)

	err = UpdateCronWatchState(ctx, closedDB, "cron-1", map[string]any{})
	require.Error(t, err)

	err = UpdateEventWatchState(ctx, closedDB, "watch-1", map[string]any{})
	require.Error(t, err)

	badState := map[string]any{"bad": make(chan int)}
	err = InsertCronSchedule(ctx, db, model.CronSchedule{
		ID:         "bad-ws-cron",
		TargetID:   "123",
		CronExpr:   "* * * * *",
		Prompt:     "p",
		NextRunAt:  time.Now().UTC(),
		WatchState: badState,
	})
	require.Error(t, err)

	err = InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:         "bad-ws-trig",
		ChannelID:  "123",
		Source:     "github",
		Target:     "azylman/aerial",
		EventType:  "pr_merged",
		Prompt:     "p",
		WatchState: badState,
	})
	require.Error(t, err)

	err = UpdateEventTrigger(ctx, db, model.EventTrigger{
		ID:         "bad-ws-trig",
		ChannelID:  "123",
		Source:     "github",
		Target:     "azylman/aerial",
		EventType:  "pr_merged",
		Prompt:     "p",
		WatchState: badState,
	})
	require.Error(t, err)
}

func TestWatchState_CronAndEventPersistence(t *testing.T) {
	t.Parallel()
	db := openPrefTestDB(t)
	ctx := t.Context()

	cron := model.CronSchedule{
		ID:         "cron-ws-1",
		Agent:      "aerial",
		TargetID:   "123456789012345678",
		CronExpr:   "*/5 * * * *",
		Prompt:     "Check status",
		Timezone:   "UTC",
		NextRunAt:  time.Now().UTC().Add(time.Hour),
		Enabled:    true,
		WatchState: map[string]any{"seen": 1, "big_id": "9007199254740993"},
	}
	require.NoError(t, InsertCronSchedule(ctx, db, cron))

	gotCron, err := GetCronSchedule(ctx, db, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seen": json.Number("1"), "big_id": "9007199254740993"}, gotCron.WatchState)

	require.NoError(t, UpdateCronWatchState(ctx, db, cron.ID, map[string]any{"seen": 2}))
	gotCron, err = GetCronSchedule(ctx, db, cron.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seen": json.Number("2")}, gotCron.WatchState)

	// Unmarshalable watch_state rejected.
	require.Error(t, UpdateCronWatchState(ctx, db, cron.ID, map[string]any{"bad": make(chan int)}))
	// Missing schedule returns ErrNoRows.
	require.ErrorIs(t, UpdateCronWatchState(ctx, db, "missing", map[string]any{}), sql.ErrNoRows)

	// Non-object JSONB row surfaces decode error on scan.
	_, err = db.ExecContext(ctx, `UPDATE cron_schedules SET watch_state = '[1,2]'::jsonb WHERE id = $1`, cron.ID)
	require.NoError(t, err)
	_, err = GetCronSchedule(ctx, db, cron.ID)
	require.ErrorContains(t, err, "watch_state must be a JSON object")

	trig := model.EventTrigger{
		ID:         "watch-ws-1",
		Agent:      "aerial",
		ChannelID:  "123456789012345678",
		Source:     "github",
		Target:     "azylman/aerial",
		EventType:  "pr_merged",
		Prompt:     "Notify",
		Effort:     "low",
		Persistent: true,
		WatchState: map[string]any{"pr": 10},
	}
	require.NoError(t, InsertEventTrigger(ctx, db, trig))

	gotTrig, err := GetEventTrigger(ctx, db, trig.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"pr": json.Number("10")}, gotTrig.WatchState)

	require.NoError(t, UpdateEventWatchState(ctx, db, trig.ID, map[string]any{"pr": 11}))
	gotTrig, err = GetEventTrigger(ctx, db, trig.ID)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"pr": json.Number("11")}, gotTrig.WatchState)

	// Clear watch_state with nil.
	require.NoError(t, UpdateEventWatchState(ctx, db, trig.ID, nil))
	gotTrig, err = GetEventTrigger(ctx, db, trig.ID)
	require.NoError(t, err)
	assert.Nil(t, gotTrig.WatchState)

	// Non-object JSONB row surfaces decode error on single-row and list scans.
	_, err = db.ExecContext(ctx, `UPDATE event_triggers SET watch_state = '[1,2]'::jsonb WHERE id = $1`, trig.ID)
	require.NoError(t, err)
	_, err = GetEventTrigger(ctx, db, trig.ID)
	require.ErrorContains(t, err, "watch_state must be a JSON object")
	_, err = ListEventTriggers(ctx, db, "")
	require.ErrorContains(t, err, "watch_state must be a JSON object")
}
