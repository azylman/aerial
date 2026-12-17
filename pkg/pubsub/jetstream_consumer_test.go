package pubsub

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockJetStream struct {
	nats.JetStreamContext

	mu              sync.Mutex
	publishErr      error
	streamInfoErr   error
	addStreamErr    error
	updateStreamErr error
	consumerInfoErr error
	existingStreams map[string]*nats.StreamInfo
	// consumers holds server-side consumer state keyed by stream/name.
	consumers     map[string]*nats.ConsumerInfo
	publishedMsgs []*nats.Msg
	onPublish     func(msg *nats.Msg)
}

func consumerKey(stream, name string) string { return stream + "/" + name }

func (m *mockJetStream) PublishMsg(msg *nats.Msg, opts ...nats.PubOpt) (*nats.PubAck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.publishErr != nil {
		return nil, m.publishErr
	}
	m.publishedMsgs = append(m.publishedMsgs, msg)
	if m.onPublish != nil {
		m.onPublish(msg)
	}
	return &nats.PubAck{Stream: "TEST", Sequence: uint64(len(m.publishedMsgs))}, nil
}

func (m *mockJetStream) StreamInfo(stream string, opts ...nats.JSOpt) (*nats.StreamInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.streamInfoErr != nil {
		return nil, m.streamInfoErr
	}
	if info, ok := m.existingStreams[stream]; ok {
		return info, nil
	}
	return nil, nats.ErrStreamNotFound
}

func (m *mockJetStream) AddStream(cfg *nats.StreamConfig, opts ...nats.JSOpt) (*nats.StreamInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.addStreamErr != nil {
		return nil, m.addStreamErr
	}
	if m.existingStreams == nil {
		m.existingStreams = make(map[string]*nats.StreamInfo)
	}
	info := &nats.StreamInfo{Config: *cfg}
	m.existingStreams[cfg.Name] = info
	return info, nil
}

func (m *mockJetStream) UpdateStream(cfg *nats.StreamConfig, opts ...nats.JSOpt) (*nats.StreamInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateStreamErr != nil {
		return nil, m.updateStreamErr
	}
	if m.existingStreams == nil {
		m.existingStreams = make(map[string]*nats.StreamInfo)
	}
	info := &nats.StreamInfo{Config: *cfg}
	m.existingStreams[cfg.Name] = info
	return info, nil
}

func (m *mockJetStream) ConsumerInfo(stream, consumer string, opts ...nats.JSOpt) (*nats.ConsumerInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.consumerInfoErr != nil {
		return nil, m.consumerInfoErr
	}
	if info, ok := m.consumers[consumerKey(stream, consumer)]; ok {
		return info, nil
	}
	return nil, nats.ErrConsumerNotFound
}

// brokerDeadline bounds every wait on broker state in these tests. Recovery
// waits include up to two backoff steps (1s + 2s).
const brokerDeadline = 30 * time.Second

// startJetStreamServer starts an in-process JetStream server with its store in
// t.TempDir() and returns a connection to it; both close on cleanup.
func startJetStreamServer(t *testing.T) *nats.Conn {
	t.Helper()
	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      server.RANDOM_PORT,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	require.NoError(t, err, "new nats server")
	srv.Start()
	t.Cleanup(srv.Shutdown)
	require.True(t, srv.ReadyForConnections(brokerDeadline), "nats server not ready")
	nc, err := nats.Connect(srv.ClientURL())
	require.NoError(t, err, "connect")
	t.Cleanup(nc.Close)
	return nc
}

// newServerBus returns a bus on a fresh embedded server with the core streams.
func newServerBus(t *testing.T) *JetStreamBus {
	t.Helper()
	bus, err := NewJetStreamBusFromConn(startJetStreamServer(t))
	require.NoError(t, err, "NewJetStreamBusFromConn")
	// Detect a consumer that vanished under a busy handler within 1s.
	bus.pullHeartbeat = 500 * time.Millisecond
	require.NoError(t, bus.EnsureCoreStreams(t.Context()), "EnsureCoreStreams")
	return bus
}

// awaitCond polls cond on a ticker until it holds or brokerDeadline passes.
func awaitCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(brokerDeadline)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for !cond() {
		select {
		case <-deadline.C:
			require.FailNow(t, "timed out", "timed out waiting for %s", what)
		case <-ticker.C:
		}
	}
}

// awaitConsumer polls ConsumerInfo until cond holds and returns that info.
func awaitConsumer(t *testing.T, bus *JetStreamBus, stream, durable string, cond func(*nats.ConsumerInfo) bool) *nats.ConsumerInfo {
	t.Helper()
	var last *nats.ConsumerInfo
	awaitCond(t, "consumer "+stream+"/"+durable, func() bool {
		info, err := bus.js.ConsumerInfo(stream, durable)
		if err != nil {
			return false
		}
		last = info
		return cond(info)
	})
	return last
}

// handledMsg is what a test handler saw for one delivery.
type handledMsg struct {
	data      string
	delivered uint64
}

// recordingHandler sends every delivery to the returned channel. A delivery
// whose data equals blockOn waits for release first.
func recordingHandler(blockOn string, release <-chan struct{}) (Handler, <-chan handledMsg) {
	ch := make(chan handledMsg, 32)
	return func(ctx context.Context, msg Message) error {
		if string(msg.Data()) == blockOn {
			<-release
		}
		ch <- handledMsg{string(msg.Data()), msg.NumDelivered()}
		return nil
	}, ch
}

// receive returns the next n deliveries or fails after brokerDeadline.
func receive(t *testing.T, ch <-chan handledMsg, n int) []handledMsg {
	t.Helper()
	deadline := time.NewTimer(brokerDeadline)
	defer deadline.Stop()
	got := make([]handledMsg, 0, n)
	for len(got) < n {
		select {
		case m := <-ch:
			got = append(got, m)
		case <-deadline.C:
			require.FailNow(t, "too few deliveries", "received %v, want %d deliveries", got, n)
		}
	}
	return got
}

// assertNoMore fails if another delivery is already waiting.
func assertNoMore(t *testing.T, ch <-chan handledMsg) {
	t.Helper()
	select {
	case m := <-ch:
		assert.Fail(t, "unexpected extra delivery", "%+v", m)
	default:
	}
}

func publishAll(t *testing.T, bus *JetStreamBus, subject string, data ...string) {
	t.Helper()
	for _, d := range data {
		require.NoError(t, bus.Publish(t.Context(), subject, subject+"/"+d, d), "publish %s", d)
	}
}

func subscribe(t *testing.T, bus *JetStreamBus, subject, durable string, handler Handler) {
	t.Helper()
	sub, err := bus.Subscribe(t.Context(), subject, durable, handler)
	require.NoError(t, err, "Subscribe")
	t.Cleanup(func() { _ = sub.Unsubscribe() })
}

func TestJetStreamBus_NoClientBuffering(t *testing.T) {
	t.Parallel()
	bus := newServerBus(t)
	release := make(chan struct{})
	handler, handled := recordingHandler("m1", release)
	sub, err := bus.ConsumeQueue(t.Context(), "aerial.jobs.buffer", "buffer-workers", handler)
	require.NoError(t, err, "ConsumeQueue")
	t.Cleanup(func() { _ = sub.Unsubscribe() })
	publishAll(t, bus, "aerial.jobs.buffer", "m1", "m2", "m3")

	info := awaitConsumer(t, bus, StreamAerialJobs, "buffer-workers", func(ci *nats.ConsumerInfo) bool {
		return ci.NumAckPending >= 1 && ci.NumPending >= 2
	})
	assert.Equal(t, []int{1, 2, 0}, []int{info.NumAckPending, int(info.NumPending), info.NumWaiting}, "while busy: ack pending, pending, waiting")
	close(release)
	got := receive(t, handled, 3)
	awaitConsumer(t, bus, StreamAerialJobs, "buffer-workers", func(ci *nats.ConsumerInfo) bool { return ci.NumAckPending == 0 && ci.NumPending == 0 })
	assertNoMore(t, handled)
	assert.ElementsMatch(t, []handledMsg{{"m1", 1}, {"m2", 1}, {"m3", 1}}, got, "handled")
}

// assertPullConsumer checks that durable on stream is a pull consumer filtering subject with
// explicit 30s acks delivering all.
func assertPullConsumer(t *testing.T, bus *JetStreamBus, stream, durable, subject string) {
	t.Helper()
	info, err := bus.js.ConsumerInfo(stream, durable)
	require.NoError(t, err, "ConsumerInfo")
	cfg := info.Config
	assert.Equal(t,
		[]any{"", "", subject, nats.AckExplicitPolicy, 30 * time.Second, nats.DeliverAllPolicy},
		[]any{cfg.DeliverSubject, cfg.DeliverGroup, cfg.FilterSubject, cfg.AckPolicy, cfg.AckWait, cfg.DeliverPolicy},
		"consumer config (deliver subject, deliver group, filter, ack policy, ack wait, deliver policy), want pull filtering %q with explicit 30s acks delivering all", subject)
}

func TestJetStreamBus_SubscribeBindsDurable(t *testing.T) {
	t.Parallel()

	serverBus := newServerBus(t)
	bareBus := newJetStreamBusWithContext(nil, &mockJetStream{})
	tests := []struct {
		name       string
		bus        *JetStreamBus
		subject    string
		durable    string
		wantErr    string
		wantStream string
	}{
		{"durable subscribe creates pull consumer", serverBus, "aerial.events.haro", "haro-events", "", "AERIAL_EVENTS"},
		{"empty durable rejected", serverBus, "aerial.events.>", "", "pubsub: durable name required", ""},
		{"unresolvable stream fails", serverBus, "unknown.subject", "dur", "resolve stream for unknown.subject", ""},
		{"bus without a connection fails", bareBus, "aerial.events.haro", "dur", "jetstream handle is nil", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sub, err := tc.bus.Subscribe(t.Context(), tc.subject, tc.durable, func(context.Context, Message) error { return nil })
			if sub != nil {
				t.Cleanup(func() { _ = sub.Unsubscribe() })
			}
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			if tc.wantErr == "" {
				assertPullConsumer(t, tc.bus, tc.wantStream, tc.durable, tc.subject)
			}
		})
	}
}

func TestJetStreamBus_ConsumeQueueBindsDurable(t *testing.T) {
	t.Parallel()

	bus := newServerBus(t)
	tests := []struct {
		name       string
		subject    string
		queue      string
		wantErr    string
		wantStream string
	}{
		{"consume queue creates pull consumer", "aerial.jobs.vanadis.chunk", "vanadis-chunk", "", "AERIAL_JOBS"},
		{"empty queue rejected", "aerial.jobs.>", "", "queue name is required", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sub, err := bus.ConsumeQueue(t.Context(), tc.subject, tc.queue, func(context.Context, Message) error { return nil })
			if sub != nil {
				t.Cleanup(func() { _ = sub.Unsubscribe() })
			}
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			if tc.wantErr == "" {
				assertPullConsumer(t, bus, tc.wantStream, tc.queue, tc.subject)
			}
		})
	}
}

func TestJSSubscription_Unsubscribe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		sub        *jsSubscription
		wantClosed bool
	}{
		{name: "never-started subscription is a no-op", sub: &jsSubscription{}},
		{name: "repeated unsubscribe closes stop once", sub: &jsSubscription{stop: make(chan struct{})}, wantClosed: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for range 2 {
				require.NoError(t, tc.sub.Unsubscribe(), "Unsubscribe")
			}
			closed := false
			if tc.sub.stop != nil {
				select {
				case <-tc.sub.stop:
					closed = true
				default:
				}
			}
			assert.Equal(t, tc.wantClosed, closed, "stop closed")
		})
	}
}

// faultyJetStream hands out faultyStreams so tests can stage what other pods
// do between the bus's own consumer API calls on a real server.
type faultyJetStream struct {
	jetstream.JetStream

	racer     *jetstream.ConsumerConfig
	deleteErr error
	updateErr error
	subject   string
	foreign   chan<- struct{}
}

func (f faultyJetStream) Stream(ctx context.Context, name string) (jetstream.Stream, error) {
	s, err := f.JetStream.Stream(ctx, name)
	if err != nil {
		return nil, err
	}
	return &faultyStream{Stream: s, racer: f.racer, deleteErr: f.deleteErr, updateErr: f.updateErr, subject: f.subject, foreign: f.foreign}, nil
}

// faultyStream creates racer just before the first CreateConsumer, as a pod
// winning the creation race would, and fails DeleteConsumer with deleteErr.
// With foreign set, every Consumer lookup that finds a push consumer or a
// consumer filtering anything but subject sends on foreign without blocking,
// so tests can wait for recovery to have probed a foreign consumer.
type faultyStream struct {
	jetstream.Stream

	racer     *jetstream.ConsumerConfig
	deleteErr error
	updateErr error
	subject   string
	foreign   chan<- struct{}
}

func (f *faultyStream) Consumer(ctx context.Context, name string) (jetstream.Consumer, error) {
	cons, err := f.Stream.Consumer(ctx, name)
	if f.foreign != nil && (errors.Is(err, jetstream.ErrNotPullConsumer) || (err == nil && cons.CachedInfo().Config.FilterSubject != f.subject)) {
		select {
		case f.foreign <- struct{}{}:
		default:
		}
	}
	return cons, err
}

func (f *faultyStream) CreateConsumer(ctx context.Context, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	if f.racer != nil {
		racer := *f.racer
		f.racer = nil
		if _, err := f.Stream.CreateConsumer(ctx, racer); err != nil {
			return nil, err
		}
	}
	return f.Stream.CreateConsumer(ctx, cfg)
}

func (f *faultyStream) DeleteConsumer(ctx context.Context, name string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.Stream.DeleteConsumer(ctx, name)
}

func (f *faultyStream) UpdateConsumer(ctx context.Context, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	return f.Stream.UpdateConsumer(ctx, cfg)
}

func TestJetStreamBus_EnsureDurableConsumer(t *testing.T) {
	t.Parallel()

	const subj = "aerial.events.haro"
	tests := []struct {
		name       string
		subject    string
		durable    string
		existing   *nats.ConsumerConfig
		racer      *jetstream.ConsumerConfig
		deleteErr  error
		wantErr    string
		wantFilter string
		wantPolicy nats.DeliverPolicy
		wantStart  uint64
	}{
		{name: "missing consumer created delivering all", subject: subj, durable: "haro-events", wantFilter: subj, wantPolicy: nats.DeliverAllPolicy},
		{
			name: "compatible pull consumer bound unchanged", subject: subj, durable: "haro-events",
			existing:   &nats.ConsumerConfig{Durable: "haro-events", FilterSubject: subj, AckPolicy: nats.AckExplicitPolicy, DeliverPolicy: nats.DeliverByStartSequencePolicy, OptStartSeq: 3},
			wantFilter: subj, wantPolicy: nats.DeliverByStartSequencePolicy, wantStart: 3,
		},
		{
			name: "push consumer fails the consumer read and is left alone", subject: subj, durable: "haro-events",
			existing:   &nats.ConsumerConfig{Durable: "haro-events", FilterSubject: subj, AckPolicy: nats.AckExplicitPolicy, DeliverSubject: "_INBOX.legacy", DeliverPolicy: nats.DeliverByStartSequencePolicy, OptStartSeq: 2},
			wantErr:    "consumer info AERIAL_EVENTS/haro-events",
			wantFilter: subj, wantPolicy: nats.DeliverByStartSequencePolicy, wantStart: 2,
		},
		{
			name: "pull consumer with another filter recreated after ack floor", subject: subj, durable: "haro-events",
			existing:   &nats.ConsumerConfig{Durable: "haro-events", FilterSubject: "aerial.events.other", AckPolicy: nats.AckExplicitPolicy, DeliverPolicy: nats.DeliverByStartSequencePolicy, OptStartSeq: 5},
			wantFilter: subj, wantPolicy: nats.DeliverByStartSequencePolicy, wantStart: 5,
		},
		{
			name: "create race with compatible winner binds the winner", subject: subj, durable: "haro-events",
			racer:      &jetstream.ConsumerConfig{Durable: "haro-events", FilterSubject: subj, AckPolicy: jetstream.AckExplicitPolicy, DeliverPolicy: jetstream.DeliverByStartSequencePolicy, OptStartSeq: 2},
			wantFilter: subj, wantPolicy: nats.DeliverByStartSequencePolicy, wantStart: 2,
		},
		{
			name: "create race with incompatible winner fails and leaves it", subject: subj, durable: "haro-events",
			racer:      &jetstream.ConsumerConfig{Durable: "haro-events", FilterSubject: "aerial.events.other", AckPolicy: jetstream.AckExplicitPolicy},
			wantErr:    "concurrently created with an incompatible config",
			wantFilter: "aerial.events.other", wantPolicy: nats.DeliverAllPolicy,
		},
		{
			name: "failed delete of an incompatible consumer leaves it", subject: subj, durable: "haro-events",
			existing:   &nats.ConsumerConfig{Durable: "haro-events", FilterSubject: "aerial.events.other", AckPolicy: nats.AckExplicitPolicy},
			deleteErr:  errors.New("delete refused"),
			wantErr:    "delete incompatible consumer AERIAL_EVENTS/haro-events: delete refused",
			wantFilter: "aerial.events.other", wantPolicy: nats.DeliverAllPolicy,
		},
		{name: "stream lookup failure", subject: "unknown.subject", durable: "haro-events", wantErr: "resolve stream for unknown.subject"},
		{name: "invalid durable name fails the consumer read", subject: subj, durable: "bad.name", wantErr: "consumer info AERIAL_EVENTS/bad.name"},
		{
			name: "work queue overlap fails creation", subject: "aerial.jobs.overlap", durable: "overlap-workers",
			existing: &nats.ConsumerConfig{Durable: "other-workers", FilterSubject: "aerial.jobs.>", AckPolicy: nats.AckExplicitPolicy},
			wantErr:  "add consumer AERIAL_JOBS/overlap-workers",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := newServerBus(t)
			publishAll(t, bus, subj, "a", "b", "c", "d", "e")
			seedConsumer(t, bus, tc.existing)
			bus.jet = faultyJetStream{JetStream: bus.jet, racer: tc.racer, deleteErr: tc.deleteErr}

			stream, cons, err := bus.ensureDurableConsumer(t.Context(), tc.subject, tc.durable, SubscribeOptions{})
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, stream, "stream on error")
				assert.Nil(t, cons, "consumer on error")
			} else {
				require.NoError(t, err)
				assert.Equal(t, StreamAerialEvents, cons.CachedInfo().Stream, "consumer stream")
			}
			if tc.wantFilter == "" {
				return
			}
			wantDeliver := ""
			if tc.existing != nil && tc.wantErr != "" {
				wantDeliver = tc.existing.DeliverSubject
			}
			assertConsumerConfig(t, bus, tc.durable, nats.ConsumerConfig{
				DeliverSubject: wantDeliver, FilterSubject: tc.wantFilter, DeliverPolicy: tc.wantPolicy, OptStartSeq: tc.wantStart,
			})
		})
	}
}

// seedConsumer creates cfg on the stream its filter belongs to; nil is a no-op.
func seedConsumer(t *testing.T, bus *JetStreamBus, cfg *nats.ConsumerConfig) {
	t.Helper()
	if cfg == nil {
		return
	}
	stream, err := bus.js.StreamNameBySubject(cfg.FilterSubject)
	require.NoError(t, err, "seed stream")
	_, err = bus.js.AddConsumer(stream, cfg)
	require.NoError(t, err, "seed consumer")
}

// assertConsumerConfig checks the deliver subject, filter, deliver policy and
// start sequence of durable on AERIAL_EVENTS against want.
func assertConsumerConfig(t *testing.T, bus *JetStreamBus, durable string, want nats.ConsumerConfig) {
	t.Helper()
	info, err := bus.js.ConsumerInfo(StreamAerialEvents, durable)
	require.NoError(t, err, "ConsumerInfo")
	got := info.Config
	assert.Equal(t,
		[]any{want.DeliverSubject, want.FilterSubject, want.DeliverPolicy, want.OptStartSeq},
		[]any{got.DeliverSubject, got.FilterSubject, got.DeliverPolicy, got.OptStartSeq},
		"consumer (deliver subject, filter, policy, start)")
}

func TestJetStreamBus_RecoverConsumerDeletedWhilePullWaits(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.recover.wait", "recover-wait"
	bus := newServerBus(t)
	handler, handled := recordingHandler("", nil)
	subscribe(t, bus, subj, durable, handler)
	publishAll(t, bus, subj, "m1")
	require.Equal(t, handledMsg{"m1", 1}, receive(t, handled, 1)[0], "first delivery")
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.AckFloor.Stream == 1 && ci.NumWaiting == 1 })

	require.NoError(t, bus.js.DeleteConsumer(StreamAerialEvents, durable), "delete consumer")
	publishAll(t, bus, subj, "m2")
	assert.Equal(t, handledMsg{"m2", 1}, receive(t, handled, 1)[0], "after recovery, want m2 delivered once")
	info := awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.AckFloor.Stream == 2 })
	assertNoMore(t, handled)
	assert.Empty(t, info.Config.DeliverSubject, "recreated consumer deliver subject, want pull")
	assert.Equal(t, uint64(2), info.Config.OptStartSeq, "recreated consumer start")
	publishAll(t, bus, subj, "m3")
	assert.Equal(t, handledMsg{"m3", 1}, receive(t, handled, 1)[0], "after resume")
}

func TestJetStreamBus_RecoverConsumerDeletedWhileHandlerBusy(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.recover.busy", "recover-busy"
	bus := newServerBus(t)
	release := make(chan struct{})
	handler, handled := recordingHandler("m1", release)
	subscribe(t, bus, subj, durable, handler)
	publishAll(t, bus, subj, "m1")
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.NumAckPending == 1 })

	require.NoError(t, bus.js.DeleteConsumer(StreamAerialEvents, durable), "delete consumer")
	publishAll(t, bus, subj, "m2")
	close(release)
	got := receive(t, handled, 2)
	assert.ElementsMatch(t, []handledMsg{{"m1", 1}, {"m2", 1}}, got, "handled")
	info := awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.AckFloor.Stream == 2 })
	assertNoMore(t, handled)
	assert.Empty(t, info.Config.DeliverSubject, "recreated consumer deliver subject, want pull")
	assert.Equal(t, uint64(2), info.Config.OptStartSeq, "recreated consumer start")
}

// replaceConsumer deletes the durable cfg names on AERIAL_EVENTS and adds cfg
// in its place, the way a reverted pod would. Subscription recovery may
// recreate the pull consumer between the delete and the add on a loaded
// machine, so the swap is retried a few times.
func replaceConsumer(t *testing.T, bus *JetStreamBus, cfg *nats.ConsumerConfig) *nats.ConsumerInfo {
	t.Helper()
	var lastErr error
	for range 5 {
		if err := bus.js.DeleteConsumer(StreamAerialEvents, cfg.Durable); err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
			require.NoError(t, err, "delete consumer")
		}
		info, err := bus.js.AddConsumer(StreamAerialEvents, cfg)
		if err == nil {
			return info
		}
		lastErr = err
	}
	require.NoError(t, lastErr, "add foreign consumer")
	return nil
}

// watchForeignProbes makes bus report, on the returned channel, every
// consumer lookup that finds a foreign consumer for subject. Call it before
// subscribing so the subscription's stream handle carries the hook.
func watchForeignProbes(bus *JetStreamBus, subject string) <-chan struct{} {
	ch := make(chan struct{}, 64)
	bus.jet = faultyJetStream{JetStream: bus.jet, subject: subject, foreign: ch}
	return ch
}

// awaitProbes blocks until n foreign-consumer probes arrived on ch. Waiting
// for two guarantees recovery fully handled the first one.
func awaitProbes(t *testing.T, ch <-chan struct{}, n int) {
	t.Helper()
	deadline := time.NewTimer(brokerDeadline)
	defer deadline.Stop()
	for i := range n {
		select {
		case <-ch:
		case <-deadline.C:
			require.FailNow(t, "too few recovery probes", "saw %d foreign-consumer probes, want %d", i, n)
		}
	}
}

func TestJetStreamBus_RecoverLeavesForeignConsumerAlone(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.recover.foreign", "recover-foreign"
	tests := []struct {
		name    string
		foreign nats.ConsumerConfig
	}{
		{
			name: "push consumer",
			foreign: nats.ConsumerConfig{
				Durable: durable, FilterSubject: subj, AckPolicy: nats.AckExplicitPolicy,
				DeliverSubject: "_DELIVER.AERIAL_EVENTS.recover-foreign", DeliverGroup: durable,
			},
		},
		{
			name:    "pull consumer with another filter",
			foreign: nats.ConsumerConfig{Durable: durable, FilterSubject: "aerial.events.recover.other", AckPolicy: nats.AckExplicitPolicy},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := newServerBus(t)
			probes := watchForeignProbes(bus, subj)
			handler, handled := recordingHandler("", nil)
			subscribe(t, bus, subj, durable, handler)
			publishAll(t, bus, subj, "m1")
			receive(t, handled, 1)
			awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.AckFloor.Stream == 1 && ci.NumWaiting == 1 })

			cfg := tc.foreign
			added := replaceConsumer(t, bus, &cfg)
			awaitProbes(t, probes, 2)
			info, err := bus.js.ConsumerInfo(StreamAerialEvents, durable)
			require.NoError(t, err, "foreign consumer after recovery probes")
			assert.Equal(t,
				[]any{tc.foreign.DeliverSubject, tc.foreign.FilterSubject, true},
				[]any{info.Config.DeliverSubject, info.Config.FilterSubject, info.Created.Equal(added.Created)},
				"foreign consumer after recovery probes (deliver subject, filter, same consumer)")

			// Once the foreign consumer goes away the subscription converges back.
			require.NoError(t, bus.js.DeleteConsumer(StreamAerialEvents, durable), "delete foreign consumer")
			publishAll(t, bus, subj, "m2")
			assert.Equal(t, handledMsg{"m2", 1}, receive(t, handled, 1)[0], "after convergence")
			assertNoMore(t, handled)
		})
	}
}

func TestJetStreamBus_SettlementAgainstServer(t *testing.T) {
	t.Parallel()
	const subj = "aerial.jobs.settle"
	bus := newServerBus(t)
	type delivery struct {
		data      string
		delivered uint64
	}
	handled := make(chan delivery, 32)
	handler := func(ctx context.Context, msg Message) error {
		data := string(msg.Data())
		handled <- delivery{data, msg.NumDelivered()}
		switch {
		case data == "ack":
			return msg.Ack()
		case data == "nak" && msg.NumDelivered() == 1:
			return msg.NakWithDelay(10 * time.Millisecond)
		case data == "term":
			return msg.Term()
		case data == "progress":
			if err := msg.InProgress(); err != nil {
				return err
			}
			return msg.Ack()
		}
		return nil
	}
	sub, err := bus.ConsumeQueue(t.Context(), subj, "settle-workers", handler)
	require.NoError(t, err, "ConsumeQueue")
	t.Cleanup(func() { _ = sub.Unsubscribe() })
	publishAll(t, bus, subj, "ack", "nak", "term", "progress")

	deadline := time.NewTimer(brokerDeadline)
	defer deadline.Stop()
	got := map[delivery]int{}
	for range 5 {
		select {
		case d := <-handled:
			got[d]++
		case <-deadline.C:
			require.FailNow(t, "too few deliveries", "handled %v, want 5 deliveries", got)
		}
	}
	awaitConsumer(t, bus, StreamAerialJobs, "settle-workers", func(ci *nats.ConsumerInfo) bool { return ci.NumAckPending == 0 && ci.NumPending == 0 })
	awaitCond(t, "work queue to drain", func() bool {
		si, err := bus.js.StreamInfo(StreamAerialJobs)
		return err == nil && si.State.Msgs == 0
	})
	select {
	case d := <-handled:
		assert.Fail(t, "unexpected extra delivery", "%+v", d)
	default:
	}
	want := map[delivery]int{
		{"ack", 1}: 1, {"nak", 1}: 1, {"nak", 2}: 1, {"term", 1}: 1, {"progress", 1}: 1,
	}
	assert.Equal(t, want, got, "deliveries")
}

func TestResumeCursor(t *testing.T) {
	t.Parallel()

	type settlement struct {
		seq   uint64
		naked bool
	}
	tests := []struct {
		name      string
		initial   uint64
		settles   []settlement
		wantStart uint64
	}{
		{"nothing settled resumes at ack floor + 1", 7, nil, 7},
		{"acks advance past the highest sequence", 1, []settlement{{1, false}, {2, false}, {3, false}}, 4},
		{"out of order acks keep the highest", 1, []settlement{{3, false}, {2, false}}, 4},
		{"a nak pins the start at its sequence", 1, []settlement{{1, false}, {2, true}, {3, false}}, 2},
		{"a naked message settled later releases the pin", 1, []settlement{{2, true}, {3, false}, {2, false}}, 4},
		{"the lowest of several naks wins", 1, []settlement{{5, true}, {3, true}, {6, false}}, 3},
		{"settlements below the initial cursor do not rewind it", 10, []settlement{{4, false}}, 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newResumeCursor(tc.initial)
			for _, st := range tc.settles {
				c.settle(st.seq, st.naked)
			}
			assert.Equal(t, tc.wantStart, c.start(), "start()")
		})
	}
}

func TestIsConsumerExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"consumer exists", jetstream.ErrConsumerExists, true},
		{"name already in use", jetstream.ErrConsumerNameAlreadyInUse, true},
		{"already exists api code", &jetstream.APIError{ErrorCode: jetstream.JSErrCodeConsumerAlreadyExists}, true},
		{"name exists api code", &jetstream.APIError{ErrorCode: jetstream.JSErrCodeConsumerNameExists}, true},
		{"not found", jetstream.ErrConsumerNotFound, false},
		{"other error", errors.New("boom"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isConsumerExists(tc.err), "isConsumerExists(%v)", tc.err)
		})
	}
}

func TestJetStreamBus_UnsubscribeStopsBlockedRecovery(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.recover.stop", "recover-stop"
	bus := newServerBus(t)
	probes := watchForeignProbes(bus, subj)
	sub, subErr := bus.Subscribe(t.Context(), subj, durable, func(context.Context, Message) error { return nil })
	require.NoError(t, subErr, "Subscribe")
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool { return ci.NumWaiting == 1 })
	replaceConsumer(t, bus, &nats.ConsumerConfig{
		Durable: durable, FilterSubject: subj, AckPolicy: nats.AckExplicitPolicy, DeliverSubject: "_DELIVER.AERIAL_EVENTS.recover-stop",
	})
	awaitProbes(t, probes, 2)

	require.NoError(t, sub.Unsubscribe(), "Unsubscribe")
	require.NoError(t, sub.Unsubscribe(), "second Unsubscribe")
	js, ok := sub.(*jsSubscription)
	require.True(t, ok, "subscription type %T, want *jsSubscription", sub)
	done := js.done
	awaitCond(t, "the recovery loop to exit", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	info, err := bus.js.ConsumerInfo(StreamAerialEvents, durable)
	if assert.NoError(t, err, "push consumer after Unsubscribe") {
		assert.NotEmpty(t, info.Config.DeliverSubject, "push consumer after Unsubscribe, want it untouched")
	}
}

// WorkQueue streams reject any deliver policy but "all"; they hold only
// unacked messages, so both a filter change and recovery recreate with DeliverAll.
func TestJetStreamBus_WorkQueueFilterChangeAndRecovery(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.jobs.wqmigrate", "wq-migrate"
	bus := newServerBus(t)
	publishAll(t, bus, subj, "m1", "m2", "m3")
	_, err := bus.js.AddConsumer(StreamAerialJobs, &nats.ConsumerConfig{
		Durable: durable, FilterSubject: "aerial.jobs.wqmigrate.old", AckPolicy: nats.AckExplicitPolicy,
	})
	require.NoError(t, err, "add consumer with old filter")

	handler, handled := recordingHandler("", nil)
	subscribe(t, bus, subj, durable, handler)
	assert.ElementsMatch(t, []handledMsg{{"m1", 1}, {"m2", 1}, {"m3", 1}}, receive(t, handled, 3), "after filter change handled")
	info := awaitConsumer(t, bus, StreamAerialJobs, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.AckFloor.Stream == 3 && ci.NumWaiting == 1
	})
	assert.Equal(t, subj, info.Config.FilterSubject, "recreated consumer filter")
	assert.Equal(t, nats.DeliverAllPolicy, info.Config.DeliverPolicy, "recreated consumer policy, want deliver all")

	require.NoError(t, bus.js.DeleteConsumer(StreamAerialJobs, durable), "delete consumer")
	publishAll(t, bus, subj, "m4")
	assert.Equal(t, handledMsg{"m4", 1}, receive(t, handled, 1)[0], "after recovery, want m4 delivered once")
	info = awaitConsumer(t, bus, StreamAerialJobs, durable, func(ci *nats.ConsumerInfo) bool { return ci.NumAckPending == 0 && ci.NumPending == 0 })
	assertNoMore(t, handled)
	assert.Equal(t, nats.DeliverAllPolicy, info.Config.DeliverPolicy, "recreated consumer policy, want deliver all")
}

func TestJSSubscription_UnsubscribeDrainsInFlightHandler(t *testing.T) {
	t.Parallel()

	bus := newServerBus(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})

	sub, err := bus.Subscribe(t.Context(), "aerial.events.drain.test", "drain-test-consumer", func(_ context.Context, msg Message) error {
		close(entered)
		<-release
		ackErr := msg.Ack()
		close(finished)
		return ackErr
	})
	require.NoError(t, err, "Subscribe")

	err = bus.Publish(t.Context(), "aerial.events.drain.test", "drain-1", map[string]string{"ok": "yes"})
	require.NoError(t, err, "Publish")
	<-entered

	unsubDone := make(chan error, 1)
	go func() {
		unsubDone <- sub.Unsubscribe()
	}()

	select {
	case err = <-unsubDone:
		require.FailNow(t, "Unsubscribe returned before in-flight handler finished", "err=%v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	<-finished
	require.NoError(t, <-unsubDone, "Unsubscribe")

	// Verify drainTimeout bounds Unsubscribe when done is never closed.
	stuck := &jsSubscription{
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
		drainTimeout: 20 * time.Millisecond,
	}
	require.NoError(t, stuck.Unsubscribe(), "stuck.Unsubscribe")
}

func TestJetStreamBus_SubscribeWithOptions_MaxAckPendingSerializesAcrossSubscribers(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.maxack.serial", "maxack-serial"
	bus := newServerBus(t)

	var optSub OptionSubscriber = bus
	var active atomic.Int32
	var maxActive atomic.Int32
	entered := make(chan string, 4)
	release := make(chan struct{})
	done := make(chan string, 4)

	handler := func(_ context.Context, msg Message) error {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		data := string(msg.Data())
		entered <- data
		if data == "m1" {
			<-release
		}
		active.Add(-1)
		done <- data
		return nil
	}

	sub1, err := optSub.SubscribeWithOptions(t.Context(), subj, durable, handler, SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions sub1")
	t.Cleanup(func() { _ = sub1.Unsubscribe() })

	sub2, err := optSub.SubscribeWithOptions(t.Context(), subj, durable, handler, SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions sub2")
	t.Cleanup(func() { _ = sub2.Unsubscribe() })

	publishAll(t, bus, subj, "m1", "m2")

	select {
	case first := <-entered:
		require.Equal(t, "m1", first)
	case <-time.After(brokerDeadline):
		require.FailNow(t, "timed out waiting for first message")
	}

	info := awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.NumAckPending == 1 && ci.NumPending == 1
	})
	assert.Equal(t, 1, info.Config.MaxAckPending, "MaxAckPending")

	// While m1 is unacked, the second subscriber must not pull m2.
	select {
	case second := <-entered:
		require.FailNow(t, "second subscriber pulled message while first was unacked", "got %q", second)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	got := make([]string, 0, 2)
	deadline := time.NewTimer(brokerDeadline)
	defer deadline.Stop()
	for len(got) < 2 {
		select {
		case d := <-done:
			got = append(got, d)
		case <-deadline.C:
			require.FailNow(t, "timed out waiting for deliveries", "got %v", got)
		}
	}
	assert.Equal(t, []string{"m1", "m2"}, got)
	assert.Equal(t, int32(1), maxActive.Load(), "max concurrent in-flight deliveries")
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.NumAckPending == 0 && ci.NumPending == 0
	})
}

func TestJetStreamBus_SubscribeWithOptions_UpdatesExistingConsumerInPlace(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.maxack.upgrade", "maxack-upgrade"
	bus := newServerBus(t)

	// Seed an existing pull consumer with default MaxAckPending and queued messages.
	before, err := bus.js.AddConsumer(StreamAerialEvents, &nats.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subj,
		AckPolicy:     nats.AckExplicitPolicy,
		AckWait:       durableAckWait,
		DeliverPolicy: nats.DeliverAllPolicy,
	})
	require.NoError(t, err, "AddConsumer")
	require.NotEqual(t, 1, before.Config.MaxAckPending, "seeded consumer should have default MaxAckPending")

	publishAll(t, bus, subj, "m1", "m2")

	handler, handled := recordingHandler("", nil)
	sub, err := bus.SubscribeWithOptions(t.Context(), subj, durable, handler, SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions")
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	got := receive(t, handled, 2)
	assert.Equal(t, []handledMsg{{"m1", 1}, {"m2", 1}}, got)

	after, err := bus.js.ConsumerInfo(StreamAerialEvents, durable)
	require.NoError(t, err, "ConsumerInfo")
	assert.Equal(t, 1, after.Config.MaxAckPending, "updated MaxAckPending")
	assert.True(t, after.Created.Equal(before.Created), "consumer should be updated in-place, not recreated")

	// Verify UpdateConsumer errors propagate cleanly when MaxAckPending differs.
	bus.jet = faultyJetStream{JetStream: bus.jet, updateErr: errors.New("update refused")}
	_, _, err = bus.ensureDurableConsumer(t.Context(), subj, durable, SubscribeOptions{MaxAckPending: 2})
	require.ErrorContains(t, err, "update consumer AERIAL_EVENTS/maxack-upgrade: update refused")
}

func TestJetStreamBus_SubscribeWithOptions_RecreatePreservesMaxAckPending(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.maxack.recreate", "maxack-recreate"
	bus := newServerBus(t)

	handler, handled := recordingHandler("", nil)
	sub, err := bus.SubscribeWithOptions(t.Context(), subj, durable, handler, SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions")
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	publishAll(t, bus, subj, "m1")
	require.Equal(t, handledMsg{"m1", 1}, receive(t, handled, 1)[0])
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.AckFloor.Stream == 1 && ci.NumWaiting == 1
	})

	require.NoError(t, bus.js.DeleteConsumer(StreamAerialEvents, durable), "delete consumer")
	publishAll(t, bus, subj, "m2")
	assert.Equal(t, handledMsg{"m2", 1}, receive(t, handled, 1)[0])

	info := awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.AckFloor.Stream == 2
	})
	assert.Equal(t, 1, info.Config.MaxAckPending, "recreated consumer MaxAckPending")
}

func TestJetStreamBus_SubscribeWithOptions_RecoverReappliesMaxAckPending(t *testing.T) {
	t.Parallel()
	const subj, durable = "aerial.events.maxack.recover", "maxack-recover"
	bus := newServerBus(t)

	handler, handled := recordingHandler("", nil)
	sub, err := bus.SubscribeWithOptions(t.Context(), subj, durable, handler, SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions")
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	publishAll(t, bus, subj, "m1")
	require.Equal(t, handledMsg{"m1", 1}, receive(t, handled, 1)[0])
	awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.AckFloor.Stream == 1 && ci.NumWaiting == 1
	})

	// Simulate an older pod recreating the compatible consumer without MaxAckPending: 1.
	replaceConsumer(t, bus, &nats.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subj,
		AckPolicy:     nats.AckExplicitPolicy,
		AckWait:       durableAckWait,
		DeliverPolicy: nats.DeliverByStartSequencePolicy,
		OptStartSeq:   2,
	})

	publishAll(t, bus, subj, "m2")
	assert.Equal(t, handledMsg{"m2", 1}, receive(t, handled, 1)[0])

	info := awaitConsumer(t, bus, StreamAerialEvents, durable, func(ci *nats.ConsumerInfo) bool {
		return ci.AckFloor.Stream == 2 && ci.Config.MaxAckPending == 1
	})
	assert.Equal(t, 1, info.Config.MaxAckPending, "recovered consumer MaxAckPending")
}
