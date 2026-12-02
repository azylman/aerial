package events

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

const (
	StreamName     = "ORDER_EVENTS"
	SubjectPattern = "orders.>"

	EventTypeCreated   = "order.created"
	EventTypeFulfilled = "order.fulfilled"
	EventTypeCancelled = "order.cancelled"
)

// OrderEvent is the JSON envelope published to ORDER_EVENTS.
type OrderEvent struct {
	EventID    string    `json:"event_id"`
	OrderID    string    `json:"order_id"`
	TenantID   string    `json:"tenant_id"`
	EventType  string    `json:"event_type"`
	OccurredAt time.Time `json:"occurred_at"`
}

// Subject builds the JetStream subject for a tenant and event type.
func Subject(tenantID, eventType string) string {
	return fmt.Sprintf("orders.%s.%s", tenantID, eventType)
}

// EnsureStream creates or updates the ORDER_EVENTS JetStream stream.
func EnsureStream(ctx context.Context, js jetstream.JetStream) error {
	_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     StreamName,
		Subjects: []string{SubjectPattern},
		Storage:  jetstream.FileStorage,
	})
	return err
}
