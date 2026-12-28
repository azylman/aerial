package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

// openStoreTestDB opens a private clone of the production schema through the
// production constructor OpenDB.
func openStoreTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := OpenDB(context.Background(), &config.Config{DatabaseURL: pgtest.NewDSN(t)})
	require.NoError(t, err, "OpenDB failed")
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Shared UpdateCronSchedule fixtures. The update path only reads these
// pointers, so shared addresses are safe across sequential table cases.
var (
	updateEffortHigh  = "high"
	updateEffortBogus = "bogus"
	updateCronBlank   = "   "
	updatePromptBlank = "  "
	updatePromptNew   = "updated"
	updateCronExpr    = "0 5 * * *"
	updatePromptP     = "p"
	updateTitle       = "Title"
	updateTimezoneUTC = "UTC"
)

func mustInsertCron(ctx context.Context, t *testing.T, db *sql.DB, c model.CronSchedule) {
	t.Helper()
	require.NoError(t, InsertCronSchedule(ctx, db, c), "InsertCronSchedule")
}

func mustInsertOneShot(ctx context.Context, t *testing.T, db *sql.DB, s model.OneShotSchedule) {
	t.Helper()
	require.NoError(t, InsertOneShotSchedule(ctx, db, s), "InsertOneShotSchedule")
}

func mustCreateRun(ctx context.Context, t *testing.T, db *sql.DB, r model.ScheduleRun) {
	t.Helper()
	require.NoError(t, CreateScheduleRun(ctx, db, r), "CreateScheduleRun")
}

func TestNormalizeScheduleEffort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"low passthrough", "low", "low"},
		{"medium passthrough", "medium", "medium"},
		{"high passthrough", "high", "high"},
		{"case and space insensitive", " HIGH ", "high"},
		{"empty defaults medium", "", "medium"},
		{"blank defaults medium", "   ", "medium"},
		{"invalid defaults medium", "bogus", "medium"},
		{"zero value defaults medium", "none", "medium"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeScheduleEffort(tc.input), "NormalizeScheduleEffort(%q)", tc.input)
		})
	}
}

func TestFindEarliestNextRun(t *testing.T) {
	t.Parallel()
	early := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	mid := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	late := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		crons    []model.CronSchedule
		oneshots []model.OneShotSchedule
		wantNil  bool
		want     time.Time
	}{
		{"all empty", nil, nil, true, time.Time{}},
		{"zero times ignored", []model.CronSchedule{{ID: "c"}}, nil, true, time.Time{}},
		{"single cron", []model.CronSchedule{{ID: "c", NextRunAt: mid}}, nil, false, mid},
		{"silent cron earliest", []model.CronSchedule{{ID: "c", NextRunAt: late}, {ID: "h", NextRunAt: early, Silent: true}}, nil, false, early},
		{"oneshot earliest", []model.CronSchedule{{ID: "c", NextRunAt: mid}}, []model.OneShotSchedule{{ID: "o", RunAt: early}}, false, early},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := findEarliestNextRun(tc.crons, tc.oneshots)
			if tc.wantNil {
				assert.Nil(t, got, "findEarliestNextRun")
				return
			}
			require.NotNil(t, got, "findEarliestNextRun")
			assert.True(t, got.Equal(tc.want), "findEarliestNextRun = %v, want %v", got, tc.want)
		})
	}
}

func TestOpenDBValidation(t *testing.T) {
	t.Parallel()
	pgCfg := &config.Config{DatabaseURL: pgtest.NewDSN(t)}
	tests := []struct {
		name    string
		cfg     *config.Config
		wantErr string
		wantOK  bool
	}{
		{"nil config", nil, "config cannot be nil", false},
		{"empty dsn", &config.Config{DatabaseURL: ""}, "connection string cannot be empty", false},
		{"unsupported scheme", &config.Config{DatabaseURL: "mysql://localhost/db"}, "unsupported database scheme", false},
		{"bare sqlite path unsupported", &config.Config{DatabaseURL: ":memory:"}, "unsupported database scheme", false},
		{"postgres success", pgCfg, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db, err := OpenDB(context.Background(), tc.cfg)
			if tc.wantOK {
				require.NoError(t, err, "OpenDB")
				defer func() { _ = db.Close() }()
				var one int
				require.NoError(t, db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one), "SELECT 1")
				require.Equal(t, 1, one, "SELECT 1")
				return
			}
			assert.ErrorContains(t, err, tc.wantErr, "OpenDB")
		})
	}
}

func TestInsertCronSchedule(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name         string
		row          model.CronSchedule
		nilDB        bool
		wantErr      string
		wantTimezone string
		wantEffort   string
	}{
		{"defaults applied", model.CronSchedule{ID: "c-default", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", NextRunAt: now, Enabled: true}, false, "", "America/Los_Angeles", "medium"},
		{"explicit preserved", model.CronSchedule{ID: "c-explicit", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", Timezone: "UTC", NextRunAt: now, Enabled: true, Effort: "HIGH"}, false, "", "UTC", "high"},
		{"invalid effort medium", model.CronSchedule{ID: "c-effort", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", NextRunAt: now, Enabled: true, Effort: "bogus"}, false, "", "America/Los_Angeles", "medium"},
		{"nil db errors", model.CronSchedule{ID: "c-nil"}, true, "database is nil", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			database := db
			if tc.nilDB {
				database = nil
			}
			err := InsertCronSchedule(ctx, database, tc.row)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "InsertCronSchedule")
				return
			}
			require.NoError(t, err, "InsertCronSchedule")
			got, err := GetCronSchedule(ctx, db, tc.row.ID)
			require.NoError(t, err, "GetCronSchedule")
			assert.Equal(t, tc.wantTimezone, got.Timezone, "Timezone")
			assert.Equal(t, tc.wantEffort, got.Effort, "Effort")
			assert.False(t, got.CreatedAt.IsZero(), "CreatedAt is zero, want defaulted")
		})
	}
}

func TestCronScheduleRoundTrip(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name      string
		targetID  string
		wantCount int
		wantIDs   []string
	}{
		{"unfiltered lists all enabled", "", 2, []string{"c-1", "c-2"}},
		{"filtered by target", "t-1", 1, []string{"c-1"}},
		{"unknown target empty", "nope", 0, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			seed := []model.CronSchedule{
				{ID: "c-1", TargetID: "t-1", CronExpr: "0 0 * * *", Prompt: "p1", Timezone: "UTC", NextRunAt: now, Enabled: true, Effort: "high"},
				{ID: "c-2", TargetID: "t-2", CronExpr: "0 1 * * *", Prompt: "p2", Timezone: "UTC", NextRunAt: now, Enabled: true, Effort: "low"},
				{ID: "c-off", TargetID: "t-1", CronExpr: "0 2 * * *", Prompt: "p3", Timezone: "UTC", NextRunAt: now, Enabled: false, Effort: "low"},
			}
			for _, c := range seed {
				mustInsertCron(ctx, t, db, c)
			}
			got, err := ListCronSchedules(ctx, db, tc.targetID)
			require.NoError(t, err, "ListCronSchedules")
			require.Len(t, got, tc.wantCount, "ListCronSchedules count")
			for i, id := range tc.wantIDs {
				assert.Equal(t, id, got[i].ID, "row %d ID", i)
			}
			if tc.wantCount > 0 {
				assert.NotEmpty(t, got[0].Prompt, "Prompt empty, want seeded value")
			}
		})
	}
}

func TestGetCronScheduleErrors(t *testing.T) {
	tests := []struct {
		name     string
		id       string
		nilDB    bool
		nilCtx   bool
		closedDB bool
		wantErr  string
	}{
		{"empty id", "", false, false, false, "schedule_id cannot be empty"},
		{"blank id", "  ", false, false, false, "schedule_id cannot be empty"},
		{"not found", "missing", false, false, false, `cron schedule "missing" not found`},
		{"nil ctx defaults", "missing", false, true, false, `cron schedule "missing" not found`},
		{"nil db", "c-1", true, false, false, "database is nil"},
		{"closed db", "c-1", false, false, true, "database is closed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			database := db
			if tc.nilDB {
				database = nil
			}
			if tc.closedDB {
				_ = db.Close()
			}
			ctx := context.Background()
			if tc.nilCtx {
				ctx = nil
			}
			_, err := GetCronSchedule(ctx, database, tc.id)
			assert.ErrorContains(t, err, tc.wantErr, "GetCronSchedule")
		})
	}
}

func TestUpdateCronSchedule(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	later := now.Add(2 * time.Hour)
	newChannel := "t-new"
	tests := []struct {
		name        string
		id          string
		channelID   *string
		effort      *string
		cronExpr    *string
		prompt      *string
		titlePrefix *string
		timezone    *string
		nextRunAt   *time.Time
		nilDB       bool
		closedDB    bool
		wantErr     string
		wantTarget  string
		wantEffort  string
		wantPrompt  string
	}{
		{"patch prompt and effort", "c-1", nil, &updateEffortHigh, nil, &updatePromptNew, nil, nil, nil, false, false, "", "t", "high", "updated"},
		{"patch all columns", "c-1", &newChannel, &updateEffortBogus, &updateCronExpr, &updatePromptP, &updateTitle, &updateTimezoneUTC, &later, false, false, "", "t-new", "medium", "p"},
		{"blank values ignored", "c-1", nil, nil, &updateCronBlank, &updatePromptBlank, nil, nil, nil, false, false, "", "", "", ""},
		{"empty id", "", nil, &updateEffortHigh, nil, nil, nil, nil, nil, false, false, "schedule_id cannot be empty", "", "", ""},
		{"unknown id", "missing", nil, &updateEffortHigh, nil, nil, nil, nil, nil, false, false, `cron schedule "missing" not found`, "", "", ""},
		{"closed db exec errors", "c-1", nil, &updateEffortHigh, nil, nil, nil, nil, nil, false, true, "database is closed", "", "", ""},
		{"nil db", "c-1", nil, &updateEffortHigh, nil, nil, nil, nil, nil, true, false, "database is nil", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			mustInsertCron(ctx, t, db, model.CronSchedule{ID: "c-1", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "orig", Timezone: "UTC", NextRunAt: now, Enabled: true, Effort: "low"})
			database := db
			if tc.nilDB {
				database = nil
			}
			if tc.closedDB {
				_ = db.Close()
			}
			err := UpdateCronSchedule(ctx, database, tc.id, tc.channelID, tc.effort, tc.cronExpr, tc.prompt, tc.titlePrefix, tc.timezone, tc.nextRunAt, nil, nil)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr, "UpdateCronSchedule")
				return
			}
			require.NoError(t, err, "UpdateCronSchedule")
			// The no-change update is a silent no-op success.
			if tc.effort == nil && tc.cronExpr != nil && strings.TrimSpace(*tc.cronExpr) == "" {
				return
			}
			verifyCronPatch(ctx, t, db, tc.wantTarget, tc.wantEffort, tc.wantPrompt)
		})
	}
}

func verifyCronPatch(ctx context.Context, t *testing.T, db *sql.DB, wantTarget, wantEffort, wantPrompt string) {
	t.Helper()
	got, err := GetCronSchedule(ctx, db, "c-1")
	require.NoError(t, err, "GetCronSchedule")
	assert.Equal(t, wantTarget, got.TargetID, "TargetID")
	assert.Equal(t, wantEffort, got.Effort, "Effort")
	assert.Equal(t, wantPrompt, got.Prompt, "Prompt")
}

// scheduleCaseDB applies a row's nilDB/closedDB inputs after seeding.
func scheduleCaseDB(db *sql.DB, nilDB, closedDB bool) *sql.DB {
	if closedDB {
		_ = db.Close()
	}
	if nilDB {
		return nil
	}
	return db
}

// assertScheduleErr fails unless err matches wantErr ("" = no error) and reports whether the row expected one.
func assertScheduleErr(t *testing.T, err error, wantErr string) bool {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err)
		return false
	}
	require.ErrorContains(t, err, wantErr)
	return true
}

func seedOneShotPair(ctx context.Context, t *testing.T, db *sql.DB, now time.Time) {
	t.Helper()
	mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-1", ThreadID: "th-1", Prompt: "p1", RunAt: now, Effort: "HIGH"})
	mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-2", ThreadID: "th-2", Prompt: "p2", RunAt: now.Add(time.Hour), Effort: "bogus"})
}

func TestListOneShotSchedules(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name       string
		threadID   string
		nilDB      bool
		closedDB   bool
		wantCount  int
		wantEffort string
		wantErr    string
	}{
		{name: "unfiltered lists all", wantCount: 2},
		{name: "filtered by thread", threadID: "th-1", wantCount: 1, wantEffort: "high"},
		{name: "unknown thread empty", threadID: "nope"},
		{name: "nil db", nilDB: true, wantErr: "database is nil"},
		{name: "closed db", closedDB: true, wantErr: "database is closed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			seedOneShotPair(ctx, t, db, now)
			got, err := ListOneShotSchedules(ctx, scheduleCaseDB(db, tc.nilDB, tc.closedDB), tc.threadID)
			if assertScheduleErr(t, err, tc.wantErr) {
				return
			}
			require.Len(t, got, tc.wantCount, "ListOneShotSchedules count")
			if tc.wantEffort != "" {
				assert.Equal(t, tc.wantEffort, got[0].Effort, "Effort")
			}
		})
	}
}

func TestGetOneShotSchedule(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name       string
		id         string
		nilDB      bool
		wantThread string
		wantPrompt string
		wantEffort string
		wantErr    string
	}{
		{name: "found normalizes effort", id: "s-1", wantThread: "th-1", wantPrompt: "p1", wantEffort: "high"},
		{name: "invalid stored effort reads medium", id: "s-2", wantThread: "th-2", wantPrompt: "p2", wantEffort: "medium"},
		{name: "empty id", wantErr: "schedule_id cannot be empty"},
		{name: "not found", id: "missing", wantErr: `one-shot schedule "missing" not found`},
		{name: "nil db", id: "s-1", nilDB: true, wantErr: "database is nil"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			seedOneShotPair(ctx, t, db, now)
			got, err := GetOneShotSchedule(ctx, scheduleCaseDB(db, tc.nilDB, false), tc.id)
			if assertScheduleErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.wantThread, got.ThreadID, "ThreadID")
			assert.Equal(t, tc.wantPrompt, got.Prompt, "Prompt")
			assert.Equal(t, tc.wantEffort, got.Effort, "Effort")
		})
	}
}

func TestInsertOneShotSchedule(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name    string
		row     model.OneShotSchedule
		nilDB   bool
		wantErr string
	}{
		{name: "inserts row", row: model.OneShotSchedule{ID: "s-1", ThreadID: "th-1", Prompt: "p1", RunAt: now}},
		{name: "nil db", row: model.OneShotSchedule{ID: "s-1"}, nilDB: true, wantErr: "database is nil"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			if assertScheduleErr(t, InsertOneShotSchedule(ctx, scheduleCaseDB(db, tc.nilDB, false), tc.row), tc.wantErr) {
				return
			}
			listed, err := ListOneShotSchedules(ctx, db, tc.row.ThreadID)
			require.NoError(t, err, "ListOneShotSchedules")
			require.Len(t, listed, 1, "ListOneShotSchedules")
			assert.Equal(t, tc.row.Prompt, listed[0].Prompt, "Prompt")
			assert.Equal(t, "medium", listed[0].Effort, "Effort")
			assert.False(t, listed[0].CreatedAt.IsZero(), "CreatedAt is zero, want defaulted")
		})
	}
}

// TestDeleteOneShotSchedule pins the wrapper's wiring (table and empty-id text); deleteByID's
// branches live in TestDeleteByID.
func TestDeleteOneShotSchedule(t *testing.T) {
	tests := []struct {
		name        string
		id          string
		wantDeleted bool
		wantErr     string
	}{
		{name: "deletes existing", id: "s-1", wantDeleted: true},
		{name: "empty id", wantErr: "schedule_id cannot be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-1", ThreadID: "th", Prompt: "p", RunAt: time.Now().UTC()})
			deleted, err := DeleteOneShotSchedule(ctx, db, tc.id)
			if assertScheduleErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.wantDeleted, deleted, "deleted")
		})
	}
}

func TestDeleteByID(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name        string
		query       string
		emptyErrMsg string
		errPrefix   string
		id          string
		seed        bool
		nilDB       bool
		closedDB    bool
		wantDeleted bool
		wantErr     string
	}{
		{"nil db errors", "DELETE FROM one_shot_schedules WHERE id = $1", "", "", "s-1", false, true, false, false, "database is nil"},
		{"empty id custom message", "DELETE FROM one_shot_schedules WHERE id = $1", "custom id required", "", "   ", false, false, false, false, "custom id required"},
		{"closed db prefixed error", "DELETE FROM one_shot_schedules WHERE id = $1", "", "failed to delete test item", "s-1", false, false, true, false, "failed to delete test item"},
		{"deletes existing", "DELETE FROM one_shot_schedules WHERE id = $1", "", "", "s-1", true, false, false, true, ""},
		{"missing returns false", "DELETE FROM one_shot_schedules WHERE id = $1", "", "", "missing", false, false, false, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			if tc.seed {
				mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-1", ThreadID: "th", Prompt: "p", RunAt: now})
			}
			database := db
			if tc.nilDB {
				database = nil
			}
			if tc.closedDB {
				_ = db.Close()
			}
			deleted, err := deleteByID(ctx, database, tc.query, tc.emptyErrMsg, tc.errPrefix, tc.id)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr, "deleteByID")
				return
			}
			require.NoError(t, err, "deleteByID")
			assert.Equal(t, tc.wantDeleted, deleted, "deleted")
		})
	}
}

func TestUpdateCronSchedule_EnabledAndSilent(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "c-flags", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "orig", Timezone: "UTC", NextRunAt: now, Enabled: true, Effort: "low"})

	disabled := false
	silent := true
	require.NoError(t, UpdateCronSchedule(ctx, db, "c-flags", nil, nil, nil, nil, nil, nil, nil, &disabled, &silent))

	got, err := GetCronSchedule(ctx, db, "c-flags")
	require.NoError(t, err)
	assert.False(t, got.Enabled)
	assert.True(t, got.Silent)
}

type advanceNextRunCase struct {
	name    string
	id      string
	nilDB   bool
	wantErr string
}

// advanceNextRunCases are the shared rows for AdvanceCronNextRun.
func advanceNextRunCases(dueID, kind string) []advanceNextRunCase {
	return []advanceNextRunCase{
		{name: "advance moves next run", id: dueID},
		{name: "missing", id: "missing", wantErr: kind + ` schedule "missing" not found`},
		{name: "empty id", wantErr: "schedule_id cannot be empty"},
		{name: "nil db", id: dueID, nilDB: true, wantErr: "database is nil"},
	}
}

// seedAdvanceSchedules inserts one cron (c-due) due at past.
func seedAdvanceSchedules(ctx context.Context, t *testing.T, db *sql.DB, past time.Time) {
	t.Helper()
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "c-due", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", Timezone: "UTC", NextRunAt: past, Enabled: true})
}

// runAdvanceNextRunCases moves dueID's next run with advance and reads it back with read.
func runAdvanceNextRunCases(t *testing.T, dueID, kind string, advance func(context.Context, *sql.DB, string, time.Time) error, read func(context.Context, *sql.DB, string) (time.Time, error)) {
	t.Helper()
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, tc := range advanceNextRunCases(dueID, kind) {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			seedAdvanceSchedules(ctx, t, db, now.Add(-time.Hour))
			future := now.Add(time.Hour)
			if assertScheduleErr(t, advance(ctx, scheduleCaseDB(db, tc.nilDB, false), tc.id, future), tc.wantErr) {
				return
			}
			got, err := read(ctx, db, tc.id)
			require.NoError(t, err, "read %s schedule", kind)
			assert.True(t, got.Equal(future), "NextRunAt = %v, want %v", got, future)
		})
	}
}

func TestAdvanceCronNextRun(t *testing.T) {
	runAdvanceNextRunCases(t, "c-due", "cron", AdvanceCronNextRun, func(ctx context.Context, db *sql.DB, id string) (time.Time, error) {
		c, err := GetCronSchedule(ctx, db, id)
		if err != nil {
			return time.Time{}, err
		}
		return c.NextRunAt, nil
	})
}

func seedWatermarkCron(ctx context.Context, t *testing.T, db *sql.DB, now time.Time, preset bool) {
	t.Helper()
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "h-1", TargetID: "t", CronExpr: "0 * * * *", Prompt: "p", Timezone: "UTC", NextRunAt: now, Enabled: true, Silent: true})
	if preset {
		require.NoError(t, AdvanceCronLastCompletedAt(ctx, db, "h-1", now), "AdvanceCronLastCompletedAt")
	}
}

func verifyWatermark(ctx context.Context, t *testing.T, db *sql.DB, want time.Time) {
	t.Helper()
	got, err := GetCronSchedule(ctx, db, "h-1")
	require.NoError(t, err, "GetCronSchedule")
	if assert.NotNil(t, got.LastCompletedAt, "LastCompletedAt") {
		assert.True(t, got.LastCompletedAt.Equal(want), "LastCompletedAt = %v, want %v", got.LastCompletedAt, want)
	}
}

func TestAdvanceCronLastCompletedAt(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name      string
		id        string
		completed time.Time
		preset    bool
		nilDB     bool
		wantErr   string
	}{
		{name: "sets watermark", id: "h-1", completed: now},
		{name: "monotonic keeps later", id: "h-1", completed: now.Add(-time.Hour), preset: true},
		{name: "unknown id not found", id: "missing", completed: now, wantErr: `cron schedule "missing" not found`},
		{name: "empty id", completed: now, wantErr: "schedule_id cannot be empty"},
		{name: "nil db", id: "h-1", completed: now, nilDB: true, wantErr: "database is nil"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			seedWatermarkCron(ctx, t, db, now, tc.preset)
			if assertScheduleErr(t, AdvanceCronLastCompletedAt(ctx, scheduleCaseDB(db, tc.nilDB, false), tc.id, tc.completed), tc.wantErr) {
				return
			}
			verifyWatermark(ctx, t, db, now)
		})
	}
}

func seedSharedSchedules(ctx context.Context, t *testing.T, db *sql.DB, id string, now time.Time) {
	t.Helper()
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: id, TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", NextRunAt: now, Enabled: true})
	mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: id, ThreadID: "th", Prompt: "p", RunAt: now})
	_, err := db.ExecContext(ctx, `INSERT INTO event_triggers (id, channel_id, source, target, event_type, prompt, effort, created_at, persistent) VALUES ($1, 'ch', 'vanadis_build', 't', 'ev', 'p', 'medium', $2, FALSE)`, id, now)
	require.NoError(t, err, "seed event trigger")
}

func TestDeleteSchedule(t *testing.T) {
	tests := []struct {
		name        string
		id          string
		nilDB       bool
		closedDB    bool
		wantDeleted bool
		wantErr     string
	}{
		{"deletes across tables", "shared", false, false, true, ""},
		{"missing returns false", "missing", false, false, false, ""},
		{"closed db errors", "shared", false, true, false, "database is closed"},
		{"nil db errors", "shared", true, false, false, "database is nil"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			now := time.Now().UTC()
			if tc.closedDB {
				_ = db.Close()
			}
			if tc.wantDeleted {
				seedSharedSchedules(ctx, t, db, tc.id, now)
			}
			database := db
			if tc.nilDB {
				database = nil
			}
			deleted, err := DeleteSchedule(ctx, database, tc.id)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr, "DeleteSchedule")
				return
			}
			require.NoError(t, err, "DeleteSchedule")
			assert.Equal(t, tc.wantDeleted, deleted, "deleted")
		})
	}
}

func TestGetScheduleAgent(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name      string
		id        string
		seedKind  string
		seedAgent string
		nilDB     bool
		wantAgent string
		wantErr   string
	}{
		{name: "cron schedule agent", id: "c-agent-1", seedKind: "cron", seedAgent: "agent-alpha", wantAgent: "agent-alpha"},
		{name: "oneshot schedule agent", id: "s-agent-1", seedKind: "oneshot", seedAgent: "agent-beta", wantAgent: "agent-beta"},
		{name: "heartbeat schedule agent", id: "h-agent-1", seedKind: "heartbeat", seedAgent: "agent-gamma", wantAgent: "agent-gamma"},
		{name: "event trigger agent", id: "et-agent-1", seedKind: "event", seedAgent: "agent-delta", wantAgent: "agent-delta"},
		{name: "empty id errors", id: "   ", wantErr: "schedule_id cannot be empty"},
		{name: "nil db errors", id: "c-1", nilDB: true, wantErr: "database is nil"},
		{name: "not found errors", id: "missing-id", wantErr: `schedule "missing-id" not found`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := openStoreTestDB(t)
			ctx := context.Background()
			switch tc.seedKind {
			case "cron":
				mustInsertCron(ctx, t, db, model.CronSchedule{ID: tc.id, TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p", NextRunAt: now, Enabled: true, Agent: tc.seedAgent})
			case "oneshot":
				mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: tc.id, ThreadID: "th", Prompt: "p", RunAt: now, Agent: tc.seedAgent})
			case "heartbeat":
				mustInsertCron(ctx, t, db, model.CronSchedule{ID: tc.id, TargetID: "t", CronExpr: "0 * * * *", Prompt: "p", NextRunAt: now, Enabled: true, Silent: true, Agent: tc.seedAgent})
			case "event":
				require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{ID: tc.id, ChannelID: "ch", Source: "flux", Target: "t", EventType: "ev", Prompt: "p", Agent: tc.seedAgent}), "InsertEventTrigger")
			}
			database := db
			if tc.nilDB {
				database = nil
			}
			got, err := GetScheduleAgent(ctx, database, tc.id)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "GetScheduleAgent")
				return
			}
			require.NoError(t, err, "GetScheduleAgent")
			assert.Equal(t, tc.wantAgent, got, "GetScheduleAgent(%q)", tc.id)
		})
	}
}

func TestMultiAgentScheduleFiltering(t *testing.T) {
	now := time.Now().UTC()
	db := openStoreTestDB(t)
	ctx := context.Background()

	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "c-alpha", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p1", NextRunAt: now, Enabled: true, Agent: "agent-alpha"})
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "c-beta", TargetID: "t", CronExpr: "0 0 * * *", Prompt: "p2", NextRunAt: now, Enabled: true, Agent: "agent-beta"})

	mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-alpha", ThreadID: "th", Prompt: "p1", RunAt: now, Agent: "agent-alpha"})
	mustInsertOneShot(ctx, t, db, model.OneShotSchedule{ID: "s-beta", ThreadID: "th", Prompt: "p2", RunAt: now, Agent: "agent-beta"})

	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "h-alpha", TargetID: "t", CronExpr: "0 * * * *", Prompt: "p1", NextRunAt: now, Enabled: true, Silent: true, Agent: "agent-alpha"})
	mustInsertCron(ctx, t, db, model.CronSchedule{ID: "h-beta", TargetID: "t", CronExpr: "0 * * * *", Prompt: "p2", NextRunAt: now, Enabled: true, Silent: true, Agent: "agent-beta"})

	tests := []struct {
		name        string
		agentFilter string
		wantCrons   int
		wantOneshot int
	}{
		{"filter agent-alpha", "agent-alpha", 2, 1},
		{"filter agent-beta", "agent-beta", 2, 1},
		{"wildcard filter all", "*", 4, 2},
		{"empty filter all", "", 4, 2},
		{"non-existent agent", "agent-none", 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			crons, err := ListCronSchedules(ctx, db, "", tc.agentFilter)
			require.NoError(t, err, "ListCronSchedules")
			assert.Len(t, crons, tc.wantCrons, "ListCronSchedules count")
			oneshots, err := ListOneShotSchedules(ctx, db, "", tc.agentFilter)
			require.NoError(t, err, "ListOneShotSchedules")
			assert.Len(t, oneshots, tc.wantOneshot, "ListOneShotSchedules count")
			metrics, err := GetScheduleSummaryMetrics(ctx, db, tc.agentFilter)
			require.NoError(t, err, "GetScheduleSummaryMetrics")
			assert.Equal(t, tc.wantCrons, metrics.CronCount, "summary metrics CronCount")
			assert.Equal(t, tc.wantOneshot, metrics.OneShotCount, "summary metrics OneShotCount")
		})
	}
}

func TestEventTriggers_MultiMatchersAndUpdate(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()

	multi := model.EventTrigger{
		ID:        "ev-multi-1",
		Agent:     "aerial",
		ChannelID: "123456789012345678",
		Matchers: []model.EventMatcher{
			{Source: "bsky", Target: "main", EventType: "mention"},
			{Source: "x", Target: "main", EventType: "reply"},
		},
		Prompt:     "Handle social mention or reply",
		Effort:     "medium",
		Persistent: true,
	}
	require.NoError(t, InsertEventTrigger(ctx, db, multi))

	// GetEventTrigger returns matchers and scalar fields populated from matchers[0].
	got, err := GetEventTrigger(ctx, db, "ev-multi-1")
	require.NoError(t, err)
	assert.Equal(t, "bsky", got.Source)
	assert.Equal(t, "main", got.Target)
	assert.Equal(t, "mention", got.EventType)
	assert.Equal(t, multi.Matchers, got.Matchers)
	assert.Nil(t, got.UpdatedAt)

	// QueryMatchingEventTriggers matches both the first and second matcher.
	m1, err := QueryMatchingEventTriggers(ctx, db, "bsky", []string{"main"}, "mention")
	require.NoError(t, err)
	require.Len(t, m1, 1)
	assert.Equal(t, "ev-multi-1", m1[0].ID)

	m2, err := QueryMatchingEventTriggers(ctx, db, "x", []string{"main"}, "reply")
	require.NoError(t, err)
	require.Len(t, m2, 1)
	assert.Equal(t, "ev-multi-1", m2[0].ID)
	assert.Equal(t, multi.Matchers, m2[0].Matchers)

	// ConsumeEventTrigger leaves persistent triggers untouched (no updated_at write).
	consumed, err := ConsumeEventTrigger(ctx, db, "ev-multi-1")
	require.NoError(t, err)
	assert.False(t, consumed)
	gotAfterConsume, err := GetEventTrigger(ctx, db, "ev-multi-1")
	require.NoError(t, err)
	assert.Nil(t, gotAfterConsume.UpdatedAt)

	// UpdateEventTrigger updates fields in-place and sets updated_at.
	got.ChannelID = "223456789012345678"
	got.Prompt = "Updated social prompt"
	got.Effort = "high"
	got.Matchers = []model.EventMatcher{
		{Source: "x", Target: "main", EventType: "dm"},
	}
	require.NoError(t, UpdateEventTrigger(ctx, db, *got))

	updated, err := GetEventTrigger(ctx, db, "ev-multi-1")
	require.NoError(t, err)
	assert.Equal(t, "223456789012345678", updated.ChannelID)
	assert.Equal(t, "x", updated.Source)
	assert.Equal(t, "main", updated.Target)
	assert.Equal(t, "dm", updated.EventType)
	assert.Equal(t, got.Matchers, updated.Matchers)
	assert.Equal(t, "Updated social prompt", updated.Prompt)
	assert.Equal(t, "high", updated.Effort)
	assert.NotNil(t, updated.UpdatedAt)

	// No 5-second debounce: QueryMatchingEventTriggers immediately matches after updated_at = NOW().
	m3, err := QueryMatchingEventTriggers(ctx, db, "x", []string{"main"}, "dm")
	require.NoError(t, err)
	require.Len(t, m3, 1)
	assert.Equal(t, "ev-multi-1", m3[0].ID)

	// UpdateEventTrigger returns ErrNoRows when id does not exist.
	err = UpdateEventTrigger(ctx, db, model.EventTrigger{ID: "missing-id", ChannelID: "123", Source: "x", Target: "main", EventType: "dm", Prompt: "p"})
	require.ErrorIs(t, err, sql.ErrNoRows)

	// Legacy row with empty matchers JSONB array still matches QueryMatchingEventTriggers.
	_, err = db.ExecContext(ctx, `INSERT INTO event_triggers (id, agent, channel_id, source, target, event_type, matchers, prompt, effort, persistent) VALUES ('ev-legacy-1', 'aerial', '123456789012345678', 'flux', 'azylman/aerial', 'sync_success', '[]'::jsonb, 'Legacy prompt', 'low', FALSE)`)
	require.NoError(t, err)

	legacyMatches, err := QueryMatchingEventTriggers(ctx, db, "flux", []string{"azylman/aerial"}, "sync_success")
	require.NoError(t, err)
	require.Len(t, legacyMatches, 1)
	assert.Equal(t, "ev-legacy-1", legacyMatches[0].ID)
	assert.Equal(t, []model.EventMatcher{{Source: "flux", Target: "azylman/aerial", EventType: "sync_success"}}, legacyMatches[0].Matchers)

	// ConsumeEventTrigger deletes non-persistent rows.
	consumed, err = ConsumeEventTrigger(ctx, db, "ev-legacy-1")
	require.NoError(t, err)
	assert.True(t, consumed)
	_, err = GetEventTrigger(ctx, db, "ev-legacy-1")
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestSilentMode_RoundTrip(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// One-shot silent round-trip.
	require.NoError(t, InsertOneShotSchedule(ctx, db, model.OneShotSchedule{
		ID:       "os-silent-1",
		ThreadID: "1562847268833337377",
		Prompt:   "Silent check",
		RunAt:    now.Add(time.Hour),
		Effort:   "low",
		Silent:   true,
	}))
	gotOS, err := GetOneShotSchedule(ctx, db, "os-silent-1")
	require.NoError(t, err)
	assert.True(t, gotOS.Silent)
	listOS, err := ListOneShotSchedules(ctx, db, "1562847268833337377")
	require.NoError(t, err)
	require.Len(t, listOS, 1)
	assert.True(t, listOS[0].Silent)

	// Event trigger silent round-trip + update toggle.
	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:        "ev-silent-1",
		ChannelID: "1562847268833337377",
		Source:    "flux",
		Target:    "azylman/aerial",
		EventType: "sync_success",
		Prompt:    "Silent watch",
		Effort:    "low",
		Silent:    true,
	}))
	gotEV, err := GetEventTrigger(ctx, db, "ev-silent-1")
	require.NoError(t, err)
	assert.True(t, gotEV.Silent)
	listedEV, err := ListEventTriggers(ctx, db, "1562847268833337377")
	require.NoError(t, err)
	require.Len(t, listedEV, 1)
	assert.True(t, listedEV[0].Silent)
	matchedEV, err := QueryMatchingEventTriggers(ctx, db, "flux", []string{"azylman/aerial"}, "sync_success")
	require.NoError(t, err)
	require.Len(t, matchedEV, 1)
	assert.True(t, matchedEV[0].Silent)

	gotEV.Silent = false
	require.NoError(t, UpdateEventTrigger(ctx, db, *gotEV))
	updatedEV, err := GetEventTrigger(ctx, db, "ev-silent-1")
	require.NoError(t, err)
	assert.False(t, updatedEV.Silent)
}

func TestInsertOrGetCronSchedule(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	mk := func(id, target, title, expr, tz, prompt string, enabled bool) model.CronSchedule {
		return model.CronSchedule{ID: id, Agent: "aerial", TargetID: target, TitlePrefix: title, CronExpr: expr, Timezone: tz, Prompt: prompt, NextRunAt: now, Enabled: enabled, Effort: "low", Silent: true}
	}
	seedTitled := mk("c-first", "1580281139179032756", "Inbox Heartbeat", "*/30 7-22 * * *", "America/Los_Angeles", "first prompt with email", true)
	seedDisabled := mk("c-disabled", "1580281139179032756", "Inbox Heartbeat", "*/30 7-22 * * *", "America/Los_Angeles", "disabled prompt", false)
	seedAnon := mk("c-anon-1", "123", "", "0 9 * * *", "America/Los_Angeles", "same prompt", true)
	tests := []struct {
		name        string
		seed        *model.CronSchedule
		input       model.CronSchedule
		wantCreated bool
		wantID      string
		wantPrompt  string
		wantCount   int
	}{
		{"inserts new schedule when table empty", nil, mk("c-new", "1580281139179032756", "Inbox Heartbeat", "*/30 7-22 * * *", "America/Los_Angeles", "primary prompt", true), true, "c-new", "primary prompt", 1},
		{"deduplicates active titled schedule with different prompt", &seedTitled, mk("c-second", " 1580281139179032756 ", " Inbox Heartbeat ", " */30 7-22 * * * ", " America/Los_Angeles ", "generic prompt without email", true), false, "c-first", "first prompt with email", 1},
		{"allows same title with different timezone", &seedTitled, mk("c-tokyo", "1580281139179032756", "Inbox Heartbeat", "*/30 7-22 * * *", "Asia/Tokyo", "tokyo prompt", true), true, "c-tokyo", "tokyo prompt", 2},
		{"allows same title with different cron expression", &seedTitled, mk("c-second", "1580281139179032756", "Inbox Heartbeat", "0 9 * * *", "America/Los_Angeles", "second prompt", true), true, "c-second", "second prompt", 2},
		{"disabled row does not block new enabled row", &seedDisabled, mk("c-enabled", "1580281139179032756", "Inbox Heartbeat", "*/30 7-22 * * *", "America/Los_Angeles", "new enabled prompt", true), true, "c-enabled", "new enabled prompt", 2},
		{"empty title deduplicates identical prompt", &seedAnon, mk("c-anon-2", "123", "", "0 9 * * *", "America/Los_Angeles", "same prompt", true), false, "c-anon-1", "same prompt", 1},
		{"empty title allows distinct timezone", &seedAnon, mk("c-anon-tz", "123", "", "0 9 * * *", "Asia/Tokyo", "same prompt", true), true, "c-anon-tz", "same prompt", 2},
		{"empty title allows distinct prompt", &seedAnon, mk("c-anon-2", "123", "", "0 9 * * *", "America/Los_Angeles", "different prompt", true), true, "c-anon-2", "different prompt", 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openStoreTestDB(t)
			ctx := t.Context()
			if tc.seed != nil {
				mustInsertCron(ctx, t, db, *tc.seed)
			}
			got, created, err := InsertOrGetCronSchedule(ctx, db, tc.input)
			require.NoError(t, err)
			assert.Equal(t, tc.wantCreated, created)
			assert.Equal(t, tc.wantID, got.ID)
			assert.Equal(t, tc.wantPrompt, got.Prompt)
			var count int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cron_schedules`).Scan(&count))
			assert.Equal(t, tc.wantCount, count)
		})
	}
}

func TestInsertOrGetCronSchedule_Errors(t *testing.T) {
	t.Parallel()
	_, _, err := InsertOrGetCronSchedule(t.Context(), nil, model.CronSchedule{ID: "c-1"})
	require.ErrorContains(t, err, "database is nil")

	db := openStoreTestDB(t)
	_, _, err = InsertOrGetCronSchedule(t.Context(), db, model.CronSchedule{
		ID:         "c-bad-json",
		WatchState: map[string]any{"bad": make(chan int)},
	})
	require.ErrorContains(t, err, "watch_state must be valid JSON")

	// Duplicate primary key hits the INSERT error path inside the transaction.
	mustInsertCron(t.Context(), t, db, model.CronSchedule{
		ID:          "c-dup-pk",
		Agent:       "aerial",
		TargetID:    "123",
		TitlePrefix: "First Title",
		CronExpr:    "0 9 * * *",
		Prompt:      "p1",
		NextRunAt:   time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		Enabled:     true,
	})
	_, _, err = InsertOrGetCronSchedule(t.Context(), db, model.CronSchedule{
		ID:          "c-dup-pk",
		Agent:       "aerial",
		TargetID:    "123",
		TitlePrefix: "Different Title",
		CronExpr:    "0 9 * * *",
		Prompt:      "p2",
		NextRunAt:   time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		Enabled:     true,
	})
	require.ErrorContains(t, err, "failed to insert cron schedule")
}

func TestInsertOrGetCronSchedule_LongUntitledPrompt(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

	var sb strings.Builder
	sum := sha256.Sum256([]byte("untitled-prompt-seed"))
	for i := range 70 {
		sum = sha256.Sum256(append(sum[:], byte(i)))
		sb.WriteString(hex.EncodeToString(sum[:]))
	}
	longPrompt := sb.String()
	require.Greater(t, len(longPrompt), 4096)

	first, created, err := InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
		ID:        "c-long-1",
		Agent:     "aerial",
		TargetID:  "123",
		CronExpr:  "0 9 * * *",
		Timezone:  "America/Los_Angeles",
		Prompt:    longPrompt,
		NextRunAt: now,
		Enabled:   true,
	})
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, "c-long-1", first.ID)

	second, created, err := InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
		ID:        "c-long-2",
		Agent:     "aerial",
		TargetID:  "123",
		CronExpr:  "0 9 * * *",
		Timezone:  "America/Los_Angeles",
		Prompt:    longPrompt,
		NextRunAt: now,
		Enabled:   true,
	})
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, "c-long-1", second.ID)
	assert.Equal(t, longPrompt, second.Prompt)
}

func TestUpdateCronSchedule_ActiveUniquenessConflict(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	enabledTrue := true
	emptyTitle := ""
	matchTitle := "Digest"
	matchChannel := "ch-1"
	matchExpr := "0 9 * * *"
	matchTZ := "America/Los_Angeles"
	matchPrompt := "same prompt"
	otherTZ := "Asia/Tokyo"

	tests := []struct {
		name        string
		seed        []model.CronSchedule
		targetID    string
		channelID   *string
		cronExpr    *string
		timezone    *string
		titlePrefix *string
		prompt      *string
		enabled     *bool
		wantErrID   string
	}{
		{
			name: "re-enabling duplicate titled schedule reports conflict id",
			seed: []model.CronSchedule{
				{ID: "c-active", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Digest", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "p1", NextRunAt: now, Enabled: true},
				{ID: "c-paused", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Digest", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "p2", NextRunAt: now, Enabled: false},
			},
			targetID:  "c-paused",
			enabled:   &enabledTrue,
			wantErrID: "c-active",
		},
		{
			name: "editing channel cron timezone title into conflict reports conflict id",
			seed: []model.CronSchedule{
				{ID: "c-active", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Digest", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "p1", NextRunAt: now, Enabled: true},
				{ID: "c-other", Agent: "aerial", TargetID: "ch-2", TitlePrefix: "Other", CronExpr: "0 8 * * *", Timezone: "UTC", Prompt: "p2", NextRunAt: now, Enabled: true},
			},
			targetID:    "c-other",
			channelID:   &matchChannel,
			cronExpr:    &matchExpr,
			timezone:    &matchTZ,
			titlePrefix: &matchTitle,
			wantErrID:   "c-active",
		},
		{
			name: "clearing title into untitled conflict reports conflict id",
			seed: []model.CronSchedule{
				{ID: "u-active", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "same prompt", NextRunAt: now, Enabled: true},
				{ID: "t-other", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Named", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "same prompt", NextRunAt: now, Enabled: true},
			},
			targetID:    "t-other",
			titlePrefix: &emptyTitle,
			wantErrID:   "u-active",
		},
		{
			name: "editing untitled prompt into conflict reports conflict id",
			seed: []model.CronSchedule{
				{ID: "u-active", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "same prompt", NextRunAt: now, Enabled: true},
				{ID: "u-other", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "different", NextRunAt: now, Enabled: true},
			},
			targetID:  "u-other",
			prompt:    &matchPrompt,
			wantErrID: "u-active",
		},
		{
			name: "non-conflicting re-enable succeeds",
			seed: []model.CronSchedule{
				{ID: "c-active", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Digest", CronExpr: "0 9 * * *", Timezone: "America/Los_Angeles", Prompt: "p1", NextRunAt: now, Enabled: true},
				{ID: "c-paused", Agent: "aerial", TargetID: "ch-1", TitlePrefix: "Digest", CronExpr: "0 9 * * *", Timezone: "Asia/Tokyo", Prompt: "p2", NextRunAt: now, Enabled: false},
			},
			targetID: "c-paused",
			timezone: &otherTZ,
			enabled:  &enabledTrue,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openStoreTestDB(t)
			ctx := t.Context()
			for _, s := range tc.seed {
				mustInsertCron(ctx, t, db, s)
			}
			err := UpdateCronSchedule(ctx, db, tc.targetID, tc.channelID, nil, tc.cronExpr, tc.prompt, tc.titlePrefix, tc.timezone, nil, tc.enabled, nil)
			if tc.wantErrID != "" {
				require.ErrorIs(t, err, ErrActiveCronScheduleConflict)
				assert.ErrorContains(t, err, tc.wantErrID)
				return
			}
			require.NoError(t, err)
			got, getErr := GetCronSchedule(ctx, db, tc.targetID)
			require.NoError(t, getErr)
			assert.True(t, got.Enabled)
		})
	}
}

func TestInsertOrGetCronSchedule_Concurrent(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

	const workers = 12
	type result struct {
		id      string
		created bool
		err     error
	}
	results := make([]result, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			row, created, err := InsertOrGetCronSchedule(ctx, db, model.CronSchedule{
				ID:          fmt.Sprintf("c-race-%d", idx),
				Agent:       "aerial",
				TargetID:    "1580281139179032756",
				TitlePrefix: "Inbox Heartbeat",
				CronExpr:    "*/30 7-22 * * *",
				Prompt:      fmt.Sprintf("prompt variant %d", idx),
				Timezone:    "America/Los_Angeles",
				NextRunAt:   now,
				Enabled:     true,
				Effort:      "low",
				Silent:      true,
			})
			results[idx] = result{id: row.ID, created: created, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var createdCount int
	var firstID string
	for _, res := range results {
		require.NoError(t, res.err)
		if res.created {
			createdCount++
		}
		if firstID == "" {
			firstID = res.id
		} else {
			assert.Equal(t, firstID, res.id)
		}
	}
	assert.Equal(t, 1, createdCount)

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cron_schedules`).Scan(&count))
	assert.Equal(t, 1, count)
}

func TestUpdateEventTriggerAndWatchState_Errors(t *testing.T) {
	t.Parallel()
	db := openStoreTestDB(t)
	ctx := t.Context()

	require.ErrorContains(t, UpdateEventTrigger(ctx, nil, model.EventTrigger{ID: "ev-1"}), "database is nil")
	require.ErrorContains(t, UpdateEventTrigger(ctx, db, model.EventTrigger{ID: "  "}), "id cannot be empty")
	require.ErrorContains(t, UpdateEventWatchState(ctx, db, "ev-1", map[string]any{"bad": make(chan int)}), "watch_state must be valid JSON")

	require.NoError(t, InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:        "ev-eff",
		ChannelID: "123",
		Source:    "flux",
		Target:    "t",
		EventType: "ev",
		Prompt:    "p",
		Effort:    "high",
	}))
	require.NoError(t, UpdateEventTrigger(ctx, db, model.EventTrigger{
		ID:        "ev-eff",
		ChannelID: "123",
		Source:    "flux",
		Target:    "t",
		EventType: "ev",
		Prompt:    "p",
		Effort:    "invalid",
	}))
	got, err := GetEventTrigger(ctx, db, "ev-eff")
	require.NoError(t, err)
	assert.Equal(t, "medium", got.Effort)
}
