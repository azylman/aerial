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
