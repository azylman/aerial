package ticker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/metrics"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

// EventWatchFireRequest is the input payload for HaroEventWatch.Fire.
type EventWatchFireRequest struct {
	TriggerID     string `json:"trigger_id,omitempty"`
	Title         string `json:"title,omitempty"`
	ContextHeader string `json:"context_header,omitempty"`
	EventID       string `json:"event_id"`
}

// HaroEventWatch is a Restate Virtual Object keyed by trigger_id managing durable event watch firing.
type HaroEventWatch struct {
	db         *sql.DB
	dispatcher dispatch.PromptDispatcher
}

// NewHaroEventWatch constructs a HaroEventWatch Virtual Object handler.
func NewHaroEventWatch(db *sql.DB, dispatcher dispatch.PromptDispatcher) *HaroEventWatch {
	return &HaroEventWatch{
		db:         db,
		dispatcher: dispatcher,
	}
}

// eventWatchLoad is the load-trigger step result: the trigger fields the
// dispatch needs.
type eventWatchLoad struct {
	ID          string          `json:"id"`
	ChannelID   string          `json:"channel_id"`
	Prompt      string          `json:"prompt"`
	Effort      string          `json:"effort"`
	Agent       string          `json:"agent"`
	Persistent  bool            `json:"persistent"`
	Silent      bool            `json:"silent,omitempty"`
	ToolProfile string          `json:"tool_profile,omitempty"`
	WatchState  json.RawMessage `json:"watch_state,omitempty"`
}

// Fire executes the event watch trigger in three durable Restate steps:
// load the trigger, dispatch the prompt, then consume the trigger. A deleted
// watch clears the object's state and ends terminally (404); a dispatch eri
// permanently rejects also ends terminally. A consumed one-shot watch clears
// the object's state after its last step.
func (w *HaroEventWatch) Fire(ctx restate.ObjectContext, req EventWatchFireRequest) (restate.Void, error) {
	triggerID := restate.Key(ctx)

	// Step 1: load-trigger
	loaded, err := restate.Run(ctx, func(rc restate.RunContext) (eventWatchLoad, error) {
		trig, getErr := withStoreTimeout(rc, func(c context.Context) (*model.EventTrigger, error) {
			return store.GetEventTrigger(c, w.db, triggerID)
		})
		if getErr != nil {
			return eventWatchLoad{}, getErr
		}
		rawWatchState, marshalErr := encodeWatchState(trig.WatchState)
		if marshalErr != nil {
			return eventWatchLoad{}, marshalErr
		}
		return eventWatchLoad{
			ID:          trig.ID,
			ChannelID:   trig.ChannelID,
			Prompt:      trig.Prompt,
			Effort:      trig.Effort,
			Agent:       trig.Agent,
			Persistent:  trig.Persistent,
			Silent:      trig.Silent,
			ToolProfile: trig.ToolProfile,
			WatchState:  rawWatchState,
		}, nil
	}, restate.WithName("load-trigger"))
	if restate.IsTerminalError(err) && restate.AsTerminalError(err).Code() == http.StatusNotFound {
		// The watch was cancelled (or already consumed): nothing is left to track.
		restate.ClearAll(ctx)
		return restate.Void{}, err
	}
	if err != nil {
		return restate.Void{}, err
	}

	// Step 2: dispatch-event
	if _, err = restatekit.RunInSpan(ctx, "haro.eventwatch.handle", func(stepCtx context.Context, rc restate.RunContext) (restate.Void, error) {
		if w.dispatcher == nil {
			return restate.Void{}, oops.In(errDomain).New("dispatcher not initialized")
		}
		watchState, decodeErr := model.DecodeWatchState(loaded.WatchState)
		if decodeErr != nil {
			return restate.Void{}, decodeErr
		}
		prompt := model.FormatEventTriggerPrompt(req.ContextHeader, loaded.Prompt)
		prefs := loadProactivePrefs(stepCtx, w.db, loaded.Agent, loaded.ID, req.Title)
		msgID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("event_watch:"+strings.TrimSpace(loaded.ID)+":"+strings.TrimSpace(req.EventID))).String()
		start := time.Now()
		var dispErr error
		if loaded.Silent {
			promptCtx := model.BuildSilentContextForProfile(loaded.ChannelID, strutil.FirstNonEmpty(req.Title, "Event Watch"), loaded.ToolProfile, prefs, watchState)
			_, dispErr = dispatch.TraceFire(stepCtx, model.ScheduleTypeEventWatch, loaded.ID, func(dispCtx context.Context) (eriwire.DispatchEnqueueResponse, error) {
				return w.dispatcher.Dispatch(dispCtx, eriwire.BrainDispatchRequest{
					ID:            msgID,
					Source:        model.ScheduleTypeEventWatch,
					SessionID:     "",
					TargetID:      strings.TrimSpace(loaded.ChannelID),
					ToolProfile:   loaded.ToolProfile,
					Prompt:        prompt,
					PromptContext: promptCtx,
					Effort:        loaded.Effort,
					Agent:         loaded.Agent,
				})
			})
		} else {
			promptCtx := model.FormatProactiveContext(prefs, watchState)
			_, dispErr = dispatch.TraceFire(stepCtx, model.ScheduleTypeEventWatch, loaded.ID, func(dispCtx context.Context) (dispatch.PromptDispatchResponse, error) {
				return w.dispatcher.DispatchPrompt(dispCtx, dispatch.PromptDispatchRequest{
					ChannelID:     loaded.ChannelID,
					Title:         req.Title,
					MessageID:     msgID,
					Prompt:        prompt,
					PromptContext: promptCtx,
					Effort:        loaded.Effort,
					Agent:         loaded.Agent,
				})
			})
		}
		metrics.RecordScheduleDispatchDuration(model.ScheduleTypeEventWatch, time.Since(start).Seconds())
		if dispErr != nil {
			metrics.RecordScheduleRun(model.ScheduleTypeEventWatch, model.StatusFailed)
			return restate.Void{}, dispErr
		}
		metrics.RecordScheduleRun(model.ScheduleTypeEventWatch, model.StatusCompleted)
		return restate.Void{}, nil
	}, restate.WithName("dispatch-event")); err != nil {
		return restate.Void{}, err
	}

	// Step 3: consume-trigger (one-shot triggers only).
	if !loaded.Persistent {
		_, err = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
			_, consumeErr := withStoreTimeout(rc, func(c context.Context) (bool, error) {
				return store.ConsumeEventTrigger(c, w.db, triggerID)
			})
			return restate.Void{}, consumeErr
		}, restate.WithName("consume-trigger"))
		if err != nil {
			return restate.Void{}, err
		}
		// A one-shot watch is deleted once consumed; its object is done.
		restate.ClearAll(ctx)
	}
	return restate.Void{}, nil
}

// eventIngressClient bounds the one-way /send posts the external-event
// consumer makes; Restate acknowledges a send without running the handler.
var eventIngressClient = tracing.Client(&http.Client{Timeout: 10 * time.Second})

// HandleExternalEvent queries matching triggers and enqueues HaroEventWatch/<triggerID>/Fire
// one-way via Restate ingress /send, keyed by trigger ID + event ID, so the single
// event consumer never blocks on a dispatch.
func HandleExternalEvent(ctx context.Context, db *sql.DB, restateIngressURL string, ev pubsub.ExternalEvent, client ...*http.Client) error {
	if ev.Source == "healthcheck" || len(ev.Targets) == 0 {
		return nil
	}
	if db == nil {
		return oops.In(errDomain).New("database not initialized")
	}
	triggers, err := store.QueryMatchingEventTriggers(ctx, db, ev.Source, ev.Targets, ev.EventType)
	if err != nil {
		return err
	}
	if len(triggers) > 0 && strings.TrimSpace(restateIngressURL) == "" {
		return oops.In(errDomain).New("restate ingress URL not configured")
	}
	httpClient := eventIngressClient
	if len(client) > 0 && client[0] != nil {
		httpClient = tracing.Client(client[0])
	}
	ic := ingress.NewClient(strings.TrimRight(strings.TrimSpace(restateIngressURL), "/"), ingress.WithHttpClient(httpClient))
	var errs []error
	for _, trig := range triggers {
		idempotencyKey := fmt.Sprintf("haro:event:%s:%s", trig.ID, ev.EventID)
		var opts []ingress.SendOption
		if key := strings.TrimSpace(idempotencyKey); key != "" {
			opts = append(opts, restate.WithIdempotencyKey(key))
		}
		payload := EventWatchFireRequest{
			TriggerID:     trig.ID,
			Title:         ev.Title,
			ContextHeader: ev.ContextHeader,
			EventID:       ev.EventID,
		}
		if _, postErr := ingress.ObjectSend[EventWatchFireRequest](ic, "HaroEventWatch", url.PathEscape(trig.ID), "Fire").Send(ctx, payload, opts...); postErr != nil {
			log.Printf("[Haro] error firing event watch %s (%s): %v", trig.ID, trig.Source, postErr)
			errs = append(errs, postErr)
		}
	}
	return errors.Join(errs...)
}
