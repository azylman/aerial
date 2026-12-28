package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/haro/internal/model"
)

var (
	vanadisMu     sync.RWMutex
	vanadisURL    string
	vanadisClient = tracing.Client(&http.Client{Timeout: 5 * time.Second})
	// vanadisTokenSource is nil (no Authorization header) until SetVanadisTokenPath wires it.
	vanadisTokenSource *k8sauth.TokenSource
)

// SetVanadisTokenPath sets the ServiceAccount token file sent as the bearer token on Vanadis
// calls; an empty path means k8sauth.DefaultTokenPath.
func SetVanadisTokenPath(path string) {
	vanadisMu.Lock()
	defer vanadisMu.Unlock()
	vanadisTokenSource = k8sauth.NewTokenSource(path, nil)
}

// SetVanadisURL sets the base URL for Vanadis HTTP API calls.
func SetVanadisURL(u string) {
	vanadisMu.Lock()
	defer vanadisMu.Unlock()
	vanadisURL = strings.TrimRight(u, "/")
}

// GetVanadisURL gets the base URL for Vanadis HTTP API calls.
func GetVanadisURL() string {
	vanadisMu.RLock()
	defer vanadisMu.RUnlock()
	return vanadisURL
}

// ValidateLiveEventTarget checks that the referenced target is known and not in a terminal state.
func ValidateLiveEventTarget(ctx context.Context, database *sql.DB, source, target string) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return oops.In(errDomain).Errorf("target cannot be empty")
	}
	baseURL := strings.TrimSpace(GetVanadisURL())
	switch source {
	case model.SourceVanadisBuild, model.SourceVanadisChunk:
		return validateVanadisTarget(ctx, baseURL, source, target)
	}
	return nil
}

func validateVanadisTarget(ctx context.Context, baseURL, source, target string) error {
	if baseURL == "" {
		return oops.In(errDomain).Errorf("vanadis URL is not configured")
	}
	pathPrefix := "builds"
	terminalStates := map[string]bool{
		model.StatusCompleted: true, model.StatusMerged: true, model.StatusFailed: true, "cancelled": true, "canceled": true,
	}
	entityName := "vanadis build"
	if source == model.SourceVanadisChunk {
		pathPrefix = "chunks"
		terminalStates = map[string]bool{
			model.StatusMerged: true, model.StatusCompleted: true, model.StatusFailed: true,
		}
		entityName = "vanadis chunk"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/%s/%s", baseURL, pathPrefix, url.PathEscape(target)), http.NoBody)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "create %s request", entityName)
	}
	vanadisMu.RLock()
	ts := vanadisTokenSource
	vanadisMu.RUnlock()
	if ts != nil {
		if tok, tokErr := ts.Token(); tokErr == nil && tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := vanadisClient.Do(req)
	if err != nil {
		return oops.In(errDomain).With("target", target).Wrapf(err, "failed to query %s %q", entityName, target)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return oops.In(errDomain).With("target", target).Errorf("%s %q not found", entityName, target)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).With("target", target).Errorf("failed to query %s %q: HTTP %d", entityName, target, resp.StatusCode)
	}
	var res struct {
		Build struct {
			Status string `json:"status"`
		} `json:"build"`
		Chunk struct {
			Status string `json:"status"`
		} `json:"chunk"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return oops.In(errDomain).With("target", target).Wrapf(err, "failed to decode %s %q response", entityName, target)
	}
	var status string
	if source == model.SourceVanadisChunk {
		status = strutil.FirstNonEmpty(res.Chunk.Status, res.Status)
	} else {
		status = strutil.FirstNonEmpty(res.Build.Status, res.Status)
	}
	if terminalStates[strings.ToLower(strings.TrimSpace(status))] {
		return oops.In(errDomain).With("target", target).Errorf("%s %q is already in terminal state %q", entityName, target, status)
	}
	return nil
}

func normalizeEventTriggerMatchers(t *model.EventTrigger) ([]byte, error) {
	matchers := t.Matchers
	if len(matchers) == 0 {
		matchers = []model.EventMatcher{{
			Source:    t.Source,
			Target:    t.Target,
			EventType: t.EventType,
		}}
	} else {
		t.Source = matchers[0].Source
		t.Target = matchers[0].Target
		t.EventType = matchers[0].EventType
	}
	t.Matchers = matchers
	raw, err := json.Marshal(matchers)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "marshal event trigger matchers")
	}
	return raw, nil
}

func decodeEventTriggerMatchers(raw []byte, t *model.EventTrigger) error {
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &t.Matchers); err != nil {
			return oops.In(errDomain).With("watch_id", t.ID).Wrapf(err, "unmarshal event trigger matchers")
		}
	}
	if len(t.Matchers) == 0 && (t.Source != "" || t.Target != "" || t.EventType != "") {
		t.Matchers = []model.EventMatcher{{
			Source:    t.Source,
			Target:    t.Target,
			EventType: t.EventType,
		}}
	}
	return nil
}

// InsertEventTrigger persists a new event trigger in the database.
func InsertEventTrigger(ctx context.Context, database *sql.DB, t model.EventTrigger) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	effort, err := model.NormalizeEffort(t.Effort)
	if err != nil {
		effort = model.EffortMedium
	}
	t.Agent = model.NormalizeAgent(t.Agent)
	matchersJSON, err := normalizeEventTriggerMatchers(&t)
	if err != nil {
		return err
	}
	watchStateArg, err := normalizeWatchStateArg(t.WatchState)
	if err != nil {
		return err
	}
	query := `INSERT INTO event_triggers (id, agent, channel_id, source, target, event_type, matchers, prompt, effort, created_at, persistent, silent, tool_profile, watch_state) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`
	_, err = database.ExecContext(ctx, query, t.ID, t.Agent, t.ChannelID, t.Source, t.Target, t.EventType, matchersJSON, t.Prompt, effort, t.CreatedAt, t.Persistent, t.Silent, strings.TrimSpace(t.ToolProfile), watchStateArg)
	return err
}

// UpdateEventTrigger updates mutable fields of an existing event trigger by id.
func UpdateEventTrigger(ctx context.Context, database *sql.DB, t model.EventTrigger) error {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(t.ID)
	if id == "" {
		return oops.In(errDomain).Errorf("id cannot be empty")
	}
	effort, err := model.NormalizeEffort(t.Effort)
	if err != nil {
		effort = model.EffortMedium
	}
	matchersJSON, err := normalizeEventTriggerMatchers(&t)
	if err != nil {
		return err
	}
	watchStateArg, err := normalizeWatchStateArg(t.WatchState)
	if err != nil {
		return err
	}
	const query = `UPDATE event_triggers SET channel_id = $1, source = $2, target = $3, event_type = $4, matchers = $5, prompt = $6, effort = $7, persistent = $8, silent = $9, tool_profile = $10, watch_state = $11, updated_at = NOW() WHERE id = $12`
	res, err := database.ExecContext(ctx, query, t.ChannelID, t.Source, t.Target, t.EventType, matchersJSON, t.Prompt, effort, t.Persistent, t.Silent, strings.TrimSpace(t.ToolProfile), watchStateArg, id)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return oops.In(errDomain).With("watch_id", id).Wrapf(sql.ErrNoRows, "event watch %q not found", id)
	}
	return nil
}

// UpdateEventWatchState updates the JSONB watch_state column for an event trigger.
func UpdateEventWatchState(ctx context.Context, database *sql.DB, id string, watchState map[string]any) error {
	watchStateArg, err := normalizeWatchStateArg(watchState)
	if err != nil {
		return err
	}
	query := `UPDATE event_triggers SET watch_state = $1, updated_at = NOW() WHERE id = $2`
	return execScheduleUpdate(ctx, database, "event watch", id, query, watchStateArg, strings.TrimSpace(id))
}

// ListEventTriggers retrieves event triggers, optionally filtered by channel_id and agent.
func ListEventTriggers(ctx context.Context, database *sql.DB, channelID string, agent ...string) ([]model.EventTrigger, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	channelID = strings.TrimSpace(channelID)
	agentFilter := ""
	if len(agent) > 0 {
		agentFilter = strings.TrimSpace(agent[0])
	}

	var query string
	var rows *sql.Rows
	var args []any
	base := `SELECT id, agent, channel_id, source, target, event_type, matchers, prompt, COALESCE(NULLIF(effort, ''), 'medium'), created_at, persistent, silent, tool_profile, watch_state FROM event_triggers`
	whereParts := make([]string, 0, 2)
	if channelID != "" {
		args = append(args, channelID)
		whereParts = append(whereParts, fmt.Sprintf("channel_id = $%d", len(args)))
	}
	if agentFilter != "" && agentFilter != "*" {
		args = append(args, agentFilter)
		whereParts = append(whereParts, fmt.Sprintf("agent = $%d", len(args)))
	}
	if len(whereParts) > 0 {
		query = fmt.Sprintf("%s WHERE %s ORDER BY created_at ASC", base, strings.Join(whereParts, " AND "))
	} else {
		query = base + " ORDER BY created_at ASC"
	}

	rows, err = database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanEventTriggerRows(rows)
}

func scanEventTriggerRows(rows *sql.Rows) ([]model.EventTrigger, error) {
	defer rows.Close()
	results := []model.EventTrigger{}
	for rows.Next() {
		var t model.EventTrigger
		var rawMatchers []byte
		var rawWatchState []byte
		if err := rows.Scan(&t.ID, &t.Agent, &t.ChannelID, &t.Source, &t.Target, &t.EventType, &rawMatchers, &t.Prompt, &t.Effort, &t.CreatedAt, &t.Persistent, &t.Silent, &t.ToolProfile, &rawWatchState); err != nil {
			return nil, err
		}
		if err := decodeEventTriggerMatchers(rawMatchers, &t); err != nil {
			return nil, err
		}
		watchState, err := model.DecodeWatchState(rawWatchState)
		if err != nil {
			return nil, err
		}
		t.WatchState = watchState
		t.Agent = model.NormalizeAgent(t.Agent)
		results = append(results, t)
	}
	return results, rows.Err()
}

// BuildEventTriggerFilterArgs builds the target-IN-list SQL fragment for
// event-trigger claims. It reports false when source, event type, or the
// deduplicated target list is empty. The unexported root wrapper delegates
// here so handler tests keep compiling until the haro-07b purge.
func BuildEventTriggerFilterArgs(source string, targets []string, eventType string) (string, []any, bool) {
	source, eventType = strings.ToLower(strings.TrimSpace(source)), strings.ToLower(strings.TrimSpace(eventType))
	var cleanTargets []string
	seen := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		if clean := strings.TrimSpace(t); clean != "" {
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				cleanTargets = append(cleanTargets, clean)
			}
		}
	}
	if source == "" || eventType == "" || len(cleanTargets) == 0 {
		return "", nil, false
	}
	placeholders := make([]string, len(cleanTargets))
	args := make([]any, 0, 2+len(cleanTargets))
	args = append(args, source, eventType)
	for i, t := range cleanTargets {
		placeholders[i] = fmt.Sprintf("$%d", i+3)
		args = append(args, t)
	}
	return strings.Join(placeholders, ", "), args, true
}

// GetEventTrigger fetches an event trigger by id.
func GetEventTrigger(ctx context.Context, database *sql.DB, id string) (*model.EventTrigger, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, oops.In(errDomain).Errorf("id cannot be empty")
	}
	const query = `SELECT id, agent, channel_id, source, target, event_type, matchers, prompt, COALESCE(NULLIF(effort, ''), 'medium'), created_at, updated_at, persistent, silent, tool_profile, watch_state FROM event_triggers WHERE id = $1`
	var trig model.EventTrigger
	var rawMatchers []byte
	var rawWatchState []byte
	var updatedAt sql.NullTime
	if scanErr := database.QueryRowContext(ctx, query, id).Scan(&trig.ID, &trig.Agent, &trig.ChannelID, &trig.Source, &trig.Target, &trig.EventType, &rawMatchers, &trig.Prompt, &trig.Effort, &trig.CreatedAt, &updatedAt, &trig.Persistent, &trig.Silent, &trig.ToolProfile, &rawWatchState); scanErr != nil {
		if errors.Is(scanErr, sql.ErrNoRows) {
			return nil, oops.In(errDomain).With("watch_id", id).Wrapf(sql.ErrNoRows, "event watch %q not found", id)
		}
		return nil, scanErr
	}
	if err = decodeEventTriggerMatchers(rawMatchers, &trig); err != nil {
		return nil, err
	}
	var watchState map[string]any
	watchState, err = model.DecodeWatchState(rawWatchState)
	if err != nil {
		return nil, err
	}
	trig.WatchState = watchState
	if updatedAt.Valid {
		ts := updatedAt.Time.UTC()
		trig.UpdatedAt = &ts
	}
	trig.Agent = model.NormalizeAgent(trig.Agent)
	return &trig, nil
}

// DeleteEventTrigger removes an event trigger by id.
func DeleteEventTrigger(ctx context.Context, database *sql.DB, id string) (bool, error) {
	return deleteByID(ctx, database, "DELETE FROM event_triggers WHERE id = $1", "id cannot be empty", "failed to delete event trigger", id)
}

// QueryMatchingEventTriggers queries matching event triggers without claiming or deleting them.
// It is intentionally read-only so that a transient dispatch error in HaroEventWatch.Fire Step 1
// does not mutate or delete the trigger before eri accepts the turn. Duplicate deliveries of the
// same event are deduplicated via a per-(trigger_id, event_id) Restate Idempotency-Key.
func QueryMatchingEventTriggers(ctx context.Context, database *sql.DB, source string, targets []string, eventType string) ([]model.EventTrigger, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return nil, err
	}
	placeholders, args, ok := BuildEventTriggerFilterArgs(source, targets, eventType)
	if !ok {
		return nil, nil
	}

	selectQuery := fmt.Sprintf(`SELECT id, agent, channel_id, source, target, event_type, matchers, prompt, COALESCE(NULLIF(effort, ''), 'medium') AS effort, created_at, persistent, silent, tool_profile, watch_state FROM event_triggers WHERE (jsonb_array_length(matchers) = 0 AND source = $1 AND event_type = $2 AND target IN (%s)) OR EXISTS (SELECT 1 FROM jsonb_array_elements(matchers) AS m WHERE m->>'source' = $1 AND m->>'event_type' = $2 AND m->>'target' IN (%s)) ORDER BY created_at ASC`, placeholders, placeholders)

	rows, qErr := database.QueryContext(ctx, selectQuery, args...)
	if qErr != nil {
		return nil, qErr
	}
	return scanEventTriggerRows(rows)
}

// ConsumeEventTrigger deletes a non-persistent trigger. Persistent triggers are
// left untouched so updated_at reflects only explicit edits.
func ConsumeEventTrigger(ctx context.Context, database *sql.DB, id string, _ ...time.Time) (bool, error) {
	ctx, err := normCtxAndDB(ctx, database)
	if err != nil {
		return false, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, oops.In(errDomain).New("id cannot be empty")
	}

	res, dErr := database.ExecContext(ctx, "DELETE FROM event_triggers WHERE id = $1 AND persistent = FALSE", id)
	if dErr != nil {
		return false, dErr
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}
