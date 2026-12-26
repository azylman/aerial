package alerts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

const (
	hindsightSource           = "hindsight"
	hindsightMentalModelEvent = "mental_model.refreshed"
)

// hindsightSummaryFields lists the safe Data keys summarized per event type.
// Raw document text and secrets are never included.
var hindsightSummaryFields = map[string][]string{
	"retain.completed":         {"document_id", "memory_unit_count"},
	"consolidation.completed":  {"observations_created", "observations_updated", "observations_deleted", "error_message"},
	hindsightMentalModelEvent:  {"mental_model_id", "name", "outcome", "failure_reason", "error_message"},
	"memory_defense.triggered": {"action", "detector", "document_id", "matched_types", "message"},
}

// HindsightWebhookEvent is the JSON body Hindsight POSTs for webhook deliveries.
type HindsightWebhookEvent struct {
	EventID     string          `json:"event_id"`
	Event       string          `json:"event"`
	BankID      string          `json:"bank_id"`
	OperationID string          `json:"operation_id"`
	Status      string          `json:"status"`
	Timestamp   string          `json:"timestamp"`
	Data        json.RawMessage `json:"data"`
}

// TranslateHindsightWebhook converts a Hindsight webhook payload into an ExternalEvent.
func TranslateHindsightWebhook(req HindsightWebhookEvent, headerEventID string) (pubsub.ExternalEvent, error) {
	event := strings.ToLower(strings.TrimSpace(req.Event))
	bank := strings.TrimSpace(req.BankID)
	if event == "" || bank == "" {
		return pubsub.ExternalEvent{}, oops.In(errDomain).New("hindsight webhook missing event or bank_id")
	}
	eventID := strings.TrimSpace(req.EventID)
	if eventID == "" {
		eventID = strings.TrimSpace(headerEventID)
	}
	if eventID == "" {
		// Deterministic so redeliveries of the same ID-less payload deduplicate.
		sum := sha256.Sum256([]byte(strings.Join([]string{
			event, bank, req.OperationID, req.Status, req.Timestamp, string(req.Data),
		}, "\x00")))
		eventID = "derived-" + hex.EncodeToString(sum[:16])
	}

	data := map[string]any{}
	if len(req.Data) > 0 {
		// Non-object data is tolerated; it simply yields no summary fields.
		if err := json.Unmarshal(req.Data, &data); err != nil {
			data = map[string]any{}
		}
	}

	targets := []string{bank, "*"}
	if event == hindsightMentalModelEvent {
		if id := stringField(data, "mental_model_id"); id != "" {
			targets = append(targets, bank+":"+id)
		}
	}

	occurred := time.Now().UTC()
	if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(req.Timestamp)); err == nil {
		occurred = ts.UTC()
	}

	return pubsub.ExternalEvent{
		EventID:       eventID,
		Source:        hindsightSource,
		EventType:     event,
		Targets:       model.DedupeTrimmedStrings(targets),
		ContextHeader: hindsightHeader(event, bank, strings.TrimSpace(req.Status), data),
		OccurredAt:    occurred,
	}, nil
}

func hindsightHeader(event, bank, status string, data map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Hindsight %s on bank %s", event, bank)
	if status != "" {
		fmt.Fprintf(&b, " (%s)", status)
	}
	var parts []string
	for _, key := range hindsightSummaryFields[event] {
		if v := stringField(data, key); v != "" {
			parts = append(parts, key+"="+v)
		}
	}
	if len(parts) > 0 {
		b.WriteString(": " + strings.Join(parts, ", "))
	}
	return b.String()
}

func stringField(data map[string]any, key string) string {
	v, ok := data[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64, bool:
		return fmt.Sprint(t)
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(raw)
	}
}

// PublishHindsightEvent synchronously publishes ev to AERIAL_EVENTS, awaiting PubAck.
func PublishHindsightEvent(ctx context.Context, bus pubsub.Bus, ev pubsub.ExternalEvent) error {
	if bus == nil {
		return oops.In(errDomain).New("event bus not initialized")
	}
	token := pubsub.SanitizeSubjectToken(ev.EventType)
	subject := "aerial.events.hindsight." + token
	msgID := fmt.Sprintf("event:hindsight:%s:%s", token, ev.EventID)
	if err := bus.Publish(ctx, subject, msgID, ev); err != nil {
		return oops.In(errDomain).Wrapf(err, "publish hindsight event")
	}
	return nil
}
