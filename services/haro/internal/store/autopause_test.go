package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/model"
)

func TestRecordCronRunOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		maxFailures      int
		outcomes         []bool
		wantFailures     int
		wantAutoPaused   bool
		wantEnabledAfter bool
	}{
		{
			name:             "default max failures increments without pausing below threshold",
			maxFailures:      0, // defaults to 3
			outcomes:         []bool{false, false},
			wantFailures:     2,
			wantAutoPaused:   false,
			wantEnabledAfter: true,
		},
		{
			name:             "default max failures auto-pauses on third consecutive failure",
			maxFailures:      0, // defaults to 3
			outcomes:         []bool{false, false, false},
			wantFailures:     3,
			wantAutoPaused:   true,
			wantEnabledAfter: false,
		},
		{
			name:             "success resets consecutive failures",
			maxFailures:      3,
			outcomes:         []bool{false, false, true},
			wantFailures:     0,
			wantAutoPaused:   false,
			wantEnabledAfter: true,
		},
		{
			name:             "custom threshold auto-pauses on second failure",
			maxFailures:      2,
			outcomes:         []bool{false, false},
			wantFailures:     2,
			wantAutoPaused:   true,
			wantEnabledAfter: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := openStoreTestDB(t)
			schedID := "cron-outcome-" + tc.name
			err := InsertCronSchedule(ctx, db, model.CronSchedule{
				ID:                     schedID,
				TargetID:               "100000000000000001",
				TitlePrefix:            "Outcome Test",
				CronExpr:               "0 * * * *",
				Prompt:                 "check status",
				Timezone:               "UTC",
				NextRunAt:              time.Now().UTC().Add(time.Hour),
				Enabled:                true,
				MaxConsecutiveFailures: tc.maxFailures,
			})
			require.NoError(t, err)

			var gotFailures int
			var gotAutoPaused bool
			for _, succeeded := range tc.outcomes {
				gotFailures, gotAutoPaused, err = RecordCronRunOutcome(ctx, db, schedID, succeeded)
				require.NoError(t, err)
			}

			assert.Equal(t, tc.wantFailures, gotFailures)
			assert.Equal(t, tc.wantAutoPaused, gotAutoPaused)

			sched, err := GetCronSchedule(ctx, db, schedID)
			require.NoError(t, err)
			assert.Equal(t, tc.wantFailures, sched.ConsecutiveFailures)
			assert.Equal(t, tc.wantEnabledAfter, sched.Enabled)
			if tc.maxFailures <= 0 {
				assert.Equal(t, model.DefaultMaxConsecutiveFailures, sched.MaxConsecutiveFailures)
			} else {
				assert.Equal(t, tc.maxFailures, sched.MaxConsecutiveFailures)
			}
		})
	}
}

func TestRecordCronRunOutcome_Errors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openStoreTestDB(t)

	_, _, err := RecordCronRunOutcome(ctx, nil, "id", false)
	assert.Error(t, err)

	_, _, err = RecordCronRunOutcome(ctx, db, "   ", false)
	assert.Error(t, err)

	_, _, err = RecordCronRunOutcome(ctx, db, "nonexistent-cron", true)
	assert.ErrorIs(t, err, sql.ErrNoRows)

	_, _, err = RecordCronRunOutcome(ctx, db, "nonexistent-cron", false)
	assert.ErrorIs(t, err, sql.ErrNoRows)

	require.NoError(t, db.Close())
	_, _, err = RecordCronRunOutcome(ctx, db, "any-id", false)
	assert.Error(t, err)
	_, _, err = RecordCronRunOutcome(ctx, db, "any-id", true)
	assert.Error(t, err)
}

func TestUpdateCronSchedule_ReEnableResetsConsecutiveFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openStoreTestDB(t)

	schedID := "cron-reenable-reset"
	require.NoError(t, InsertCronSchedule(ctx, db, model.CronSchedule{
		ID:                     schedID,
		TargetID:               "100000000000000001",
		TitlePrefix:            "Re-enable Test",
		CronExpr:               "0 * * * *",
		Prompt:                 "ping",
		Timezone:               "UTC",
		NextRunAt:              time.Now().UTC().Add(time.Hour),
		Enabled:                true,
		MaxConsecutiveFailures: 2,
	}))

	_, _, err := RecordCronRunOutcome(ctx, db, schedID, false)
	require.NoError(t, err)
	failures, autoPaused, err := RecordCronRunOutcome(ctx, db, schedID, false)
	require.NoError(t, err)
	assert.Equal(t, 2, failures)
	assert.True(t, autoPaused)

	sched, err := GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.False(t, sched.Enabled)
	assert.Equal(t, 2, sched.ConsecutiveFailures)

	enable := true
	require.NoError(t, UpdateCronSchedule(ctx, db, schedID, nil, nil, nil, nil, nil, nil, nil, &enable, nil))

	reloaded, err := GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.True(t, reloaded.Enabled)
	assert.Equal(t, 0, reloaded.ConsecutiveFailures)
}

func TestRecordScheduleRunAndOutcome_IdempotentOnRetry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := openStoreTestDB(t)

	schedID := "cron-idempotent-retry"
	require.NoError(t, InsertCronSchedule(ctx, db, model.CronSchedule{
		ID:                     schedID,
		TargetID:               "100000000000000001",
		TitlePrefix:            "Idempotent Test",
		CronExpr:               "0 * * * *",
		Prompt:                 "check",
		Timezone:               "UTC",
		NextRunAt:              time.Now().UTC().Add(time.Hour),
		Enabled:                true,
		MaxConsecutiveFailures: 2,
	}))

	run := model.ScheduleRun{
		ID:           "run-idempotent-1",
		Agent:        "aerial",
		ScheduleID:   schedID,
		ScheduleType: model.ScheduleTypeCron,
		Status:       model.StatusFailed,
		Error:        "transient error",
		StartedAt:    time.Now().UTC(),
	}

	// First attempt increments consecutive_failures to 1 (not auto-paused).
	f1, paused1, err := RecordScheduleRunAndOutcome(ctx, db, run, true)
	require.NoError(t, err)
	assert.Equal(t, 1, f1)
	assert.False(t, paused1)

	// Retry with the exact same run.ID must NOT increment again.
	f2, paused2, err := RecordScheduleRunAndOutcome(ctx, db, run, true)
	require.NoError(t, err)
	assert.Equal(t, 1, f2)
	assert.False(t, paused2)

	sched, err := GetCronSchedule(ctx, db, schedID)
	require.NoError(t, err)
	assert.True(t, sched.Enabled)
	assert.Equal(t, 1, sched.ConsecutiveFailures)

	// A new run ID fails and hits threshold 2 -> auto-pauses.
	run2 := run
	run2.ID = "run-idempotent-2"
	f3, paused3, err := RecordScheduleRunAndOutcome(ctx, db, run2, true)
	require.NoError(t, err)
	assert.Equal(t, 2, f3)
	assert.True(t, paused3)

	// Retrying run2 returns the same auto-paused state without incrementing to 3.
	f4, paused4, err := RecordScheduleRunAndOutcome(ctx, db, run2, true)
	require.NoError(t, err)
	assert.Equal(t, 2, f4)
	assert.True(t, paused4)

	// Completed run resets consecutive_failures to 0.
	run3 := run
	run3.ID = "run-idempotent-3"
	run3.Status = model.StatusCompleted
	run3.StartedAt = time.Time{}
	f5, paused5, err := RecordScheduleRunAndOutcome(ctx, db, run3, true)
	require.NoError(t, err)
	assert.Equal(t, 0, f5)
	assert.False(t, paused5)

	// Empty schedule_id skips cron outcome update.
	runNoSched := run3
	runNoSched.ID = "run-idempotent-4"
	runNoSched.ScheduleID = ""
	_, _, err = RecordScheduleRunAndOutcome(ctx, db, runNoSched, true)
	require.NoError(t, err)

	// Validation & closed DB errors.
	_, _, err = RecordScheduleRunAndOutcome(ctx, nil, run, true)
	assert.Error(t, err)
	_, _, err = RecordScheduleRunAndOutcome(ctx, db, model.ScheduleRun{ID: "  "}, true)
	assert.Error(t, err)
	require.NoError(t, db.Close())
	_, _, err = RecordScheduleRunAndOutcome(ctx, db, run, true)
	assert.Error(t, err)
}
