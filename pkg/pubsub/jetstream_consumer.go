package pubsub

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/samber/oops"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"github.com/azylman/aerial/pkg/tracing"
)

// errDurableRequired rejects ephemeral subscriptions: every consumer the bus
// creates is a named durable pull consumer.
var errDurableRequired = errors.New("pubsub: durable name required")

// Subscribe establishes a pub/sub fan-out subscription bound to the explicitly
// managed durable pull consumer named durable (see ensureDurableConsumer).
// Overlapping pods share it during rolling updates and no pod ever deletes it
// on Unsubscribe. An empty durable is rejected with errDurableRequired, unless
// subject is an ephemeral Core NATS subject (e.g. voice.stream.*).
func (b *JetStreamBus) Subscribe(ctx context.Context, subject string, durable string, handler Handler) (Subscription, error) {
	return b.SubscribeWithOptions(ctx, subject, durable, handler, SubscribeOptions{})
}

// SubscribeWithOptions establishes a pub/sub fan-out subscription bound to the
// explicitly managed durable pull consumer named durable, applying any non-zero
// SubscribeOptions (such as MaxAckPending).
func (b *JetStreamBus) SubscribeWithOptions(ctx context.Context, subject string, durable string, handler Handler, opts SubscribeOptions) (Subscription, error) {
	if durable == "" && isCoreSubject(subject) {
		return b.subscribeCore(ctx, subject, handler)
	}
	if durable == "" {
		return nil, oops.In(errDomain).With("subject", subject).Wrapf(errDurableRequired, "subscribe to %s", subject)
	}
	return b.bindDurable(ctx, subject, durable, handler, opts)
}

func (b *JetStreamBus) subscribeCore(subCtx context.Context, subject string, handler Handler) (Subscription, error) {
	if b == nil || b.nc == nil {
		return nil, oops.In(errDomain).With("subject", subject).Errorf("subscribe to %s: nats connection is nil", subject)
	}
	sub, err := b.nc.Subscribe(subject, func(m *nats.Msg) { b.dispatchCore(subCtx, m, handler) })
	if err != nil {
		return nil, oops.In(errDomain).With("subject", subject).Wrapf(err, "subscribe to %s", subject)
	}
	return sub, nil
}

func (*JetStreamBus) dispatchCore(subCtx context.Context, m *nats.Msg, handler Handler) {
	ctx := context.WithoutCancel(subCtx)
	msg := &coreMessage{raw: m}
	if h := msg.Header(); len(h) > 0 {
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(http.Header(h)))
	}
	ctx, span := tracing.Tracer().Start(ctx, SpanSubject(msg.Subject())+" process", ProcessSpanOptions(msg.Subject(), "", 1, msg.Header().Get(HeaderMsgID))...)
	var err error
	defer func() {
		FailSpan(span, err)
		span.End()
	}()
	err = handler(ctx, msg)
}

type coreMessage struct {
	raw *nats.Msg
}

func (m *coreMessage) Data() []byte    { return m.raw.Data }
func (m *coreMessage) Subject() string { return m.raw.Subject }

func (m *coreMessage) Header() nats.Header {
	if m.raw.Header != nil {
		return m.raw.Header
	}
	return nats.Header{}
}

func (*coreMessage) NumDelivered() uint64             { return 1 }
func (*coreMessage) Ack() error                       { return nil }
func (*coreMessage) NakWithDelay(time.Duration) error { return nil }
func (*coreMessage) Term() error                      { return nil }
func (*coreMessage) InProgress() error                { return nil }

// ConsumeQueue establishes a competing-consumer work queue subscription bound
// to the explicitly managed durable consumer named queue.
func (b *JetStreamBus) ConsumeQueue(ctx context.Context, subject string, queue string, handler Handler) (Subscription, error) {
	if queue == "" {
		return nil, oops.In(errDomain).With("subject", subject).Errorf("queue subscribe to %s: queue name is required", subject)
	}
	return b.bindDurable(ctx, subject, queue, handler, SubscribeOptions{})
}

// pullBatch is the most messages one subscription asks the server for at a
// time. Handlers run serially, so any prefetch above 1 parks messages
// client-side with their AckWait already running: they get redelivered while
// they wait and replay after they already succeeded, which is the bug pull
// consumers exist to remove. There is deliberately no per-consumer size option.
const pullBatch = 1

// defaultPullHeartbeat is the idle heartbeat the server sends while a pull
// request waits. A pull sent to a consumer that vanished while its handler was
// busy gets no reply at all, so two missed heartbeats are the only signal that
// recovery is needed. The nats.go default (half the 30s pull expiry) would
// leave such a subscription silent for 30s.
const defaultPullHeartbeat = 5 * time.Second

// pullOptions returns the options for every message iterator the bus opens.
func (b *JetStreamBus) pullOptions() []jetstream.PullMessagesOpt {
	return []jetstream.PullMessagesOpt{jetstream.PullMaxMessages(pullBatch), jetstream.PullHeartbeat(b.pullHeartbeat)}
}

// bindDurable ensures the durable pull consumer exists, opens a message
// iterator on it and starts the subscription's consume loop.
func (b *JetStreamBus) bindDurable(ctx context.Context, subject, durable string, handler Handler, opts SubscribeOptions) (Subscription, error) {
	if b.jet == nil {
		return nil, oops.In(errDomain).With("subject", subject).Errorf("subscribe to %s: jetstream handle is nil", subject)
	}
	stream, cons, err := b.ensureDurableConsumer(ctx, subject, durable, opts)
	if err != nil {
		return nil, err
	}
	iter, err := cons.Messages(b.pullOptions()...)
	if err != nil {
		return nil, oops.In(errDomain).With("stream", stream.CachedInfo().Config.Name).With("durable", durable).Wrapf(err, "consume %s/%s", stream.CachedInfo().Config.Name, durable)
	}
	sub := &jsSubscription{
		bus:     b,
		stream:  stream,
		subject: subject,
		durable: durable,
		opts:    opts,
		handler: handler,
		iter:    iter,
		cursor:  newResumeCursor(cons.CachedInfo().AckFloor.Stream + 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	go sub.run(ctx)
	return sub, nil
}

// durableAckWait is the redelivery timeout for all consumers created by the bus.
const durableAckWait = 30 * time.Second

// durableConsumerConfig returns the desired pull consumer config for durable.
func durableConsumerConfig(subject, durable string, opts SubscribeOptions) jetstream.ConsumerConfig {
	cfg := jetstream.ConsumerConfig{
		Durable:       durable,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       durableAckWait,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	}
	if opts.MaxAckPending > 0 {
		cfg.MaxAckPending = opts.MaxAckPending
	}
	return cfg
}

// durableCompatible reports whether an existing consumer can be consumed
// as-is: a pull consumer (no deliver subject) filtering subject.
func durableCompatible(cfg jetstream.ConsumerConfig, subject string) bool {
	return cfg.DeliverSubject == "" && cfg.FilterSubject == subject
}

// isConsumerExists reports whether CreateConsumer lost a creation race.
func isConsumerExists(err error) bool {
	if errors.Is(err, jetstream.ErrConsumerExists) || errors.Is(err, jetstream.ErrConsumerNameAlreadyInUse) {
		return true
	}
	var apiErr *jetstream.APIError
	return errors.As(err, &apiErr) &&
		(apiErr.ErrorCode == jetstream.JSErrCodeConsumerAlreadyExists ||
			apiErr.ErrorCode == jetstream.JSErrCodeConsumerNameExists ||
			apiErr.ErrorCode == jetstream.JSErrCodeConsumerExists)
}

// readConsumer returns the info of the pull consumer durable on stream plus a
// handle to it.
func readConsumer(ctx context.Context, stream jetstream.Stream, durable string) (*jetstream.ConsumerInfo, jetstream.Consumer, error) {
	cons, err := stream.Consumer(ctx, durable)
	if err != nil {
		return nil, nil, err
	}
	return cons.CachedInfo(), cons, nil
}

// applyMaxAckPending updates cons in-place when opts specifies a positive
// MaxAckPending that differs from info.Config.MaxAckPending.
func applyMaxAckPending(ctx context.Context, stream jetstream.Stream, name, durable string, info *jetstream.ConsumerInfo, cons jetstream.Consumer, opts SubscribeOptions) (jetstream.Consumer, error) {
	if opts.MaxAckPending <= 0 || info.Config.MaxAckPending == opts.MaxAckPending {
		return cons, nil
	}
	updatedCfg := info.Config
	updatedCfg.MaxAckPending = opts.MaxAckPending
	updated, err := stream.UpdateConsumer(ctx, updatedCfg)
	if err != nil {
		return nil, oops.In(errDomain).With("stream", name).With("durable", durable).Wrapf(err, "update consumer %s/%s", name, durable)
	}
	return updated, nil
}

// ensureDurableConsumer makes sure a durable pull consumer filtering subject
// exists and returns its stream and a handle to it. A compatible consumer is
// left untouched unless opts.MaxAckPending > 0 differs from its current
// MaxAckPending, in which case it is updated in-place via UpdateConsumer. One
// with a different filter is deleted and recreated starting right after its ack
// floor: a consumer's filter cannot be changed in place. Nothing at or below
// the floor is redelivered and no unacked message is skipped. On WorkQueue
// streams acked messages are already gone; on limits streams messages acked out
// of order above the floor may be redelivered, so delivery stays at-least-once
// and handlers must be idempotent. A durable held by a push consumer fails with
// the server's not-a-pull-consumer error.
//
// This startup filter change is the only place the bus ever deletes a
// consumer; subscription recovery never does (see jsSubscription.recover).
//
// Concurrent recreations are tolerated but not serialized: JetStream has no
// conditional delete, so two pods that both read the old consumer may each
// delete and recreate it. On a lost creation race the winner is re-read and
// bound only if compatible; the cost is redelivery of messages acked in that
// window, which the at-least-once contract above already requires handlers to
// absorb.
func (b *JetStreamBus) ensureDurableConsumer(ctx context.Context, subject, durable string, opts SubscribeOptions) (jetstream.Stream, jetstream.Consumer, error) {
	name, err := b.jet.StreamNameBySubject(ctx, subject)
	var stream jetstream.Stream
	if err == nil {
		stream, err = b.jet.Stream(ctx, name)
	}
	if err != nil {
		return nil, nil, oops.In(errDomain).With("subject", subject).Wrapf(err, "resolve stream for %s", subject)
	}
	desired := durableConsumerConfig(subject, durable, opts)

	info, cons, err := readConsumer(ctx, stream, durable)
	switch {
	case err == nil && durableCompatible(info.Config, subject):
		updated, updateErr := applyMaxAckPending(ctx, stream, name, durable, info, cons, opts)
		if updateErr != nil {
			return nil, nil, updateErr
		}
		return stream, updated, nil
	case err == nil:
		resumeAt(&desired, stream, info.AckFloor.Stream+1)
		log.Printf("[pubsub] recreating consumer %s/%s (filter %q) for filter %q, resuming at stream seq %d",
			name, durable, info.Config.FilterSubject, subject, desired.OptStartSeq)
		if deleteErr := stream.DeleteConsumer(ctx, durable); deleteErr != nil && !errors.Is(deleteErr, jetstream.ErrConsumerNotFound) {
			return nil, nil, oops.In(errDomain).With("stream", name).With("durable", durable).Wrapf(deleteErr, "delete incompatible consumer %s/%s", name, durable)
		}
	case !errors.Is(err, jetstream.ErrConsumerNotFound):
		return nil, nil, oops.In(errDomain).With("stream", name).With("durable", durable).Wrapf(err, "consumer info %s/%s", name, durable)
	}

	cons, err = stream.CreateConsumer(ctx, desired)
	if err == nil {
		return stream, cons, nil
	}
	if !isConsumerExists(err) {
		return nil, nil, oops.In(errDomain).With("stream", name).With("durable", durable).Wrapf(err, "add consumer %s/%s", name, durable)
	}
	// Another pod created it first; bind only if it is compatible.
	info, cons, err = readConsumer(ctx, stream, durable)
	if err != nil {
		return nil, nil, oops.In(errDomain).With("stream", name).With("durable", durable).Wrapf(err, "consumer info %s/%s after create race", name, durable)
	}
	if !durableCompatible(info.Config, subject) {
		return nil, nil, oops.In(errDomain).With("stream", name).With("durable", durable).Errorf("consumer %s/%s was concurrently created with an incompatible config", name, durable)
	}
	updated, updateErr := applyMaxAckPending(ctx, stream, name, durable, info, cons, opts)
	if updateErr != nil {
		return nil, nil, updateErr
	}
	return stream, updated, nil
}

// resumeAt points cfg at stream sequence seq. WorkQueue streams reject any
// deliver policy but "all", and need none: they hold only unacked messages, so
// DeliverAll already resumes exactly where the old consumer left off.
func resumeAt(cfg *jetstream.ConsumerConfig, stream jetstream.Stream, seq uint64) {
	if info := stream.CachedInfo(); info != nil && info.Config.Retention == jetstream.WorkQueuePolicy {
		return
	}
	cfg.DeliverPolicy = jetstream.DeliverByStartSequencePolicy
	cfg.OptStartSeq = seq
}

// resumeCursor tracks the stream sequence a recreated consumer must start at
// so that no handled message replays and no unhandled one is skipped.
type resumeCursor struct {
	next  uint64
	naked map[uint64]struct{}
}

func newResumeCursor(next uint64) *resumeCursor {
	return &resumeCursor{next: next, naked: map[uint64]struct{}{}}
}

// settle records that the message at stream sequence seq settled. A naked
// message still needs a redelivery, so it pins the start sequence until it
// settles any other way.
func (c *resumeCursor) settle(seq uint64, naked bool) {
	if naked {
		c.naked[seq] = struct{}{}
	} else {
		delete(c.naked, seq)
	}
	c.next = max(c.next, seq+1)
}

// start returns the stream sequence a recreated consumer starts at.
func (c *resumeCursor) start() uint64 {
	start := c.next
	for seq := range c.naked {
		start = min(start, seq)
	}
	return start
}

// defaultUnsubscribeDrainTimeout bounds how long Unsubscribe waits for an
// in-flight handler to finish and settle its message.
const defaultUnsubscribeDrainTimeout = 10 * time.Second

// jsSubscription is one durable pull subscription. A single goroutine (run)
// asks for one message, dispatches it, and only then asks for the next, so no
// message ever waits client-side with its AckWait running while the handler
// is busy.
//
// Known leftover: after a NATS reconnect, nats.go issues a fresh pull request
// even though the one parked on the server before the disconnect may still be
// live, so at most one extra message can wait client-side briefly. A
// redelivery needs yet another pull, so a duplicate handler run stays
// unlikely.
type jsSubscription struct {
	bus     *JetStreamBus
	stream  jetstream.Stream
	subject string
	durable string
	opts    SubscribeOptions
	handler Handler
	cursor  *resumeCursor // owned by run

	mu           sync.Mutex
	iter         jetstream.MessagesContext
	stop         chan struct{}
	stopOnce     sync.Once
	done         chan struct{}
	drainTimeout time.Duration
}

// Unsubscribe stops fetching and stops the recovery loop. No new message is
// fetched after it returns; any in-flight handler is drained up to drainTimeout
// (defaulting to 10s) so it can finish and settle its message. The durable
// consumer is never deleted.
func (s *jsSubscription) Unsubscribe() error {
	if s.stop == nil {
		return nil
	}
	s.stopOnce.Do(func() {
		s.mu.Lock()
		close(s.stop)
		if s.iter != nil {
			s.iter.Stop()
		}
		s.mu.Unlock()
	})
	if s.done == nil {
		return nil
	}
	timeout := s.drainTimeout
	if timeout <= 0 {
		timeout = defaultUnsubscribeDrainTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
	}
	return nil
}

func (s *jsSubscription) stopped() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

func (s *jsSubscription) currentIter() jetstream.MessagesContext {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.iter
}

// run is the subscription's consume loop: fetch one message, dispatch it,
// record its settlement, repeat. Next errors trigger recover. ctx is the
// subscriber's context; deliveries keep its values but not its cancellation.
func (s *jsSubscription) run(ctx context.Context) {
	defer close(s.done)
	for {
		iter := s.currentIter()
		msg, err := iter.Next()
		if err != nil {
			iter.Stop()
			if s.stopped() || s.bus.nc.IsClosed() {
				return
			}
			if !s.recover(ctx, err) {
				return
			}
			continue
		}
		wrapped := s.bus.dispatch(ctx, msg, s.durable, s.handler)
		if wrapped.meta != nil {
			s.cursor.settle(wrapped.meta.Sequence.Stream, wrapped.wasNaked())
		}
	}
}

// recoveryBackoffCap bounds the wait between recovery probes.
const recoveryBackoffCap = 30 * time.Second

// recover restores consumption after the iterator failed with cause. It
// probes the durable on a capped backoff until it can consume again:
//   - a pull consumer with our filter: open a new iterator;
//   - not found twice in a row (one backoff step apart): recreate it as a pull
//     consumer at the resume cursor, never DeliverAll;
//   - a different filter (an old or reverted pod owns it): never delete it;
//     keep backing off until this subscription consumes again, so a revert
//     converges instead of fighting.
//
// It returns false when the subscription was stopped.
func (s *jsSubscription) recover(subCtx context.Context, cause error) bool {
	ctx := context.WithoutCancel(subCtx)
	name := s.stream.CachedInfo().Config.Name
	log.Printf("[pubsub] consumer %s/%s stopped delivering (%v); recovering", name, s.durable, cause)
	missing := false
	for attempt := uint64(1); ; attempt++ {
		info, cons, err := readConsumer(ctx, s.stream, s.durable)
		switch {
		case err == nil && durableCompatible(info.Config, s.subject):
			updated, updateErr := applyMaxAckPending(ctx, s.stream, name, s.durable, info, cons, s.opts)
			if updateErr != nil {
				log.Printf("[pubsub] warning: updating consumer %s/%s: %v", name, s.durable, updateErr)
				missing = false
				break
			}
			if s.restart(updated) {
				log.Printf("[pubsub] consumer %s/%s consuming again", name, s.durable)
				return true
			}
		case err == nil:
			log.Printf("[pubsub] ERROR: consumer %s/%s is held by a consumer with filter %q; not deleting it, retrying",
				name, s.durable, info.Config.FilterSubject)
			missing = false
		case errors.Is(err, jetstream.ErrConsumerNotFound) && missing:
			s.recreate(ctx, name)
			missing = false
			continue
		case errors.Is(err, jetstream.ErrConsumerNotFound):
			missing = true
		default:
			log.Printf("[pubsub] warning: probing consumer %s/%s: %v", name, s.durable, err)
			missing = false
		}
		if !s.wait(NakBackoff(attempt, recoveryBackoffCap)) {
			return false
		}
	}
}

// recreate creates the missing durable as a pull consumer at the resume
// cursor. A creation race is resolved by the next probe.
func (s *jsSubscription) recreate(ctx context.Context, name string) {
	cfg := durableConsumerConfig(s.subject, s.durable, s.opts)
	resumeAt(&cfg, s.stream, s.cursor.start())
	log.Printf("[pubsub] recreating missing consumer %s/%s as pull, resuming at stream seq %d", name, s.durable, cfg.OptStartSeq)
	if _, err := s.stream.CreateConsumer(ctx, cfg); err != nil && !isConsumerExists(err) {
		log.Printf("[pubsub] warning: recreating consumer %s/%s: %v", name, s.durable, err)
	}
}

// restart installs a fresh iterator on cons unless the subscription stopped.
func (s *jsSubscription) restart(cons jetstream.Consumer) bool {
	iter, err := cons.Messages(s.bus.pullOptions()...)
	if err != nil {
		log.Printf("[pubsub] warning: reopening consumer %s: %v", s.durable, err)
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped() {
		iter.Stop()
		return false
	}
	s.iter = iter
	return true
}

// wait blocks for d or until the subscription stops; it reports whether the
// subscription is still running.
func (s *jsSubscription) wait(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-s.stop:
		return false
	case <-timer.C:
		return true
	}
}

// dispatch runs handler for m and returns the settled message. Deliveries keep the
// subscriber's context values but not its cancellation (a delivery is settled by ack/nak,
// not by the subscribe call's lifetime); the publisher's trace arrives through m's headers
// and parents a messaging process span that covers the handler and the settlement decision.
// group is the durable or queue name.
func (b *JetStreamBus) dispatch(subCtx context.Context, m jetstream.Msg, group string, handler Handler) *jsMessage {
	ctx := context.WithoutCancel(subCtx)
	if h := m.Headers(); h != nil {
		ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(http.Header(h)))
	}

	meta, err := m.Metadata()
	wrapped := &jsMessage{
		raw: m,
		bus: b,
	}
	if err == nil {
		wrapped.meta = meta
	}

	ctx, span := tracing.Tracer().Start(ctx, SpanSubject(m.Subject())+" process", ProcessSpanOptions(m.Subject(), group, wrapped.NumDelivered(), m.Headers().Get(HeaderMsgID))...)
	var handlerErr error
	defer func() {
		FailSpan(span, handlerErr)
		span.End()
	}()

	stopTicker := make(chan struct{})
	doneTicker := make(chan struct{})
	interval := b.heartbeatInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	go func() {
		defer close(doneTicker)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopTicker:
				return
			case <-ticker.C:
				if progErr := wrapped.InProgress(); progErr != nil {
					log.Printf("[pubsub] warning: background heartbeat failed: %v", progErr)
				}
			}
		}
	}()

	err = handler(ctx, wrapped)
	handlerErr = err
	close(stopTicker)
	<-doneTicker

	wrapped.mu.Lock()
	settled := wrapped.settled
	wrapped.mu.Unlock()

	if settled {
		return wrapped
	}
	if err == nil {
		if ackErr := wrapped.Ack(); ackErr != nil {
			log.Printf("[pubsub] warning: automatic ack failed: %v", ackErr)
		}
	} else {
		if nakErr := wrapped.NakWithDelay(1 * time.Second); nakErr != nil {
			log.Printf("[pubsub] warning: automatic nak failed: %v", nakErr)
		}
	}
	return wrapped
}

type jsMessage struct {
	raw     jetstream.Msg
	bus     Bus
	mu      sync.Mutex
	settled bool
	naked   bool
	meta    *jetstream.MsgMetadata
	header  nats.Header // stands in for a missing raw header
}

func (m *jsMessage) Data() []byte {
	return m.raw.Data()
}

func (m *jsMessage) Subject() string {
	return m.raw.Subject()
}

func (m *jsMessage) Header() nats.Header {
	if h := m.raw.Headers(); h != nil {
		return h
	}
	if m.header == nil {
		m.header = nats.Header{}
	}
	return m.header
}

func (m *jsMessage) NumDelivered() uint64 {
	if m.meta != nil {
		return m.meta.NumDelivered
	}
	meta, err := m.raw.Metadata()
	if err == nil && meta != nil {
		m.meta = meta
		return meta.NumDelivered
	}
	return 1
}

// wasNaked reports whether the message settled with a nak.
func (m *jsMessage) wasNaked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.naked
}

func (m *jsMessage) InProgress() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	err := m.raw.InProgress()
	if isMessageNotFoundError(err) {
		return nil
	}
	return err
}

func (m *jsMessage) Ack() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.mu.Unlock()

	err := m.raw.Ack()
	if isMessageNotFoundError(err) {
		return nil
	}
	return err
}

func (m *jsMessage) NakWithDelay(delay time.Duration) error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.naked = true
	m.mu.Unlock()

	err := m.raw.NakWithDelay(delay)
	if isMessageNotFoundError(err) {
		return nil
	}
	return err
}

func (m *jsMessage) Term() error {
	m.mu.Lock()
	if m.settled {
		m.mu.Unlock()
		return nil
	}
	m.settled = true
	m.mu.Unlock()

	err := m.raw.Term()
	if isMessageNotFoundError(err) {
		return nil
	}
	return err
}
