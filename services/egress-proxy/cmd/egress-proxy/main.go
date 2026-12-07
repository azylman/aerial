package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

var (
	newConfigFn   = config.New
	runFn         = Run
	initTracingFn = tracing.Init
	exitFn        = log.Fatalf
)

func main() {
	appCfg, err := newConfigFn()
	if err != nil {
		exitFn("[egress-proxy] load config: %v", err)
		return
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	_, flushTracing := initTracingFn(ctx, "egress-proxy", tracing.DefaultConfigPath)
	defer flushTracing()
	slog.SetDefault(slog.New(tracing.SlogHandler(slog.NewJSONHandler(os.Stdout, nil))))

	cfg := LoadServerConfig(os.Getenv)
	if err := runFn(ctx, cfg, appCfg, nil, nil, nil); err != nil {
		exitFn("[egress-proxy] server error: %v", err)
	}
}
