package ticker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
)

type eventWatchTestCase struct {
	name           string
	title          string
	seedTrigger    bool
	persistent     bool
	closedDB       bool
	nilDispatcher  bool
	dispatchErr    error
	wantErr        bool
	wantDispatched bool
	wantDeleted    bool
	wantCleared    bool
	wantCode       int
}

func verifyEventWatchOutcome(ctx context.Context, t *testing.T, db *sql.DB, tc eventWatchTestCase, triggerID string, disp dispatch.PromptDispatcher) {
	t.Helper()
	if !tc.nilDispatcher && disp != nil {
		fDisp, ok := disp.(*fakeDispatcher)
		require.True(t, ok, "expected *fakeDispatcher")
		if tc.wantDispatched {
			require.NotEmpty(t, fDisp.dispatched, "expected prompt dispatch, got none")
			assert.Equal(t, tc.title, fDisp.dispatched[0].Title, "dispatched title")
		} else {
			assert.Empty(t, fDisp.dispatched, "expected no prompt dispatch")
		}
	}

	if tc.seedTrigger {
		_, getErr := store.GetEventTrigger(ctx, db, triggerID)
		if tc.wantDeleted {
			assert.Error(t, getErr, "expected trigger to be deleted, still found")
		} else {
			assert.NoError(t, getErr, "expected trigger to exist")
		}
	}
}

func seedEventWatchTriggerForTest(ctx context.Context, t *testing.T, db *sql.DB, tc eventWatchTestCase, triggerID string) {
	t.Helper()
	if tc.closedDB {
		_ = db.Close()
		return
	}
	if !tc.seedTrigger {
		return
	}
	require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:         triggerID,
		ChannelID:  "100000000000000001",
		Source:     "flux",
		Target:     "aerial",
		EventType:  "sync_success",
		Prompt:     "Deploy finished",
		Persistent: tc.persistent,
	}), "InsertEventTrigger failed")
}

func TestHaroEventWatch_Fire(t *testing.T) {
	t.Parallel()
	tests := []eventWatchTestCase{
		{
			name:           "missing trigger clears state and ends terminally with 404",
			seedTrigger:    false,
			wantDispatched: false,
			wantCleared:    true,
			wantErr:        true,
			wantCode:       http.StatusNotFound,
		},
		{
			name:           "eri 4xx ends terminally and leaves trigger untouched",
			seedTrigger:    true,
			dispatchErr:    restate.ToTerminalError(errors.New("restate prompt dispatch error (400): bad channel"), restate.WithErrorCode(http.StatusBadRequest)),
			wantErr:        true,
			wantCode:       http.StatusBadRequest,
			wantDispatched: true,
		},
		{
			name:          "nil dispatcher returns error",
			seedTrigger:   true,
			nilDispatcher: true,
			wantErr:       true,
		},
		{
			name:           "dispatch error returns error and leaves trigger untouched",
			seedTrigger:    true,
			dispatchErr:    errors.New("dispatch failed"),
			wantErr:        true,
			wantDispatched: true,
			wantDeleted:    false,
		},
		{
			name:           "non-persistent trigger dispatch success deletes trigger and clears state",
			seedTrigger:    true,
			persistent:     false,
			wantDispatched: true,
			wantDeleted:    true,
			wantCleared:    true,
		},
		{
			name:           "forwards explicit title into prompt dispatch",
			title:          "Custom thread title",
			seedTrigger:    true,
			persistent:     true,
			wantDispatched: true,
			wantDeleted:    false,
		},
		{
			name:           "persistent trigger dispatch success leaves trigger untouched",
			seedTrigger:    true,
			persistent:     true,
			wantDispatched: true,
			wantDeleted:    false,
		},
		{
			name:     "closed db returns error",
			closedDB: true,
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openTickerTestDB(t)
			ctx := context.Background()
			triggerID := "trig-" + tc.name

			seedEventWatchTriggerForTest(ctx, t, db, tc, triggerID)

			h := restatetest.NewObjectHarness(t, triggerID)

			var disp dispatch.PromptDispatcher
			if !tc.nilDispatcher {
				disp = &fakeDispatcher{
					response: dispatch.PromptDispatchResponse{
						Status:    model.StatusCompleted,
						ChannelID: "100000000000000001",
						MessageID: "msg-event-1",
					},
					err: tc.dispatchErr,
				}
			}

			w := NewHaroEventWatch(db, disp)
			_, err := w.Fire(h.ObjCtx, EventWatchFireRequest{
				TriggerID:     triggerID,
				Title:         tc.title,
				ContextHeader: "Flux sync",
				EventID:       "ev-1",
			})

			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantCode, restatetest.TerminalCode(err), "terminal code (err %v)", err)

			assert.Equal(t, tc.wantCleared, h.ClearedAll())
			verifyEventWatchOutcome(ctx, t, db, tc, triggerID, disp)
		})
	}
}

type externalEventTestCase struct {
	name         string
	source       string
	targets      []string
	title        string
	nilDB        bool
	noIngress    bool
	seedTrigger  bool
	triggerCount int
	statusCode   int
	wantErr      bool
	wantRequest  string
}

func seedExternalEventTriggersForTest(ctx context.Context, t *testing.T, db *sql.DB, tc externalEventTestCase, now time.Time) {
	t.Helper()
	if tc.name == "closed db returns error" && db != nil {
		_ = db.Close()
		return
	}
	if tc.seedTrigger {
		require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
			ID:        "trig-ext-" + tc.name,
			ChannelID: "100000000000000001",
			Source:    tc.source,
			Target:    "aerial",
			EventType: "sync_success",
			Prompt:    "Prompt",
			CreatedAt: now,
		}), "InsertEventTrigger failed")
	}
	for i := range tc.triggerCount {
		require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
			ID:        fmt.Sprintf("trig-ext-%s-%d", tc.name, i),
			ChannelID: "100000000000000001",
			Source:    tc.source,
			Target:    "aerial",
			EventType: "sync_success",
			Prompt:    "Prompt",
			CreatedAt: now,
		}), "InsertEventTrigger failed")
	}
}

func TestHandleExternalEvent(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	tests := []externalEventTestCase{
		{name: "healthcheck source is no-op", source: "healthcheck", targets: []string{"a"}},
		{name: "empty targets is no-op", source: "flux", targets: []string{}},
		{name: "nil db returns error", source: "flux", targets: []string{"a"}, nilDB: true, wantErr: true},
		{name: "closed db returns error", source: "flux", targets: []string{"a"}, statusCode: http.StatusOK, wantErr: true},
		{
			name:        "matching trigger success",
			source:      "flux",
			targets:     []string{"aerial"},
			seedTrigger: true,
			statusCode:  http.StatusAccepted,
			wantErr:     false,
			wantRequest: "/HaroEventWatch/trig-ext-matching trigger success/Fire/send key=haro:event:trig-ext-matching trigger success:ev-123",
		},
		{
			name:        "matching trigger forwards title",
			source:      "flux",
			targets:     []string{"aerial"},
			title:       "Custom event title",
			seedTrigger: true,
			statusCode:  http.StatusAccepted,
			wantErr:     false,
			wantRequest: "/HaroEventWatch/trig-ext-matching trigger forwards title/Fire/send key=haro:event:trig-ext-matching trigger forwards title:ev-123",
		},
		{
			name:        "matching trigger post failure",
			source:      "flux",
			targets:     []string{"aerial"},
			seedTrigger: true,
			statusCode:  http.StatusInternalServerError,
			wantErr:     true,
		},
		{name: "matching trigger without ingress URL errors", source: "flux", targets: []string{"aerial"}, seedTrigger: true, noIngress: true, wantErr: true},
		{
			name:         "multiple triggers continues loop on error",
			source:       "flux",
			targets:      []string{"aerial"},
			triggerCount: 2,
			statusCode:   http.StatusInternalServerError,
			wantErr:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var db *sql.DB
			ctx := context.Background()
			if !tc.nilDB {
				db = openTickerTestDB(t)
			}
			seedExternalEventTriggersForTest(ctx, t, db, tc, now)

			called := 0
			var lastRequest string
			var lastBody []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called++
				lastRequest = r.URL.Path + " key=" + r.Header.Get("Idempotency-Key")
				body, readErr := io.ReadAll(r.Body)
				assert.NoError(t, readErr, "read request body")
				lastBody = body
				w.WriteHeader(tc.statusCode)
				if tc.statusCode >= 200 && tc.statusCode < 300 {
					_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
				}
			}))
			defer srv.Close()

			ev := pubsub.ExternalEvent{
				EventID:       "ev-123",
				Source:        tc.source,
				Targets:       tc.targets,
				Title:         tc.title,
				EventType:     "sync_success",
				ContextHeader: "Sync",
			}

			ingressURL := srv.URL
			if tc.noIngress {
				ingressURL = ""
			}
			err := HandleExternalEvent(ctx, db, ingressURL, ev, srv.Client())
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.triggerCount > 0 {
				assert.Equal(t, tc.triggerCount, called, "called")
			}
			if tc.wantRequest != "" {
				assert.Equal(t, tc.wantRequest, lastRequest, "ingress request")
				var payload map[string]any
				require.NoError(t, json.Unmarshal(lastBody, &payload), "unmarshal fire request")
				if tc.title != "" {
					assert.Equal(t, tc.title, payload["title"], "fire request title")
				} else {
					_, hasTitle := payload["title"]
					assert.False(t, hasTitle, "expected omitted title when empty")
				}
			}
		})
	}
}

func TestHaroEventWatch_FireSilentToolProfile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		toolProfile     string
		wantContains    string
		wantNotContains string
	}{
		{
			name:            "with tool_profile forwards profile and uses escalate_to_discord",
			toolProfile:     "readonly_social",
			wantContains:    "escalate_to_discord",
			wantNotContains: "http://eri.aerial/prompt",
		},
		{
			name:            "empty tool_profile keeps legacy curl prompt",
			toolProfile:     "",
			wantContains:    "http://eri.aerial/prompt",
			wantNotContains: "escalate_to_discord",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := openTickerTestDB(t)
			ctx := t.Context()
			triggerID := "trig-silent-" + tc.name
			require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
				ID:          triggerID,
				ChannelID:   "100000000000000001",
				Source:      "x",
				Target:      "main",
				EventType:   "mention",
				Prompt:      "Inspect X event",
				Persistent:  true,
				Silent:      true,
				ToolProfile: tc.toolProfile,
			}))

			h := restatetest.NewObjectHarness(t, triggerID)
			disp := &fakeDispatcher{}
			w := NewHaroEventWatch(db, disp)

			_, err := w.Fire(h.ObjCtx, EventWatchFireRequest{
				TriggerID:     triggerID,
				Title:         "X mention",
				ContextHeader: "Mention payload",
				EventID:       "ev-silent-1",
			})
			require.NoError(t, err)
			require.Len(t, disp.dispatchedRequests, 1)
			assert.Equal(t, tc.toolProfile, disp.dispatchedRequests[0].ToolProfile)
			assert.Equal(t, "Mention payload\n\nInspect X event", disp.dispatchedRequests[0].Prompt)
			assert.NotContains(t, disp.dispatchedRequests[0].Prompt, "<SILENT_TURN_INSTRUCTIONS>")
			assert.NotContains(t, disp.dispatchedRequests[0].Prompt, "<PROACTIVE_PREFERENCES>")
			assert.NotContains(t, disp.dispatchedRequests[0].Prompt, "<WATCH_STATE>")
			assert.Contains(t, disp.dispatchedRequests[0].PromptContext, "<SILENT_TURN_INSTRUCTIONS>")
			assert.Contains(t, disp.dispatchedRequests[0].PromptContext, tc.wantContains)
			assert.NotContains(t, disp.dispatchedRequests[0].PromptContext, tc.wantNotContains)
		})
	}
}

func TestHaroEventWatch_FireSeparatesProactiveContext(t *testing.T) {
	t.Parallel()
	db := openTickerTestDB(t)
	ctx := t.Context()

	_, err := store.UpsertProactivePreference(ctx, db, model.ProactivePreference{
		Agent:    "aerial",
		Scope:    "global",
		RuleText: "Keep event updates concise",
		Source:   model.SourceUserExplicit,
		Active:   true,
	})
	require.NoError(t, err)

	triggerID := "trig-proactive-ctx"
	require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:         triggerID,
		ChannelID:  "100000000000000001",
		Source:     "flux",
		Target:     "aerial",
		EventType:  "sync_success",
		Prompt:     "Verify rollout",
		Persistent: true,
		Silent:     false,
		WatchState: json.RawMessage(`{"rev":12}`),
	}))

	h := restatetest.NewObjectHarness(t, triggerID)
	disp := &fakeDispatcher{}
	w := NewHaroEventWatch(db, disp)

	_, err = w.Fire(h.ObjCtx, EventWatchFireRequest{
		TriggerID:     triggerID,
		Title:         "Flux Sync",
		ContextHeader: "Sync complete",
		EventID:       "ev-proactive-1",
	})
	require.NoError(t, err)
	require.Len(t, disp.dispatched, 1)
	assert.Equal(t, "Sync complete\n\nVerify rollout", disp.dispatched[0].Prompt)
	assert.NotContains(t, disp.dispatched[0].Prompt, "<PROACTIVE_PREFERENCES>")
	assert.NotContains(t, disp.dispatched[0].Prompt, "<WATCH_STATE>")
	assert.Contains(t, disp.dispatched[0].PromptContext, "<PROACTIVE_PREFERENCES>\n- [global] Keep event updates concise\n</PROACTIVE_PREFERENCES>")
	assert.Contains(t, disp.dispatched[0].PromptContext, "<WATCH_STATE>\n{\"rev\":12}\n</WATCH_STATE>")
}
