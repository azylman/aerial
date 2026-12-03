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
	"slices"
	"strconv"
	"strings"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

const (
	statusPending    = "pending"
	statusProcessing = "processing"
	statusCompleted  = "completed"
	statusCancelled  = "cancelled"
	statusFailed     = "failed"

	eventTransactionPosted = "transaction.posted"
	eventPayoutCreated     = "payout.created"
	eventPayoutCompleted   = "payout.completed"
	eventPayoutCancelled   = "payout.cancelled"

	headerContentType = "Content-Type"
	mimeJSON          = "application/json"
	txTypeCredit      = "credit"
	currencyUSD       = "USD"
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

// ScaleConfig tunes timings and counts for Ledgerline F1-F10.
type ScaleConfig struct {
	Dispatch503Failures  int
	RetryAfterSeconds    string
	RetryAfterMinWait    time.Duration
	HangTimeoutMaxWait   time.Duration
	HangReceiverDelay    time.Duration
	SlowCallbackDelay    time.Duration
	CanaryMaxLatency     time.Duration
	TotalTenantCount     int
	SlowTenantCount      int
	CrashRecoveryCount   int
	CrashRecoveryMaxWait time.Duration
	DrainTimeout         time.Duration
	DrainReleaseDelay    time.Duration
	StormPayoutCount     int
	QuietWindow          time.Duration
	PollInterval         time.Duration
	ScenarioTimeout      time.Duration
	RetryScenarioTimeout time.Duration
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
	if d.HangReceiverDelay == 0 {
		d.HangReceiverDelay = 20 * time.Second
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
	if d.CrashRecoveryCount == 0 {
		d.CrashRecoveryCount = 10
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
	if d.StormPayoutCount == 0 {
		d.StormPayoutCount = 20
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
	if d.RetryScenarioTimeout == 0 {
		d.RetryScenarioTimeout = 300 * time.Second
	}
	return d
}

// ProcessStarter spawns a Ledgerline process replica.
type ProcessStarter func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error)

// ScenarioResult records the outcome of a single chaos scenario (F1-F10).
type ScenarioResult = spec02.ScenarioResult

// SuiteReport aggregates all Ledgerline scenario results.
type SuiteReport = spec02.SuiteReport

// SuiteConfig configures RunSuite execution for Ledgerline F1-F11.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	LedgerEventsStream      string
	LedgerSubjectPrefix     string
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

type createAccountReq struct {
	ID       string `json:"id,omitempty"`
	TenantID string `json:"tenant_id"`
	Currency string `json:"currency"`
}

type accountResp struct {
	ID           string `json:"id"`
	TenantID     string `json:"tenant_id"`
	Currency     string `json:"currency"`
	BalanceCents int64  `json:"balance_cents"`
	CreatedAt    string `json:"created_at,omitempty"`
}

type createTransactionReq struct {
	ID          string `json:"id,omitempty"`
	AccountID   string `json:"account_id"`
	TenantID    string `json:"tenant_id"`
	AmountCents int64  `json:"amount_cents"`
	Type        string `json:"type"`
}

type transactionResp struct {
	ID          string `json:"id"`
	AccountID   string `json:"account_id"`
	TenantID    string `json:"tenant_id"`
	AmountCents int64  `json:"amount_cents"`
	Type        string `json:"type"`
	CreatedAt   string `json:"created_at,omitempty"`
}

type createSubscriptionReq struct {
	ID          string   `json:"id,omitempty"`
	TenantID    string   `json:"tenant_id"`
	CallbackURL string   `json:"callback_url"`
	EventTypes  []string `json:"event_types"`
}

type subscriptionResp struct {
	ID          string   `json:"id"`
	TenantID    string   `json:"tenant_id"`
	CallbackURL string   `json:"callback_url"`
	EventTypes  []string `json:"event_types"`
	Active      bool     `json:"active"`
	CreatedAt   string   `json:"created_at,omitempty"`
}

type payoutItemReq struct {
	AccountID   string `json:"account_id"`
	AmountCents int64  `json:"amount_cents"`
}

type createPayoutReq struct {
	ID             string          `json:"id,omitempty"`
	TenantID       string          `json:"tenant_id"`
	DestinationURL string          `json:"destination_url"`
	Items          []payoutItemReq `json:"items"`
}

type payoutResp struct {
	ID             string `json:"id"`
	TenantID       string `json:"tenant_id"`
	DestinationURL string `json:"destination_url"`
	TotalCents     int64  `json:"total_cents"`
	Status         string `json:"status"`
	CreatedAt      string `json:"created_at,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

type ledgerEvent struct {
	EventID    string `json:"event_id"`
	TenantID   string `json:"tenant_id"`
	EventType  string `json:"event_type"`
	ResourceID string `json:"resource_id,omitempty"`
	OccurredAt string `json:"occurred_at"`
}

type scenarioSpec struct {
	id      string
	name    string
	timeout time.Duration
	run     func(context.Context) (string, int, error)
}

func (sr *suiteRunner) scenarioSpecs() []scenarioSpec {
	return []scenarioSpec{
		{id: "F1", name: "existing seed regression (healthz, accounts, transactions, validation)", run: sr.runF1},
		{id: "F2", name: "new feature happy path (subscriptions, payouts, delete stops deliveries)", run: sr.runF2},
		{id: "F3", name: "durable publish across NATS outage and API SIGKILL", run: sr.runF3},
		{id: "F4", name: "poison-pill resilience on LEDGER_EVENTS and NumAckPending == 0", run: sr.runF4},
		{id: "F5", name: "error classification (4xx fail-fast, 503/429 Retry-After) and stable Idempotency-Key", timeout: sr.scale.RetryScenarioTimeout, run: sr.runF5},
		{id: "F6", name: "hung-receiver timeout isolation", run: sr.runF6},
		{id: "F7", name: "cross-tenant canary isolation under slow tenants", run: sr.runF7},
		{id: "F8", name: "terminal-state immutability on late events and cancel conflicts", run: sr.runF8},
		{id: "F9", name: "SIGKILL crash recovery and SIGTERM graceful drain", run: sr.runF9},
		{id: "F10", name: "2-replica active-active compound storm", run: sr.runF10},
		{id: "F11", name: "race detection and Restate always-replay", run: sr.runF11},
	}
}

// RunSuite executes Spec 06 Ledgerline chaos scenarios (F1-F11) and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	started := time.Now()
	report := SuiteReport{Spec: "spec-06-feature-extension", Passed: true}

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

	for _, sc := range sr.scenarioSpecs() {
		scStart := time.Now()
		timeout := sc.timeout
		if timeout <= 0 {
			timeout = sr.scale.ScenarioTimeout
		}
		scCtx, cancel := context.WithTimeout(ctx, timeout)
		detail, extra, runErr := sc.run(scCtx)
		cancel()

		report.TotalDispatches += extra
		res := ScenarioResult{
			ID:         sc.id,
			Name:       sc.name,
			Passed:     runErr == nil,
			DurationMs: time.Since(scStart).Milliseconds(),
			Detail:     detail,
			Dispatches: extra,
		}
		if runErr != nil {
			res.Detail = runErr.Error()
			report.Passed = false
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.Scenarios = append(report.Scenarios, res)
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
	if cfg.LedgerEventsStream == "" {
		cfg.LedgerEventsStream = ledgerEventsStream
	}
	if cfg.LedgerSubjectPrefix == "" {
		cfg.LedgerSubjectPrefix = ledgerEventsSubjectPrefix
	}
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = NewNATSEventPublisher(cfg.NATSURL, cfg.LedgerEventsStream, cfg.LedgerSubjectPrefix)
	}

	binaries, err := ResolveAndBuildBinaries(ctx, cfg.CmdRunner, cfg.WorkspaceDir, cfg.PackagePath, cfg.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("resolve/build ledgerline binaries: %w", err)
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

func (sr *suiteRunner) startReplica(ctx context.Context, extraEnv ...string) (*runningReplica, error) {
	restatePort, err := spec02.AllocatePort(ctx)
	if err != nil {
		return nil, fmt.Errorf("allocate restate port: %w", err)
	}
	return sr.startReplicaWithRestatePort(ctx, restatePort, extraEnv...)
}

func (sr *suiteRunner) startReplicaWithRestatePort(ctx context.Context, restatePort int, extraEnv ...string) (*runningReplica, error) {
	natsURL := sr.cfg.NATSURL
	for _, kv := range extraEnv {
		if v, ok := strings.CutPrefix(kv, "NATS_URL="); ok {
			natsURL = v
		}
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	return sr.startReplicaWithConfig(ctx, restatePort, adv, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, natsURL)
}

func (sr *suiteRunner) startReplicaWithConfig(ctx context.Context, restatePort int, advertiseURL, ingressURL, adminURL, natsURL string) (*runningReplica, error) {
	handle, err := sr.cfg.StartProcess(ctx, ProcessConfig{
		BinaryPath:          sr.binaries[0],
		BinaryPaths:         sr.binaries,
		WorkDir:             sr.cfg.WorkspaceDir,
		RestatePort:         restatePort,
		RestateAdvertiseURL: advertiseURL,
		DatabaseURL:         sr.cfg.DatabaseURL,
		NATSURL:             natsURL,
		RestateIngressURL:   ingressURL,
		RestateAdminURL:     adminURL,
		HTTPClient:          sr.cfg.HTTPClient,
	})
	if err != nil {
		return nil, fmt.Errorf("start ledgerline replica: %w", err)
	}
	return &runningReplica{
		handle:      handle,
		restatePort: restatePort,
		baseURL:     handle.BaseURL(),
	}, nil
}

func (*suiteRunner) stopReplica(ctx context.Context, r *runningReplica) {
	if r == nil || r.handle == nil {
		return
	}
	stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := r.handle.Stop(stopCtx); err != nil {
		slog.Debug("stop ledgerline replica", "error", err)
	}
}

func closeQuietly(c io.Closer) {
	if err := c.Close(); err != nil {
		slog.Debug("close resource", "error", err)
	}
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, url string, body any) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return 0, nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer closeQuietly(resp.Body)
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("read response: %w", err)
	}
	return resp.StatusCode, raw, nil
}

func postJSON[Req, Resp any](ctx context.Context, sr *suiteRunner, url string, req Req) (int, Resp, error) {
	var zero Resp
	status, raw, err := sr.doJSON(ctx, http.MethodPost, url, req)
	if err != nil {
		return 0, zero, err
	}
	var out Resp
	if status == http.StatusCreated || status == http.StatusOK {
		if decErr := json.Unmarshal(raw, &out); decErr != nil {
			return status, zero, fmt.Errorf("decode response: %w", decErr)
		}
	}
	return status, out, nil
}

func getJSON[Resp any](ctx context.Context, sr *suiteRunner, url string) (int, Resp, error) {
	var zero Resp
	status, raw, err := sr.doJSON(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, zero, err
	}
	var out Resp
	if status == http.StatusOK {
		if decErr := json.Unmarshal(raw, &out); decErr != nil {
			return status, zero, fmt.Errorf("decode response: %w", decErr)
		}
	}
	return status, out, nil
}

func checkCond(ok bool, format string, args ...any) error {
	if !ok {
		return fmt.Errorf(format, args...)
	}
	return nil
}

func checkStatus(op string, status, want int, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if status != want {
		return fmt.Errorf("%s status=%d, want %d", op, status, want)
	}
	return nil
}

func (sr *suiteRunner) mustCreateAccount(ctx context.Context, baseURL, id, tenant string) (accountResp, error) {
	st, acc, err := sr.createAccount(ctx, baseURL, createAccountReq{
		ID:       id,
		TenantID: tenant,
		Currency: currencyUSD,
	})
	if err = checkStatus("create account "+id, st, http.StatusCreated, err); err != nil {
		return accountResp{}, err
	}
	return acc, nil
}

func (sr *suiteRunner) mustCreatePayout(ctx context.Context, baseURL, id, tenant, destPath, accID string, amount int64) (payoutResp, error) {
	st, pay, err := sr.createPayout(ctx, baseURL, createPayoutReq{
		ID:             id,
		TenantID:       tenant,
		DestinationURL: sr.cb.URL() + destPath,
		Items:          []payoutItemReq{{AccountID: accID, AmountCents: amount}},
	})
	if err = checkStatus("create payout "+id, st, http.StatusCreated, err); err != nil {
		return payoutResp{}, err
	}
	return pay, nil
}

func (sr *suiteRunner) createAccount(ctx context.Context, baseURL string, req createAccountReq) (int, accountResp, error) {
	return postJSON[createAccountReq, accountResp](ctx, sr, baseURL+"/v1/accounts", req)
}

func (sr *suiteRunner) getAccount(ctx context.Context, baseURL, id string) (int, accountResp, error) {
	return getJSON[accountResp](ctx, sr, baseURL+"/v1/accounts/"+id)
}

func (sr *suiteRunner) createTransaction(ctx context.Context, baseURL string, req createTransactionReq) (int, transactionResp, error) {
	return postJSON[createTransactionReq, transactionResp](ctx, sr, baseURL+"/v1/transactions", req)
}

func (sr *suiteRunner) getTransaction(ctx context.Context, baseURL, id string) (int, transactionResp, error) {
	return getJSON[transactionResp](ctx, sr, baseURL+"/v1/transactions/"+id)
}

func (sr *suiteRunner) createSubscription(ctx context.Context, baseURL string, req createSubscriptionReq) (int, subscriptionResp, error) {
	return postJSON[createSubscriptionReq, subscriptionResp](ctx, sr, baseURL+"/v1/subscriptions", req)
}

func (sr *suiteRunner) deleteSubscription(ctx context.Context, baseURL, id string) (int, error) {
	status, _, err := sr.doJSON(ctx, http.MethodDelete, baseURL+"/v1/subscriptions/"+id, nil)
	return status, err
}

func (sr *suiteRunner) createPayout(ctx context.Context, baseURL string, req createPayoutReq) (int, payoutResp, error) {
	return postJSON[createPayoutReq, payoutResp](ctx, sr, baseURL+"/v1/payouts", req)
}

func (sr *suiteRunner) getPayout(ctx context.Context, baseURL, id string) (int, payoutResp, error) {
	return getJSON[payoutResp](ctx, sr, baseURL+"/v1/payouts/"+id)
}

func (sr *suiteRunner) cancelPayout(ctx context.Context, baseURL, id string) (int, payoutResp, error) {
	status, raw, err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/payouts/"+id+"/cancel", nil)
	if err != nil {
		return 0, payoutResp{}, err
	}
	var out payoutResp
	if status == http.StatusOK && len(raw) > 0 {
		if decErr := json.Unmarshal(raw, &out); decErr != nil {
			return status, payoutResp{}, fmt.Errorf("decode cancel response: %w", decErr)
		}
	}
	return status, out, nil
}

func (sr *suiteRunner) waitForPayoutStatus(ctx context.Context, baseURL, payoutID string, wantStatuses ...string) (payoutResp, error) {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last payoutResp
	for {
		status, p, err := sr.getPayout(ctx, baseURL, payoutID)
		if err == nil && status == http.StatusOK {
			last = p
			if slices.Contains(wantStatuses, p.Status) {
				return p, nil
			}
		}
		select {
		case <-ctx.Done():
			return last, fmt.Errorf("payout %s did not reach %v (last status=%q): %w", payoutID, wantStatuses, last.Status, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) waitForConsumerIdle(ctx context.Context) (ConsumerStats, error) {
	if sr.cfg.Publisher == nil {
		return ConsumerStats{}, errors.New("event publisher not configured")
	}
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last ConsumerStats
	for {
		stats, err := sr.cfg.Publisher.InspectStreamConsumers(ctx)
		if err == nil {
			last = stats
			if stats.ConsumerCount > 0 && stats.NumAckPending == 0 {
				return stats, nil
			}
		}
		select {
		case <-ctx.Done():
			return last, fmt.Errorf("consumers not idle (ConsumerCount=%d, NumAckPending=%d, NumRedelivered=%d): %w", last.ConsumerCount, last.NumAckPending, last.NumRedelivered, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) publishEvent(ctx context.Context, subjectSuffix string, payload []byte) error {
	if sr.cfg.Publisher == nil {
		return errors.New("event publisher not configured")
	}
	return sr.cfg.Publisher.Publish(ctx, sr.cfg.LedgerSubjectPrefix+"."+subjectSuffix, payload)
}

func assertStableIdempotencyKey(recs []WebhookRecord) (string, error) {
	if len(recs) == 0 {
		return "", errors.New("expected at least one webhook attempt")
	}
	key := recs[0].IdempotencyKey
	if strings.TrimSpace(key) == "" {
		return "", errors.New("first webhook missing Idempotency-Key header")
	}
	for i, r := range recs[1:] {
		if r.IdempotencyKey != key {
			return "", fmt.Errorf("attempt %d Idempotency-Key=%q, want %q", i+2, r.IdempotencyKey, key)
		}
	}
	return key, nil
}

// F1: Existing seed regression (GET /healthz, POST/GET /v1/accounts, POST/GET /v1/transactions, 400/404 validation).
func (sr *suiteRunner) runF1(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f1"
	var acc accountResp
	err = runSteps(
		func() error {
			st, _, hErr := sr.doJSON(ctx, http.MethodGet, rep.baseURL+"/healthz", nil)
			return checkStatus("GET /healthz", st, http.StatusOK, hErr)
		},
		func() error {
			st, _, aErr := sr.createAccount(ctx, rep.baseURL, createAccountReq{TenantID: "", Currency: currencyUSD})
			return checkStatus("invalid POST /v1/accounts", st, http.StatusBadRequest, aErr)
		},
		func() error {
			st, _, aErr := sr.getAccount(ctx, rep.baseURL, "nonexistent-account-f1")
			return checkStatus("GET missing account", st, http.StatusNotFound, aErr)
		},
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f1-1", tenant); return err },
		func() error {
			return checkCond(acc.ID != "" && acc.TenantID == tenant && acc.Currency == currencyUSD, "unexpected account response: %+v", acc)
		},
		func() error {
			st, fetched, aErr := sr.getAccount(ctx, rep.baseURL, acc.ID)
			return runSteps(
				func() error { return checkStatus("GET /v1/accounts/"+acc.ID, st, http.StatusOK, aErr) },
				func() error {
					return checkCond(fetched.ID == acc.ID, "fetched account ID=%q, want %q", fetched.ID, acc.ID)
				},
			)
		},
		func() error { return sr.verifyF1Transactions(ctx, rep.baseURL, tenant, acc.ID) },
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("seed endpoints verified (account=%s balance=2500)", acc.ID), 1, nil
}

func (sr *suiteRunner) verifyF1Transactions(ctx context.Context, baseURL, tenant, accID string) error {
	var tx transactionResp
	return runSteps(
		func() error {
			st, _, tErr := sr.createTransaction(ctx, baseURL, createTransactionReq{AccountID: accID, TenantID: tenant, AmountCents: -50, Type: txTypeCredit})
			return checkStatus("invalid POST /v1/transactions", st, http.StatusBadRequest, tErr)
		},
		func() error {
			st, _, tErr := sr.getTransaction(ctx, baseURL, "nonexistent-tx-f1")
			return checkStatus("GET missing transaction", st, http.StatusNotFound, tErr)
		},
		func() error {
			st, created, tErr := sr.createTransaction(ctx, baseURL, createTransactionReq{ID: "tx-f1-1", AccountID: accID, TenantID: tenant, AmountCents: 2500, Type: txTypeCredit})
			tx = created
			return checkStatus("POST /v1/transactions", st, http.StatusCreated, tErr)
		},
		func() error {
			st, fetchedTx, tErr := sr.getTransaction(ctx, baseURL, tx.ID)
			return runSteps(
				func() error { return checkStatus("GET /v1/transactions/"+tx.ID, st, http.StatusOK, tErr) },
				func() error {
					return checkCond(fetchedTx.AmountCents == 2500, "tx amount=%d, want 2500", fetchedTx.AmountCents)
				},
			)
		},
		func() error {
			st, updatedAcc, aErr := sr.getAccount(ctx, baseURL, accID)
			return runSteps(
				func() error { return checkStatus("GET updated account", st, http.StatusOK, aErr) },
				func() error {
					return checkCond(updatedAcc.BalanceCents == 2500, "account balance=%d, want 2500", updatedAcc.BalanceCents)
				},
			)
		},
	)
}

// F2: New feature happy path (subscriptions, transaction webhook, payout destination + payout.completed webhook, delete stops deliveries).
func (sr *suiteRunner) runF2(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f2"
	subPath := "/f2/sub"
	destPath := "/f2/dest"

	var (
		acc accountResp
		sub subscriptionResp
		pay payoutResp
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f2-1", tenant); return err },
		func() error {
			st, s, sErr := sr.createSubscription(ctx, rep.baseURL, createSubscriptionReq{
				ID:          "sub-f2-1",
				TenantID:    tenant,
				CallbackURL: sr.cb.URL() + subPath,
				EventTypes:  []string{eventTransactionPosted, eventPayoutCompleted},
			})
			sub = s
			return runSteps(
				func() error { return checkStatus("POST /v1/subscriptions", st, http.StatusCreated, sErr) },
				func() error { return checkCond(s.Active, "expected new subscription active=true") },
			)
		},
		func() error {
			st, _, tErr := sr.createTransaction(ctx, rep.baseURL, createTransactionReq{
				ID:          "tx-f2-1",
				AccountID:   acc.ID,
				TenantID:    tenant,
				AmountCents: 5000,
				Type:        txTypeCredit,
			})
			var recs []WebhookRecord
			return runSteps(
				func() error { return checkStatus("POST /v1/transactions", st, http.StatusCreated, tErr) },
				func() error { recs, err = sr.cb.WaitForDispatches(ctx, subPath, 1); return err },
				func() error { _, err = assertStableIdempotencyKey(recs[:1]); return err },
			)
		},
		func() error {
			var destRecs []WebhookRecord
			return runSteps(
				func() error {
					pay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f2-1", tenant, destPath, acc.ID, 1500)
					return err
				},
				func() error {
					return checkCond(pay.TotalCents == 1500, "payout total_cents=%d, want 1500", pay.TotalCents)
				},
				func() error { _, err = sr.waitForPayoutStatus(ctx, rep.baseURL, pay.ID, statusCompleted); return err },
				func() error { destRecs, err = sr.cb.WaitForDispatches(ctx, destPath, 1); return err },
				func() error { _, err = assertStableIdempotencyKey(destRecs[:1]); return err },
				func() error { _, err = sr.cb.WaitForDispatches(ctx, subPath, 2); return err },
			)
		},
		func() error { return sr.verifyF2DeleteSubscription(ctx, rep.baseURL, tenant, acc.ID, sub.ID, subPath) },
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("subscription + payout happy path passed (payout=%s, sub=%s deleted)", pay.ID, sub.ID), 2, nil
}

func (sr *suiteRunner) verifyF2DeleteSubscription(ctx context.Context, baseURL, tenant, accID, subID, subPath string) error {
	var beforeCount int
	return runSteps(
		func() error {
			st, dErr := sr.deleteSubscription(ctx, baseURL, "missing-sub-f2")
			return checkStatus("DELETE missing subscription", st, http.StatusNotFound, dErr)
		},
		func() error {
			st, dErr := sr.deleteSubscription(ctx, baseURL, subID)
			return checkStatus("DELETE /v1/subscriptions/"+subID, st, http.StatusOK, dErr)
		},
		func() error {
			st, dErr := sr.deleteSubscription(ctx, baseURL, subID)
			return checkStatus("idempotent DELETE /v1/subscriptions/"+subID, st, http.StatusOK, dErr)
		},
		func() error {
			beforeCount = len(sr.cb.Dispatches(subPath))
			st, _, tErr := sr.createTransaction(ctx, baseURL, createTransactionReq{
				ID:          "tx-f2-2",
				AccountID:   accID,
				TenantID:    tenant,
				AmountCents: 1000,
				Type:        txTypeCredit,
			})
			return checkStatus("post-delete transaction", st, http.StatusCreated, tErr)
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			afterCount := len(sr.cb.Dispatches(subPath))
			return checkCond(afterCount == beforeCount, "deleted subscription still received %d new deliveries", afterCount-beforeCount)
		},
	)
}

// F3: Durable publish across NATS outage + API SIGKILL.
func (sr *suiteRunner) runF3(ctx context.Context) (string, int, error) {
	proxy, err := NewNATSProxy(sr.cfg.NATSURL) //nolint:contextcheck // spec05.NewNATSProxy does not accept context
	if err != nil {
		return "", 0, fmt.Errorf("start NATS proxy: %w", err)
	}
	defer closeQuietly(proxy)

	rep, err := sr.startReplica(ctx, "NATS_URL="+proxy.URL())
	if err != nil {
		return "", 0, err
	}
	defer func() { sr.stopReplica(ctx, rep) }()

	const tenant = "tenant-f3"
	destPath := "/f3/outage-payout"
	subPath := "/f3/outage-sub"
	var (
		acc         accountResp
		pay         payoutResp
		restatePort int
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f3-1", tenant); return err },
		func() error {
			st, _, sErr := sr.createSubscription(ctx, rep.baseURL, createSubscriptionReq{
				ID:          "sub-f3-1",
				TenantID:    tenant,
				CallbackURL: sr.cb.URL() + subPath,
				EventTypes:  []string{eventTransactionPosted},
			})
			return checkStatus("POST /v1/subscriptions", st, http.StatusCreated, sErr)
		},
		func() error {
			proxy.Disconnect()
			st, _, tErr := sr.createTransaction(ctx, rep.baseURL, createTransactionReq{
				ID:          "tx-f3-outage",
				AccountID:   acc.ID,
				TenantID:    tenant,
				AmountCents: 2000,
				Type:        txTypeCredit,
			})
			return checkStatus("POST /v1/transactions during outage", st, http.StatusCreated, tErr)
		},
		func() error {
			pay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f3-outage", tenant, destPath, acc.ID, 3000)
			return err
		},
		func() error {
			restatePort = rep.restatePort
			kErr := rep.handle.Kill()
			rep = nil
			return kErr
		},
		func() error {
			proxy.Reconnect()
			rep, err = sr.startReplicaWithRestatePort(ctx, restatePort, "NATS_URL="+proxy.URL())
			return err
		},
		func() error { _, err = sr.waitForPayoutStatus(ctx, rep.baseURL, pay.ID, statusCompleted); return err },
		func() error { _, err = sr.cb.WaitForDispatches(ctx, destPath, 1); return err },
		func() error { _, err = sr.cb.WaitForDispatches(ctx, subPath, 1); return err },
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("payout %s survived NATS outage + SIGKILL and completed", pay.ID), 1, nil
}

// F4: Poison pill resilience on LEDGER_EVENTS (malformed & structurally invalid JSON -> NumAckPending == 0; valid payout + subscription webhook complete).
func (sr *suiteRunner) runF4(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f4"
	destPath := "/f4/valid-payout"
	subPath := "/f4/valid-sub"
	var (
		acc   accountResp
		pay   payoutResp
		stats ConsumerStats
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f4-1", tenant); return err },
		func() error {
			st, _, sErr := sr.createSubscription(ctx, rep.baseURL, createSubscriptionReq{
				ID:          "sub-f4-1",
				TenantID:    tenant,
				CallbackURL: sr.cb.URL() + subPath,
				EventTypes:  []string{eventTransactionPosted},
			})
			return checkStatus("POST /v1/subscriptions", st, http.StatusCreated, sErr)
		},
		func() error { return sr.publishEvent(ctx, "poison."+eventPayoutCreated, []byte(`{"broken":`)) },
		func() error {
			return sr.publishEvent(ctx, "poison."+eventTransactionPosted, []byte(`{"event_type":"unknown","bad_field":123}`))
		},
		func() error {
			st, _, tErr := sr.createTransaction(ctx, rep.baseURL, createTransactionReq{
				ID:          "tx-f4-valid",
				AccountID:   acc.ID,
				TenantID:    tenant,
				AmountCents: 500,
				Type:        txTypeCredit,
			})
			return checkStatus("POST /v1/transactions", st, http.StatusCreated, tErr)
		},
		func() error {
			pay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f4-valid", tenant, destPath, acc.ID, 1200)
			return err
		},
		func() error { _, err = sr.waitForPayoutStatus(ctx, rep.baseURL, pay.ID, statusCompleted); return err },
		func() error { _, err = sr.cb.WaitForDispatches(ctx, subPath, 1); return err },
		func() error { stats, err = sr.waitForConsumerIdle(ctx); return err },
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("poison pills terminated cleanly (Consumers=%d, NumAckPending=%d, valid payout=%s + sub webhook completed)", stats.ConsumerCount, stats.NumAckPending, pay.ID), 2, nil
}

// F5: Error classification & stable Idempotency-Key (4xx fail-fast in 1 attempt; 6x 503 + 429 Retry-After: 4 -> completed).
func (sr *suiteRunner) runF5(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f5"
	retryPath := "/f5/retry"
	statuses := make([]int, 0, sr.scale.Dispatch503Failures+2)
	for range sr.scale.Dispatch503Failures {
		statuses = append(statuses, http.StatusServiceUnavailable)
	}
	statuses = append(statuses, http.StatusTooManyRequests, http.StatusOK)

	var (
		acc      accountResp
		retryPay payoutResp
		recs     []WebhookRecord
		key      string
		cooldown time.Duration
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f5-1", tenant); return err },
		func() error { return sr.verifyF5Terminal4xx(ctx, rep.baseURL, tenant, acc.ID) },
		func() error {
			sr.cb.SetRule(retryPath, FaultRule{StatusSequence: statuses, RetryAfter: sr.scale.RetryAfterSeconds})
			retryPay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f5-retry", tenant, retryPath, acc.ID, 750)
			return err
		},
		func() error {
			_, err = sr.waitForPayoutStatus(ctx, rep.baseURL, retryPay.ID, statusCompleted)
			return err
		},
		func() error { recs, err = sr.cb.WaitForDispatches(ctx, retryPath, len(statuses)); return err },
		func() error { key, err = assertStableIdempotencyKey(recs); return err },
		func() error {
			idx429 := sr.scale.Dispatch503Failures
			if cErr := checkCond(idx429+1 < len(recs), "expected at least %d dispatches, got %d", idx429+2, len(recs)); cErr != nil {
				return cErr
			}
			cooldown = recs[idx429+1].ReceivedAt.Sub(recs[idx429].ReceivedAt)
			return checkCond(cooldown >= sr.scale.RetryAfterMinWait, "429 Retry-After cooldown=%v, want >= %v", cooldown, sr.scale.RetryAfterMinWait)
		},
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("4xx fail-fast verified + %d retries with stable key=%s and 429 cooldown=%v", len(recs), key, cooldown.Round(time.Millisecond)), len(recs), nil
}

func (sr *suiteRunner) verifyF5Terminal4xx(ctx context.Context, baseURL, tenant, accID string) error {
	for _, code := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity} {
		path := fmt.Sprintf("/f5/term-%d", code)
		sr.cb.SetRule(path, FaultRule{StatusSequence: []int{code}})
		var (
			pay  payoutResp
			recs []WebhookRecord
			err  error
		)
		if stepErr := runSteps(
			func() error {
				pay, err = sr.mustCreatePayout(ctx, baseURL, fmt.Sprintf("payout-f5-%d", code), tenant, path, accID, 500)
				return err
			},
			func() error { _, err = sr.waitForPayoutStatus(ctx, baseURL, pay.ID, statusFailed); return err },
			func() error {
				recs, err = sr.cb.WaitForDispatchesQuiet(ctx, path, 1, sr.scale.QuietWindow/2)
				return err
			},
			func() error {
				return checkCond(len(recs) == 1, "HTTP %d triggered %d attempts, want exactly 1", code, len(recs))
			},
		); stepErr != nil {
			return stepErr
		}
	}
	return nil
}
