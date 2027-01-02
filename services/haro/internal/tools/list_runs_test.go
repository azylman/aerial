package tools

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

func TestToolHandler_ListScheduleRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openToolsTestDB(t)

	now := time.Now().UTC()
	runs := []model.ScheduleRun{
		{ID: "run-1", Agent: "aerial", ScheduleID: "sched-a", ScheduleType: model.ScheduleTypeCron, Status: model.StatusCompleted, StartedAt: now.Add(-3 * time.Minute)},
		{ID: "run-2", Agent: "aerial", ScheduleID: "sched-a", ScheduleType: model.ScheduleTypeCron, Status: model.StatusFailed, Error: "timeout", StartedAt: now.Add(-2 * time.Minute)},
		{ID: "run-3", Agent: "aerial", ScheduleID: "sched-b", ScheduleType: model.ScheduleTypeOneShot, Status: model.StatusCompleted, StartedAt: now.Add(-1 * time.Minute)},
	}
	for _, r := range runs {
		_, _, err := store.RecordScheduleRunAndOutcome(ctx, db, r, false)
		require.NoError(t, err)
	}

	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)

	tests := []struct {
		name      string
		args      ListScheduleRunsArgs
		wantLimit int
		wantCount int
		wantTotal int
	}{
		{
			name:      "default limit returns all runs",
			args:      ListScheduleRunsArgs{},
			wantLimit: 10,
			wantCount: 3,
			wantTotal: 3,
		},
		{
			name:      "filter by schedule_id",
			args:      ListScheduleRunsArgs{ScheduleID: "sched-a"},
			wantLimit: 10,
			wantCount: 2,
			wantTotal: 2,
		},
		{
			name:      "filter by status",
			args:      ListScheduleRunsArgs{Status: model.StatusFailed},
			wantLimit: 10,
			wantCount: 1,
			wantTotal: 1,
		},
		{
			name:      "limit clamps to max 50",
			args:      ListScheduleRunsArgs{Limit: 999},
			wantLimit: 50,
			wantCount: 3,
			wantTotal: 3,
		},
		{
			name:      "explicit small limit",
			args:      ListScheduleRunsArgs{Limit: 1},
			wantLimit: 1,
			wantCount: 1,
			wantTotal: 3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := h.ListScheduleRuns(ctx, tc.args)
			require.NoError(t, err)
			assert.Equal(t, "ok", out.Status)
			assert.Equal(t, tc.wantLimit, out.Limit)
			assert.Equal(t, tc.wantTotal, out.Total)
			assert.Len(t, out.Runs, tc.wantCount)
		})
	}
}

func TestToolHandler_ListScheduleRuns_ClosedDB(t *testing.T) {
	t.Parallel()
	db := openToolsTestDB(t)
	require.NoError(t, db.Close())
	h := NewToolHandler(&config.Config{Timezone: "UTC"}, db)

	_, err := h.ListScheduleRuns(context.Background(), ListScheduleRunsArgs{})
	assert.Error(t, err)
}
