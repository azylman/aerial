package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
)

type recBus struct {
	pubsub.Bus

	subject, msgID string
	err            error
}

func (b *recBus) Publish(_ context.Context, subject, msgID string, _ any) error {
	b.subject, b.msgID = subject, msgID
	return b.err
}

func TestTranslateHindsightWebhook(t *testing.T) {
	tests := []struct {
		name       string
		req        HindsightWebhookEvent
		header     string
		wantErr    bool
		wantID     string
		wantType   string
		wantTarget []string
		wantHeader string
	}{
		{"retain", HindsightWebhookEvent{EventID: "e1", Event: "retain.completed", BankID: "b", Status: "completed", Data: json.RawMessage(`{"document_id":"d1","memory_unit_count":3}`)}, "", false, "e1", "retain.completed", []string{"b", "*"}, "document_id=d1, memory_unit_count=3"},
		{"consolidation", HindsightWebhookEvent{EventID: "e2", Event: "consolidation.completed", BankID: "b", Data: json.RawMessage(`{"observations_created":2,"error_message":"x"}`)}, "", false, "e2", "consolidation.completed", []string{"b", "*"}, "observations_created=2, error_message=x"},
		{"mental model", HindsightWebhookEvent{Event: "Mental_Model.Refreshed", BankID: " b ", Data: json.RawMessage(`{"mental_model_id":"m1","name":"N","outcome":"ok"}`)}, "hdr", false, "hdr", "mental_model.refreshed", []string{"b", "*", "b:m1"}, "mental_model_id=m1, name=N, outcome=ok"},
		{"defense", HindsightWebhookEvent{EventID: "e4", Event: "memory_defense.triggered", BankID: "b", Data: json.RawMessage(`{"action":"block","matched_types":["aws"],"secret":"hunter2"}`)}, "", false, "e4", "memory_defense.triggered", []string{"b", "*"}, `matched_types=["aws"]`},
		{"missing bank", HindsightWebhookEvent{Event: "retain.completed"}, "", true, "", "", nil, ""},
		{"missing event", HindsightWebhookEvent{BankID: "b"}, "", true, "", "", nil, ""},
		{"bad data tolerated", HindsightWebhookEvent{EventID: "e5", Event: "retain.completed", BankID: "b", Data: json.RawMessage(`[1]`)}, "", false, "e5", "retain.completed", []string{"b", "*"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev, err := TranslateHindsightWebhook(tc.req, tc.header)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantID, ev.EventID)
			require.Equal(t, "hindsight", ev.Source)
			require.Equal(t, tc.wantType, ev.EventType)
			require.Equal(t, tc.wantTarget, ev.Targets)
			require.Contains(t, ev.ContextHeader, tc.wantHeader)
			require.NotContains(t, ev.ContextHeader, "hunter2")
		})
	}
}

func TestTranslateHindsightWebhookDerivedID(t *testing.T) {
	base := HindsightWebhookEvent{Event: "retain.completed", BankID: "b", OperationID: "op", Timestamp: "2026-01-02T03:04:05Z", Data: json.RawMessage(`{"a":1}`)}
	first, err := TranslateHindsightWebhook(base, "")
	require.NoError(t, err)
	require.NotEmpty(t, first.EventID)
	require.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), first.OccurredAt)

	again, err := TranslateHindsightWebhook(base, "")
	require.NoError(t, err)
	require.Equal(t, first.EventID, again.EventID)

	other := base
	other.Data = json.RawMessage(`{"a":2}`)
	diff, err := TranslateHindsightWebhook(other, "")
	require.NoError(t, err)
	require.NotEqual(t, first.EventID, diff.EventID)
}

func TestPublishHindsightEvent(t *testing.T) {
	ev := pubsub.ExternalEvent{EventID: "e1", EventType: "memory_defense.triggered"}
	bus := &recBus{}
	require.NoError(t, PublishHindsightEvent(context.Background(), bus, ev))
	require.Equal(t, "aerial.events.hindsight.memory_defense_triggered", bus.subject)
	require.Equal(t, "event:hindsight:memory_defense_triggered:e1", bus.msgID)

	require.Error(t, PublishHindsightEvent(context.Background(), &recBus{err: errors.New("nats down")}, ev))
	require.Error(t, PublishHindsightEvent(context.Background(), nil, ev))
}
