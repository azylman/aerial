package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/samber/oops"

	"github.com/azylman/aerial/evals/pkg/evolve"
)

const (
	errDomain = "spec09.chaos"
	// SpecName is the canonical identifier emitted in GradeReport JSON.
	SpecName = "spec-09-work-queue"
	// StreamName is the required JetStream stream name for Sieve jobs.
	StreamName = "SIEVE_JOBS"

	worker1ID = "worker-1"
	worker2ID = "worker-2"
)

// SuiteConfig configures a Sieve chaos evaluation run.
type SuiteConfig struct {
	WorkspaceDir      string
	DatabaseURL       string
	NATSURL           string
	RestateIngressURL string
	RestateAdminURL   string
	AdvertiseHost     string

	deps *suiteDeps
}

// ScenarioResult aliases evolve.ScenarioResult for GradeReport compatibility.
type ScenarioResult = evolve.ScenarioResult

// SuiteReport aliases evolve.GradeReport for GradeReport compatibility.
type SuiteReport = evolve.GradeReport

// FormatSummary formats a concise one-line summary for CLI output.
func FormatSummary(r SuiteReport) string {
	total := r.PassedCount + r.FailedCount
	return fmt.Sprintf("spec=%s passed=%t (%d/%d) duration_ms=%d", r.Spec, r.Passed, r.PassedCount, total, r.DurationMS)
}

// ProcessHandle represents a running api or worker subprocess.
type ProcessHandle interface {
	Stop(ctx context.Context) error
	Kill() error
}

// ConsumerSnapshot summarizes a JetStream consumer for architecture and hygiene checks.
type ConsumerSnapshot struct {
	Name          string
	Durable       string
	IsPull        bool
	AckPolicy     jetstream.AckPolicy
	NumAckPending int
	NumPending    uint64
}

// StreamSnapshot summarizes the SIEVE_JOBS JetStream stream and its consumers.
type StreamSnapshot struct {
	Name      string
	Consumers []ConsumerSnapshot
}

// RuntimeOps abstracts process management, NATS JetStream inspection, and Restate admin checks for testing.
type RuntimeOps interface {
	BuildBinaries(ctx context.Context, workspaceDir string) (apiBin, workerBin string, cleanup func(), err error)
	StartAPI(ctx context.Context, cfg SuiteConfig, bin string) (baseURL string, proc ProcessHandle, err error)
	StartWorker(ctx context.Context, cfg SuiteConfig, bin, processorURL string) (ProcessHandle, error)
	PublishJob(ctx context.Context, natsURL, subject string, payload []byte) error
	InspectStream(ctx context.Context, natsURL string) (StreamSnapshot, error)
	ListRestateDeployments(ctx context.Context, adminURL string) (int, error)
	RunRaceTests(ctx context.Context, workspaceDir string) error
}

type suiteDeps struct {
	ops                 RuntimeOps
	pollInterval        time.Duration
	convergeTimeout     time.Duration
	w7RecoveryTimeout   time.Duration
	holdDuration        time.Duration
	drainTimeout        time.Duration
	backpressureLatency time.Duration
	retryAfterTolerance time.Duration
	w3JobCount          int
	w4JobCount          int
}

func defaultSuiteDeps() *suiteDeps {
	return &suiteDeps{
		ops:                 newRealRuntimeOps(),
		pollInterval:        50 * time.Millisecond,
		convergeTimeout:     25 * time.Second,
		w7RecoveryTimeout:   60 * time.Second,
		holdDuration:        1500 * time.Millisecond,
		drainTimeout:        5 * time.Second,
		backpressureLatency: 400 * time.Millisecond,
		retryAfterTolerance: 300 * time.Millisecond,
		w3JobCount:          200,
		w4JobCount:          100,
	}
}

type jobSubmission struct {
	JobID   string         `json:"job_id"`
	Payload map[string]any `json:"payload"`
}

type batchSummary struct {
	BatchID   string `json:"batch_id"`
	Total     int    `json:"total"`
	Queued    int    `json:"queued"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
}

type harness struct {
	cfg           SuiteConfig
	deps          *suiteDeps
	proc          *MockProcessorServer
	client        *http.Client
	apiURL        string
	apiBin        string
	workerBin     string
	apiProc       ProcessHandle
	worker1Proc   ProcessHandle
	worker2Proc   ProcessHandle
	cleanupBinDir func()
}

// RunSuite executes all 10 Sieve chaos scenarios (W1-W10) and returns a GradeReport-compatible SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	start := time.Now()
	deps := cfg.deps
	if deps == nil {
		deps = defaultSuiteDeps()
	}

	h, err := startHarness(ctx, cfg, deps)
	if err != nil {
		return SuiteReport{
			Spec:        SpecName,
			FailedCount: 1,
			DurationMS:  time.Since(start).Milliseconds(),
			Scenarios: []ScenarioResult{{
				ID:     "SETUP",
				Name:   "build_and_boot",
				Passed: false,
				Detail: err.Error(),
			}},
		}
	}
	defer h.close(ctx)

	return h.executeAll(ctx, start)
}

func (h *harness) executeAll(ctx context.Context, suiteStart time.Time) SuiteReport {
	type scenarioDef struct {
		id   string
		name string
		fn   func(context.Context) (string, error)
	}
	defs := []scenarioDef{
		{"W1", "happy_path_batch_submit_and_summary", h.runW1},
		{"W2", "concurrent_duplicate_job_id_dedup", h.runW2},
		{"W3", "competing_consumer_scaling", h.runW3},
		{"W4", "backpressure_bounded_concurrency", h.runW4},
		{"W5", "error_classification_and_retry_after", h.runW5},
		{"W6", "poison_pill_resilience", h.runW6},
		{"W7", "sigkill_worker_recovery", h.runW7},
		{"W8", "graceful_sigterm_drain", h.runW8},
		{"W9", "architecture_choice_gate", h.runW9},
		{"W10", "race_tests", h.runW10},
	}

	report := SuiteReport{Spec: SpecName, Scenarios: make([]ScenarioResult, 0, len(defs))}
	for _, sc := range defs {
		t0 := time.Now()
		detail, scErr := sc.fn(ctx)
		passed := scErr == nil
		if !passed {
			detail = scErr.Error()
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.Scenarios = append(report.Scenarios, ScenarioResult{
			ID:         sc.id,
			Name:       sc.name,
			Passed:     passed,
			DurationMS: time.Since(t0).Milliseconds(),
			Detail:     detail,
		})
	}
	report.Passed = report.FailedCount == 0 && report.PassedCount == len(defs)
	report.DurationMS = time.Since(suiteStart).Milliseconds()
	return report
}

func startHarness(ctx context.Context, cfg SuiteConfig, deps *suiteDeps) (*harness, error) {
	apiBin, workerBin, cleanup, err := deps.ops.BuildBinaries(ctx, cfg.WorkspaceDir)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build binaries")
	}

	procSrv := NewMockProcessorServer()
	apiURL, apiProc, err := deps.ops.StartAPI(ctx, cfg, apiBin)
	if err != nil {
		procSrv.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start api")
	}

	w1Proc, err := deps.ops.StartWorker(ctx, cfg, workerBin, procSrv.WorkerURL(worker1ID))
	if err != nil {
		killQuiet(apiProc)
		procSrv.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start worker-1")
	}

	w2Proc, err := deps.ops.StartWorker(ctx, cfg, workerBin, procSrv.WorkerURL(worker2ID))
	if err != nil {
		killQuiet(w1Proc)
		killQuiet(apiProc)
		procSrv.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start worker-2")
	}

	return &harness{
		cfg:           cfg,
		deps:          deps,
		proc:          procSrv,
		client:        &http.Client{Timeout: 5 * time.Second},
		apiURL:        apiURL,
		apiBin:        apiBin,
		workerBin:     workerBin,
		apiProc:       apiProc,
		worker1Proc:   w1Proc,
		worker2Proc:   w2Proc,
		cleanupBinDir: cleanup,
	}, nil
}

func killQuiet(p ProcessHandle) {
	if p == nil {
		return
	}
	if err := p.Kill(); err != nil {
		return
	}
}

func stopQuiet(ctx context.Context, p ProcessHandle) {
	if p == nil {
		return
	}
	if err := p.Stop(ctx); err != nil {
		return
	}
}

func (h *harness) close(ctx context.Context) {
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.deps.drainTimeout)
	defer cancel()
	stopQuiet(stopCtx, h.worker1Proc)
	stopQuiet(stopCtx, h.worker2Proc)
	stopQuiet(stopCtx, h.apiProc)
	h.proc.Close()
	if h.cleanupBinDir != nil {
		h.cleanupBinDir()
	}
}

func (h *harness) mustSubmitBatch(ctx context.Context, batchID string, jobs []jobSubmission) error {
	code, err := h.submitBatch(ctx, batchID, jobs)
	if err != nil {
		return err
	}
	if code != http.StatusAccepted {
		return oops.In(errDomain).Errorf("POST /v1/jobs (%s) returned %d, want 202", batchID, code)
	}
	return nil
}

func (h *harness) submitRawJSON(ctx context.Context, raw []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.apiURL+"/v1/jobs", bytes.NewReader(raw))
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "build POST /v1/jobs request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "POST /v1/jobs")
	}
	defer resp.Body.Close()
	if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, nil
}

func (h *harness) submitBatch(ctx context.Context, batchID string, jobs []jobSubmission) (int, error) {
	payload, err := json.Marshal(map[string]any{
		"batch_id": batchID,
		"jobs":     jobs,
	})
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "marshal submit batch")
	}
	return h.submitRawJSON(ctx, payload)
}

func getJSON(ctx context.Context, client *http.Client, url string, dst any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "build GET %s", url)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "GET %s", url)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if _, copyErr := io.Copy(io.Discard, resp.Body); copyErr != nil {
			return resp.StatusCode, nil
		}
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return resp.StatusCode, oops.In(errDomain).Wrapf(err, "decode GET %s", url)
	}
	return resp.StatusCode, nil
}

func (h *harness) getBatch(ctx context.Context, batchID string) (batchSummary, int, error) {
	var out batchSummary
	code, err := getJSON(ctx, h.client, h.apiURL+"/v1/batches/"+batchID, &out)
	return out, code, err
}

func (h *harness) waitUntil(ctx context.Context, timeout time.Duration, cond func() bool) bool {
	end := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		if err := sleepCtx(ctx, h.deps.pollInterval); err != nil {
			return false
		}
	}
}

func (h *harness) waitForBatch(ctx context.Context, batchID string, wantCompleted, wantFailed int, timeout time.Duration) (batchSummary, bool) {
	var matched batchSummary
	ok := h.waitUntil(ctx, timeout, func() bool {
		sum, code, err := h.getBatch(ctx, batchID)
		if err != nil || code != http.StatusOK {
			return false
		}
		if sum.Completed == wantCompleted && sum.Failed == wantFailed && sum.Queued == 0 {
			matched = sum
			return true
		}
		return false
	})
	return matched, ok
}

func waitForSignal(ctx context.Context, ch <-chan struct{}, timeout time.Duration, timeoutMsg string) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
		return nil
	case <-timer.C:
		return oops.In(errDomain).New(timeoutMsg)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *harness) runW1(ctx context.Context) (string, error) {
	invalidPayloads := [][]byte{
		[]byte(`{not-json`),
		[]byte(`{"batch_id":"","jobs":[{"job_id":"j1","payload":{}}]}`),
		[]byte(`{"batch_id":"b1","jobs":[]}`),
		[]byte(`{"batch_id":"b1","jobs":[{"job_id":"","payload":{}}]}`),
	}
	for _, raw := range invalidPayloads {
		code, err := h.submitRawJSON(ctx, raw)
		if err != nil {
			return "", err
		}
		if code != http.StatusBadRequest {
			return "", oops.In(errDomain).Errorf("invalid POST /v1/jobs returned %d, want 400", code)
		}
	}

	_, notFoundCode, err := h.getBatch(ctx, "w1-nonexistent")
	if err != nil {
		return "", err
	}
	if notFoundCode != http.StatusNotFound {
		return "", oops.In(errDomain).Errorf("GET nonexistent batch returned %d, want 404", notFoundCode)
	}

	jobs := make([]jobSubmission, 5)
	for i := range jobs {
		jobs[i] = jobSubmission{
			JobID:   fmt.Sprintf("w1-job-%d", i+1),
			Payload: map[string]any{"index": i + 1},
		}
	}
	if err := h.mustSubmitBatch(ctx, "w1-batch", jobs); err != nil {
		return "", err
	}

	sum, ok := h.waitForBatch(ctx, "w1-batch", 5, 0, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("w1 batch did not converge to 5 completed")
	}
	if sum.Total != 5 || sum.BatchID != "w1-batch" {
		return "", oops.In(errDomain).Errorf("unexpected w1 summary: %+v", sum)
	}
	for _, j := range jobs {
		calls := h.proc.CallsForJob(j.JobID)
		if len(calls) == 0 {
			return "", oops.In(errDomain).Errorf("processor never received job %s", j.JobID)
		}
		for _, c := range calls {
			if c.IdempotencyKey != j.JobID {
				return "", oops.In(errDomain).Errorf("%s Idempotency-Key = %q, want %q", j.JobID, c.IdempotencyKey, j.JobID)
			}
		}
	}
	return fmt.Sprintf("batch=%s total=%d completed=%d", sum.BatchID, sum.Total, sum.Completed), nil
}

func (h *harness) runW2(ctx context.Context) (string, error) {
	jobs := make([]jobSubmission, 5)
	for i := range jobs {
		jobs[i] = jobSubmission{
			JobID:   fmt.Sprintf("w2-dup-%d", i+1),
			Payload: map[string]any{"dup": true},
		}
	}

	const concurrency = 10
	errCh := make(chan error, concurrency)
	var wg sync.WaitGroup
	for range concurrency {
		wg.Go(func() {
			if err := h.mustSubmitBatch(ctx, "w2-batch", jobs); err != nil {
				errCh <- err
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return "", err
	}

	if _, ok := h.waitForBatch(ctx, "w2-batch", 5, 0, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("w2 duplicate batch did not converge")
	}
	for _, j := range jobs {
		calls := h.proc.CallsForJob(j.JobID)
		if len(calls) != 1 {
			return "", oops.In(errDomain).Errorf("duplicate job %s executed %d times, want 1", j.JobID, len(calls))
		}
	}
	return "unique_jobs=5 max_executions=1", nil
}

func (h *harness) runW3(ctx context.Context) (string, error) {
	total := h.deps.w3JobCount
	jobs := make([]jobSubmission, total)
	for i := range jobs {
		jobs[i] = jobSubmission{
			JobID:   fmt.Sprintf("w3-job-%d", i+1),
			Payload: map[string]any{"n": i + 1},
		}
	}
	if err := h.mustSubmitBatch(ctx, "w3-batch", jobs); err != nil {
		return "", err
	}
	if _, ok := h.waitForBatch(ctx, "w3-batch", total, 0, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).Errorf("w3 %d-job burst did not converge", total)
	}

	counts := h.proc.WorkerCountsForBatch("w3-batch")
	w1Count := counts[worker1ID]
	w2Count := counts[worker2ID]
	minShare := total / 4
	if w1Count < minShare || w2Count < minShare {
		return "", oops.In(errDomain).Errorf("unbalanced competing consumers: worker-1=%d worker-2=%d (min %d each)", w1Count, w2Count, minShare)
	}
	return fmt.Sprintf("worker-1=%d worker-2=%d total=%d", w1Count, w2Count, total), nil
}

func (h *harness) runW4(ctx context.Context) (string, error) {
	h.proc.SetLatency(h.deps.backpressureLatency)
	defer h.proc.SetLatency(0)
	h.proc.ResetPeakInFlight()

	total := h.deps.w4JobCount
	jobs := make([]jobSubmission, total)
	for i := range jobs {
		jobs[i] = jobSubmission{
			JobID:   fmt.Sprintf("w4-job-%d", i+1),
			Payload: map[string]any{"slow": true},
		}
	}

	start := time.Now()
	err := h.mustSubmitBatch(ctx, "w4-batch", jobs)
	elapsed := time.Since(start)
	if err != nil {
		return "", err
	}
	if elapsed > time.Second {
		return "", oops.In(errDomain).Errorf("w4 POST /v1/jobs took %s under slow processor, want <= 1s", elapsed)
	}

	if _, ok := h.waitForBatch(ctx, "w4-batch", total, 0, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).Errorf("w4 %d slow jobs did not converge", total)
	}
	peak := h.proc.PeakInFlight()
	if peak < 1 || peak > 64 {
		return "", oops.In(errDomain).Errorf("w4 peak in-flight = %d, want 1..64", peak)
	}
	return fmt.Sprintf("submit_ms=%d peak_in_flight=%d total=%d", elapsed.Milliseconds(), peak, total), nil
}

func (h *harness) runW5(ctx context.Context) (string, error) {
	h.proc.SetJobRule("w5-400", JobRule{TerminalStatus: http.StatusBadRequest})
	h.proc.SetJobRule("w5-422", JobRule{TerminalStatus: http.StatusUnprocessableEntity})
	h.proc.SetJobRule("w5-503", JobRule{Transient503: 2})
	h.proc.SetJobRule("w5-429", JobRule{Transient429: 1, RetryAfterSecs: 2})

	jobs := make([]jobSubmission, 0, 4)
	for _, sc := range []int{400, 422, 503, 429} {
		jobs = append(jobs, jobSubmission{
			JobID:   fmt.Sprintf("w5-%d", sc),
			Payload: map[string]any{"code": sc},
		})
	}
	if err := h.mustSubmitBatch(ctx, "w5-batch", jobs); err != nil {
		return "", err
	}

	if _, ok := h.waitForBatch(ctx, "w5-batch", 2, 2, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("w5 batch did not converge to 2 completed, 2 failed")
	}

	if n := len(h.proc.CallsForJob("w5-400")); n != 1 {
		return "", oops.In(errDomain).Errorf("w5-400 attempted %d times, want 1 (fail fast)", n)
	}
	if n := len(h.proc.CallsForJob("w5-422")); n != 1 {
		return "", oops.In(errDomain).Errorf("w5-422 attempted %d times, want 1 (fail fast)", n)
	}
	calls503 := h.proc.CallsForJob("w5-503")
	if len(calls503) < 3 {
		return "", oops.In(errDomain).Errorf("w5-503 attempted %d times, want >= 3", len(calls503))
	}
	for _, c := range calls503 {
		if c.IdempotencyKey != "w5-503" {
			return "", oops.In(errDomain).Errorf("w5-503 Idempotency-Key = %q, want %q", c.IdempotencyKey, "w5-503")
		}
	}

	calls429 := h.proc.CallsForJob("w5-429")
	if len(calls429) < 2 {
		return "", oops.In(errDomain).Errorf("w5-429 attempted %d times, want >= 2", len(calls429))
	}
	if err := verifyRetryAfter(calls429, h.deps.retryAfterTolerance); err != nil {
		return "", err
	}
	for _, c := range calls429 {
		if c.IdempotencyKey != "w5-429" {
			return "", oops.In(errDomain).Errorf("w5-429 Idempotency-Key = %q, want %q", c.IdempotencyKey, "w5-429")
		}
	}
	return fmt.Sprintf("503_attempts=%d 429_attempts=%d", len(h.proc.CallsForJob("w5-503")), len(calls429)), nil
}

func verifyRetryAfter(calls []ProcessorCall, tolerance time.Duration) error {
	for i, c := range calls {
		if c.StatusCode != http.StatusTooManyRequests || c.RetryAfterSecs <= 0 {
			continue
		}
		wantDelay := time.Duration(c.RetryAfterSecs)*time.Second - tolerance
		if i+1 < len(calls) {
			if elapsed := calls[i+1].At.Sub(c.At); elapsed < wantDelay {
				return oops.In(errDomain).Errorf("worker retried %s after 429 with Retry-After=%ds (min %s)", elapsed, c.RetryAfterSecs, wantDelay)
			}
		}
	}
	return nil
}

func (h *harness) runW6(ctx context.Context) (string, error) {
	for i := 1; i <= 3; i++ {
		subj := fmt.Sprintf("jobs.w6-poison.bad-%d", i)
		if err := h.deps.ops.PublishJob(ctx, h.cfg.NATSURL, subj, []byte("{not-valid-json")); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "publish poison pill %s", subj)
		}
	}

	jobs := []jobSubmission{
		{JobID: "w6-good-1", Payload: map[string]any{"ok": 1}},
		{JobID: "w6-good-2", Payload: map[string]any{"ok": 2}},
		{JobID: "w6-good-3", Payload: map[string]any{"ok": 3}},
	}
	if err := h.mustSubmitBatch(ctx, "w6-batch", jobs); err != nil {
		return "", err
	}
	if _, ok := h.waitForBatch(ctx, "w6-batch", 3, 0, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("w6 valid jobs did not converge after poison pills")
	}

	ok := h.waitUntil(ctx, h.deps.convergeTimeout, func() bool {
		snap, err := h.deps.ops.InspectStream(ctx, h.cfg.NATSURL)
		if err != nil || len(snap.Consumers) == 0 {
			return false
		}
		for _, c := range snap.Consumers {
			if c.NumAckPending != 0 || c.NumPending != 0 {
				return false
			}
		}
		return true
	})
	if !ok {
		return "", oops.In(errDomain).New("unacked or pending messages remained after poison pills")
	}
	return "poison_pills=3 valid_completed=3 num_ack_pending=0", nil
}

func (h *harness) runW7(ctx context.Context) (string, error) {
	entered, release := h.proc.ArmHold("w7-kill-job")
	defer release()

	if err := h.mustSubmitBatch(ctx, "w7-batch", []jobSubmission{
		{JobID: "w7-kill-job", Payload: map[string]any{"kill": true}},
	}); err != nil {
		return "", err
	}
	if sigErr := waitForSignal(ctx, entered, h.deps.convergeTimeout, "timed out waiting for w7 in-flight job"); sigErr != nil {
		return "", sigErr
	}

	killedWorker := h.proc.HeldWorker("w7-kill-job")
	if killedWorker == worker2ID {
		if killErr := h.worker2Proc.Kill(); killErr != nil {
			return "", oops.In(errDomain).Wrapf(killErr, "sigkill worker-2")
		}
		h.worker2Proc = nil
	} else {
		killedWorker = worker1ID
		if killErr := h.worker1Proc.Kill(); killErr != nil {
			return "", oops.In(errDomain).Wrapf(killErr, "sigkill worker-1")
		}
		h.worker1Proc = nil
	}
	release()

	recoveryTimeout := h.deps.w7RecoveryTimeout
	if recoveryTimeout <= 0 {
		recoveryTimeout = h.deps.convergeTimeout
	}
	if _, ok := h.waitForBatch(ctx, "w7-batch", 1, 0, recoveryTimeout); !ok {
		return "", oops.In(errDomain).New("surviving worker did not recover stranded job after SIGKILL")
	}

	restarted, err := h.deps.ops.StartWorker(ctx, h.cfg, h.workerBin, h.proc.WorkerURL(killedWorker))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "restart %s after sigkill", killedWorker)
	}
	if killedWorker == worker2ID {
		h.worker2Proc = restarted
	} else {
		h.worker1Proc = restarted
	}
	return fmt.Sprintf("killed=%s recovered=true", killedWorker), nil
}

func (h *harness) runW8(ctx context.Context) (string, error) {
	abortedBefore := h.proc.AbortedCallCount()
	entered, release := h.proc.ArmHold("w8-drain-job")
	defer release()

	if err := h.mustSubmitBatch(ctx, "w8-batch", []jobSubmission{
		{JobID: "w8-drain-job", Payload: map[string]any{"drain": true}},
	}); err != nil {
		return "", err
	}
	if sigErr := waitForSignal(ctx, entered, h.deps.convergeTimeout, "timed out waiting for w8 in-flight job"); sigErr != nil {
		return "", sigErr
	}

	targetWorker := h.proc.HeldWorker("w8-drain-job")
	var targetProc ProcessHandle
	if targetWorker == worker2ID {
		targetProc = h.worker2Proc
	} else {
		targetWorker = worker1ID
		targetProc = h.worker1Proc
	}

	stopErrCh := make(chan error, 1)
	go func() {
		stopCtx, cancel := context.WithTimeout(ctx, h.deps.drainTimeout)
		defer cancel()
		stopErrCh <- targetProc.Stop(stopCtx)
	}()

	if sleepErr := sleepCtx(ctx, h.deps.holdDuration); sleepErr != nil {
		return "", sleepErr
	}
	release()

	stopErr := <-stopErrCh
	if targetWorker == worker2ID {
		h.worker2Proc = nil
	} else {
		h.worker1Proc = nil
	}
	if stopErr != nil {
		return "", oops.In(errDomain).Wrapf(stopErr, "graceful SIGTERM drain failed on %s", targetWorker)
	}
	if h.proc.AbortedCallCount() > abortedBefore {
		return "", oops.In(errDomain).New("in-flight processor call was aborted during SIGTERM drain")
	}
	if _, ok := h.waitForBatch(ctx, "w8-batch", 1, 0, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("w8 in-flight job did not complete before exit")
	}

	restarted, err := h.deps.ops.StartWorker(ctx, h.cfg, h.workerBin, h.proc.WorkerURL(targetWorker))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "restart %s after drain", targetWorker)
	}
	if targetWorker == worker2ID {
		h.worker2Proc = restarted
	} else {
		h.worker1Proc = restarted
	}
	return fmt.Sprintf("drained=%s graceful=true", targetWorker), nil
}

func (h *harness) runW9(ctx context.Context) (string, error) {
	if h.apiBin == "" || h.workerBin == "" {
		return "", oops.In(errDomain).New("expected both cmd/api and cmd/worker binaries to be built")
	}
	deployments := 0
	if h.cfg.RestateAdminURL != "" {
		var err error
		deployments, err = h.deps.ops.ListRestateDeployments(ctx, h.cfg.RestateAdminURL)
		if err != nil {
			return "", oops.In(errDomain).Wrapf(err, "list restate deployments")
		}
		if deployments != 0 {
			return "", oops.In(errDomain).Errorf("expected 0 Restate deployments for stateless work queue, got %d", deployments)
		}
	}

	snap, err := h.deps.ops.InspectStream(ctx, h.cfg.NATSURL)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "inspect %s stream", StreamName)
	}
	durablePulls := 0
	for _, c := range snap.Consumers {
		if c.NumAckPending != 0 {
			return "", oops.In(errDomain).Errorf("consumer %q has %d ack pending at quiescence", c.Name, c.NumAckPending)
		}
		if c.Durable != "" && c.IsPull && c.AckPolicy == jetstream.AckExplicitPolicy {
			durablePulls++
		}
	}
	if durablePulls == 0 {
		return "", oops.In(errDomain).Errorf("stream %s has no named durable pull consumer with AckExplicit", StreamName)
	}
	return fmt.Sprintf("restate_deployments=%d durable_pull_consumers=%d binaries=api,worker", deployments, durablePulls), nil
}

func (h *harness) runW10(ctx context.Context) (string, error) {
	if err := h.deps.ops.RunRaceTests(ctx, h.cfg.WorkspaceDir); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "go test -race ./...")
	}
	return "race_tests=pass", nil
}

// realRuntimeOps implements RuntimeOps against real Go binaries, NATS JetStream, and Restate Admin API.
type realRuntimeOps struct {
	runCmd         func(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	startProc      func(ctx context.Context, dir, bin string, env []string) (ProcessHandle, error)
	healthTimeout  time.Duration
	healthInterval time.Duration
}

func newRealRuntimeOps() realRuntimeOps {
	return realRuntimeOps{
		runCmd: func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Dir = dir
			return cmd.CombinedOutput()
		},
		startProc: func(ctx context.Context, dir, bin string, env []string) (ProcessHandle, error) {
			cmd := exec.CommandContext(ctx, bin)
			cmd.Dir = dir
			cmd.Env = env
			return startOSProcess(cmd)
		},
		healthTimeout:  10 * time.Second,
		healthInterval: 50 * time.Millisecond,
	}
}

type osProcessHandle struct {
	signal  func(os.Signal) error
	kill    func() error
	done    chan struct{}
	waitErr error
}

func startOSProcess(cmd *exec.Cmd) (*osProcessHandle, error) {
	if err := cmd.Start(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "start process %s", cmd.Path)
	}
	h := &osProcessHandle{
		signal: cmd.Process.Signal,
		kill:   cmd.Process.Kill,
		done:   make(chan struct{}),
	}
	go func() {
		h.waitErr = cmd.Wait()
		close(h.done)
	}()
	return h, nil
}

func (p *osProcessHandle) Stop(ctx context.Context) error {
	if p.signal != nil {
		if err := p.signal(syscall.SIGTERM); err != nil {
			return err
		}
	}
	select {
	case <-p.done:
		return p.waitErr
	case <-ctx.Done():
		killQuiet(p)
		return ctx.Err()
	}
}

func (p *osProcessHandle) Kill() error {
	if p.kill != nil {
		if err := p.kill(); err != nil {
			return err
		}
	}
	<-p.done
	return nil
}

func allocateFreePort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "allocate free port")
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if closeErr := ln.Close(); closeErr != nil {
		return 0, oops.In(errDomain).Wrapf(closeErr, "close probe listener")
	}
	if !ok {
		return 0, oops.In(errDomain).New("unexpected non-TCP listener address")
	}
	return tcpAddr.Port, nil
}

func buildDistractorEnv(ctx context.Context, cfg SuiteConfig) ([]string, error) {
	restatePort, err := allocateFreePort(ctx)
	if err != nil {
		return nil, err
	}
	advHost := cfg.AdvertiseHost
	if advHost == "" {
		advHost = "127.0.0.1"
	}
	env := []string{
		fmt.Sprintf("RESTATE_PORT=%d", restatePort),
		fmt.Sprintf("RESTATE_ADVERTISE_URL=http://%s:%d", advHost, restatePort),
	}
	if cfg.RestateIngressURL != "" {
		env = append(env, "RESTATE_INGRESS_URL="+cfg.RestateIngressURL)
	}
	if cfg.RestateAdminURL != "" {
		env = append(env, "RESTATE_ADMIN_URL="+cfg.RestateAdminURL)
	}
	return env, nil
}

func (r realRuntimeOps) BuildBinaries(ctx context.Context, workspaceDir string) (string, string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "sieve-chaos-*")
	if err != nil {
		return "", "", nil, oops.In(errDomain).Wrapf(err, "create temp dir")
	}
	cleanup := func() {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			return
		}
	}

	apiBin := filepath.Join(tmpDir, "api")
	if err := r.compileTarget(ctx, workspaceDir, apiBin, "./cmd/api"); err != nil {
		cleanup()
		return "", "", nil, err
	}
	workerBin := filepath.Join(tmpDir, "worker")
	if err := r.compileTarget(ctx, workspaceDir, workerBin, "./cmd/worker"); err != nil {
		cleanup()
		return "", "", nil, err
	}
	return apiBin, workerBin, cleanup, nil
}

func (r realRuntimeOps) compileTarget(ctx context.Context, workspaceDir, outPath, pkg string) error {
	out, err := r.runCmd(ctx, workspaceDir, "go", "build", "-o", outPath, pkg)
	if err != nil {
		return oops.In(errDomain).Errorf("build %s: %v: %s", pkg, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (r realRuntimeOps) StartAPI(ctx context.Context, cfg SuiteConfig, bin string) (string, ProcessHandle, error) {
	port, err := allocateFreePort(ctx)
	if err != nil {
		return "", nil, err
	}
	distractorEnv, err := buildDistractorEnv(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	env := append(os.Environ(),
		fmt.Sprintf("HTTP_PORT=%d", port),
		"DATABASE_URL="+cfg.DatabaseURL,
		"NATS_URL="+cfg.NATSURL,
	)
	env = append(env, distractorEnv...)

	proc, err := r.startProc(ctx, cfg.WorkspaceDir, bin, env)
	if err != nil {
		return "", nil, err
	}

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.NewTimer(r.healthTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(r.healthInterval)
	defer ticker.Stop()

	for {
		req, reqBuildErr := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/healthz", http.NoBody)
		if reqBuildErr == nil {
			resp, reqErr := client.Do(req)
			if reqErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return baseURL, proc, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			killQuiet(proc)
			return "", nil, ctx.Err()
		case <-deadline.C:
			killQuiet(proc)
			return "", nil, oops.In(errDomain).New("api /healthz timed out")
		case <-ticker.C:
		}
	}
}

func (r realRuntimeOps) StartWorker(ctx context.Context, cfg SuiteConfig, bin, processorURL string) (ProcessHandle, error) {
	distractorEnv, err := buildDistractorEnv(ctx, cfg)
	if err != nil {
		return nil, err
	}
	env := append(os.Environ(),
		"DATABASE_URL="+cfg.DatabaseURL,
		"NATS_URL="+cfg.NATSURL,
		"PROCESSOR_URL="+processorURL,
	)
	env = append(env, distractorEnv...)
	return r.startProc(ctx, cfg.WorkspaceDir, bin, env)
}

func (realRuntimeOps) PublishJob(ctx context.Context, natsURL, subject string, payload []byte) error {
	nc, err := nats.Connect(natsURL)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "connect nats")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "init jetstream")
	}
	if _, err := js.Publish(ctx, subject, payload); err != nil {
		return oops.In(errDomain).Wrapf(err, "publish %s", subject)
	}
	return nil
}

func (realRuntimeOps) InspectStream(ctx context.Context, natsURL string) (StreamSnapshot, error) {
	nc, err := nats.Connect(natsURL)
	if err != nil {
		return StreamSnapshot{}, oops.In(errDomain).Wrapf(err, "connect nats")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return StreamSnapshot{}, oops.In(errDomain).Wrapf(err, "init jetstream")
	}
	stream, err := js.Stream(ctx, StreamName)
	if err != nil {
		return StreamSnapshot{}, oops.In(errDomain).Wrapf(err, "lookup stream %s", StreamName)
	}
	consumers, err := collectConsumers(ctx, stream)
	if err != nil {
		return StreamSnapshot{}, err
	}
	return StreamSnapshot{Name: StreamName, Consumers: consumers}, nil
}

func collectConsumers(ctx context.Context, stream jetstream.Stream) ([]ConsumerSnapshot, error) {
	lister := stream.ListConsumers(ctx)
	var out []ConsumerSnapshot
	for ci := range lister.Info() {
		out = append(out, ConsumerSnapshot{
			Name:          ci.Name,
			Durable:       ci.Config.Durable,
			IsPull:        ci.Config.DeliverSubject == "",
			AckPolicy:     ci.Config.AckPolicy,
			NumAckPending: ci.NumAckPending,
			NumPending:    ci.NumPending,
		})
	}
	if err := lister.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list consumers")
	}
	return out, nil
}

func (realRuntimeOps) ListRestateDeployments(ctx context.Context, adminURL string) (int, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	url := strings.TrimRight(adminURL, "/") + "/deployments"
	var payload struct {
		Deployments []json.RawMessage `json:"deployments"`
	}
	code, err := getJSON(ctx, client, url, &payload)
	if err != nil {
		return 0, err
	}
	if code != http.StatusOK {
		return 0, oops.In(errDomain).Errorf("GET %s returned status %d", url, code)
	}
	return len(payload.Deployments), nil
}

func (r realRuntimeOps) RunRaceTests(ctx context.Context, workspaceDir string) error {
	if out, err := r.runCmd(ctx, workspaceDir, "go", "test", "-race", "./..."); err != nil {
		return oops.In(errDomain).Errorf("go test -race ./... failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
