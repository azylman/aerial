package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

// ListProactivePreferencesArgs defines arguments for list_proactive_preferences.
type ListProactivePreferencesArgs struct {
	Agent  string   `json:"agent,omitempty"  jsonschema:"Agent namespace (defaults to caller agent)."`
	Scope  string   `json:"scope,omitempty"  jsonschema:"Optional single scope filter (e.g. 'global' or a schedule ID/title)."`
	Scopes []string `json:"scopes,omitempty" jsonschema:"Optional list of scopes to filter by."`
}

// ListProactivePreferencesOutput is returned by ListProactivePreferences.
type ListProactivePreferencesOutput struct {
	Preferences []model.ProactivePreference `json:"preferences"`
	Count       int                         `json:"count"`
}

// ListProactivePreferences lists active proactive preferences for an agent.
func (h *ToolHandler) ListProactivePreferences(ctx context.Context, args ListProactivePreferencesArgs) (ListProactivePreferencesOutput, error) {
	scopes := make([]string, 0, len(args.Scopes)+1)
	if s := strings.TrimSpace(args.Scope); s != "" {
		scopes = append(scopes, s)
	}
	scopes = append(scopes, args.Scopes...)

	prefs, err := store.ListProactivePreferences(ctx, h.DB, args.Agent, scopes...)
	if err != nil {
		return ListProactivePreferencesOutput{}, oops.In(errDomain).Wrapf(err, "failed to list proactive preferences")
	}
	if prefs == nil {
		prefs = []model.ProactivePreference{}
	}
	return ListProactivePreferencesOutput{
		Preferences: prefs,
		Count:       len(prefs),
	}, nil
}

// UpsertProactivePreferenceArgs defines arguments for upsert_proactive_preference.
type UpsertProactivePreferenceArgs struct {
	ID       int64  `json:"id,omitempty"     jsonschema:"Optional existing preference ID to update."`
	Agent    string `json:"agent,omitempty"  jsonschema:"Agent namespace (defaults to caller agent)."`
	Scope    string `json:"scope,omitempty"  jsonschema:"Scope for the preference ('global' or a schedule ID/title). Defaults to 'global'."`
	RuleText string `json:"rule_text"        jsonschema:"Proactive behavior rule text."`
	Source   string `json:"source,omitempty" jsonschema:"Preference origin: 'user_explicit' (default) or 'dream_inferred'."`
	Active   *bool  `json:"active,omitempty" jsonschema:"Whether the preference is active (defaults to true)."`
}

// UpsertProactivePreferenceOutput is returned by UpsertProactivePreference.
type UpsertProactivePreferenceOutput struct {
	Status     string                    `json:"status"`
	Preference model.ProactivePreference `json:"preference"`
	Message    string                    `json:"message"`
}

// UpsertProactivePreference creates or updates a proactive preference.
func (h *ToolHandler) UpsertProactivePreference(ctx context.Context, args UpsertProactivePreferenceArgs) (UpsertProactivePreferenceOutput, error) {
	active := true
	if args.Active != nil {
		active = *args.Active
	}
	pref := model.ProactivePreference{
		ID:       args.ID,
		Agent:    args.Agent,
		Scope:    args.Scope,
		RuleText: args.RuleText,
		Source:   args.Source,
		Active:   active,
	}
	res, err := store.UpsertProactivePreference(ctx, h.DB, pref)
	if err != nil {
		return UpsertProactivePreferenceOutput{}, oops.In(errDomain).Wrapf(err, "failed to upsert proactive preference")
	}
	msg := "Proactive preference saved."
	if res.Status == "skipped" {
		msg = "Existing user_explicit preference preserved; dream_inferred update skipped."
	}
	return UpsertProactivePreferenceOutput{
		Status:     res.Status,
		Preference: res.Preference,
		Message:    msg,
	}, nil
}

// DeleteProactivePreferenceArgs defines arguments for delete_proactive_preference.
type DeleteProactivePreferenceArgs struct {
	ID    int64  `json:"id"              jsonschema:"The ID of the proactive preference to delete."`
	Agent string `json:"agent,omitempty" jsonschema:"Agent namespace (defaults to caller agent)."`
}

// DeleteProactivePreferenceOutput is returned by DeleteProactivePreference.
type DeleteProactivePreferenceOutput struct {
	Status  string `json:"status"`
	ID      int64  `json:"id"`
	Message string `json:"message"`
}

// DeleteProactivePreference removes a proactive preference by ID.
func (h *ToolHandler) DeleteProactivePreference(ctx context.Context, args DeleteProactivePreferenceArgs) (DeleteProactivePreferenceOutput, error) {
	deleted, err := store.DeleteProactivePreference(ctx, h.DB, args.Agent, args.ID)
	if err != nil {
		return DeleteProactivePreferenceOutput{}, oops.In(errDomain).Wrapf(err, "failed to delete proactive preference")
	}
	if !deleted {
		return DeleteProactivePreferenceOutput{}, oops.In(errDomain).With("preference_id", args.ID).Errorf("proactive preference %d not found", args.ID)
	}
	return DeleteProactivePreferenceOutput{
		Status:  model.StatusSuccess,
		ID:      args.ID,
		Message: "Proactive preference deleted successfully.",
	}, nil
}

// SetWatchStateArgs defines arguments for set_watch_state.
type SetWatchStateArgs struct {
	ScheduleID string         `json:"schedule_id"           jsonschema:"The ID of the recurring cron schedule or event watch to update."`
	WatchState map[string]any `json:"watch_state,omitempty" jsonschema:"JSON object representing persistent watch state (or null to clear)."`
}

// SetWatchStateOutput is returned by SetWatchState.
type SetWatchStateOutput struct {
	Status       string         `json:"status"`
	ScheduleID   string         `json:"schedule_id"`
	ScheduleType string         `json:"schedule_type"`
	WatchState   map[string]any `json:"watch_state,omitempty"`
	Message      string         `json:"message"`
}

// SetWatchState updates watch_state on a cron schedule or event watch trigger.
func (h *ToolHandler) SetWatchState(ctx context.Context, args SetWatchStateArgs) (SetWatchStateOutput, error) {
	id := strings.TrimSpace(args.ScheduleID)
	if id == "" {
		return SetWatchStateOutput{}, oops.In(errDomain).Errorf("'schedule_id' is required")
	}
	var rawState json.RawMessage
	if args.WatchState != nil {
		b, err := json.Marshal(args.WatchState)
		if err != nil {
			return SetWatchStateOutput{}, oops.In(errDomain).Wrapf(err, "failed to marshal watch_state")
		}
		rawState = b
	}
	if err := store.UpdateCronWatchState(ctx, h.DB, id, rawState); err == nil {
		return SetWatchStateOutput{
			Status:       model.StatusSuccess,
			ScheduleID:   id,
			ScheduleType: model.ScheduleTypeCron,
			WatchState:   args.WatchState,
			Message:      "Cron schedule watch_state updated successfully.",
		}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SetWatchStateOutput{}, oops.In(errDomain).Wrapf(err, "failed to update cron watch_state")
	}

	if err := store.UpdateEventWatchState(ctx, h.DB, id, rawState); err == nil {
		return SetWatchStateOutput{
			Status:       model.StatusSuccess,
			ScheduleID:   id,
			ScheduleType: model.ScheduleTypeEventWatch,
			WatchState:   args.WatchState,
			Message:      "Event watch watch_state updated successfully.",
		}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return SetWatchStateOutput{}, oops.In(errDomain).Wrapf(err, "failed to update event watch_state")
	}

	return SetWatchStateOutput{}, oops.In(errDomain).With("schedule_id", id).Errorf("schedule or event watch %q not found", id)
}
