package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/dockyard/internal/dispatch"
	"example.com/dockyard/internal/events"
	"example.com/dockyard/internal/lease"
	"example.com/dockyard/internal/store"
	"example.com/dockyard/internal/worker"
)

func main() {
	dbURL := os.Getenv("DATABASE_URL")
	natsURL := os.Getenv("NATS_URL")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		cancel()
	}()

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

	holderID := "worker-" + uuid.NewString()[:8]
	leaseMgr := lease.NewManager(pool, holderID, lease.DefaultTTL)
	disp := dispatch.New()
	proc := worker.NewProcessor(st, leaseMgr, disp, worker.DefaultConcurrency)

	log.Printf("dockyard worker %s started", holderID)
	proc.Run(ctx, cons)
}
