package tools

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

// WatchEventArgs defines arguments for the watch_event MCP tool.
type WatchEventArgs struct {
	ChannelID   string               `json:"channel_id"             jsonschema:"Target Discord channel ID or thread ID."`
	Source      string               `json:"source,omitempty"       jsonschema:"Event source (single-matcher shorthand): 'vanadis_build', 'vanadis_chunk', 'flux', 'github', 'sms', 'bsky', 'x', 'hindsight', or configured extra sources (e.g. 'camera')."`
	Target      string               `json:"target,omitempty"       jsonschema:"Identifier of the target entity being watched (single-matcher shorthand): build/chunk ID for Vanadis, 'owner/repo' for flux, 'owner/repo[:branch]', 'owner/repo:workflow:<filename>' (preferred for workflow_dispatch), or 'owner/repo:run:<id>' for github, E.164 phone number / '*' for sms, or '<bank_id>', '*', or '<bank_id>:<mental_model_id>' for hindsight."`
	EventType   string               `json:"event_type,omitempty"   jsonschema:"Type of event to watch (single-matcher shorthand): 'completed' or 'failed' (vanadis_build); 'merged', 'completed', or 'failed' (vanadis_chunk); 'sync_success' or 'sync_failed' (flux); 'pr_merged', 'ci_passed', or 'ci_failed' (github); 'received' (sms); 'retain.completed', 'consolidation.completed', 'mental_model.refreshed', or 'memory_defense.triggered' (hindsight); or source-specific type for bsky/x/extra sources."`
	Matchers    []model.EventMatcher `json:"matchers,omitempty"     jsonschema:"Optional list of {source, target, event_type} matchers attached to this trigger (alternative to scalar source/target/event_type)."`
	Prompt      string               `json:"prompt"                 jsonschema:"Instructions to execute when the event triggers."`
	Effort      string               `json:"effort,omitempty"       jsonschema:"Effort tier: 'low', 'medium', or 'high'. Defaults to 'medium'."`
	Persistent  *bool                `json:"persistent,omitempty"   jsonschema:"Whether the event watch trigger remains active after firing (default false)."`
	Silent      *bool                `json:"silent,omitempty"       jsonschema:"If true, suppress direct Discord delivery and run in a headless silent turn (escalate via /prompt or escalate_to_discord only if needed). Defaults to false."`
	ToolProfile string               `json:"tool_profile,omitempty" jsonschema:"Optional isolated tool profile name (matches ^[a-z0-9][a-z0-9_-]{0,62}$). When set, silent turns use the profile runtime and escalate via escalate_to_discord."`
	Agent       string               `json:"agent,omitempty"        jsonschema:"Target agent namespace (defaults to caller agent)."`
}

// UpdateEventWatchArgs defines arguments for the update_event_watch MCP tool.
type UpdateEventWatchArgs struct {
	WatchID     string               `json:"watch_id"               jsonschema:"The ID of the event watch trigger to update."`
	ChannelID   string               `json:"channel_id,omitempty"   jsonschema:"New target Discord channel ID or thread ID."`
	Source      string               `json:"source,omitempty"       jsonschema:"New event source (single-matcher shorthand)."`
	Target      string               `json:"target,omitempty"       jsonschema:"New target entity identifier (single-matcher shorthand)."`
	EventType   string               `json:"event_type,omitempty"   jsonschema:"New event type (single-matcher shorthand)."`
	Matchers    []model.EventMatcher `json:"matchers,omitempty"     jsonschema:"Replacement list of {source, target, event_type} matchers."`
	Prompt      string               `json:"prompt,omitempty"       jsonschema:"New prompt instructions."`
	Effort      string               `json:"effort,omitempty"       jsonschema:"New effort tier: 'low', 'medium', or 'high'."`
	Persistent  *bool                `json:"persistent,omitempty"   jsonschema:"Whether the event watch trigger remains active after firing."`
	Silent      *bool                `json:"silent,omitempty"       jsonschema:"If true, suppress direct Discord delivery and run in a headless silent turn (escalate via /prompt or escalate_to_discord only if needed)."`
	ToolProfile string               `json:"tool_profile,omitempty" jsonschema:"Optional isolated tool profile name (matches ^[a-z0-9][a-z0-9_-]{0,62}$)."`
	WatchState  map[string]any       `json:"watch_state,omitempty"  jsonschema:"Optional JSONB watch_state object persisted on the event watch and injected into future runs."`
}

// WatchEventOutput is returned by WatchEvent and UpdateEventWatch.
type WatchEventOutput struct {
	Status      string               `json:"status"`
	WatchID     string               `json:"watch_id"`
	ChannelID   string               `json:"channel_id"`
	Source      string               `json:"source"`
	Target      string               `json:"target"`
	EventType   string               `json:"event_type"`
	Matchers    []model.EventMatcher `json:"matchers"`
	Effort      string               `json:"effort"`
	Persistent  bool                 `json:"persistent"`
	Silent      bool                 `json:"silent"`
	ToolProfile string               `json:"tool_profile,omitempty"`
	Message     string               `json:"message"`
}

func (h *ToolHandler) extraEventSources() []string {
	if h != nil && h.Cfg != nil {
		return h.Cfg.ExtraEventSources
	}
	return nil
}

func resolveWatchMatchers(rawMatchers []model.EventMatcher, source, target, eventType string, fallback *model.EventTrigger, extraSources ...string) ([]model.EventMatcher, bool, error) {
	hasMatchers := len(rawMatchers) > 0
	source = strings.TrimSpace(source)
	target = strings.TrimSpace(target)
	eventType = strings.TrimSpace(eventType)
	hasScalar := source != "" || target != "" || eventType != ""

	if hasMatchers && hasScalar {
		return nil, false, oops.In(errDomain).Errorf("specify either 'matchers' or scalar 'source'/'target'/'event_type', not both")
	}
	if hasMatchers {
		norm, valErr := model.ValidateEventWatchMatchers(rawMatchers, extraSources...)
		if valErr != nil {
			return nil, false, valErr
		}
		return norm, true, nil
	}
	if !hasScalar && fallback != nil {
		return nil, false, nil
	}
	if fallback != nil {
		if source == "" {
			source = fallback.Source
		}
		if target == "" {
			target = fallback.Target
		}
		if eventType == "" {
			eventType = fallback.EventType
		}
	}
	norm, valErr := model.ValidateEventWatchMatchers([]model.EventMatcher{{
		Source:    source,
		Target:    target,
		EventType: eventType,
	}}, extraSources...)
	if valErr != nil {
		return nil, false, valErr
	}
	return norm, true, nil
}

// WatchEvent registers a deterministic event watch trigger.
func (h *ToolHandler) WatchEvent(ctx context.Context, args WatchEventArgs) (WatchEventOutput, error) {
	channelID := strings.TrimSpace(args.ChannelID)
	if !discordutil.IsSnowflake(channelID) {
		return WatchEventOutput{}, oops.In(errDomain).Errorf("'channel_id' is required and must be a valid numeric snowflake")
	}

	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		return WatchEventOutput{}, oops.In(errDomain).Errorf("'prompt' is required")
	}

	effortStr := strings.TrimSpace(args.Effort)
	if effortStr == "" {
		effortStr = model.EffortMedium
	}
	effort, err := model.NormalizeEffort(effortStr)
	if err != nil {
		return WatchEventOutput{}, err
	}

	persistent := args.Persistent != nil && *args.Persistent
	silent := args.Silent != nil && *args.Silent

	toolProfile, err := model.NormalizeToolProfile(args.ToolProfile)
	if err != nil {
		return WatchEventOutput{}, err
	}

	normMatchers, _, err := resolveWatchMatchers(args.Matchers, args.Source, args.Target, args.EventType, nil, h.extraEventSources()...)
	if err != nil {
		return WatchEventOutput{}, err
	}

	for _, m := range normMatchers {
		if err = store.ValidateLiveEventTarget(ctx, h.DB, m.Source, m.Target); err != nil {
			return WatchEventOutput{}, err
		}
	}

	id := uuid.New().String()
	trigger := model.EventTrigger{
		ID:          id,
		ChannelID:   channelID,
		Source:      normMatchers[0].Source,
		Target:      normMatchers[0].Target,
		EventType:   normMatchers[0].EventType,
		Matchers:    normMatchers,
		Prompt:      prompt,
		Effort:      effort,
		CreatedAt:   time.Now().UTC(),
		Persistent:  persistent,
		Silent:      silent,
		ToolProfile: toolProfile,
		Agent:       model.NormalizeAgent(args.Agent),
	}

	if err = store.InsertEventTrigger(ctx, h.DB, trigger); err != nil {
		return WatchEventOutput{}, oops.In(errDomain).Wrapf(err, "failed to persist event trigger")
	}

	// TOCTOU guard: re-verify Vanadis target state after insertion.
	for _, m := range normMatchers {
		if m.Source == model.SourceVanadisBuild || m.Source == model.SourceVanadisChunk {
			if liveErr := store.ValidateLiveEventTarget(ctx, h.DB, m.Source, m.Target); liveErr != nil {
				if _, delErr := store.DeleteEventTrigger(ctx, h.DB, id); delErr != nil {
					log.Printf("[Haro] failed to rollback event trigger %s: %v", id, delErr)
				}
				return WatchEventOutput{}, oops.In(errDomain).Wrapf(liveErr, "target entered terminal state during registration")
			}
		}
	}

	return WatchEventOutput{
		Status:      model.StatusSuccess,
		WatchID:     id,
		ChannelID:   channelID,
		Source:      trigger.Source,
		Target:      trigger.Target,
		EventType:   trigger.EventType,
		Matchers:    normMatchers,
		Effort:      effort,
		Persistent:  trigger.Persistent,
		Silent:      trigger.Silent,
		ToolProfile: trigger.ToolProfile,
		Message:     "Event watch registered successfully.",
	}, nil
}

// UpdateEventWatch updates mutable fields of an existing event watch trigger in-place.
func (h *ToolHandler) UpdateEventWatch(ctx context.Context, args UpdateEventWatchArgs) (WatchEventOutput, error) {
	id := strings.TrimSpace(args.WatchID)
	if id == "" {
		return WatchEventOutput{}, oops.In(errDomain).Errorf("'watch_id' is required")
	}

	trig, err := store.GetEventTrigger(ctx, h.DB, id)
	if err != nil {
		return WatchEventOutput{}, err
	}

	if channelID := strings.TrimSpace(args.ChannelID); channelID != "" {
		if !discordutil.IsSnowflake(channelID) {
			return WatchEventOutput{}, oops.In(errDomain).Errorf("'channel_id' must be a valid numeric snowflake")
		}
		trig.ChannelID = channelID
	}
	if prompt := strings.TrimSpace(args.Prompt); prompt != "" {
		trig.Prompt = prompt
	}
	if effortTier := strings.TrimSpace(args.Effort); effortTier != "" {
		effort, normErr := model.NormalizeEffort(effortTier)
		if normErr != nil {
			return WatchEventOutput{}, normErr
		}
		trig.Effort = effort
	}
	if args.Persistent != nil {
		trig.Persistent = *args.Persistent
	}
	if args.Silent != nil {
		trig.Silent = *args.Silent
	}
	if strings.TrimSpace(args.ToolProfile) != "" {
		toolProfile, profErr := model.NormalizeToolProfile(args.ToolProfile)
		if profErr != nil {
			return WatchEventOutput{}, profErr
		}
		trig.ToolProfile = toolProfile
	}
	if args.WatchState != nil {
		rawState, mErr := json.Marshal(args.WatchState)
		if mErr != nil {
			return WatchEventOutput{}, oops.In(errDomain).Wrapf(mErr, "failed to marshal watch_state")
		}
		trig.WatchState = rawState
	}

	normMatchers, matchersChanged, err := resolveWatchMatchers(args.Matchers, args.Source, args.Target, args.EventType, trig, h.extraEventSources()...)
	if err != nil {
		return WatchEventOutput{}, err
	}
	if matchersChanged {
		for _, m := range normMatchers {
			if err = store.ValidateLiveEventTarget(ctx, h.DB, m.Source, m.Target); err != nil {
				return WatchEventOutput{}, err
			}
		}
		trig.Matchers = normMatchers
		trig.Source = normMatchers[0].Source
		trig.Target = normMatchers[0].Target
		trig.EventType = normMatchers[0].EventType
	}

	if err = store.UpdateEventTrigger(ctx, h.DB, *trig); err != nil {
		return WatchEventOutput{}, oops.In(errDomain).Wrapf(err, "failed to update event watch")
	}

	return WatchEventOutput{
		Status:      model.StatusSuccess,
		WatchID:     id,
		ChannelID:   trig.ChannelID,
		Source:      trig.Source,
		Target:      trig.Target,
		EventType:   trig.EventType,
		Matchers:    trig.Matchers,
		Effort:      trig.Effort,
		Persistent:  trig.Persistent,
		Silent:      trig.Silent,
		ToolProfile: trig.ToolProfile,
		Message:     "Event watch updated successfully.",
	}, nil
}
