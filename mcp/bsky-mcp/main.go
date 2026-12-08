package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/config"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/mcpserver"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/poller"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pubsub"
)

const (
	errDomain         = "bsky-mcp.main"
	defaultConfigPath = "/etc/bsky-mcp/config.yaml"
)

type eventBus interface {
	poller.EventPublisher
	Close() error
}

type busDialer func(ctx context.Context, natsURL string, getenv func(string) string, logger *slog.Logger) (eventBus, func() bool, error)

func buildNATSOptions(natsURL string, getenv func(string) string, logger *slog.Logger) []nats.Option {
	opts := []nats.Option{
		nats.MaxReconnects(-1),
		nats.ReconnectWait(time.Second),
		nats.RetryOnFailedConnect(true),
		nats.IgnoreAuthErrorAbort(),
		nats.ClosedHandler(func(nc *nats.Conn) {
			if logger != nil {
				logger.Error("bsky-mcp nats connection permanently closed", "error", nc.LastError())
			}
		}),
	}
	if getenv != nil && !strings.Contains(natsURL, "@") {
		user := strings.TrimSpace(getenv("NATS_USER"))
		pass := strings.TrimSpace(getenv("NATS_PASSWORD"))
		if user != "" && pass != "" {
			opts = append(opts, nats.UserInfo(user, pass))
		}
	}
	return opts
}

func defaultBusDialer(_ context.Context, natsURL string, getenv func(string) string, logger *slog.Logger) (eventBus, func() bool, error) {
	nc, err := nats.Connect(natsURL, buildNATSOptions(natsURL, getenv, logger)...)
	if err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "connect nats")
	}
	bus, err := pubsub.NewJetStreamBusFromConn(nc)
	if err != nil {
		nc.Close()
		return nil, nil, oops.In(errDomain).Wrapf(err, "init jetstream")
	}
	return bus, nc.IsConnected, nil
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write([]byte(body)); err != nil {
		slog.Debug("bsky-mcp http write failed", "error", err)
	}
}

func buildMux(cfg *config.Config, clients map[string]*atproto.Client, isReady func() bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, `{"status":"ok"}`)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if isReady != nil && !isReady() {
			writeJSON(w, http.StatusServiceUnavailable, `{"status":"not_ready","reason":"nats_disconnected"}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"status":"ready"}`)
	})
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("bsky-mcp"))

	keys := make([]string, 0, len(cfg.Accounts))
	for k := range cfg.Accounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		acct := cfg.Accounts[k]
		handler := mcpserver.NewAccountHandler(acct.Alias, clients[k])
		mux.Handle("/mcp/"+acct.Alias, handler)
	}
	return mux
}

func run(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer, dial busDialer, onListen func(net.Addr)) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	fs := flag.NewFlagSet("bsky-mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", defaultConfigPath, "path to YAML configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath, getenv)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "load config")
	}

	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	clients := make(map[string]*atproto.Client, len(cfg.Accounts))
	targets := make([]poller.AccountTarget, 0, len(cfg.Accounts))

	keys := make([]string, 0, len(cfg.Accounts))
	for k := range cfg.Accounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		acct := cfg.Accounts[k]
		c := atproto.NewClient(cfg.PDSURL, acct.Handle, acct.Password, nil)
		clients[k] = c
		targets = append(targets, poller.AccountTarget{Alias: acct.Alias, Client: c})
	}

	var (
		bus        eventBus
		isReady    func() bool
		pollCancel context.CancelFunc
		pollWG     sync.WaitGroup
	)

	natsURL := strings.TrimSpace(getenv("NATS_URL"))
	if natsURL != "" {
		var readyFn func() bool
		bus, readyFn, err = dial(ctx, natsURL, getenv, logger)
		if err != nil {
			return err
		}
		isReady = readyFn
		defer func() {
			if closeErr := bus.Close(); closeErr != nil {
				logger.Warn("bsky-mcp nats close failed", "error", closeErr)
			}
		}()

		pollCtx, cancel := context.WithCancel(ctx)
		pollCancel = cancel
		p := poller.New(targets, bus, cfg.PollInterval, logger)
		pollWG.Go(func() {
			p.Run(pollCtx)
		})
	}

	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		if pollCancel != nil {
			pollCancel()
			pollWG.Wait()
		}
		return oops.In(errDomain).With("listen_addr", cfg.ListenAddr).Wrapf(err, "listen %s", cfg.ListenAddr)
	}
	if onListen != nil {
		onListen(ln.Addr())
	}

	srv := &http.Server{
		Handler:           buildMux(cfg, clients, isReady),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("bsky-mcp listening", "addr", ln.Addr().String())
		errCh <- srv.Serve(ln)
	}()

	var serveErr error
	select {
	case serveErr = <-errCh:
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		serveErr = srv.Shutdown(shutdownCtx)
	}

	if pollCancel != nil {
		pollCancel()
		pollWG.Wait()
	}
	return serveErr
}

func realMain(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer) int {
	if err := run(ctx, args, getenv, stderr, defaultBusDialer, nil); err != nil {
		if _, writeErr := fmt.Fprintf(stderr, "bsky-mcp: %v\n", err); writeErr != nil {
			slog.Error("bsky-mcp failed to write stderr", "error", writeErr)
		}
		return 1
	}
	return 0
}

func main() {
	os.Exit(realMain(context.Background(), os.Args[1:], os.Getenv, os.Stderr))
}
