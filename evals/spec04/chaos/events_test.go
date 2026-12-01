package chaos

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/nats-io/nats.go/jetstream"
)

type fakeConsumerInfoLister struct {
	infos []*jetstream.ConsumerInfo
	err   error
}

func (f *fakeConsumerInfoLister) Info() <-chan *jetstream.ConsumerInfo {
	ch := make(chan *jetstream.ConsumerInfo, len(f.infos))
	for _, info := range f.infos {
		ch <- info
	}
	close(ch)
	return ch
}

func (f *fakeConsumerInfoLister) Err() error {
	return f.err
}

type fakeJSStream struct {
	jetstream.Stream

	lister jetstream.ConsumerInfoLister
}

func (f *fakeJSStream) ListConsumers(_ context.Context) jetstream.ConsumerInfoLister {
	return f.lister
}

type fakeJSClient struct {
	createdCfg    jetstream.StreamConfig
	createErr     error
	publishedSubj string
	publishedBody []byte
	publishErr    error
	stream        jetstream.Stream
	streamErr     error
	lookupStream  string
}

func (f *fakeJSClient) CreateOrUpdateStream(_ context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error) {
	f.createdCfg = cfg
	return nil, f.createErr
}

func (f *fakeJSClient) Publish(_ context.Context, subject string, payload []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	f.publishedSubj = subject
	f.publishedBody = append([]byte(nil), payload...)
	return &jetstream.PubAck{}, f.publishErr
}

func (f *fakeJSClient) Stream(_ context.Context, streamName string) (jetstream.Stream, error) {
	f.lookupStream = streamName
	return f.stream, f.streamErr
}

func TestNATSEventPublisher_EnsurePublishAndInspect(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := &fakeJSClient{
		stream: &fakeJSStream{
			lister: &fakeConsumerInfoLister{
				infos: []*jetstream.ConsumerInfo{
					{Name: "c1", NumAckPending: 2, NumRedelivered: 1},
					nil,
					{Name: "c2", NumAckPending: 3, NumRedelivered: 4},
				},
			},
		},
	}
	closedCount := 0
	pub := &natsEventPublisher{
		natsURL: "nats://127.0.0.1:4222",
		dialJS: func(string) (jsClient, func(), error) {
			return fake, func() { closedCount++ }, nil
		},
	}

	if err := pub.EnsureStream(ctx); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	if fake.createdCfg.Name != "RELEASE_EVENTS" {
		t.Fatalf("stream name = %q, want RELEASE_EVENTS", fake.createdCfg.Name)
	}
	if len(fake.createdCfg.Subjects) != 1 || fake.createdCfg.Subjects[0] != "releases.>" {
		t.Fatalf("subjects = %v, want [releases.>]", fake.createdCfg.Subjects)
	}

	payload := []byte(`{"event_id":"e1"}`)
	if err := pub.Publish(ctx, "releases.r1.step.merged", payload); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if fake.publishedSubj != "releases.r1.step.merged" || !bytes.Equal(fake.publishedBody, payload) {
		t.Fatalf("published = (%q, %q)", fake.publishedSubj, string(fake.publishedBody))
	}

	stats, err := pub.InspectStreamConsumers(ctx)
	if err != nil {
		t.Fatalf("InspectStreamConsumers: %v", err)
	}
	if fake.lookupStream != "RELEASE_EVENTS" {
		t.Fatalf("lookupStream = %q, want RELEASE_EVENTS", fake.lookupStream)
	}
	if stats.ConsumerCount != 2 || stats.NumAckPending != 5 || stats.NumRedelivered != 5 {
		t.Fatalf("stats = %+v, want {2 5 5}", stats)
	}
	if closedCount != 3 {
		t.Fatalf("closedCount = %d, want 3", closedCount)
	}
}

func TestNATSEventPublisher_ErrorsAndConstructor(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	p := NewNATSEventPublisher("nats://127.0.0.1:1")
	if p == nil {
		t.Fatal("NewNATSEventPublisher returned nil")
	}
	if err := p.EnsureStream(ctx); err == nil {
		t.Fatal("expected EnsureStream dial error against closed port")
	}

	dialErr := errors.New("dial boom")
	pubDialFail := &natsEventPublisher{
		dialJS: func(string) (jsClient, func(), error) {
			return nil, nil, dialErr
		},
	}
	if err := pubDialFail.EnsureStream(ctx); !errors.Is(err, dialErr) {
		t.Fatalf("EnsureStream err = %v, want dialErr", err)
	}
	if err := pubDialFail.Publish(ctx, "releases.r1.step.failed", nil); !errors.Is(err, dialErr) {
		t.Fatalf("Publish err = %v, want dialErr", err)
	}
	if _, err := pubDialFail.InspectStreamConsumers(ctx); !errors.Is(err, dialErr) {
		t.Fatalf("InspectStreamConsumers err = %v, want dialErr", err)
	}

	lookupErr := errors.New("stream not found")
	pubLookupFail := &natsEventPublisher{
		streamName: "CUSTOM_STREAM",
		dialJS: func(string) (jsClient, func(), error) {
			return &fakeJSClient{streamErr: lookupErr}, func() {}, nil
		},
	}
	if _, err := pubLookupFail.InspectStreamConsumers(ctx); !errors.Is(err, lookupErr) {
		t.Fatalf("InspectStreamConsumers lookup err = %v, want lookupErr", err)
	}

	listerErr := errors.New("lister boom")
	pubListerFail := &natsEventPublisher{
		dialJS: func(string) (jsClient, func(), error) {
			return &fakeJSClient{
				stream: &fakeJSStream{lister: &fakeConsumerInfoLister{err: listerErr}},
			}, func() {}, nil
		},
	}
	if _, err := pubListerFail.InspectStreamConsumers(ctx); !errors.Is(err, listerErr) {
		t.Fatalf("InspectStreamConsumers lister err = %v, want listerErr", err)
	}
}
