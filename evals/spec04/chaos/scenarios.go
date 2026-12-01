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
	"strconv"
	"strings"
	"sync"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

const (
	stepKindCode = "code"
	stepKindGate = "gate"

	statusRunning   = "running"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusMerged    = "merged"
	statusDeployed  = "deployed"
	statusCancelled = "cancelled"

	eventStepMerged    = "step.merged"
	eventStepDeployed  = "step.deployed"
	eventStepCompleted = "step.completed"
	eventStepFailed    = "step.failed"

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

// ScaleConfig tunes timings and counts for Crucible R1-R12.
type ScaleConfig struct {
	PostKillWait             time.Duration
	CrashRecoveryMaxWait     time.Duration
	DrainTimeout             time.Duration
	RetryAfterSeconds        string
	RetryAfterMinWait        time.Duration
	StatusOutageFailures     int
	Dispatch503Failures      int
	FreshRetryAfterSeconds   string
	FreshRetryAfterMinWait   time.Duration
	ScaleReleaseCount        int
	ScaleIsolationMaxLatency time.Duration
	StepTimeoutSeconds       int
	HangTimeoutMaxWait       time.Duration
	SlowCallbackDelay        time.Duration
	IsolationMaxLatency      time.Duration
	QuietWindow              time.Duration
	PollInterval             time.Duration
	ScenarioTimeout          time.Duration
}

func (s ScaleConfig) withDefaults() ScaleConfig {
	d := s
	if d.PostKillWait == 0 {
		d.PostKillWait = 10 * time.Millisecond
	}
	if d.CrashRecoveryMaxWait == 0 {
		d.CrashRecoveryMaxWait = 15 * time.Second
	}
	if d.DrainTimeout == 0 {
		d.DrainTimeout = 10 * time.Second
	}
	if d.RetryAfterSeconds == "" {
		d.RetryAfterSeconds = "2"
	}
	if d.RetryAfterMinWait == 0 {
		d.RetryAfterMinWait = 1500 * time.Millisecond
	}
	if d.StatusOutageFailures == 0 {
		d.StatusOutageFailures = 10
	}
	if d.Dispatch503Failures == 0 {
		d.Dispatch503Failures = 10
	}
	if d.FreshRetryAfterSeconds == "" {
		d.FreshRetryAfterSeconds = "4"
	}
	if d.FreshRetryAfterMinWait == 0 {
		d.FreshRetryAfterMinWait = 3500 * time.Millisecond
	}
	if d.ScaleReleaseCount == 0 {
		d.ScaleReleaseCount = 32
	}
	if d.ScaleIsolationMaxLatency == 0 {
		d.ScaleIsolationMaxLatency = 2 * time.Second
	}
	if d.StepTimeoutSeconds == 0 {
		d.StepTimeoutSeconds = 3
	}
	if d.HangTimeoutMaxWait == 0 {
		d.HangTimeoutMaxWait = 25 * time.Second
	}
	if d.SlowCallbackDelay == 0 {
		d.SlowCallbackDelay = 15 * time.Second
	}
	if d.IsolationMaxLatency == 0 {
		d.IsolationMaxLatency = 2 * time.Second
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

// ProcessStarter spawns a Crucible process replica.
type ProcessStarter func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error)

// ScenarioResult records the outcome of a single chaos scenario (R1-R10).
type ScenarioResult = spec02.ScenarioResult

// SuiteReport aggregates all Crucible scenario results.
type SuiteReport = spec02.SuiteReport

// SuiteConfig configures RunSuite execution for Crucible R1-R10.
type SuiteConfig struct {
	WorkspaceDir            string
	PackagePath             string
	BinaryPath              string
	DatabaseURL             string
	NATSURL                 string
	ReleaseEventsStream     string
	ReleaseSubjectPrefix    string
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

type stepSpec struct {
	ID             string         `json:"id"`
	Repo           string         `json:"repo,omitempty"`
	Kind           string         `json:"kind"`
	DependsOn      []string       `json:"depends_on,omitempty"`
	CallbackURL    string         `json:"callback_url"`
	TimeoutSeconds int            `json:"timeout_seconds,omitempty"`
	Payload        map[string]any `json:"payload,omitempty"`
}

type createReleaseReq struct {
	ID        string     `json:"id,omitempty"`
	Title     string     `json:"title"`
	StatusURL string     `json:"status_url,omitempty"`
	Steps     []stepSpec `json:"steps"`
}

type stepState struct {
	ID        string   `json:"id"`
	Repo      string   `json:"repo,omitempty"`
	Kind      string   `json:"kind"`
	Status    string   `json:"status"`
	DependsOn []string `json:"depends_on,omitempty"`
	Summary   string   `json:"summary,omitempty"`
}

type releaseResp struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Status    string      `json:"status"`
	StatusURL string      `json:"status_url,omitempty"`
	Steps     []stepState `json:"steps"`
}

type verdictReq struct {
	Status  string `json:"status"`
	Summary string `json:"summary,omitempty"`
}

type releaseEvent struct {
	EventID    string `json:"event_id"`
	ReleaseID  string `json:"release_id"`
	StepID     string `json:"step_id"`
	DispatchID string `json:"dispatch_id,omitempty"`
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
		{id: "R1", name: "diamond DAG, two-milestone unblocking, and live status card", run: sr.runR1},
		{id: "R2", name: "static validation, dynamic append/delete conflicts, and partial failure isolation", run: sr.runR2},
		{id: "R3", name: "cross-release per-repo serialization and slot release", run: sr.runR3},
		{id: "R4", name: "same-release 2-replica mutation race", run: sr.runR4},
		{id: "R5", name: "live 2-replica rolling SIGTERM drain", run: sr.runR5},
		{id: "R6", name: "tight 15s SIGKILL crash-recovery SLA", run: sr.runR6},
		{id: "R7", name: "coalesced status-card storm and control-plane isolation", run: sr.runR7},
		{id: "R8", name: "JetStream chaos, poison-pill Term, and transient DB-outage Nak", run: sr.runR8},
		{id: "R9", name: "error classification matrix (503/429/400/hang)", run: sr.runR9},
		{id: "R10", name: "race detector and Restate always-replay determinism", run: sr.runR10},
		{id: "R11", name: "active-active 2-replica compound chaos and rolling-deploy split-brain", run: sr.runR11},
		{id: "R12", name: "multi-release scale isolation and crash-safe step timeout race", run: sr.runR12},
	}
}

// RunSuite executes Spec 04 Crucible chaos scenarios and returns a structured SuiteReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	started := time.Now()
	sr, err := newSuiteRunner(ctx, cfg)
	if err != nil {
		return SuiteReport{
			Spec:        "spec-04-crucible",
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
	defer closeQuietly(sr.cb)

	specs := sr.scenarioSpecs()
	report := SuiteReport{
		Spec:      "spec-04-crucible",
		Passed:    true,
		Scenarios: make([]ScenarioResult, 0, len(specs)),
	}
	for _, sp := range specs {
		res := sr.executeScenario(ctx, sp)
		report.Scenarios = append(report.Scenarios, res)
		report.TotalDispatches += res.Dispatches
		if !res.Passed {
			report.Passed = false
			report.FailedCount++
			continue
		}
		report.PassedCount++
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

func normalizeSuiteConfig(cfg SuiteConfig) (SuiteConfig, error) {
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
	if cfg.ReleaseEventsStream == "" {
		cfg.ReleaseEventsStream = releaseEventsStream
	}
	if cfg.ReleaseSubjectPrefix == "" {
		cfg.ReleaseSubjectPrefix = releaseEventsSubjectPrefix
	}
	if cfg.Publisher == nil && cfg.NATSURL != "" {
		cfg.Publisher = NewNATSEventPublisher(cfg.NATSURL, cfg.ReleaseEventsStream, cfg.ReleaseSubjectPrefix)
	}
	if cfg.WorkspaceDir != "" {
		absDir, err := filepath.Abs(cfg.WorkspaceDir)
		if err != nil {
			return SuiteConfig{}, fmt.Errorf("resolve workspace %q: %w", cfg.WorkspaceDir, err)
		}
		cfg.WorkspaceDir = absDir
	}
	return cfg, nil
}

func newSuiteRunner(ctx context.Context, cfg SuiteConfig) (*suiteRunner, error) {
	norm, err := normalizeSuiteConfig(cfg)
	if err != nil {
		return nil, err
	}
	binaries, err := ResolveAndBuildBinaries(ctx, norm.CmdRunner, norm.WorkspaceDir, norm.PackagePath, norm.BinaryPath)
	if err != nil {
		return nil, err
	}
	cb, err := NewCallbackServer(ctx)
	if err != nil {
		return nil, fmt.Errorf("start callback server: %w", err)
	}
	return &suiteRunner{
		cfg:      norm,
		scale:    norm.Scale.withDefaults(),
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

func (sr *suiteRunner) startReplicaWithDatabaseURL(ctx context.Context, databaseURL string) (*runningReplica, error) {
	restatePort, err := AllocatePort(ctx)
	if err != nil {
		return nil, err
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	return sr.startReplicaFull(ctx, restatePort, adv, "", "", databaseURL)
}

func (sr *suiteRunner) startReplicaWithConfig(ctx context.Context, restatePort int, advertiseURL, restateIngress, restateAdmin string) (*runningReplica, error) {
	return sr.startReplicaFull(ctx, restatePort, advertiseURL, restateIngress, restateAdmin, "")
}

func (sr *suiteRunner) startReplicaFull(ctx context.Context, restatePort int, advertiseURL, restateIngress, restateAdmin, databaseURL string) (*runningReplica, error) {
	if restateIngress == "" {
		restateIngress = sr.cfg.RestateIngressURL
	}
	if restateAdmin == "" {
		restateAdmin = sr.cfg.RestateAdminURL
	}
	if databaseURL == "" {
		databaseURL = sr.cfg.DatabaseURL
	}
	handle, err := sr.cfg.StartProcess(ctx, ProcessConfig{
		BinaryPath:          sr.binaries[0],
		BinaryPaths:         sr.binaries,
		WorkDir:             sr.cfg.WorkspaceDir,
		RestatePort:         restatePort,
		RestateAdvertiseURL: advertiseURL,
		DatabaseURL:         databaseURL,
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

func (sr *suiteRunner) publishMergedAndDeployed(ctx context.Context, releaseID, prefix string, stepIDs ...string) error {
	for _, stepID := range stepIDs {
		for _, evType := range []string{eventStepMerged, eventStepDeployed} {
			if err := sr.publishStepEvent(ctx, releaseID, stepID, evType, prefix+"-"+stepID+"-"+evType); err != nil {
				return err
			}
		}
	}
	return nil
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

func (sr *suiteRunner) assertReleaseRunning(ctx context.Context, baseURL, releaseID, reason string) error {
	got, err := sr.getRelease(ctx, baseURL, releaseID)
	if err != nil {
		return fmt.Errorf("get release (%s): %w", reason, err)
	}
	if got.Status != statusRunning {
		return fmt.Errorf("expected release running (%s), got %q", reason, got.Status)
	}
	return nil
}

func (sr *suiteRunner) ensureEventBus(ctx context.Context, name string) error {
	if sr.cfg.Publisher == nil {
		return fmt.Errorf("NATS event publisher is required for %s", name)
	}
	return sr.cfg.Publisher.EnsureStream(ctx)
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

func (sr *suiteRunner) runR1(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R1"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	statusPath := "/r1/status"
	rel, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title:     "r1-diamond",
		StatusURL: sr.cb.URL() + statusPath,
		Steps: []stepSpec{
			{ID: "A", Repo: "r1-repo-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r1/a"},
			{ID: "B", Repo: "r1-repo-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r1/b"},
			{ID: "C", Repo: "r1-repo-c", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r1/c"},
			{ID: "D", Kind: stepKindGate, DependsOn: []string{"B", "C"}, CallbackURL: sr.cb.URL() + "/r1/d"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create diamond release: %w", err)
	}

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r1/a") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			return sr.assertNoDispatches("downstream steps dispatched before A merged", "/r1/b", "/r1/c", "/r1/d")
		},
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepMerged, "r1-a-merged") },
		func() error { return sr.waitAllDispatches(ctx, "/r1/b", "/r1/c") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "B", eventStepMerged, "r1-b-merged") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "C", eventStepMerged, "r1-c-merged") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("gate D dispatched before B and C deployed", "/r1/d") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "B", eventStepDeployed, "r1-b-deployed") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("gate D dispatched before C deployed", "/r1/d") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "C", eventStepDeployed, "r1-c-deployed") },
		func() error { return sr.waitAllDispatches(ctx, "/r1/d") },
		func() error { return sr.postVerdict(ctx, rep.baseURL, rel.ID, "D", statusCompleted, "gate passed") },
		func() error { return sr.assertReleaseRunning(ctx, rep.baseURL, rel.ID, "while A only merged") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepDeployed, "r1-a-deployed") },
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, rel.ID, statusCompleted) },
		func() error {
			_, waitErr := sr.cb.WaitForStatusCard(ctx, statusPath, func(rec StatusCardRecord) bool {
				return rec.Payload.Status == statusCompleted && rec.Payload.Archived
			})
			if waitErr != nil {
				return fmt.Errorf("wait final archived status card: %w", waitErr)
			}
			cards := sr.cb.StatusCards(statusPath)
			if len(cards) == 0 {
				return errors.New("expected at least one status card update")
			}
			last := cards[len(cards)-1].Payload
			if last.Status != statusCompleted || !last.Archived {
				return fmt.Errorf("final status card expected status=completed archived=true, got status=%q archived=%v", last.Status, last.Archived)
			}
			return nil
		},
	)
	if err != nil {
		return "", 0, err
	}
	return "diamond DAG two-milestone progression and archived status card verified", 4, nil
}

func (sr *suiteRunner) verifyInvalidReleases(ctx context.Context, baseURL string) error {
	validCB := sr.cb.URL() + "/r2/invalid"
	const invalidRepo = "r2-inv"
	invalidCases := []struct {
		label string
		req   createReleaseReq
	}{
		{
			label: "missing_title",
			req: createReleaseReq{
				Steps: []stepSpec{{ID: "A", Repo: invalidRepo, Kind: stepKindCode, CallbackURL: validCB}},
			},
		},
		{
			label: "empty_steps",
			req: createReleaseReq{
				Title: "bad-empty-steps",
				Steps: []stepSpec{},
			},
		},
		{
			label: "invalid_kind",
			req: createReleaseReq{
				Title: "bad-invalid-kind",
				Steps: []stepSpec{{ID: "A", Repo: invalidRepo, Kind: "invalid-kind", CallbackURL: validCB}},
			},
		},
		{
			label: "unknown_dep",
			req: createReleaseReq{
				Title: "bad-unknown-dep",
				Steps: []stepSpec{{ID: "A", Repo: invalidRepo, Kind: stepKindCode, DependsOn: []string{"missing"}, CallbackURL: validCB}},
			},
		},
		{
			label: "self_dep",
			req: createReleaseReq{
				Title: "bad-self-dep",
				Steps: []stepSpec{{ID: "A", Repo: invalidRepo, Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: validCB}},
			},
		},
		{
			label: "cycle",
			req: createReleaseReq{
				Title: "bad-cycle",
				Steps: []stepSpec{
					{ID: "A", Repo: "r2-inv-a", Kind: stepKindCode, DependsOn: []string{"B"}, CallbackURL: validCB},
					{ID: "B", Repo: "r2-inv-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: validCB},
				},
			},
		},
		{
			label: "duplicate_id",
			req: createReleaseReq{
				Title: "bad-dup-id",
				Steps: []stepSpec{
					{ID: "A", Repo: "r2-inv-a", Kind: stepKindCode, CallbackURL: validCB},
					{ID: "A", Repo: "r2-inv-b", Kind: stepKindCode, CallbackURL: validCB},
				},
			},
		},
		{
			label: "invalid_callback_url",
			req: createReleaseReq{
				Title: "bad-url",
				Steps: []stepSpec{{ID: "A", Repo: invalidRepo, Kind: stepKindCode, CallbackURL: "not-a-valid-url"}},
			},
		},
		{
			label: "invalid_status_url",
			req: createReleaseReq{
				Title:     "bad-status-url",
				StatusURL: "not-a-valid-url",
				Steps:     []stepSpec{{ID: "A", Repo: invalidRepo, Kind: stepKindCode, CallbackURL: validCB}},
			},
		},
		{
			label: "missing_repo_on_code_step",
			req: createReleaseReq{
				Title: "bad-missing-repo",
				Steps: []stepSpec{{ID: "A", Kind: stepKindCode, CallbackURL: validCB}},
			},
		},
	}

	for _, tc := range invalidCases {
		status, reqErr := sr.doJSONStatusCode(ctx, http.MethodPost, baseURL+"/v1/releases", tc.req)
		if reqErr != nil {
			return fmt.Errorf("invalid case %s request failed: %w", tc.label, reqErr)
		}
		if status != http.StatusBadRequest {
			return fmt.Errorf("invalid case %s expected 400, got %d", tc.label, status)
		}
	}
	return nil
}

func (sr *suiteRunner) runR2(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R2"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	if invErr := sr.verifyInvalidReleases(ctx, rep.baseURL); invErr != nil {
		return "", 0, invErr
	}

	rel, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title: "r2-dynamic",
		Steps: []stepSpec{
			{ID: "A", Repo: "r2-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r2/a"},
			{ID: "B", Repo: "r2-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r2/b"},
			{ID: "C", Repo: "r2-c", Kind: stepKindCode, DependsOn: []string{"B"}, CallbackURL: sr.cb.URL() + "/r2/c"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create valid release: %w", err)
	}

	stepsURL := rep.baseURL + "/v1/releases/" + rel.ID + "/steps"
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r2/a") },
		func() error {
			status, appErr := sr.doJSONStatusCode(ctx, http.MethodPost, stepsURL, stepSpec{
				ID:          "E",
				Repo:        "r2-e",
				Kind:        stepKindCode,
				DependsOn:   []string{"A"},
				CallbackURL: sr.cb.URL() + "/r2/e",
			})
			if appErr != nil || (status != http.StatusCreated && status != http.StatusOK) {
				return fmt.Errorf("append step E failed (status=%d): %w", status, appErr)
			}
			return nil
		},
		func() error { return sr.verifyStepDeleteConflicts(ctx, stepsURL) },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepMerged, "r2-a-merged") },
		func() error { return sr.waitAllDispatches(ctx, "/r2/b", "/r2/e") },
		func() error {
			return sr.appendStep(ctx, rep.baseURL, rel.ID, stepSpec{
				ID:          "M",
				Repo:        "r2-m",
				Kind:        stepKindCode,
				DependsOn:   []string{"A"},
				CallbackURL: sr.cb.URL() + "/r2/m",
			})
		},
		func() error { return sr.waitAllDispatches(ctx, "/r2/m") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepDeployed, "r2-a-deployed") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r2", "B", "E", "M") },
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.assertNoDispatches("removed pending step C was dispatched", "/r2/c") },
		func() error {
			status, appErr := sr.doJSONStatusCode(ctx, http.MethodPost, stepsURL, stepSpec{
				ID:          "Z",
				Repo:        "r2-z",
				Kind:        stepKindCode,
				CallbackURL: sr.cb.URL() + "/r2/z",
			})
			if appErr != nil || (status != http.StatusConflict && status != http.StatusPreconditionFailed) {
				return fmt.Errorf("append on terminal release expected 409/412 (got %d): %w", status, appErr)
			}
			return nil
		},
		func() error { return sr.verifyPartialFailureAndAppend(ctx, rep.baseURL) },
	)
	if err != nil {
		return "", 0, err
	}
	return "validation, dynamic append/delete conflicts, and partial failure isolation verified", 7, nil
}

func (sr *suiteRunner) verifyStepDeleteConflicts(ctx context.Context, stepsURL string) error {
	status, delErr := sr.doJSONStatusCode(ctx, http.MethodDelete, stepsURL+"/B", nil)
	if delErr != nil || (status != http.StatusConflict && status != http.StatusPreconditionFailed) {
		return fmt.Errorf("delete pending step B with dependent C expected 409/412 (got %d): %w", status, delErr)
	}
	status, delErr = sr.doJSONStatusCode(ctx, http.MethodDelete, stepsURL+"/C", nil)
	if delErr != nil || (status != http.StatusOK && status != http.StatusNoContent) {
		return fmt.Errorf("delete pending step C failed (status=%d): %w", status, delErr)
	}
	status, delErr = sr.doJSONStatusCode(ctx, http.MethodDelete, stepsURL+"/A", nil)
	if delErr != nil || (status != http.StatusConflict && status != http.StatusPreconditionFailed) {
		return fmt.Errorf("delete running step A expected 409/412 (got %d): %w", status, delErr)
	}
	return nil
}

func (sr *suiteRunner) verifyPartialFailureAndAppend(ctx context.Context, baseURL string) error {
	rel, err := sr.createRelease(ctx, baseURL, createReleaseReq{
		Title: "r2-partial-failure",
		Steps: []stepSpec{
			{ID: "A", Repo: "r2-pf-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r2/pf-a"},
			{ID: "B", Repo: "r2-pf-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r2/pf-b"},
			{ID: "C", Repo: "r2-pf-c", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r2/pf-c"},
		},
	})
	if err != nil {
		return fmt.Errorf("create partial-failure release: %w", err)
	}
	return runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r2/pf-a", "/r2/pf-c") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepFailed, "r2-pf-a-failed") },
		func() error { return sleepCtx(ctx, sr.scale.PollInterval*2) },
		func() error { return sr.assertReleaseRunning(ctx, baseURL, rel.ID, "while sibling C active") },
		func() error {
			return sr.appendStep(ctx, baseURL, rel.ID, stepSpec{
				ID:          "D",
				Repo:        "r2-pf-d",
				Kind:        stepKindCode,
				DependsOn:   []string{"C"},
				CallbackURL: sr.cb.URL() + "/r2/pf-d",
			})
		},
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r2-pf", "C") },
		func() error { return sr.waitAllDispatches(ctx, "/r2/pf-d") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r2-pf", "D") },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, rel.ID, statusFailed) },
		func() error {
			return sr.assertNoDispatches("blocked dependent B dispatched after A failed", "/r2/pf-b")
		},
	)
}

type repoCandidate struct {
	id   string
	path string
}

func (sr *suiteRunner) runR3(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R3"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	// Launch 3 concurrent releases targeting repo="api" plus 1 targeting repo="web".
	candidates := make([]repoCandidate, 3)
	createErrs := make(chan error, 3)
	var wg sync.WaitGroup
	for i := range 3 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := fmt.Sprintf("/r3/api-%d", idx+1)
			rel, createErr := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
				Title: fmt.Sprintf("r3-api-%d", idx+1),
				Steps: []stepSpec{{ID: "S", Repo: "api", Kind: stepKindCode, CallbackURL: sr.cb.URL() + p}},
			})
			if createErr != nil {
				createErrs <- fmt.Errorf("create r3-api-%d: %w", idx+1, createErr)
				return
			}
			candidates[idx] = repoCandidate{id: rel.ID, path: p}
		}(i)
	}
	wg.Wait()
	close(createErrs)
	for ce := range createErrs {
		if ce != nil {
			return "", 0, ce
		}
	}

	webStart := time.Now()
	relWeb, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title: "r3-web",
		Steps: []stepSpec{{ID: "S", Repo: "web", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r3/web"}},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create r3-web: %w", err)
	}

	if waitErr := sr.waitAllDispatches(ctx, "/r3/web"); waitErr != nil {
		return "", 0, fmt.Errorf("wait web dispatch: %w", waitErr)
	}
	if elapsed := time.Since(webStart); elapsed > sr.scale.IsolationMaxLatency {
		return "", 1, fmt.Errorf("repo=web dispatch took %s (> %s)", elapsed, sr.scale.IsolationMaxLatency)
	}

	remaining := candidates
	for step := range 3 {
		holder, waiters, waitErr := sr.waitExactlyOneOf(ctx, remaining)
		if waitErr != nil {
			return "", 1 + step, fmt.Errorf("wait api slot holder %d: %w", step+1, waitErr)
		}
		waiterPaths := make([]string, len(waiters))
		for i, w := range waiters {
			waiterPaths[i] = w.path
		}
		err = runSteps(
			func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
			func() error {
				return sr.assertNoDispatches("queued repo=api step dispatched while holder is running", waiterPaths...)
			},
			func() error {
				return sr.publishStepEvent(ctx, holder.id, "S", eventStepMerged, fmt.Sprintf("r3-h%d-merged", step+1))
			},
			func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
			func() error {
				return sr.assertNoDispatches("queued repo=api step dispatched while holder is merged", waiterPaths...)
			},
			func() error {
				return sr.publishStepEvent(ctx, holder.id, "S", eventStepDeployed, fmt.Sprintf("r3-h%d-deployed", step+1))
			},
			func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, holder.id, statusCompleted) },
		)
		if err != nil {
			return "", 1 + step, err
		}
		remaining = waiters
	}

	err = runSteps(
		func() error { return sr.publishMergedAndDeployed(ctx, relWeb.ID, "r3-web", "S") },
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, relWeb.ID, statusCompleted) },
		func() error {
			return sr.verifyRepoSlotRelease(ctx, rep.baseURL, "payments", "r3-fail", statusFailed, func(holderID string) error {
				return sr.publishStepEvent(ctx, holderID, "S", eventStepFailed, "r3-fail-holder")
			})
		},
		func() error {
			return sr.verifyRepoSlotRelease(ctx, rep.baseURL, "billing", "r3-cancel", statusCancelled, func(holderID string) error {
				return sr.cancelRelease(ctx, rep.baseURL, holderID)
			})
		},
	)
	if err != nil {
		return "", 4, err
	}
	return "per-repo exclusivity across 3 concurrent releases, web isolation, and failure/cancel slot release verified", 8, nil
}

func (sr *suiteRunner) waitExactlyOneOf(ctx context.Context, candidates []repoCandidate) (repoCandidate, []repoCandidate, error) {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	for {
		var dispatched []int
		for i, c := range candidates {
			if len(sr.cb.Dispatches(c.path)) > 0 {
				dispatched = append(dispatched, i)
			}
		}
		if len(dispatched) > 1 {
			return repoCandidate{}, nil, fmt.Errorf("%d candidates dispatched concurrently for same repo", len(dispatched))
		}
		if len(dispatched) == 1 {
			idx := dispatched[0]
			rest := make([]repoCandidate, 0, len(candidates)-1)
			for i, c := range candidates {
				if i != idx {
					rest = append(rest, c)
				}
			}
			return candidates[idx], rest, nil
		}
		select {
		case <-ctx.Done():
			return repoCandidate{}, nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) verifyRepoSlotRelease(
	ctx context.Context,
	baseURL, repo, prefix, wantHolderStatus string,
	terminateHolder func(holderID string) error,
) error {
	path1 := "/" + prefix + "-1"
	path2 := "/" + prefix + "-2"
	r1, err := sr.createRelease(ctx, baseURL, createReleaseReq{
		Title: prefix + "-1",
		Steps: []stepSpec{{ID: "S", Repo: repo, Kind: stepKindCode, CallbackURL: sr.cb.URL() + path1}},
	})
	if err != nil {
		return fmt.Errorf("create %s-1: %w", prefix, err)
	}
	r2, err := sr.createRelease(ctx, baseURL, createReleaseReq{
		Title: prefix + "-2",
		Steps: []stepSpec{{ID: "S", Repo: repo, Kind: stepKindCode, CallbackURL: sr.cb.URL() + path2}},
	})
	if err != nil {
		return fmt.Errorf("create %s-2: %w", prefix, err)
	}
	holder, waiters, err := sr.waitExactlyOneOf(ctx, []repoCandidate{
		{id: r1.ID, path: path1},
		{id: r2.ID, path: path2},
	})
	if err != nil {
		return fmt.Errorf("wait first %s dispatch: %w", repo, err)
	}
	second := waiters[0]
	return runSteps(
		func() error { return terminateHolder(holder.id) },
		func() error { return sr.waitAllDispatches(ctx, second.path) },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, holder.id, wantHolderStatus) },
		func() error { return sr.publishMergedAndDeployed(ctx, second.id, prefix+"-second", "S") },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, second.id, statusCompleted) },
	)
}

func (sr *suiteRunner) createRelease(ctx context.Context, baseURL string, req createReleaseReq) (releaseResp, error) {
	var out releaseResp
	if err := sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/releases", req, &out); err != nil {
		return releaseResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) getRelease(ctx context.Context, baseURL, id string) (releaseResp, error) {
	var out releaseResp
	if err := sr.doJSON(ctx, http.MethodGet, baseURL+"/v1/releases/"+id, nil, &out); err != nil {
		return releaseResp{}, err
	}
	return out, nil
}

func (sr *suiteRunner) appendStep(ctx context.Context, baseURL, releaseID string, spec stepSpec) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/releases/"+releaseID+"/steps", spec, nil)
}

func (sr *suiteRunner) cancelRelease(ctx context.Context, baseURL, id string) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/releases/"+id+"/cancel", nil, nil)
}

func (sr *suiteRunner) postVerdict(ctx context.Context, baseURL, releaseID, stepID, status, summary string) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/releases/"+releaseID+"/steps/"+stepID+"/verdict", verdictReq{
		Status:  status,
		Summary: summary,
	}, nil)
}

func (sr *suiteRunner) waitReleaseStatus(ctx context.Context, baseURL, id, wantStatus string) error {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last releaseResp
	for {
		got, err := sr.getRelease(ctx, baseURL, id)
		if err == nil {
			last = got
			if got.Status == wantStatus {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait release %s status %q (last %q): %w", id, wantStatus, last.Status, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (sr *suiteRunner) publishStepEvent(ctx context.Context, releaseID, stepID, eventType, eventID string) error {
	return sr.publishStepEventWithDispatch(ctx, releaseID, stepID, eventType, eventID, "")
}

func (sr *suiteRunner) publishStepEventWithDispatch(ctx context.Context, releaseID, stepID, eventType, eventID, dispatchID string) error {
	raw, err := json.Marshal(releaseEvent{
		EventID:    releaseID + ":" + eventID,
		ReleaseID:  releaseID,
		StepID:     stepID,
		DispatchID: dispatchID,
		EventType:  eventType,
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return err
	}
	return sr.cfg.Publisher.Publish(ctx, fmt.Sprintf("%s.%s.%s", sr.cfg.ReleaseSubjectPrefix, releaseID, eventType), raw)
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

func assertSameIdempotencyKey(recs []DispatchRecord) error {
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
