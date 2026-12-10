package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/server"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/ticker"
	"github.com/azylman/aerial/services/haro/internal/tools"
)

const errDomain = "haro.main"

// RunApp bootstraps the scheduler MCP HTTP server with graceful shutdown.
var (
	newBusFn = func(ctx context.Context, url string) (pubsub.Bus, error) {
		return pubsub.NewJetStreamBus(ctx, url)
	}
)

func initHaroJetStream(ctx context.Context, srv *server.Server, database *sql.DB, natsURL string, restateIngressURL ...string) pubsub.Bus {
	return initHaroJetStreamWithFactory(ctx, srv, database, natsURL, newBusFn, restateIngressURL...)
}

func initHaroJetStreamWithFactory(ctx context.Context, srv *server.Server, database *sql.DB, natsURL string, factory func(ctx context.Context, url string) (pubsub.Bus, error), restateIngressURL ...string) pubsub.Bus {
	natsURL = strings.TrimSpace(natsURL)
	if natsURL == "" {
		return nil
	}
	b, err := factory(ctx, natsURL)
	if err != nil {
		log.Printf("[Haro] warning: failed to connect to nats at %s: %v", natsURL, err)
		return nil
	}
	if err := pubsub.EnsureCoreStreams(ctx, b); err != nil {
		log.Printf("[Haro] warning: failed to ensure core streams: %v", err)
	}
	if _, err := b.ConsumeQueue(ctx, "aerial.dispatch.*", "haro-dispatch", func(msgCtx context.Context, msg pubsub.Message) error {
		return ticker.HandleDispatchOutcome(msgCtx, database, msg)
	}); err != nil {
		log.Printf("[Haro] warning: failed to subscribe haro-dispatch: %v", err)
	} else {
		log.Println("[Haro] Subscribed haro-dispatch queue consumer to aerial.dispatch.*")
	}
	if _, err := b.ConsumeQueue(ctx, pubsub.SubjectHaroOneShotJob, "haro-oneshot", func(msgCtx context.Context, msg pubsub.Message) error {
		return server.HandleOneShotJob(msgCtx, srv, database, msg)
	}); err != nil {
		log.Printf("[Haro] warning: failed to subscribe haro-oneshot: %v", err)
	} else {
		log.Println("[Haro] Subscribed haro-oneshot queue consumer to " + pubsub.SubjectHaroOneShotJob)
	}
	var ingressURL string
	if len(restateIngressURL) > 0 {
		ingressURL = strings.TrimSpace(restateIngressURL[0])
	}
	if _, err := b.Subscribe(ctx, "aerial.events.>", "haro-events", func(msgCtx context.Context, msg pubsub.Message) error {
		var ev pubsub.ExternalEvent
		if unmarshalErr := json.Unmarshal(msg.Data(), &ev); unmarshalErr != nil {
			log.Printf("[Haro] warning: failed to unmarshal external event: %v", unmarshalErr)
			return nil
		}
		if handleErr := ticker.HandleExternalEvent(msgCtx, database, ingressURL, ev); handleErr != nil {
			if msg.NumDelivered() < 5 {
				return handleErr
			}
			log.Printf("[Haro] dropping external event %s after %d delivery attempts: %v", ev.EventID, msg.NumDelivered(), handleErr)
			return nil
		}
		return nil
	}); err != nil {
		log.Printf("[Haro] warning: failed to subscribe haro-events: %v", err)
	} else {
		log.Println("[Haro] Subscribed haro-events durable consumer to aerial.events.>")
	}
	return b
}

func RunApp(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		return oops.In(errDomain).Errorf("app: config cannot be nil")
	}
	config.RegisterConfigTokens(cfg)
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		return oops.In(errDomain).Errorf("app: port cannot be empty")
	}
	eriURL := strings.TrimSpace(cfg.EriURL)
	if eriURL == "" {
		return oops.In(errDomain).Errorf("app: eri URL cannot be empty")
	}

	database, err := store.OpenDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer httpkit.CloseWarn(database, "database on shutdown")

	if syncErr := store.SyncLegacyHeartbeats(ctx, database); syncErr != nil {
		log.Printf("[Haro] warning: failed to sync legacy heartbeats into cron_schedules: %v", syncErr)
	}

	errChan := make(chan error, 2)

	// Invariant: ticker goroutine must be bound to a child context and strictly
	// awaited on all exit paths before closing the database to prevent goroutine leaks
	// and use-after-close on database shutdown.
	dispatcher := dispatch.NewHTTPPromptDispatcher(cfg.EriURL, cfg.RestateIngressURL, cfg.AgentName)
	tickerCtx, tickerCancel := context.WithCancel(ctx)
	var tickerWg sync.WaitGroup
	tickerWg.Go(func() {
		t := ticker.NewTicker(database, dispatcher)
		t.SetRestateConfig(cfg.RestatePort, cfg.RestateIngressURL, cfg.RestateAdminURL, cfg.RestateAdvertiseURL)
		if tErr := t.Start(tickerCtx); tErr != nil && !errors.Is(tErr, context.Canceled) {
			errChan <- tErr
		}
	})
	defer func() {
		tickerCancel()
		tickerWg.Wait()
	}()

	toolHandler := tools.NewToolHandler(cfg, database)
	srv := server.NewServer(toolHandler, dispatcher)

	bus := initHaroJetStream(ctx, srv, database, cfg.NATSURL, cfg.RestateIngressURL)
	defer func() {
		if bus != nil {
			if closeErr := bus.Close(); closeErr != nil {
				log.Printf("[Haro] bus close error: %v", closeErr)
			}
		}
	}()

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Scheduler MCP Server listening on port %s (db: %s)", port, pgutil.RedactDSN(cfg.DatabaseURL))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errChan <- err
		}
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errChan:
	}

	log.Println("Shutting down Scheduler MCP server gracefully...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
		if runErr == nil {
			return err
		}
	}
	log.Println("Scheduler MCP server stopped cleanly")
	return runErr
}

var (
	configPath = config.DefaultConfigPath
	runAppFn   = RunApp
	exitFn     = log.Fatalf
)

func main() {
	httpkit.RunService(httpkit.ServiceSpec[*config.Config]{
		Name:              "haro",
		ConfigPath:        config.ResolveConfigPath(configPath),
		TracingConfigPath: tracing.DefaultConfigPath,
		Load:              config.LoadConfig,
		Run:               runAppFn,
		Exit:              exitFn,
	})
}
