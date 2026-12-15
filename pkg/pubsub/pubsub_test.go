package pubsub

import (
	"context"
	"errors"
	"maps"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testRemoteSpan  = "00f067aa0ba902b7"
	testTraceparent = "00-" + testTraceID + "-" + testRemoteSpan + "-01"
	// parentRemote marks a span whose parent is the remote testTraceparent span.
	parentRemote = "remote"
)

// testSpans records every span ended in this package's tests; tests keep their spans apart by
// publishing to subjects no other test uses.
var testSpans = newSpanSink()

func TestMain(m *testing.M) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()), sdktrace.WithSpanProcessor(testSpans)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	os.Exit(m.Run())
}

// spanSink is a span processor that lets tests block until spans for a subject have ended.
type spanSink struct {
	mu    sync.Mutex
	cond  *sync.Cond
	ended []sdktrace.ReadOnlySpan
	// expired is set when an await deadline passes so waiters stop blocking.
	expired bool
}

func newSpanSink() *spanSink {
	s := &spanSink{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (*spanSink) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (*spanSink) Shutdown(context.Context) error                  { return nil }
func (*spanSink) ForceFlush(context.Context) error                { return nil }

func (s *spanSink) OnEnd(span sdktrace.ReadOnlySpan) {
	s.mu.Lock()
	s.ended = append(s.ended, span)
	s.mu.Unlock()
	s.cond.Broadcast()
}

// await blocks until at least n spans whose messaging.destination.name is subject have ended.
func (s *spanSink) await(subject string, n int) []sdktrace.ReadOnlySpan {
	deadline := time.AfterFunc(10*time.Second, func() {
		s.mu.Lock()
		s.expired = true
		s.mu.Unlock()
		s.cond.Broadcast()
	})
	defer deadline.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		var got []sdktrace.ReadOnlySpan
		for _, span := range s.ended {
			for _, kv := range span.Attributes() {
				if kv.Key == "messaging.destination.name" && kv.Value.AsString() == subject {
					got = append(got, span)
				}
			}
		}
		if len(got) >= n || s.expired {
			return got
		}
		s.cond.Wait()
	}
}

// spanShape is the expected shape of one recorded span. parent is the key of another
// spanShape, parentRemote, or empty for a root span.
type spanShape struct {
	key    string
	name   string
	kind   trace.SpanKind
	parent string
	status codes.Code
	attrs  map[string]string
}

// assertSpanShapes matches got against want by name and exact attribute set, checks kinds,
// statuses and parent links, that every span shares one trace, and returns the matches by key.
func assertSpanShapes(t *testing.T, got []sdktrace.ReadOnlySpan, want []spanShape) map[string]sdktrace.ReadOnlySpan {
	t.Helper()
	assert.Len(t, got, len(want), "recorded spans")
	matched := map[string]sdktrace.ReadOnlySpan{}
	used := map[int]bool{}
	for _, w := range want {
		for i, span := range got {
			if used[i] || span.Name() != w.name || !maps.Equal(spanAttrs(span), w.attrs) {
				continue
			}
			used[i] = true
			matched[w.key] = span
			break
		}
		assert.NotNil(t, matched[w.key], "no recorded span matches %q (%s %v)", w.key, w.name, w.attrs)
	}
	for _, w := range want {
		span := matched[w.key]
		if span == nil {
			continue
		}
		assert.Equal(t, w.kind, span.SpanKind(), "span %q kind", w.key)
		assert.Equal(t, w.status, span.Status().Code, "span %q status", w.key)
		assertSpanParent(t, w, span.Parent(), matched)
		if first := matched[want[0].key]; first != nil {
			assert.Equal(t, first.SpanContext().TraceID(), span.SpanContext().TraceID(), "span %q trace", w.key)
		}
	}
	return matched
}

// assertSpanParent checks that parent is the span w.parent names.
func assertSpanParent(t *testing.T, w spanShape, parent trace.SpanContext, matched map[string]sdktrace.ReadOnlySpan) {
	t.Helper()
	switch {
	case w.parent == "":
		assert.False(t, parent.IsValid(), "span %q has parent %s, want a root span", w.key, parent.SpanID())
	case w.parent == parentRemote:
		assert.Equal(t, testTraceID+"/"+testRemoteSpan, parent.TraceID().String()+"/"+parent.SpanID().String(), "span %q parent, want remote", w.key)
	case matched[w.parent] != nil:
		assert.Equal(t, matched[w.parent].SpanContext().SpanID(), parent.SpanID(), "span %q parent, want span %q", w.key, w.parent)
	}
}

// spanAttrs renders span attributes as strings so expectations can be hand-written literals.
func spanAttrs(span sdktrace.ReadOnlySpan) map[string]string {
	attrs := map[string]string{}
	for _, kv := range span.Attributes() {
		attrs[string(kv.Key)] = kv.Value.String()
	}
	return attrs
}

// pubSpan is the expected producer span for one publish of subject; an empty msgID omits the
// message id attribute.
func pubSpan(key, parent, subject, msgID string) spanShape {
	attrs := map[string]string{
		"messaging.system": "nats", "messaging.operation.type": "send", "messaging.operation.name": "publish", "messaging.destination.name": subject,
	}
	if msgID != "" {
		attrs["messaging.message.id"] = msgID
	}
	return spanShape{key: key, name: subject + " publish", kind: trace.SpanKindProducer, parent: parent, attrs: attrs}
}

// pubSpanNamed is the expected producer span with an explicit span name for dynamic subjects.
func pubSpanNamed(key, parent, name, subject, msgID string) spanShape {
	attrs := map[string]string{
		"messaging.system": "nats", "messaging.operation.type": "send", "messaging.operation.name": "publish", "messaging.destination.name": subject,
	}
	if msgID != "" {
		attrs["messaging.message.id"] = msgID
	}
	return spanShape{key: key, name: name, kind: trace.SpanKindProducer, parent: parent, attrs: attrs}
}

// procSpan is the expected consumer span for one delivery of subject; an empty group or msgID
// omits that attribute.
func procSpan(key, parent, subject, group, msgID string, delivered int) spanShape {
	attrs := map[string]string{
		"messaging.system": "nats", "messaging.operation.type": "process", "messaging.destination.name": subject,
		"messaging.nats.message.delivery_count": strconv.Itoa(delivered),
	}
	if group != "" {
		attrs["messaging.consumer.group.name"] = group
	}
	if msgID != "" {
		attrs["messaging.message.id"] = msgID
	}
	return spanShape{key: key, name: subject + " process", kind: trace.SpanKindConsumer, parent: parent, attrs: attrs}
}

// procSpanNamed is the expected consumer span with an explicit span name for dynamic subjects.
func procSpanNamed(key, parent, name, subject, group, msgID string, delivered int) spanShape {
	attrs := map[string]string{
		"messaging.system": "nats", "messaging.operation.type": "process", "messaging.destination.name": subject,
		"messaging.nats.message.delivery_count": strconv.Itoa(delivered),
	}
	if group != "" {
		attrs["messaging.consumer.group.name"] = group
	}
	if msgID != "" {
		attrs["messaging.message.id"] = msgID
	}
	return spanShape{key: key, name: name, kind: trace.SpanKindConsumer, parent: parent, attrs: attrs}
}

// failed marks the expected span as ended with an error status.
func (s spanShape) failed() spanShape {
	s.status = codes.Error
	return s
}

func TestMessage_SettledSettlementIsNoop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		msg           Message
		wantSubject   string
		wantData      string
		wantDelivered uint64
	}{
		{
			name: "jetstream message",
			msg: &jsMessage{
				raw:     &fakeMsg{subject: "aerial.jobs.jsmsg", data: []byte("raw"), header: nats.Header{}},
				bus:     newJetStreamBusWithContext(nil, &mockJetStream{}),
				settled: true,
			},
			wantSubject:   "aerial.jobs.jsmsg",
			wantData:      "raw",
			wantDelivered: 1,
		},
		{
			name: "core message with header",
			msg: &coreMessage{
				raw: &nats.Msg{Subject: "voice.stream.settled-1", Data: []byte("vdata-1"), Header: nats.Header{"X-V": []string{"1"}}},
			},
			wantSubject:   "voice.stream.settled-1",
			wantData:      "vdata-1",
			wantDelivered: 1,
		},
		{
			name: "core message nil header",
			msg: &coreMessage{
				raw: &nats.Msg{Subject: "voice.stream.settled-2", Data: []byte("vdata-2")},
			},
			wantSubject:   "voice.stream.settled-2",
			wantData:      "vdata-2",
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

func TestSpanSubject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		subject string
		want    string
	}{
		{"transcript steps normalized", "aerial.transcripts.steps.eri.123", "aerial.transcripts.steps.*"},
		{"voice stream normalized", "voice.stream.abc", "voice.stream.*"},
		{"coalesced topic normalized", "aerial.coalesced.coven_extract.eri.thread-1", "aerial.coalesced.coven_extract.*"},
		{"coalesced single segment normalized", "aerial.coalesced.task", "aerial.coalesced.*"},
		{"pr action normalized", "aerial.pr.merged.123", "aerial.pr.merged.*"},
		{"static event subject untouched", "aerial.events.turn.completed", "aerial.events.turn.completed"},
		{"static job subject untouched", "aerial.jobs.prospera.report", "aerial.jobs.prospera.report"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, SpanSubject(tc.subject), "SpanSubject(%q)", tc.subject)
		})
	}
}

func TestIsMessageNotFoundError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		err  error
		want bool
	}{
		{err: nil, want: false},
		{err: nats.ErrMsgNotFound, want: true},
		{err: errors.New("nats: message not found"), want: true},
		{err: errors.New("10039: message not found"), want: true},
		{err: errors.New("some unexpected connection failure"), want: false},
	}

	for _, tc := range tests {
		assert.Equal(t, tc.want, isMessageNotFoundError(tc.err), "isMessageNotFoundError(%v)", tc.err)
	}
}

func TestNewJetStreamBus_Validation(t *testing.T) {
	t.Parallel()

	// A nil connection is rejected.
	_, err := NewJetStreamBusFromConn(nil)
	assert.Error(t, err, "expected error for nil conn")

	// NewJetStreamBus with invalid URL and canceled context
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = NewJetStreamBus(ctx, "://")
	assert.Error(t, err, "expected error for invalid nats url")

	// Successful connect and JetStream initialization via mock dialer
	dialer := &mockNatsDialer{}
	bus, err := NewJetStreamBus(context.Background(), "nats://127.0.0.1:4222",
		nats.SetCustomDialer(dialer),
		nats.Timeout(1*time.Second),
		nats.NoReconnect(),
		nats.MaxReconnects(0),
	)
	require.NoError(t, err, "NewJetStreamBus with mock dialer failed")
	err = bus.Close()
	assert.NoError(t, err, "bus.Close failed")

	// NewJetStreamBusFromConn with valid connection
	nc, err := nats.Connect("nats://127.0.0.1:4222",
		nats.SetCustomDialer(dialer),
		nats.Timeout(1*time.Second),
		nats.NoReconnect(),
		nats.MaxReconnects(0),
	)
	require.NoError(t, err, "Connect with mock dialer failed")
	busConn, err := NewJetStreamBusFromConn(nc)
	require.NoError(t, err, "NewJetStreamBusFromConn failed")
	assert.NoError(t, busConn.Close(), "busConn.Close failed")
}

type mockNatsDialer struct{}

func (*mockNatsDialer) Dial(network, address string) (net.Conn, error) {
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		_, _ = c2.Write([]byte("INFO {\"server_id\":\"TEST\",\"version\":\"2.10.0\",\"proto\":1,\"jetstream\":true,\"max_payload\":1048576}\r\n"))
		buf := make([]byte, 1024)
		for {
			n, err := c2.Read(buf)
			if err != nil {
				return
			}
			msg := string(buf[:n])
			if strings.Contains(msg, "PING") {
				_, _ = c2.Write([]byte("PONG\r\n"))
			}
		}
	}()
	return c1, nil
}

func (m *mockJetStream) publishedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.publishedMsgs)
}

func TestJetStreamBus_ConsumerStats(t *testing.T) {
	t.Parallel()

	var nilJSBus *JetStreamBus
	_, _, err := nilJSBus.ConsumerStats(context.Background(), "stream", "consumer")
	assert.Error(t, err, "expected error from nil bus ConsumerStats")

	mjs := &mockJetStream{
		existingStreams: make(map[string]*nats.StreamInfo),
		consumers: map[string]*nats.ConsumerInfo{
			"stream/consumer": {Stream: "stream", Name: "consumer", NumPending: 7, NumAckPending: 3},
		},
	}
	bus := newJetStreamBusWithContext(nil, mjs)

	p, inf, err := bus.ConsumerStats(context.Background(), "stream", "consumer")
	assert.NoError(t, err, "ConsumerStats with ctx")
	assert.Equal(t, []int64{7, 3}, []int64{p, inf}, "ConsumerStats with ctx (pending, inflight)")
	p, inf, err = bus.ConsumerStats(nil, "stream", "consumer")
	assert.NoError(t, err, "ConsumerStats with nil ctx")
	assert.Equal(t, []int64{7, 3}, []int64{p, inf}, "ConsumerStats with nil ctx (pending, inflight)")
	mjs.consumerInfoErr = errors.New("simulated consumer info err")
	_, _, err = bus.ConsumerStats(context.Background(), "stream", "consumer")
	assert.Error(t, err, "expected error from bus.ConsumerStats with consumerInfoErr")
}

// newJetStreamBusWithContext builds a bus around js with a 1ms heartbeat. A
// non-nil nc also gets a jetstream handle so durable consumers work.
func newJetStreamBusWithContext(nc *nats.Conn, js nats.JetStreamContext) *JetStreamBus {
	bus := &JetStreamBus{nc: nc, js: js, heartbeatInterval: 1 * time.Millisecond, pullHeartbeat: defaultPullHeartbeat}
	if nc != nil {
		jet, err := jetstream.New(nc)
		if err != nil {
			panic(err)
		}
		bus.jet = jet
	}
	return bus
}

func TestJetStreamBusOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                 string
		extra                []nats.Option
		wantMaxReconnect     int
		wantRetryOnFailed    bool
		wantIgnoreAuthAbort  bool
		wantClosedHandlerSet bool
	}{
		{"defaults", nil, -1, true, true, true},
		{"caller overrides retry on failed connect", []nats.Option{nats.RetryOnFailedConnect(false)}, -1, false, true, true},
		{"caller overrides max reconnects", []nats.Option{nats.MaxReconnects(5)}, 5, true, true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			o := nats.GetDefaultOptions()
			for _, opt := range jetStreamBusOptions(tc.extra...) {
				require.NoError(t, opt(&o), "apply option")
			}
			assert.Equal(t, tc.wantMaxReconnect, o.MaxReconnect, "MaxReconnect")
			assert.Equal(t, tc.wantRetryOnFailed, o.RetryOnFailedConnect, "RetryOnFailedConnect")
			assert.Equal(t, tc.wantIgnoreAuthAbort, o.IgnoreAuthErrorAbort, "IgnoreAuthErrorAbort")
			assert.Equal(t, tc.wantClosedHandlerSet, o.ClosedCB != nil, "ClosedCB set")
		})
	}
}

func TestBuildConnectOptions_UserCredentials(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		user         string
		pass         string
		url          string
		wantUser     string
		wantPassword string
	}{
		{name: "credentials injected without userinfo", user: "u1", pass: "p1", url: "nats://127.0.0.1:4222", wantUser: "u1", wantPassword: "p1"},
		{name: "url userinfo kept without nats.UserInfo", user: "u1", pass: "p1", url: "nats://existing:pass@127.0.0.1:4222"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts := buildConnectOptions(tc.url, tc.user, tc.pass)
			var natsOpts nats.Options
			for _, opt := range opts {
				require.NoError(t, opt(&natsOpts), "unexpected option error")
			}
			assert.Equal(t, tc.wantUser, natsOpts.User, "natsOpts.User")
			assert.Equal(t, tc.wantPassword, natsOpts.Password, "natsOpts.Password")
		})
	}
}

func TestIsCoreSubject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		subject string
		want    bool
	}{
		{subject: "voice.stream.turn-123", want: true},
		{subject: "voice.stream.abc.def", want: true},
		{subject: "  voice.stream.padded  ", want: true},
		{subject: "voice.stream.", want: true},
		{subject: "aerial.gitsync.refresh.aerial", want: true},
		{subject: "aerial.gitsync.refresh.aerial-config", want: true},
		{subject: "aerial.gitsync.refresh", want: false},
		{subject: "voice.stream", want: false},
		{subject: "voice.events.turn", want: false},
		{subject: "aerial.events.voice.stream", want: false},
		{subject: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.subject, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isCoreSubject(tc.subject), "isCoreSubject(%q)", tc.subject)
		})
	}
}

func TestJetStreamBus_CoreVoice_PublishValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		closedConn bool
		subject    string
		wantErrSub string
	}{
		{
			name:       "publish on core subject with nil nats connection fails",
			subject:    "voice.stream.turn-nil-pub",
			wantErrSub: "nats connection is nil",
		},
		{
			name:       "publish on core subject with closed nats connection fails",
			closedConn: true,
			subject:    "voice.stream.turn-closed-pub",
			wantErrSub: "publish to voice.stream.turn-closed-pub",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := &JetStreamBus{}
			if tc.closedConn {
				nc := startJetStreamServer(t)
				b, err := NewJetStreamBusFromConn(nc)
				require.NoError(t, err, "NewJetStreamBusFromConn failed")
				require.NoError(t, b.Close(), "bus.Close failed")
				bus = b
			}

			err := bus.PublishWithHeader(context.Background(), tc.subject, "msg-1", []byte("payload"), nil)
			require.ErrorContains(t, err, tc.wantErrSub, "PublishWithHeader error")
		})
	}
}

func TestJetStreamBus_CoreVoice_SubscribeValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		closedConn bool
		subject    string
		durable    string
		wantErrSub string
		wantErrIs  error
	}{
		{
			name:       "subscribe on core subject with nil nats connection fails",
			subject:    "voice.stream.turn-nil-sub",
			durable:    "",
			wantErrSub: "nats connection is nil",
		},
		{
			name:      "subscribe on non-core subject with empty durable returns errDurableRequired",
			subject:   "aerial.events.requires.durable",
			durable:   "",
			wantErrIs: errDurableRequired,
		},
		{
			name:       "subscribe on core subject with closed nats connection fails",
			closedConn: true,
			subject:    "voice.stream.turn-closed-sub",
			durable:    "",
			wantErrSub: "subscribe to voice.stream.turn-closed-sub",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := &JetStreamBus{}
			if tc.closedConn {
				nc := startJetStreamServer(t)
				b, err := NewJetStreamBusFromConn(nc)
				require.NoError(t, err, "NewJetStreamBusFromConn failed")
				require.NoError(t, b.Close(), "bus.Close failed")
				bus = b
			}

			_, err := bus.Subscribe(context.Background(), tc.subject, tc.durable, func(ctx context.Context, msg Message) error {
				return nil
			})
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs, "Subscribe error")
				return
			}
			require.ErrorContains(t, err, tc.wantErrSub, "Subscribe error")
		})
	}
}

type coreVoiceObservation struct {
	subject   string
	data      string
	customVal string
	msgID     string
	delivered uint64
	traceID   string
}

func assertCoreVoiceDelivery(t *testing.T, got coreVoiceObservation, wantSub, wantData, wantCustom, wantMsgID, wantTraceID string) {
	t.Helper()
	assert.Equal(t, wantSub, got.subject, "gotSubject")
	assert.Equal(t, wantData, got.data, "gotData")
	if wantCustom != "" {
		assert.Equal(t, wantCustom, got.customVal, "gotCustomVal")
	}
	assert.Equal(t, wantMsgID, got.msgID, "gotMsgID")
	assert.EqualValues(t, 1, got.delivered, "gotDelivered")
	if wantTraceID != "" {
		assert.Equal(t, wantTraceID, got.traceID, "gotTraceID")
	}
}

type coreVoiceTestCase struct {
	name        string
	subject     string
	msgID       string
	traceparent string
	customKey   string
	customVal   string
	payload     string
	handlerErr  error
	wantSpan    spanShape
}

func runCoreVoiceTest(t *testing.T, tc coreVoiceTestCase) {
	t.Helper()
	nc := startJetStreamServer(t)
	mjs := &mockJetStream{}
	bus := newJetStreamBusWithContext(nc, mjs)
	t.Cleanup(func() {
		assert.NoError(t, bus.Close(), "bus.Close failed")
	})

	deliveredCh := make(chan struct{})
	var obs coreVoiceObservation

	sub, err := bus.Subscribe(context.Background(), tc.subject, "", func(ctx context.Context, msg Message) error {
		defer close(deliveredCh)
		obs = coreVoiceObservation{
			subject:   msg.Subject(),
			data:      string(msg.Data()),
			customVal: msg.Header().Get(tc.customKey),
			msgID:     msg.Header().Get(HeaderMsgID),
			delivered: msg.NumDelivered(),
			traceID:   trace.SpanContextFromContext(ctx).TraceID().String(),
		}
		return tc.handlerErr
	})
	require.NoError(t, err, "Subscribe failed")
	t.Cleanup(func() {
		assert.NoError(t, sub.Unsubscribe(), "sub.Unsubscribe failed")
	})

	ctx := context.Background()
	if tc.traceparent != "" {
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": tc.traceparent})
	}
	customHdr := nats.Header{}
	if tc.customKey != "" {
		customHdr.Set(tc.customKey, tc.customVal)
	}

	require.NoError(t, bus.PublishWithHeader(ctx, tc.subject, tc.msgID, []byte(tc.payload), customHdr), "PublishWithHeader failed")

	select {
	case <-deliveredCh:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for message delivery on core subject")
	}

	assert.Zero(t, mjs.publishedCount(), "JetStream PublishMsg calls for core subject")

	wantTrace := ""
	if tc.traceparent != "" {
		wantTrace = testTraceID
	}
	assertCoreVoiceDelivery(t, obs, tc.subject, tc.payload, tc.customVal, tc.msgID, wantTrace)

	spans := assertSpanShapes(t, testSpans.await(tc.subject, 2), []spanShape{
		pubSpanNamed("pub", parentRemote, "voice.stream.* publish", tc.subject, tc.msgID),
		tc.wantSpan,
	})
	assert.NotNil(t, spans["proc"], "expected process span for %s", tc.subject)
}

func TestJetStreamBus_CoreVoice_PublishSubscribeDispatch(t *testing.T) {
	t.Parallel()

	tests := []coreVoiceTestCase{
		{
			name:        "successful core dispatch propagates traceparent and attributes",
			subject:     "voice.stream.turn-trace-ok",
			msgID:       "vmsg-1",
			traceparent: testTraceparent,
			customKey:   "X-Custom-Voice",
			customVal:   "voice-meta-ok",
			payload:     "sentence chunk audio",
			wantSpan:    procSpanNamed("proc", "pub", "voice.stream.* process", "voice.stream.turn-trace-ok", "", "vmsg-1", 1),
		},
		{
			name:        "handler error fails consumer process span",
			subject:     "voice.stream.turn-trace-err",
			msgID:       "vmsg-2",
			traceparent: testTraceparent,
			payload:     "error chunk",
			handlerErr:  errors.New("downstream speech error"),
			wantSpan:    procSpanNamed("proc", "pub", "voice.stream.* process", "voice.stream.turn-trace-err", "", "vmsg-2", 1).failed(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runCoreVoiceTest(t, tc)
		})
	}
}

func TestJetStreamBus_DispatchCore_Direct(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		subject  string
		msg      *nats.Msg
		wantSpan spanShape
	}{
		{
			name:     "dispatch with nil header starts root process span",
			subject:  "voice.stream.direct.root",
			msg:      &nats.Msg{Subject: "voice.stream.direct.root", Data: []byte("d")},
			wantSpan: procSpanNamed("proc", "", "voice.stream.* process", "voice.stream.direct.root", "", "", 1),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := &JetStreamBus{}
			bus.dispatchCore(context.Background(), tc.msg, func(ctx context.Context, msg Message) error {
				return nil
			})
			assertSpanShapes(t, testSpans.await(tc.subject, 1), []spanShape{tc.wantSpan})
		})
	}
}
