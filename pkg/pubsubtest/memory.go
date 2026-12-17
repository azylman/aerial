package pubsubtest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/tracing"
)

// errMemoryBusClosed is returned by every MemoryBus call after Close.
var errMemoryBusClosed = errors.New("pubsub: memory bus closed")

// MemoryBus is a hermetic, in-memory pubsub.Bus for zero-socket unit tests.
type MemoryBus struct {
	mu           sync.RWMutex
	subscribers  []*memSubscription
	duplicates   map[string]time.Time
	coalescedSeq map[string]uint64
	roundRobin   map[string]uint64
	streams      map[string]bool
	closed       bool
	subCounter   uint64
}

// NewMemoryBus creates a new hermetic MemoryBus.
func NewMemoryBus() *MemoryBus {
	return &MemoryBus{
		duplicates:   make(map[string]time.Time),
		coalescedSeq: make(map[string]uint64),
		roundRobin:   make(map[string]uint64),
		streams:      make(map[string]bool),
	}
}

// Publish publishes a message to MemoryBus with trace injection and deduplication.
func (b *MemoryBus) Publish(ctx context.Context, subject string, msgID string, data any) error {
	return b.PublishWithHeader(ctx, subject, msgID, data, nil)
}

// PublishWithHeader publishes a message with custom headers and trace context.
// Like JetStreamBus, the send is wrapped in a messaging producer span.
func (b *MemoryBus) PublishWithHeader(ctx context.Context, subject string, msgID string, data any, header nats.Header) (err error) {
	ctx, span := tracing.Tracer().Start(ctx, pubsub.SpanSubject(subject)+" publish", pubsub.PublishSpanOptions(subject, msgID)...)
	defer func() {
		pubsub.FailSpan(span, err)
		span.End()
	}()

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errMemoryBusClosed
	}

	// 1. Deduplication window check (30 minutes)
	if msgID != "" {
		if seenAt, exists := b.duplicates[msgID]; exists && time.Since(seenAt) < 30*time.Minute {
			b.mu.Unlock()
			return nil // Benign deduplication
		}
		b.duplicates[msgID] = time.Now()
	}

	// 2. Coalescing tracking for aerial.coalesced.>
	var currentSeq uint64
	if strings.HasPrefix(subject, pubsub.SubjectAerialCoalescedPrefix) {
		b.coalescedSeq[subject]++
		currentSeq = b.coalescedSeq[subject]
	}

	// 3. Serialize payload
	payload, err := pubsub.SerializePayload(data)
	if err != nil {
		b.mu.Unlock()
		return err
	}

	// 4. Trace injection
	mergedHeader := nats.Header{}
	for k, vv := range header {
		for _, v := range vv {
			mergedHeader.Add(k, v)
		}
	}
	if msgID != "" {
		mergedHeader.Set(pubsub.HeaderMsgID, msgID)
	}

	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(http.Header(mergedHeader)))

	// 5. Snapshot subscribers under read lock
	subs := make([]*memSubscription, len(b.subscribers))
	copy(subs, b.subscribers)
	b.mu.Unlock()

	// 6. Fan-out pub/sub subscribers (grouped by durable)
	durableGroups := make(map[string][]*memSubscription)
	for _, sub := range subs {
		if sub.queue == "" && matchSubject(sub.subject, subject) {
			key := sub.durable
			if key == "" {
				key = "direct-" + sub.id
			}
			durableGroups[key] = append(durableGroups[key], sub)
		}
	}

	for key, group := range durableGroups {
		b.mu.Lock()
		idx := int(b.roundRobin[key] % uint64(len(group)))
		b.roundRobin[key]++
		b.mu.Unlock()
		targetSub := group[idx]
		subHeader := cloneHeader(mergedHeader)
		go b.dispatchToSub(targetSub, subject, payload, subHeader, currentSeq, 1) //nolint:contextcheck,gosec // like JetStream, a delivery never inherits the publisher's context; its trace travels in headers
	}

	// 7. Competing consumer queue workers (grouped by queue)
	queueGroups := make(map[string][]*memSubscription)
	for _, sub := range subs {
		if sub.queue != "" && matchSubject(sub.subject, subject) {
			queueGroups[sub.queue] = append(queueGroups[sub.queue], sub)
		}
	}

	for qName, group := range queueGroups {
		b.mu.Lock()
		idx := int(b.roundRobin[qName] % uint64(len(group)))
		b.roundRobin[qName]++
		b.mu.Unlock()
		targetSub := group[idx]
		subHeader := cloneHeader(mergedHeader)
		go b.dispatchToSub(targetSub, subject, payload, subHeader, currentSeq, 1) //nolint:contextcheck,gosec // like JetStream, a delivery never inherits the publisher's context; its trace travels in headers
	}

	return nil
}

func cloneHeader(h nats.Header) nats.Header {
	if h == nil {
		return nats.Header{}
	}
	cloned := make(nats.Header, len(h))
	for k, vv := range h {
		cp := make([]string, len(vv))
		copy(cp, vv)
		cloned[k] = cp
	}
	return cloned
}

func (b *MemoryBus) dispatchToSub(sub *memSubscription, subject string, data []byte, header nats.Header, coalescedSeq uint64, delivered uint64) {
	ctx := otel.GetTextMapPropagator().Extract(context.Background(), propagation.HeaderCarrier(http.Header(header)))
	group := sub.durable
	if sub.queue != "" {
		group = sub.queue
	}
	ctx, span := tracing.Tracer().Start(ctx, pubsub.SpanSubject(subject)+" process", pubsub.ProcessSpanOptions(subject, group, delivered, header.Get(pubsub.HeaderMsgID))...)
	var err error
	defer func() {
		pubsub.FailSpan(span, err)
		span.End()
	}()

	msg := &memMessage{
		bus:          b,
		sub:          sub,
		data:         data,
		subject:      subject,
		header:       header,
		coalescedSeq: coalescedSeq,
		delivered:    delivered,
	}

	if progErr := msg.InProgress(); progErr != nil {
		log.Printf("[pubsub/memory] warning: initial in-progress failed: %v", progErr)
	}

	err = sub.handler(ctx, msg)

	msg.mu.Lock()
	settled := msg.settled
	msg.mu.Unlock()

	if settled {
		return
	}
	if err == nil {
		if ackErr := msg.Ack(); ackErr != nil {
			log.Printf("[pubsub/memory] warning: automatic ack failed: %v", ackErr)
		}
	} else {
		if nakErr := msg.NakWithDelay(0); nakErr != nil {
			log.Printf("[pubsub/memory] warning: automatic nak failed: %v", nakErr)
		}
	}
}

// Subscribe registers a pub/sub subscription.
func (b *MemoryBus) Subscribe(ctx context.Context, subject string, durable string, handler pubsub.Handler) (pubsub.Subscription, error) {
	return b.register("sub", &memSubscription{bus: b, subject: subject, durable: durable, handler: handler})
}

// SubscribeWithOptions registers a pub/sub subscription with optional consumer settings.
func (b *MemoryBus) SubscribeWithOptions(ctx context.Context, subject string, durable string, handler pubsub.Handler, _ pubsub.SubscribeOptions) (pubsub.Subscription, error) {
	return b.Subscribe(ctx, subject, durable, handler)
}

// register assigns sub an ID with the given prefix and adds it to the bus.
func (b *MemoryBus) register(idPrefix string, sub *memSubscription) (pubsub.Subscription, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errMemoryBusClosed
	}
	b.subCounter++
	sub.id = fmt.Sprintf("%s-%d", idPrefix, b.subCounter)
	b.subscribers = append(b.subscribers, sub)
	return sub, nil
}

// ConsumeQueue registers a competing-consumer work queue subscription.
func (b *MemoryBus) ConsumeQueue(ctx context.Context, subject string, queue string, handler pubsub.Handler) (pubsub.Subscription, error) {
	return b.register("queue-sub", &memSubscription{bus: b, subject: subject, queue: queue, handler: handler})
}

// EnsureCoreStreams records the 4 primary streams as registered.
func (b *MemoryBus) EnsureCoreStreams(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.streams[pubsub.StreamAerialEvents] = true
	b.streams[pubsub.StreamAerialJobs] = true
	b.streams[pubsub.StreamAerialCoalesced] = true
	b.streams[pubsub.StreamAerialTranscripts] = true
	return nil
}

// Close closes the memory bus and unregisters all subscribers.
func (b *MemoryBus) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.subscribers = nil
	return nil
}

// ConsumerStats returns the number of pending and in-flight messages for a consumer in MemoryBus.
func (*MemoryBus) ConsumerStats(ctx context.Context, stream, consumer string) (int64, int64, error) {
	return 0, 0, nil
}

func (b *MemoryBus) removeSubscription(target *memSubscription) {
	b.mu.Lock()
	defer b.mu.Unlock()
	filtered := b.subscribers[:0]
	for _, s := range b.subscribers {
		if s != target {
			filtered = append(filtered, s)
		}
	}
	b.subscribers = filtered
}

type memSubscription struct {
	id        string
	bus       *MemoryBus
	subject   string
	durable   string
	queue     string
	handler   pubsub.Handler
	unsubOnce sync.Once
}

func (s *memSubscription) Unsubscribe() error {
	s.unsubOnce.Do(func() {
		s.bus.removeSubscription(s)
	})
	return nil
}

type memMessage struct {
	bus          *MemoryBus
	sub          *memSubscription
	data         []byte
	subject      string
	header       nats.Header
	coalescedSeq uint64
	delivered    uint64
	mu           sync.Mutex
	settled      bool
}

func (m *memMessage) Data() []byte {
	return m.data
}

func (m *memMessage) Subject() string {
	return m.subject
}

func (m *memMessage) Header() nats.Header {
	if m.header == nil {
		m.header = nats.Header{}
	}
	return m.header
}

func (m *memMessage) NumDelivered() uint64 {
	return atomic.LoadUint64(&m.delivered)
}

func (m *memMessage) InProgress() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	// Check coalesced stream sequence
	if m.coalescedSeq > 0 {
		m.bus.mu.RLock()
		activeSeq := m.bus.coalescedSeq[m.subject]
		m.bus.mu.RUnlock()
		if activeSeq > m.coalescedSeq {
			return nats.ErrMsgNotFound
		}
	}
	return nil
}

func (m *memMessage) Ack() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.mu.Unlock()

	if m.coalescedSeq > 0 {
		m.bus.mu.RLock()
		activeSeq := m.bus.coalescedSeq[m.subject]
		m.bus.mu.RUnlock()
		if activeSeq > m.coalescedSeq {
			return nil // Benign no-op on superseded sequence
		}
	}
	return nil
}

func (m *memMessage) NakWithDelay(delay time.Duration) error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.mu.Unlock()

	// Redeliver immediately to test worker without sleep
	go func() {
		m.bus.dispatchToSub(m.sub, m.subject, m.data, m.header, m.coalescedSeq, atomic.AddUint64(&m.delivered, 1))
	}()
	return nil
}

func (m *memMessage) Term() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.mu.Unlock()
	return nil
}

func matchSubject(pattern, subject string) bool {
	if pattern == subject || pattern == ">" {
		return true
	}
	pTokens := strings.Split(pattern, ".")
	sTokens := strings.Split(subject, ".")
	for i := range pTokens {
		if pTokens[i] == ">" {
			return true
		}
		if i >= len(sTokens) {
			return false
		}
		if pTokens[i] != "*" && pTokens[i] != sTokens[i] {
			return false
		}
	}
	return len(pTokens) == len(sTokens)
}
