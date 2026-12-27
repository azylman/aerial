package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/vanadis-restate/internal/app"
)

var (
	loadConfigFn  = app.LoadConfig
	runAppFn      = app.RunApp
	exitFn        = log.Fatalf
	initTracingFn = tracing.Init
	readFileFn    = os.ReadFile
)

func main() {
	cfg, err := loadConfigFn(os.Getenv)
	if err != nil {
		exitFn("[vanadis-restate] Error: %v", err)
		return
	}
	cfg.Environ = os.Environ()
	settings, err := app.ReadServiceSettingsWithFallback(cfg.ServiceConfigPath, cfg.ConfigPath, readFileFn, os.Getenv)
	if err != nil {
		exitFn("[vanadis-restate] Error: %v", err)
		return
	}
	cfg = cfg.WithServiceSettings(settings)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	_, flushTracing := initTracingFn(ctx, "vanadis-restate", tracing.DefaultConfigPath)
	defer flushTracing()
	slog.SetDefault(slog.New(tracing.SlogHandler(slog.NewJSONHandler(os.Stdout, nil))))

	if err := runAppFn(ctx, cfg); err != nil && !errors.Is(err, http.ErrServerClosed) {
		exitFn("[vanadis-restate] Error: %v", err)
	}
}
