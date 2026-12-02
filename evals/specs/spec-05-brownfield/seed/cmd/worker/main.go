package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/dockyard/internal/dispatch"
	"example.com/dockyard/internal/events"
	"example.com/dockyard/internal/store"
)

var dispatchMu sync.Mutex

func main() {
	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	st := store.New(pool)
	if err := st.EnsureSchema(ctx); err != nil {
		log.Fatalf("ensure schema: %v", err)
	}

	nc, err := nats.Connect(natsURL)
	if err != nil {
		log.Fatalf("connect nats: %v", err)
	}
	defer nc.Close()

	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatalf("init jetstream: %v", err)
	}
	if err := events.EnsureStream(ctx, js); err != nil {
		log.Fatalf("ensure stream: %v", err)
	}

	cons, err := js.CreateOrUpdateConsumer(ctx, events.StreamName, jetstream.ConsumerConfig{
		Durable:       "dockyard-worker",
		AckPolicy:     jetstream.AckExplicitPolicy,
		FilterSubject: events.SubjectPattern,
	})
	if err != nil {
		log.Fatalf("create consumer: %v", err)
	}

	disp := dispatch.New()
	log.Printf("dockyard worker started")

	for {
		batch, err := cons.Fetch(1, jetstream.FetchMaxWait(2*time.Second))
		if err != nil {
			continue
		}
		for msg := range batch.Messages() {
			handleMessage(ctx, st, disp, msg)
		}
	}
}

func handleMessage(ctx context.Context, st *store.Store, disp *dispatch.Dispatcher, msg jetstream.Msg) {
	dispatchMu.Lock()
	defer dispatchMu.Unlock()

	var evt events.OrderEvent
	if err := json.Unmarshal(msg.Data(), &evt); err != nil {
		log.Printf("unmarshal event: %v", err)
		_ = msg.Nak()
		return
	}

	switch evt.EventType {
	case events.EventTypeCreated:
		order, err := st.GetOrder(ctx, evt.OrderID)
		if err != nil {
			log.Printf("get order %s: %v", evt.OrderID, err)
			_ = msg.Nak()
			return
		}
		if err := st.MarkProcessing(ctx, order.ID); err != nil {
			log.Printf("mark processing %s: %v", order.ID, err)
			_ = msg.Nak()
			return
		}
		if err := disp.Send(ctx, order); err != nil {
			log.Printf("dispatch order %s: %v", order.ID, err)
			_ = msg.Nak()
			return
		}
		if err := st.MarkFulfilled(ctx, order.ID); err != nil {
			log.Printf("mark fulfilled %s: %v", order.ID, err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()

	case events.EventTypeFulfilled:
		if err := st.MarkFulfilled(ctx, evt.OrderID); err != nil {
			log.Printf("mark fulfilled %s: %v", evt.OrderID, err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()

	default:
		_ = msg.Ack()
	}
}
