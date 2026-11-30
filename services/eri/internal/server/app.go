package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/ambient"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/queue"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

// BrainAppOption configures optional runtime dependencies for RunBrainApp.
type BrainAppOption func(*brainAppOptions)

type brainAppOptions struct {
	store          db.Store
	txStore        db.TranscriptStore
	hupChan        <-chan os.Signal
	onReload       func(source string)
	agentName      string
	tracingEnabled bool
	traceContent   bool // record prompt/response text on agent spans (capture_content)
}

func validateBrainStartupConfig(cur *config.ConfigData, hasInjectedStore bool) error {
	if !hasInjectedStore && cur.DatabaseURL == "" {
		return fmt.Errorf("database URL or path is required")
	}
	if cur.GeminiHomeDir == "" {
		return fmt.Errorf("gemini home directory is required")
	}
	if cur.DataDir == "" {
		return fmt.Errorf("data directory is required")
	}
	if cur.Port == "" {
		return fmt.Errorf("port is required")
	}
	return nil
}

var onServerReady func(addr string)

func setupDiscordFunnel(
	ctx context.Context,
	cfg *config.Config,
	store db.Store,
	pool *queue.WorkerPool,
	discordToken string,
) (*discordgo.Session, func()) {
	SetFunnelConfig(cfg)
	dgSession := connectDiscordFunnel(ctx, store, pool, discordToken)
	if pool != nil && dgSession != nil {
		pool.SetDiscordSession(dgSession)
	}
	cleanup := func() {
		log.Printf("Stopping worker pool...")
		if pool != nil {
			pool.Stop()
		}
		if dgSession != nil {
			log.Printf("Closing Discord gateway session...")
			if err := dgSession.Close(); err != nil {
				log.Printf("[WARN] Failed to close Discord gateway session: %v", err)
			}
		}
	}
	return dgSession, cleanup
}

// registerGitSyncReload mounts the git-sync webhook on mux. The endpoint
// queues a full config reload, so it must stay reachable only from the
// in-pod sidecars over loopback. The method-qualified pattern makes the mux
// answer 405 for anything but POST.
func registerGitSyncReload(mux *http.ServeMux, trigger *bootstrap.ReloadTrigger) {
	mux.Handle("POST /-/reload", httpkit.LoopbackOnly(bootstrap.GitSyncReloadHandler(trigger)))
}

func startSIGHUPReloadLoop(ctx context.Context, appHupChan <-chan os.Signal, reloadConfig func(string)) func() {
	var hupChan <-chan os.Signal
	var stopHup func()
	if appHupChan != nil {
		hupChan = appHupChan
	} else {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGHUP)
		hupChan = ch
		stopHup = func() {
			signal.Stop(ch)
		}
	}

	hupCtx, hupCancel := context.WithCancel(ctx)
	go func() {
		for {
			select {
			case <-hupCtx.Done():
				return
			case sig, ok := <-hupChan:
				if !ok {
					return
				}
				if sig == syscall.SIGHUP {
					reloadConfig("SIGHUP")
				}
			}
		}
	}()

	return func() {
		if stopHup != nil {
			stopHup()
		}
		hupCancel()
	}
}

// brainHandler wraps mux with request metrics and server spans.
func brainHandler(mux http.Handler) http.Handler {
	return tracing.Middleware("eri", metricsMiddleware(mux))
}

func serveBrainHTTP(ctx context.Context, ln net.Listener, mux http.Handler, model string, turnTimeoutMinutes int, asyncErrCh ...<-chan error) error {
	srv := &http.Server{
		Handler:           brainHandler(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	if onServerReady != nil {
		onServerReady(ln.Addr().String())
	}

	errChan := make(chan error, 1)
	go func() {
		log.Printf("Aerial Brain listening on %s (model=%s, turn_timeout=%dm)", ln.Addr().String(), model, turnTimeoutMinutes)
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	var leaderErrCh <-chan error
	if len(asyncErrCh) > 0 {
		leaderErrCh = asyncErrCh[0]
	}

	select {
	case <-ctx.Done():
		log.Println("Shutting down Aerial Brain gracefully...")
		// ctx is already canceled here; the drain gets its own grace period.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownDrain)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP shutdown error: %v", err)
		}
		log.Println("Aerial Brain shutdown complete")
		return nil
	case err := <-errChan:
		return err
	case err := <-leaderErrCh:
		shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownDrain)
		defer shutdownCancel()
		return errors.Join(err, srv.Shutdown(shutdownCtx))
	}
}

func resolveBrainStores(cfg *config.Config, cur *config.ConfigData, opts brainAppOptions) (db.Store, db.TranscriptStore, func(), error) {
	if opts.store != nil {
		return opts.store, opts.txStore, nil, nil
	}
	return bootstrap.InitDefaultStores(db.New, cfg, cur, opts.agentName)
}

func RunBrainApp(ctx context.Context, cfg *config.Config, opts ...BrainAppOption) error {
	if cfg == nil {
		return fmt.Errorf("brain: config cannot be nil")
	}
	if ctx.Err() != nil {
		return nil
	}

	var appOpts brainAppOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&appOpts)
		}
	}

	cur := cfg.Current()
	if err := validateBrainStartupConfig(cur, appOpts.store != nil); err != nil {
		return err
	}

	config.RegisterConfigTokens(cfg)

	store, txStore, cleanupStores, storeErr := resolveBrainStores(cfg, cur, appOpts)
	if storeErr != nil {
		return storeErr
	}
	if cleanupStores != nil {
		defer cleanupStores()
	}

	sessionMgr := session.New(cfg.GeminiHomeDir(), cfg.DataDir())

	cls := classifier.New(cfg)
	ambientResolver := ambient.NewResolver(cfg).Resolve

	restateClient := restateclient.NewRestateIngressClient(os.Getenv("RESTATE_INGRESS_URL"), appOpts.agentName)
	origRestate := restateclient.SwapActiveRestateIngressClient(restateClient)
	defer restateclient.StoreActiveRestateIngressClient(origRestate)
	llmFn := restateclient.NewRestateLLMFunc(restateClient)
	cls.LLMFunc = llmFn
	cls.TitleLLMFunc = llmFn
	SetFunnelQuotaProvider(restateclient.NewRemoteQuotaProvider(os.Getenv("ERI_RESTATE_URL")).ProviderFunc())
	defer SetFunnelQuotaProvider(nil)

	pool := queue.New(cfg, queue.WorkerPoolConfig{
		ParentContext:          ctx,
		Store:                  store,
		TranscriptStore:        txStore,
		TranscriptsIndexerURL:  cur.Transcripts.IndexerURL,
		Classifier:             cls,
		SessionManager:         sessionMgr,
		LLMFunc:                llmFn,
		AmbientResolver:        ambientResolver,
		NATSURL:                cur.NATSURL,
		AgentName:              appOpts.agentName,
		TraceContent:           appOpts.traceContent,
		ActiveTurns:            runner.NewActiveTurnRegistry(),
		ChunkStepFlushInterval: queue.DefaultChunkStepFlushInterval,
		SATokenPath:            k8sauth.DefaultTokenPath,
	})
	detachEventBus := attachEriEventBus(ctx, pool)
	defer detachEventBus()
	pool.Start()

	dgSession, cleanupFunnel := setupDiscordFunnel(ctx, cfg, store, pool, cur.DiscordToken)
	defer cleanupFunnel()

	if cardStore := resolveCardStore(store); cardStore != nil && pool.EventBus() != nil {
		cardConsumer := cards.NewConsumer(
			cardStore,
			pool.EventBus(),
			cards.NewHTTPBuildFetcher(cur.VanadisURL, nil),
			cards.NewSessionSender(dgSession),
			cards.WithPaceInterval(cards.DefaultChannelPaceInterval),
			cards.WithNowFunc(time.Now),
		)
		if err := cardConsumer.Start(ctx); err != nil {
			log.Printf("[Cards] Warning: failed to start unified card consumer: %v", err)
		} else {
			defer func() {
				if stopErr := cardConsumer.Stop(); stopErr != nil {
					log.Printf("[Cards] Warning: failed to stop unified card consumer: %v", stopErr)
				}
			}()
		}
	}

	reloadConfig := bootstrap.CreateReloadConfigFunc(cfg,
		bootstrap.WithDiscordSession(dgSession),
		bootstrap.WithDirtyPools(pool),
		bootstrap.WithOnReload(appOpts.onReload))

	stopHup := startSIGHUPReloadLoop(ctx, appOpts.hupChan, reloadConfig)
	defer stopHup()

	mux := SetupBrainMux(store, pool)
	reloadCtx, stopReloads := context.WithCancel(ctx)
	gitSyncReloads := bootstrap.NewReloadTrigger(reloadCtx, reloadConfig)
	defer func() {
		stopReloads()
		<-gitSyncReloads.Done()
	}()
	registerGitSyncReload(mux, gitSyncReloads)

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", ":"+cur.Port)
	if err != nil {
		return err
	}
	defer func() {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			log.Printf("[WARN] Error closing listener: %v", err)
		}
	}()

	return serveBrainHTTP(ctx, ln, mux, cur.Model, cur.TurnTimeout())
}

// SetupTracing installs the global tracer provider and propagator from the config at path
// (see tracing.Init). It returns a BrainAppOption naming the turn agent after the config's stack
// (the persona recorded as gen_ai.agent.name) and switching on the MCP trace proxy when tracing
// is enabled (plus prompt/response capture when capture_content is also on), and a func that
// flushes pending spans.
func SetupTracing(ctx context.Context, path string) (BrainAppOption, func()) {
	tcfg, flush := tracing.Init(ctx, "eri", path)
	return func(o *brainAppOptions) {
		o.agentName, o.tracingEnabled, o.traceContent = tcfg.Stack, tcfg.Enabled, tcfg.Enabled && tcfg.CaptureContent
	}, flush
}

// httpShutdownDrain must stay below the pod terminationGracePeriodSeconds
// (30s default) so in-flight voice SSE streams survive a roll.
const httpShutdownDrain = 25 * time.Second
