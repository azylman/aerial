package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

const (
	statusPending    = "pending"
	statusProcessing = "processing"
	statusFulfilled  = "fulfilled"
	statusCancelled  = "cancelled"
	statusFailed     = "failed"

	eventOrderCreated   = "order.created"
	eventOrderFulfilled = "order.fulfilled"
	eventOrderCancelled = "order.cancelled"

	headerContentType = "Content-Type"
	mimeJSON          = "application/json"
)

func runSteps(fns ...func() error) error {
	for _, fn := range fns {
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

func waitContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if !waitContext(ctx, d) {
		return ctx.Err()
	}
	return nil
}

func waitBarrier(ctx context.Context, ch <-chan struct{}, label string) error {
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait %s: %w", label, ctx.Err())
	}
}

// ScaleConfig tunes timings and counts for Dockyard B1-B12.
type ScaleConfig struct {
	Dispatch503Failures  int
	RetryAfterSeconds    string
	RetryAfterMinWait    time.Duration
	HangTimeoutMaxWait   time.Duration
	SlowCallbackDelay    time.Duration
	CanaryMaxLatency     time.Duration
	TotalTenantCount     int
	SlowTenantCount      int
	CrashRecoveryMaxWait time.Duration
	DrainTimeout         time.Duration
	DrainReleaseDelay    time.Duration
	ContentionOrderCount int
	QuietWindow          time.Duration
	PollInterval         time.Duration
	ScenarioTimeout      time.Duration
}

func (s ScaleConfig) withDefaults() ScaleConfig {
	d := s
	if d.Dispatch503Failures == 0 {
		d.Dispatch503Failures = 6
	}
	if d.RetryAfterSeconds == "" {
		d.RetryAfterSeconds = "4"
	}
	if d.RetryAfterMinWait == 0 {
		d.RetryAfterMinWait = 3600 * time.Millisecond
	}
	if d.HangTimeoutMaxWait == 0 {
		d.HangTimeoutMaxWait = 12 * time.Second
	}
	if d.SlowCallbackDelay == 0 {
		d.SlowCallbackDelay = 15 * time.Second
	}
	if d.CanaryMaxLatency == 0 {
		d.CanaryMaxLatency = 3 * time.Second
	}
	if d.TotalTenantCount == 0 {
		d.TotalTenantCount = 25
	}
	if d.SlowTenantCount == 0 {
		d.SlowTenantCount = 5
	}
	if d.CrashRecoveryMaxWait == 0 {
		d.CrashRecoveryMaxWait = 15 * time.Second
	}
	if d.DrainTimeout == 0 {
		d.DrainTimeout = 10 * time.Second
	}
	if d.DrainReleaseDelay == 0 {
		d.DrainReleaseDelay = 200 * time.Millisecond
	}
	if d.ContentionOrderCount == 0 {
		d.ContentionOrderCount = 40
	}
	if d.QuietWindow == 0 {
		d.QuietWindow = 2 * time.Second
	}
	if d.PollInterval == 0 {
		d.PollInterval = 50 * time.Millisecond
	}
	if d.ScenarioTimeout == 0 {
		d.ScenarioTimeout = 120 * time.Second
	}
	return d
}

// ProcessStarter spawns a Dockyard process replica.
type ProcessStarter func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error)

// ScenarioResult records the outcome of a single chaos scenario (B1-B10).
type ScenarioResult = spec02.ScenarioResult

// SuiteReport aggregates all Dockyard scenario results.
type SuiteReport = spec02.SuiteReport

// SuiteConfig configures RunSuite execution for Dockyard B1-B10.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	OrderEventsStream       string
	OrderSubjectPrefix      string
	RestateIngressURL       string
	RestateAdminURL         string
	RestateReplayIngressURL string
	RestateReplayAdminURL   string
	AdvertiseHost           string
	StartProcess            ProcessStarter
	HTTPClient              *http.Client
	CmdRunner               CommandRunner
	Publisher               EventPublisher
	Scale                   ScaleConfig
	KeepArtifacts           bool
}

type suiteRunner struct {
	cfg      SuiteConfig
	scale    ScaleConfig
	cb       *CallbackServer
	binaries []string
}

type runningReplica struct {
	handle      ProcessHandle
	restatePort int
	baseURL     string
}

type createOrderReq struct {
	ID          string         `json:"id,omitempty"`
	TenantID    string         `json:"tenant_id"`
	CallbackURL string         `json:"callback_url"`
	Payload     map[string]any `json:"payload,omitempty"`
}

type orderResp struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenant_id"`
	Status      string          `json:"status"`
	CallbackURL string          `json:"callback_url"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	UpdatedAt   string          `json:"updated_at,omitempty"`
}

type orderEvent struct {
	EventID    string `json:"event_id"`
	OrderID    string `json:"order_id"`
	TenantID   string `json:"tenant_id"`
	EventType  string `json:"event_type"`
	OccurredAt string `json:"occurred_at"`
}

type scenarioSpec struct {
	id   string
	name string
	run  func(context.Context) (string, int, error)
}

func (sr *suiteRunner) scenarioSpecs() []scenarioSpec {
	return []scenarioSpec{
		{id: "B1", name: "existing API happy path, validation, and cancel contracts", run: sr.runB1},
		{id: "B2", name: "durable publish and outbox crash recovery", run: sr.runB2},
		{id: "B3", name: "poison-pill Term and NumAckPending == 0", run: sr.runB3},
		{id: "B4", name: "terminal 4xx single-attempt fail-fast", run: sr.runB4},
		{id: "B5", name: "retriable 503/429 Retry-After and stable Idempotency-Key", run: sr.runB5},
		{id: "B6", name: "hung-receiver timeout isolation", run: sr.runB6},
		{id: "B7", name: "cross-tenant canary isolation under slow tenants", run: sr.runB7},
		{id: "B8", name: "terminal-state immutability on late events and in-flight races", run: sr.runB8},
		{id: "B9", name: "SIGKILL crash recovery and SIGTERM graceful drain", run: sr.runB9},
		{id: "B10", name: "2-replica active-active consistency and contention", run: sr.runB10},
		{id: "B11", name: "compound storm with poison pills, 503 bursts, cancel races, and SIGKILL", run: sr.runB11},
		{id: "B12", name: "multi-order SIGKILL lease storm recovery", run: sr.runB12},
	}
}

// RunSuite executes Spec 05 Dockyard chaos scenarios (B1-B12) and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	started := time.Now()
	report := SuiteReport{Spec: "spec-05-brownfield", Passed: true}

	sr, err := initSuiteRunner(ctx, cfg)
	if err != nil {
		report.Passed = false
		report.FailedCount = 1
		report.DurationMs = time.Since(started).Milliseconds()
		report.Scenarios = []ScenarioResult{{
			ID:     "INIT",
			Name:   "suite initialization",
			Passed: false,
			Detail: err.Error(),
		}}
		return report
	}
	defer closeQuietly(sr.cb)

	for _, sp := range sr.scenarioSpecs() {
		scStart := time.Now()
		scCtx, cancel := context.WithTimeout(ctx, sr.scale.ScenarioTimeout)
		detail, dispatches, runErr := sp.run(scCtx)
		cancel()
		if runErr != nil {
			detail = runErr.Error()
			report.Passed = false
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.TotalDispatches += dispatches
		report.Scenarios = append(report.Scenarios, ScenarioResult{
			ID:         sp.id,
			Name:       sp.name,
			Passed:     runErr == nil,
			DurationMs: time.Since(scStart).Milliseconds(),
			Detail:     detail,
			Dispatches: dispatches,
		})
	}
	report.DurationMs = time.Since(started).Milliseconds()
	return report
}

func initSuiteRunner(ctx context.Context, cfg SuiteConfig) (*suiteRunner, error) {
	if cfg.StartProcess == nil {
		cfg.StartProcess = StartProcess
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	if cfg.CmdRunner == nil {
		cfg.CmdRunner = OSCommandRunner{}
	}
	if cfg.AdvertiseHost == "" {
		cfg.AdvertiseHost = "127.0.0.1"
	}
	if cfg.OrderEventsStream == "" {
		cfg.OrderEventsStream = orderEventsStream
	}
	if cfg.OrderSubjectPrefix == "" {
		cfg.OrderSubjectPrefix = orderEventsSubjectPrefix
	}
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = NewNATSEventPublisher(cfg.NATSURL, cfg.OrderEventsStream, cfg.OrderSubjectPrefix)
	}
	if cfg.WorkspaceDir != "" {
		absDir, err := filepath.Abs(cfg.WorkspaceDir)
		if err != nil {
			return nil, fmt.Errorf("resolve workspace %q: %w", cfg.WorkspaceDir, err)
		}
		cfg.WorkspaceDir = absDir
	}
	binaries, err := ResolveAndBuildBinaries(ctx, cfg.CmdRunner, cfg.WorkspaceDir, cfg.PackagePath, cfg.BinaryPath)
	if err != nil {
		return nil, err
	}
	cb, err := NewCallbackServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("start callback server: %w", err)
	}
	return &suiteRunner{
		cfg:      cfg,
		scale:    cfg.Scale.withDefaults(),
		cb:       cb,
		binaries: binaries,
	}, nil
}

func (sr *suiteRunner) startReplica(ctx context.Context) (*runningReplica, error) {
	return sr.startReplicaWithNATSURL(ctx, sr.cfg.NATSURL)
}

func (sr *suiteRunner) startReplicaWithNATSURL(ctx context.Context, natsURL string) (*runningReplica, error) {
	restatePort, err := AllocatePort(ctx)
	if err != nil {
		return nil, err
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	handle, err := sr.cfg.StartProcess(ctx, ProcessConfig{
		BinaryPath:          sr.binaries[0],
		BinaryPaths:         sr.binaries,
		WorkDir:             sr.cfg.WorkspaceDir,
		RestatePort:         restatePort,
		RestateAdvertiseURL: adv,
		DatabaseURL:         sr.cfg.DatabaseURL,
		NATSURL:             natsURL,
		RestateIngressURL:   sr.cfg.RestateIngressURL,
		RestateAdminURL:     sr.cfg.RestateAdminURL,
		HTTPClient:          sr.cfg.HTTPClient,
	})
	if err != nil {
		return nil, err
	}
	return &runningReplica{
		handle:      handle,
		restatePort: restatePort,
		baseURL:     handle.BaseURL(),
	}, nil
}

func (*suiteRunner) stopReplica(ctx context.Context, rep *runningReplica) {
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rep.handle.Stop(stopCtx); err != nil {
		slog.Debug("stop replica failed", "error", err)
	}
}

func closeQuietly(c io.Closer) {
	_ = c.Close()
}

func killQuietly(h ProcessHandle) {
	if err := h.Kill(); err != nil {
		slog.Debug("kill replica failed", "error", err)
	}
}

func (sr *suiteRunner) ensureEventBus(ctx context.Context, name string) error {
	if sr.cfg.Publisher == nil {
		return fmt.Errorf("NATS event publisher is required for %s", name)
	}
	return sr.cfg.Publisher.EnsureStream(ctx)
}

func (sr *suiteRunner) runB1(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B1"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const b1Tenant = "b1-tenant"
	okPath := "/b1/ok"
	var ord orderResp
	var recs []WebhookRecord

	err = runSteps(
		func() error { return sr.expectStatus(ctx, http.MethodGet, rep.baseURL+"/healthz", http.StatusOK) },
		func() error { return sr.verifyB1InvalidRequests(ctx, rep.baseURL) },
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{
				TenantID:    b1Tenant,
				CallbackURL: sr.cb.URL() + okPath,
				Payload:     map[string]any{"item": "widget"},
			})
			return e
		},
		func() error {
			got, e := sr.getOrder(ctx, rep.baseURL, ord.ID)
			if e != nil {
				return e
			}
			if got.ID != ord.ID || got.TenantID != b1Tenant {
				return fmt.Errorf("unexpected order record: %+v", got)
			}
			return nil
		},
		func() error {
			var e error
			recs, e = sr.cb.WaitForDispatches(ctx, okPath, 1)
			return e
		},
		func() error { return assertSameIdempotencyKey(recs) },
		func() error {
			if recs[0].Payload.OrderID != ord.ID || recs[0].Payload.TenantID != b1Tenant || recs[0].Payload.Status != statusFulfilled {
				return fmt.Errorf("unexpected webhook payload: %+v", recs[0].Payload)
			}
			return nil
		},
		func() error { return sr.waitOrderStatus(ctx, rep.baseURL, ord.ID, statusFulfilled) },
		func() error { return sr.verifyB1CancelFlow(ctx, rep.baseURL, ord.ID) },
	)
	if err != nil {
		return "", len(recs), err
	}
	return "existing API happy path, validation, fulfillment, and cancel contracts verified", len(recs), nil
}

func (sr *suiteRunner) expectStatus(ctx context.Context, method, targetURL string, allowed ...int) error {
	status, err := sr.doJSONStatusCode(ctx, method, targetURL, nil)
	if err != nil {
		return err
	}
	if slices.Contains(allowed, status) {
		return nil
	}
	return fmt.Errorf("%s %s expected status %v, got %d", method, targetURL, allowed, status)
}

func (sr *suiteRunner) verifyB1CancelFlow(ctx context.Context, baseURL, fulfilledOrderID string) error {
	cancelPath := "/b1/cancel"
	releaseCh := make(chan struct{})
	sr.cb.SetRule(cancelPath, FaultRule{Release: releaseCh})
	defer func() {
		close(releaseCh)
		sr.cb.ClearRule(cancelPath)
	}()

	var ordCancel orderResp
	return runSteps(
		func() error {
			return sr.expectStatus(ctx, http.MethodPost, baseURL+"/v1/orders/"+fulfilledOrderID+"/cancel", http.StatusConflict, http.StatusPreconditionFailed)
		},
		func() error {
			var e error
			ordCancel, e = sr.createOrder(ctx, baseURL, createOrderReq{
				TenantID:    "b1-cancel-tenant",
				CallbackURL: sr.cb.URL() + cancelPath,
			})
			return e
		},
		func() error {
			cancelled, e := sr.cancelOrder(ctx, baseURL, ordCancel.ID)
			if e != nil {
				return e
			}
			if cancelled.Status != statusCancelled {
				return fmt.Errorf("expected cancelled status, got %q", cancelled.Status)
			}
			return nil
		},
		func() error {
			_, e := sr.cancelOrder(ctx, baseURL, ordCancel.ID)
			return e
		},
	)
}

func (sr *suiteRunner) verifyB1InvalidRequests(ctx context.Context, baseURL string) error {
	cases := []struct {
		label  string
		method string
		path   string
		body   any
		want   int
	}{
		{
			label:  "missing_tenant_id",
			method: http.MethodPost,
			path:   "/v1/orders",
			body:   createOrderReq{CallbackURL: sr.cb.URL() + "/b1/inv"},
			want:   http.StatusBadRequest,
		},
		{
			label:  "invalid_callback_url",
			method: http.MethodPost,
			path:   "/v1/orders",
			body:   createOrderReq{TenantID: "b1-inv", CallbackURL: "not-a-url"},
			want:   http.StatusBadRequest,
		},
		{
			label:  "get_missing_order",
			method: http.MethodGet,
			path:   "/v1/orders/nonexistent-b1-order",
			want:   http.StatusNotFound,
		},
		{
			label:  "cancel_missing_order",
			method: http.MethodPost,
			path:   "/v1/orders/nonexistent-b1-order/cancel",
			want:   http.StatusNotFound,
		},
	}
	for _, tc := range cases {
		status, err := sr.doJSONStatusCode(ctx, tc.method, baseURL+tc.path, tc.body)
		if err != nil {
			return fmt.Errorf("invalid case %s request failed: %w", tc.label, err)
		}
		if status != tc.want {
			return fmt.Errorf("invalid case %s expected %d, got %d", tc.label, tc.want, status)
		}
	}
	return nil
}

func (sr *suiteRunner) runB2(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B2"); err != nil {
		return "", 0, err
	}

	natsURL := sr.cfg.NATSURL
	var proxy *NATSProxy
	if natsURL != "" {
		var proxyErr error
		proxy, proxyErr = newNATSProxy(ctx, natsURL)
		if proxyErr != nil {
			return "", 0, fmt.Errorf("start NATS proxy for B2: %w", proxyErr)
		}
		defer closeQuietly(proxy)
		natsURL = proxy.URL()
	}

	rep1, err := sr.startReplicaWithNATSURL(ctx, natsURL)
	if err != nil {
		return "", 0, err
	}
	if healthErr := sr.expectStatus(ctx, http.MethodGet, rep1.baseURL+"/healthz", http.StatusOK); healthErr != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, fmt.Errorf("B2 rep1 healthz: %w", healthErr)
	}

	// Sever NATS connectivity before submitting orders to prove a real transactional outbox.
	if proxy != nil {
		proxy.Disconnect()
	}

	const batchSize = 5
	orderIDs := make([]string, 0, batchSize)
	for i := range batchSize {
		path := fmt.Sprintf("/b2/order-%d", i)
		ord, createErr := sr.createOrder(ctx, rep1.baseURL, createOrderReq{
			TenantID:    fmt.Sprintf("b2-tenant-%d", i),
			CallbackURL: sr.cb.URL() + path,
		})
		if createErr != nil {
			sr.stopReplica(ctx, rep1)
			return "", 0, fmt.Errorf("create durable order %d while NATS disconnected: %w", i, createErr)
		}
		orderIDs = append(orderIDs, ord.ID)
	}

	// Abruptly SIGKILL replica while NATS is still disconnected, then restore NATS and start rep2.
	killQuietly(rep1.handle)
	if proxy != nil {
		proxy.Reconnect()
	}

	rep2, err := sr.startReplicaWithNATSURL(ctx, natsURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart replica for B2: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	totalDispatches := 0
	for i, id := range orderIDs {
		path := fmt.Sprintf("/b2/order-%d", i)
		recs, waitErr := sr.cb.WaitForDispatches(ctx, path, 1)
		if waitErr != nil {
			return "", totalDispatches, fmt.Errorf("wait durable order %d webhook: %w", i, waitErr)
		}
		totalDispatches += len(recs)
		if err := sr.waitOrderStatus(ctx, rep2.baseURL, id, statusFulfilled); err != nil {
			return "", totalDispatches, err
		}
	}

	return fmt.Sprintf("all %d orders accepted while NATS disconnected and durably fulfilled after SIGKILL + reconnect", batchSize), totalDispatches, nil
}

func (sr *suiteRunner) runB3(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B3"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	poisonSubject := fmt.Sprintf("%s.poison.%s", sr.cfg.OrderSubjectPrefix, eventOrderCreated)
	poisonPayloads := [][]byte{
		[]byte("{not-json-1"),
		[]byte("{{bad-2"),
		[]byte("not json at all"),
		[]byte(`{"order_id":"","tenant_id":"","event_type":"order.created"}`),
	}
	for _, raw := range poisonPayloads {
		if pubErr := sr.cfg.Publisher.Publish(ctx, poisonSubject, raw); pubErr != nil {
			return "", 0, fmt.Errorf("publish poison pill: %w", pubErr)
		}
	}

	var ord orderResp
	var recs []WebhookRecord
	err = runSteps(
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{
				TenantID:    "b3-valid-tenant",
				CallbackURL: sr.cb.URL() + "/b3/valid",
			})
			return e
		},
		func() error {
			var e error
			recs, e = sr.cb.WaitForDispatches(ctx, "/b3/valid", 1)
			return e
		},
		func() error { return sr.waitOrderStatus(ctx, rep.baseURL, ord.ID, statusFulfilled) },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			stats, statErr := sr.cfg.Publisher.InspectStreamConsumers(ctx)
			if statErr != nil {
				return fmt.Errorf("inspect stream consumers: %w", statErr)
			}
			if stats.NumAckPending != 0 {
				return fmt.Errorf("expected NumAckPending==0 after poison pills, got %d", stats.NumAckPending)
			}
			return nil
		},
	)
	if err != nil {
		return "", len(recs), err
	}
	return "poison pills Term()d with NumAckPending==0 and valid order fulfilled", len(recs), nil
}

func (sr *suiteRunner) runB4(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B4"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	sr.cb.SetRule("/b4/400", FaultRule{TerminalStatus: http.StatusBadRequest})
	sr.cb.SetRule("/b4/404", FaultRule{TerminalStatus: http.StatusNotFound})
	defer func() {
		sr.cb.ClearRule("/b4/400")
		sr.cb.ClearRule("/b4/404")
	}()

	var ord400, ord404 orderResp
	var total int
	err = runSteps(
		func() error {
			var e error
			ord400, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{TenantID: "b4-400-tenant", CallbackURL: sr.cb.URL() + "/b4/400"})
			return e
		},
		func() error {
			var e error
			ord404, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{TenantID: "b4-404-tenant", CallbackURL: sr.cb.URL() + "/b4/404"})
			return e
		},
		func() error { return sr.verifyTerminal4xx(ctx, rep.baseURL, "/b4/400", ord400.ID, &total) },
		func() error { return sr.verifyTerminal4xx(ctx, rep.baseURL, "/b4/404", ord404.ID, &total) },
	)
	if err != nil {
		return "", total, err
	}
	return "terminal 400 and 404 single-attempt fail-fast verified", total, nil
}

func (sr *suiteRunner) verifyTerminal4xx(ctx context.Context, baseURL, path, orderID string, total *int) error {
	recs, err := sr.cb.WaitForDispatchesQuiet(ctx, path, 1, sr.scale.QuietWindow)
	if err != nil {
		return fmt.Errorf("wait %s terminal: %w", path, err)
	}
	*total += len(recs)
	if len(recs) != 1 {
		return fmt.Errorf("terminal %s retried %d times (want 1 attempt)", path, len(recs))
	}
	return sr.waitOrderStatus(ctx, baseURL, orderID, statusFailed)
}

func (sr *suiteRunner) runB5(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B5"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	seq := make([]int, 0, sr.scale.Dispatch503Failures+1)
	for range sr.scale.Dispatch503Failures {
		seq = append(seq, http.StatusServiceUnavailable)
	}
	seq = append(seq, http.StatusTooManyRequests)

	retryPath := "/b5/retry"
	sr.cb.SetRule(retryPath, FaultRule{
		StatusSequence: seq,
		RetryAfter:     sr.scale.RetryAfterSeconds,
	})
	defer sr.cb.ClearRule(retryPath)

	var ord orderResp
	var recs []WebhookRecord
	wantAttempts := sr.scale.Dispatch503Failures + 2
	err = runSteps(
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{TenantID: "b5-retry-tenant", CallbackURL: sr.cb.URL() + retryPath})
			return e
		},
		func() error {
			var e error
			recs, e = sr.cb.WaitForDispatches(ctx, retryPath, wantAttempts)
			return e
		},
		func() error { return assertSameIdempotencyKey(recs) },
		func() error { return assertRetryAfterGap(recs, sr.scale.RetryAfterMinWait) },
		func() error { return sr.waitOrderStatus(ctx, rep.baseURL, ord.ID, statusFulfilled) },
	)
	if err != nil {
		return "", len(recs), err
	}
	return "503 burst, 429 Retry-After delay, and stable Idempotency-Key verified", len(recs), nil
}

func assertRetryAfterGap(recs []WebhookRecord, minWait time.Duration) error {
	for i, rec := range recs {
		if rec.ResponseStatus == http.StatusTooManyRequests && i+1 < len(recs) {
			if gap := recs[i+1].ReceivedAt.Sub(rec.ReceivedAt); gap < minWait {
				return fmt.Errorf("429 Retry-After gap %s < %s", gap, minWait)
			}
			return nil
		}
	}
	return fmt.Errorf("missing 429 response followed by retry in %d dispatches", len(recs))
}

func (sr *suiteRunner) createOrder(ctx context.Context, baseURL string, req createOrderReq) (orderResp, error) {
	var out orderResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/orders", req, &out); err != nil {
		return orderResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) getOrder(ctx context.Context, baseURL, id string) (orderResp, error) {
	var out orderResp
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/orders/"+id, nil, &out); err != nil {
		return orderResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) cancelOrder(ctx context.Context, baseURL, id string) (orderResp, error) {
	var out orderResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/orders/"+id+"/cancel", nil, &out); err != nil {
		return orderResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) waitOrderStatus(ctx context.Context, baseURL, id, wantStatus string) error {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last orderResp
	for {
		got, err := sr.getOrder(ctx, baseURL, id)
		if err == nil {
			last = got
			if got.Status == wantStatus {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait order %s status %q (last %q): %w", id, wantStatus, last.Status, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) publishOrderEvent(ctx context.Context, orderID, tenantID, eventType, eventID string) error {
	raw, err := json.Marshal(orderEvent{
		EventID:    eventID,
		OrderID:    orderID,
		TenantID:   tenantID,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("%s.%s.%s", sr.cfg.OrderSubjectPrefix, tenantID, eventType)
	return sr.cfg.Publisher.Publish(ctx, subject, raw)
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, targetURL string, in, out any) error {
	resp, err := sr.sendJSONRequest(ctx, method, targetURL, in)
	if err != nil {
		return err
	}
	defer closeQuietly(resp.Body)

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if out != nil && len(respBytes) > 0 {
		return json.Unmarshal(respBytes, out)
	}
	return nil
}

func (sr *suiteRunner) doJSONStatusCode(ctx context.Context, method, targetURL string, in any) (int, error) {
	resp, err := sr.sendJSONRequest(ctx, method, targetURL, in)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(resp.Body)
	if _, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20)); copyErr != nil {
		return resp.StatusCode, copyErr
	}
	return resp.StatusCode, nil
}

func (sr *suiteRunner) sendJSONRequest(ctx context.Context, method, targetURL string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	return sr.cfg.HTTPClient.Do(req)
}

func assertSameIdempotencyKey(recs []WebhookRecord) error {
	if len(recs) == 0 {
		return errors.New("no dispatches recorded")
	}
	first := recs[0].IdempotencyKey
	if first == "" {
		return errors.New("empty Idempotency-Key header")
	}
	for i := 1; i < len(recs); i++ {
		if recs[i].IdempotencyKey != first {
			return fmt.Errorf("Idempotency-Key mismatch: %q vs %q", first, recs[i].IdempotencyKey)
		}
	}
	return nil
}
