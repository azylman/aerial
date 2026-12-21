package server

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	restate "github.com/restatedev/sdk-go"
	ingress "github.com/restatedev/sdk-go/ingress"
	restateServer "github.com/restatedev/sdk-go/server"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/gitsyncwatch"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/delivery"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/mediastream"
	"github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

// errDomain is the oops domain for errors built in this package.
const errDomain = "prospera.server"

var newProsperaBusFn = func(ctx context.Context, busURL string) (pubsub.Bus, error) {
	return pubsub.NewJetStreamBus(ctx, busURL)
}

var transcriptBatchInterval = 5 * time.Second

// shutdownTimeout bounds graceful HTTP shutdown; drainTimeout bounds the
// live-bridge drain window for calls that end naturally. Separate windows
// (not one shared deadline) so a Shutdown consumed or failed by lingering
// HTTP cannot starve Drain. teardownTimeout bounds the graceful-hangup
// handshake after leftovers are deliberately ended; waitTimeout bounds the
// background-task wait. Worst case stays under the default 30s pod
// termination grace: 5+10+5+5.
var (
	shutdownTimeout = 5 * time.Second
	drainTimeout    = 10 * time.Second
	teardownTimeout = 5 * time.Second
	waitTimeout     = 5 * time.Second
)

// shutdownApp stops the HTTP listener, waits for live Twilio-Gemini bridges
// to end naturally, then deliberately hangs up leftovers (operator-requested
// graceful teardown, never a silent socket cut) and waits for background
// tasks. Every phase runs on its own fresh window, even when Shutdown fails,
// so the total shutdown stays bounded by
// shutdownTimeout+drainTimeout+teardownTimeout+waitTimeout.
func shutdownApp(ctx context.Context, httpServer *http.Server, server *Server, extraServers ...*http.Server) error {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	for _, extra := range extraServers {
		if extra != nil {
			if extraErr := extra.Shutdown(shutdownCtx); extraErr != nil && shutdownErr == nil {
				shutdownErr = extraErr
			}
		}
	}

	drainCtx, drainCancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer drainCancel()
	server.Drain(drainCtx)

	server.HangupActiveSessions()
	teardownCtx, teardownCancel := context.WithTimeout(context.WithoutCancel(ctx), teardownTimeout)
	defer teardownCancel()
	server.Drain(teardownCtx)

	waitCtx, waitCancel := context.WithTimeout(context.WithoutCancel(ctx), waitTimeout)
	defer waitCancel()
	waitDone := make(chan struct{})
	go func() {
		server.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-waitCtx.Done():
		log.Printf("prospera: shutdown timed out waiting for background tasks, exiting")
	}

	if shutdownErr != nil {
		return oops.In(errDomain).Wrapf(shutdownErr, "app: server shutdown")
	}
	return nil
}

func runTranscriptBatcher(ctx context.Context, sessionMgr *mediastream.CallSessionManager, reporter *delivery.Reporter) {
	ticker := time.NewTicker(transcriptBatchInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			flushActiveSessions(ctx, sessionMgr, reporter)
		}
	}
}

func flushActiveSessions(ctx context.Context, sessionMgr *mediastream.CallSessionManager, reporter *delivery.Reporter) {
	if sessionMgr == nil || reporter == nil {
		return
	}

	for _, id := range sessionMgr.ActiveCallIDs() {
		if err := reporter.FlushLiveTranscript(ctx, id); err != nil {
			slog.ErrorContext(ctx, "prospera: flush transcript failed", "call_id", id, "error", err)
		}
	}
}

// newProsperaMediaSession adapts a mediastream session request to the concrete
// MediaStreamSession bridge implementation.
func newProsperaMediaSession(cfg mediastream.SessionConfig) mediastream.Session {
	return mediastream.NewMediaStreamSession(mediastream.MediaStreamSessionConfig{
		CallID:           cfg.CallID,
		TwilioConn:       cfg.Conn,
		Config:           cfg.Config,
		Store:            cfg.Store,
		TwilioClient:     cfg.TwilioClient,
		ConsultClient:    cfg.ConsultClient,
		OpeningGreeting:  cfg.OpeningGreeting,
		VoicemailMessage: cfg.VoicemailMessage,
		SystemPrompt:     cfg.SystemPrompt,
		Language:         cfg.Language,
		PacerInterval:    cfg.PacerInterval,
		GeminiDialer:     cfg.GeminiDialer,
	})
}

func setupProsperaBus(ctx context.Context, server *Server, rawNATSURL string) pubsub.Bus {
	natsURL := strings.TrimSpace(rawNATSURL)
	if natsURL == "" {
		return nil
	}
	bus, busErr := newProsperaBusFn(ctx, natsURL)
	if busErr != nil {
		log.Printf("prospera: failed to connect to nats at %s: %v", natsURL, busErr)
		return nil
	}
	if streamErr := pubsub.EnsureCoreStreams(ctx, bus); streamErr != nil {
		log.Printf("prospera: failed to ensure core streams: %v", streamErr)
	}
	server.SetEventBus(bus)
	if consErr := server.StartJobConsumers(ctx); consErr != nil {
		log.Printf("prospera: failed to start job consumers: %v", consErr)
	}
	return bus
}

// SweepUnfinishedReports finds calls in pending or processing status and enqueues them into Restate ingress.
func SweepUnfinishedReports(ctx context.Context, client *http.Client, st store.Store, ingressURL string) error {
	cleanIngress := strings.TrimRight(strings.TrimSpace(ingressURL), "/")
	if cleanIngress == "" || st == nil {
		return nil
	}
	calls, err := st.ListUnfinishedReportCalls(ctx, 100)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "list unfinished report calls")
	}
	ic := ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(client)))
	var errs []error
	for _, c := range calls {
		idempotencyKey := "prospera:report:" + c.CallID
		if _, postErr := ingress.ObjectSend[delivery.DeliverReportRequest](ic, "ProsperaReport", url.PathEscape(c.CallID), "DeliverReport").Send(ctx, delivery.DeliverReportRequest{CallID: c.CallID}, restate.WithIdempotencyKey(idempotencyKey)); postErr != nil {
			slog.WarnContext(ctx, "sweep: post unfinished report to restate ingress failed", "call_id", c.CallID, "error", postErr)
			errs = append(errs, postErr)
		}
	}
	return errors.Join(errs...)
}

// RunApp bootstraps and runs the Prospera service HTTP server with graceful shutdown.
// Startup-bound settings (listen port, database, Twilio credentials, consult
// endpoints) are read once here; everything else is read per request from cfgSrc.
func RunApp(ctx context.Context, cfgSrc *httpkit.Reloadable[config.Config]) error {
	if cfgSrc == nil {
		return oops.In(errDomain).Errorf("app: config cannot be nil")
	}
	cfg := cfgSrc.Current()
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		return oops.In(errDomain).Errorf("app: port cannot be empty")
	}

	db, err := store.OpenDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "app: open db")
	}
	st := store.NewPGStore(db)
	defer httpkit.CloseWarn(st, "prospera store on shutdown")

	twilioClient := twilio.NewHTTPTwilioClient(cfg.TwilioAccountSID, cfg.TwilioAuthToken)

	// Initial reconciliation of unended orphan calls
	if _, recErr := st.ReconcileOrphanedCalls(ctx, twilioClient.IsCallActive); recErr != nil {
		log.Printf("prospera: initial orphan reconciliation notice: %v", recErr)
	}

	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	covenHTTPClient := tracing.Client(&http.Client{
		Timeout:   10 * time.Second,
		Transport: k8sauth.NewServiceAccountTransport(http.DefaultTransport, cfg.TokenPath),
	})
	consultClient := gemini.NewHTTPContextConsultClient(cfg.GoogleMCPURL, cfg.CovenURL, gemini.WithCovenHTTPClient(covenHTTPClient))
	defer httpkit.CloseWarn(consultClient, "prospera consult client on shutdown")
	sessionMgr := mediastream.NewCallSessionManager(cfgSrc, st, twilioClient, consultClient, tokenMgr,
		mediastream.WithSessionFactory(newProsperaMediaSession))
	reporter := delivery.NewReporter(cfgSrc, st, twilioClient, delivery.WithReporterRecordingProvider(sessionMgr.GetRecordingWAV), delivery.WithReporterRecordingDeleter(sessionMgr.DeleteRecording))

	server := NewServer(cfgSrc, st, twilioClient, tokenMgr, sessionMgr, reporter)

	if bus := setupProsperaBus(ctx, server, cfg.NATSURL); bus != nil {
		reporter.SetEventBus(bus)
		defer httpkit.CloseWarn(bus, "prospera event bus on shutdown")
	}

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           server.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	serverErr := make(chan error, 2)
	go func() {
		if listenErr := httpServer.ListenAndServe(); listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			serverErr <- listenErr
		}
	}()

	restatePort := strings.TrimSpace(cfg.RestatePort)
	if restatePort == "" {
		if port == "0" {
			restatePort = "0"
		} else {
			restatePort = "9080"
		}
	}

	prosperaReport := delivery.NewProsperaReport(reporter)
	prosperaSMS := delivery.NewProsperaSMS(reporter)
	restateSrv := restateServer.NewRestate().
		Bind(prosperaReport.Definition()).
		Bind(prosperaSMS.Definition())
	restateHandler, err := restateSrv.Handler()
	if err != nil {
		httpkit.CloseWarn(httpServer, "prospera http server")
		return oops.In(errDomain).Wrapf(err, "app: create restate handler")
	}

	_, restateHTTPSrv, restateErrChan, err := restatekit.StartServer(ctx, ":"+restatePort, restateHandler)
	if err != nil {
		httpkit.CloseWarn(httpServer, "prospera http server")
		return oops.In(errDomain).Wrapf(err, "app: listen on restate port %s", restatePort)
	}

	go func() {
		for sErr := range restateErrChan {
			serverErr <- sErr
		}
	}()

	workerCtx, workerCancel := context.WithCancel(ctx)
	defer workerCancel()

	var wg sync.WaitGroup
	// Background Restate deployment registration (retrying until Restate is ready or shutdown) and startup sweep.
	wg.Go(func() {
		if regErr := restatekit.RegisterDeploymentWithRetry(workerCtx, nil, cfg.RestateAdminURL, cfg.RestateAdvertiseURL, restatekit.RegisterRetryOptions{
			OnError: func(err error, nextBackoff time.Duration) {
				log.Printf("prospera: register restate deployment notice (retrying in %s): %v", nextBackoff, err)
			},
		}); regErr != nil && !errors.Is(regErr, context.Canceled) {
			log.Printf("prospera: register restate deployment stopped: %v", regErr)
		}
		if workerCtx.Err() != nil {
			return
		}
		sweepCtx, sweepCancel := context.WithTimeout(workerCtx, 10*time.Second)
		defer sweepCancel()
		if sweepErr := SweepUnfinishedReports(sweepCtx, nil, st, cfg.RestateIngressURL); sweepErr != nil {
			log.Printf("prospera: sweep unfinished reports notice: %v", sweepErr)
		}
	})
	wg.Go(func() {
		runTranscriptBatcher(workerCtx, sessionMgr, reporter)
	})
	wg.Go(func() {
		gitsyncwatch.Watch(workerCtx, []string{"/share/aerial-config"}, gitsyncwatch.DefaultInterval, func(path string) {
			if _, err := cfgSrc.Reload(); err != nil {
				log.Printf("prospera: config reload on %s failed: %v", path, err)
			}
		})
	})

	select {
	case <-ctx.Done():
		workerCancel()
		wg.Wait()
		return shutdownApp(ctx, httpServer, server, restateHTTPSrv)
	case err := <-serverErr:
		workerCancel()
		wg.Wait()
		server.Wait()
		httpkit.CloseWarn(restateHTTPSrv, "prospera restate http server")
		return err
	}
}
