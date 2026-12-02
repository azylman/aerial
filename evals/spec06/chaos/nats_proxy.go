package chaos

import (
	spec04 "github.com/azylman/aerial/evals/spec04/chaos"
	spec05 "github.com/azylman/aerial/evals/spec05/chaos"
)

const (
	ledgerEventsStream        = "LEDGER_EVENTS"
	ledgerEventsSubjectPrefix = "ledger"
)

// ConsumerStats aggregates pending and redelivered message counts across all
// JetStream consumers attached to LEDGER_EVENTS.
type ConsumerStats = spec04.ConsumerStats

// EventPublisher publishes raw event payloads to the LEDGER_EVENTS JetStream stream
// and inspects consumer delivery health.
type EventPublisher = spec04.EventPublisher

// NewNATSEventPublisher constructs an EventPublisher targeting streamName/subjectPrefix on natsURL.
func NewNATSEventPublisher(natsURL, streamName, subjectPrefix string) EventPublisher {
	if streamName == "" {
		streamName = ledgerEventsStream
	}
	if subjectPrefix == "" {
		subjectPrefix = ledgerEventsSubjectPrefix
	}
	return spec04.NewNATSEventPublisher(natsURL, streamName, subjectPrefix)
}

// NATSProxy is a lightweight loopback TCP proxy wrapping an upstream NATS server URL.
// It allows scenarios to sever and restore NATS connectivity on the same loopback port.
type NATSProxy = spec05.NATSProxy

// NewNATSProxy starts a loopback TCP proxy forwarding to upstreamURL.
func NewNATSProxy(upstreamURL string) (*NATSProxy, error) {
	return spec05.NewNATSProxy(upstreamURL)
}
