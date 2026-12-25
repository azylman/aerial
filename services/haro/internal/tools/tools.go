// Package tools is the Layer-3 MCP tool-handler package for haro: typed
// schedule arguments/outputs, schedule CRUD methods, run-at parsing, and
// heartbeat/event-watch handlers. It imports Layer-0 packages internal/model
// (row types, constants, pure helpers) and internal/config (Config,
// DefaultTimezone) plus Layer-2 internal/store (persistence) only. Root
// tools.go keeps zero-logic aliases until the haro-07b purge.
package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	// tzdata embeds the IANA timezone database so ParseRunAtWithTimezone
	// resolves schedule timezones in distroless containers without zoneinfo.
	_ "time/tzdata"

	"github.com/google/uuid"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

const errDomain = "haro.tools"

var (
	reRelative           = regexp.MustCompile(`^(\d+)\s*(s|sec|secs|second|seconds|m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|week|weeks)$`)
	explicitZonedLayouts = []string{time.RFC3339, time.RFC3339Nano}
	localLayouts         = []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"}
)

func resolveTimezone(tz, fallback string) string {
	if s := strings.TrimSpace(tz); s != "" {
		return s
	}
	if s := strings.TrimSpace(fallback); s != "" {
		return s
	}
	return config.DefaultTimezone
}

// ParseRunAtWithTimezone parses relative durations (e.g. "30m", "2h", "1d", "45s", "2 hours", "1 day", "30 mins") or timestamps in specified timezone.
func ParseRunAtWithTimezone(input string, timezone string, now time.Time) (time.Time, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return time.Time{}, oops.In(errDomain).Errorf("run_at cannot be empty")
	}
	tzTrimmed := strings.TrimSpace(timezone)
	if tzTrimmed == "" {
		return time.Time{}, oops.In(errDomain).Errorf("timezone cannot be empty")
	}
	loc, err := time.LoadLocation(tzTrimmed)
	if err != nil {
		return time.Time{}, oops.In(errDomain).Wrapf(err, "invalid timezone %q", tzTrimmed)
	}

	lower := strings.ToLower(raw)
	if matches := reRelative.FindStringSubmatch(lower); len(matches) == 3 {
		val, err := strconv.Atoi(matches[1])
		if err != nil {
			return time.Time{}, oops.In(errDomain).Errorf("invalid duration value: %s", matches[1])
		}
		var d time.Duration
		switch unit := matches[2]; {
		case strings.HasPrefix(unit, "s"):
			d = time.Duration(val) * time.Second
		case strings.HasPrefix(unit, "m"):
			d = time.Duration(val) * time.Minute
		case strings.HasPrefix(unit, "h"):
			d = time.Duration(val) * time.Hour
		case strings.HasPrefix(unit, "d"):
			d = time.Duration(val) * 24 * time.Hour
		case strings.HasPrefix(unit, "w"):
			d = time.Duration(val) * 7 * 24 * time.Hour
		}
		return now.Add(d).UTC(), nil
	}

	if d, err := time.ParseDuration(lower); err == nil {
		return now.Add(d).UTC(), nil
	}
	for _, layout := range explicitZonedLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, oops.In(errDomain).Errorf("unrecognized run_at format %q: expected ISO timestamp (e.g. 2026-08-28T21:00:00Z) or relative duration (e.g. 30m, 2h, 1d)", raw)
}

// ToolHandler executes haro MCP tool calls against the schedule store.
// Fields are exported so the compiler-enforced layering (not yet moved
// server.go) can construct and read handlers across packages; root
// package main aliases this struct until the final purge.
type ToolHandler struct {
	Cfg        *config.Config
	DB         *sql.DB
	Timezone   string
	httpClient *http.Client
}

// NewToolHandler builds a ToolHandler over database, propagating the
// configured Vanadis URL and ServiceAccount token path (cfg.Auth.TokenPath) to the store for
// live event-target validation.
func NewToolHandler(cfg *config.Config, database *sql.DB) *ToolHandler {
	if cfg == nil {
		panic("tool handler: config cannot be nil")
	}
	if cfg.VanadisURL != "" {
		store.SetVanadisURL(cfg.VanadisURL)
	}
	store.SetVanadisTokenPath(cfg.Auth.TokenPath)
	return &ToolHandler{Cfg: cfg, DB: database, Timezone: cfg.Timezone, httpClient: http.DefaultClient}
}

func (h *ToolHandler) RestateIngressURL() string {
	if h != nil && h.Cfg != nil {
		return strings.TrimRight(strings.TrimSpace(h.Cfg.RestateIngressURL), "/")
	}
	return ""
}

// armSchedule asks HaroSchedule to arm id for its tick due at dueAt, logging
// an ingress failure (startup backfill re-arms anything missed).
func (h *ToolHandler) armSchedule(ctx context.Context, scheduleType, id string, dueAt time.Time) {
	if err := h.ArmScheduleTick(ctx, scheduleType, id, dueAt); err != nil {
		log.Printf("[Haro Tools] warning: restate arm schedule %s failed: %v", strings.TrimSpace(id), err)
	}
}

// ArmScheduleTick asks HaroSchedule to arm id for one due tick and returns the
// ingress error so the caller can retry. The idempotency key names the
// operation (schedule type + ID + due tick), matching startup backfill, so
// repeated arms of the same tick collapse into one Arm invocation.
func (h *ToolHandler) ArmScheduleTick(ctx context.Context, scheduleType, id string, dueAt time.Time) error {
	ingressURL := h.RestateIngressURL()
	id = strings.TrimSpace(id)
	if ingressURL == "" || id == "" {
		return nil
	}
	hc := h.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	ic := ingress.NewClient(ingressURL, ingress.WithHttpClient(tracing.Client(hc)))
	var opts []ingress.SendOption
	if key := strings.TrimSpace(model.ArmIdempotencyKey(scheduleType, id, dueAt)); key != "" {
		opts = append(opts, restate.WithIdempotencyKey(key))
	}
	_, err := ingress.ObjectSend[map[string]any](ic, "HaroSchedule", url.PathEscape(id), "Arm").Send(ctx, map[string]any{model.FieldScheduleType: scheduleType}, opts...)
	return err
}

// cancelSchedule asks HaroSchedule to clear id's state after its row was
// deleted (zero dueAt) or disabled while armed for dueAt.
func (h *ToolHandler) cancelSchedule(ctx context.Context, id string, dueAt time.Time) {
	ingressURL := h.RestateIngressURL()
	id = strings.TrimSpace(id)
	if ingressURL == "" || id == "" {
		return
	}
	hc := h.httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	ic := ingress.NewClient(ingressURL, ingress.WithHttpClient(tracing.Client(hc)))
	var opts []ingress.SendOption
	if key := strings.TrimSpace(model.CancelIdempotencyKey(id, dueAt)); key != "" {
		opts = append(opts, restate.WithIdempotencyKey(key))
	}
	if _, postErr := ingress.ObjectSend[struct{}](ic, "HaroSchedule", url.PathEscape(id), "Cancel").Send(ctx, struct{}{}, opts...); postErr != nil {
		log.Printf("[Haro Tools] warning: restate cancel schedule %s failed: %v", id, postErr)
	}
}

type ScheduleRecurringArgs struct {
	ChannelID      string `json:"channel_id"             jsonschema:"Discord Channel ID where fresh threads will be spawned."`
	CronExpression string `json:"cron_expression"        jsonschema:"Standard 5-field cron expression (e.g. '0 20 * * 5') or macro (@daily, @weekly, @monthly)."`
	Prompt         string `json:"prompt"                 jsonschema:"Instructions to execute on every occurrence."`
	TitlePrefix    string `json:"title_prefix,omitempty" jsonschema:"Title prefix for spawned threads (e.g. 'Weekly Meal Plan')."`
	Timezone       string `json:"timezone,omitempty"     jsonschema:"Timezone for evaluation (e.g. 'America/Los_Angeles', 'America/New_York', or 'UTC'). Defaults to configured server timezone."`
	Effort         string `json:"effort,omitempty"       jsonschema:"Effort tier for the routine: 'high' (primary high-effort model), 'medium' (medium-effort model), or 'low' (lightweight low-effort model). Defaults to 'low' when silent=true, else 'medium'."`
	Silent         bool   `json:"silent,omitempty"       jsonschema:"If true, suppress direct Discord delivery and run as a silent periodic check (escalates only when state materially changes). Defaults to false."`
	Agent          string `json:"agent,omitempty"        jsonschema:"Target agent namespace (defaults to caller agent)."`
}

type ScheduleRecurringOutput struct {
	Status         string `json:"status"`
	ScheduleID     string `json:"schedule_id"`
	CronExpression string `json:"cron_expression"`
	Timezone       string `json:"timezone,omitempty"`
	NextRunAt      string `json:"next_run_at"`
	ChannelID      string `json:"channel_id"`
	Effort         string `json:"effort"`
	Silent         bool   `json:"silent,omitempty"`
	Prompt         string `json:"prompt,omitempty"`
	Message        string `json:"message"`

	dueAt time.Time
}

func handleScheduleRecurring(ctx context.Context, database *sql.DB, defaultTZ string, args ScheduleRecurringArgs) (ScheduleRecurringOutput, error) {
	args.ChannelID, args.CronExpression, args.Prompt, args.TitlePrefix = strings.TrimSpace(args.ChannelID), strings.TrimSpace(args.CronExpression), strings.TrimSpace(args.Prompt), strings.TrimSpace(args.TitlePrefix)
	args.Timezone = resolveTimezone(args.Timezone, defaultTZ)
	if args.Silent && strings.TrimSpace(args.Effort) == "" {
		args.Effort = model.EffortLow
	} else {
		args.Effort = store.NormalizeScheduleEffort(args.Effort)
	}

	if args.ChannelID == "" {
		return ScheduleRecurringOutput{}, oops.In(errDomain).Errorf("'channel_id' is required")
	}
	if args.CronExpression == "" {
		return ScheduleRecurringOutput{}, oops.In(errDomain).Errorf("'cron_expression' is required")
	}
	if args.Prompt == "" {
		return ScheduleRecurringOutput{}, oops.In(errDomain).Errorf("'prompt' is required")
	}

	now := time.Now().UTC()
	nextRun, err := model.CalculateNextCronRun(args.CronExpression, args.Timezone, now)
	if err != nil {
		return ScheduleRecurringOutput{}, oops.In(errDomain).Wrap(err)
	}

	id := uuid.New().String()
	sched := model.CronSchedule{
		ID: id, TargetID: args.ChannelID, TitlePrefix: args.TitlePrefix, CronExpr: args.CronExpression,
		Prompt: args.Prompt, Timezone: args.Timezone, NextRunAt: nextRun, Enabled: true, Silent: args.Silent,
		CreatedAt: now, Effort: args.Effort, Agent: model.NormalizeAgent(args.Agent),
	}
	row, created, err := store.InsertOrGetCronSchedule(ctx, database, sched)
	if err != nil {
		return ScheduleRecurringOutput{}, oops.In(errDomain).Wrapf(err, "failed to persist recurring schedule")
	}
	msg := "Recurring schedule created successfully."
	retainedPrompt := ""
	if !created {
		msg = "Matching active recurring schedule already exists; returning existing schedule unchanged. Use update_cron_schedule to modify it."
		retainedPrompt = row.Prompt
	}

	return ScheduleRecurringOutput{
		Status: model.StatusSuccess, ScheduleID: row.ID, CronExpression: row.CronExpr,
		Timezone: row.Timezone, NextRunAt: row.NextRunAt.Format(time.RFC3339), ChannelID: row.TargetID,
		Effort: row.Effort, Silent: row.Silent, Prompt: retainedPrompt, Message: msg, dueAt: row.NextRunAt,
	}, nil
}

// ScheduleRecurring registers a persistent recurring cron schedule.
func (h *ToolHandler) ScheduleRecurring(ctx context.Context, args ScheduleRecurringArgs) (ScheduleRecurringOutput, error) {
	var tz string
	var db *sql.DB
	if h != nil {
		tz, db = h.Timezone, h.DB
	}
	out, err := handleScheduleRecurring(ctx, db, tz, args)
	if err == nil && h != nil {
		h.armSchedule(ctx, model.ScheduleTypeCron, out.ScheduleID, out.dueAt)
	}
	return out, err
}

type ScheduleOnceArgs struct {
	TargetID string `json:"target_id,omitempty" jsonschema:"Target Discord thread ID or channel ID where reminder will be delivered."`
	ThreadID string `json:"thread_id,omitempty" jsonschema:"Target Discord thread ID or channel ID where reminder will be delivered."`
	RunAt    string `json:"run_at"              jsonschema:"ISO 8601 timestamp (e.g. '2026-08-28T21:00:00Z') or relative duration (e.g. '30m', '2h', '1d')."`
	Prompt   string `json:"prompt"              jsonschema:"Content/instructions of the reminder."`
	Timezone string `json:"timezone,omitempty"  jsonschema:"Timezone for absolute timestamp evaluation (e.g. 'America/Los_Angeles', 'America/New_York', or 'UTC'). Defaults to configured server timezone."`
	Effort   string `json:"effort,omitempty"    jsonschema:"Effort tier: 'low' (lightweight low-effort model), 'medium' (medium-effort model), or 'high' (primary high-effort model). Defaults to 'medium'."`
	Silent   *bool  `json:"silent,omitempty"    jsonschema:"If true, suppress direct Discord delivery and run in a headless silent turn (escalate via /prompt only if needed). Defaults to false."`
	Agent    string `json:"agent,omitempty"     jsonschema:"Target agent namespace (defaults to caller agent)."`
}

type ScheduleOnceOutput struct {
	Status     string `json:"status"`
	ScheduleID string `json:"schedule_id"`
	RunAt      string `json:"run_at"`
	Effort     string `json:"effort"`
	Silent     bool   `json:"silent,omitempty"`
	Message    string `json:"message"`

	dueAt time.Time
}

func handleScheduleOnce(ctx context.Context, database *sql.DB, args ScheduleOnceArgs) (ScheduleOnceOutput, error) {
	targetID := strings.TrimSpace(args.TargetID)
	if targetID == "" {
		targetID = strings.TrimSpace(args.ThreadID)
	}
	args.RunAt, args.Prompt = strings.TrimSpace(args.RunAt), strings.TrimSpace(args.Prompt)
	args.Timezone = resolveTimezone(args.Timezone, "")

	if targetID == "" {
		return ScheduleOnceOutput{}, oops.In(errDomain).Errorf("'target_id' is required")
	}
	silent := args.Silent != nil && *args.Silent
	if silent && !discordutil.IsSnowflake(targetID) {
		return ScheduleOnceOutput{}, oops.In(errDomain).Errorf("'target_id' must be a valid numeric snowflake when silent is true")
	}
	if args.RunAt == "" {
		return ScheduleOnceOutput{}, oops.In(errDomain).Errorf("'run_at' is required")
	}
	if args.Prompt == "" {
		return ScheduleOnceOutput{}, oops.In(errDomain).Errorf("'prompt' is required")
	}

	now := time.Now().UTC()
	targetTime, err := ParseRunAtWithTimezone(args.RunAt, args.Timezone, now)
	if err != nil {
		return ScheduleOnceOutput{}, err
	}

	effort := store.NormalizeScheduleEffort(args.Effort)
	id := uuid.New().String()
	sched := model.OneShotSchedule{
		ID:        id,
		ThreadID:  targetID,
		Prompt:    args.Prompt,
		RunAt:     targetTime,
		CreatedAt: now,
		Effort:    effort,
		Silent:    silent,
		Agent:     model.NormalizeAgent(args.Agent),
	}
	if err := store.InsertOneShotSchedule(ctx, database, sched); err != nil {
		return ScheduleOnceOutput{}, oops.In(errDomain).Wrapf(err, "failed to persist one-shot schedule")
	}

	return ScheduleOnceOutput{
		Status: model.StatusSuccess, ScheduleID: id, RunAt: targetTime.Format(time.RFC3339),
		Effort: effort, Silent: silent, Message: "One-shot reminder scheduled successfully.", dueAt: targetTime,
	}, nil
}

// ScheduleOnce registers a persistent one-shot reminder.
func (h *ToolHandler) ScheduleOnce(ctx context.Context, args ScheduleOnceArgs) (ScheduleOnceOutput, error) {
	var db *sql.DB
	if h != nil {
		args.Timezone, db = resolveTimezone(args.Timezone, h.Timezone), h.DB
	}
	out, err := handleScheduleOnce(ctx, db, args)
	if err == nil && h != nil {
		h.armSchedule(ctx, model.ScheduleTypeOneShot, out.ScheduleID, out.dueAt)
	}
	return out, err
}

type ListSchedulesArgs struct {
	TargetID string `json:"target_id,omitempty" jsonschema:"Optional Discord Channel or Thread ID to filter schedules."`
	Type     string `json:"type,omitempty"      jsonschema:"Optional schedule type filter: 'recurring', 'one_shot', or 'event_watch'."`
	Agent    string `json:"agent,omitempty"     jsonschema:"Optional agent filter."`
}

type ListSchedulesOutput struct {
	Recurring    []model.CronSchedule    `json:"recurring"`
	OneShot      []model.OneShotSchedule `json:"one_shot"`
	EventWatches []model.EventTrigger    `json:"event_watches"`
	Summary      string                  `json:"summary,omitempty"`
}

// FormatSchedulesSummary renders a human-readable one-line-per-schedule digest.
func FormatSchedulesSummary(out ListSchedulesOutput) string {
	const silentSuffix = " | Silent: true"
	lines := make([]string, 0, len(out.Recurring)+len(out.OneShot)+len(out.EventWatches))
	for _, r := range out.Recurring {
		line := fmt.Sprintf("[RECURRING] ID: %s | Title: %s | Cron: %s | Channel: %s | Effort: %s | Next: %s", r.ID, r.TitlePrefix, r.CronExpr, r.TargetID, r.Effort, r.NextRunAt.Format(time.RFC3339))
		if r.Silent {
			line += silentSuffix
		}
		lines = append(lines, line)
	}
	for _, o := range out.OneShot {
		line := fmt.Sprintf("[ONE_SHOT] ID: %s | Target: %s | Effort: %s | RunAt: %s", o.ID, o.ThreadID, o.Effort, o.RunAt.Format(time.RFC3339))
		if o.Silent {
			line += silentSuffix
		}
		lines = append(lines, line)
	}
	for _, w := range out.EventWatches {
		line := fmt.Sprintf("[EVENT_WATCH] ID: %s | Source: %s | Target: %s | Event: %s | Channel: %s | Effort: %s", w.ID, w.Source, w.Target, w.EventType, w.ChannelID, w.Effort)
		if w.Persistent {
			line += " | Persistent: true"
		}
		if w.Silent {
			line += silentSuffix
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "No active schedules found."
	}
	return strings.Join(lines, "\n")
}

// ListSchedules lists recurring, one-shot, and event-watch schedules with prompts redacted.
func (h *ToolHandler) ListSchedules(ctx context.Context, args ListSchedulesArgs) (ListSchedulesOutput, error) {
	targetID := strings.TrimSpace(args.TargetID)
	filterType := strings.ToLower(strings.TrimSpace(args.Type))

	crons := []model.CronSchedule{}
	oneShots := []model.OneShotSchedule{}
	eventWatches := []model.EventTrigger{}

	if filterType == "" || filterType == "recurring" || filterType == model.ScheduleTypeCron {
		var err error
		crons, err = store.ListCronSchedules(ctx, h.DB, targetID, args.Agent)
		if err != nil {
			return ListSchedulesOutput{}, oops.In(errDomain).Wrapf(err, "failed to query recurring schedules")
		}
		if crons == nil {
			crons = []model.CronSchedule{}
		}
		for i := range crons {
			crons[i].Prompt = ""
		}
	}
	if filterType == "" || filterType == model.ScheduleTypeOneShot {
		var err error
		oneShots, err = store.ListOneShotSchedules(ctx, h.DB, targetID, args.Agent)
		if err != nil {
			return ListSchedulesOutput{}, oops.In(errDomain).Wrapf(err, "failed to query one-shot schedules")
		}
		if oneShots == nil {
			oneShots = []model.OneShotSchedule{}
		}
		for i := range oneShots {
			oneShots[i].Prompt = ""
		}
	}
	if filterType == "" || filterType == model.ScheduleTypeEventWatch {
		var err error
		eventWatches, err = store.ListEventTriggers(ctx, h.DB, targetID, args.Agent)
		if err != nil {
			return ListSchedulesOutput{}, oops.In(errDomain).Wrapf(err, "failed to query event watches")
		}
		if eventWatches == nil {
			eventWatches = []model.EventTrigger{}
		}
		for i := range eventWatches {
			eventWatches[i].Prompt = ""
		}
	}

	out := ListSchedulesOutput{Recurring: crons, OneShot: oneShots, EventWatches: eventWatches}
	out.Summary = FormatSchedulesSummary(out)
	return out, nil
}

type GetScheduleArgs struct {
	ScheduleID string `json:"schedule_id" jsonschema:"The ID of the schedule to retrieve."`
}

type GetScheduleOutput struct {
	Type       string                 `json:"type"`
	Recurring  *model.CronSchedule    `json:"recurring,omitempty"`
	OneShot    *model.OneShotSchedule `json:"one_shot,omitempty"`
	EventWatch *model.EventTrigger    `json:"event_watch,omitempty"`
}

// GetSchedule fetches full details (including prompt) for one schedule by ID.
func (h *ToolHandler) GetSchedule(ctx context.Context, args GetScheduleArgs) (GetScheduleOutput, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return GetScheduleOutput{}, oops.In(errDomain).Errorf("'schedule_id' is required")
	}
	if c, err := store.GetCronSchedule(ctx, h.DB, id); err == nil {
		return GetScheduleOutput{Type: "recurring", Recurring: c}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return GetScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to query recurring schedule %s", id)
	}
	if o, err := store.GetOneShotSchedule(ctx, h.DB, id); err == nil {
		return GetScheduleOutput{Type: model.ScheduleTypeOneShot, OneShot: o}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return GetScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to query one-shot schedule %s", id)
	}
	if w, err := store.GetEventTrigger(ctx, h.DB, id); err == nil {
		return GetScheduleOutput{Type: model.ScheduleTypeEventWatch, EventWatch: w}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return GetScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to query event watch %s", id)
	}
	return GetScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Errorf("schedule with ID %q not found", id)
}

type CancelScheduleArgs struct {
	ScheduleID string `json:"schedule_id" jsonschema:"The ID of the schedule to cancel."`
}

type CancelScheduleOutput struct {
	Status     string `json:"status"`
	ScheduleID string `json:"schedule_id"`
	Message    string `json:"message"`
}

// CancelSchedule deletes a schedule by ID across every schedule table.
func (h *ToolHandler) CancelSchedule(ctx context.Context, args CancelScheduleArgs) (CancelScheduleOutput, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return CancelScheduleOutput{}, oops.In(errDomain).Errorf("'schedule_id' is required")
	}
	deleted, err := store.DeleteSchedule(ctx, h.DB, id)
	if err != nil {
		return CancelScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Wrapf(err, "failed to delete schedule %s", id)
	}
	if !deleted {
		return CancelScheduleOutput{}, oops.In(errDomain).With("schedule_id", id).Errorf("schedule with ID %q not found", id)
	}
	if h != nil {
		h.cancelSchedule(ctx, id, time.Time{})
	}
	return CancelScheduleOutput{Status: model.StatusSuccess, ScheduleID: id, Message: "Schedule cancelled successfully."}, nil
}

type UpdateCronScheduleArgs struct {
	ScheduleID     string         `json:"schedule_id"               jsonschema:"The ID of the recurring cron schedule to update."`
	ChannelID      *string        `json:"channel_id,omitempty"      jsonschema:"New Discord Channel ID for spawned threads."`
	Effort         *string        `json:"effort,omitempty"          jsonschema:"Effort tier for the routine: 'high' (primary high-effort model), 'medium' (medium-effort model), or 'low' (lightweight low-effort model)."`
	CronExpression *string        `json:"cron_expression,omitempty" jsonschema:"New 5-field cron expression or macro."`
	Prompt         *string        `json:"prompt,omitempty"          jsonschema:"New prompt instructions to execute on every occurrence."`
	TitlePrefix    *string        `json:"title_prefix,omitempty"    jsonschema:"New title prefix for spawned threads."`
	Timezone       *string        `json:"timezone,omitempty"        jsonschema:"New timezone for evaluation."`
	Enabled        *bool          `json:"enabled,omitempty"         jsonschema:"Whether the recurring schedule is enabled."`
	Silent         *bool          `json:"silent,omitempty"          jsonschema:"Whether the recurring schedule runs silently (escalates only when state materially changes)."`
	WatchState     map[string]any `json:"watch_state,omitempty"     jsonschema:"Optional JSONB watch_state object persisted on the schedule and injected into future runs."`
}

type UpdateCronScheduleOutput struct {
	Status     string `json:"status"`
	ScheduleID string `json:"schedule_id"`
	Message    string `json:"message"`
	Effort     string `json:"effort,omitempty"`
	NextRunAt  string `json:"next_run_at,omitempty"`
}

// UpdateCronSchedule patches selected recurring cron schedule columns.
func (h *ToolHandler) UpdateCronSchedule(ctx context.Context, args UpdateCronScheduleArgs) (UpdateCronScheduleOutput, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return UpdateCronScheduleOutput{}, oops.In(errDomain).Errorf("'schedule_id' is required")
	}

	var nextRun *time.Time
	newExpr, newTZ := trimmedOrEmpty(args.CronExpression), trimmedOrEmpty(args.Timezone)
	reEnabling := args.Enabled != nil && *args.Enabled
	if newExpr != "" || newTZ != "" || reEnabling {
		computed, err := h.recomputeCronNextRun(ctx, id, newExpr, newTZ, reEnabling && newExpr == "" && newTZ == "")
		if err != nil {
			return UpdateCronScheduleOutput{}, err
		}
		if !computed.IsZero() {
			nextRun = &computed
		}
	}

	if err := store.UpdateCronSchedule(ctx, h.DB, id, args.ChannelID, args.Effort, args.CronExpression, args.Prompt, args.TitlePrefix, args.Timezone, nextRun, args.Enabled, args.Silent); err != nil {
		return UpdateCronScheduleOutput{}, wrapUpdateCronError(err)
	}
	if args.WatchState != nil {
		rawState, mErr := json.Marshal(args.WatchState)
		if mErr != nil {
			return UpdateCronScheduleOutput{}, oops.In(errDomain).Wrapf(mErr, "failed to marshal watch_state")
		}
		if err := store.UpdateCronWatchState(ctx, h.DB, id, rawState); err != nil {
			return UpdateCronScheduleOutput{}, oops.In(errDomain).Wrapf(err, "failed to update recurring schedule watch_state")
		}
	}

	if h != nil {
		switch sched, getErr := store.GetCronSchedule(ctx, h.DB, id); {
		case getErr != nil:
			log.Printf("[Haro Tools] warning: reload cron schedule %s to re-arm failed: %v", id, getErr)
		case !sched.Enabled:
			h.cancelSchedule(ctx, id, sched.NextRunAt)
		default:
			h.armSchedule(ctx, model.ScheduleTypeCron, id, sched.NextRunAt)
		}
	}

	resp := UpdateCronScheduleOutput{Status: model.StatusSuccess, ScheduleID: id, Message: "Recurring schedule updated successfully."}
	if args.Effort != nil {
		resp.Effort = store.NormalizeScheduleEffort(*args.Effort)
	}
	if nextRun != nil {
		resp.NextRunAt = nextRun.Format(time.RFC3339)
	}
	return resp, nil
}

// recomputeCronNextRun returns the next run for an update that changes the cron
// expression or timezone, or re-enables a disabled schedule, evaluated against
// the stored row so the result uses the timezone the schedule will actually run in.
func (h *ToolHandler) recomputeCronNextRun(ctx context.Context, id, newExpr, newTZ string, onlyIfDisabled bool) (time.Time, error) {
	sched, err := store.GetCronSchedule(ctx, h.DB, id)
	if err != nil {
		return time.Time{}, oops.In(errDomain).Wrapf(err, "failed to update recurring schedule")
	}
	if onlyIfDisabled && sched.Enabled {
		return time.Time{}, nil
	}
	expr := sched.CronExpr
	if newExpr != "" {
		expr = newExpr
	}
	tz := resolveTimezone(newTZ, resolveTimezone(sched.Timezone, h.Timezone))
	return model.CalculateNextCronRun(expr, tz, time.Now().UTC())
}

func wrapUpdateCronError(err error) error {
	if errors.Is(err, store.ErrActiveCronScheduleConflict) {
		return err
	}
	return oops.In(errDomain).Wrapf(err, "failed to update recurring schedule")
}

func trimmedOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// ListScheduleRunsArgs holds optional filters for the list_schedule_runs MCP tool.
type ListScheduleRunsArgs struct {
	ScheduleID string `json:"schedule_id,omitempty" jsonschema:"Optional schedule ID to filter runs."`
	Status     string `json:"status,omitempty"      jsonschema:"Optional status filter (e.g. 'completed', 'failed', 'running')."`
	Limit      int    `json:"limit,omitempty"       jsonschema:"Maximum number of runs to return (default 10, max 50)."`
	Agent      string `json:"agent,omitempty"       jsonschema:"Optional agent namespace filter."`
}

// ListScheduleRuns returns recent schedule execution runs, optionally filtered by schedule_id, status, or agent.
func (h *ToolHandler) ListScheduleRuns(ctx context.Context, args ListScheduleRunsArgs) (model.ScheduleRunsResponse, error) {
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	} else if limit > 50 {
		limit = 50
	}
	runs, total, err := store.GetScheduleRunsPaginated(ctx, h.DB, limit, 0, args.ScheduleID, args.Status, args.Agent)
	if err != nil {
		return model.ScheduleRunsResponse{}, oops.In(errDomain).Wrapf(err, "failed to list schedule runs")
	}
	return model.ScheduleRunsResponse{
		Status: "ok",
		Total:  total,
		Limit:  limit,
		Offset: 0,
		Runs:   runs,
	}, nil
}
