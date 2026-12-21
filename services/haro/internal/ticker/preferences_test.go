package ticker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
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
	assert.NotContains(t, disp.lastBrain.Prompt, "<PROACTIVE_PREFERENCES>")
	assert.NotContains(t, disp.lastBrain.Prompt, "<WATCH_STATE>")
	assert.NotContains(t, disp.lastBrain.Prompt, `<\HEARTBEAT_INSTRUCTIONS>`)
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
	assert.NotContains(t, disp.lastPrompt.Prompt, "<PROACTIVE_PREFERENCES>")
	assert.NotContains(t, disp.lastPrompt.Prompt, "<WATCH_STATE>")
	assert.Contains(t, disp.lastPrompt.PromptContext, "<PROACTIVE_PREFERENCES>")
	assert.Contains(t, disp.lastPrompt.PromptContext, "<WATCH_STATE>")

	// Silent one-shot also receives global preferences and silent instructions in PromptContext only.
	res, err = hs.dispatchSilentOneShotStep(ctx, loaded, "oneshot-1", "idem-3", "run-3", now)
	require.NoError(t, err)
	assert.Equal(t, "running", res.Status)
	assert.Equal(t, "Check node health.", disp.lastBrain.Prompt)
	assert.NotContains(t, disp.lastBrain.Prompt, "<SILENT_TURN_INSTRUCTIONS>")
	assert.NotContains(t, disp.lastBrain.Prompt, "<PROACTIVE_PREFERENCES>")
	assert.Contains(t, disp.lastBrain.PromptContext, "<SILENT_TURN_INSTRUCTIONS>")
	assert.Contains(t, disp.lastBrain.PromptContext, "- [global] Stay concise in alerts")
}
