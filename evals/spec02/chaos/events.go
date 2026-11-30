package chaos

import (
	"context"
	"fmt"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// EventPublisher publishes raw event payloads to the BUILD_EVENTS JetStream stream.
type EventPublisher interface {
	EnsureStream(ctx context.Context) error
	Publish(ctx context.Context, subject string, payload []byte) error
}

type jsClient interface {
	CreateOrUpdateStream(ctx context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error)
	Publish(ctx context.Context, subject string, payload []byte, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
}

type natsEventPublisher struct {
	natsURL       string
	streamName    string
	subjectPrefix string
	dialJS        func(string) (jsClient, func(), error)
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

func (p *natsEventPublisher) EnsureStream(ctx context.Context) error {
	stream := p.streamName
	if stream == "" {
		stream = buildEventsStream
	}
	prefix := p.subjectPrefix
	if prefix == "" {
		prefix = "builds"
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
