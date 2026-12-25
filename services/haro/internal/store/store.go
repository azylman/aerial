// Package store is the Layer-2 persistence package for haro schedule and
// run records. It owns the schedule/run core of the former root db.go:
// connection setup, cron/one-shot/heartbeat schedule CRUD, due-scan and
// next-run advancement, schedule-run records, and summary/run-list queries.
// SQL text, scan order, and error strings are byte-identical to the root
// implementation this package was extracted from. It imports Layer-0
// packages internal/model (row types, constants) and internal/config
// (Config, DefaultTimezone) only. Event-trigger persistence (Vanadis URL
// accessors, live-target validation, event_triggers CRUD/claim) lives in
// events.go; root db.go keeps zero-logic wrappers until the haro-07b purge.
package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
)

const errDomain = "haro.store"

// ErrActiveCronScheduleConflict is returned when updating a recurring cron schedule
// would duplicate another enabled schedule's active uniqueness key.
var ErrActiveCronScheduleConflict = errors.New("active cron schedule already exists")

const (
	uqCronSchedulesActiveTitled   = "uq_cron_schedules_active_titled"
	uqCronSchedulesActiveUntitled = "uq_cron_schedules_active_untitled"
)

func trimmedPtrValue(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func wrapCronScheduleConflict(ctx context.Context, database *sql.DB, id string, channelID, cronExpr, timezone, titlePrefix, prompt *string, err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != "23505" || (pgErr.ConstraintName != uqCronSchedulesActiveTitled && pgErr.ConstraintName != uqCronSchedulesActiveUntitled) {
		return err
	}
	hasTitle := titlePrefix != nil
	var titleVal string
	if hasTitle {
		titleVal = strings.TrimSpace(*titlePrefix)
	}
	const lookupQuery = `
		WITH curr AS (
			SELECT id, agent,
			       COALESCE(NULLIF($2, ''), target_id) AS target_id,
			       COALESCE(NULLIF($3, ''), cron_expr) AS cron_expr,
			       COALESCE(NULLIF($4, ''), timezone) AS timezone,
			       CASE WHEN $5 THEN $6 ELSE title_prefix END AS title_prefix,
			       COALESCE(NULLIF($7, ''), prompt) AS prompt
			FROM cron_schedules
			WHERE id = $1
		)
		SELECT cs.id
		FROM cron_schedules cs
		JOIN curr ON cs.id <> curr.id
		         AND cs.enabled = TRUE
		         AND cs.agent = curr.agent
		         AND cs.target_id = curr.target_id
		         AND cs.cron_expr = curr.cron_expr
		         AND cs.timezone = curr.timezone
		         AND cs.title_prefix = curr.title_prefix
		         AND (curr.title_prefix <> '' OR (md5(cs.prompt) = md5(curr.prompt) AND cs.prompt = curr.prompt))
		ORDER BY cs.created_at ASC, cs.id ASC
		LIMIT 1`
	var conflictID string
	if qErr := database.QueryRowContext(ctx, lookupQuery, id, trimmedPtrValue(channelID), trimmedPtrValue(cronExpr), trimmedPtrValue(timezone), hasTitle, titleVal, trimmedPtrValue(prompt)).Scan(&conflictID); qErr == nil && conflictID != "" {
		return oops.In(errDomain).With("schedule_id", id, "conflicting_schedule_id", conflictID).Wrapf(ErrActiveCronScheduleConflict, "an enabled recurring schedule with the same identity already exists (id: %s); disable or update that schedule first", conflictID)
	}
	return oops.In(errDomain).With("schedule_id", id).Wrapf(ErrActiveCronScheduleConflict, "an enabled recurring schedule with the same identity already exists; disable or update that schedule first")
}

// OpenDB opens the scheduler database from cfg.
func OpenDB(ctx context.Context, cfg *config.Config) (*sql.DB, error) {
	if cfg == nil {
		return nil, oops.In(errDomain).Errorf("config cannot be nil")
	}
	return pgutil.OpenSQL(ctx, cfg.DatabaseURL, pgutil.SQLOptions{
		MaxOpenConns:    10,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		ConnMaxIdleTime: 5 * time.Minute,
	})
}

func normCtxAndDB(ctx context.Context, database *sql.DB) (context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if database == nil {
		return nil, oops.In(errDomain).Errorf("database is nil")
	}
	return ctx, nil
}

// NormalizeScheduleEffort normalizes a schedule effort tier for storage:
// valid low/medium/high values pass through (lowercased and trimmed);
// empty or invalid values fall back to medium. This is explicitly DISTINCT
// from model.NormalizeEffort, which defaults empty to low and errors on
// invalid input - never substitute one for the other.
func NormalizeScheduleEffort(effort string) string {
	switch eff := strings.ToLower(strings.TrimSpace(effort)); eff {
	case model.EffortLow, model.EffortMedium, model.EffortHigh:
		return eff
	default:
		return model.EffortMedium
	}
}

func normalizeWatchStateArg(raw json.RawMessage) (sql.NullString, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return sql.NullString{}, nil
	}
	if !json.Valid(trimmed) {
		return sql.NullString{}, oops.In(errDomain).Errorf("watch_state must be valid JSON")
	}
	return sql.NullString{String: string(trimmed), Valid: true}, nil
}

func cloneWatchState(raw []byte) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	out := make(json.RawMessage, len(trimmed))
	copy(out, trimmed)
	return out
}

func defaultMaxConsecutiveFailures(n int) int {
	if n <= 0 {
		return model.DefaultMaxConsecutiveFailures
	}
	return n
}

// InsertCronSchedule persists a new cron schedule row.
func InsertCronSchedule(ctx context.Context, database *sql.DB, c model.CronSchedule) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	if c.Timezone == "" {
		c.Timezone = config.DefaultTimezone
	}
	c.Agent = model.NormalizeAgent(c.Agent)
	watchStateArg, err := normalizeWatchStateArg(c.WatchState)
	if err != nil {
		return err
	}
	query := `INSERT INTO cron_schedules (id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, effort, silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`
	_, err = database.ExecContext(ctx, query, c.ID, c.Agent, c.TargetID, c.TitlePrefix, c.CronExpr, c.Prompt, c.Timezone, c.NextRunAt, c.Enabled, c.CreatedAt, NormalizeScheduleEffort(c.Effort), c.Silent, c.LastCompletedAt, watchStateArg, c.ConsecutiveFailures, defaultMaxConsecutiveFailures(c.MaxConsecutiveFailures))
	return err
}

// InsertOrGetCronSchedule atomically inserts a new enabled cron schedule row or
// returns the oldest existing enabled schedule matching the same logical
// identity enforced by partial unique indexes uq_cron_schedules_active_titled
// and uq_cron_schedules_active_untitled. When title_prefix is non-empty,
// identity is (agent, target_id, cron_expr, timezone, title_prefix); otherwise
// it is (agent, target_id, cron_expr, timezone, prompt) with an empty
// title_prefix.
//
// It returns (row, created, err) where created is true when c was inserted and
// false when an existing matching active schedule was returned unchanged.
func InsertOrGetCronSchedule(ctx context.Context, database *sql.DB, c model.CronSchedule) (model.CronSchedule, bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return model.CronSchedule{}, false, err
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = config.DefaultTimezone
	} else {
		c.Timezone = strings.TrimSpace(c.Timezone)
	}
	c.Agent = model.NormalizeAgent(c.Agent)
	c.TargetID = strings.TrimSpace(c.TargetID)
	c.TitlePrefix = strings.TrimSpace(c.TitlePrefix)
	c.CronExpr = strings.TrimSpace(c.CronExpr)
	c.Prompt = strings.TrimSpace(c.Prompt)
	c.Effort = NormalizeScheduleEffort(c.Effort)
	c.MaxConsecutiveFailures = defaultMaxConsecutiveFailures(c.MaxConsecutiveFailures)
	watchStateArg, err := normalizeWatchStateArg(c.WatchState)
	if err != nil {
		return model.CronSchedule{}, false, err
	}

	var insertQuery, existingQuery, matchArg string
	if c.TitlePrefix != "" {
		insertQuery = `INSERT INTO cron_schedules (id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, effort, silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) ON CONFLICT (agent, target_id, cron_expr, timezone, title_prefix) WHERE enabled = TRUE AND title_prefix <> '' DO NOTHING`
		existingQuery = `SELECT id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures FROM cron_schedules WHERE enabled = TRUE AND agent = $1 AND target_id = $2 AND cron_expr = $3 AND timezone = $4 AND title_prefix = $5 ORDER BY created_at ASC, id ASC LIMIT 1`
		matchArg = c.TitlePrefix
	} else {
		insertQuery = `INSERT INTO cron_schedules (id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, effort, silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) ON CONFLICT (agent, target_id, cron_expr, timezone, md5(prompt)) WHERE enabled = TRUE AND title_prefix = '' DO NOTHING`
		existingQuery = `SELECT id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures FROM cron_schedules WHERE enabled = TRUE AND agent = $1 AND target_id = $2 AND cron_expr = $3 AND timezone = $4 AND title_prefix = '' AND md5(prompt) = md5($5) AND prompt = $5 ORDER BY created_at ASC, id ASC LIMIT 1`
		matchArg = c.Prompt
	}

	for range 2 {
		res, execErr := database.ExecContext(ctx, insertQuery, c.ID, c.Agent, c.TargetID, c.TitlePrefix, c.CronExpr, c.Prompt, c.Timezone, c.NextRunAt, c.Enabled, c.CreatedAt, c.Effort, c.Silent, c.LastCompletedAt, watchStateArg, c.ConsecutiveFailures, c.MaxConsecutiveFailures)
		if execErr != nil {
			return model.CronSchedule{}, false, oops.In(errDomain).Wrapf(execErr, "failed to insert cron schedule")
		}
		rowsAffected, raErr := res.RowsAffected()
		if raErr != nil {
			return model.CronSchedule{}, false, oops.In(errDomain).Wrapf(raErr, "failed to determine rows affected")
		}
		if rowsAffected > 0 {
			return c, true, nil
		}

		existing, qErr := scanCronSchedule(database.QueryRowContext(ctx, existingQuery, c.Agent, c.TargetID, c.CronExpr, c.Timezone, matchArg))
		if qErr == nil {
			return existing, false, nil
		}
		if !errors.Is(qErr, sql.ErrNoRows) {
			return model.CronSchedule{}, false, oops.In(errDomain).Wrapf(qErr, "failed to check existing cron schedule")
		}
	}
	return model.CronSchedule{}, false, oops.In(errDomain).Errorf("conflicting active cron schedule vanished during lookup")
}

// InsertOneShotSchedule persists a new one-shot schedule row.
func InsertOneShotSchedule(ctx context.Context, database *sql.DB, s model.OneShotSchedule) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = time.Now().UTC()
	}
	s.Agent = model.NormalizeAgent(s.Agent)
	query := `INSERT INTO one_shot_schedules (id, agent, thread_id, prompt, run_at, created_at, effort, silent) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`
	_, err = database.ExecContext(ctx, query, s.ID, s.Agent, s.ThreadID, s.Prompt, s.RunAt, s.CreatedAt, NormalizeScheduleEffort(s.Effort), s.Silent)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanCronSchedule(r rowScanner) (model.CronSchedule, error) {
	var c model.CronSchedule
	var lastCompletedAt sql.NullTime
	var rawWatchState []byte
	err := r.Scan(&c.ID, &c.Agent, &c.TargetID, &c.TitlePrefix, &c.CronExpr, &c.Prompt, &c.Timezone, &c.NextRunAt, &c.Enabled, &c.CreatedAt, &c.Effort, &c.Silent, &lastCompletedAt, &rawWatchState, &c.ConsecutiveFailures, &c.MaxConsecutiveFailures)
	if err != nil {
		return c, err
	}
	c.Agent = model.NormalizeAgent(c.Agent)
	if lastCompletedAt.Valid {
		t := lastCompletedAt.Time
		c.LastCompletedAt = &t
	}
	c.WatchState = cloneWatchState(rawWatchState)
	return c, nil
}

func scanOneShotSchedule(r rowScanner) (model.OneShotSchedule, error) {
	var s model.OneShotSchedule
	err := r.Scan(&s.ID, &s.Agent, &s.ThreadID, &s.Prompt, &s.RunAt, &s.CreatedAt, &s.Effort, &s.Silent)
	s.Agent = model.NormalizeAgent(s.Agent)
	return s, err
}

func querySchedules[T any](ctx context.Context, database *sql.DB, baseQuery, filterCol, targetID, agentFilter, orderCol string, scanFn func(rowScanner) (T, error)) ([]T, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	query := baseQuery
	var args []any
	sep := " WHERE "
	if strings.Contains(query, "WHERE") {
		sep = " AND "
	}
	if targetID = strings.TrimSpace(targetID); targetID != "" {
		args = append(args, targetID)
		query = fmt.Sprintf("%s%s%s = $%d", query, sep, filterCol, len(args))
		sep = " AND "
	}
	if agentFilter = strings.TrimSpace(agentFilter); agentFilter != "" && agentFilter != "*" {
		args = append(args, agentFilter)
		query = fmt.Sprintf("%s%sagent = $%d", query, sep, len(args))
	}
	query = fmt.Sprintf("%s ORDER BY %s ASC", query, orderCol)
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []T
	for rows.Next() {
		item, err := scanFn(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	return results, rows.Err()
}

// ListCronSchedules lists enabled cron schedules, optionally filtered by target and agent.
func ListCronSchedules(ctx context.Context, database *sql.DB, targetID string, agent ...string) ([]model.CronSchedule, error) {
	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = agent[0]
	}
	baseQuery := `SELECT id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures FROM cron_schedules WHERE enabled = TRUE`
	return querySchedules(ctx, database, baseQuery, "target_id", targetID, agentFilter, "created_at", scanCronSchedule)
}

// ListOneShotSchedules lists one-shot schedules, optionally filtered by thread and agent.
func ListOneShotSchedules(ctx context.Context, database *sql.DB, targetID string, agent ...string) ([]model.OneShotSchedule, error) {
	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = agent[0]
	}
	baseQuery := `SELECT id, agent, thread_id, prompt, run_at, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent FROM one_shot_schedules`
	return querySchedules(ctx, database, baseQuery, "thread_id", targetID, agentFilter, "run_at", scanOneShotSchedule)
}

func getScheduleByID[T any](ctx context.Context, database *sql.DB, id, label, query string, scanFn func(rowScanner) (T, error)) (*T, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}
	row := database.QueryRowContext(ctx, query, id)
	item, err := scanFn(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, oops.In(errDomain).With("schedule_id", id).Wrapf(sql.ErrNoRows, "%s schedule %q not found", label, id)
		}
		return nil, err
	}
	return &item, nil
}

// GetCronSchedule fetches a cron schedule by id.
func GetCronSchedule(ctx context.Context, database *sql.DB, id string) (*model.CronSchedule, error) {
	query := `SELECT id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent, last_completed_at, watch_state, consecutive_failures, max_consecutive_failures FROM cron_schedules WHERE id = $1`
	return getScheduleByID(ctx, database, id, model.ScheduleTypeCron, query, scanCronSchedule)
}

// GetOneShotSchedule fetches a one-shot schedule by id.
func GetOneShotSchedule(ctx context.Context, database *sql.DB, id string) (*model.OneShotSchedule, error) {
	query := `SELECT id, agent, thread_id, prompt, run_at, created_at, COALESCE(NULLIF(effort, ''), 'medium'), silent FROM one_shot_schedules WHERE id = $1`
	return getScheduleByID(ctx, database, id, "one-shot", query, scanOneShotSchedule)
}

func execScheduleUpdate(ctx context.Context, database *sql.DB, label, id, query string, args ...any) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}
	res, err := database.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to determine rows affected")
	}
	if rowsAffected == 0 {
		return oops.In(errDomain).With("schedule_id", id).Wrapf(sql.ErrNoRows, "%s schedule %q not found", label, id)
	}
	return nil
}

// UpdateCronSchedule patches selected cron schedule columns.
func UpdateCronSchedule(ctx context.Context, database *sql.DB, id string, channelID, effort, cronExpr, prompt, titlePrefix, timezone *string, nextRunAt *time.Time, enabled, silent *bool) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	if id = strings.TrimSpace(id); id == "" {
		return oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}

	var sets []string
	var args []any
	addSet := func(col string, val *string) {
		if val != nil && strings.TrimSpace(*val) != "" {
			args = append(args, strings.TrimSpace(*val))
			sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
		}
	}
	addSet("target_id", channelID)
	if effort != nil {
		args = append(args, NormalizeScheduleEffort(*effort))
		sets = append(sets, fmt.Sprintf("effort = $%d", len(args)))
	}
	addSet("cron_expr", cronExpr)
	addSet("prompt", prompt)
	if titlePrefix != nil {
		args = append(args, strings.TrimSpace(*titlePrefix))
		sets = append(sets, fmt.Sprintf("title_prefix = $%d", len(args)))
	}
	addSet("timezone", timezone)
	if nextRunAt != nil && !nextRunAt.IsZero() {
		args = append(args, *nextRunAt)
		sets = append(sets, fmt.Sprintf("next_run_at = $%d", len(args)))
	}
	if enabled != nil {
		args = append(args, *enabled)
		sets = append(sets, fmt.Sprintf("enabled = $%d", len(args)))
		if *enabled {
			sets = append(sets, "consecutive_failures = 0")
		}
	}
	if silent != nil {
		args = append(args, *silent)
		sets = append(sets, fmt.Sprintf("silent = $%d", len(args)))
	}

	if len(sets) == 0 {
		return ctx.Err()
	}

	args = append(args, id)
	query := fmt.Sprintf("UPDATE cron_schedules SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args))
	res, err := database.ExecContext(ctx, query, args...)
	if err != nil {
		return wrapCronScheduleConflict(ctx, database, id, channelID, cronExpr, timezone, titlePrefix, prompt, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to determine rows affected")
	}
	if rowsAffected == 0 {
		return oops.In(errDomain).With("schedule_id", id).Errorf("cron schedule %q not found", id)
	}
	return nil
}

// DeleteSchedule deletes a schedule id from every schedule table.
func DeleteSchedule(ctx context.Context, database *sql.DB, scheduleID string) (bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return false, err
	}
	var total int64
	for _, tbl := range []string{"cron_schedules", "one_shot_schedules", "event_triggers"} {
		res, err := database.ExecContext(ctx, "DELETE FROM "+tbl+" WHERE id = $1", scheduleID)
		if err != nil {
			return false, err
		}
		rows, err := res.RowsAffected()
		if err != nil {
			log.Printf("[Scheduler DB] Warning getting %s rows affected: %v", tbl, err)
		}
		total += rows
	}
	return total > 0, nil
}

func advanceScheduleNextRun(ctx context.Context, database *sql.DB, table, label, id string, nextRun time.Time) error {
	query := fmt.Sprintf("UPDATE %s SET next_run_at = $1 WHERE id = $2", table)
	return execScheduleUpdate(ctx, database, label, id, query, nextRun, strings.TrimSpace(id))
}

// AdvanceCronNextRun moves a cron schedule's next run timestamp.
func AdvanceCronNextRun(ctx context.Context, database *sql.DB, id string, nextRun time.Time) error {
	return advanceScheduleNextRun(ctx, database, "cron_schedules", model.ScheduleTypeCron, id, nextRun)
}

// AdvanceCronLastCompletedAt advances a cron schedule's watermark monotonically.
func AdvanceCronLastCompletedAt(ctx context.Context, database *sql.DB, id string, completedAt time.Time) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}
	query := `UPDATE cron_schedules SET last_completed_at = GREATEST(COALESCE(last_completed_at, $1), $1) WHERE id = $2`
	return execScheduleUpdate(ctx, database, model.ScheduleTypeCron, id, query, completedAt, id)
}

// UpdateCronWatchState updates the JSONB watch_state column for a cron schedule.
func UpdateCronWatchState(ctx context.Context, database *sql.DB, id string, watchState json.RawMessage) error {
	watchStateArg, err := normalizeWatchStateArg(watchState)
	if err != nil {
		return err
	}
	query := `UPDATE cron_schedules SET watch_state = $1 WHERE id = $2`
	return execScheduleUpdate(ctx, database, model.ScheduleTypeCron, id, query, watchStateArg, strings.TrimSpace(id))
}

// RecordCronRunOutcome updates consecutive_failures for a recurring cron schedule.
// On success it resets consecutive_failures to 0. On failure it increments
// consecutive_failures and disables the schedule (enabled = false) once
// consecutive_failures reaches max_consecutive_failures (when > 0).
func RecordCronRunOutcome(ctx context.Context, database *sql.DB, scheduleID string, succeeded bool) (int, bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return 0, false, err
	}
	id := strings.TrimSpace(scheduleID)
	if id == "" {
		return 0, false, oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}

	if succeeded {
		var failures int
		err = database.QueryRowContext(ctx,
			`UPDATE cron_schedules SET consecutive_failures = 0 WHERE id = $1 RETURNING consecutive_failures`,
			id,
		).Scan(&failures)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, false, oops.In(errDomain).With("schedule_id", id).Wrapf(sql.ErrNoRows, "cron schedule %q not found", id)
			}
			return 0, false, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to reset consecutive failures")
		}
		return failures, false, nil
	}

	var failures int
	var autoPaused bool
	err = database.QueryRowContext(ctx, `
		UPDATE cron_schedules
		SET consecutive_failures = consecutive_failures + 1,
		    enabled = CASE WHEN max_consecutive_failures > 0 AND consecutive_failures + 1 >= max_consecutive_failures THEN FALSE ELSE enabled END
		WHERE id = $1
		RETURNING consecutive_failures, (max_consecutive_failures > 0 AND consecutive_failures >= max_consecutive_failures)`,
		id,
	).Scan(&failures, &autoPaused)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, oops.In(errDomain).With("schedule_id", id).Wrapf(sql.ErrNoRows, "cron schedule %q not found", id)
		}
		return 0, false, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to record cron run failure")
	}
	return failures, autoPaused, nil
}

// RecordScheduleRunAndOutcome atomically upserts r into schedule_runs and, when
// trackCronOutcome is true and r is a terminal run (completed/failed), updates
// cron_schedules.consecutive_failures at most once per run ID. Retrying with
// the same r.ID does not double-count failures.
func RecordScheduleRunAndOutcome(ctx context.Context, database *sql.DB, r model.ScheduleRun, trackCronOutcome bool) (int, bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return 0, false, err
	}
	if strings.TrimSpace(r.ID) == "" {
		return 0, false, oops.In(errDomain).Errorf("run id cannot be empty")
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Now().UTC()
	}

	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, oops.In(errDomain).Wrapf(err, "failed to begin schedule run transaction")
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			log.Printf("[Scheduler DB] Warning rolling back schedule run tx: %v", rbErr)
		}
	}()

	upsertQuery := `INSERT INTO schedule_runs (id, agent, schedule_id, schedule_type, message_id, target_id, thread_id, title, prompt, status, started_at, completed_at, duration_ms, error, effort) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) ON CONFLICT (id) DO UPDATE SET
		agent = EXCLUDED.agent,
		schedule_id = EXCLUDED.schedule_id,
		schedule_type = EXCLUDED.schedule_type,
		message_id = EXCLUDED.message_id,
		target_id = EXCLUDED.target_id,
		thread_id = EXCLUDED.thread_id,
		title = EXCLUDED.title,
		prompt = EXCLUDED.prompt,
		status = EXCLUDED.status,
		started_at = EXCLUDED.started_at,
		completed_at = EXCLUDED.completed_at,
		duration_ms = EXCLUDED.duration_ms,
		error = EXCLUDED.error,
		effort = EXCLUDED.effort
		RETURNING (xmax = 0)`

	var inserted bool
	if err = tx.QueryRowContext(ctx, upsertQuery,
		r.ID,
		model.NormalizeAgent(r.Agent),
		r.ScheduleID,
		r.ScheduleType,
		r.MessageID,
		r.TargetID,
		r.ThreadID,
		r.Title,
		r.Prompt,
		r.Status,
		r.StartedAt,
		r.CompletedAt,
		r.DurationMs,
		r.Error,
		NormalizeScheduleEffort(r.Effort),
	).Scan(&inserted); err != nil {
		return 0, false, oops.In(errDomain).Wrapf(err, "failed to upsert schedule run")
	}

	var failures int
	var autoPaused bool
	if trackCronOutcome && (r.Status == model.StatusCompleted || r.Status == model.StatusFailed) {
		failures, autoPaused, err = recordCronOutcomeTx(ctx, tx, strings.TrimSpace(r.ScheduleID), r.Status, inserted)
		if err != nil {
			return 0, false, err
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, false, oops.In(errDomain).Wrapf(err, "failed to commit schedule run transaction")
	}
	return failures, autoPaused, nil
}

func recordCronOutcomeTx(ctx context.Context, tx *sql.Tx, schedID, status string, inserted bool) (int, bool, error) {
	if schedID == "" {
		return 0, false, nil
	}
	var failures int
	var autoPaused bool
	var err error
	switch {
	case !inserted:
		err = tx.QueryRowContext(ctx, `
			SELECT consecutive_failures, (NOT enabled AND max_consecutive_failures > 0 AND consecutive_failures >= max_consecutive_failures)
			FROM cron_schedules
			WHERE id = $1`,
			schedID,
		).Scan(&failures, &autoPaused)
	case status == model.StatusCompleted:
		err = tx.QueryRowContext(ctx,
			`UPDATE cron_schedules SET consecutive_failures = 0 WHERE id = $1 RETURNING consecutive_failures`,
			schedID,
		).Scan(&failures)
	default:
		err = tx.QueryRowContext(ctx, `
			UPDATE cron_schedules
			SET consecutive_failures = consecutive_failures + 1,
			    enabled = CASE WHEN max_consecutive_failures > 0 AND consecutive_failures + 1 >= max_consecutive_failures THEN FALSE ELSE enabled END
			WHERE id = $1
			RETURNING consecutive_failures, (max_consecutive_failures > 0 AND consecutive_failures >= max_consecutive_failures)`,
			schedID,
		).Scan(&failures, &autoPaused)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, oops.In(errDomain).With("schedule_id", schedID).Wrapf(err, "failed to record cron outcome")
	}
	return failures, autoPaused, nil
}

func deleteByID(ctx context.Context, database *sql.DB, query, emptyErrMsg, errPrefix, id string) (bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return false, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, oops.In(errDomain).Errorf("%s", emptyErrMsg)
	}
	res, err := database.ExecContext(ctx, query, id)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "%s", errPrefix)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "%s: failed to determine rows affected", errPrefix)
	}
	return rowsAffected > 0, nil
}

// DeleteOneShotSchedule removes a one-shot schedule by id.
func DeleteOneShotSchedule(ctx context.Context, database *sql.DB, id string) (bool, error) {
	return deleteByID(ctx, database, "DELETE FROM one_shot_schedules WHERE id = $1", "schedule_id cannot be empty", "failed to delete one-shot schedule", id)
}

// CreateScheduleRun records a new schedule execution attempt.
func CreateScheduleRun(ctx context.Context, database *sql.DB, r model.ScheduleRun) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	if strings.TrimSpace(r.ID) == "" {
		return oops.In(errDomain).Errorf("run id cannot be empty")
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Now().UTC()
	}
	query := `INSERT INTO schedule_runs (id, agent, schedule_id, schedule_type, message_id, target_id, thread_id, title, prompt, status, started_at, completed_at, duration_ms, error, effort) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) ON CONFLICT (id) DO UPDATE SET
		agent = EXCLUDED.agent,
		schedule_id = EXCLUDED.schedule_id,
		schedule_type = EXCLUDED.schedule_type,
		message_id = EXCLUDED.message_id,
		target_id = EXCLUDED.target_id,
		thread_id = EXCLUDED.thread_id,
		title = EXCLUDED.title,
		prompt = EXCLUDED.prompt,
		status = EXCLUDED.status,
		started_at = EXCLUDED.started_at,
		completed_at = EXCLUDED.completed_at,
		duration_ms = EXCLUDED.duration_ms,
		error = EXCLUDED.error,
		effort = EXCLUDED.effort`
	_, err = database.ExecContext(ctx, query,
		r.ID,
		model.NormalizeAgent(r.Agent),
		r.ScheduleID,
		r.ScheduleType,
		r.MessageID,
		r.TargetID,
		r.ThreadID,
		r.Title,
		r.Prompt,
		r.Status,
		r.StartedAt,
		r.CompletedAt,
		r.DurationMs,
		r.Error,
		NormalizeScheduleEffort(r.Effort),
	)
	return err
}

// HasRunningHeartbeatRun reports whether a heartbeat has a running run since a cutoff.
func HasRunningHeartbeatRun(ctx context.Context, database *sql.DB, scheduleID string, since time.Time) (bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return false, err
	}
	scheduleID = strings.TrimSpace(scheduleID)
	if scheduleID == "" {
		return false, nil
	}
	query := `SELECT COUNT(*) FROM schedule_runs WHERE schedule_id = $1 AND schedule_type IN ('cron', 'heartbeat') AND status = 'running' AND started_at >= $2`
	var count int
	err = database.QueryRowContext(ctx, query, scheduleID, since).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

const scheduleRunColumns = `id, agent, schedule_id, schedule_type, COALESCE(message_id, ''), COALESCE(target_id, ''), COALESCE(thread_id, ''), COALESCE(title, ''), COALESCE(prompt, ''), status, started_at, completed_at, COALESCE(duration_ms, 0), COALESCE(error, ''), COALESCE(effort, 'medium')`

// GetScheduleRunByDispatchID fetches the newest schedule run whose stored
// dispatch ID (message_id) matches the ID haro sent to eri, so a dispatch
// outcome resolves the exact run row that started it.
func GetScheduleRunByDispatchID(ctx context.Context, database *sql.DB, dispatchID string) (*model.ScheduleRun, error) {
	return getScheduleRunWhere(ctx, database, "dispatch id", dispatchID, `SELECT `+scheduleRunColumns+` FROM schedule_runs WHERE message_id = $1 ORDER BY started_at DESC, id DESC LIMIT 1`)
}

func getScheduleRunWhere(ctx context.Context, database *sql.DB, label, key, query string) (*model.ScheduleRun, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, oops.In(errDomain).Errorf("%s cannot be empty", label)
	}
	var r model.ScheduleRun
	var completedAt sql.NullTime
	row := database.QueryRowContext(ctx, query, key)
	err = row.Scan(&r.ID, &r.Agent, &r.ScheduleID, &r.ScheduleType, &r.MessageID, &r.TargetID, &r.ThreadID, &r.Title, &r.Prompt, &r.Status, &r.StartedAt, &completedAt, &r.DurationMs, &r.Error, &r.Effort)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, oops.In(errDomain).Wrapf(sql.ErrNoRows, "schedule run %q not found", key)
		}
		return nil, err
	}
	r.Agent = model.NormalizeAgent(r.Agent)
	if completedAt.Valid {
		t := completedAt.Time
		r.CompletedAt = &t
	}
	return &r, nil
}

// GetScheduleAgent finds the owning agent of a schedule across cron, one-shot, and event trigger tables.
func GetScheduleAgent(ctx context.Context, database *sql.DB, id string) (string, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", oops.In(errDomain).Errorf("schedule_id cannot be empty")
	}
	for _, tbl := range []string{"cron_schedules", "one_shot_schedules", "event_triggers"} {
		query := fmt.Sprintf("SELECT agent FROM %s WHERE id = $1", tbl)
		var agent string
		err := database.QueryRowContext(ctx, query, id).Scan(&agent)
		if err == nil {
			return model.NormalizeAgent(agent), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	return "", oops.In(errDomain).With("schedule_id", id).Wrapf(sql.ErrNoRows, "schedule %q not found", id)
}

// UpdateScheduleRunOutcome records the terminal outcome of a schedule run.
func UpdateScheduleRunOutcome(ctx context.Context, database *sql.DB, id, status, errStr string, completedAt time.Time, durationMs int64) error {
	query := `UPDATE schedule_runs SET status = $1, error = $2, completed_at = $3, duration_ms = $4 WHERE id = $5`
	return execScheduleUpdate(ctx, database, "schedule run", id, query, status, errStr, completedAt, durationMs, strings.TrimSpace(id))
}

// PruneScheduleRuns deletes runs older than maxAge or beyond maxCount newest.
func PruneScheduleRuns(ctx context.Context, database *sql.DB, maxCount int, maxAge time.Duration, now time.Time) (int64, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return 0, err
	}
	cutoff := now.Add(-maxAge)
	query := `DELETE FROM schedule_runs WHERE started_at < $1 OR id NOT IN (SELECT id FROM schedule_runs ORDER BY started_at DESC, id DESC LIMIT $2)`
	res, err := database.ExecContext(ctx, query, cutoff, maxCount)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func findEarliestNextRun(crons []model.CronSchedule, oneshots []model.OneShotSchedule) *time.Time {
	var earliest *time.Time
	for _, c := range crons {
		if !c.NextRunAt.IsZero() && (earliest == nil || c.NextRunAt.Before(*earliest)) {
			t := c.NextRunAt
			earliest = &t
		}
	}
	for _, o := range oneshots {
		if !o.RunAt.IsZero() && (earliest == nil || o.RunAt.Before(*earliest)) {
			t := o.RunAt
			earliest = &t
		}
	}
	return earliest
}

func compute24hRunMetrics(ctx context.Context, database *sql.DB, agent ...string) (int, float64, error) {
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = strings.TrimSpace(agent[0])
	}

	query := `SELECT status FROM schedule_runs WHERE started_at >= $1`
	var rows *sql.Rows
	var err error
	if agentFilter != "" && agentFilter != "*" {
		query += ` AND agent = $2`
		rows, err = database.QueryContext(ctx, query, cutoff, agentFilter)
	} else {
		rows, err = database.QueryContext(ctx, query, cutoff)
	}
	if err != nil {
		return 0, 0, oops.In(errDomain).Wrapf(err, "failed to query schedule runs for 24h metrics")
	}
	defer rows.Close()

	totalRuns := 0
	successCount := 0
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			return 0, 0, oops.In(errDomain).Wrapf(err, "failed to scan schedule run status")
		}
		totalRuns++
		normStatus := strings.ToLower(strings.TrimSpace(status))
		if normStatus == model.StatusCompleted || normStatus == "enqueued" || normStatus == model.StatusSuccess {
			successCount++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, oops.In(errDomain).Wrapf(err, "error iterating schedule runs")
	}

	rate := 0.0
	if totalRuns > 0 {
		rate = math.Round((float64(successCount)/float64(totalRuns))*1000) / 10
	}
	return totalRuns, rate, nil
}

// GetScheduleSummaryMetrics computes summary metrics across all schedules and runs in the last 24 hours.
func GetScheduleSummaryMetrics(ctx context.Context, database *sql.DB, agent ...string) (model.ScheduleSummaryMetrics, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return model.ScheduleSummaryMetrics{}, err
	}

	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = strings.TrimSpace(agent[0])
	}

	crons, err := ListCronSchedules(ctx, database, "", agentFilter)
	if err != nil {
		return model.ScheduleSummaryMetrics{}, oops.In(errDomain).Wrapf(err, "failed to list cron schedules")
	}
	oneshots, err := ListOneShotSchedules(ctx, database, "", agentFilter)
	if err != nil {
		return model.ScheduleSummaryMetrics{}, oops.In(errDomain).Wrapf(err, "failed to list one-shot schedules")
	}

	totalRuns, successRate, err := compute24hRunMetrics(ctx, database, agentFilter)
	if err != nil {
		return model.ScheduleSummaryMetrics{}, err
	}

	return model.ScheduleSummaryMetrics{
		TotalActive:    len(crons) + len(oneshots),
		CronCount:      len(crons),
		OneShotCount:   len(oneshots),
		TotalRuns24h:   totalRuns,
		NextRunAt:      findEarliestNextRun(crons, oneshots),
		SuccessRate24h: successRate,
	}, nil
}

// GetScheduleRunsPaginated fetches a paginated, filtered slice of schedule runs and the total count.
func GetScheduleRunsPaginated(ctx context.Context, database *sql.DB, limit, offset int, scheduleID, status string, agent ...string) ([]model.ScheduleRunJSON, int, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, 0, err
	}

	if limit <= 0 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = strings.TrimSpace(agent[0])
	}

	whereClause := " WHERE 1=1"
	var filterArgs []any
	if trimmedID := strings.TrimSpace(scheduleID); trimmedID != "" {
		filterArgs = append(filterArgs, trimmedID)
		whereClause += fmt.Sprintf(" AND schedule_id = $%d", len(filterArgs))
	}
	if trimmedStatus := strings.TrimSpace(status); trimmedStatus != "" {
		filterArgs = append(filterArgs, trimmedStatus)
		whereClause += fmt.Sprintf(" AND LOWER(status) = LOWER($%d)", len(filterArgs))
	}
	if agentFilter != "" && agentFilter != "*" {
		filterArgs = append(filterArgs, agentFilter)
		whereClause += fmt.Sprintf(" AND agent = $%d", len(filterArgs))
	}

	countQuery := "SELECT COUNT(*) FROM schedule_runs" + whereClause
	var total int
	if err = database.QueryRowContext(ctx, countQuery, filterArgs...).Scan(&total); err != nil {
		return nil, 0, oops.In(errDomain).Wrapf(err, "failed to count schedule runs")
	}

	selectArgs := make([]any, len(filterArgs), len(filterArgs)+2)
	copy(selectArgs, filterArgs)
	selectArgs = append(selectArgs, limit, offset)
	limitParam := len(selectArgs) - 1
	offsetParam := len(selectArgs)

	selectQuery := fmt.Sprintf("SELECT id, agent, schedule_id, schedule_type, COALESCE(message_id, ''), COALESCE(target_id, ''), COALESCE(thread_id, ''), COALESCE(title, ''), COALESCE(prompt, ''), started_at, completed_at, COALESCE(duration_ms, 0), status, COALESCE(error, '') FROM schedule_runs%s ORDER BY started_at DESC LIMIT $%d OFFSET $%d", whereClause, limitParam, offsetParam)

	rows, err := database.QueryContext(ctx, selectQuery, selectArgs...)
	if err != nil {
		return nil, 0, oops.In(errDomain).Wrapf(err, "failed to query schedule runs")
	}
	defer rows.Close()

	runs := make([]model.ScheduleRunJSON, 0)
	for rows.Next() {
		var r model.ScheduleRunJSON
		var completedAt sql.NullTime
		if err := rows.Scan(
			&r.ID,
			&r.Agent,
			&r.ScheduleID,
			&r.ScheduleType,
			&r.MessageID,
			&r.TargetID,
			&r.ThreadID,
			&r.Title,
			&r.Prompt,
			&r.StartedAt,
			&completedAt,
			&r.DurationMs,
			&r.Status,
			&r.Error,
		); err != nil {
			return nil, 0, oops.In(errDomain).Wrapf(err, "failed to scan schedule run")
		}
		r.Agent = model.NormalizeAgent(r.Agent)
		if completedAt.Valid {
			t := completedAt.Time
			r.CompletedAt = &t
		}
		runs = append(runs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, oops.In(errDomain).Wrapf(err, "error iterating schedule runs")
	}

	return runs, total, nil
}
