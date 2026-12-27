// Command preview serves sandboxed static HTML/JS mockup bundles with live
// SSE reload and pick event collection.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/preview/internal/config"
	"github.com/azylman/aerial/services/preview/internal/server"
	"github.com/azylman/aerial/services/preview/internal/store"
	"github.com/azylman/aerial/services/preview/internal/ticker"
)

const (
	errDomain = "preview.main"

	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 10 * time.Second
	maxPort           = 65535
)

func main() {
	httpkit.RunService(newServiceSpec(os.Getenv, tracing.DefaultConfigPath, nil, log.Fatalf))
}

func newServiceSpec(getenv func(string) string, tracingConfigPath string, onListen func(net.Addr), exitFn func(string, ...any)) httpkit.ServiceSpec[config.Config] {
	return httpkit.ServiceSpec[config.Config]{
		Name:              "preview",
		ConfigPath:        strings.TrimSpace(getenv("CONFIG_PATH")),
		TracingConfigPath: tracingConfigPath,
		Load: func(_ string) (config.Config, error) {
			return loadConfig(getenv)
		},
		Run: func(ctx context.Context, cfg config.Config) error {
			return runWithConfig(ctx, cfg, onListen)
		},
		Exit: exitFn,
	}
}

func run(ctx context.Context, getenv func(string) string, onListen func(net.Addr)) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	return runWithConfig(ctx, cfg, onListen)
}

func runWithConfig(ctx context.Context, cfg config.Config, onListen func(net.Addr)) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		return oops.In(errDomain).With("port", cfg.Port).Wrapf(err, "listen tcp")
	}
	return serve(ctx, cfg, ln, onListen)
}

func serve(ctx context.Context, cfg config.Config, ln net.Listener, onListen func(net.Addr)) error {
	logger := slog.Default()
	st, err := store.New(cfg)
	if err != nil {
		return closeAndWrap(ln, err, "init preview store")
	}
	broker := server.NewBroker()
	handler, err := server.NewServer(st, cfg, broker, logger)
	if err != nil {
		return closeAndWrap(ln, err, "init preview server")
	}
	reaper, err := ticker.NewReaper(st, cfg.SweepInterval, logger)
	if err != nil {
		return closeAndWrap(ln, err, "init preview reaper")
	}

	if onListen != nil {
		onListen(ln.Addr())
	}
	logger.InfoContext(ctx, "preview server listening", "addr", ln.Addr().String(), "data_dir", cfg.DataDir)

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
	httpSrv.RegisterOnShutdown(broker.Close)

	reaperCtx, cancelReaper := context.WithCancel(ctx)
	reaperDone := make(chan struct{})
	go func() {
		defer close(reaperDone)
		reaper.Run(reaperCtx)
	}()

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpSrv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		cancelReaper()
		shutdownCtx, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancelShutdown()
		shutdownErr := httpSrv.Shutdown(shutdownCtx)
		<-reaperDone
		return errors.Join(shutdownErr, wrapServeErr(<-errCh))
	case serveErr := <-errCh:
		cancelReaper()
		<-reaperDone
		return wrapServeErr(serveErr)
	}
}

func closeAndWrap(c io.Closer, err error, msg string) error {
	if closeErr := c.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		err = errors.Join(err, closeErr)
	}
	return oops.In(errDomain).Wrapf(err, "%s", msg)
}

func wrapServeErr(err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return oops.In(errDomain).Wrapf(err, "serve http")
}

func loadConfig(getenv func(string) string) (config.Config, error) {
	cfg, err := config.LoadFile(getenv("CONFIG_PATH"))
	if err != nil {
		return config.Config{}, oops.In(errDomain).Wrapf(err, "load preview config")
	}
	if rawPort := strings.TrimSpace(getenv("PORT")); rawPort != "" {
		port, err := strconv.Atoi(rawPort)
		if err != nil || port <= 0 || port > maxPort {
			return config.Config{}, oops.In(errDomain).With("port", rawPort).Errorf("invalid PORT %q", rawPort)
		}
		cfg.Port = port
	}
	return cfg, nil
}
