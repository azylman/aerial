package ticker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/testutil"
)

type captureDispatcher struct {
	lastBrain  eriwire.BrainDispatchRequest
	lastPrompt dispatch.PromptDispatchRequest
}

func (c *captureDispatcher) Dispatch(_ context.Context, req eriwire.BrainDispatchRequest) (eriwire.DispatchEnqueueResponse, error) {
	c.lastBrain = req
	return eriwire.DispatchEnqueueResponse{Status: "accepted", DispatchID: "disp-1"}, nil
}

func (c *captureDispatcher) DispatchPrompt(_ context.Context, req dispatch.PromptDispatchRequest) (dispatch.PromptDispatchResponse, error) {
	c.lastPrompt = req
	return dispatch.PromptDispatchResponse{ChannelID: req.ChannelID, MessageID: "msg-1"}, nil
}

func TestHaroSchedule_InjectsPreferencesAndWatchState(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	ctx := t.Context()

	_, err := store.UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Stay concise in alerts",
		Source:   model.SourceUserExplicit,
		Active:   true,
	})
	require.NoError(t, err)

	_, err = store.UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "hb-inject-1",
		RuleText: "Ignore transient spikes",
		Source:   model.SourceDreamInferred,
		Active:   true,
	})
	require.NoError(t, err)

	disp := &captureDispatcher{}
	hs := NewHaroSchedule(db, disp)
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	loaded := ScheduleRow{
		Found:        true,
		Enabled:      true,
		ScheduleType: model.ScheduleTypeCron,
		ID:           "hb-inject-1",
		TargetID:     "123456789012345678",
		TitlePrefix:  "Cluster Health",
		Prompt:       "Check node health.",
		Effort:       model.EffortLow,
		Agent:        "aerial",
		Silent:       true,
		WatchState:   json.RawMessage(`{"last_alert_id":"a-9"}`),
	}

	res, err := hs.dispatchHeartbeatStep(ctx, loaded, loaded.ID, "idem-1", "run-1", now)
	require.NoError(t, err)
	assert.Equal(t, "running", res.Status)
	assert.Equal(t, "Check node health.", disp.lastBrain.Prompt)
	assert.Contains(t, disp.lastBrain.PromptContext, `<\HEARTBEAT_INSTRUCTIONS>`)
	assert.Contains(t, disp.lastBrain.PromptContext, "<PROACTIVE_PREFERENCES>")
	assert.Contains(t, disp.lastBrain.PromptContext, "- [global] Stay concise in alerts")
	assert.Contains(t, disp.lastBrain.PromptContext, "- [hb-inject-1] Ignore transient spikes")
	assert.Contains(t, disp.lastBrain.PromptContext, "<WATCH_STATE>\n{\"last_alert_id\":\"a-9\"}\n</WATCH_STATE>")

	// Non-silent cron also receives preferences and watch_state in PromptContext only.
	loaded.Silent = false
	res, err = hs.dispatchPromptStep(ctx, loaded, model.ScheduleTypeCron, loaded.ID, "idem-2", "run-2", now)
	require.NoError(t, err)
	assert.Equal(t, model.StatusCompleted, res.Status)
	assert.Equal(t, "Check node health.", disp.lastPrompt.Prompt)
	assert.Contains(t, disp.lastPrompt.PromptContext, "<PROACTIVE_PREFERENCES>")
	assert.Contains(t, disp.lastPrompt.PromptContext, "<WATCH_STATE>")

	// Silent one-shot also receives global preferences and silent instructions in PromptContext only.
	res, err = hs.dispatchSilentOneShotStep(ctx, loaded, "oneshot-1", "idem-3", "run-3", now)
	require.NoError(t, err)
	assert.Equal(t, "running", res.Status)
	assert.Equal(t, "Check node health.", disp.lastBrain.Prompt)
	assert.Contains(t, disp.lastBrain.PromptContext, "<SILENT_TURN_INSTRUCTIONS>")
	assert.Contains(t, disp.lastBrain.PromptContext, "- [global] Stay concise in alerts")

	// Corrupt watch_state fails closed on all three dispatch paths.
	loaded.WatchState = json.RawMessage(`{bad`)
	_, err = hs.dispatchHeartbeatStep(ctx, loaded, loaded.ID, "idem-bad-1", "run-bad-1", now)
	require.ErrorContains(t, err, "watch_state must be valid JSON")
	_, err = hs.dispatchPromptStep(ctx, loaded, model.ScheduleTypeCron, loaded.ID, "idem-bad-2", "run-bad-2", now)
	require.ErrorContains(t, err, "watch_state must be valid JSON")
	_, err = hs.dispatchSilentOneShotStep(ctx, loaded, "oneshot-1", "idem-bad-3", "run-bad-3", now)
	require.ErrorContains(t, err, "watch_state must be valid JSON")
}

func TestEncodeAndRoundTripWatchState_PreservesLargeInteger(t *testing.T) {
	t.Parallel()

	// Empty/nil watch_state omits cleanly.
	empty, err := encodeWatchState(nil)
	require.NoError(t, err)
	assert.Nil(t, empty)

	// Unmarshalable watch_state returns error.
	_, err = encodeWatchState(map[string]any{"bad": make(chan int)})
	require.Error(t, err)
	_, err = mapCronToRow(&model.CronSchedule{WatchState: map[string]any{"bad": make(chan int)}}, time.Now().UTC())
	require.Error(t, err)

	// Encode a >2^53 integer and round-trip both Restate step structs through
	// encoding/json (used by Restate's default JSONCodec).
	raw, err := encodeWatchState(map[string]any{"last_id": json.Number("9007199254740993")})
	require.NoError(t, err)

	schedBytes, err := json.Marshal(ScheduleRow{ID: "sched-1", WatchState: raw})
	require.NoError(t, err)
	var decodedSched ScheduleRow
	require.NoError(t, json.Unmarshal(schedBytes, &decodedSched))
	schedState, err := model.DecodeWatchState(decodedSched.WatchState)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"last_id": json.Number("9007199254740993")}, schedState)
	assert.Equal(t, "<WATCH_STATE>\n{\"last_id\":9007199254740993}\n</WATCH_STATE>", model.FormatWatchStateBlock(schedState))

	evBytes, err := json.Marshal(eventWatchLoad{ID: "watch-1", WatchState: raw})
	require.NoError(t, err)
	var decodedEv eventWatchLoad
	require.NoError(t, json.Unmarshal(evBytes, &decodedEv))
	evState, err := model.DecodeWatchState(decodedEv.WatchState)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"last_id": json.Number("9007199254740993")}, evState)
}

func TestHaroSchedule_FirePreservesLargeWatchStateInteger(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	ctx := t.Context()
	due := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)

	_, _, err := store.InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
		ID:        "cron-big-ws",
		Agent:     "aerial",
		TargetID:  "123456789012345678",
		CronExpr:  "0 * * * *",
		Prompt:    "Check cursor",
		Timezone:  "UTC",
		NextRunAt: due,
		Enabled:   true,
	})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE cron_schedules SET watch_state = '{"last_id":9007199254740993}'::jsonb WHERE id = $1`, "cron-big-ws")
	require.NoError(t, err)

	h := restatetest.NewObjectHarness(t, "cron-big-ws")
	disp := &captureDispatcher{}
	hs := NewHaroSchedule(db, disp)
	hs.nowFn = func() time.Time { return due }

	_, err = hs.Fire(h.ObjCtx, FireRequest{
		Generation:   0,
		ScheduleType: model.ScheduleTypeCron,
		DueAt:        due,
	})
	require.NoError(t, err)
	assert.Contains(t, disp.lastPrompt.PromptContext, "<WATCH_STATE>\n{\"last_id\":9007199254740993}\n</WATCH_STATE>")
}
