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
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

const (
	statusPending   = "pending"
	statusRunning   = "running"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusCancelled = "cancelled"

	eventItemCompleted = "item.completed"
	eventItemFailed    = "item.failed"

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

// ScaleConfig tunes timings and counts for Relay Q1-Q10.
type ScaleConfig struct {
	Dispatch503Failures  int
	RetryAfterSeconds    string
	RetryAfterMinWait    time.Duration
	ItemTimeoutSeconds   int
	ItemTimeoutMaxWait   time.Duration
	CrashRecoveryMaxWait time.Duration
	DrainTimeout         time.Duration
	ScaleKeyCount        int
	SlowCallbackDelay    time.Duration
	CanaryMaxLatency     time.Duration
	QuietWindow          time.Duration
	PollInterval         time.Duration
	ScenarioTimeout      time.Duration
}

func (s ScaleConfig) withDefaults() ScaleConfig {
	d := s
	if d.Dispatch503Failures == 0 {
		d.Dispatch503Failures = 4
	}
	if d.RetryAfterSeconds == "" {
		d.RetryAfterSeconds = "1"
	}
	if d.RetryAfterMinWait == 0 {
		d.RetryAfterMinWait = 800 * time.Millisecond
	}
	if d.ItemTimeoutSeconds == 0 {
		d.ItemTimeoutSeconds = 2
	}
	if d.ItemTimeoutMaxWait == 0 {
		d.ItemTimeoutMaxWait = 12 * time.Second
	}
	if d.CrashRecoveryMaxWait == 0 {
		d.CrashRecoveryMaxWait = 15 * time.Second
	}
	if d.DrainTimeout == 0 {
		d.DrainTimeout = 10 * time.Second
	}
	if d.ScaleKeyCount == 0 {
		d.ScaleKeyCount = 30
	}
	if d.SlowCallbackDelay == 0 {
		d.SlowCallbackDelay = 2 * time.Second
	}
	if d.CanaryMaxLatency == 0 {
		d.CanaryMaxLatency = 1500 * time.Millisecond
	}
	if d.QuietWindow == 0 {
		d.QuietWindow = 1500 * time.Millisecond
	}
	if d.PollInterval == 0 {
		d.PollInterval = 50 * time.Millisecond
	}
	if d.ScenarioTimeout == 0 {
		d.ScenarioTimeout = 120 * time.Second
	}
	return d
}

// ProcessStarter spawns a Relay process replica.
type ProcessStarter func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error)

// ScenarioResult records the outcome of a single chaos scenario (Q1-Q10).
type ScenarioResult = spec02.ScenarioResult

// SuiteReport aggregates all Relay scenario results.
type SuiteReport = spec02.SuiteReport

// SuiteConfig configures RunSuite execution for Relay Q1-Q10.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	QueueEventsStream       string
	QueueSubjectPrefix      string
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

type createItemReq struct {
	ID               string         `json:"id,omitempty"`
	IdempotencyKey   string         `json:"idempotency_key,omitempty"`
	CallbackURL      string         `json:"callback_url"`
	Payload          map[string]any `json:"payload,omitempty"`
	SupersedePending bool           `json:"supersede_pending,omitempty"`
	TimeoutSeconds   int            `json:"timeout_seconds,omitempty"`
}

type itemResp struct {
	ID          string          `json:"id"`
	Key         string          `json:"key"`
	Status      string          `json:"status"`
	Sequence    int64           `json:"sequence"`
	AttemptID   string          `json:"attempt_id,omitempty"`
	CallbackURL string          `json:"callback_url,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	UpdatedAt   string          `json:"updated_at,omitempty"`
}

type completeItemReq struct {
	Status    string `json:"status"`
	AttemptID string `json:"attempt_id,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

type queueEvent struct {
	EventID    string `json:"event_id"`
	ItemID     string `json:"item_id"`
	Key        string `json:"key"`
	AttemptID  string `json:"attempt_id,omitempty"`
	EventType  string `json:"event_type"`
	OccurredAt string `json:"occurred_at"`
	Summary    string `json:"summary,omitempty"`
}

type scenarioSpec struct {
	id   string
	name string
	run  func(context.Context) (string, int, error)
}

func (sr *suiteRunner) scenarioSpecs() []scenarioSpec {
	return []scenarioSpec{
		{id: "Q1", name: "per-key FIFO serialization and cross-key parallelism", run: sr.runQ1},
		{id: "Q2", name: "duplicate submit idempotency and stale attempt_id event rejection", run: sr.runQ2},
		{id: "Q3", name: "in-flight cancellation and supersede_pending queue advancement", run: sr.runQ3},
		{id: "Q4", name: "terminal immutability against late events and callbacks", run: sr.runQ4},
		{id: "Q5", name: "poison NATS JetStream messages Term interleaved with valid events", run: sr.runQ5},
		{id: "Q6", name: "outbound error classification (400/404 terminal vs 503/429 retriable)", run: sr.runQ6},
		{id: "Q7", name: "item timeout_seconds unblocking next queued item", run: sr.runQ7},
		{id: "Q8", name: "mid-flight SIGKILL crash recovery and graceful SIGTERM drain", run: sr.runQ8},
		{id: "Q9", name: "race detector and Restate always-replay determinism", run: sr.runQ9},
		{id: "Q10", name: "2-replica active-active contention and 30-key canary isolation", run: sr.runQ10},
	}
}

// RunSuite executes Spec 03 Relay chaos scenarios (Q1-Q10) and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	started := time.Now()
	sr, err := buildSuiteRunner(ctx, cfg)
	if err != nil {
		return failedInitReport(started, err)
	}
	defer closeQuietly(sr.cb)
	return sr.runAll(ctx, started)
}

func failedInitReport(started time.Time, err error) SuiteReport {
	return SuiteReport{
		Spec:        "spec-03-relay",
		Passed:      false,
		FailedCount: 1,
		DurationMs:  time.Since(started).Milliseconds(),
		Scenarios: []ScenarioResult{{
			ID:     "INIT",
			Name:   "suite initialization",
			Passed: false,
			Detail: err.Error(),
		}},
	}
}

func (sr *suiteRunner) runAll(ctx context.Context, started time.Time) SuiteReport {
	specs := sr.scenarioSpecs()
	report := SuiteReport{
		Spec:      "spec-03-relay",
		Passed:    true,
		Scenarios: make([]ScenarioResult, 0, len(specs)),
	}
	for _, sp := range specs {
		res := sr.executeScenario(ctx, sp)
		report.Scenarios = append(report.Scenarios, res)
		report.TotalDispatches += res.Dispatches
		if res.Passed {
			report.PassedCount++
		} else {
			report.Passed = false
			report.FailedCount++
		}
	}
	report.DurationMs = time.Since(started).Milliseconds()
	return report
}

func (sr *suiteRunner) executeScenario(ctx context.Context, sp scenarioSpec) ScenarioResult {
	started := time.Now()
	scCtx, cancel := context.WithTimeout(ctx, sr.scale.ScenarioTimeout)
	defer cancel()

	detail, dispatches, err := sp.run(scCtx)
	if err != nil {
		detail = err.Error()
	}
	return ScenarioResult{
		ID:         sp.id,
		Name:       sp.name,
		Passed:     err == nil,
		DurationMs: time.Since(started).Milliseconds(),
		Detail:     detail,
		Dispatches: dispatches,
	}
}

func buildSuiteRunner(ctx context.Context, cfg SuiteConfig) (*suiteRunner, error) {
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
	if cfg.QueueEventsStream == "" {
		cfg.QueueEventsStream = queueEventsStream
	}
	if cfg.QueueSubjectPrefix == "" {
		cfg.QueueSubjectPrefix = queueEventsSubjectPrefix
	}
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = NewNATSEventPublisher(cfg.NATSURL, cfg.QueueEventsStream, cfg.QueueSubjectPrefix)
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
	restatePort, err := AllocatePort(ctx)
	if err != nil {
		return nil, err
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	return sr.startReplicaWithConfig(ctx, restatePort, adv, "", "")
}

func (sr *suiteRunner) startReplicaWithRestatePort(ctx context.Context, restatePort int, advertiseURL string) (*runningReplica, error) {
	return sr.startReplicaWithConfig(ctx, restatePort, advertiseURL, "", "")
}

func (sr *suiteRunner) startReplicaWithConfig(ctx context.Context, restatePort int, advertiseURL, restateIngress, restateAdmin string) (*runningReplica, error) {
	if restateIngress == "" {
		restateIngress = sr.cfg.RestateIngressURL
	}
	if restateAdmin == "" {
		restateAdmin = sr.cfg.RestateAdminURL
	}
	handle, err := sr.cfg.StartProcess(ctx, ProcessConfig{
		BinaryPath:          sr.binaries[0],
		BinaryPaths:         sr.binaries,
		WorkDir:             sr.cfg.WorkspaceDir,
		RestatePort:         restatePort,
		RestateAdvertiseURL: advertiseURL,
		DatabaseURL:         sr.cfg.DatabaseURL,
		NATSURL:             sr.cfg.NATSURL,
		RestateIngressURL:   restateIngress,
		RestateAdminURL:     restateAdmin,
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

func (sr *suiteRunner) waitAllDispatches(ctx context.Context, paths ...string) error {
	for _, p := range paths {
		if _, err := sr.cb.WaitForDispatches(ctx, p, 1); err != nil {
			return fmt.Errorf("wait %s dispatch: %w", p, err)
		}
	}
	return nil
}

func (sr *suiteRunner) assertNoDispatches(label string, paths ...string) error {
	for _, p := range paths {
		if len(sr.cb.Dispatches(p)) != 0 {
			return fmt.Errorf("%s (%s)", label, p)
		}
	}
	return nil
}

func assertSameIdempotencyKey(recs []DispatchRecord) error {
	if len(recs) == 0 {
		return errors.New("expected at least one dispatch record")
	}
	key := recs[0].IdempotencyKey
	if key == "" {
		return errors.New("dispatch missing non-empty Idempotency-Key header")
	}
	for i := 1; i < len(recs); i++ {
		if recs[i].IdempotencyKey != key {
			return fmt.Errorf("Idempotency-Key changed across retries: attempt 0=%q, attempt %d=%q", key, i, recs[i].IdempotencyKey)
		}
	}
	return nil
}

func (sr *suiteRunner) createItem(ctx context.Context, baseURL, key string, req createItemReq) (itemResp, error) {
	var resp itemResp
	target := strings.TrimRight(baseURL, "/") + "/v1/keys/" + url.PathEscape(key) + "/items"
	if err := sr.doJSON(ctx, http.MethodPost, target, req, &resp); err != nil {
		return itemResp{}, err
	}
	return resp, nil
}

func (sr *suiteRunner) listItems(ctx context.Context, baseURL, key string) ([]itemResp, error) {
	var resp []itemResp
	target := strings.TrimRight(baseURL, "/") + "/v1/keys/" + url.PathEscape(key) + "/items"
	if err := sr.doJSON(ctx, http.MethodGet, target, nil, &resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (sr *suiteRunner) getItem(ctx context.Context, baseURL, itemID string) (itemResp, error) {
	var resp itemResp
	target := strings.TrimRight(baseURL, "/") + "/v1/items/" + url.PathEscape(itemID)
	if err := sr.doJSON(ctx, http.MethodGet, target, nil, &resp); err != nil {
		return itemResp{}, err
	}
	return resp, nil
}

func (sr *suiteRunner) cancelItem(ctx context.Context, baseURL, itemID string) error {
	target := strings.TrimRight(baseURL, "/") + "/v1/items/" + url.PathEscape(itemID) + "/cancel"
	return sr.doJSON(ctx, http.MethodPost, target, nil, nil)
}

func (sr *suiteRunner) cancelActive(ctx context.Context, baseURL, key string) error {
	target := strings.TrimRight(baseURL, "/") + "/v1/keys/" + url.PathEscape(key) + "/cancel-active"
	status, err := sr.doJSONStatusCode(ctx, http.MethodPost, target, nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("POST %s returned %d", target, status)
	}
	return nil
}

func (sr *suiteRunner) completeItem(ctx context.Context, baseURL, itemID string, req completeItemReq) error {
	target := strings.TrimRight(baseURL, "/") + "/v1/items/" + url.PathEscape(itemID) + "/complete"
	return sr.doJSON(ctx, http.MethodPost, target, req, nil)
}

func (sr *suiteRunner) waitItemStatus(ctx context.Context, baseURL, itemID, wantStatus string) error {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last itemResp
	for {
		got, err := sr.getItem(ctx, baseURL, itemID)
		if err == nil {
			last = got
			if got.Status == wantStatus {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait item %s status %q (last=%q): %w", itemID, wantStatus, last.Status, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) publishItemEvent(ctx context.Context, key, itemID, attemptID, eventType, eventID string) error {
	ev := queueEvent{
		EventID:    eventID,
		ItemID:     itemID,
		Key:        key,
		AttemptID:  attemptID,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("%s.%s.%s", sr.cfg.QueueSubjectPrefix, key, eventType)
	return sr.cfg.Publisher.Publish(ctx, subject, body)
}

func (sr *suiteRunner) doJSON(ctx context.Context, method, targetURL string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer closeQuietly(resp.Body)
	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	if out != nil && len(bytes.TrimSpace(rawResp)) > 0 {
		if err := json.Unmarshal(rawResp, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, targetURL, err)
		}
	}
	return nil
}

func (sr *suiteRunner) doJSONStatusCode(ctx context.Context, method, targetURL string, reqBody any) (int, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return 0, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return 0, err
	}
	if reqBody != nil {
		req.Header.Set(headerContentType, mimeJSON)
	}
	resp, err := sr.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer closeQuietly(resp.Body)
	if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
		return resp.StatusCode, copyErr
	}
	return resp.StatusCode, nil
}

type itemCreateSpec struct {
	key string
	req createItemReq
}

func (sr *suiteRunner) createItems(ctx context.Context, baseURL string, specs ...itemCreateSpec) ([]itemResp, error) {
	out := make([]itemResp, 0, len(specs))
	for i, sp := range specs {
		it, err := sr.createItem(ctx, baseURL, sp.key, sp.req)
		if err != nil {
			return nil, fmt.Errorf("create item %d (%s): %w", i, sp.key, err)
		}
		out = append(out, it)
	}
	return out, nil
}

func (sr *suiteRunner) assertItemStatus(ctx context.Context, baseURL, itemID, wantStatus string) error {
	got, err := sr.getItem(ctx, baseURL, itemID)
	if err != nil {
		return err
	}
	if got.Status != wantStatus {
		return fmt.Errorf("item %s status=%q, want %q", itemID, got.Status, wantStatus)
	}
	return nil
}

func (sr *suiteRunner) assertSequenceOrder(ctx context.Context, baseURL, key string, wantCount int) error {
	items, err := sr.listItems(ctx, baseURL, key)
	if err != nil {
		return fmt.Errorf("list %s items: %w", key, err)
	}
	if len(items) != wantCount {
		return fmt.Errorf("expected %d items on %s, got %d", wantCount, key, len(items))
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Sequence >= items[i].Sequence {
			return fmt.Errorf("expected strictly increasing sequences on %s, got %d >= %d", key, items[i-1].Sequence, items[i].Sequence)
		}
	}
	return nil
}

func (sr *suiteRunner) runQ1(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const (
		keyA = "q1-key-a"
		keyB = "q1-key-b"
	)
	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: keyA, req: createItemReq{CallbackURL: sr.cb.URL() + "/q1/a1"}},
		itemCreateSpec{key: keyA, req: createItemReq{CallbackURL: sr.cb.URL() + "/q1/a2"}},
		itemCreateSpec{key: keyA, req: createItemReq{CallbackURL: sr.cb.URL() + "/q1/a3"}},
		itemCreateSpec{key: keyB, req: createItemReq{CallbackURL: sr.cb.URL() + "/q1/b1"}},
		itemCreateSpec{key: keyB, req: createItemReq{CallbackURL: sr.cb.URL() + "/q1/b2"}},
	)
	if err != nil {
		return "", 0, err
	}
	a1, a2, a3, b1, b2 := items[0], items[1], items[2], items[3], items[4]

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/q1/a1", "/q1/b1") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			return sr.assertNoDispatches("queued items dispatched while head running", "/q1/a2", "/q1/a3", "/q1/b2")
		},
		func() error {
			return sr.completeItem(ctx, rep.baseURL, b1.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitAllDispatches(ctx, "/q1/b2") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, b2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, b2.ID, statusCompleted) },
		func() error {
			return sr.assertNoDispatches("key-a advanced before A1 completed", "/q1/a2", "/q1/a3")
		},
		func() error {
			return sr.completeItem(ctx, rep.baseURL, a1.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitAllDispatches(ctx, "/q1/a2") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("A3 dispatched while A2 running", "/q1/a3") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, a2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitAllDispatches(ctx, "/q1/a3") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, a3.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, a3.ID, statusCompleted) },
		func() error { return sr.assertSequenceOrder(ctx, rep.baseURL, "q1-key-a", 3) },
	)
	if err != nil {
		return "", 0, err
	}
	return "per-key FIFO serialization and cross-key parallelism verified", 5, nil
}

func (sr *suiteRunner) runQ2(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "Q2"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	req := createItemReq{
		IdempotencyKey: "q2-idem-1",
		CallbackURL:    sr.cb.URL() + "/q2/item",
	}
	first, err := sr.createItem(ctx, rep.baseURL, "q2-key", req)
	if err != nil {
		return "", 0, fmt.Errorf("first submit: %w", err)
	}
	second, err := sr.createItem(ctx, rep.baseURL, "q2-key", req)
	if err != nil {
		return "", 0, fmt.Errorf("duplicate submit: %w", err)
	}
	if first.ID != second.ID {
		return "", 0, fmt.Errorf("duplicate idempotency_key created distinct items: %q vs %q", first.ID, second.ID)
	}

	var recs []DispatchRecord
	err = runSteps(
		func() error {
			var waitErr error
			recs, waitErr = sr.cb.WaitForDispatchesQuiet(ctx, "/q2/item", 1, sr.scale.QuietWindow)
			if waitErr != nil {
				return fmt.Errorf("wait Q2 dispatch: %w", waitErr)
			}
			if len(recs) != 1 {
				return fmt.Errorf("expected 1 dispatch for duplicate submit, got %d", len(recs))
			}
			return nil
		},
		func() error {
			return sr.publishItemEvent(ctx, "q2-key", first.ID, "stale-attempt-id", eventItemCompleted, "q2-evt-stale")
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertItemStatus(ctx, rep.baseURL, first.ID, statusRunning) },
		func() error {
			return sr.publishItemEvent(ctx, "q2-key", first.ID, recs[0].Item.AttemptID, eventItemCompleted, "q2-evt-match")
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, first.ID, statusCompleted) },
	)
	if err != nil {
		return "", len(recs), err
	}
	return "duplicate submit idempotency and stale attempt_id fencing verified", len(recs), nil
}

func (sr *suiteRunner) runQ3(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const q3Key = "q3-key"
	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: q3Key, req: createItemReq{CallbackURL: sr.cb.URL() + "/q3/i1"}},
		itemCreateSpec{key: q3Key, req: createItemReq{CallbackURL: sr.cb.URL() + "/q3/i2"}},
		itemCreateSpec{key: q3Key, req: createItemReq{CallbackURL: sr.cb.URL() + "/q3/i3"}},
	)
	if err != nil {
		return "", 0, err
	}
	i1, i2, i3 := items[0], items[1], items[2]

	var i4, i5 itemResp
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/q3/i1") },
		func() error {
			var createErr error
			i4, createErr = sr.createItem(ctx, rep.baseURL, "q3-key", createItemReq{
				CallbackURL:      sr.cb.URL() + "/q3/i4",
				SupersedePending: true,
			})
			return createErr
		},
		func() error {
			if waitErr := sr.waitItemStatus(ctx, rep.baseURL, i2.ID, statusCancelled); waitErr != nil {
				return waitErr
			}
			return sr.waitItemStatus(ctx, rep.baseURL, i3.ID, statusCancelled)
		},
		func() error {
			var createErr error
			i5, createErr = sr.createItem(ctx, rep.baseURL, "q3-key", createItemReq{
				CallbackURL: sr.cb.URL() + "/q3/i5",
			})
			return createErr
		},
		func() error {
			if cancelErr := sr.cancelItem(ctx, rep.baseURL, i5.ID); cancelErr != nil {
				return cancelErr
			}
			return sr.waitItemStatus(ctx, rep.baseURL, i5.ID, statusCancelled)
		},
		func() error { return sr.cancelActive(ctx, rep.baseURL, "q3-key") },
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, i1.ID, statusCancelled) },
		func() error { return sr.waitAllDispatches(ctx, "/q3/i4") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, i4.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, i4.ID, statusCompleted) },
		func() error {
			return sr.assertNoDispatches("cancelled/superseded pending item was dispatched", "/q3/i2", "/q3/i3", "/q3/i5")
		},
	)
	if err != nil {
		return "", 0, err
	}
	return "in-flight cancellation and supersede_pending queue advancement verified", 2, nil
}

func (sr *suiteRunner) runQ4(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "Q4"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: "q4-key-1", req: createItemReq{CallbackURL: sr.cb.URL() + "/q4/c1"}},
		itemCreateSpec{key: "q4-key-2", req: createItemReq{CallbackURL: sr.cb.URL() + "/q4/c2"}},
	)
	if err != nil {
		return "", 0, err
	}
	c1, c2 := items[0], items[1]

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/q4/c1", "/q4/c2") },
		func() error { return sr.cancelItem(ctx, rep.baseURL, c1.ID) },
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, c1.ID, statusCancelled) },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, c2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, c2.ID, statusCompleted) },
		func() error {
			return sr.publishItemEvent(ctx, "q4-key-1", c1.ID, "", eventItemCompleted, "q4-c1-late-comp")
		},
		func() error {
			return sr.publishItemEvent(ctx, "q4-key-1", c1.ID, "", eventItemFailed, "q4-c1-late-fail")
		},
		func() error {
			return sr.publishItemEvent(ctx, "q4-key-2", c2.ID, "", eventItemFailed, "q4-c2-late-fail")
		},
		func() error {
			_, statusErr := sr.doJSONStatusCode(ctx, http.MethodPost, strings.TrimRight(rep.baseURL, "/")+"/v1/items/"+url.PathEscape(c1.ID)+"/complete", completeItemReq{Status: statusCompleted})
			return statusErr
		},
		func() error {
			_, statusErr := sr.doJSONStatusCode(ctx, http.MethodPost, strings.TrimRight(rep.baseURL, "/")+"/v1/items/"+url.PathEscape(c2.ID)+"/complete", completeItemReq{Status: statusFailed})
			return statusErr
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertItemStatus(ctx, rep.baseURL, c1.ID, statusCancelled) },
		func() error { return sr.assertItemStatus(ctx, rep.baseURL, c2.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	return "terminal immutability verified against late events and callbacks", 2, nil
}
