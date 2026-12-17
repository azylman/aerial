package pubsubtest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/pubsub"
)

const (
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testRemoteSpan  = "00f067aa0ba902b7"
	testTraceparent = "00-" + testTraceID + "-" + testRemoteSpan + "-01"
)

// testSpans records every span ended in this package's tests; tests keep their spans apart by
// publishing to subjects no other test uses.
var testSpans = &spanSink{changed: make(chan struct{})}

func TestMain(m *testing.M) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(testSpans)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	os.Exit(m.Run())
}

// spanSink is a span processor that lets tests block until spans for a subject have ended.
type spanSink struct {
	mu      sync.Mutex
	ended   []sdktrace.ReadOnlySpan
	changed chan struct{}
}

func (*spanSink) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (*spanSink) Shutdown(context.Context) error                  { return nil }
func (*spanSink) ForceFlush(context.Context) error                { return nil }

func (s *spanSink) OnEnd(span sdktrace.ReadOnlySpan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = append(s.ended, span)
	close(s.changed)
	s.changed = make(chan struct{})
}

// await blocks until at least n spans whose messaging.destination.name is subject have ended.
func (s *spanSink) await(t *testing.T, subject string, n int) []sdktrace.ReadOnlySpan {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		var got []sdktrace.ReadOnlySpan
		for _, span := range s.ended {
			for _, kv := range span.Attributes() {
				if kv.Key == "messaging.destination.name" && kv.Value.AsString() == subject {
					got = append(got, span)
				}
			}
		}
		changed := s.changed
		s.mu.Unlock()
		if len(got) >= n {
			return got
		}
		select {
		case <-changed:
		case <-deadline.C:
			require.FailNow(t, "too few spans", "subject %s: %d spans ended, want %d", subject, len(got), n)
		}
	}
}

// memBusStep publishes msgID to the row's subject or, with unsub set,
// unsubscribes the consumer at index consumer.
type memBusStep struct {
	msgID    string
	unsub    bool
	consumer int
}

// memDelivery is what consumer (its index in subscription order) saw on one delivery.
type memDelivery struct {
	consumer  int
	msgID     string
	delivered uint64
}

// memSettlement scripts how handlers settle the bus-wide n-th delivery: the first fail
// deliveries return an error, the next nak call NakWithDelay(0); later deliveries Term when
// term is set and otherwise return nil so the bus auto-acks.
type memSettlement struct {
	fail, nak int
	term      bool
}

// memDeliveryRecorder hands out per-consumer handlers that record every delivery and settle
// it per script.
type memDeliveryRecorder struct {
	script memSettlement
	calls  atomic.Int64
	ch     chan memDelivery
}

func newMemDeliveryRecorder(script memSettlement) *memDeliveryRecorder {
	return &memDeliveryRecorder{script: script, ch: make(chan memDelivery, 64)}
}

func (r *memDeliveryRecorder) handler(consumer int) pubsub.Handler {
	return func(_ context.Context, msg pubsub.Message) error {
		n := int(r.calls.Add(1))
		r.ch <- memDelivery{consumer: consumer, msgID: msg.Header().Get(pubsub.HeaderMsgID), delivered: msg.NumDelivered()}
		s := r.script
		switch {
		case n <= s.fail:
			return errors.New("transient failure")
		case n <= s.fail+s.nak:
			return msg.NakWithDelay(0)
		case s.term:
			return msg.Term()
		}
		return nil
	}
}

// run applies steps to bus, waits for len(want) deliveries and compares them, sorted by
// consumer, msg id and delivery count, with want. A delivery already waiting beyond want fails.
func (r *memDeliveryRecorder) run(t *testing.T, bus *MemoryBus, subject string, subs []pubsub.Subscription, steps []memBusStep, want []memDelivery) {
	t.Helper()
	for _, step := range steps {
		if step.unsub {
			require.NoError(t, subs[step.consumer].Unsubscribe(), "Unsubscribe(%d)", step.consumer)
			continue
		}
		require.NoError(t, bus.Publish(context.Background(), subject, step.msgID, []byte("payload")), "Publish(%q)", step.msgID)
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	got := []memDelivery{}
	for len(got) < len(want) {
		select {
		case d := <-r.ch:
			got = append(got, d)
		case <-deadline.C:
			require.FailNow(t, "too few deliveries", "received %+v, want %+v", got, want)
		}
	}
	select {
	case d := <-r.ch:
		assert.Fail(t, "unexpected extra delivery", "%+v", d)
	default:
	}
	slices.SortFunc(got, func(a, b memDelivery) int {
		return cmp.Or(cmp.Compare(a.consumer, b.consumer), cmp.Compare(a.msgID, b.msgID), cmp.Compare(a.delivered, b.delivered))
	})
	assert.Equal(t, want, got, "deliveries")
}

func TestMemoryBus_Subscribe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		pattern  string
		subject  string
		durables []string
		steps    []memBusStep
		want     []memDelivery
	}{
		{
			name: "fan-out delivers once to each distinct durable", pattern: "aerial.events.>", subject: "aerial.events.device.created",
			durables: []string{"haro-events", "coven-events"}, steps: []memBusStep{{msgID: "evt-1"}},
			want: []memDelivery{{0, "evt-1", 1}, {1, "evt-1", 1}},
		},
		{
			name: "non-matching subject is filtered out", pattern: "aerial.turn.>", subject: "aerial.dispatch.completed",
			durables: []string{"coven-turns"}, steps: []memBusStep{{msgID: "evt-2"}}, want: []memDelivery{},
		},
		{
			name: "empty durable subscribes directly", pattern: "aerial.events.nodur", subject: "aerial.events.nodur",
			durables: []string{""}, steps: []memBusStep{{msgID: "m-nodur"}}, want: []memDelivery{{0, "m-nodur", 1}},
		},
		{
			name: "duplicate msg id inside the window is dropped", pattern: "aerial.events.dedup", subject: "aerial.events.dedup",
			durables: []string{"dedup-sub"}, steps: []memBusStep{{msgID: "dup-1"}, {msgID: "dup-1"}}, want: []memDelivery{{0, "dup-1", 1}},
		},
		{
			name: "unsubscribed durable gets nothing more", pattern: "aerial.events.unsub", subject: "aerial.events.unsub",
			durables: []string{"unsub-durable"}, steps: []memBusStep{{msgID: "msg-1"}, {unsub: true}, {msgID: "msg-2"}},
			want: []memDelivery{{0, "msg-1", 1}},
		},
		{
			name: "subscribers sharing a durable take turns", pattern: "aerial.events.shared", subject: "aerial.events.shared",
			durables: []string{"shared-durable", "shared-durable"}, steps: []memBusStep{{msgID: "m1"}, {msgID: "m2"}},
			want: []memDelivery{{0, "m1", 1}, {1, "m2", 1}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := NewMemoryBus()
			defer bus.Close()

			rec := newMemDeliveryRecorder(memSettlement{})
			subs := make([]pubsub.Subscription, len(tc.durables))
			for i, d := range tc.durables {
				sub, err := bus.Subscribe(context.Background(), tc.pattern, d, rec.handler(i))
				require.NoError(t, err, "Subscribe failed")
				subs[i] = sub
			}
			rec.run(t, bus, tc.subject, subs, tc.steps, tc.want)
		})
	}
}

func TestMemoryBus_ConsumeQueue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		consumers int
		script    memSettlement
		steps     []memBusStep
		want      []memDelivery
	}{
		{
			name: "competing consumers take turns without duplicates", consumers: 3,
			steps: []memBusStep{{msgID: "job-1"}, {msgID: "job-2"}, {msgID: "job-3"}, {msgID: "job-4"}, {msgID: "job-5"}, {msgID: "job-6"}},
			want:  []memDelivery{{0, "job-1", 1}, {0, "job-4", 1}, {1, "job-2", 1}, {1, "job-5", 1}, {2, "job-3", 1}, {2, "job-6", 1}},
		},
		{
			name: "unsubscribing one consumer leaves the others serving", consumers: 2,
			steps: []memBusStep{{msgID: "m1"}, {msgID: "m2"}, {unsub: true, consumer: 0}, {msgID: "m3"}},
			want:  []memDelivery{{0, "m1", 1}, {1, "m2", 1}, {1, "m3", 1}},
		},
		{
			name: "handler error redelivers with a higher delivery count", consumers: 1, script: memSettlement{fail: 1},
			steps: []memBusStep{{msgID: "fail-1"}}, want: []memDelivery{{0, "fail-1", 1}, {0, "fail-1", 2}},
		},
		{
			name: "nak redelivers and term ends the message", consumers: 1, script: memSettlement{nak: 1, term: true},
			steps: []memBusStep{{msgID: "job-term-1"}}, want: []memDelivery{{0, "job-term-1", 1}, {0, "job-term-1", 2}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := NewMemoryBus()
			defer bus.Close()

			rec := newMemDeliveryRecorder(tc.script)
			subs := make([]pubsub.Subscription, tc.consumers)
			for i := range subs {
				sub, err := bus.ConsumeQueue(context.Background(), "aerial.jobs.>", "workers", rec.handler(i))
				require.NoError(t, err, "ConsumeQueue failed")
				subs[i] = sub
			}
			rec.run(t, bus, "aerial.jobs.work", subs, tc.steps, tc.want)
		})
	}
}

// spanLine renders a span as "name|kind|parent|status|delivery count" where parent is
// "remote" (the test traceparent), "root", or the name of the recorded span it points at.
func spanLine(span sdktrace.ReadOnlySpan, byID map[trace.SpanID]string) string {
	parent := "root"
	switch p := span.Parent(); {
	case p.IsValid() && p.TraceID().String() == testTraceID && p.SpanID().String() == testRemoteSpan:
		parent = "remote"
	case p.IsValid():
		parent = byID[p.SpanID()]
	}
	delivered := ""
	for _, kv := range span.Attributes() {
		if kv.Key == "messaging.nats.message.delivery_count" {
			delivered = kv.Value.String()
		}
	}
	return fmt.Sprintf("%s|%s|%s|%s|%s", span.Name(), span.SpanKind(), parent, span.Status().Code, delivered)
}

func TestMemoryBus_TracePropagation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		subject        string
		queue          string
		traceparent    string
		failDeliveries int
		want           []string
	}{
		{
			name: "durable subscriber process span is a child of the publish span", subject: "aerial.events.tracing.durable",
			traceparent: testTraceparent,
			want: []string{
				"aerial.events.tracing.durable process|consumer|aerial.events.tracing.durable publish|Unset|1",
				"aerial.events.tracing.durable publish|producer|remote|Unset|",
			},
		},
		{
			name: "queue redelivery after a handler error is a second process span", subject: "aerial.jobs.tracing.retry", queue: "retry-workers",
			traceparent: testTraceparent, failDeliveries: 1,
			want: []string{
				"aerial.jobs.tracing.retry process|consumer|aerial.jobs.tracing.retry publish|Error|1",
				"aerial.jobs.tracing.retry process|consumer|aerial.jobs.tracing.retry publish|Unset|2",
				"aerial.jobs.tracing.retry publish|producer|remote|Unset|",
			},
		},
		{
			name: "untraced publish starts a root", subject: "aerial.events.tracing.root",
			want: []string{
				"aerial.events.tracing.root process|consumer|aerial.events.tracing.root publish|Unset|1",
				"aerial.events.tracing.root publish|producer|root|Unset|",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := NewMemoryBus()
			defer bus.Close()

			var mu sync.Mutex
			var handlerSpans []trace.SpanID
			handler := func(ctx context.Context, _ pubsub.Message) error {
				mu.Lock()
				defer mu.Unlock()
				handlerSpans = append(handlerSpans, trace.SpanContextFromContext(ctx).SpanID())
				if len(handlerSpans) <= tc.failDeliveries {
					return errors.New("transient failure")
				}
				return nil
			}
			var err error
			if tc.queue != "" {
				_, err = bus.ConsumeQueue(context.Background(), tc.subject, tc.queue, handler)
			} else {
				_, err = bus.Subscribe(context.Background(), tc.subject, "tracer", handler)
			}
			require.NoError(t, err, "subscribe")

			ctx := context.Background()
			if tc.traceparent != "" {
				ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": tc.traceparent})
			}
			require.NoError(t, bus.Publish(ctx, tc.subject, "trace-msg", []byte("traced")), "Publish")

			spans := testSpans.await(t, tc.subject, len(tc.want))
			byID := map[trace.SpanID]string{}
			for _, span := range spans {
				byID[span.SpanContext().SpanID()] = span.Name()
			}
			got := make([]string, 0, len(spans))
			for _, span := range spans {
				got = append(got, spanLine(span, byID))
			}
			slices.Sort(got)
			assert.Equal(t, tc.want, got, "spans")
			mu.Lock()
			defer mu.Unlock()
			for _, span := range spans {
				if span.SpanKind() == trace.SpanKindConsumer {
					assert.Contains(t, handlerSpans, span.SpanContext().SpanID(), "handler never ran under process span %s", span.Name())
				}
			}
		})
	}
}

func TestMemoryBus_CoalescedSupersededSequence(t *testing.T) {
	t.Parallel()

	bus := NewMemoryBus()
	defer bus.Close()

	var firstMsg pubsub.Message
	msg1Received := make(chan struct{})
	allowMsg1Finish := make(chan struct{})
	doneMsg1 := make(chan struct{})
	handledMsg2 := make(chan struct{})
	var calls atomic.Int32

	_, err := bus.ConsumeQueue(context.Background(), "aerial.coalesced.device.1", "device-workers", func(ctx context.Context, msg pubsub.Message) error {
		if calls.Add(1) == 2 {
			defer close(handledMsg2)
		}
		if firstMsg == nil {
			firstMsg = msg
			close(msg1Received)
			<-allowMsg1Finish
			defer close(doneMsg1)
		}
		return nil
	})
	require.NoError(t, err, "ConsumeQueue failed")

	require.NoError(t, bus.Publish(context.Background(), "aerial.coalesced.device.1", "state-v1", []byte("v1")), "Publish 1")
	<-msg1Received

	// Publish message 2 to the exact same subject to supersede message 1.
	require.NoError(t, bus.Publish(context.Background(), "aerial.coalesced.device.1", "state-v2", []byte("v2")), "Publish 2")
	select {
	case <-handledMsg2:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for superseding message to be handled")
	}

	assert.ErrorIs(t, firstMsg.InProgress(), nats.ErrMsgNotFound, "InProgress on superseded message")
	assert.NoError(t, firstMsg.Ack(), "Ack on superseded message is a benign no-op")

	close(allowMsg1Finish)
	<-doneMsg1
}

func TestMemMessage_SettledSettlementIsNoop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		msg           *memMessage
		wantSubject   string
		wantData      string
		wantDelivered uint64
	}{
		{
			name:          "settled message",
			msg:           &memMessage{bus: NewMemoryBus(), subject: "aerial.jobs.settled", data: []byte("d"), delivered: 1, settled: true},
			wantSubject:   "aerial.jobs.settled",
			wantData:      "d",
			wantDelivered: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.NoError(t, tc.msg.Ack(), "Ack")
			assert.NoError(t, tc.msg.NakWithDelay(0), "NakWithDelay")
			assert.NoError(t, tc.msg.Term(), "Term")
			assert.NoError(t, tc.msg.InProgress(), "InProgress")
			assert.NotNil(t, tc.msg.Header(), "Header() = nil, want a non-nil header")
			assert.Equal(t, tc.wantSubject, tc.msg.Subject(), "Subject()")
			assert.Equal(t, tc.wantData, string(tc.msg.Data()), "Data()")
			assert.Equal(t, tc.wantDelivered, tc.msg.NumDelivered(), "NumDelivered()")
		})
	}
}

func TestMatchSubject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		pattern string
		subject string
		want    bool
	}{
		{pattern: ">", subject: "aerial.dispatch.completed", want: true},
		{pattern: "aerial.dispatch.>", subject: "aerial.dispatch.completed", want: true},
		{pattern: "aerial.dispatch.>", subject: "aerial.dispatch.vanadis.chunk.1", want: true},
		{pattern: "aerial.events.*", subject: "aerial.events.github", want: true},
		{pattern: "aerial.events.*", subject: "aerial.events.github.push", want: false},
		{pattern: "aerial.turn.completed", subject: "aerial.turn.completed", want: true},
		{pattern: "aerial.turn.completed", subject: "aerial.turn.failed", want: false},
		{pattern: "aerial.jobs.>", subject: "aerial.events.foo", want: false},
		{pattern: "aerial.jobs.foo.bar", subject: "aerial.jobs.foo", want: false},
		{pattern: "aerial.*.events", subject: "aerial.custom.events", want: true},
		{pattern: "aerial.*.events", subject: "aerial.custom.other", want: false},
	}

	for _, tc := range tests {
		t.Run(fmt.Sprintf("%s_vs_%s", tc.pattern, tc.subject), func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, matchSubject(tc.pattern, tc.subject), "matchSubject(%q, %q)", tc.pattern, tc.subject)
		})
	}
}

func TestMemoryBus_ClosedAndErrorPaths(t *testing.T) {
	t.Parallel()

	bus := NewMemoryBus()
	require.NoError(t, bus.Close(), "Close failed")

	assert.ErrorIs(t, bus.Publish(context.Background(), "sub", "id", "data"), errMemoryBusClosed, "Publish on closed bus")

	_, err := bus.Subscribe(context.Background(), "sub", "d", func(context.Context, pubsub.Message) error { return nil })
	assert.ErrorIs(t, err, errMemoryBusClosed, "Subscribe on closed bus")

	_, err = bus.ConsumeQueue(context.Background(), "sub", "q", func(context.Context, pubsub.Message) error { return nil })
	assert.ErrorIs(t, err, errMemoryBusClosed, "ConsumeQueue on closed bus")

	// A nil header clones to an empty, non-nil header.
	assert.NotNil(t, cloneHeader(nil), "cloneHeader(nil)")

	openBus := NewMemoryBus()
	defer openBus.Close()
	assert.Error(t, openBus.Publish(context.Background(), "sub", "id", make(chan int)), "Publish of an unmarshalable payload")
	assert.NoError(t, pubsub.EnsureCoreStreams(context.Background(), openBus), "EnsureCoreStreams")
	p, inf, err := openBus.ConsumerStats(context.Background(), "stream", "consumer")
	assert.NoError(t, err, "ConsumerStats")
	assert.Equal(t, []int64{0, 0}, []int64{p, inf}, "ConsumerStats (pending, inflight)")
}

func TestMemoryBus_SubscribeWithOptions(t *testing.T) {
	t.Parallel()

	bus := NewMemoryBus()
	defer bus.Close()

	var optSub pubsub.OptionSubscriber = bus
	rec := newMemDeliveryRecorder(memSettlement{})
	sub, err := optSub.SubscribeWithOptions(t.Context(), "aerial.coalesced.cards.>", "eri-discord-cards-aerial", rec.handler(0), pubsub.SubscribeOptions{MaxAckPending: 1})
	require.NoError(t, err, "SubscribeWithOptions")
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	rec.run(t, bus, "aerial.coalesced.cards.aerial.1", []pubsub.Subscription{sub}, []memBusStep{{msgID: "card-1"}}, []memDelivery{{0, "card-1", 1}})
}
