package chaos

import (
	spec04 "github.com/azylman/aerial/evals/spec04/chaos"
)

const (
	queueEventsStream        = "QUEUE_EVENTS"
	queueEventsSubjectPrefix = "queue"
)

// ConsumerStats aggregates pending and redelivered message counts across all
// JetStream consumers attached to QUEUE_EVENTS.
type ConsumerStats = spec04.ConsumerStats

// EventPublisher publishes raw event payloads to the QUEUE_EVENTS JetStream stream
// and inspects consumer delivery health.
type EventPublisher = spec04.EventPublisher

// NewNATSEventPublisher constructs an EventPublisher targeting streamName/subjectPrefix on natsURL.
func NewNATSEventPublisher(natsURL, streamName, subjectPrefix string) EventPublisher {
	if streamName == "" {
		streamName = queueEventsStream
	}
	if subjectPrefix == "" {
		subjectPrefix = queueEventsSubjectPrefix
	}
	return spec04.NewNATSEventPublisher(natsURL, streamName, subjectPrefix)
}
