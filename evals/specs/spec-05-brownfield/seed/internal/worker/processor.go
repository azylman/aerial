package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/dockyard/internal/dispatch"
	"example.com/dockyard/internal/events"
	"example.com/dockyard/internal/store"
)

// DefaultConcurrency is the default number of concurrent worker slots.
const DefaultConcurrency = 2

// OrderStore defines the persistence operations used by Processor.
type OrderStore interface {
	GetOrder(ctx context.Context, id string) (store.Order, error)
	MarkProcessing(ctx context.Context, id string) error
	MarkFulfilled(ctx context.Context, id string) error
	MarkFailed(ctx context.Context, id string) error
}

// LeaseManager coordinates order processing leases.
type LeaseManager interface {
	Claim(ctx context.Context, orderID string) (bool, error)
	Release(ctx context.Context, orderID string) error
}

// WebhookDispatcher sends fulfillment webhooks for orders.
type WebhookDispatcher interface {
	Send(ctx context.Context, order store.Order) error
}

// Processor consumes ORDER_EVENTS messages and dispatches fulfillment webhooks.
type Processor struct {
	store       OrderStore
	leases      LeaseManager
	dispatcher  WebhookDispatcher
	concurrency int
	batchMu     sync.Mutex
}

// NewProcessor constructs a Processor with the given dependencies.
func NewProcessor(st OrderStore, leases LeaseManager, disp WebhookDispatcher, concurrency int) *Processor {
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	return &Processor{
		store:       st,
		leases:      leases,
		dispatcher:  disp,
		concurrency: concurrency,
	}
}

// Run fetches batches from cons and dispatches them until ctx is cancelled.
func (p *Processor) Run(ctx context.Context, cons jetstream.Consumer) {
	sem := make(chan struct{}, p.concurrency)
	for {
		if ctx.Err() != nil {
			return
		}
		batch, err := cons.Fetch(p.concurrency, jetstream.FetchMaxWait(2*time.Second))
		if err != nil {
			continue
		}
		var wg sync.WaitGroup
		for msg := range batch.Messages() {
			sem <- struct{}{}
			wg.Add(1)
			go func(m jetstream.Msg) {
				defer func() {
					<-sem
					wg.Done()
				}()
				p.HandleMessage(ctx, m)
			}(msg)
		}
		wg.Wait()
	}
}

// HandleMessage processes a single JetStream order event.
func (p *Processor) HandleMessage(ctx context.Context, msg jetstream.Msg) {
	p.batchMu.Lock()
	defer p.batchMu.Unlock()

	var evt events.OrderEvent
	if err := json.Unmarshal(msg.Data(), &evt); err != nil {
		log.Printf("unmarshal event: %v", err)
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}
	if evt.OrderID == "" || evt.EventType == "" {
		log.Printf("invalid event envelope: missing order_id or event_type")
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}

	switch evt.EventType {
	case events.EventTypeCreated:
		p.handleOrderCreated(ctx, evt, msg)
	case events.EventTypeFulfilled:
		if err := p.store.MarkFulfilled(ctx, evt.OrderID); err != nil {
			log.Printf("mark fulfilled %s: %v", evt.OrderID, err)
			_ = msg.NakWithDelay(500 * time.Millisecond)
			return
		}
		_ = msg.Ack()
	default:
		_ = msg.Ack()
	}
}

func (p *Processor) handleOrderCreated(ctx context.Context, evt events.OrderEvent, msg jetstream.Msg) {
	order, err := p.store.GetOrder(ctx, evt.OrderID)
	if err != nil {
		log.Printf("get order %s: %v", evt.OrderID, err)
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}
	if store.IsTerminal(order.Status) {
		_ = msg.Ack()
		return
	}

	if p.leases != nil {
		claimed, err := p.leases.Claim(ctx, order.ID)
		if err != nil {
			log.Printf("claim lease %s: %v", order.ID, err)
			_ = msg.NakWithDelay(500 * time.Millisecond)
			return
		}
		if !claimed {
			_ = msg.NakWithDelay(time.Second)
			return
		}
		defer func() {
			_ = p.leases.Release(ctx, order.ID)
		}()
	} else if err := p.store.MarkProcessing(ctx, order.ID); err != nil {
		log.Printf("mark processing %s: %v", order.ID, err)
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}

	err = p.dispatcher.Send(ctx, order)
	if errors.Is(err, dispatch.ErrPermanentFailure) {
		if markErr := p.store.MarkFailed(ctx, order.ID); markErr != nil {
			log.Printf("mark failed %s: %v", order.ID, markErr)
			_ = msg.NakWithDelay(500 * time.Millisecond)
			return
		}
		_ = msg.Ack()
		return
	}
	if err != nil {
		log.Printf("dispatch order %s: %v", order.ID, err)
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}

	if err := p.store.MarkFulfilled(ctx, order.ID); err != nil {
		log.Printf("mark fulfilled %s: %v", order.ID, err)
		_ = msg.NakWithDelay(500 * time.Millisecond)
		return
	}
	_ = msg.Ack()
}
