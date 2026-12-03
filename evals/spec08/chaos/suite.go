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
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/samber/oops"

	"github.com/azylman/aerial/evals/pkg/evolve"
)

const (
	errDomain = "spec08.chaos"
	// SpecName is the canonical identifier emitted in GradeReport JSON.
	SpecName = "spec-08-coalesced-projections"
	// StreamName is the required JetStream stream name for card wakeups.
	StreamName = "CARD_WAKEUPS"
)

// SuiteConfig configures a Beacon chaos evaluation run.
type SuiteConfig struct {
	WorkspaceDir string
	DatabaseURL  string
	NATSURL      string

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

// ProcessHandle represents a running controlplane or renderer subprocess.
type ProcessHandle interface {
	Stop(ctx context.Context) error
	Kill() error
}

// ConsumerSnapshot summarizes a JetStream consumer for hygiene checks.
type ConsumerSnapshot struct {
	Name           string
	Durable        string
	FilterSubject  string
	FilterSubjects []string
	AckPolicy      jetstream.AckPolicy
	NumAckPending  int
	NumPending     uint64
}

// StreamSnapshot summarizes the CARD_WAKEUPS JetStream stream and its consumers.
type StreamSnapshot struct {
	Name              string
	MaxMsgsPerSubject int64
	Discard           jetstream.DiscardPolicy
	Consumers         []ConsumerSnapshot
}

// RuntimeOps abstracts process management and NATS JetStream inspection for testing.
type RuntimeOps interface {
	BuildBinaries(ctx context.Context, workspaceDir string) (cpBin, rendererBin string, cleanup func(), err error)
	StartControlPlane(ctx context.Context, workspaceDir, bin, dbURL, natsURL string) (baseURL string, proc ProcessHandle, err error)
	StartRenderer(ctx context.Context, workspaceDir, bin, tenantID, dbURL, natsURL, chatURL string) (ProcessHandle, error)
	PublishWakeup(ctx context.Context, natsURL, subject string, payload []byte) error
	InspectStream(ctx context.Context, natsURL string) (StreamSnapshot, error)
	RunRaceTests(ctx context.Context, workspaceDir string) error
}

type suiteDeps struct {
	ops             RuntimeOps
	pollInterval    time.Duration
	convergeTimeout time.Duration
	holdDuration    time.Duration
	drainTimeout    time.Duration
}

func defaultSuiteDeps() *suiteDeps {
	return &suiteDeps{
		ops:             newRealRuntimeOps(),
		pollInterval:    50 * time.Millisecond,
		convergeTimeout: 15 * time.Second,
		holdDuration:    1500 * time.Millisecond,
		drainTimeout:    5 * time.Second,
	}
}

type cardAck struct {
	ID        string `json:"id"`
	MessageID string `json:"message_id"`
}

type harness struct {
	cfg           SuiteConfig
	deps          *suiteDeps
	chat          *MockChatServer
	client        *http.Client
	cpURL         string
	rendererBin   string
	cpProc        ProcessHandle
	alphaProc     ProcessHandle
	betaProc      ProcessHandle
	cleanupBinDir func()
}

// RunSuite executes all 10 Beacon chaos scenarios (P1-P10) and returns a GradeReport-compatible SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	start := time.Now()
	deps := cfg.deps
	if deps == nil {
		deps = defaultSuiteDeps()
	}

	report := SuiteReport{
		Spec: SpecName,
	}

	h, err := startHarness(ctx, cfg, deps)
	if err != nil {
		report.Scenarios = []ScenarioResult{{
			ID:     "SETUP",
			Name:   "build_and_boot",
			Passed: false,
			Detail: err.Error(),
		}}
		report.FailedCount = 1
		report.DurationMS = time.Since(start).Milliseconds()
		return report
	}
	defer h.close(ctx)

	scenarios := []struct {
		id   string
		name string
		fn   func(context.Context) (string, error)
	}{
		{"P1", "multi_tenant_isolation_and_convergence", h.runP1},
		{"P2", "burst_coalescing_under_429_rate_limit", h.runP2},
		{"P3", "repost_clobber_resistance_under_burst", h.runP3},
		{"P4", "mid_render_concurrent_mutation_convergence", h.runP4},
		{"P5", "monotonic_non_regression_under_503_and_burst", h.runP5},
		{"P6", "offline_tenant_durability_and_isolation", h.runP6},
		{"P7", "sigkill_mid_render_recovery", h.runP7},
		{"P8", "stale_empty_poke_injection_safety", h.runP8},
		{"P9", "graceful_sigterm_drain", h.runP9},
		{"P10", "jetstream_hygiene_and_race_tests", h.runP10},
	}

	for _, sc := range scenarios {
		scStart := time.Now()
		detail, scErr := sc.fn(ctx)
		res := ScenarioResult{
			ID:         sc.id,
			Name:       sc.name,
			Passed:     scErr == nil,
			DurationMS: time.Since(scStart).Milliseconds(),
			Detail:     detail,
		}
		if scErr != nil {
			res.Detail = scErr.Error()
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.Scenarios = append(report.Scenarios, res)
	}

	report.Passed = report.FailedCount == 0 && report.PassedCount == len(scenarios)
	report.DurationMS = time.Since(start).Milliseconds()
	return report
}

func startHarness(ctx context.Context, cfg SuiteConfig, deps *suiteDeps) (*harness, error) {
	cpBin, rendererBin, cleanup, err := deps.ops.BuildBinaries(ctx, cfg.WorkspaceDir)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build binaries")
	}

	chat := NewMockChatServer()
	cpURL, cpProc, err := deps.ops.StartControlPlane(ctx, cfg.WorkspaceDir, cpBin, cfg.DatabaseURL, cfg.NATSURL)
	if err != nil {
		chat.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start controlplane")
	}

	alphaProc, err := deps.ops.StartRenderer(ctx, cfg.WorkspaceDir, rendererBin, "alpha", cfg.DatabaseURL, cfg.NATSURL, chat.TenantURL("alpha"))
	if err != nil {
		killQuiet(cpProc)
		chat.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start alpha renderer")
	}

	betaProc, err := deps.ops.StartRenderer(ctx, cfg.WorkspaceDir, rendererBin, "beta", cfg.DatabaseURL, cfg.NATSURL, chat.TenantURL("beta"))
	if err != nil {
		killQuiet(alphaProc)
		killQuiet(cpProc)
		chat.Close()
		cleanup()
		return nil, oops.In(errDomain).Wrapf(err, "start beta renderer")
	}

	return &harness{
		cfg:           cfg,
		deps:          deps,
		chat:          chat,
		client:        &http.Client{Timeout: 5 * time.Second},
		cpURL:         cpURL,
		rendererBin:   rendererBin,
		cpProc:        cpProc,
		alphaProc:     alphaProc,
		betaProc:      betaProc,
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
	stopQuiet(stopCtx, h.alphaProc)
	stopQuiet(stopCtx, h.betaProc)
	stopQuiet(stopCtx, h.cpProc)
	h.chat.Close()
	if h.cleanupBinDir != nil {
		h.cleanupBinDir()
	}
}

func (h *harness) doCardRequest(ctx context.Context, method, path string, body io.Reader) error {
	req, err := http.NewRequestWithContext(ctx, method, h.cpURL+path, body)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build %s %s request", method, path)
	}
	if body != http.NoBody {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "%s %s", method, path)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, readErr := io.ReadAll(resp.Body)
		msg := ""
		if readErr == nil {
			msg = strings.TrimSpace(string(raw))
		}
		return oops.In(errDomain).Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, msg)
	}
	var out cardAck
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return oops.In(errDomain).Wrapf(err, "decode %s %s response", method, path)
	}
	return nil
}

func (h *harness) putCard(ctx context.Context, cardID, tenantID, title, body string, version int64) error {
	payload, err := json.Marshal(map[string]any{
		"tenant_id": tenantID,
		"title":     title,
		"body":      body,
		"version":   version,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal put card")
	}
	return h.doCardRequest(ctx, http.MethodPut, "/v1/cards/"+cardID, bytes.NewReader(payload))
}

func (h *harness) repostCard(ctx context.Context, cardID string) error {
	return h.doCardRequest(ctx, http.MethodPost, "/v1/cards/"+cardID+"/repost", http.NoBody)
}

func (h *harness) waitUntil(ctx context.Context, timeout time.Duration, cond func() bool) bool {
	if cond() {
		return true
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(h.deps.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return cond()
		case <-ticker.C:
			if cond() {
				return true
			}
		}
	}
}

func (h *harness) waitForCard(ctx context.Context, cardID, wantBody string, wantMinVersion int64, timeout time.Duration) (ChatMessage, bool) {
	var matched ChatMessage
	ok := h.waitUntil(ctx, timeout, func() bool {
		msg, exists := h.chat.ActiveMessage(cardID)
		if !exists {
			return false
		}
		if msg.Body == wantBody && msg.Version >= wantMinVersion {
			matched = msg
			return true
		}
		return false
	})
	return matched, ok
}

type cardWrite struct {
	id       string
	tenantID string
	title    string
	body     string
	version  int64
}

func (h *harness) putBatch(ctx context.Context, writes []cardWrite) error {
	for _, w := range writes {
		if err := h.putCard(ctx, w.id, w.tenantID, w.title, w.body, w.version); err != nil {
			return err
		}
	}
	return nil
}

func (h *harness) runP1(ctx context.Context) (string, error) {
	if err := h.putBatch(ctx, []cardWrite{
		{id: "p1-alpha", tenantID: "alpha", title: "Alpha Card", body: "alpha-v1", version: 1},
		{id: "p1-beta", tenantID: "beta", title: "Beta Card", body: "beta-v1", version: 1},
	}); err != nil {
		return "", err
	}
	aMsg, ok := h.waitForCard(ctx, "p1-alpha", "alpha-v1", 1, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("alpha card did not converge")
	}
	bMsg, ok := h.waitForCard(ctx, "p1-beta", "beta-v1", 1, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("beta card did not converge")
	}
	if h.chat.CrossTenantCalls("p1-alpha", "alpha") > 0 || h.chat.CrossTenantCalls("p1-beta", "beta") > 0 {
		return "", oops.In(errDomain).Errorf("cross-tenant bleed: alpha=%q beta=%q", aMsg.TenantID, bMsg.TenantID)
	}
	return fmt.Sprintf("alpha=%s beta=%s", aMsg.MessageID, bMsg.MessageID), nil
}

func (h *harness) runP2(ctx context.Context) (string, error) {
	const burstCount = 30
	h.chat.SetRateLimit(1, 2)
	start := time.Now()
	for i := 1; i <= burstCount; i++ {
		if err := h.putCard(ctx, "p2-burst", "alpha", "Burst", fmt.Sprintf("burst-%d", i), int64(i)); err != nil {
			return "", err
		}
	}
	putElapsed := time.Since(start)
	if putElapsed > time.Second {
		return "", oops.In(errDomain).Errorf("30 PUTs took %s, want <= 1s", putElapsed)
	}
	msg, ok := h.waitForCard(ctx, "p2-burst", fmt.Sprintf("burst-%d", burstCount), burstCount, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("burst card did not converge to final state")
	}
	calls := h.chat.CallsForCard("p2-burst")
	if len(calls) > 12 {
		return "", oops.In(errDomain).Errorf("burst made %d downstream Chat API calls, want <= 12", len(calls))
	}
	if err := verifyRetryAfter(calls, 100*time.Millisecond); err != nil {
		return "", err
	}
	return fmt.Sprintf("put_elapsed_ms=%d calls=%d final_msg=%s", putElapsed.Milliseconds(), len(calls), msg.MessageID), nil
}

func (h *harness) runP3(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p3-repost", "alpha", "Repost", "initial", 1); err != nil {
		return "", err
	}
	orig, ok := h.waitForCard(ctx, "p3-repost", "initial", 1, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("initial card did not converge")
	}

	h.chat.SetRateLimit(1, 2)
	if err := h.repostCard(ctx, "p3-repost"); err != nil {
		return "", err
	}
	for i := 2; i <= 6; i++ {
		if err := h.putCard(ctx, "p3-repost", "alpha", "Repost", fmt.Sprintf("after-repost-%d", i), int64(i)); err != nil {
			return "", err
		}
	}

	var finalMsg ChatMessage
	ok = h.waitUntil(ctx, h.deps.convergeTimeout, func() bool {
		msg, exists := h.chat.ActiveMessage("p3-repost")
		if !exists {
			return false
		}
		if msg.MessageID != orig.MessageID && msg.Body == "after-repost-6" && h.chat.DeletedCount("p3-repost") >= 1 {
			finalMsg = msg
			return true
		}
		return false
	})
	if !ok {
		return "", oops.In(errDomain).Errorf("repost clobbered or did not converge (orig=%s deletes=%d)", orig.MessageID, h.chat.DeletedCount("p3-repost"))
	}
	if err := verifyRetryAfter(h.chat.CallsForCard("p3-repost"), 100*time.Millisecond); err != nil {
		return "", err
	}
	return fmt.Sprintf("orig=%s new=%s deletes=%d", orig.MessageID, finalMsg.MessageID, h.chat.DeletedCount("p3-repost")), nil
}

func verifyRetryAfter(calls []ChatCall, tolerance time.Duration) error {
	for i, c := range calls {
		if c.StatusCode != http.StatusTooManyRequests || c.RetryAfterSecs <= 0 {
			continue
		}
		wantDelay := time.Duration(c.RetryAfterSecs)*time.Second - tolerance
		for j := i + 1; j < len(calls); j++ {
			next := calls[j]
			if c.RendererTenant != "" && next.RendererTenant != "" && next.RendererTenant != c.RendererTenant {
				continue
			}
			if elapsed := next.At.Sub(c.At); elapsed < wantDelay {
				return oops.In(errDomain).Errorf("renderer retried %s after 429 with Retry-After=%ds (min %s)", elapsed, c.RetryAfterSecs, wantDelay)
			}
			break
		}
	}
	return nil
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

func (h *harness) runP4(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p4-mid", "alpha", "Mid", "v1", 1); err != nil {
		return "", err
	}
	orig, ok := h.waitForCard(ctx, "p4-mid", "v1", 1, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("p4 initial card did not converge")
	}

	entered, release := h.chat.ArmPatchHold("p4-mid")
	defer release()

	if err := h.putCard(ctx, "p4-mid", "alpha", "Mid", "v2-inflight", 2); err != nil {
		return "", err
	}
	if err := waitForSignal(ctx, entered, h.deps.convergeTimeout, "timed out waiting for in-flight PATCH"); err != nil {
		return "", err
	}

	if err := h.putCard(ctx, "p4-mid", "alpha", "Mid", "v3-concurrent", 3); err != nil {
		return "", err
	}
	if err := h.repostCard(ctx, "p4-mid"); err != nil {
		return "", err
	}
	if err := sleepCtx(ctx, h.deps.holdDuration); err != nil {
		return "", err
	}
	release()

	var finalMsg ChatMessage
	ok = h.waitUntil(ctx, h.deps.convergeTimeout, func() bool {
		msg, exists := h.chat.ActiveMessage("p4-mid")
		if !exists {
			return false
		}
		if msg.MessageID != orig.MessageID && msg.Body == "v3-concurrent" && h.chat.DeletedCount("p4-mid") >= 1 {
			finalMsg = msg
			return true
		}
		return false
	})
	if !ok {
		return "", oops.In(errDomain).New("mid-render concurrent mutation + repost did not converge")
	}
	return fmt.Sprintf("orig=%s new=%s", orig.MessageID, finalMsg.MessageID), nil
}

func (h *harness) runP5(ctx context.Context) (string, error) {
	h.chat.SetTransient503(3)
	for i := 1; i <= 10; i++ {
		if err := h.putCard(ctx, "p5-mono", "alpha", "Mono", fmt.Sprintf("v-%d", i), int64(i)); err != nil {
			return "", err
		}
	}
	msg, ok := h.waitForCard(ctx, "p5-mono", "v-10", 10, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("p5 card did not converge after transient 503s")
	}
	if reg := h.chat.Regressions("p5-mono"); reg > 0 {
		return "", oops.In(errDomain).Errorf("observed %d version regressions on p5-mono", reg)
	}
	return fmt.Sprintf("final_version=%d regressions=0", msg.Version), nil
}

func (h *harness) runP6(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p6-beta", "beta", "Beta", "before-stop", 1); err != nil {
		return "", err
	}
	origBeta, ok := h.waitForCard(ctx, "p6-beta", "before-stop", 1, h.deps.convergeTimeout)
	if !ok {
		return "", oops.In(errDomain).New("beta initial card did not converge")
	}

	stopCtx, cancel := context.WithTimeout(ctx, h.deps.drainTimeout)
	stopErr := h.betaProc.Stop(stopCtx)
	cancel()
	h.betaProc = nil
	if stopErr != nil {
		return "", oops.In(errDomain).Wrapf(stopErr, "stop beta renderer")
	}

	for i := 2; i <= 11; i++ {
		if err := h.putCard(ctx, "p6-beta", "beta", "Beta", fmt.Sprintf("offline-%d", i), int64(i)); err != nil {
			return "", err
		}
	}
	if err := h.repostCard(ctx, "p6-beta"); err != nil {
		return "", err
	}

	if err := h.putCard(ctx, "p6-alpha", "alpha", "Alpha", "unaffected", 1); err != nil {
		return "", err
	}
	if _, alphaOK := h.waitForCard(ctx, "p6-alpha", "unaffected", 1, min(3*time.Second, h.deps.convergeTimeout)); !alphaOK {
		return "", oops.In(errDomain).New("alpha did not converge within 3s while beta was offline")
	}

	if h.chat.CrossTenantCalls("p6-beta", "beta") > 0 {
		return "", oops.In(errDomain).New("alpha renderer touched beta card while beta was offline")
	}

	betaProc, err := h.deps.ops.StartRenderer(ctx, h.cfg.WorkspaceDir, h.rendererBin, "beta", h.cfg.DatabaseURL, h.cfg.NATSURL, h.chat.TenantURL("beta"))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "restart beta renderer")
	}
	h.betaProc = betaProc

	ok = h.waitUntil(ctx, h.deps.convergeTimeout, func() bool {
		msg, exists := h.chat.ActiveMessage("p6-beta")
		return exists && msg.MessageID != origBeta.MessageID && msg.Body == "offline-11" && h.chat.DeletedCount("p6-beta") >= 1
	})
	if !ok {
		return "", oops.In(errDomain).New("beta did not catch up with final content and repost after restart")
	}
	return "alpha_isolated=true beta_caught_up=true", nil
}

func (h *harness) runP7(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p7-kill", "alpha", "Kill", "v1", 1); err != nil {
		return "", err
	}
	if _, ok := h.waitForCard(ctx, "p7-kill", "v1", 1, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("p7 initial card did not converge")
	}

	entered, release := h.chat.ArmPatchHold("p7-kill")
	defer release()

	if err := h.putCard(ctx, "p7-kill", "alpha", "Kill", "v2-kill", 2); err != nil {
		return "", err
	}
	if err := waitForSignal(ctx, entered, h.deps.convergeTimeout, "timed out waiting for p7 in-flight PATCH"); err != nil {
		return "", err
	}

	if err := h.alphaProc.Kill(); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "sigkill alpha renderer")
	}
	h.alphaProc = nil
	release()

	alphaProc, err := h.deps.ops.StartRenderer(ctx, h.cfg.WorkspaceDir, h.rendererBin, "alpha", h.cfg.DatabaseURL, h.cfg.NATSURL, h.chat.TenantURL("alpha"))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "restart alpha renderer after sigkill")
	}
	h.alphaProc = alphaProc

	if _, ok := h.waitForCard(ctx, "p7-kill", "v2-kill", 2, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("alpha did not recover and converge after SIGKILL")
	}
	return "sigkill_recovered=true", nil
}

func (h *harness) runP8(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p8-poke", "alpha", "Poke", "steady", 1); err != nil {
		return "", err
	}
	if _, ok := h.waitForCard(ctx, "p8-poke", "steady", 1, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("p8 initial card did not converge")
	}

	for range 5 {
		if err := h.deps.ops.PublishWakeup(ctx, h.cfg.NATSURL, "cards.alpha.p8-poke", nil); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "publish empty wakeup")
		}
	}

	ok := h.waitUntil(ctx, h.deps.convergeTimeout, func() bool {
		snap, err := h.deps.ops.InspectStream(ctx, h.cfg.NATSURL)
		if err != nil {
			return false
		}
		for _, c := range snap.Consumers {
			if c.NumAckPending != 0 || c.NumPending != 0 {
				return false
			}
		}
		return len(snap.Consumers) > 0
	})
	if !ok {
		return "", oops.In(errDomain).New("unacked or pending messages remained after empty poke injection")
	}
	if reg := h.chat.Regressions("p8-poke"); reg > 0 {
		return "", oops.In(errDomain).Errorf("empty pokes caused %d regressions", reg)
	}
	if err := h.putCard(ctx, "p8-poke", "alpha", "Poke", "after-poke", 2); err != nil {
		return "", err
	}
	if _, ok := h.waitForCard(ctx, "p8-poke", "after-poke", 2, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("alpha renderer failed to converge update after empty pokes")
	}
	return "empty_pokes_safe=true num_ack_pending=0", nil
}

func (h *harness) runP9(ctx context.Context) (string, error) {
	if err := h.putCard(ctx, "p9-drain", "alpha", "Drain", "v1", 1); err != nil {
		return "", err
	}
	if _, ok := h.waitForCard(ctx, "p9-drain", "v1", 1, h.deps.convergeTimeout); !ok {
		return "", oops.In(errDomain).New("p9 initial card did not converge")
	}

	abortedBefore := h.chat.AbortedPatchCount()
	entered, release := h.chat.ArmPatchHold("p9-drain")
	defer release()

	if err := h.putCard(ctx, "p9-drain", "alpha", "Drain", "v2-drain", 2); err != nil {
		return "", err
	}
	if err := waitForSignal(ctx, entered, h.deps.convergeTimeout, "timed out waiting for p9 in-flight PATCH"); err != nil {
		return "", err
	}

	stopErrCh := make(chan error, 1)
	go func() {
		stopCtx, cancel := context.WithTimeout(ctx, h.deps.drainTimeout)
		defer cancel()
		stopErrCh <- h.alphaProc.Stop(stopCtx)
	}()

	if err := sleepCtx(ctx, h.deps.holdDuration); err != nil {
		return "", err
	}
	release()

	stopErr := <-stopErrCh
	h.alphaProc = nil
	if stopErr != nil {
		return "", oops.In(errDomain).Wrapf(stopErr, "graceful SIGTERM drain failed")
	}
	if h.chat.AbortedPatchCount() > abortedBefore {
		return "", oops.In(errDomain).New("in-flight PATCH was aborted during SIGTERM drain")
	}
	if msg, ok := h.chat.ActiveMessage("p9-drain"); !ok || msg.Body != "v2-drain" {
		return "", oops.In(errDomain).New("in-flight PATCH did not complete before exit")
	}

	alphaProc, err := h.deps.ops.StartRenderer(ctx, h.cfg.WorkspaceDir, h.rendererBin, "alpha", h.cfg.DatabaseURL, h.cfg.NATSURL, h.chat.TenantURL("alpha"))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "restart alpha renderer after drain")
	}
	h.alphaProc = alphaProc
	return "graceful_drain=true", nil
}

func (h *harness) runP10(ctx context.Context) (string, error) {
	snap, err := h.deps.ops.InspectStream(ctx, h.cfg.NATSURL)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "inspect CARD_WAKEUPS stream")
	}
	if snap.MaxMsgsPerSubject != 1 {
		return "", oops.In(errDomain).Errorf("CARD_WAKEUPS MaxMsgsPerSubject = %d, want 1", snap.MaxMsgsPerSubject)
	}
	if snap.Discard != jetstream.DiscardOld {
		return "", oops.In(errDomain).Errorf("CARD_WAKEUPS Discard = %v, want DiscardOld", snap.Discard)
	}
	if len(snap.Consumers) < 2 {
		return "", oops.In(errDomain).Errorf("expected >= 2 durable consumers, got %d", len(snap.Consumers))
	}
	var hasAlpha, hasBeta bool
	for _, c := range snap.Consumers {
		if c.Durable == "" {
			return "", oops.In(errDomain).Errorf("consumer %q is not durable", c.Name)
		}
		if c.AckPolicy != jetstream.AckExplicitPolicy {
			return "", oops.In(errDomain).Errorf("consumer %q ack policy = %v, want AckExplicit", c.Name, c.AckPolicy)
		}
		if c.NumAckPending != 0 {
			return "", oops.In(errDomain).Errorf("consumer %q has %d ack pending at quiescence", c.Name, c.NumAckPending)
		}
		filters := consumerFilterSubjects(c)
		if len(filters) == 0 {
			return "", oops.In(errDomain).Errorf("consumer %q has no tenant filter subject", c.Name)
		}
		for _, f := range filters {
			switch f {
			case "cards.alpha.>":
				hasAlpha = true
			case "cards.beta.>":
				hasBeta = true
			default:
				return "", oops.In(errDomain).Errorf("consumer %q has unscoped or unexpected filter %q", c.Name, f)
			}
		}
	}
	if !hasAlpha || !hasBeta {
		return "", oops.In(errDomain).Errorf("missing tenant-scoped consumers (alpha=%t beta=%t)", hasAlpha, hasBeta)
	}
	if err := h.deps.ops.RunRaceTests(ctx, h.cfg.WorkspaceDir); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "go test -race ./...")
	}
	return fmt.Sprintf("consumers=%d max_msgs_per_subject=1 race_tests=pass", len(snap.Consumers)), nil
}

func consumerFilterSubjects(c ConsumerSnapshot) []string {
	if len(c.FilterSubjects) > 0 {
		return c.FilterSubjects
	}
	if c.FilterSubject != "" {
		return []string{c.FilterSubject}
	}
	return nil
}

// realRuntimeOps implements RuntimeOps against real Go binaries and NATS JetStream.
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

func (r realRuntimeOps) BuildBinaries(ctx context.Context, workspaceDir string) (string, string, func(), error) {
	tmpDir, err := os.MkdirTemp("", "beacon-chaos-*")
	if err != nil {
		return "", "", nil, oops.In(errDomain).Wrapf(err, "create temp dir")
	}
	cleanup := func() {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			return
		}
	}
	cpBin := filepath.Join(tmpDir, "controlplane")
	rendererBin := filepath.Join(tmpDir, "renderer")

	for _, target := range []struct {
		out string
		pkg string
	}{
		{cpBin, "./cmd/controlplane"},
		{rendererBin, "./cmd/renderer"},
	} {
		if out, buildErr := r.runCmd(ctx, workspaceDir, "go", "build", "-o", target.out, target.pkg); buildErr != nil {
			cleanup()
			return "", "", nil, oops.In(errDomain).Errorf("build %s: %v: %s", target.pkg, buildErr, strings.TrimSpace(string(out)))
		}
	}
	return cpBin, rendererBin, cleanup, nil
}

func (r realRuntimeOps) StartControlPlane(ctx context.Context, workspaceDir, bin, dbURL, natsURL string) (string, ProcessHandle, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, oops.In(errDomain).Wrapf(err, "allocate free port")
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if closeErr := ln.Close(); closeErr != nil {
		return "", nil, oops.In(errDomain).Wrapf(closeErr, "close probe listener")
	}
	if !ok {
		return "", nil, oops.In(errDomain).New("unexpected non-TCP listener address")
	}
	port := tcpAddr.Port

	env := append(os.Environ(),
		fmt.Sprintf("HTTP_PORT=%d", port),
		"DATABASE_URL="+dbURL,
		"NATS_URL="+natsURL,
	)
	proc, err := r.startProc(ctx, workspaceDir, bin, env)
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
			return "", nil, oops.In(errDomain).New("controlplane /healthz timed out")
		case <-ticker.C:
		}
	}
}

func (r realRuntimeOps) StartRenderer(ctx context.Context, workspaceDir, bin, tenantID, dbURL, natsURL, chatURL string) (ProcessHandle, error) {
	env := append(os.Environ(),
		"TENANT_ID="+tenantID,
		"DATABASE_URL="+dbURL,
		"NATS_URL="+natsURL,
		"CHAT_API_URL="+chatURL,
	)
	return r.startProc(ctx, workspaceDir, bin, env)
}

func (realRuntimeOps) PublishWakeup(ctx context.Context, natsURL, subject string, payload []byte) error {
	nc, err := nats.Connect(natsURL)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "connect nats")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "init jetstream")
	}
	_, err = js.Publish(ctx, subject, payload)
	if err != nil {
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
	info, err := stream.Info(ctx)
	if err != nil {
		return StreamSnapshot{}, oops.In(errDomain).Wrapf(err, "stream info %s", StreamName)
	}
	snap := StreamSnapshot{
		Name:              info.Config.Name,
		MaxMsgsPerSubject: info.Config.MaxMsgsPerSubject,
		Discard:           info.Config.Discard,
	}
	lister := stream.ListConsumers(ctx)
	for ci := range lister.Info() {
		snap.Consumers = append(snap.Consumers, ConsumerSnapshot{
			Name:           ci.Name,
			Durable:        ci.Config.Durable,
			FilterSubject:  ci.Config.FilterSubject,
			FilterSubjects: ci.Config.FilterSubjects,
			AckPolicy:      ci.Config.AckPolicy,
			NumAckPending:  ci.NumAckPending,
			NumPending:     ci.NumPending,
		})
	}
	if err := lister.Err(); err != nil {
		return StreamSnapshot{}, oops.In(errDomain).Wrapf(err, "list consumers")
	}
	return snap, nil
}

func (r realRuntimeOps) RunRaceTests(ctx context.Context, workspaceDir string) error {
	if out, err := r.runCmd(ctx, workspaceDir, "go", "test", "-race", "./..."); err != nil {
		return oops.In(errDomain).Errorf("go test -race ./... failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
