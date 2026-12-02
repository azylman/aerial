package chaos

import (
	spec04 "github.com/azylman/aerial/evals/spec04/chaos"
)

const (
	orderEventsStream        = "ORDER_EVENTS"
	orderEventsSubjectPrefix = "orders"
)

// ConsumerStats aggregates pending and redelivered message counts across all
// JetStream consumers attached to ORDER_EVENTS.
type ConsumerStats = spec04.ConsumerStats

// EventPublisher publishes raw event payloads to the ORDER_EVENTS JetStream stream
// and inspects consumer delivery health.
type EventPublisher = spec04.EventPublisher

// NewNATSEventPublisher constructs an EventPublisher targeting streamName/subjectPrefix on natsURL.
func NewNATSEventPublisher(natsURL, streamName, subjectPrefix string) EventPublisher {
	if streamName == "" {
		streamName = orderEventsStream
	}
	if subjectPrefix == "" {
		subjectPrefix = orderEventsSubjectPrefix
	}
	return spec04.NewNATSEventPublisher(natsURL, streamName, subjectPrefix)
}
