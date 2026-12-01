package chaos

import (
	"context"
	"fmt"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	releaseEventsStream        = "RELEASE_EVENTS"
	releaseEventsSubjectPrefix = "releases"
)

// ConsumerStats aggregates pending and redelivered message counts across all
// JetStream consumers attached to RELEASE_EVENTS.
type ConsumerStats struct {
	ConsumerCount  int
	NumAckPending  int
	NumRedelivered int
}

// EventPublisher publishes raw event payloads to the RELEASE_EVENTS JetStream stream
// and inspects consumer delivery health.
type EventPublisher interface {
	EnsureStream(ctx context.Context) error
	Publish(ctx context.Context, subject string, payload []byte) error
	InspectStreamConsumers(ctx context.Context) (ConsumerStats, error)
}

type jsClient interface {
	CreateOrUpdateStream(ctx context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error)
	Publish(ctx context.Context, subject string, payload []byte, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
	Stream(ctx context.Context, stream string) (jetstream.Stream, error)
}

type natsEventPublisher struct {
	natsURL       string
	streamName    string
	subjectPrefix string
	dialJS        func(string) (jsClient, func(), error)
}

// NewNATSEventPublisher constructs an EventPublisher targeting streamName/subjectPrefix on natsURL.
func NewNATSEventPublisher(natsURL, streamName, subjectPrefix string) EventPublisher {
	if streamName == "" {
		streamName = releaseEventsStream
	}
	if subjectPrefix == "" {
		subjectPrefix = releaseEventsSubjectPrefix
	}
	return &natsEventPublisher{
		natsURL:       natsURL,
		streamName:    streamName,
		subjectPrefix: subjectPrefix,
	}
}

func dialRealJS(natsURL string) (jsClient, func(), error) {
	nc, err := nats.Connect(natsURL)
	if err != nil {
		return nil, nil, fmt.Errorf("nats connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("jetstream init: %w", err)
	}
	return js, nc.Close, nil
}

func (p *natsEventPublisher) withJS(fn func(jsClient) error) error {
	dial := p.dialJS
	if dial == nil {
		dial = dialRealJS
	}
	js, closeConn, err := dial(p.natsURL)
	if err != nil {
		return err
	}
	defer closeConn()
	return fn(js)
}

func (p *natsEventPublisher) resolvedStreamName() string {
	if p.streamName != "" {
		return p.streamName
	}
	return releaseEventsStream
}

func (p *natsEventPublisher) EnsureStream(ctx context.Context) error {
	stream := p.resolvedStreamName()
	prefix := p.subjectPrefix
	if prefix == "" {
		prefix = releaseEventsSubjectPrefix
	}
	return p.withJS(func(js jsClient) error {
		_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name:     stream,
			Subjects: []string{prefix + ".>"},
		})
		return err
	})
}

func (p *natsEventPublisher) Publish(ctx context.Context, subject string, payload []byte) error {
	return p.withJS(func(js jsClient) error {
		_, err := js.Publish(ctx, subject, payload)
		return err
	})
}

func (p *natsEventPublisher) InspectStreamConsumers(ctx context.Context) (ConsumerStats, error) {
	var stats ConsumerStats
	streamName := p.resolvedStreamName()
	err := p.withJS(func(js jsClient) error {
		stream, lookupErr := js.Stream(ctx, streamName)
		if lookupErr != nil {
			return fmt.Errorf("lookup stream %s: %w", streamName, lookupErr)
		}
		lister := stream.ListConsumers(ctx)
		for info := range lister.Info() {
			if info == nil {
				continue
			}
			stats.ConsumerCount++
			stats.NumAckPending += info.NumAckPending
			stats.NumRedelivered += info.NumRedelivered
		}
		if listErr := lister.Err(); listErr != nil {
			return fmt.Errorf("list consumers on %s: %w", streamName, listErr)
		}
		return nil
	})
	return stats, err
}
