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
	"github.com/azylman/aerial/services/eri-restate/internal/app"
)

const prSetDumpable = 4

var (
	loadConfigFn     = app.LoadConfigFromEnv
	runAppFn         = app.RunApp
	exitFn           = log.Fatalf
	initTracingFn    = tracing.Init
	setNonDumpableFn = func() syscall.Errno {
		_, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetDumpable, 0, 0, 0, 0, 0)
		return errno
	}
)

func main() {
	// Mark the worker process non-dumpable so same-UID agent CLI children in the pod
	// cannot read /proc/<pid>/environ or /proc/<pid>/mem.
	if errno := setNonDumpableFn(); errno != 0 {
		log.Printf("[eri-restate] Warning: failed to set PR_SET_DUMPABLE=0: %v", errno)
	}
	cfg, err := loadConfigFn()
	if err != nil {
		exitFn("[eri-restate] Error: %v", err)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	tcfg, flushTracing := initTracingFn(ctx, "eri-restate", tracing.DefaultConfigPath)
	defer flushTracing()
	cfg.TraceContent = tcfg.Enabled && tcfg.CaptureContent
	slog.SetDefault(slog.New(tracing.SlogHandler(slog.NewJSONHandler(os.Stdout, nil))))

	if err := runAppFn(ctx, cfg); err != nil && !errors.Is(err, http.ErrServerClosed) {
		exitFn("[eri-restate] Error: %v", err)
	}
}
