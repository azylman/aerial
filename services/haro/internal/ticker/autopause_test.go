package ticker

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

type autoPauseTestDispatcher struct {
	failPrompts bool
	prompts     []dispatch.PromptDispatchRequest
}

func (d *autoPauseTestDispatcher) DispatchPrompt(_ context.Context, req dispatch.PromptDispatchRequest) (dispatch.PromptDispatchResponse, error) {
	d.prompts = append(d.prompts, req)
	if d.failPrompts && req.Title != "Schedule Auto-Paused" {
		return dispatch.PromptDispatchResponse{}, restate.ToTerminalError(errors.New("channel deleted"), restate.WithErrorCode(http.StatusBadRequest))
	}
	return dispatch.PromptDispatchResponse{Status: "ok", ChannelID: req.ChannelID, MessageID: "msg-1"}, nil
}

func (*autoPauseTestDispatcher) Dispatch(_ context.Context, _ eriwire.BrainDispatchRequest) (eriwire.DispatchEnqueueResponse, error) {
	return eriwire.DispatchEnqueueResponse{Status: "enqueued", DispatchID: "disp-1"}, nil
}

func TestHaroSchedule_AutoPauseOnConsecutiveFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTickerTestDB(t)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	schedID := "cron-autopause-1"
	_, _, err := store.InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
		ID:                     schedID,
		TargetID:               "100000000000000001",
		TitlePrefix:            "Broken Digest",
		CronExpr:               "0 * * * *",
		Prompt:                 "send digest",
		Timezone:               "UTC",
		NextRunAt:              now,
		Enabled:                true,
		MaxConsecutiveFailures: 2,
	})
	require.NoError(t, err)

	disp := &autoPauseTestDispatcher{failPrompts: true}
	s := NewHaroSchedule(db, disp)
	s.systemChannel = "999999999999999999"
	s.nowFn = func() time.Time { return now }

	// First failure: increments consecutive_failures to 1, stays enabled, re-arms next tick.
	h1 := restatetest.NewObjectHarness(t, schedID)
	_, err = s.Fire(h1.ObjCtx, FireRequest{Generation: 0, ScheduleType: model.ScheduleTypeCron, DueAt: now})
	require.NoError(t, err)
	assert.Len(t, fireKeys(h1.Client), 1, "first failure should still re-arm")

	after1, err := store.GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.True(t, after1.Enabled)
	assert.Equal(t, 1, after1.ConsecutiveFailures)

	// Second failure: hits threshold (2), auto-pauses, dispatches alert, and does NOT re-arm.
	h2 := restatetest.NewObjectHarness(t, schedID)
	_, err = s.Fire(h2.ObjCtx, FireRequest{Generation: 0, ScheduleType: model.ScheduleTypeCron, DueAt: now.Add(time.Hour)})
	require.NoError(t, err)
	assert.Empty(t, fireKeys(h2.Client), "auto-paused schedule must not re-arm")

	after2, err := store.GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.False(t, after2.Enabled)
	assert.Equal(t, 2, after2.ConsecutiveFailures)

	// Verify alert dispatch was sent to systemChannel.
	require.NotEmpty(t, disp.prompts)
	lastAlert := disp.prompts[len(disp.prompts)-1]
	assert.Equal(t, "999999999999999999", lastAlert.ChannelID)
	assert.Equal(t, "Schedule Auto-Paused", lastAlert.Title)
	assert.Contains(t, lastAlert.Prompt, "Broken Digest")
}

func TestHaroSchedule_SuccessResetsConsecutiveFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openTickerTestDB(t)

	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	schedID := "cron-reset-on-success"
	_, _, err := store.InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
		ID:                     schedID,
		TargetID:               "100000000000000001",
		TitlePrefix:            "Recovering Digest",
		CronExpr:               "0 * * * *",
		Prompt:                 "send digest",
		Timezone:               "UTC",
		NextRunAt:              now,
		Enabled:                true,
		ConsecutiveFailures:    2,
		MaxConsecutiveFailures: 3,
	})
	require.NoError(t, err)

	disp := &autoPauseTestDispatcher{}
	s := NewHaroSchedule(db, disp)
	s.nowFn = func() time.Time { return now }

	h := restatetest.NewObjectHarness(t, schedID)
	_, err = s.Fire(h.ObjCtx, FireRequest{Generation: 0, ScheduleType: model.ScheduleTypeCron, DueAt: now})
	require.NoError(t, err)
	assert.Len(t, fireKeys(h.Client), 1)

	reloaded, err := store.GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.True(t, reloaded.Enabled)
	assert.Equal(t, 0, reloaded.ConsecutiveFailures)
}
